package tables

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

const (
	routeNftTable      = "b4_route"
	routeNftPrerouting = "prerouting"
	routeNftOutput     = "output"
	routeNftPostroute  = "postrouting"

	routeNftPostrouteEarly = "postrouting_early"
)

type routeNftBackend struct{}

func (b *routeNftBackend) name() string    { return backendNFTables }
func (b *routeNftBackend) available() bool { return hasBinary("nft") }

func (b *routeNftBackend) ensureBase() error {
	if err := runEnsure("nft", "add", "table", "inet", routeNftTable); err != nil {
		return fmt.Errorf("ensure table: %w", err)
	}
	if err := runEnsure("nft", "add", "chain", "inet", routeNftTable, routeNftPrerouting,
		"{", "type", "filter", "hook", "prerouting", "priority", routeNftBasePriorityStr, ";", "policy", "accept", ";", "}"); err != nil {
		return fmt.Errorf("ensure prerouting chain: %w", err)
	}
	if err := runEnsure("nft", "add", "chain", "inet", routeNftTable, routeNftOutput,
		"{", "type", "route", "hook", "output", "priority", routeNftBasePriorityStr, ";", "policy", "accept", ";", "}"); err != nil {
		return fmt.Errorf("ensure output chain: %w", err)
	}
	if err := runEnsure("nft", "add", "chain", "inet", routeNftTable, routeNftPostroute,
		"{", "type", "nat", "hook", "postrouting", "priority", "100", ";", "policy", "accept", ";", "}"); err != nil {
		return fmt.Errorf("ensure postrouting chain: %w", err)
	}
	return nil
}

func routeNftDynSet(name string) string {
	return name + "_d"
}

func (b *routeNftBackend) ensureIPSet(name string, v6 bool) error {
	typ := "ipv4_addr"
	if v6 {
		typ = "ipv6_addr"
	}

	out, err := run("nft", "list", "set", "inet", routeNftTable, name)
	if err == nil && out != "" && !strings.Contains(out, "interval") {
		runLogged("routing: recreate set "+name, "nft", "flush", "set", "inet", routeNftTable, name)
		runLogged("routing: delete old set "+name, "nft", "delete", "set", "inet", routeNftTable, name)
	}

	if err := runEnsure("nft", "add", "set", "inet", routeNftTable, name,
		"{", "type", typ, ";", "flags", "interval,timeout", ";", "auto-merge", ";", "}"); err != nil {
		return fmt.Errorf("ensure set %s: %w", name, err)
	}

	dyn := routeNftDynSet(name)
	dout, derr := run("nft", "list", "set", "inet", routeNftTable, dyn)
	if derr == nil && dout != "" && (!strings.Contains(dout, "timeout") || strings.Contains(dout, "interval") || strings.Contains(dout, "auto-merge")) {
		runLogged("routing: recreate set "+dyn, "nft", "flush", "set", "inet", routeNftTable, dyn)
		runLogged("routing: delete old set "+dyn, "nft", "delete", "set", "inet", routeNftTable, dyn)
	}
	if err := runEnsure("nft", "add", "set", "inet", routeNftTable, dyn,
		"{", "type", typ, ";", "flags", "timeout", ";", "}"); err != nil {
		return fmt.Errorf("ensure set %s: %w", dyn, err)
	}
	return nil
}

func (b *routeNftBackend) ensureCollectedSet(name string, v6 bool) error {
	typ := "ipv4_addr"
	if v6 {
		typ = "ipv6_addr"
	}
	out, err := run("nft", "list", "set", "inet", routeNftTable, name)
	if err == nil && strings.Contains(out, "interval") {
		runLogged("routing: recreate set "+name, "nft", "flush", "set", "inet", routeNftTable, name)
		runLogged("routing: delete old set "+name, "nft", "delete", "set", "inet", routeNftTable, name)
	}
	if err := runEnsure("nft", "add", "set", "inet", routeNftTable, name, "{", "type", typ, ";", "}"); err != nil {
		return fmt.Errorf("ensure set %s: %w", name, err)
	}
	return nil
}

func (b *routeNftBackend) addElements(setName string, ips []string, ttlSec int) []string {
	if len(ips) == 0 {
		return nil
	}

	if ttlSec > 0 {
		return routeNftRefreshElements(routeNftTable, routeNftDynSet(setName), ips, ttlSec)
	}

	ips = expandZeroPrefix(ips)
	_, err := runNftStdin(routeNftElementScript("add", setName, ips))
	if err == nil {
		return nil
	}
	log.Tracef("routing: loading %d elements into %s in one script failed (%s), falling back to batches", len(ips), setName, routeNftScriptError(err))

	var failed []string
	for _, chunk := range routeNftChunks(ips) {
		args := append([]string{"nft"}, routeNftElementArgs(routeNftTable, "add", setName, chunk, 0)...)
		if out, err := run(args...); err != nil {
			log.Tracef("routing: batch add to %s failed (%v: %s), falling back to individual adds", setName, err, strings.TrimSpace(out))
			for _, ip := range chunk {
				if !runLogged("routing: add element "+ip, append([]string{"nft"}, routeNftElementArgs(routeNftTable, "add", setName, []string{ip}, 0)...)...) {
					failed = append(failed, ip)
				}
			}
		}
	}
	return failed
}

const routeNftChunkSize = 128

func routeNftChunks(ips []string) [][]string {
	chunks := make([][]string, 0, (len(ips)+routeNftChunkSize-1)/routeNftChunkSize)
	for i := 0; i < len(ips); i += routeNftChunkSize {
		chunks = append(chunks, ips[i:min(i+routeNftChunkSize, len(ips))])
	}
	return chunks
}

func routeNftElementArgs(table, verb, setName string, ips []string, ttlSec int) []string {
	args := []string{verb, "element", "inet", table, setName, "{"}
	for i, ip := range ips {
		if i > 0 {
			args = append(args, ",")
		}
		args = append(args, ip)
		if ttlSec > 0 {
			args = append(args, "timeout", fmt.Sprintf("%ds", ttlSec))
		}
	}
	return append(args, "}")
}

func routeNftRefreshArgs(table, setName string, ips []string, ttlSec int) []string {
	args := []string{"nft"}
	args = append(args, routeNftElementArgs(table, "add", setName, ips, ttlSec)...)
	args = append(args, ";")
	args = append(args, routeNftElementArgs(table, "delete", setName, ips, 0)...)
	args = append(args, ";")
	return append(args, routeNftElementArgs(table, "add", setName, ips, ttlSec)...)
}

func routeNftRefreshNetlink(table, setName string, ips []string, ttlSec int) bool {
	addrs := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		addr, err := netip.ParseAddr(ip)
		if err != nil || addr.Zone() != "" {
			return false
		}
		addrs = append(addrs, addr)
	}
	ttl := time.Duration(ttlSec) * time.Second
	if ttl/time.Second != time.Duration(ttlSec) {
		return false
	}
	if err := nftRefreshElements(table, setName, addrs, ttl); err != nil {
		log.Tracef("routing: refreshing %d elements of %s over netlink failed (%v), handing them to nft", len(ips), setName, err)
		return false
	}
	return true
}

func routeNftLearnsOverNetlink(table string) bool {
	if table == dscpNftTable {
		return true
	}
	st := dscpApplied.Load()
	return st != nil && st.backend == backendNFTables && st.nft.perSet()
}

func routeNftRefreshElements(table, setName string, ips []string, ttlSec int) []string {
	var failed []string
	overNetlink := routeNftLearnsOverNetlink(table)
	for _, chunk := range routeNftChunks(ips) {
		if overNetlink && routeNftRefreshNetlink(table, setName, chunk, ttlSec) {
			continue
		}
		out, err := run(routeNftRefreshArgs(table, setName, chunk, ttlSec)...)
		if err == nil {
			continue
		}
		log.Tracef("routing: batch refresh of %s failed (%v: %s), refreshing one by one", setName, err, strings.TrimSpace(out))
		for _, ip := range chunk {
			if !runLogged("routing: refresh element "+ip, routeNftRefreshArgs(table, setName, []string{ip}, ttlSec)...) {
				failed = append(failed, ip)
			}
		}
	}
	return failed
}

func routeNftElementScript(verb, setName string, ips []string) string {
	var sb strings.Builder
	sb.Grow(len(verb) + len(routeNftTable) + len(setName) + 24 + len(ips)*24)
	sb.WriteString(verb)
	sb.WriteString(" element inet ")
	sb.WriteString(routeNftTable)
	sb.WriteByte(' ')
	sb.WriteString(setName)
	sb.WriteString(" { ")
	for i, ip := range ips {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(ip)
	}
	sb.WriteString(" }\n")
	return sb.String()
}

func routeNftScriptError(err error) string {
	msg := err.Error()
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	const limit = 300
	if len(msg) > limit {
		msg = msg[:limit] + "..."
	}
	return msg
}

func (b *routeNftBackend) delElements(setName string, ips []string) []string {
	if len(ips) == 0 {
		return nil
	}

	_, err := runNftStdin(routeNftElementScript("delete", setName, ips))
	if err == nil {
		return nil
	}
	log.Tracef("routing: deleting %d elements from %s in one script failed (%s), falling back to batches", len(ips), setName, routeNftScriptError(err))

	const chunkSize = 128

	var stuck []string
	for i := 0; i < len(ips); i += chunkSize {
		end := i + chunkSize
		if end > len(ips) {
			end = len(ips)
		}
		chunk := ips[i:end]

		args := []string{"nft", "delete", "element", "inet", routeNftTable, setName, "{"}
		for idx, ip := range chunk {
			args = append(args, ip)
			if idx < len(chunk)-1 {
				args = append(args, ",")
			}
		}
		args = append(args, "}")
		out, err := run(args...)
		if err == nil {
			continue
		}
		log.Tracef("routing: batch delete from %s failed (%v: %s), falling back to individual deletes", setName, err, strings.TrimSpace(out))
		for _, ip := range chunk {
			if out, err := run("nft", "delete", "element", "inet", routeNftTable, setName, "{", ip, "}"); err != nil {
				log.Tracef("routing: delete element %s from %s failed: %s", ip, setName, strings.TrimSpace(out))
				if !strings.Contains(out, "No such file or directory") {
					stuck = append(stuck, ip)
				}
			}
		}
	}
	return stuck
}

func (b *routeNftBackend) ensureChain(chain string, _ bool) error {
	if err := runEnsure("nft", "add", "chain", "inet", routeNftTable, chain); err != nil {
		return fmt.Errorf("ensure chain %s: %w", chain, err)
	}
	return nil
}

func (b *routeNftBackend) flushChain(chain string, _ bool) {
	runLogged("routing: flush chain "+chain, "nft", "flush", "chain", "inet", routeNftTable, chain)
}

func (b *routeNftBackend) snapshotChainRules(chain string, isMangle bool) routeChainSnapshot {
	snap := routeChainSnapshot{chain: chain, isMangle: isMangle}
	out, err := run("nft", "-a", "list", "chain", "inet", routeNftTable, chain)
	if err != nil {
		return snap
	}
	snap.listed = true
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "table ") || strings.HasPrefix(trimmed, "chain ") {
			continue
		}
		idx := strings.LastIndex(trimmed, "# handle ")
		if idx < 0 {
			continue
		}
		handle := strings.TrimSpace(trimmed[idx+len("# handle "):])
		if handle == "" {
			continue
		}
		snap.handles = append(snap.handles, handle)
	}
	return snap
}

func (b *routeNftBackend) dropChainRules(snap routeChainSnapshot) {
	for _, handle := range snap.handles {
		runLogged("routing: drop superseded rule "+snap.chain,
			"nft", "delete", "rule", "inet", routeNftTable, snap.chain, "handle", handle)
	}
}

func (b *routeNftBackend) revertChainRules(snap routeChainSnapshot) {
	if !snap.listed {
		return
	}
	if len(snap.handles) == 0 {
		runLogged("routing: clear failed install "+snap.chain, "nft", "flush", "chain", "inet", routeNftTable, snap.chain)
		return
	}
	kept := make(map[string]bool, len(snap.handles))
	for _, handle := range snap.handles {
		kept[handle] = true
	}
	for _, handle := range b.snapshotChainRules(snap.chain, snap.isMangle).handles {
		if kept[handle] {
			continue
		}
		runLogged("routing: drop rule of failed install "+snap.chain,
			"nft", "delete", "rule", "inet", routeNftTable, snap.chain, "handle", handle)
	}
}

func (b *routeNftBackend) deleteChain(chain string, _ bool) {
	runLogged("routing: delete chain "+chain, "nft", "delete", "chain", "inet", routeNftTable, chain)
}

func (b *routeNftBackend) addBypassRule(chain string, mark uint32) {
	markHex := fmt.Sprintf("0x%x", mark)
	runLogged("routing: add bypass rule "+chain,
		"nft", "add", "rule", "inet", routeNftTable, chain,
		"meta", "mark", "&", markHex, "==", markHex, "return")
}

func (b *routeNftBackend) addTunnelPortGuard(chain string, port uint16, _, _ bool) bool {
	return runLogged("routing: add tunnel port guard "+chain,
		"nft", "add", "rule", "inet", routeNftTable, chain,
		"udp", "sport", strconv.Itoa(int(port)), "return")
}

func (b *routeNftBackend) addEgressLoopGuard(chain, iface string, ipv4, ipv6 bool) bool {
	if iface == "" {
		return true
	}
	return runLogged("routing: add egress loop guard "+chain,
		"nft", "add", "rule", "inet", routeNftTable, chain,
		"iifname", fmt.Sprintf("%q", iface), "return")
}

func (b *routeNftBackend) addGatewayEgressGuard(chain, iface string, gateways []string, _ bool) bool {
	if iface == "" {
		return true
	}
	ok := true
	if len(gateways) > 0 {
		args := []string{"nft", "add", "rule", "inet", routeNftTable, chain, "iifname", fmt.Sprintf("%q", iface), "ip", "saddr"}
		if len(gateways) == 1 {
			args = append(args, gateways[0])
		} else {
			args = append(args, "{", strings.Join(gateways, ", "), "}")
		}
		args = append(args, "return")
		ok = runLogged("routing: add gateway egress guard "+chain, args...)
	}
	if !runLogged("routing: add gateway egress guard "+chain,
		"nft", "add", "rule", "inet", routeNftTable, chain,
		"iifname", fmt.Sprintf("%q", iface), "meta", "nfproto", "ipv6", "return") {
		ok = false
	}
	return ok
}

func (b *routeNftBackend) addRedirectDrop(chain, iface string) {
	if iface == "" {
		return
	}
	runLogged("routing: add redirect drop "+chain,
		"nft", "add", "rule", "inet", routeNftTable, chain,
		"oifname", fmt.Sprintf("%q", iface), "icmp", "type", "redirect", "drop")
}

func (b *routeNftBackend) sharesFamilies() bool { return true }

func (b *routeNftBackend) learnedSharesStatic() bool { return false }

func (b *routeNftBackend) addMarkRestoreRule(chain string, v6 bool, sourceIface string, mark uint32) {
	args := []string{"add", "rule", "inet", routeNftTable, chain}
	if sourceIface != "" {
		args = append(args, "iifname", fmt.Sprintf("%q", sourceIface))
	}
	args = append(args,
		"ct", "mark", "&", fmt.Sprintf("0x%x", hostRouteCTMark), "==", fmt.Sprintf("0x%x", hostRouteCTMark),
		"ct", "mark", "&", fmt.Sprintf("0x%x", routeSetMarkMask), "==", fmt.Sprintf("0x%x", mark),
		"ct", "direction", "original",
		"ct", "state", "!=", "new")
	args = append(args, routeNftSetMarkArgs(mark)...)
	runLogged("routing: add mark restore rule "+chain, append([]string{"nft"}, args...)...)
}

func (b *routeNftBackend) addMarkFallbackRule(chain string, v6 bool, setName string, mark uint32, sourceIface string) {
	sn := setName
	args := []string{"add", "rule", "inet", routeNftTable, chain}
	if sourceIface != "" {
		args = append(args, "iifname", fmt.Sprintf("%q", sourceIface))
	}
	args = append(args, "meta", "mark", "&", fmt.Sprintf("0x%x", routeSetMarkMask), "==", "0x0")
	if v6 {
		args = append(args, "ip6", "daddr", "@"+sn)
	} else {
		args = append(args, "ip", "daddr", "@"+sn)
	}
	args = append(args, "ct", "direction", "original")
	args = append(args, routeNftSetMarkArgs(mark)...)
	runLogged("routing: add mark fallback rule "+chain, append([]string{"nft"}, args...)...)
}

func (b *routeNftBackend) addClaimedBypassRule(chain string, own uint32) {
	maskHex := fmt.Sprintf("0x%x", routeSetMarkMask)
	args := []string{"add", "rule", "inet", routeNftTable, chain,
		"meta", "mark", "&", maskHex, "!=", "0x0"}
	if mine := own & routeSetMarkMask; mine != 0 {
		args = append(args, "meta", "mark", "&", maskHex, "!=", fmt.Sprintf("0x%x", mine))
	}
	args = append(args, "return")
	runLogged("routing: add claimed bypass rule "+chain, append([]string{"nft"}, args...)...)
}

func (b *routeNftBackend) addRouterTrafficGuard(chain string, v6 bool, setName string, mark uint32) bool {
	return b.addRouterTrafficGuardForPort(chain, v6, setName, mark, 0)
}

func (b *routeNftBackend) addRouterTrafficGuardForPort(chain string, v6 bool, setName string, mark uint32, port int) bool {
	var ports []int
	if port > 0 {
		ports = []int{port}
	}
	family := "ip"
	if v6 {
		family = "ip6"
	}
	added := true
	for _, sn := range []string{setName, routeNftDynSet(setName)} {
		args := append([]string{"nft", "add", "rule", "inet", routeNftTable, chain}, proxyNftPorts(ports)...)
		args = append(args,
			"ct", "state", "new",
			family, "daddr", "@"+sn,
			"limit", "rate", "over", fmt.Sprintf("%d/second", routeRouterTrafficRate),
			"burst", fmt.Sprintf("%d", routeRouterTrafficRate*2), "packets",
			"counter", "return")
		if _, err := run(args...); err != nil {
			log.Tracef("routing: %s takes no router-traffic rate guard on @%s (%v); a routing loop through this set would not be capped", chain, sn, err)
			added = false
		}
	}
	return added
}

func routeNftSweepBaseOutputBypasses() {
	out, err := run("nft", "-a", "list", "chain", "inet", routeNftTable, routeNftOutput)
	if err != nil {
		return
	}
	for _, line := range strings.Split(out, "\n") {
		m, verb, ok := nftParseMarkRule(line)
		if !ok || verb != "return" {
			continue
		}
		handle := nftHandleFromLine(line)
		if handle == "" {
			continue
		}
		runLogged(fmt.Sprintf("routing: drop base output bypass on 0x%x", m),
			"nft", "delete", "rule", "inet", routeNftTable, routeNftOutput, "handle", handle)
	}
}

func routeNftSetMarkArgs(mark uint32) []string {
	return []string{"meta", "mark", "set", "meta", "mark", "&",
		fmt.Sprintf("0x%x", ^routeSetMarkMask), "or", fmt.Sprintf("0x%x", mark)}
}

func (b *routeNftBackend) addMarkRule(chain string, v6 bool, setName string, mark uint32, sourceIface string, tagHostConntrack bool) {
	emit := func(sn string) {
		args := []string{"add", "rule", "inet", routeNftTable, chain}
		if sourceIface != "" {
			args = append(args, "iifname", fmt.Sprintf("%q", sourceIface))
		}
		args = append(args, "ct", "state", "new")
		if v6 {
			args = append(args, "ip6", "daddr", "@"+sn)
			args = append(args, routeNftSetMarkArgs(mark)...)
		} else {
			args = append(args, "ip", "daddr", "@"+sn)
			args = append(args, routeNftSetMarkArgs(mark)...)
		}
		if tagHostConntrack {
			args = append(args, "ct", "mark", "set", "ct", "mark", "or", fmt.Sprintf("0x%x", hostRouteCTMark))
		}
		args = append(args, "ct", "mark", "set", "ct", "mark", "&", fmt.Sprintf("0x%x", ^routeSetMarkMask),
			"or", fmt.Sprintf("0x%x", mark))
		runLogged("routing: add mark rule "+chain, append([]string{"nft"}, args...)...)
	}
	emit(setName)
	emit(routeNftDynSet(setName))
}

func routeNftInjectedMarkArgs(chain string, v6 bool, setName string, mark, queueMark uint32, source []string) []string {
	queueHex := fmt.Sprintf("0x%x", queueMark)
	family := "ip"
	if v6 {
		family = "ip6"
	}
	args := []string{
		"add", "rule", "inet", routeNftTable, chain,
		"meta", "mark", "&", queueHex, "==", queueHex,
	}
	args = append(args, source...)
	args = append(args, family, "daddr", "@"+setName)
	return append(args, routeNftSetMarkArgs(mark)...)
}

func (b *routeNftBackend) addInjectedMarkRule(chain string, v6 bool, setName string, mark, queueMark uint32, sources []config.DeviceMatch) {
	usable := routeInjectedSourcesForFamily(sources, v6)
	for _, sn := range []string{setName, routeNftDynSet(setName)} {
		if len(usable) == 0 {
			runLogged("routing: add injected mark rule "+chain,
				append([]string{"nft"}, routeNftInjectedMarkArgs(chain, v6, sn, mark, queueMark, nil)...)...)
			continue
		}
		for _, m := range usable {
			runLogged("routing: add injected mark rule "+chain,
				append([]string{"nft"}, routeNftInjectedMarkArgs(chain, v6, sn, mark, queueMark, nftMatchArgs(m))...)...)
		}
	}
}

func nftRouteBaseChain(generic string) string {
	switch generic {
	case "PREROUTING":
		return routeNftPrerouting
	case "OUTPUT":
		return routeNftOutput
	case "POSTROUTING":
		return routeNftPostroute
	default:
		return strings.ToLower(generic)
	}
}

func (b *routeNftBackend) ensureEarlyPostrouteChain() bool {
	if err := runEnsure("nft", "add", "chain", "inet", routeNftTable, routeNftPostrouteEarly,
		"{", "type", "nat", "hook", "postrouting", "priority", "90", ";", "policy", "accept", ";", "}"); err != nil {
		log.Warnf("Routing: cannot create an early srcnat chain (%v); the set's source rewrite stays at the same priority as any other masquerade on this box and may lose to it", err)
		return false
	}
	return true
}

func (b *routeNftBackend) ensureJumpRule(baseChain, targetChain string, _ bool, atTop bool) {
	base := nftRouteBaseChain(baseChain)
	if atTop && base == routeNftPostroute && b.ensureEarlyPostrouteChain() {
		base = routeNftPostrouteEarly
	}
	standing := nftJumpHandles(routeNftTable, base, targetChain)
	if !runLogged("routing: add jump "+base+"->"+targetChain,
		"nft", "add", "rule", "inet", routeNftTable, base, "jump", targetChain) {
		return
	}
	nftDropJumpHandles(routeNftTable, base, standing)
	switch base {
	case routeNftPostroute:
		b.deleteJumpRulesFrom(routeNftPostrouteEarly, targetChain)
	case routeNftPostrouteEarly:
		b.deleteJumpRulesFrom(routeNftPostroute, targetChain)
	}
}

func (b *routeNftBackend) jumpPrepends(bool) bool { return false }

func (b *routeNftBackend) deleteJumpRules(baseChain, targetChain string, _ bool) {
	base := nftRouteBaseChain(baseChain)
	b.deleteJumpRulesFrom(base, targetChain)
	if base == routeNftPostroute {
		b.deleteJumpRulesFrom(routeNftPostrouteEarly, targetChain)
	}
}

func (b *routeNftBackend) deleteJumpRulesFrom(base, targetChain string) {
	out, err := run("nft", "-a", "list", "chain", "inet", routeNftTable, base)
	if err != nil {
		return
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "jump "+targetChain) {
			continue
		}
		idx := strings.Index(line, "# handle ")
		if idx < 0 {
			continue
		}
		handle := strings.TrimSpace(line[idx+len("# handle "):])
		if handle == "" {
			continue
		}
		runLogged("routing: delete jump rule handle "+handle,
			"nft", "delete", "rule", "inet", routeNftTable, base, "handle", handle)
	}
}

func (b *routeNftBackend) addMasqueradeRule(chain string, mark uint32, iface string, v6 bool) {
	markHex := fmt.Sprintf("0x%x", mark)
	maskHex := fmt.Sprintf("0x%x", routeSetMarkMask)
	nfproto := "ipv4"
	if v6 {
		nfproto = "ipv6"
	}
	runLogged("routing: add masquerade rule",
		"nft", "add", "rule", "inet", routeNftTable, chain,
		"meta", "nfproto", nfproto,
		"meta", "mark", "&", maskHex, "==", markHex,
		"oifname", fmt.Sprintf("%q", iface),
		"masquerade",
	)
}

func (b *routeNftBackend) addSNATRule(chain, setName, iface, srcIP string, mark uint32, v6 bool) {
	markHex := fmt.Sprintf("0x%x", mark)
	maskHex := fmt.Sprintf("0x%x", routeSetMarkMask)
	nfproto := "ipv4"
	family := "ip"
	if v6 {
		nfproto = "ipv6"
		family = "ip6"
	}
	for _, sn := range []string{setName, routeNftDynSet(setName)} {
		runLogged("routing: add snat rule",
			"nft", "add", "rule", "inet", routeNftTable, chain,
			"meta", "nfproto", nfproto,
			"meta", "mark", "&", maskHex, "==", markHex,
			family, "daddr", "@"+sn,
			"oifname", fmt.Sprintf("%q", iface),
			"snat", family, "to", srcIP,
		)
	}
}

func (b *routeNftBackend) flushIPSet(name string) {
	runLogged("routing: flush set "+name, "nft", "flush", "set", "inet", routeNftTable, name)
	dyn := routeNftDynSet(name)
	runLogged("routing: flush set "+dyn, "nft", "flush", "set", "inet", routeNftTable, dyn)
}

func (b *routeNftBackend) destroyIPSet(name string) {
	runLogged("routing: delete set "+name, "nft", "delete", "set", "inet", routeNftTable, name)
	dyn := routeNftDynSet(name)
	runLogged("routing: delete set "+dyn, "nft", "delete", "set", "inet", routeNftTable, dyn)
}

func (b *routeNftBackend) hasIPSet(name string) bool {
	return routeNftSetExists(name) || routeNftSetExists(routeNftDynSet(name))
}

func routeNftSetExists(name string) bool {
	if routeNftTerse.Load() {
		out, err := run("nft", "-t", "list", "set", "inet", routeNftTable, name)
		if err == nil {
			return true
		}
		if strings.Contains(out, "No such file or directory") {
			return false
		}
	}
	_, err := run("nft", "list", "set", "inet", routeNftTable, name)
	return err == nil
}

func (b *routeNftBackend) clearAll() {
	sweepProxyInputAcceptsNft()
	runLogged("routing: flush route table", "nft", "flush", "table", "inet", routeNftTable)
	runLogged("routing: delete route table", "nft", "delete", "table", "inet", routeNftTable)
}
