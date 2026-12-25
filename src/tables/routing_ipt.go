package tables

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

type routeIptBackend struct {
	legacy bool
}

func (b *routeIptBackend) name() string { return b.ipt4() }

func (b *routeIptBackend) ipt4() string {
	return iptCmdFor(false, b.legacy)
}

func (b *routeIptBackend) ipt6() string {
	return iptCmdFor(true, b.legacy)
}

func (b *routeIptBackend) iptBoth() []string {
	return []string{b.ipt4(), b.ipt6()}
}

func (b *routeIptBackend) iptFor(v6 bool) string {
	if v6 {
		return b.ipt6()
	}
	return b.ipt4()
}

func (b *routeIptBackend) available() bool {
	return hasBinary(b.ipt4()) && hasBinary("ipset")
}

func (b *routeIptBackend) missingTool() string {
	if !hasBinary(b.ipt4()) {
		return b.ipt4()
	}
	if !hasBinary("ipset") {
		return "ipset"
	}
	return ""
}

func iptTable(isMangle bool) string {
	if isMangle {
		return "mangle"
	}
	return "nat"
}

func (b *routeIptBackend) ensureBase() error { return nil }

func (b *routeIptBackend) ensureIPSet(name string, v6 bool) error {
	family := "inet"
	if v6 {
		family = "inet6"
	}
	out, err := run("ipset", "create", name, "hash:net", "family", family, "timeout", "3600", "-exist")
	if err != nil {
		return fmt.Errorf("ipset create %s: %w", name, errWithOutput(err, out))
	}
	return nil
}

func (b *routeIptBackend) addElements(setName string, ips []string, ttlSec int) []string {
	if len(ips) == 0 {
		return nil
	}
	entries := expandZeroPrefix(ips)
	if ttlSec < 0 {
		ttlSec = 0
	}

	var sb strings.Builder
	sb.Grow(len(entries) * (len(setName) + 32))
	for _, ip := range entries {
		fmt.Fprintf(&sb, "add %s %s timeout %d\n", setName, ip, ttlSec)
	}

	if err := runStdin(sb.String(), "ipset", "restore", "-exist"); err == nil {
		return nil
	}

	var failed []string
	for _, ip := range entries {
		if !runLogged("routing: ipset add "+ip,
			"ipset", "add", setName, ip, "timeout", fmt.Sprintf("%d", ttlSec), "-exist") {
			failed = append(failed, ip)
		}
	}
	return failed
}

func (b *routeIptBackend) delElements(setName string, ips []string) []string {
	if len(ips) == 0 || !hasBinary("ipset") {
		return nil
	}
	var sb strings.Builder
	sb.Grow(len(ips) * (len(setName) + 24))
	for _, ip := range ips {
		fmt.Fprintf(&sb, "del %s %s\n", setName, ip)
	}
	if err := runStdin(sb.String(), "ipset", "restore", "-exist"); err == nil {
		return nil
	}
	var stuck []string
	for _, ip := range ips {
		if !runLogged("routing: ipset del "+ip, "ipset", "del", setName, ip, "-exist") {
			stuck = append(stuck, ip)
		}
	}
	return stuck
}

func (b *routeIptBackend) ensureChain(chain string, isMangle bool) error {
	return iptCreateChain(iptTable(isMangle), chain, b.legacy)
}

func iptCreateChain(table, chain string, legacy bool) error {
	for _, v6 := range []bool{false, true} {
		cmd := iptCmdFor(v6, legacy)
		if !hasBinary(cmd) {
			continue
		}
		out, err := run(cmd, "-w", "-t", table, "-N", chain)
		if err != nil && !strings.Contains(strings.TrimSpace(out), "already exists") {
			if !v6 {
				return fmt.Errorf("%s -N %s in %s: %w", cmd, chain, table, errWithOutput(err, out))
			}
			log.Tracef("routing: %s -N %s in %s failed (non-fatal): %s", cmd, chain, table, strings.TrimSpace(out))
		}
	}
	return nil
}

func (b *routeIptBackend) flushChain(chain string, isMangle bool) {
	table := iptTable(isMangle)
	for _, cmd := range b.iptBoth() {
		if !hasBinary(cmd) {
			continue
		}
		runLogged("routing: flush chain "+chain, cmd, "-w", "-t", table, "-F", chain)
	}
}

func (b *routeIptBackend) snapshotChainRules(chain string, isMangle bool) routeChainSnapshot {
	table := iptTable(isMangle)
	snap := routeChainSnapshot{chain: chain, isMangle: isMangle, counts: map[string]int{}}
	for _, cmd := range b.iptBoth() {
		if !hasBinary(cmd) {
			continue
		}
		if n, ok := iptChainRuleCount(cmd, table, chain); ok {
			snap.counts[cmd] = n
		}
	}
	return snap
}

func (b *routeIptBackend) dropChainRules(snap routeChainSnapshot) {
	table := iptTable(snap.isMangle)
	for cmd, n := range snap.counts {
		for i := 0; i < n; i++ {
			if _, err := run(cmd, "-w", "-t", table, "-D", snap.chain, "1"); err != nil {
				log.Warnf("routing: %s -t %s -D %s 1 failed with %d of %d superseded rules left, so b4 stopped rather than cut a rule it never read: %v",
					cmd, table, snap.chain, n-i, n, err)
				break
			}
		}
	}
}

func (b *routeIptBackend) revertChainRules(snap routeChainSnapshot) {
	table := iptTable(snap.isMangle)
	for cmd, n := range snap.counts {
		if n == 0 {
			runLogged("routing: clear failed install "+snap.chain, cmd, "-w", "-t", table, "-F", snap.chain)
			continue
		}
		now, ok := iptChainRuleCount(cmd, table, snap.chain)
		if !ok {
			continue
		}
		extra := now - n
		for i := 0; i < extra; i++ {
			if _, err := run(cmd, "-w", "-t", table, "-D", snap.chain, strconv.Itoa(n+1)); err != nil {
				log.Warnf("routing: %s -t %s -D %s %d failed with %d of %d rules of a failed install left, so b4 stopped rather than cut a rule it never read: %v",
					cmd, table, snap.chain, n+1, extra-i, extra, err)
				break
			}
		}
	}
}

func iptChainRuleCount(cmd, table, chain string) (int, bool) {
	out, err := run(cmd, "-w", "-t", table, "-L", chain, "-n", "--line-numbers")
	if err != nil {
		return 0, false
	}
	last := 0
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		n, convErr := strconv.Atoi(fields[0])
		if convErr != nil || n <= last {
			continue
		}
		last = n
	}
	return last, true
}

func (b *routeIptBackend) deleteChain(chain string, isMangle bool) {
	table := iptTable(isMangle)
	for _, cmd := range b.iptBoth() {
		if !hasBinary(cmd) {
			continue
		}
		runLogged("routing: flush chain "+chain, cmd, "-w", "-t", table, "-F", chain)
		runLogged("routing: delete chain "+chain, cmd, "-w", "-t", table, "-X", chain)
	}
}

func (b *routeIptBackend) addBypassRule(chain string, mark uint32) {
	markHex := fmt.Sprintf("0x%x/0x%x", mark, mark)
	for _, cmd := range b.iptBoth() {
		if !hasBinary(cmd) {
			continue
		}
		runLogged("routing: add bypass rule "+chain,
			cmd, "-w", "-t", "mangle", "-A", chain,
			"-m", "mark", "--mark", markHex, "-j", "RETURN")
	}
}

func (b *routeIptBackend) addTunnelPortGuard(chain string, port uint16, ipv4, ipv6 bool) bool {
	ok := true
	for _, fam := range []struct {
		cmd     string
		enabled bool
	}{{b.ipt4(), ipv4}, {b.ipt6(), ipv6}} {
		if !fam.enabled || !hasBinary(fam.cmd) {
			continue
		}
		if !runLogged("routing: add tunnel port guard "+chain,
			fam.cmd, "-w", "-t", "mangle", "-A", chain,
			"-p", "udp", "--sport", strconv.Itoa(int(port)), "-j", "RETURN") {
			ok = false
		}
	}
	return ok
}

func (b *routeIptBackend) addClaimedBypassRule(chain string, own uint32) {
	maskHex := fmt.Sprintf("0x0/0x%x", routeSetMarkMask)
	for _, cmd := range b.iptBoth() {
		if !hasBinary(cmd) {
			continue
		}
		args := []string{cmd, "-w", "-t", "mangle", "-A", chain,
			"-m", "mark", "!", "--mark", maskHex}
		if mine := own & routeSetMarkMask; mine != 0 {
			args = append(args, "-m", "mark", "!", "--mark",
				fmt.Sprintf("0x%x/0x%x", mine, routeSetMarkMask))
		}
		args = append(args, "-j", "RETURN")
		runLogged("routing: add claimed bypass rule "+chain, args...)
	}
}

func (b *routeIptBackend) addRouterTrafficGuard(chain string, v6 bool, setName string, mark uint32) bool {
	return b.addRouterTrafficGuardForPort(chain, v6, setName, mark, 0)
}

func (b *routeIptBackend) addRouterTrafficGuardForPort(chain string, v6 bool, setName string, mark uint32, port int) bool {
	var ports []int
	if port > 0 {
		ports = []int{port}
	}
	cmd := b.iptFor(v6)
	if !hasBinary(cmd) {
		return false
	}
	name := routeHashlimitName(chain, v6)
	args := []string{cmd, "-w", "-t", "mangle", "-A", chain,
		"-m", "set", "--match-set", setName, "dst",
		"-m", "conntrack", "--ctstate", "NEW",
		"-m", "hashlimit",
		"--hashlimit-above", fmt.Sprintf("%d/sec", routeRouterTrafficRate),
		"--hashlimit-burst", fmt.Sprintf("%d", routeRouterTrafficRate*2),
		"--hashlimit-name", name,
		"-j", "RETURN"}

	if len(ports) > 0 {
		args = append(args[:6], append(append([]string{"-p", "tcp"}, proxyIptPorts(ports)...), args[6:]...)...)
	}

	if _, err := run(args...); err == nil {
		return true
	}

	loadHashlimitModule()

	if _, err := run(args...); err != nil {
		log.Tracef("routing: %s takes no router-traffic rate guard on %s (%v); a routing loop through this set would not be capped", chain, cmd, err)
		return false
	}
	return true
}

func routeIptSetMarkArgs(mark uint32) []string {
	return []string{"-j", "MARK", "--set-xmark", fmt.Sprintf("0x%x/0x%x", mark, routeSetMarkMask)}
}

func (b *routeIptBackend) addMarkRule(chain string, v6 bool, setName string, mark uint32, sourceIface string, tagHostConntrack bool) {
	cmd := b.iptFor(v6)
	if !hasBinary(cmd) {
		return
	}
	args := []string{"-w", "-t", "mangle", "-A", chain}
	if sourceIface != "" {
		args = append(args, "-i", sourceIface)
	}
	args = append(args, "-m", "conntrack", "--ctstate", "NEW")
	args = append(args, "-m", "set", "--match-set", setName, "dst")

	markArgs := append(append([]string{}, args...), routeIptSetMarkArgs(mark)...)
	runLogged("routing: add mark rule "+chain, append([]string{cmd}, markArgs...)...)

	if tagHostConntrack {
		ctArgs := append(append([]string{}, args...),
			"-j", "CONNMARK", "--set-xmark",
			fmt.Sprintf("0x%x/0x%x", hostRouteCTMark, hostRouteCTMark))
		runLogged("routing: add ct mark rule "+chain, append([]string{cmd}, ctArgs...)...)
	}

	saveArgs := append(append([]string{}, args...), routeIptSaveMarkArgs()...)
	runLogged("routing: add mark save rule "+chain, append([]string{cmd}, saveArgs...)...)
}

func (b *routeIptBackend) addMarkFallbackRule(chain string, v6 bool, setName string, mark uint32, sourceIface string) {
	cmd := b.iptFor(v6)
	if !hasBinary(cmd) {
		return
	}
	args := []string{"-w", "-t", "mangle", "-A", chain}
	if sourceIface != "" {
		args = append(args, "-i", sourceIface)
	}
	args = append(args,
		"-m", "mark", "--mark", fmt.Sprintf("0x0/0x%x", routeSetMarkMask),
		"-m", "set", "--match-set", setName, "dst",
		"-m", "conntrack", "--ctdir", "ORIGINAL")
	args = append(args, routeIptSetMarkArgs(mark)...)
	runLogged("routing: add mark fallback rule "+chain, append([]string{cmd}, args...)...)
}

func routeIptSaveMarkArgs() []string {
	m := fmt.Sprintf("0x%x", routeSetMarkMask)
	return []string{"-j", "CONNMARK", "--save-mark", "--nfmask", m, "--ctmask", m}
}

func (b *routeIptBackend) addEgressLoopGuard(chain, iface string, ipv4, ipv6 bool) bool {
	if iface == "" {
		return true
	}
	ok := true
	for _, fam := range []struct {
		cmd     string
		enabled bool
	}{{b.ipt4(), ipv4}, {b.ipt6(), ipv6}} {
		if !fam.enabled || !hasBinary(fam.cmd) {
			continue
		}
		if !runLogged("routing: add egress loop guard "+chain,
			fam.cmd, "-w", "-t", "mangle", "-A", chain, "-i", iface, "-j", "RETURN") {
			ok = false
		}
	}
	return ok
}

func (b *routeIptBackend) addGatewayEgressGuard(chain, iface string, gateways []string, ipv6 bool) bool {
	if iface == "" {
		return true
	}
	ok := true
	if hasBinary(b.ipt4()) {
		for _, gw := range gateways {
			if !runLogged("routing: add gateway egress guard "+chain,
				b.ipt4(), "-w", "-t", "mangle", "-A", chain, "-i", iface, "-s", gw, "-j", "RETURN") {
				ok = false
			}
		}
	}
	if ipv6 && hasBinary(b.ipt6()) && !runLogged("routing: add gateway egress guard "+chain,
		b.ipt6(), "-w", "-t", "mangle", "-A", chain, "-i", iface, "-j", "RETURN") {
		ok = false
	}
	return ok
}

func (b *routeIptBackend) addRedirectDrop(chain, iface string) {
	cmd := b.ipt4()
	if iface == "" || !hasBinary(cmd) {
		return
	}
	runLogged("routing: add redirect drop "+chain,
		cmd, "-w", "-t", "mangle", "-A", chain, "-o", iface, "-p", "icmp", "--icmp-type", "redirect", "-j", "DROP")
}

func (b *routeIptBackend) sharesFamilies() bool { return false }

func (b *routeIptBackend) learnedSharesStatic() bool { return true }

func (b *routeIptBackend) addMarkRestoreRule(chain string, v6 bool, sourceIface string, mark uint32) {
	cmd := b.iptFor(v6)
	if !hasBinary(cmd) {
		return
	}
	m := fmt.Sprintf("0x%x", routeSetMarkMask)
	args := []string{"-w", "-t", "mangle", "-A", chain}
	if sourceIface != "" {
		args = append(args, "-i", sourceIface)
	}
	args = append(args,
		"-m", "connmark", "--mark", fmt.Sprintf("0x%x/0x%x", hostRouteCTMark, hostRouteCTMark),
		"-m", "connmark", "--mark", fmt.Sprintf("0x%x/0x%x", mark, routeSetMarkMask),
		"-m", "conntrack", "--ctdir", "ORIGINAL",
		"-m", "conntrack", "!", "--ctstate", "NEW",
		"-j", "CONNMARK", "--restore-mark", "--nfmask", m, "--ctmask", m,
	)
	runLogged("routing: add mark restore rule "+chain, append([]string{cmd}, args...)...)
}

func routeIptInjectedMarkArgs(chain, setName string, mark, queueMark uint32, source []string) []string {
	args := []string{
		"-w", "-t", "mangle", "-A", chain,
		"-m", "mark", "--mark", fmt.Sprintf("0x%x/0x%x", queueMark, queueMark),
	}
	args = append(args, source...)
	args = append(args, "-m", "set", "--match-set", setName, "dst")
	return append(args, routeIptSetMarkArgs(mark)...)
}

func (b *routeIptBackend) addInjectedMarkRule(chain string, v6 bool, setName string, mark, queueMark uint32, sources []config.DeviceMatch) {
	cmd := b.iptFor(v6)
	if !hasBinary(cmd) {
		return
	}
	usable := routeInjectedSourcesForFamily(sources, v6)
	if len(usable) == 0 {
		runLogged("routing: add injected mark rule "+chain,
			append([]string{cmd}, routeIptInjectedMarkArgs(chain, setName, mark, queueMark, nil)...)...)
		return
	}
	for _, m := range usable {
		args, ok := iptMatchArgs(m, v6)
		if !ok {
			continue
		}
		runLogged("routing: add injected mark rule "+chain,
			append([]string{cmd}, routeIptInjectedMarkArgs(chain, setName, mark, queueMark, args)...)...)
	}
}

func routeIsPreChainName(target string) bool {
	return strings.HasPrefix(target, routeChainPrefix) && strings.HasSuffix(target, "_pre")
}

func routeIptJumpArgs(table, baseChain, targetChain string, atTop bool) []string {
	if atTop {
		return []string{"-w", "-t", table, "-I", baseChain, "1", "-j", targetChain}
	}
	return []string{"-w", "-t", table, "-A", baseChain, "-j", targetChain}
}

var iptHoldJumpMatch = []string{"-m", "mark", "--mark", "0x0/0x0"}

func routeIptHoldJumpArgs(table, baseChain, targetChain string, atTop bool) []string {
	args := []string{"-w", "-t", table, "-A", baseChain}
	if atTop {
		args = []string{"-w", "-t", table, "-I", baseChain, "1"}
	}
	return append(append(args, iptHoldJumpMatch...), "-j", targetChain)
}

func (b *routeIptBackend) ensureJumpRule(baseChain, targetChain string, isMangle bool, atTop bool) {
	table := iptTable(isMangle)
	for _, cmd := range b.iptBoth() {
		if !hasBinary(cmd) {
			continue
		}
		standing, readable := iptJumpLines(cmd, table, baseChain, func(t string) bool { return t == targetChain })
		switch {
		case !readable:
			iptDeleteJumpsTo(cmd, table, baseChain, targetChain)
			iptAddJump(cmd, table, baseChain, targetChain, atTop)
		case len(standing) == 0:
			iptAddJump(cmd, table, baseChain, targetChain, atTop)
		default:
			iptSwapJump(cmd, table, baseChain, targetChain, atTop, len(standing))
		}
	}
}

func iptAddJump(cmd, table, parent, target string, atTop bool) bool {
	return runLogged("routing: add jump "+parent+"->"+target,
		append([]string{cmd}, routeIptJumpArgs(table, parent, target, atTop)...)...)
}

func iptDeleteJumpsBySpec(cmd, table, parent, target string, match []string, upTo int) int {
	args := append(append([]string{cmd, "-w", "-t", table, "-D", parent}, match...), "-j", target)
	deleted := 0
	for deleted < upTo {
		if _, err := run(args...); err != nil {
			break
		}
		deleted++
	}
	return deleted
}

func iptSwapJump(cmd, table, parent, target string, atTop bool, standing int) {
	held := runLogged("routing: hold jump "+parent+"->"+target,
		append([]string{cmd}, routeIptHoldJumpArgs(table, parent, target, atTop)...)...)
	if held {
		plain := iptDeleteJumpsBySpec(cmd, table, parent, target, nil, standing)
		if !iptAddJump(cmd, table, parent, target, atTop) {
			return
		}
		holds := 1 + standing - plain
		if iptDeleteJumpsBySpec(cmd, table, parent, target, iptHoldJumpMatch, holds) == holds {
			return
		}
	}
	iptDeleteJumpsTo(cmd, table, parent, target)
	iptAddJump(cmd, table, parent, target, atTop)
}

func (b *routeIptBackend) jumpPrepends(atTop bool) bool { return atTop }

func (b *routeIptBackend) deleteJumpRules(baseChain, targetChain string, isMangle bool) {
	table := iptTable(isMangle)
	for _, cmd := range b.iptBoth() {
		if !hasBinary(cmd) {
			continue
		}
		iptDeleteJumpsTo(cmd, table, baseChain, targetChain)
	}
}

func (b *routeIptBackend) addMasqueradeRule(chain string, mark uint32, iface string, v6 bool) {
	cmd := b.iptFor(v6)
	if !hasBinary(cmd) {
		return
	}
	markHex := fmt.Sprintf("0x%x/0x%x", mark, routeSetMarkMask)
	args := []string{cmd, "-w", "-t", "nat", "-A", chain, "-m", "mark", "--mark", markHex}
	args = append(args, "-o", iface, "-j", "MASQUERADE")
	runLogged("routing: add masquerade rule", args...)
}

func (b *routeIptBackend) addSNATRule(chain, setName, iface, srcIP string, mark uint32, v6 bool) {
	cmd := b.iptFor(v6)
	if !hasBinary(cmd) {
		return
	}
	markHex := fmt.Sprintf("0x%x/0x%x", mark, routeSetMarkMask)
	args := []string{cmd, "-w", "-t", "nat", "-A", chain,
		"-m", "mark", "--mark", markHex,
		"-m", "set", "--match-set", setName, "dst"}
	args = append(args, "-o", iface, "-j", "SNAT", "--to-source", srcIP)
	runLogged("routing: add snat rule", args...)
}

func (b *routeIptBackend) flushIPSet(name string) {
	if !hasBinary("ipset") {
		return
	}
	runLogged("routing: flush ipset "+name, "ipset", "flush", name)
}

func (b *routeIptBackend) destroyIPSet(name string) {
	if !hasBinary("ipset") {
		return
	}
	runLogged("routing: destroy ipset "+name, "ipset", "destroy", name)
}

func (b *routeIptBackend) hasIPSet(name string) bool {
	if !hasBinary("ipset") {
		return false
	}
	_, err := run("ipset", "list", "-t", name)
	return err == nil
}

func (b *routeIptBackend) clearAll() {
	for _, table := range []string{"mangle", "nat", "filter"} {
		for _, cmd := range b.iptBoth() {
			if !hasBinary(cmd) {
				continue
			}
			for _, parent := range iptBuiltinParents(table) {
				iptDeleteMatchingJumps(cmd, table, parent, "routing: cleanup leftover rule", func(t string) bool {
					return strings.HasPrefix(t, "b4r_")
				})
			}
			out2, _ := run(cmd, "-w", "-t", table, "-L", "-n")
			for _, line := range strings.Split(out2, "\n") {
				if !strings.HasPrefix(line, "Chain b4r_") {
					continue
				}
				chainName := strings.Fields(line)[1]
				runLogged("routing: flush leftover chain", cmd, "-w", "-t", table, "-F", chainName)
				runLogged("routing: delete leftover chain", cmd, "-w", "-t", table, "-X", chainName)
			}
		}
	}

	for _, cmd := range b.iptBoth() {
		if !hasBinary(cmd) {
			continue
		}
		sweepProxyInputAcceptsIpt(cmd)
	}

	// Clean up stale b4r_* ipsets
	if hasBinary("ipset") {
		out, _ := run("ipset", "list", "-n")
		var dscpSets []string
		for _, name := range strings.Split(strings.TrimSpace(out), "\n") {
			name = strings.TrimSpace(name)
			switch {
			case strings.HasPrefix(name, "b4r_"):
				runLogged("routing: flush leftover ipset", "ipset", "flush", name)
				runLogged("routing: destroy leftover ipset", "ipset", "destroy", name)
			case strings.HasPrefix(name, dscpIptSetPrefix):
				dscpSets = append(dscpSets, name)
			}
		}
		dscpIptDestroySets(dscpSets)
	}
}
