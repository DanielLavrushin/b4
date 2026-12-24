package tables

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

type Monitor struct {
	configView func(*config.Config) *config.Config
	cfgPtr     *atomic.Pointer[config.Config]
	stop       chan struct{}
	wg         sync.WaitGroup
	interval   time.Duration
	backend    string
	tun        bool
	tunLost    tunRuleParts
	lost       bool

	started      bool
	pendingApply *config.Config
	kick         chan struct{}
	kickSettle   time.Duration
	startDelay   time.Duration
	tickFn       func(requested bool) bool

	ifaceStateMu sync.Mutex
	ifaceState   map[string]ifaceSnapshot
	egressIPHere map[string]bool

	linkWatcher *linkWatcher
}

type ifaceSnapshot struct {
	v4 string
	v6 string
}

var (
	dnsResponsePortMatch = "sport 53"
	dnsRequestPortMatch  = "dport 53"
)

const (
	monitorKickSettle = 3 * time.Second
	monitorStartDelay = 5 * time.Second
)

func NewMonitor(cfgPtr *atomic.Pointer[config.Config], view ...func(*config.Config) *config.Config) *Monitor {
	cfg := cfgPtr.Load()
	tun := cfg.Queue.Mode == "tun"
	interval := time.Duration(cfg.System.Tables.MonitorInterval) * time.Second
	if interval < time.Second {
		interval = 10 * time.Second
	}
	if tun && interval < tunMonitorFloor {
		interval = tunMonitorFloor
	}

	m := &Monitor{
		cfgPtr:       cfgPtr,
		stop:         make(chan struct{}),
		interval:     interval,
		backend:      detectFirewallBackend(cfg),
		tun:          tun,
		kick:         make(chan struct{}, 1),
		kickSettle:   monitorKickSettle,
		startDelay:   monitorStartDelay,
		ifaceState:   make(map[string]ifaceSnapshot),
		egressIPHere: make(map[string]bool),
	}
	if len(view) > 0 {
		m.configView = view[0]
	}
	m.linkWatcher = newLinkWatcher(cfgPtr, m.configView)
	m.tickFn = m.tick
	return m
}

func (m *Monitor) Kick() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

func (m *Monitor) Start() {
	if m.started {
		return
	}
	cfg := m.config()
	if cfg.System.Tables.SkipSetup || (cfg.System.Tables.MonitorInterval <= 0 && !m.tun) {
		log.Infof("Tables monitor disabled")
		return
	}

	m.started = true
	noteMonitorRunning(m.interval)
	m.wg.Add(1)
	go m.monitorLoop()
	if m.tun {
		log.Infof("Started tables monitor for TUN mode: masquerade, MSS clamp, DSCP stamp, DNS over TCP redirect and routing rules (backend: %s, interval: %v)", m.backend, m.interval)
	} else {
		log.Infof("Started tables monitor (backend: %s, interval: %v)", m.backend, m.interval)
	}

	if m.linkWatcher != nil {
		if err := m.linkWatcher.Start(); err != nil {
			log.Warnf("Link watcher failed to start, falling back to periodic monitoring only: %v", err)
			m.linkWatcher = nil
		} else {
			log.Infof("Started link watcher (RTNETLINK RTMGRP_LINK)")
		}
	}
}

func (m *Monitor) Stop() {
	if !m.started {
		return
	}

	if m.linkWatcher != nil {
		m.linkWatcher.Stop()
	}
	close(m.stop)
	m.wg.Wait()
	m.started = false
	noteMonitorStopped()
	log.Infof("Stopped tables monitor")
}

func (m *Monitor) monitorLoop() {
	defer m.wg.Done()

	select {
	case <-m.stop:
		return
	case <-time.After(m.startDelay):
	}

	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()

	m.snapshotRoutingIfaces(m.config())

	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			m.tickFn(false)
		case <-m.kick:
			if !m.settleKicks() {
				return
			}
			if !m.tickFn(true) {
				log.Infof("Tables rules re-checked on request, all present")
			}
		}
	}
}

func (m *Monitor) settleKicks() bool {
	timer := time.NewTimer(m.kickSettle)
	defer timer.Stop()
	for {
		select {
		case <-m.stop:
			return false
		case <-m.kick:
			if !timer.Stop() {
				<-timer.C
			}
			timer.Reset(m.kickSettle)
		case <-timer.C:
			return true
		}
	}
}

func (m *Monitor) tick(requested bool) bool {
	rulesMu.Lock()
	defer rulesMu.Unlock()
	defer noteRulesChecked()
	m.lost = false
	_, restored := m.ensureRulesLocked(requested)
	if ensureDSCPLocked(m.config(), requested) {
		m.lost = true
		restored = true
	}
	acted := m.reconcileRouting(restored)
	if m.lost {
		noteRulesRestore()
	}
	return acted
}

func (m *Monitor) reconcileRouting(restored bool) bool {
	routePhaseMu.Lock()
	if pending := routingSyncRetryConfig(); pending != nil && pending != routingSyncedConfig() {
		log.Tracef("Monitor: a newer routing configuration is waiting to be retried, leaving routing alone this tick")
		routePhaseMu.Unlock()
		return restored
	}
	cfg := routingSyncedConfig()
	if cfg == nil {
		cfg = m.config()
	}

	if m.routingIfacesChanged(cfg) {
		log.Warnf("Routing interface change detected, resyncing routing rules...")
		routingForceResync(cfg)
		m.snapshotRoutingIfaces(cfg)
		routePhaseMu.Unlock()
		log.Tracef("Routing rules resynced after interface change")
		return true
	}
	if routeLocalGuardListsMoved() {
		log.Infof("Routing: this router's addresses changed while the address-type match is unavailable, so the sets that list those addresses are out of date; rebuilding the routing rules")
		routingForceResync(cfg)
		m.snapshotRoutingIfaces(cfg)
		routePhaseMu.Unlock()
		return true
	}
	if routeTunnelPortsToRebuild() {
		log.Infof("Routing: a link that a set routes into now reads as WireGuard or AmneziaWG, or has another listen port, and the set's rules were not built for that; rebuilding them")
		routingSyncConfig(cfg)
		m.snapshotRoutingIfaces(cfg)
		routePhaseMu.Unlock()
		return true
	}
	if !RoutingRulesPresent(cfg) {
		log.Warnf("Routing rules missing, restoring...")
		m.lost = true
		routingForceResync(cfg)
		m.snapshotRoutingIfaces(cfg)
		routePhaseMu.Unlock()
		log.Infof("Routing rules restored successfully")
		return true
	}
	RoutingReconcilePolicyRules(cfg)
	RoutingEnsureJumpPrecedence(cfg)
	routePhaseMu.Unlock()

	RoutingCheckBridgeNetfilter()
	RoutingPeriodicReResolve(cfg)
	return restored
}

func (m *Monitor) checkRules(cfg *config.Config) bool {
	if m.tun {
		return m.checkTUNRules()
	}
	if m.firewallBackend() == backendNFTables {
		return m.checkNFTablesRules(cfg)
	}
	return m.checkIPTablesRules(cfg)
}

func iptListingQueuesTCP(listing, chain string) bool {
	for _, line := range strings.Split(listing, "\n") {
		if skipQueueLine(line) {
			continue
		}
		if iptLineHasTokens(line, []string{"-A", chain}) && iptLineHasTokens(line, []string{"-p", "tcp"}) && iptLineHasTokens(line, []string{"-j", "NFQUEUE"}) {
			return true
		}
	}
	return false
}

const dupQueueSetPrefix = "b4_dup_v"

func skipQueueLine(line string) bool {
	return strings.Contains(line, dupQueueSetPrefix)
}

func iptListingQueuesUDP(listing, chain string) bool {
	for _, line := range strings.Split(listing, "\n") {
		if skipQueueLine(line) {
			continue
		}
		if iptLineHasTokens(line, []string{"-A", chain}) && iptLineHasTokens(line, []string{"-p", "udp"}) && iptLineHasTokens(line, []string{"-j", "NFQUEUE"}) {
			return true
		}
	}
	return false
}

func captureQueueRulesMissing(cfg *config.Config, tcp, udp bool) bool {
	if !tcp {
		return true
	}
	return len(cfg.CollectUDPPorts()) > 0 && !udp
}

func nftListingQueues(listing, proto string) bool {
	for _, line := range strings.Split(listing, "\n") {
		if skipQueueLine(line) {
			continue
		}
		if strings.Contains(line, proto) && strings.Contains(line, "queue") {
			return true
		}
	}
	return false
}

func (m *Monitor) probeRefusedBinaries(cfg *config.Config, requested bool) {
	if !requested && time.Since(refusedProbedAt) < refusedProbeInterval {
		return
	}
	for bin, refused := range refusedBinaries {
		if !refused {
			continue
		}
		refusedProbedAt = time.Now()
		loadKernelModuleList("nfnetlink_queue", "xt_NFQUEUE", "xt_connbytes")
		im := NewIPTablesManager(cfg, m.firewallBackend() == backendIPTablesLegacy)
		refusedBinaries[bin] = im.checkNFQueueSupport(bin) != nil || im.checkConnbytesSupport(bin) != nil
	}
}

func (m *Monitor) checkIPTablesRules(cfg *config.Config) bool {
	legacy := m.firewallBackend() == backendIPTablesLegacy
	ipt4 := backendIPTables
	ipt6 := backendIP6Tables
	if legacy {
		ipt4 = backendIPTablesLegacy
		ipt6 = backendIP6TablesLegacy
	}
	ipts := []string{}
	if cfg.Queue.IPv4Enabled && hasBinary(ipt4) && !refusedBinaries[ipt4] {
		ipts = append(ipts, ipt4)
	}
	if cfg.Queue.IPv6Enabled && hasBinary(ipt6) && !refusedBinaries[ipt6] {
		ipts = append(ipts, ipt6)
	}
	if len(ipts) == 0 {
		return true
	}

	ownMark := iptOwnPacketMark(cfg.Queue.Mark)
	for _, ipt := range ipts {
		capture, err := run(ipt, "-w", "-t", "mangle", "-S", iptChainName)
		if err != nil {
			log.Tracef("Monitor: B4 chain missing")
			return false
		}
		if !iptListingHasMarkReturn(capture, iptChainName, ownMark) {
			log.Tracef("Monitor: B4's return for b4's own packets (mark %s) missing", ownMark)
			return false
		}
		tcpQueued := iptListingQueuesTCP(capture, iptChainName)
		udpQueued := iptListingQueuesUDP(capture, iptChainName)
		if captureQueueRulesMissing(cfg, tcpQueued, udpQueued) {
			log.Tracef("Monitor: %s lost its queue rules (tcp=%v, udp=%v), so no strategy runs at all", iptChainName, tcpQueued, udpQueued)
			return false
		}

		if gate := routeDeviceGateFor(cfg); gate.enabled {
			if _, err := run(ipt, "-w", "-t", "mangle", "-C", "FORWARD", "-j", iptForwardChainName); err != nil {
				log.Tracef("Monitor: FORWARD->%s rule missing", iptForwardChainName)
				return false
			}
			if routeGatedJumpCount(gate, 0, ipt == ipt6) > 0 {
				fwd, err := run(ipt, "-w", "-t", "mangle", "-S", iptForwardChainName)
				if err != nil || !iptListingJumpsTo(fwd, iptChainName) {
					log.Tracef("Monitor: %s->B4 rule missing", iptForwardChainName)
					return false
				}
			}
		} else {
			if _, err := run(ipt, "-w", "-t", "mangle", "-C", "POSTROUTING", "-j", "B4"); err != nil {
				log.Tracef("Monitor: POSTROUTING->B4 rule missing")
				return false
			}
		}

		if _, err := run(ipt, "-w", "-t", "mangle", "-S", "B4_PREROUTING"); err != nil {
			log.Tracef("Monitor: B4_PREROUTING chain missing")
			return false
		}
		if _, err := run(ipt, "-w", "-t", "mangle", "-C", "PREROUTING", "-j", "B4_PREROUTING"); err != nil {
			log.Tracef("Monitor: PREROUTING->B4_PREROUTING jump missing")
			return false
		}
		out, _ := run(ipt, "-w", "-t", "mangle", "-S", "B4_PREROUTING")
		placement := dnsQueryPlacementOf(ipt)
		hasDNSResponse := strings.Contains(out, dnsResponsePortMatch) && strings.Contains(out, "NFQUEUE")
		hasDNSRequest := placement != dnsHeldMangle || (strings.Contains(out, dnsRequestPortMatch) && strings.Contains(out, "NFQUEUE"))
		hasTCP := iptListingQueuesTCP(out, "B4_PREROUTING")
		if !hasDNSResponse || !hasDNSRequest || !hasTCP {
			log.Tracef("Monitor: B4_PREROUTING rules missing (dnsReq=%v, dnsResp=%v, tcp=%v)", hasDNSRequest, hasDNSResponse, hasTCP)
			return false
		}
		switch placement {
		case dnsHeldRaw:
			if !iptRawDNSQueuePresent(ipt, ownMark) {
				log.Tracef("Monitor: raw table DNS query rules missing (%s chain, its return for b4's own packets, or its PREROUTING/OUTPUT jumps)", iptRawChainName)
				return false
			}
		case dnsCopied:
			if DNSQueryCopyAliveFunc == nil || !DNSQueryCopyAliveFunc() {
				log.Tracef("Monitor: the NFLOG listener for DNS query copies is not running")
				return false
			}
			if !iptDNSCopyPresent(ipt, uint16(dnsCopyGroup.Load()), ownMark) {
				log.Tracef("Monitor: DNS query copy rules missing (%s chain, its return for b4's own packets, or its INPUT/FORWARD/OUTPUT jumps)", iptDNSCopyChainName)
				return false
			}
		}

		markHex := fmt.Sprintf("0x%x", cfg.Queue.Mark)
		if cfg.Queue.Mark == 0 {
			markHex = "0x8000"
		}

		out, _ = run(ipt, "-w", "-t", "mangle", "-S", "OUTPUT")
		if !strings.Contains(out, dnsResponsePortMatch) || !strings.Contains(out, "NFQUEUE") {
			log.Tracef("Monitor: OUTPUT DNS response rule missing")
			return false
		}
		if !strings.Contains(out, markHex) {
			log.Tracef("Monitor: OUTPUT mark accept rule missing")
			return false
		}
		if queueJumpsFromForward(cfg) {
			if _, err := run(ipt, "-w", "-t", "mangle", "-C", "OUTPUT", "-j", iptChainName); err != nil {
				log.Tracef("Monitor: OUTPUT->B4 jump rule missing")
				return false
			}
		}

		if cfg.System.Tables.Masquerade.Enabled {
			postOut, _ := run(ipt, "-w", "-t", "nat", "-S", "POSTROUTING")
			masqOut, _ := run(ipt, "-w", "-t", "nat", "-S", masqChainName)
			if !masqueradeRulesPresent(postOut, masqOut) {
				log.Tracef("Monitor: masquerade rules missing (POSTROUTING jump or %s chain)", masqChainName)
				return false
			}
		}

		if dnsTCPEnabledFamily(cfg, ipt == ipt6) && hasNATRedirectSupport(ipt, cfg.DNSTCPListenPort()) {
			if !dnsTCPRulesPresent(ipt, cfg) {
				log.Tracef("Monitor[%s]: DNS-over-TCP redirect rules missing (PREROUTING/OUTPUT jump, %s chain or its return for b4's own connections)", ipt, dnsTCPChainName)
				return false
			}
		}

		global, _ := cfg.HasGlobalMSSClamp()
		deviceClamps := cfg.CollectDeviceMSSClamps()
		if global || len(deviceClamps) > 0 {
			out, _ := run(ipt, "-w", "-t", "mangle", "-S", "OUTPUT")
			fwdOut, _ := run(ipt, "-w", "-t", "mangle", "-S", "FORWARD")
			if !strings.Contains(out, "TCPMSS") && !strings.Contains(fwdOut, "TCPMSS") {
				log.Tracef("Monitor: MSS clamp rule missing")
				return false
			}
		}
	}

	for _, v6 := range []bool{false, true} {
		ipt := ipt4
		if v6 {
			ipt = ipt6
		}
		if !cfg.ECHOnlyFamily(v6) || !hasBinary(ipt) || !echOnlyDNSUsable(ipt) {
			continue
		}
		if !iptECHOnlyDNSPresent(ipt) {
			log.Tracef("Monitor[%s]: the rules that queue %s DNS answers to remove ECH keys are missing", ipt, familyLabel(v6))
			return false
		}
		if dnsTCPEnabledFamily(cfg, v6) && hasNATRedirectSupport(ipt, cfg.DNSTCPListenPort()) && !dnsTCPRulesPresent(ipt, cfg) {
			log.Tracef("Monitor[%s]: DNS-over-TCP redirect rules missing (PREROUTING/OUTPUT jump, %s chain or its return for b4's own connections)", ipt, dnsTCPChainName)
			return false
		}
	}

	return iptCaptureCollectedRulesPresent()
}

func (m *Monitor) checkNFTablesRules(cfg *config.Config) bool {
	nft := NewNFTablesManager(cfg)

	if !nft.tableExists() {
		log.Tracef("Monitor: nftables table missing")
		return false
	}

	if !nft.chainExists(nftChainName) {
		log.Tracef("Monitor: b4_chain missing")
		return false
	}

	captureChain, _ := nft.runNft("list", "chain", "inet", nftTableName, nftChainName)
	nftTCPQueued := nftListingQueues(captureChain, "tcp")
	nftUDPQueued := nftListingQueues(captureChain, "udp")
	if captureQueueRulesMissing(cfg, nftTCPQueued, nftUDPQueued) {
		log.Tracef("Monitor: %s lost its queue rules (tcp=%v, udp=%v), so no strategy runs at all", nftChainName, nftTCPQueued, nftUDPQueued)
		return false
	}

	if queueJumpsFromForward(cfg) {
		if !nft.chainExists("forward") {
			log.Tracef("Monitor: forward chain missing")
			return false
		}
		out, _ := nft.runNft("list", "chain", "inet", nftTableName, "forward")
		if !strings.Contains(out, nftChainName) {
			log.Tracef("Monitor: forward->b4_chain jump missing")
			return false
		}
	} else {
		if !nft.chainExists("postrouting") {
			log.Tracef("Monitor: postrouting chain missing")
			return false
		}
		out, _ := nft.runNft("list", "chain", "inet", nftTableName, "postrouting")
		if !strings.Contains(out, nftChainName) {
			log.Tracef("Monitor: postrouting->b4_chain jump missing")
			return false
		}
	}

	if !nft.chainExists("prerouting") {
		log.Tracef("Monitor: prerouting chain missing")
		return false
	}
	out, _ := nft.runNft("list", "chain", "inet", nftTableName, "prerouting")
	fromRaw := dnsQueryPlacementOf(backendNFTables) == dnsHeldRaw
	hasDNSResponse := strings.Contains(out, dnsResponsePortMatch) && strings.Contains(out, "queue")
	hasDNSRequest := fromRaw || (strings.Contains(out, dnsRequestPortMatch) && strings.Contains(out, "queue"))
	hasTCP := strings.Contains(out, "tcp sport") && strings.Contains(out, "queue")
	if !hasDNSResponse || !hasDNSRequest || !hasTCP {
		log.Tracef("Monitor: prerouting rules missing (dnsReq=%v, dnsResp=%v, tcp=%v)", hasDNSRequest, hasDNSResponse, hasTCP)
		return false
	}
	if fromRaw && !nft.dnsQueryQueueChainsPresent() {
		log.Tracef("Monitor: DNS query chains missing (%s, %s)", nftRawPreChain, nftRawOutChain)
		return false
	}

	if !nft.chainExists("output") {
		log.Tracef("Monitor: output chain missing")
		return false
	}

	out, _ = nft.runNft("list", "chain", "inet", nftTableName, "output")
	if !strings.Contains(out, dnsResponsePortMatch) || !strings.Contains(out, "queue") {
		log.Tracef("Monitor: output DNS response rule missing")
		return false
	}
	if !strings.Contains(out, "accept") {
		log.Tracef("Monitor: output mark accept rule missing")
		return false
	}
	if queueJumpsFromForward(cfg) && !strings.Contains(out, nftChainName) {
		log.Tracef("Monitor: output->b4_chain jump missing")
		return false
	}

	if family, _ := echOnlyNfproto(cfg); family != "" {
		pre, _ := nft.runNft("list", "chain", "inet", nftTableName, "prerouting")
		for _, queued := range []string{"ipv4", "ipv6"} {
			if !nftListingQueuesAnswers(pre, queued) || !nftListingQueuesAnswers(out, queued) {
				log.Tracef("Monitor: the rules that queue %s DNS answers are missing", familyLabel(queued == "ipv6"))
				return false
			}
		}
	}

	if cfg.System.Tables.Masquerade.Enabled {
		if !nft.natTableExists() {
			log.Tracef("Monitor: nftables nat table missing")
			return false
		}
		natOut, _ := nft.runNft("list", "table", "ip", nftNatTableName)
		if !strings.Contains(natOut, "masquerade") {
			log.Tracef("Monitor: masquerade rule missing")
			return false
		}
	}

	for _, v6 := range []bool{false, true} {
		if !nftDNSTCPExpected(cfg, v6) {
			continue
		}
		if !nft.dnsTCPFamilyIntact(v6, cfg.MainInjectedMark(), cfg.DNSTCPListenPort()) {
			family, table := nftDNSTCPTable(v6)
			log.Tracef("Monitor: DNS-over-TCP nat rules missing (table %s %s, or the return for b4's own connections ahead of the redirect in %s or %s)", family, table, nftDNSTCPPreChain, nftDNSTCPOutChain)
			return false
		}
	}

	global, _ := cfg.HasGlobalMSSClamp()
	deviceClamps := cfg.CollectDeviceMSSClamps()
	if global || len(deviceClamps) > 0 {
		out, _ = nft.runNft("list", "chain", "inet", nftTableName, "output")
		forwardOut := ""
		if nft.chainExists("forward") {
			forwardOut, _ = nft.runNft("list", "chain", "inet", nftTableName, "forward")
		}
		if !strings.Contains(out, "maxseg") && !strings.Contains(forwardOut, "maxseg") {
			log.Tracef("Monitor: MSS clamp rule missing")
			return false
		}
	}

	return nftCaptureCollectedRulesPresent(nft)
}

func (m *Monitor) ensureRules(requested bool) (*config.Config, bool) {
	rulesMu.Lock()
	defer rulesMu.Unlock()
	return m.ensureRulesLocked(requested)
}

func (m *Monitor) ensureRulesLocked(requested bool) (*config.Config, bool) {
	cfg := m.config()
	m.probeRefusedBinaries(cfg, requested)
	if m.checkRules(cfg) {
		m.pendingApply = nil
		m.recheckOwnPacketsShield()
		if m.tun {
			reconcileTUNDNSTCP(cfg, m.backend)
		} else if m.firewallBackend() == backendNFTables {
			NewNFTablesManager(cfg).retryFailedDNSTCP()
		}
		return cfg, false
	}
	if applied := rulesAppliedCfg; applied != nil && applied != cfg && (m.pendingApply != cfg || activeSteering != nil) && config.FirewallRefreshNeeded(applied, cfg) && m.checkRules(applied) {
		if m.pendingApply != cfg {
			m.pendingApply = cfg
			log.Infof("Tables rules still match the previous configuration while a newer one is being applied, leaving the rebuild to that apply")
		}
		m.recheckOwnPacketsShield()
		return cfg, true
	}
	m.pendingApply = nil
	m.lost = true
	if requested {
		log.Infof("Tables rules missing after a firewall rewrite, restoring...")
	} else {
		log.Warnf("Tables rules missing, restoring...")
	}
	if m.tun && !cfg.System.Tables.SkipSetup && !tunFirewallClosed.Load() {
		retryTUNDNSTCPStale()
	}
	if err := m.restoreRules(cfg); err != nil {
		log.Errorf("Failed to restore tables rules: %v", err)
	} else {
		log.Infof("Tables rules restored successfully")
	}
	m.snapshotRoutingIfaces(cfg)
	return cfg, true
}

func (m *Monitor) recheckOwnPacketsShield() {
	if !m.tun {
		publishOwnPacketsShield(m.firewallBackend())
	}
}

func (m *Monitor) restoreRules(cfg *config.Config) error {
	if m.tun {
		return restoreTUNRules(m.backend, m.tunLost)
	}
	ReloadKernelModules()
	if applied := rulesAppliedCfg; applied != nil && applied != cfg && !cfg.System.Tables.SkipSetup && config.FirewallRefreshNeeded(applied, cfg) {
		if activeSteering != nil {
			return addRulesFn(applied)
		}
		dscpKeepOnRefresh = true
		err := clearRulesFn(applied)
		dscpKeepOnRefresh = false
		if err != nil {
			log.Warnf("Tables: clearing the rules of the previous configuration before restoring failed: %v", err)
		}
	}
	return addRulesFn(cfg)
}

func (m *Monitor) firewallBackend() string {
	if rulesAppliedBackend != "" {
		return rulesAppliedBackend
	}
	return m.backend
}

func (m *Monitor) ForceRestore() error {
	log.Infof("Manual rule restoration triggered")
	rulesMu.Lock()
	defer rulesMu.Unlock()
	m.tunLost = tunRuleParts{masq: true, mss: true, dnstcp: true}
	if m.tun {
		nftDNSTCPFails(false).Store(0)
		nftDNSTCPFails(true).Store(0)
	}
	err := m.restoreRules(m.config())
	if m.tun {
		reapplyDSCPLocked()
	}
	return err
}

func (m *Monitor) snapshotRoutingIfaces(cfg *config.Config) {
	m.ifaceStateMu.Lock()
	defer m.ifaceStateMu.Unlock()
	m.snapshotRoutingIfacesLocked(cfg)
}

func (m *Monitor) snapshotRoutingIfacesLocked(cfg *config.Config) {
	m.ifaceState = make(map[string]ifaceSnapshot)
	m.egressIPHere = make(map[string]bool)
	for _, set := range cfg.Sets {
		if set == nil || !set.Enabled || !set.Routing.Enabled || set.Routing.EgressInterface == "" {
			continue
		}
		iface := set.Routing.EgressInterface
		if set.Routing.EgressIP != "" {
			key := egressIPKey(iface, set.Routing.EgressIP)
			m.egressIPHere[key] = routeEgressIPOnIface(iface, set.Routing.EgressIP)
		}
		if _, ok := m.ifaceState[iface]; ok {
			continue
		}
		m.ifaceState[iface] = ifaceSnapshot{
			v4: routeGetIfaceAddr(iface, false),
			v6: routeGetIfaceAddr(iface, true),
		}
	}
}

func egressIPKey(iface, ip string) string { return iface + "|" + ip }

func (m *Monitor) routingIfacesChanged(cfg *config.Config) bool {
	m.ifaceStateMu.Lock()
	defer m.ifaceStateMu.Unlock()

	if len(m.ifaceState) == 0 {
		m.snapshotRoutingIfacesLocked(cfg)
		return false
	}

	for iface, old := range m.ifaceState {
		curV4 := routeGetIfaceAddr(iface, false)
		curV6 := routeGetIfaceAddr(iface, true)

		if curV4 != old.v4 || curV6 != old.v6 {
			log.Tracef("Monitor: interface %s changed (v4: %q->%q, v6: %q->%q)",
				iface, old.v4, curV4, old.v6, curV6)
			return true
		}
	}
	for _, set := range cfg.Sets {
		if set == nil || !set.Enabled || !set.Routing.Enabled || set.Routing.EgressIP == "" {
			continue
		}
		iface := set.Routing.EgressInterface
		key := egressIPKey(iface, set.Routing.EgressIP)
		was, tracked := m.egressIPHere[key]
		now := routeEgressIPOnIface(iface, set.Routing.EgressIP)
		if !tracked || was == now {
			continue
		}
		if now {
			log.Infof("Monitor: egress IP %s is back on %s; restoring the source rewrite for set '%s'", set.Routing.EgressIP, iface, set.Name)
		} else {
			log.Warnf("Monitor: egress IP %s left %s, taking set '%s' with it; putting the address back and rebuilding its rules", set.Routing.EgressIP, iface, set.Name)
		}
		return true
	}
	return false
}

func (m *Monitor) config() *config.Config {
	cfg := m.cfgPtr.Load()
	if m.configView != nil {
		return m.configView(cfg)
	}
	return cfg
}
