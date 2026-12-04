package tun

import (
	"fmt"
	"net"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/engine"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/tables"
)

const (
	tunCaptureChain    = "B4_TUN"
	tunGateChain       = "B4_TUN_GATE"
	tunProbeChain      = "B4_TUN_PROBE"
	tunDupSet          = "b4_tun_dup_v4"
	defaultSteerMark   = engine.TunSteerMark
	defaultClientMark  = engine.ClientMark
	defaultCapturePrio = 10
	capturePrioFloor   = 4
	clientLocalPrio    = 88
	clientBypassPrio   = 89
	queueLocalPrio     = 91
	queueBypassPrio    = 92
	reinjectLocalPrio  = 99
	bypassRulePrio     = 100
	localRetryLimit    = 1
	captureRetryLimit  = 1
)

const (
	dupSetMinMaxElem = 65536
	dupRuleWarnAt    = 100
)

func (r *routeManager) steerMarkStr() string {
	return fmt.Sprintf("0x%x/0x%x", defaultSteerMark, defaultSteerMark)
}

func (r *routeManager) resolveCaptureMode() string {
	r.noConnbytes = !iptablesMatchSupported([]string{
		"-p", "tcp", "-m", "connbytes", "--connbytes-dir", "original",
		"--connbytes-mode", "packets", "--connbytes", "0:10", "-j", "ACCEPT",
	})
	if !r.noConnbytes {
		return "ports"
	}
	if r.localOnly {
		log.Warnf("TUN: xt_connbytes not available; whole connections on the capture ports go through %s instead of their first N packets (install xtables-addons / linux-modules-extra for first-N capture)", r.tunName)
		return "ports"
	}
	log.Warnf("TUN: xt_connbytes not available; capturing the whole default route instead of first-N packets (install xtables-addons / linux-modules-extra for first-N capture)")
	return "default"
}

func iptablesMatchSupported(spec []string) bool {
	run("iptables", "-t", "filter", "-F", tunProbeChain)
	run("iptables", "-t", "filter", "-X", tunProbeChain)
	if _, err := run("iptables", "-t", "filter", "-N", tunProbeChain); err != nil {
		return false
	}
	defer func() {
		run("iptables", "-t", "filter", "-F", tunProbeChain)
		run("iptables", "-t", "filter", "-X", tunProbeChain)
	}()
	_, err := run(append([]string{"iptables", "-t", "filter", "-A", tunProbeChain}, spec...)...)
	return err == nil
}

func (r *routeManager) setupPortCapture(srcIP string) error {
	if err := r.setupCaptureTable(); err != nil {
		return err
	}
	r.clientBypassOK.Store(true)
	if !r.localOnly {
		r.conflicts = r.warnOnSteerConflicts()
	}
	r.multiport = iptablesMatchSupported([]string{"-p", "tcp", "-m", "multiport", "--dports", "80,443", "-j", "ACCEPT"})
	r.ctdirOK = iptablesMatchSupported([]string{"-p", "tcp", "-m", "conntrack", "--ctdir", "ORIGINAL", "-j", "ACCEPT"})
	if !r.ctdirOK {
		log.Infof("TUN: xt_conntrack not available; the capture rules select TCP packets by port alone, not by conntrack direction")
	}
	r.ensureCaptureChain()
	r.rebuildCaptureChain()
	r.ensureCaptureJumps()
	log.Infof("TUN: port-capture mode - %s, routed into %s (steer mark %s, ip rule priority %d, table %d; everything b4 re-injects follows this router's own routing)",
		r.captureSummary(), r.tunName, r.steerMarkStr(), r.capturePrio, r.captureTable)
	return nil
}

func (r *routeManager) captureSummary() string {
	what := fmt.Sprintf("first %d tcp / %d udp packets on tcp ports %s, udp ports %s + DNS", r.tcpLimit, r.udpLimit, strings.Join(r.tcpPorts, ","), strings.Join(r.udpPorts, ","))
	if r.noConnbytes {
		what = fmt.Sprintf("whole connections on tcp ports %s, udp ports %s + DNS", strings.Join(r.tcpPorts, ","), strings.Join(r.udpPorts, ","))
	}
	if r.localOnly {
		what += ", this device's own traffic only"
	}
	return what
}

func (r *routeManager) setupCaptureTable() error {
	tableStr := strconv.Itoa(r.captureTable)
	steer := r.steerMarkStr()
	r.capturePrio = r.pickCapturePriority()
	if r.capturePrio != defaultCapturePrio {
		log.Infof("TUN: capture moved to ip rule priority %d to sit ahead of policy routing this router already had", r.capturePrio)
	}
	for {
		if _, err := run("ip", "rule", "del", "fwmark", steer, "lookup", tableStr); err != nil {
			break
		}
	}
	r.ensureLocalGuard()
	if _, err := run("ip", "rule", "add", "fwmark", steer, "lookup", tableStr, "priority", strconv.Itoa(r.capturePrio)); err != nil {
		return routingError("ip rule add (capture steer; needs kernel policy routing)", r.captureTable, err)
	}
	r.captureRulesAdded = true
	return r.replaceCaptureDefault(tableStr)
}

func (r *routeManager) replaceCaptureDefault(tableStr string) error {
	args := []string{"ip", "route", "replace", "default", "dev", r.tunName}
	if r.srcIP != "" {
		args = append(args, "src", r.srcIP)
	}
	args = append(args, "table", tableStr)
	if _, err := run(args...); err != nil {
		return fmt.Errorf("ip route replace default (capture table %s): %w", tableStr, err)
	}
	return nil
}

func (r *routeManager) ensureCaptureChain() int {
	out, err := run("iptables", "-t", "mangle", "-S", tunCaptureChain)
	if err == nil {
		return countChainRules(out, tunCaptureChain)
	}
	if _, err := run("iptables", "-t", "mangle", "-N", tunCaptureChain); err != nil {
		return -1
	}
	return 0
}

func countChainRules(dump, chain string) int {
	n := 0
	for _, line := range strings.Split(dump, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "-A "+chain+" ") {
			n++
		}
	}
	return n
}

func (r *routeManager) deviceFilterActive() bool {
	return r.devicesEnabled && len(r.devices) > 0
}

func gateMatchArgs(m config.DeviceMatch) ([]string, bool) {
	if m.IsIP() {
		if m.V6 {
			return nil, false
		}
		return []string{"-s", m.IP}, true
	}
	return []string{"-m", "mac", "--mac-source", strings.ToUpper(m.MAC)}, true
}

func (r *routeManager) ensureJump(base string, spec ...string) bool {
	if _, err := run(append([]string{"iptables", "-t", "mangle", "-C", base}, spec...)...); err == nil {
		return false
	}
	if _, err := run(append([]string{"iptables", "-t", "mangle", "-I", base}, spec...)...); err != nil {
		log.Warnf("TUN: failed to add capture jump from %s: %v", base, err)
		return false
	}
	return true
}

func (r *routeManager) removeJump(base string, spec ...string) {
	for {
		if _, err := run(append([]string{"iptables", "-t", "mangle", "-D", base}, spec...)...); err != nil {
			return
		}
	}
}

func (r *routeManager) ensureCaptureJumps() int {
	restored := 0
	if r.ensureJump("OUTPUT", "-j", tunCaptureChain) {
		restored++
	}

	if r.localOnly {
		r.removeJump("PREROUTING", "-j", tunCaptureChain)
		r.removeJump("PREROUTING", "-j", tunGateChain)
		return restored
	}

	if r.deviceFilterActive() {
		if r.ensureGateChain() {
			restored++
		}
		if r.ensureJump("PREROUTING", "-j", tunGateChain) {
			restored++
		}
		r.removeJump("PREROUTING", "-j", tunCaptureChain)
	} else {
		if r.ensureJump("PREROUTING", "-j", tunCaptureChain) {
			restored++
		}
		r.removeJump("PREROUTING", "-j", tunGateChain)
	}
	return restored
}

func (r *routeManager) ensureGateChain() bool {
	out, err := run("iptables", "-t", "mangle", "-S", tunGateChain)
	if err != nil {
		run("iptables", "-t", "mangle", "-N", tunGateChain)
		r.rebuildGateChain()
		return true
	}
	if !equalStringSet(gateRulesFromDump(out), r.desiredGateRules()) {
		r.rebuildGateChain()
		return true
	}
	return false
}

func gateRuleKey(rule string) string {
	source := strings.ToUpper(ruleFieldValue(rule, "--mac-source"))
	if source == "" {
		source = strings.TrimSuffix(ruleFieldValue(rule, "-s"), "/32")
	}
	return strings.Join([]string{
		ruleFieldValue(rule, "-p"),
		ruleFieldValue(rule, "--sport") + ruleFieldValue(rule, "--sports"),
		ruleFieldValue(rule, "--tcp-flags"),
		ruleFieldValue(rule, "--ctdir"),
		source,
		ruleFieldValue(rule, "-j"),
	}, " ")
}

func gateRulesFromDump(out string) []string {
	var cur []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "-A "+tunGateChain) {
			cur = append(cur, gateRuleKey(line))
		}
	}
	return cur
}

func (r *routeManager) gateRules() [][]string {
	var rules [][]string
	target := tunCaptureChain
	if r.whiteIsBlack {
		target = "RETURN"
	} else {
		for _, reply := range append([][]string{dnsAnswerMatch}, r.replyMatches()...) {
			rules = append(rules, slices.Concat(reply, []string{"-j", tunCaptureChain}))
		}
	}
	for _, m := range r.devices {
		if match, ok := gateMatchArgs(m); ok {
			rules = append(rules, slices.Concat(match, []string{"-j", target}))
		}
	}
	if r.whiteIsBlack {
		rules = append(rules, []string{"-j", tunCaptureChain})
	}
	return rules
}

func (r *routeManager) desiredGateRules() []string {
	var want []string
	for _, rule := range r.gateRules() {
		want = append(want, gateRuleKey(strings.Join(rule, " ")))
	}
	return want
}

func (r *routeManager) rebuildGateChain() {
	run("iptables", "-t", "mangle", "-F", tunGateChain)
	for _, rule := range r.gateRules() {
		run(append([]string{"iptables", "-t", "mangle", "-A", tunGateChain}, rule...)...)
	}
}

func (r *routeManager) desiredCaptureExclusions() []string {
	if r.skipTables {
		return nil
	}
	return tables.RoutingActiveIPSetNames(true, false)
}

type captureRule struct {
	spec  []string
	local string
	soft  bool
	steer bool
}

func discoveryCaptureReturns(queueMark, flow, injected uint) [][]string {
	var specs [][]string
	if flow != 0 && flow&queueMark != queueMark {
		specs = append(specs, []string{"-m", "mark", "--mark", fmt.Sprintf("0x%x/0xffffffff", flow), "-j", "RETURN"})
	}
	if bare := injected &^ engine.ReinjectMarkBit; bare != 0 && bare&queueMark != queueMark {
		specs = append(specs, []string{"-m", "mark", "--mark", fmt.Sprintf("0x%x/0x%x", bare, uint32(0xffffffff)&^engine.ReinjectMarkBit), "-j", "RETURN"})
	}
	return specs
}

func discoveryMarkReturned(queueMark, flow, injected, mark uint) bool {
	bare := injected &^ engine.ReinjectMarkBit
	return mark&queueMark == queueMark ||
		(flow != 0 && mark == flow) ||
		(bare != 0 && mark&^engine.ReinjectMarkBit == bare)
}

func (r *routeManager) captureChainRules(excl, local []string) []captureRule {
	rules := []captureRule{
		{spec: []string{"-m", "mark", "--mark", fmt.Sprintf("0x%x/0x%x", r.mark, r.mark), "-j", "RETURN"}},
	}
	for _, spec := range discoveryCaptureReturns(r.mark, r.discoveryFlow, r.discoveryInjected) {
		rules = append(rules, captureRule{spec: spec})
	}
	rules = append(rules,
		captureRule{spec: []string{"-m", "mark", "--mark", fmt.Sprintf("0x%x/0x%x", defaultClientMark, defaultClientMark), "-j", "RETURN"}},
		captureRule{spec: []string{"-m", "mark", "--mark", config.SelfDialSkipMarkMatch(), "-j", "RETURN"}},
		captureRule{spec: []string{"-m", "mark", "--mark", fmt.Sprintf("0x%x/0x%x", config.TelegramBridgeMark, config.PerSetRouteMarkBits), "-j", "RETURN"}},
	)
	telegramSet := fmt.Sprintf("0x%x/0x%x", config.TelegramSetDialMark, config.SelfDialSkipMatchMask)
	for _, set := range excl {
		rules = append(rules, captureRule{spec: []string{"-m", "mark", "!", "--mark", telegramSet, "-m", "set", "--match-set", set, "dst", "-j", "RETURN"}, soft: true})
	}

	var replies []captureRule
	for _, spec := range append(r.dnsSteerSpecs(), r.replySteerSpecs()...) {
		replies = append(replies, captureRule{spec: spec})
	}
	var locals []captureRule
	for _, cidr := range local {
		locals = append(locals, captureRule{spec: []string{"-d", cidr, "-j", "RETURN"}, local: cidr})
	}

	switch {
	case r.localOnly:
		if r.outGateway != "" {
			rules = append(rules, captureRule{spec: []string{"-d", r.outGateway, "-p", "udp", "--dport", "53", "-j", "MARK", "--set-xmark", r.steerMarkStr()}})
		}
		rules = append(rules, locals...)
		rules = append(rules, replies...)
	case r.reinjectReachesLocal():
		rules = append(rules, replies...)
		rules = append(rules, locals...)
	default:
		rules = append(rules, locals...)
		rules = append(rules, replies...)
	}

	for _, spec := range r.steerSpecs() {
		rules = append(rules, captureRule{spec: spec, steer: true})
	}
	return rules
}

func (r *routeManager) rebuildCaptureChain() {
	if r.stopping() {
		return
	}
	excl := r.desiredCaptureExclusions()
	local, localOK := r.desiredLocalNets()
	if !localOK {
		local = r.localNetsWanted
	}

	if _, err := run("iptables", "-t", "mangle", "-F", tunCaptureChain); err != nil {
		r.rebuildPending = true
		log.Warnf("TUN: could not flush %s to rebuild it, so it keeps its current rules until the next check: %v", tunCaptureChain, err)
		return
	}
	r.rebuildPending = false
	r.dupSetActive = r.prepareDupSet()

	applied := make([]string, 0, len(local))
	installed, missing := 0, 0
	steerWanted, steerInstalled := 0, 0
	for _, rule := range r.captureChainRules(excl, local) {
		if r.stopping() {
			r.captureInstalled = installed
			log.Infof("TUN: stopping, so the rebuild of %s ends after %d rule(s)", tunCaptureChain, installed)
			return
		}
		if rule.steer {
			steerWanted++
		}
		_, err := run(append([]string{"iptables", "-t", "mangle", "-A", tunCaptureChain}, rule.spec...)...)
		switch {
		case err == nil:
			installed++
			if rule.steer {
				steerInstalled++
			}
			if rule.local != "" {
				applied = append(applied, rule.local)
			}
		case rule.soft:
			log.Tracef("TUN: capture rule %v not added: %v", rule.spec, err)
		case rule.local != "":
			log.Warnf("TUN: could not exempt local network %s from capture (%v); traffic between your own subnets on a captured port will be sent out %s instead of staying local", rule.local, err, r.outIface)
		default:
			missing++
			log.Warnf("TUN: failed to add capture rule %v: %v", rule.spec, err)
		}
	}
	if missing == 0 {
		r.captureRetries = 0
	}
	if steerWanted > 0 && steerInstalled == 0 {
		log.Errorf("TUN: none of the %d rules that steer traffic into %s could be installed (see the warnings above; the MARK target may be missing from this kernel), so b4 processes no traffic", steerWanted, r.tunName)
	}
	r.captureInstalled = installed
	r.captureMissing = missing
	if len(applied) > 0 {
		log.Tracef("TUN: %d directly connected network(s) exempted from capture: %s", len(applied), strings.Join(applied, ", "))
	}

	if !equalStringSet(local, r.localNetsWanted) {
		r.localRetries = 0
	}
	r.captureExcl = excl
	r.localNets = applied
	r.localNetsWanted = local
}

func (r *routeManager) stopping() bool {
	select {
	case <-r.quit:
		return true
	default:
		return false
	}
}

var lookPath = exec.LookPath

var fillDupSet = func(entries []string, maxElem int) error {
	return tables.IPSet{Name: tunDupSet, Family: "inet", Entries: entries, MaxElem: maxElem}.Create()
}

func (r *routeManager) prepareDupSet() bool {
	destroyDupSet()
	if len(r.dupIPs) == 0 {
		r.dupCaptureNote = ""
		return false
	}
	if _, err := lookPath("ipset"); err != nil {
		r.noteDupCapture(false, "the ipset command is not installed")
		return false
	}
	if r.dupSetProbed && !r.dupSetMatchOK {
		r.noteDupCapture(false, "the xt_set probe failed")
		return false
	}
	if err := fillDupSet(r.dupIPs, dupSetMaxElem(len(r.dupIPs))); err != nil {
		destroyDupSet()
		r.noteDupCapture(false, err.Error())
		return false
	}
	if !r.dupSetProbed {
		r.dupSetMatchOK = iptablesMatchSupported([]string{"-m", "set", "--match-set", tunDupSet, "dst", "-j", "ACCEPT"})
		r.dupSetProbed = true
	}
	if !r.dupSetMatchOK {
		destroyDupSet()
		r.noteDupCapture(false, "the xt_set probe failed")
		return false
	}
	r.noteDupCapture(true, "")
	return true
}

func dupSetMaxElem(n int) int {
	return max(dupSetMinMaxElem, 2*n)
}

func (r *routeManager) noteDupCapture(viaSet bool, reason string) {
	note := fmt.Sprintf("%t %d %s", viaSet, len(r.dupIPs), reason)
	if note == r.dupCaptureNote {
		return
	}
	r.dupCaptureNote = note
	if viaSet {
		log.Infof("TUN: %d packet duplication address(es) are captured through the ipset %s", len(r.dupIPs), tunDupSet)
		return
	}
	msg := fmt.Sprintf("TUN: %d packet duplication address(es) get a capture rule each because %s; a long list slows every rebuild of %s and every packet that walks it, which an ipset (the ipset command and the xt_set kernel module) avoids", len(r.dupIPs), reason, tunCaptureChain)
	if len(r.dupIPs) >= dupRuleWarnAt {
		log.Warnf("%s", msg)
		return
	}
	log.Infof("%s", msg)
}

func destroyDupSet() {
	if _, err := lookPath("ipset"); err != nil {
		return
	}
	run("ipset", "destroy", tunDupSet)
}

func (r *routeManager) desiredLocalNets() ([]string, bool) {
	out, err := run("ip", "-4", "-o", "addr", "show", "scope", "global")
	if err != nil {
		log.Warnf("TUN: could not list this router's own networks (%v), keeping the exemptions already in place", err)
		return nil, false
	}
	return parseLocalNets(out, r.tunName), true
}

func parseLocalNets(out, skipIface string) []string {
	seen := make(map[string]bool)
	var nets []string
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		iface := ""
		cidr := ""
		for i, f := range fields {
			switch f {
			case "inet":
				if i+1 < len(fields) {
					cidr = fields[i+1]
				}
			case "dev":
				if i+1 < len(fields) {
					iface = fields[i+1]
				}
			}
		}
		if iface == "" && len(fields) > 1 {
			iface = fields[1]
		}
		if cidr == "" || iface == skipIface {
			continue
		}
		network := cidrNetwork(cidr)
		if network == "" || seen[network] {
			continue
		}
		seen[network] = true
		nets = append(nets, network)
	}
	sort.Strings(nets)
	return nets
}

func cidrNetwork(cidr string) string {
	_, ipnet, err := net.ParseCIDR(cidr)
	if err != nil {
		return ""
	}
	return ipnet.String()
}

var dnsAnswerMatch = []string{"-p", "udp", "--sport", "53"}

func (r *routeManager) dnsSteerSpecs() [][]string {
	mark := []string{"-j", "MARK", "--set-xmark", r.steerMarkStr()}
	return [][]string{
		append([]string{"-p", "udp", "--dport", "53"}, mark...),
		slices.Concat(dnsAnswerMatch, mark),
	}
}

func (r *routeManager) ctdirMatch(dir string) []string {
	if !r.ctdirOK {
		return nil
	}
	return []string{"-m", "conntrack", "--ctdir", dir}
}

func (r *routeManager) replyMatches() [][]string {
	if !r.replyCapture {
		return nil
	}
	reply := r.ctdirMatch("REPLY")
	var matches [][]string
	if r.multiport {
		for _, chunk := range chunkPorts(r.tcpPorts, 15) {
			matches = append(matches, slices.Concat([]string{"-p", "tcp", "-m", "multiport", "--sports", strings.Join(chunk, ","), "--tcp-flags", "RST", "RST"}, reply))
		}
		return matches
	}
	for _, p := range r.tcpPorts {
		matches = append(matches, slices.Concat([]string{"-p", "tcp", "--sport", p, "--tcp-flags", "RST", "RST"}, reply))
	}
	return matches
}

func (r *routeManager) replySteerSpecs() [][]string {
	mark := []string{"-j", "MARK", "--set-xmark", r.steerMarkStr()}
	var specs [][]string
	for _, m := range r.replyMatches() {
		specs = append(specs, slices.Concat(m, mark))
	}
	return specs
}

func (r *routeManager) steerSpecs() [][]string {
	steer := r.steerMarkStr()
	mark := []string{"-j", "MARK", "--set-xmark", steer}
	original := r.ctdirMatch("ORIGINAL")
	tcpRange := fmt.Sprintf("0:%d", r.tcpLimit)
	udpRange := fmt.Sprintf("0:%d", r.udpLimit)

	var specs [][]string
	cb := func(portRange string) []string {
		if r.noConnbytes {
			return nil
		}
		return []string{"-m", "connbytes", "--connbytes-dir", "original", "--connbytes-mode", "packets", "--connbytes", portRange}
	}

	if r.multiport {
		for _, chunk := range chunkPorts(r.tcpPorts, 15) {
			spec := append([]string{"-p", "tcp", "-m", "multiport", "--dports", strings.Join(chunk, ",")}, cb(tcpRange)...)
			spec = append(spec, original...)
			specs = append(specs, append(spec, mark...))
		}
		for _, chunk := range chunkPorts(r.udpPorts, 15) {
			spec := append([]string{"-p", "udp", "-m", "multiport", "--dports", strings.Join(chunk, ",")}, cb(udpRange)...)
			specs = append(specs, append(spec, mark...))
		}
	} else {
		for _, p := range r.tcpPorts {
			spec := append([]string{"-p", "tcp", "--dport", p}, cb(tcpRange)...)
			spec = append(spec, original...)
			specs = append(specs, append(spec, mark...))
		}
		for _, p := range r.udpPorts {
			spec := append([]string{"-p", "udp", "--dport", p}, cb(udpRange)...)
			specs = append(specs, append(spec, mark...))
		}
	}

	return append(specs, r.dupSteerSpecs(mark)...)
}

func (r *routeManager) dupSteerSpecs(mark []string) [][]string {
	if len(r.dupIPs) == 0 {
		return nil
	}
	var dests [][]string
	if r.dupSetActive {
		dests = [][]string{{"-m", "set", "--match-set", tunDupSet, "dst"}}
	} else {
		for _, ip := range r.dupIPs {
			dests = append(dests, []string{"-d", ip})
		}
	}

	original := r.ctdirMatch("ORIGINAL")
	var specs [][]string
	for _, dst := range dests {
		if r.multiport {
			for _, chunk := range chunkPorts(r.tcpPorts, 15) {
				spec := append(append([]string{"-p", "tcp"}, dst...), "-m", "multiport", "--dports", strings.Join(chunk, ","))
				spec = append(spec, original...)
				specs = append(specs, append(spec, mark...))
			}
		} else {
			for _, p := range r.tcpPorts {
				spec := append(append([]string{"-p", "tcp"}, dst...), "--dport", p)
				spec = append(spec, original...)
				specs = append(specs, append(spec, mark...))
			}
		}
	}
	return specs
}

func (r *routeManager) ensurePortCapture() {
	tableStr := strconv.Itoa(r.captureTable)
	steer := r.steerMarkStr()

	r.ensureLocalGuard()
	if !r.steerRulePresent(steer, tableStr) {
		if _, err := run("ip", "rule", "add", "fwmark", steer, "lookup", tableStr, "priority", strconv.Itoa(r.capturePrio)); err == nil {
			log.Infof("TUN: reconcile restored capture steer rule (mark %s -> table %s)", steer, tableStr)
		}
	}
	if out, _ := run("ip", "route", "show", "table", tableStr); !strings.Contains(out, "dev "+r.tunName) {
		if err := r.replaceCaptureDefault(tableStr); err == nil {
			log.Infof("TUN: reconcile restored capture default route (table %s)", tableStr)
		}
	}

	dirty, gateDirty := r.captureDirty, r.gateDirty
	r.captureDirty, r.gateDirty = false, false
	present := r.ensureCaptureChain()
	hooks := r.ensureCaptureJumps()
	if !r.localOnly {
		r.refreshSteerConflicts()
	}
	desired := r.desiredCaptureExclusions()
	localNow, localOK := r.desiredLocalNets()
	if !localOK {
		localNow = r.localNetsWanted
	}
	lost := present >= 0 && present < r.captureInstalled
	settingsChanged := dirty || gateDirty
	outside := lost || (hooks > 0 && !settingsChanged)
	if gateDirty && !dirty && hooks > 0 {
		log.Infof("TUN: device filter changed, updated the hooks into %s", tunCaptureChain)
	}
	if hooks > 0 && !lost && !settingsChanged {
		log.Warnf("TUN: %d capture hook(s) into %s (jumps or the device gate) were removed outside b4, so traffic stopped reaching %s; put them back", hooks, tunCaptureChain, r.tunName)
	}
	if outside {
		r.captureRestores++
		r.lastCaptureRestore = time.Now()
		tables.NoteCaptureRestore()
	}
	switch {
	case lost:
		log.Warnf("TUN: capture chain %s lost %d of %d rules (removed outside b4), so traffic stopped reaching %s; rebuilding it", tunCaptureChain, r.captureInstalled-present, r.captureInstalled, r.tunName)
		r.rebuildCaptureChain()
	case r.rebuildPending:
		log.Infof("TUN: retrying the rebuild of %s, whose flush failed at the previous check", tunCaptureChain)
		r.rebuildCaptureChain()
	case dirty:
		log.Infof("TUN: capture settings changed, rebuilding %s (%s)", tunCaptureChain, r.captureSummary())
		r.rebuildCaptureChain()
	case !equalStringSet(desired, r.captureExcl):
		log.Infof("TUN: reconcile refreshing capture exclusions (%d routing set(s))", len(desired))
		r.rebuildCaptureChain()
	case !equalStringSet(localNow, r.localNetsWanted):
		log.Infof("TUN: reconcile refreshing local-network exemptions (%d connected network(s))", len(localNow))
		r.rebuildCaptureChain()
	case len(r.localNets) != len(r.localNetsWanted) && r.localRetries < localRetryLimit:
		r.localRetries++
		log.Infof("TUN: reconcile retrying %d local-network exemption(s) that did not install", len(r.localNetsWanted)-len(r.localNets))
		r.rebuildCaptureChain()
	case r.captureMissing > 0 && r.captureRetries < captureRetryLimit:
		r.captureRetries++
		log.Infof("TUN: reconcile retrying %d capture rule(s) that did not install", r.captureMissing)
		r.rebuildCaptureChain()
	}
}

func (r *routeManager) steerRulePresent(steer, tableStr string) bool {
	out, err := run("ip", "rule", "show")
	if err != nil {
		return false
	}
	bare := strings.SplitN(steer, "/", 2)[0]
	for _, line := range strings.Split(out, "\n") {
		if !tables.RouteLookupMatchesTable(ruleFieldValue(line, "lookup"), tableStr) {
			continue
		}
		fw := ruleFieldValue(line, "fwmark")
		if fw == steer || fw == bare || strings.HasPrefix(fw, bare+"/") {
			return true
		}
	}
	return false
}

func (r *routeManager) teardownPortCapture() {
	if !r.captureRulesAdded {
		if r.localGuardAdded {
			r.removeLocalGuard()
		}
		return
	}
	tableStr := strconv.Itoa(r.captureTable)
	steer := r.steerMarkStr()

	for _, base := range []string{"PREROUTING", "OUTPUT"} {
		for {
			if _, err := run("iptables", "-t", "mangle", "-D", base, "-j", tunCaptureChain); err != nil {
				break
			}
		}
	}
	r.removeJump("PREROUTING", "-j", tunGateChain)
	run("iptables", "-t", "mangle", "-F", tunGateChain)
	run("iptables", "-t", "mangle", "-X", tunGateChain)
	run("iptables", "-t", "mangle", "-F", tunCaptureChain)
	run("iptables", "-t", "mangle", "-X", tunCaptureChain)
	destroyDupSet()

	for {
		if _, err := run("ip", "rule", "del", "fwmark", steer, "lookup", tableStr); err != nil {
			break
		}
	}
	if r.localGuardAdded {
		r.removeLocalGuard()
	}
	if _, err := run("ip", "route", "flush", "table", tableStr); err != nil {
		log.Tracef("TUN: capture table %s flush: %v", tableStr, err)
	}
	r.captureRulesAdded = false
}

func portMatches(sport uint16, ports []string) bool {
	for _, p := range ports {
		if i := strings.IndexByte(p, ':'); i >= 0 {
			lo, err1 := strconv.Atoi(p[:i])
			hi, err2 := strconv.Atoi(p[i+1:])
			if err1 == nil && err2 == nil && int(sport) >= lo && int(sport) <= hi {
				return true
			}
		} else if n, err := strconv.Atoi(p); err == nil && int(sport) == n {
			return true
		}
	}
	return false
}

func normalizePorts(ports []string) []string {
	out := make([]string, len(ports))
	for i, p := range ports {
		out[i] = strings.ReplaceAll(p, "-", ":")
	}
	return out
}

func chunkPorts(ports []string, size int) [][]string {
	if size < 1 {
		size = 1
	}
	var out [][]string
	for i := 0; i < len(ports); i += size {
		end := i + size
		if end > len(ports) {
			end = len(ports)
		}
		out = append(out, ports[i:end])
	}
	return out
}

func equalStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
