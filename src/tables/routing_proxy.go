package tables

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/tproxy"
)

var nftMarkRuleRe = regexp.MustCompile(`meta mark & 0x([0-9a-fA-F]+) == 0x([0-9a-fA-F]+) (accept|return)`)

func nftParseMarkRule(line string) (uint32, string, bool) {
	m := nftMarkRuleRe.FindStringSubmatch(line)
	if m == nil {
		return 0, "", false
	}
	a, errA := strconv.ParseUint(m[1], 16, 32)
	b, errB := strconv.ParseUint(m[2], 16, 32)
	if errA != nil || errB != nil || a != b {
		return 0, "", false
	}
	return uint32(a), m[3], true
}

func nftHandleFromLine(line string) string {
	idx := strings.LastIndex(line, "# handle ")
	if idx < 0 {
		return ""
	}
	return strings.TrimSpace(line[idx+len("# handle "):])
}

const proxyRulePriority = 3

const proxyLocalDeliveryTable = 252

var (
	proxyNftPreflightOnce sync.Once
	proxyIptPreflightOnce [2]sync.Once // [0]=iptables, [1]=iptables-legacy
	tproxyProbeMu         sync.Mutex
)

func tproxyMissingNft() (missing []string, probed bool) {
	loadKernelModuleList("nft_tproxy", "nft_socket")

	tproxyProbeMu.Lock()
	defer tproxyProbeMu.Unlock()

	const probeTable = "_b4_proxy_probe"
	_, _ = run("nft", "delete", "table", "inet", probeTable)
	if _, err := run("nft", "add", "table", "inet", probeTable); err != nil {
		return nil, false
	}
	defer func() { _, _ = run("nft", "delete", "table", "inet", probeTable) }()
	if _, err := run("nft", "add", "chain", "inet", probeTable, "test"); err != nil {
		return nil, false
	}

	if out, err := run("nft", "add", "rule", "inet", probeTable, "test",
		"socket", "transparent", "1", "drop"); err != nil {
		missing = append(missing, "nft_socket")
		kmodNoteRejected("nft_socket", "nft", out)
	}
	if out, err := run("nft", "add", "rule", "inet", probeTable, "test",
		"ip", "protocol", "tcp", "tproxy", "ip", "to", ":1", "drop"); err != nil {
		missing = append(missing, "nft_tproxy")
		kmodNoteRejected("nft_tproxy", "nft", out)
	}
	return missing, true
}

func tproxyMissingIpt(legacy bool) (missing []string, probed bool) {
	loadKernelModuleList("nf_tproxy_ipv4", "nf_tproxy_ipv6", "xt_TPROXY", "xt_socket")

	ipt := backendIPTables
	if legacy {
		ipt = backendIPTablesLegacy
	}
	if !hasBinary(ipt) {
		return nil, false
	}

	tproxyProbeMu.Lock()
	defer tproxyProbeMu.Unlock()

	const probeChain = "B4_PROXY_PROBE"
	_, _ = run(ipt, "-w", "-t", "mangle", "-F", probeChain)
	_, _ = run(ipt, "-w", "-t", "mangle", "-X", probeChain)
	if _, err := run(ipt, "-w", "-t", "mangle", "-N", probeChain); err != nil {
		return nil, false
	}
	defer func() {
		_, _ = run(ipt, "-w", "-t", "mangle", "-F", probeChain)
		_, _ = run(ipt, "-w", "-t", "mangle", "-X", probeChain)
	}()

	if out, err := run(ipt, "-w", "-t", "mangle", "-A", probeChain,
		"-p", "tcp", "-m", "socket", "--transparent", "-j", "ACCEPT"); err != nil {
		missing = append(missing, "xt_socket")
		kmodNoteRejected("xt_socket", ipt, out)
	}
	if out, err := run(ipt, "-w", "-t", "mangle", "-A", probeChain,
		"-p", "tcp", "-j", "TPROXY", "--on-port", "1", "--tproxy-mark", "0x1/0x1"); err != nil {
		missing = append(missing, "xt_TPROXY")
		kmodNoteRejected("xt_TPROXY", ipt, out)
	}
	return missing, true
}

// ProbeTProxyCapability reports whether transparent proxy / TPROXY redirection
// (used by proxy and mtproto-ws routing modes) is usable on the active firewall
// backend, along with any missing kernel modules and the packages providing them.
func ProbeTProxyCapability(cfg *config.Config) (available bool, missing []string, packages []string) {
	var miss []string
	var probed bool
	backend := detectFirewallBackend(cfg)
	if backend == backendNFTables {
		miss, probed = tproxyMissingNft()
	} else {
		miss, probed = tproxyMissingIpt(backend == backendIPTablesLegacy)
	}
	return probed && len(miss) == 0, miss, kmodPkgsFor(miss)
}

func connmarkMissingNft() (missing []string, probed bool) {
	loadKernelModuleList("nft_ct")

	tproxyProbeMu.Lock()
	defer tproxyProbeMu.Unlock()

	const probeTable = "_b4_connmark_probe"
	_, _ = run("nft", "delete", "table", "inet", probeTable)
	if _, err := run("nft", "add", "table", "inet", probeTable); err != nil {
		return nil, false
	}
	defer func() { _, _ = run("nft", "delete", "table", "inet", probeTable) }()
	if _, err := run("nft", "add", "chain", "inet", probeTable, "test"); err != nil {
		return nil, false
	}

	if out, err := run("nft", "add", "rule", "inet", probeTable, "test",
		"ct", "mark", "set", "ct", "mark", "|", "0x8000"); err != nil {
		missing = append(missing, "nft_ct")
		kmodNoteRejected("nft_ct", "nft", out)
	}
	return missing, true
}

func connmarkMissingIpt(legacy bool) (missing []string, probed bool) {
	loadKernelModuleList("xt_connmark", "xt_CONNMARK")

	ipt := backendIPTables
	if legacy {
		ipt = backendIPTablesLegacy
	}
	if !hasBinary(ipt) {
		return nil, false
	}

	tproxyProbeMu.Lock()
	defer tproxyProbeMu.Unlock()

	const probeChain = "B4_CONNMARK_PROBE"
	_, _ = run(ipt, "-w", "-t", "mangle", "-F", probeChain)
	_, _ = run(ipt, "-w", "-t", "mangle", "-X", probeChain)
	if _, err := run(ipt, "-w", "-t", "mangle", "-N", probeChain); err != nil {
		return nil, false
	}
	defer func() {
		_, _ = run(ipt, "-w", "-t", "mangle", "-F", probeChain)
		_, _ = run(ipt, "-w", "-t", "mangle", "-X", probeChain)
	}()

	inconclusive := func(out string, err error) bool {
		if dscpTransient(out, err) {
			return true
		}
		_, gone := run(ipt, "-w", "-t", "mangle", "-S", probeChain)
		return gone != nil
	}
	if out, err := run(ipt, "-w", "-t", "mangle", "-A", probeChain,
		"-m", "connmark", "--mark", "0x8000/0x8000", "-j", "RETURN"); err != nil {
		if inconclusive(out, err) {
			return nil, false
		}
		missing = append(missing, "xt_connmark")
		kmodNoteRejected("xt_connmark", ipt, out)
	}
	if out, err := run(ipt, "-w", "-t", "mangle", "-A", probeChain,
		"-j", "CONNMARK", "--save-mark", "--nfmask", "0x8000", "--ctmask", "0x8000"); err != nil {
		if inconclusive(out, err) {
			return nil, false
		}
		missing = append(missing, "xt_CONNMARK")
		kmodNoteRejected("xt_CONNMARK", ipt, out)
	}
	return missing, true
}

// ProbeConnmarkCapability reports whether the conntrack-mark save/restore used
// by the reply-side self-bypass (so b4 doesn't intercept its own marked
// connections, e.g. the MTProto WS bridge upstream) is usable on the active
// firewall backend.
func ProbeConnmarkCapability(cfg *config.Config) (available bool, missing []string, packages []string) {
	var miss []string
	var probed bool
	backend := detectFirewallBackend(cfg)
	if backend == backendNFTables {
		miss, probed = connmarkMissingNft()
	} else {
		miss, probed = connmarkMissingIpt(backend == backendIPTablesLegacy)
	}
	return probed && len(miss) == 0, miss, kmodPkgsFor(miss)
}

func proxyNftPreflight() {
	proxyNftPreflightOnce.Do(func() {
		missing, probed := tproxyMissingNft()
		if !probed || len(missing) == 0 {
			return
		}
		log.Errorf("Routing (proxy mode): the firewall does not support %s - proxy diversion inactive. %s",
			strings.Join(missing, ", "), kmodMissingHint(missing))
	})
}

func proxyIptPreflight(legacy bool) {
	idx := 0
	if legacy {
		idx = 1
	}
	proxyIptPreflightOnce[idx].Do(func() {
		missing, probed := tproxyMissingIpt(legacy)
		if !probed || len(missing) == 0 {
			return
		}
		log.Errorf("Routing (proxy/mtproto-ws mode): the firewall does not support %s - transparent diversion inactive; traffic for affected sets will NOT be redirected (e.g. the Telegram WS bridge will hang at \"Connecting…\"). %s",
			strings.Join(missing, ", "), kmodMissingHint(missing))
	})
}

// proxyInputChain returns the (table, chain) tuple that holds the system's
// input filter chain, so the proxy mark-accept rule can be inserted there.
// OpenWrt 22.03+ firewall4 uses `inet fw4 input`; bespoke / non-fw4 systems
// typically have `inet filter input`. Returns ok=false if neither exists.
func proxyInputChain() (table, chain string, ok bool) {
	candidates := [][2]string{
		{"fw4", "input"},
		{"filter", "input"},
	}
	for _, c := range candidates {
		if _, err := run("nft", "list", "chain", "inet", c[0], c[1]); err == nil {
			return c[0], c[1], true
		}
	}
	return "", "", false
}

func proxyMarkAndPort(cfg *config.Config, set *config.SetConfig) (uint32, int) {
	pin := cfg.RoutingMarkPin(set)
	if set.Routing.FWMark > 0 && pin == 0 {
		log.Warnf("Routing: set '%s' asks for fwmark 0x%x, which equals the bits of the queue mark 0x%x under the routing mark mask 0x%x, so every packet b4 injects would follow the set's ip rule; a mark is assigned instead",
			set.Name, set.Routing.FWMark, cfg.MainInjectedMark(), routeSetMarkMask)
	}
	mark := tproxy.MarkForConfig(cfg, set)
	if pin > 0 && mark != pin {
		log.Warnf("Routing: set '%s' asks for fwmark 0x%x, which has bits outside the routing mark mask 0x%x that b4 cannot carry through its firewall rules, so a mark is assigned instead",
			set.Name, set.Routing.FWMark, routeSetMarkMask)
	}
	port := tproxy.PortFor(mark)
	return mark, port
}

var (
	proxyTableMu       sync.Mutex
	proxyTableChosen   int
	proxyTableResolved bool
)

func proxyTable(cfg *config.Config) int {
	proxyTableMu.Lock()
	defer proxyTableMu.Unlock()
	if !proxyTableResolved {
		if picked := routePickProxyTable(routeSetPinnedTables(cfg)); picked > 0 {
			proxyTableChosen = picked
			proxyTableResolved = true
		}
	}
	return proxyTableChosen
}

func proxyTableIfChosen() int {
	proxyTableMu.Lock()
	defer proxyTableMu.Unlock()
	if !proxyTableResolved {
		return 0
	}
	return proxyTableChosen
}

func proxyTableHold(table int) {
	proxyTableMu.Lock()
	proxyTableChosen, proxyTableResolved = table, true
	proxyTableMu.Unlock()
}

func proxyTableForget() {
	proxyTableMu.Lock()
	proxyTableChosen = 0
	proxyTableResolved = false
	proxyTableMu.Unlock()
}

func proxyActiveCount() int {
	n := 0
	for _, st := range routeRuleCache {
		if config.RoutingUsesTProxy(st.mode) {
			n++
		}
	}
	return n
}

func routeAddProxyRouterTrafficGuard(be routeBackend, cfg *config.Config, st routeState) {
	guarded := true
	if cfg.Queue.IPv4Enabled && !proxyRouterRateGuard(be, st, false, st.setV4) {
		guarded = false
	}
	if cfg.Queue.IPv6Enabled && !proxyRouterRateGuard(be, st, true, st.setV6) {
		guarded = false
	}
	if !guarded {
		log.Warnf("Routing: %s took no rate guard on the router's own traffic, so an upstream proxy whose own connections leave from this router and land in the set would open them without limit; on nftables this needs a kernel with rule limits, on iptables the xt_hashlimit module", st.chainOut)
	}
}

func routeEnsureProxyRule(be routeBackend, cfg *config.Config, set *config.SetConfig, st routeState, sources []string) error {
	var tproxied bool
	return routeInstallProxyRule(be, cfg, set, st, sources, &tproxied)
}

func routeInstallProxyRule(be routeBackend, cfg *config.Config, set *config.SetConfig, st routeState, sources []string, tproxied *bool) error {
	*tproxied = true
	tcp := func(v6, added bool) {
		version := uint8(4)
		if v6 {
			version = 6
		}
		if set.MatchesIPVersion(version) {
			*tproxied = *tproxied && added
		}
	}
	if st.table <= 0 {
		return fmt.Errorf("no free routing table for transparent proxying")
	}
	if st.udpPorts != "" && len(sources) == 0 && !routeSetDeviceGate(cfg, set).isWhitelist() && !set.HasSourceIPs() {
		return fmt.Errorf("the set routes UDP by port, yet no source interface, no source device and no source IP address limits it; without one its rule would take replies and connections that come in from the uplink, so nothing is installed")
	}
	if be.name() == backendNFTables {
		proxyNftPreflight()
		deleteNftRulesContaining(routeNftOutput, "@"+st.setV4)
		deleteNftRulesContaining(routeNftOutput, "@"+st.setV6)
	}
	if err := be.ensureChain(st.chainPre, true); err != nil {
		return err
	}
	if err := be.ensureChain(st.chainOut, true); err != nil {
		return err
	}
	superseded := []routeChainSnapshot{
		be.snapshotChainRules(st.chainPre, true),
		be.snapshotChainRules(st.chainOut, true),
	}
	listed := routeLocalGuardSwapLists(st.chainPre, nil)
	rebuilt := false
	appended := false
	defer func() {
		if !rebuilt {
			routeLocalGuardSwapLists(st.chainPre, listed)
		}
		for _, snap := range superseded {
			switch {
			case rebuilt:
				be.dropChainRules(snap)
			case appended:
				be.revertChainRules(snap)
			}
		}
	}()
	if cfg.Queue.IPv4Enabled {
		if err := be.ensureIPSet(st.setV4, false); err != nil {
			return err
		}
	}
	if cfg.Queue.IPv6Enabled {
		if err := be.ensureIPSet(st.setV6, true); err != nil {
			return err
		}
	}
	if err := routePrepareSourceIPs(be, cfg, set); err != nil {
		return err
	}

	appended = true
	gate := routeSetDeviceGate(cfg, set)
	routeWarnDeviceGate(set.Name, gate)
	sourceScoped := routeSetIsSourceScoped(set)
	routeSelfDialBypass(be, cfg, st.chainPre)
	be.addClaimedBypassRule(st.chainPre, st.mark)
	if err := routeSourceIPGuard(be, cfg, set, st.chainPre, "mangle"); err != nil {
		return err
	}
	routeAddBlacklistGate(be, "mangle", st.chainPre, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled, gate)
	routeAddLocalDestinationGuard(be, st.chainPre, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
	if !sourceScoped {
		routeSelfDialBypass(be, cfg, st.chainOut)
		be.addClaimedBypassRule(st.chainOut, 0)
		if guard, on := routeCollectedGuardOn(be, st, st.chainOut); on {
			if err := routeCollectedGuardFor(be, cfg, set, st, guard); err != nil {
				return err
			}
			be.addClaimedBypassRule(st.chainOut, 0)
		}
		routeAddProxyRouterTrafficGuard(be, cfg, st)
	}

	port, _ := portFromState(st)
	legacy := isLegacyIptBackend(be)

	udp := set.Routing.Upstream.UDP
	byAddress := st.udpPorts == ""

	switch be.name() {
	case backendNFTables:
		if byAddress && cfg.Queue.IPv4Enabled {
			addProxyDivertRuleNft(st.chainPre, false, st.setV4, st.mark, proxyModePorts(st.mode)...)
		}
		if byAddress && cfg.Queue.IPv6Enabled {
			addProxyDivertRuleNft(st.chainPre, true, st.setV6, st.mark, proxyModePorts(st.mode)...)
		}
		if err := routeCollectedGuard(be, cfg, set, st, st.chainPre); err != nil {
			return err
		}
		if byAddress && cfg.Queue.IPv4Enabled {
			tcp(false, addProxyTProxyRuleNft(st.chainPre, false, st.setV4, st.mark, port, sources, "tcp", proxyModePorts(st.mode)...))
			if st.quicReject {
				addQUICPassRuleNft(st.chainPre, false, st.setV4, sources)
			}
			if udp {
				addProxyTProxyRuleNft(st.chainPre, false, st.setV4, st.mark, port, sources, "udp", proxyModePorts(st.mode)...)
			}
		}
		if byAddress && cfg.Queue.IPv6Enabled {
			tcp(true, addProxyTProxyRuleNft(st.chainPre, true, st.setV6, st.mark, port, sources, "tcp", proxyModePorts(st.mode)...))
			if st.quicReject {
				addQUICPassRuleNft(st.chainPre, true, st.setV6, sources)
			}
			if udp {
				addProxyTProxyRuleNft(st.chainPre, true, st.setV6, st.mark, port, sources, "udp", proxyModePorts(st.mode)...)
			}
		}
		if byAddress && !sourceScoped {
			addProxyOutputMarkRulesNft(cfg, st)
		}
	default:
		proxyIptPreflight(legacy)
		if byAddress && cfg.Queue.IPv4Enabled {
			addProxyDivertRuleIpt(false, st.chainPre, st.setV4, st.mark, legacy, proxyModePorts(st.mode)...)
		}
		if byAddress && cfg.Queue.IPv6Enabled {
			addProxyDivertRuleIpt(true, st.chainPre, st.setV6, st.mark, legacy, proxyModePorts(st.mode)...)
		}
		if err := routeCollectedGuard(be, cfg, set, st, st.chainPre); err != nil {
			return err
		}
		if byAddress && cfg.Queue.IPv4Enabled {
			tcp(false, addProxyTProxyRuleIpt(false, st.chainPre, st.setV4, st.mark, port, sources, legacy, "tcp", proxyModePorts(st.mode)...))
			if st.quicReject {
				addQUICPassRuleIpt(false, st.chainPre, st.setV4, sources, legacy)
			}
			if udp {
				addProxyTProxyRuleIpt(false, st.chainPre, st.setV4, st.mark, port, sources, legacy, "udp", proxyModePorts(st.mode)...)
			}
			if !sourceScoped {
				addProxyOutputMarkRuleIpt(false, st.chainOut, st.setV4, st.mark, legacy, proxyModePorts(st.mode)...)
			}
		}
		if byAddress && cfg.Queue.IPv6Enabled {
			tcp(true, addProxyTProxyRuleIpt(true, st.chainPre, st.setV6, st.mark, port, sources, legacy, "tcp", proxyModePorts(st.mode)...))
			if st.quicReject {
				addQUICPassRuleIpt(true, st.chainPre, st.setV6, sources, legacy)
			}
			if udp {
				addProxyTProxyRuleIpt(true, st.chainPre, st.setV6, st.mark, port, sources, legacy, "udp", proxyModePorts(st.mode)...)
			}
			if !sourceScoped {
				addProxyOutputMarkRuleIpt(true, st.chainOut, st.setV6, st.mark, legacy, proxyModePorts(st.mode)...)
			}
		}
	}

	if err := addProxyUDPPortRules(be, cfg, st, port, sources); err != nil {
		return err
	}

	if routeWantsOutputJump(st) {
		be.ensureJumpRule("OUTPUT", st.chainOut, true, true)
	} else {
		be.deleteJumpRules("OUTPUT", st.chainOut, true)
	}
	routeEnsureGatedPreJump(be, st.chainPre, gate, routePreLoopMark(st, gate))
	addProxyInputAccept(be, st.mark)

	if sourceScoped {
		log.Infof("Routing [%s]: set '%s' is limited to source IP addresses, devices or interfaces, so traffic the router itself originates keeps using the normal route", be.name(), set.Name)
	}
	if st.udpPorts != "" {
		log.Infof("Routing [%s]: set '%s' has no destination target and routes by UDP port: the UDP its source IP addresses, devices or interfaces send to ports %s goes through the upstream whatever the address, %s",
			be.name(), set.Name, st.udpPorts, proxyUDPPortFamilies(cfg))
	}

	if st.quicReject {
		if err := routeEnsureQUICReject(be, cfg, st, gate, sources); err != nil {
			return err
		}
		if udp {
			log.Infof("Routing [%s]: set '%s' blocks QUIC: its UDP/%d to matched addresses is refused so clients fall back to TCP through the upstream, and its other UDP goes through the upstream",
				be.name(), set.Name, quicRejectPort)
		} else {
			log.Infof("Routing [%s]: set '%s' refuses QUIC (UDP/%d) to matched addresses so clients fall back to TCP through the upstream; enable 'Route UDP through upstream' if the proxy supports UDP ASSOCIATE",
				be.name(), set.Name, quicRejectPort)
		}
	}

	routeEnsureLocalDelivery(st.mark, st.table, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
	rebuilt = true
	return nil
}

const quicRejectPort = 443

func routeEnsureQUICReject(be routeBackend, cfg *config.Config, st routeState, gate routeDeviceGate, sources []string) error {
	out := routeQUICOutChain(st)
	chains := []string{st.chainQUIC}
	if out != "" {
		chains = append(chains, out)
	}
	switch be.name() {
	case backendNFTables:
		if err := ensureBlockBaseNft(); err != nil {
			return err
		}
		for _, chain := range chains {
			if err := be.ensureChain(chain, true); err != nil {
				return err
			}
		}
		if err := routeFillQUICChainNft(be, cfg, st, st.chainQUIC, gate, sources); err != nil {
			return err
		}
		ensureBlockJumpNft(routeNftBlockFwd, st.chainQUIC, gate)
		if out != "" {
			if err := routeFillQUICChainNft(be, cfg, st, out, routeDeviceGate{}, nil); err != nil {
				return err
			}
			ensureBlockJumpNft(routeNftBlockOut, out, routeDeviceGate{})
		}
	default:
		legacy := isLegacyIptBackend(be)
		for _, chain := range chains {
			if err := createBlockChainIpt(chain, legacy); err != nil {
				return err
			}
		}
		if err := routeFillQUICChainIpt(be, cfg, st, st.chainQUIC, gate, sources, legacy); err != nil {
			return err
		}
		ensureBlockJumpIpt("FORWARD", st.chainQUIC, legacy, true, gate)
		if out != "" {
			if err := routeFillQUICChainIpt(be, cfg, st, out, routeDeviceGate{}, nil, legacy); err != nil {
				return err
			}
			ensureBlockJumpIpt("OUTPUT", out, legacy, false, routeDeviceGate{})
		}
	}
	return nil
}

func routeQUICOutChain(st routeState) string {
	if !st.quicReject || !routeWantsOutputJump(st) {
		return ""
	}
	return st.chainQOut
}

func routeFillQUICChainNft(be routeBackend, cfg *config.Config, st routeState, chain string, gate routeDeviceGate, sources []string) error {
	be.flushChain(chain, true)
	routeSelfDialBypass(be, cfg, chain)
	if err := routeSourceIPGuard(be, cfg, cfg.GetSetById(st.setID), chain, "filter"); err != nil {
		return err
	}
	routeAddBlacklistGate(be, "filter", chain, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled, gate)
	if cfg.Queue.IPv4Enabled {
		addQUICRejectRuleNft(chain, false, st.setV4, sources)
	}
	if cfg.Queue.IPv6Enabled {
		addQUICRejectRuleNft(chain, true, st.setV6, sources)
	}
	return nil
}

func routeFillQUICChainIpt(be routeBackend, cfg *config.Config, st routeState, chain string, gate routeDeviceGate, sources []string, legacy bool) error {
	flushBlockChainIpt(chain, legacy)
	for _, m := range quicBypassMarks(cfg) {
		addQUICBypassRuleIpt(chain, m, legacy)
	}
	if err := routeSourceIPGuard(be, cfg, cfg.GetSetById(st.setID), chain, "filter"); err != nil {
		return err
	}
	routeAddBlacklistGate(be, "filter", chain, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled, gate)
	if cfg.Queue.IPv4Enabled {
		addQUICRejectRuleIpt(false, chain, st.setV4, sources, legacy)
	}
	if cfg.Queue.IPv6Enabled {
		addQUICRejectRuleIpt(true, chain, st.setV6, sources, legacy)
	}
	return nil
}

func routeCleanupQUICReject(be routeBackend, st routeState) {
	if !st.quicReject {
		return
	}
	routeDropQUICChain(be, st.chainQUIC, routeNftBlockFwd, "FORWARD")
	routeDropQUICChain(be, routeQUICOutChain(st), routeNftBlockOut, "OUTPUT")
}

func routeDropQUICChain(be routeBackend, chain, nftParent, iptParent string) {
	if chain == "" {
		return
	}
	switch be.name() {
	case backendNFTables:
		deleteNftJumpRules(routeNftTable, nftParent, chain)
		be.flushChain(chain, true)
		be.deleteChain(chain, true)
	default:
		legacy := isLegacyIptBackend(be)
		deleteBlockJumpIpt(iptParent, chain, legacy)
		flushDeleteBlockChainIpt(chain, legacy)
	}
}

func addQUICRejectRuleNft(chain string, v6 bool, setName string, sources []string) {
	addQUICRuleNft("routing: add quic reject "+chain, chain, v6, setName, sources,
		"reject", "with", "icmpx", "type", "port-unreachable")
}

func addQUICPassRuleNft(chain string, v6 bool, setName string, sources []string) {
	addQUICRuleNft("routing: add quic pass "+chain, chain, v6, setName, sources, "accept")
}

func addQUICRuleNft(op, chain string, v6 bool, setName string, sources []string, verdict ...string) {
	emit := func(sn, src string) {
		args := []string{"nft", "add", "rule", "inet", routeNftTable, chain}
		if src != "" {
			args = append(args, "iifname", fmt.Sprintf("%q", src))
		}
		if v6 {
			args = append(args, "meta", "l4proto", "udp", "ip6", "daddr", "@"+sn)
		} else {
			args = append(args, "ip", "protocol", "udp", "ip", "daddr", "@"+sn)
		}
		args = append(args, "udp", "dport", fmt.Sprintf("%d", quicRejectPort))
		runLogged(op, append(args, verdict...)...)
	}

	for _, sn := range []string{setName, routeNftDynSet(setName)} {
		if len(sources) == 0 {
			emit(sn, "")
			continue
		}
		for _, src := range sources {
			emit(sn, src)
		}
	}
}

// quicBypassMarks must stay equal to routeBypassMarks: the QUIC chain sits in
// the filter table and so has its own emitter, and the monitor checks it against
// the same list every other diverting chain is checked against.
func quicBypassMarks(cfg *config.Config) []uint32 {
	return routeBypassMarks(cfg)
}

func addQUICBypassRuleIpt(chain string, mark uint32, legacy bool) {
	markHex := fmt.Sprintf("0x%x/0x%x", mark, mark)
	for _, v6 := range []bool{false, true} {
		cmd := iptCmdFor(v6, legacy)
		if !hasBinary(cmd) {
			continue
		}
		runLogged("routing: add quic bypass "+chain,
			cmd, "-w", "-t", "filter", "-A", chain, "-m", "mark", "--mark", markHex, "-j", "RETURN")
	}
}

func addQUICRejectRuleIpt(v6 bool, chain, setName string, sources []string, legacy bool) {
	icmpReject := "icmp-port-unreachable"
	if v6 {
		icmpReject = "icmp6-port-unreachable"
	}
	addQUICRuleIpt("routing: add quic reject "+chain, v6, "filter", chain, setName, sources, legacy,
		"-j", "REJECT", "--reject-with", icmpReject)
}

func addQUICPassRuleIpt(v6 bool, chain, setName string, sources []string, legacy bool) {
	addQUICRuleIpt("routing: add quic pass "+chain, v6, "mangle", chain, setName, sources, legacy, "-j", "ACCEPT")
}

func addQUICRuleIpt(op string, v6 bool, table, chain, setName string, sources []string, legacy bool, target ...string) {
	cmd := iptCmdFor(v6, legacy)
	if !hasBinary(cmd) {
		return
	}

	emit := func(src string) {
		args := []string{cmd, "-w", "-t", table, "-A", chain}
		if src != "" {
			args = append(args, "-i", src)
		}
		args = append(args, "-p", "udp", "--dport", fmt.Sprintf("%d", quicRejectPort),
			"-m", "set", "--match-set", setName, "dst")
		runLogged(op, append(args, target...)...)
	}

	if len(sources) == 0 {
		emit("")
		return
	}
	for _, src := range sources {
		emit(src)
	}
}

func routeCleanupProxyRule(be routeBackend, st routeState, keepSets bool) {
	tableStr := fmt.Sprintf("%d", st.table)

	if hasBinary("ip") && st.table > 0 {
		routeDelRuleAllForms(st.mark, tableStr)
		routeDelSourceCheckRules(st.mark)
		if proxyActiveCount() <= 1 {
			runLogged("routing: delete proxy local route v4", "ip", "route", "del", "local", "0.0.0.0/0", "dev", "lo", "table", tableStr)
			runLogged("routing: delete proxy local route v6", "ip", "-6", "route", "del", "local", "::/0", "dev", "lo", "table", tableStr)
			proxyTableForget()
		}
	}

	removeProxyInputAccept(be, st.mark)
	routeCleanupQUICReject(be, st)
	be.deleteJumpRules("PREROUTING", st.chainPre, true)
	be.flushChain(st.chainPre, true)
	be.deleteChain(st.chainPre, true)
	routeLocalGuardSwapLists(st.chainPre, nil)

	if be.name() == backendNFTables {
		deleteNftRulesContaining(routeNftOutput, "@"+st.setV4)
		deleteNftRulesContaining(routeNftOutput, "@"+st.setV6)
	}
	be.deleteJumpRules("OUTPUT", st.chainOut, true)
	be.flushChain(st.chainOut, true)
	be.deleteChain(st.chainOut, true)

	routeDropSets(be, st, keepSets)
}

func routeEnsureLocalDelivery(mark uint32, table int, ipv4, ipv6 bool) {
	markStrMask := routeSetMarkRule(mark)
	tableStr := fmt.Sprintf("%d", table)
	prioStr := fmt.Sprintf("%d", proxyRulePriority)

	writeSysctl("/proc/sys/net/ipv4/conf/lo/rp_filter", "0")
	writeSysctl("/proc/sys/net/ipv4/conf/all/rp_filter", "2")

	if ipv4 {
		lines, read := routeRuleLines(routeFamily{name: "v4"})
		routeEnsureSourceCheckRule(mark, lines, read)
		if !read || !routeRuleInstalledAt(lines, mark, table, proxyRulePriority) {
			runLogged("routing: add ip rule v4 (proxy)", "ip", "rule", "add", "fwmark", markStrMask, "lookup", tableStr, "priority", prioStr)
		}
		runLogged("routing: add local route v4 (proxy)", "ip", "route", "replace", "local", "0.0.0.0/0", "dev", "lo", "table", tableStr)
	} else {
		routeDelRuleLoop(false, markStrMask, tableStr)
		routeDelSourceCheckRules(mark)
		runLogged("routing: delete local route v4 (proxy)", "ip", "route", "del", "local", "0.0.0.0/0", "dev", "lo", "table", tableStr)
	}
	if ipv6 {
		lines, read := routeRuleLines(routeFamily{name: "v6", flag: []string{"-6"}})
		if !read || !routeRuleInstalledAt(lines, mark, table, proxyRulePriority) {
			runLogged("routing: add ip rule v6 (proxy)", "ip", "-6", "rule", "add", "fwmark", markStrMask, "lookup", tableStr, "priority", prioStr)
		}
		runLogged("routing: add local route v6 (proxy)", "ip", "-6", "route", "replace", "local", "::/0", "dev", "lo", "table", tableStr)
	} else {
		routeDelRuleLoop(true, markStrMask, tableStr)
		runLogged("routing: delete local route v6 (proxy)", "ip", "-6", "route", "del", "local", "::/0", "dev", "lo", "table", tableStr)
	}
	routeDelStaleRuleForms(mark, tableStr)
}

var writeSysctl = writeSysctlExec

func writeSysctlExec(path, value string) {
	cur, err := os.ReadFile(path)
	if err == nil && strings.TrimSpace(string(cur)) == value {
		return
	}
	if err := os.WriteFile(path, []byte(value), 0644); err != nil {
		log.Tracef("routing: sysctl %s=%s failed: %v", path, value, err)
	}
}

func nftJumpHandles(table, parentChain, targetChain string) []string {
	out, err := run("nft", "-a", "list", "chain", "inet", table, parentChain)
	if err != nil {
		log.Tracef("routing: list nft chain inet %s %s failed: %v", table, parentChain, err)
		return nil
	}
	var handles []string
	for _, line := range strings.Split(out, "\n") {
		handleIdx := strings.LastIndex(line, "# handle ")
		if handleIdx == -1 {
			continue
		}
		if !strings.Contains(strings.TrimSpace(line[:handleIdx]), "jump "+targetChain) {
			continue
		}
		handle := strings.TrimSpace(line[handleIdx+len("# handle "):])
		if handle != "" {
			handles = append(handles, handle)
		}
	}
	return handles
}

func nftDropJumpHandles(table, parentChain string, handles []string) {
	for _, handle := range handles {
		runLogged("routing: delete superseded jump "+parentChain,
			"nft", "delete", "rule", "inet", table, parentChain, "handle", handle)
	}
}

func deleteNftJumpRules(table, parentChain, targetChain string) {
	out, err := run("nft", "-a", "list", "chain", "inet", table, parentChain)
	if err != nil {
		log.Tracef("routing: list nft chain inet %s %s failed: %v", table, parentChain, err)
		return
	}
	for _, line := range strings.Split(out, "\n") {
		handleIdx := strings.LastIndex(line, "# handle ")
		if handleIdx == -1 {
			continue
		}
		rule := strings.TrimSpace(line[:handleIdx])
		if !strings.Contains(rule, "jump "+targetChain) {
			continue
		}
		handle := strings.TrimSpace(line[handleIdx+len("# handle "):])
		if handle == "" {
			continue
		}
		runLogged("routing: delete leftover prerouting jump (proxy)",
			"nft", "delete", "rule", "inet", table, parentChain, "handle", handle)
	}
}

var (
	proxyOutMarkMu          sync.Mutex
	proxyOutMarkUnqualified = map[string]bool{}
)

func proxyOutMarkFallsBack(tool, out string) {
	proxyOutMarkMu.Lock()
	warned := proxyOutMarkUnqualified[tool]
	proxyOutMarkUnqualified[tool] = true
	proxyOutMarkMu.Unlock()
	if warned {
		return
	}
	log.Warnf("Routing: %s rejected the connection-direction match (%s), so replies the router's own services send to an address a proxy set matches are marked for the upstream as well",
		tool, strings.TrimSpace(out))
}

func proxyOutMarkForget() {
	proxyOutMarkMu.Lock()
	proxyOutMarkUnqualified = map[string]bool{}
	proxyOutMarkMu.Unlock()
}

func addProxyOutputMarkRulesNft(cfg *config.Config, st routeState) {
	markHex := fmt.Sprintf("0x%x", st.mark|config.RouterOwnProxyMarkBit)
	emit := func(proto []string, field, sn string) {
		head := append([]string{"nft", "add", "rule", "inet", routeNftTable, st.chainOut}, proto...)
		head = append(head, proxyNftPorts(proxyModePorts(st.mode))...)
		tail := []string{field, "daddr", "@" + sn, "meta", "mark", "set", markHex}
		proxyOutMarkMu.Lock()
		unqualified := proxyOutMarkUnqualified["nft"]
		proxyOutMarkMu.Unlock()
		if !unqualified {
			args := append(append(append([]string{}, head...), "ct", "direction", "original"), tail...)
			out, err := run(args...)
			if err == nil {
				return
			}
			proxyOutMarkFallsBack("nft", out)
		}
		runLogged("routing: add output mark rule (proxy)", append(head, tail...)...)
	}
	if cfg.Queue.IPv4Enabled {
		for _, sn := range []string{st.setV4, routeNftDynSet(st.setV4)} {
			emit([]string{"ip", "protocol", "tcp"}, "ip", sn)
		}
	}
	if cfg.Queue.IPv6Enabled {
		for _, sn := range []string{st.setV6, routeNftDynSet(st.setV6)} {
			emit([]string{"meta", "l4proto", "tcp"}, "ip6", sn)
		}
	}
}

func deleteNftRulesContaining(chain, substr string) {
	out, err := run("nft", "-a", "list", "chain", "inet", routeNftTable, chain)
	if err != nil {
		return
	}
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, substr) {
			continue
		}
		idx := strings.LastIndex(line, "# handle ")
		if idx < 0 {
			continue
		}
		handle := strings.TrimSpace(line[idx+len("# handle "):])
		if handle == "" {
			continue
		}
		runLogged("routing: delete nft rule by handle",
			"nft", "delete", "rule", "inet", routeNftTable, chain, "handle", handle)
	}
}

func addProxyOutputMarkRuleIpt(v6 bool, chain, setName string, mark uint32, legacy bool, ports ...int) {
	cmd := backendIPTables
	if v6 {
		cmd = backendIP6Tables
	}
	if legacy {
		if v6 {
			cmd = backendIP6TablesLegacy
		} else {
			cmd = backendIPTablesLegacy
		}
	}
	if !hasBinary(cmd) {
		return
	}
	markHex := fmt.Sprintf("0x%x/0x%x", mark|config.RouterOwnProxyMarkBit, routeProxyMarkMask)
	tail := append(proxyIptPorts(ports), "-m", "set", "--match-set", setName, "dst", "-j", "MARK", "--set-mark", markHex)
	proxyOutMarkMu.Lock()
	unqualified := proxyOutMarkUnqualified[cmd]
	proxyOutMarkMu.Unlock()
	if !unqualified {
		args := append([]string{cmd, "-w", "-t", "mangle", "-A", chain, "-p", "tcp", "-m", "conntrack", "--ctdir", "ORIGINAL"}, tail...)
		out, err := run(args...)
		if err == nil {
			return
		}
		proxyOutMarkFallsBack(cmd, out)
	}
	runLogged("routing: add output mark rule "+chain,
		append([]string{cmd, "-w", "-t", "mangle", "-A", chain, "-p", "tcp"}, tail...)...)
}

func addProxyDivertRuleIpt(v6 bool, chain, setName string, mark uint32, legacy bool, ports ...int) {
	cmd := backendIPTables
	if v6 {
		cmd = backendIP6Tables
	}
	if legacy {
		if v6 {
			cmd = backendIP6TablesLegacy
		} else {
			cmd = backendIPTablesLegacy
		}
	}
	if !hasBinary(cmd) {
		return
	}
	markHex := fmt.Sprintf("0x%x/0x%x", mark, routeProxyMarkMask)
	base := append([]string{cmd, "-w", "-t", "mangle", "-A", chain, "-p", "tcp"}, proxyIptPorts(ports)...)
	runLogged("routing: add divert mark "+chain, append(append([]string{}, base...),
		"-m", "socket", "--transparent",
		"-m", "set", "--match-set", setName, "dst",
		"-j", "MARK", "--set-mark", markHex)...)
	runLogged("routing: add divert accept "+chain, append(append([]string{}, base...),
		"-m", "socket", "--transparent",
		"-m", "set", "--match-set", setName, "dst",
		"-j", "ACCEPT")...)
}

func addProxyDivertRuleNft(chain string, v6 bool, setName string, mark uint32, ports ...int) {
	markHex := fmt.Sprintf("0x%x", mark)
	emit := func(sn string) {
		args := []string{"add", "rule", "inet", routeNftTable, chain}
		if v6 {
			args = append(args, "meta", "l4proto", "tcp", "ip6", "daddr", "@"+sn)
		} else {
			args = append(args, "ip", "protocol", "tcp", "ip", "daddr", "@"+sn)
		}
		args = append(args, proxyNftPorts(ports)...)
		args = append(args, "socket", "transparent", "1", "meta", "mark", "set", markHex, "accept")
		runLogged("routing: add divert "+chain, append([]string{"nft"}, args...)...)
	}
	emit(setName)
	emit(routeNftDynSet(setName))
}

func addProxyInputAccept(be routeBackend, mark uint32) {
	markHex := fmt.Sprintf("0x%x/0x%x", mark, mark)
	if be.name() == backendNFTables {
		removeProxyInputAcceptNft(mark)
		table, chain, ok := proxyInputChain()
		if !ok {
			log.Tracef("routing: no nft input filter chain found (tried inet fw4, inet filter); skipping input accept rule")
			return
		}
		runLogged("routing: add input accept (proxy)",
			"nft", "insert", "rule", "inet", table, chain,
			"meta", "mark", "&", fmt.Sprintf("0x%x", mark), "==", fmt.Sprintf("0x%x", mark), "accept")
		return
	}
	for _, fam := range []string{backendIPTables, backendIP6Tables, backendIPTablesLegacy, backendIP6TablesLegacy} {
		if !hasBinary(fam) {
			continue
		}
		for _, table := range proxyInputAcceptTables() {
			for i := 0; i < 100; i++ {
				if _, err := run(fam, "-w", "-t", table, "-D", "INPUT", "-m", "mark", "--mark", markHex, "-j", "ACCEPT"); err != nil {
					break
				}
			}
			runLogged("routing: add input accept (proxy) "+fam+" "+table,
				fam, "-w", "-t", table, "-I", "INPUT", proxyInputAcceptSlot(fam, table), "-m", "mark", "--mark", markHex, "-j", "ACCEPT")
		}
	}
}

func proxyInputAcceptTables() []string {
	return []string{"filter", "mangle"}
}

func proxyInputAcceptSlot(fam, table string) string {
	if table != "mangle" {
		return "1"
	}
	slot := 1
	for _, n := range iptJumpLineNumbers(fam, table, "INPUT", func(target string) bool { return target == iptDNSCopyChainName }) {
		if n != slot {
			break
		}
		slot++
	}
	return strconv.Itoa(slot)
}

func removeProxyInputAcceptNft(mark uint32) {
	for _, c := range [][2]string{{"filter", "input"}, {"fw4", "input"}} {
		table, chain := c[0], c[1]
		out, err := run("nft", "-a", "list", "chain", "inet", table, chain)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(out, "\n") {
			m, verb, ok := nftParseMarkRule(line)
			if !ok || verb != "accept" || m != mark {
				continue
			}
			handle := nftHandleFromLine(line)
			if handle == "" {
				continue
			}
			runLogged("routing: delete input accept (proxy)",
				"nft", "delete", "rule", "inet", table, chain, "handle", handle)
		}
	}
}

func sweepProxyInputAcceptsNft() {
	for _, c := range [][2]string{{"filter", "input"}, {"fw4", "input"}} {
		table, chain := c[0], c[1]
		out, err := run("nft", "-a", "list", "chain", "inet", table, chain)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(out, "\n") {
			m, verb, ok := nftParseMarkRule(line)
			if !ok || verb != "accept" || !tproxy.InMarkRange(m) {
				continue
			}
			handle := nftHandleFromLine(line)
			if handle == "" {
				continue
			}
			runLogged("routing: sweep input accept (proxy)",
				"nft", "delete", "rule", "inet", table, chain, "handle", handle)
		}
	}
}

func sweepProxyInputAcceptsIpt(cmd string) {
	for _, table := range proxyInputAcceptTables() {
		iptDeleteListedLines(cmd, table, "INPUT", func(line string) bool {
			fields := strings.Fields(line)
			if len(fields) < 2 || fields[1] != "ACCEPT" || !strings.Contains(line, "mark match") {
				return false
			}
			m, ok := iptMarkFromRule(line)
			return ok && tproxy.InMarkRange(m)
		})
	}
}

func iptMarkFromRule(line string) (uint32, bool) {
	for _, f := range strings.Fields(line) {
		parts := strings.Split(f, "/")
		if len(parts) != 2 {
			continue
		}
		a, errA := strconv.ParseUint(strings.TrimPrefix(parts[0], "0x"), 16, 32)
		b, errB := strconv.ParseUint(strings.TrimPrefix(parts[1], "0x"), 16, 32)
		if errA != nil || errB != nil || a != b {
			continue
		}
		return uint32(a), true
	}
	return 0, false
}

func removeProxyInputAccept(be routeBackend, mark uint32) {
	markHex := fmt.Sprintf("0x%x/0x%x", mark, mark)
	if be.name() == backendNFTables {
		removeProxyInputAcceptNft(mark)
		return
	}
	for _, fam := range []string{backendIPTables, backendIP6Tables, backendIPTablesLegacy, backendIP6TablesLegacy} {
		if !hasBinary(fam) {
			continue
		}
		for _, table := range proxyInputAcceptTables() {
			for i := 0; i < 100; i++ {
				if _, err := run(fam, "-w", "-t", table, "-D", "INPUT", "-m", "mark", "--mark", markHex, "-j", "ACCEPT"); err != nil {
					break
				}
			}
		}
	}
}

func addProxyTProxyRuleNft(chain string, v6 bool, setName string, mark uint32, port int, sources []string, proto string, ports ...int) bool {
	markHex := fmt.Sprintf("0x%x", mark)
	portStr := fmt.Sprintf(":%d", port)

	added := true
	emit := func(sn, src string) {
		args := append([]string{"add", "rule", "inet", routeNftTable, chain}, proxyNftPorts(ports)...)
		if src != "" {
			args = append(args, "iifname", fmt.Sprintf("%q", src))
		}
		if v6 {
			args = append(args,
				"meta", "l4proto", proto,
				"ip6", "daddr", "@"+sn,
				"meta", "mark", "set", markHex,
				"tproxy", "ip6", "to", portStr,
				"accept",
			)
		} else {
			args = append(args,
				"ip", "protocol", proto,
				"ip", "daddr", "@"+sn,
				"meta", "mark", "set", markHex,
				"tproxy", "ip", "to", portStr,
				"accept",
			)
		}
		added = runLogged("routing: add tproxy rule "+chain, append([]string{"nft"}, args...)...) && added
	}

	for _, sn := range []string{setName, routeNftDynSet(setName)} {
		if len(sources) == 0 {
			emit(sn, "")
			continue
		}
		for _, src := range sources {
			emit(sn, src)
		}
	}
	return added
}

func addProxyTProxyRuleIpt(v6 bool, chain, setName string, mark uint32, port int, sources []string, legacy bool, proto string, ports ...int) bool {
	cmd := backendIPTables
	if v6 {
		cmd = backendIP6Tables
	}
	if legacy {
		if v6 {
			cmd = backendIP6TablesLegacy
		} else {
			cmd = backendIPTablesLegacy
		}
	}
	if !hasBinary(cmd) {
		return true
	}
	markHex := fmt.Sprintf("0x%x/0x%x", mark, routeProxyMarkMask)

	added := true
	emit := func(src string) {
		args := []string{cmd, "-w", "-t", "mangle", "-A", chain, "-p", proto}
		args = append(args, proxyIptPorts(ports)...)
		if src != "" {
			args = append(args, "-i", src)
		}
		args = append(args,
			"-m", "set", "--match-set", setName, "dst",
			"-j", "TPROXY",
			"--tproxy-mark", markHex,
			"--on-port", fmt.Sprintf("%d", port),
		)
		added = runLogged("routing: add tproxy rule "+chain, args...) && added
	}

	if len(sources) == 0 {
		emit("")
		return added
	}
	for _, src := range sources {
		emit(src)
	}
	return added
}

func portFromState(st routeState) (int, bool) {
	if st.tproxyPort > 0 {
		return st.tproxyPort, true
	}
	return tproxy.PortFor(st.mark), false
}

func isLegacyIptBackend(be routeBackend) bool {
	if ipt, ok := be.(*routeIptBackend); ok {
		return ipt.legacy
	}
	return false
}

func proxyModePorts(mode string) []int {
	if mode == config.RoutingModeWSReuse {
		return []int{443}
	}
	return nil
}

func proxyIptPorts(ports []int) []string {
	if len(ports) == 0 {
		return nil
	}
	return []string{"--dport", fmt.Sprint(ports[0])}
}

func proxyNftPorts(ports []int) []string {
	if len(ports) == 0 {
		return nil
	}
	return []string{"tcp", "dport", fmt.Sprint(ports[0])}
}

func proxyRouterRateGuard(be routeBackend, st routeState, v6 bool, setName string) bool {
	if st.mode != config.RoutingModeWSReuse {
		return be.addRouterTrafficGuard(st.chainOut, v6, setName, st.mark)
	}
	guard, ok := be.(interface {
		addRouterTrafficGuardForPort(string, bool, string, uint32, int) bool
	})
	return ok && guard.addRouterTrafficGuardForPort(st.chainOut, v6, setName, st.mark, 443)
}
