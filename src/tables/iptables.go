package tables

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/engine"
	"github.com/daniellavrushin/b4/log"
)

const (
	iptChainName        = "B4"
	iptForwardChainName = "B4_FORWARD"
)

type IPTablesManager struct {
	cfg              *config.Config
	useLegacy        bool
	multiportSupport map[string]bool  // per-binary cache (iptables vs ip6tables may differ)
	connbytesSupport map[string]error // per-binary cache
	ctdirSupport     map[string]bool
	socketSupport    map[string]bool
	connmarkSupport  map[string]bool  // per-binary cache
	nfqueueSupport   map[string]error // per-binary cache
	ipsetSupport     map[string]error
	rawQueueSupport  map[string]error
	dnsCopySupport   map[string]error
}

func NewIPTablesManager(cfg *config.Config, useLegacy bool) *IPTablesManager {
	return &IPTablesManager{cfg: cfg, useLegacy: useLegacy, multiportSupport: make(map[string]bool), connbytesSupport: make(map[string]error), ctdirSupport: make(map[string]bool), connmarkSupport: make(map[string]bool), socketSupport: make(map[string]bool), nfqueueSupport: make(map[string]error), ipsetSupport: make(map[string]error), rawQueueSupport: make(map[string]error), dnsCopySupport: make(map[string]error)}
}

func (im *IPTablesManager) iptablesBin() string {
	if im.useLegacy {
		return backendIPTablesLegacy
	}
	return backendIPTables
}

func (im *IPTablesManager) ip6tablesBin() string {
	if im.useLegacy {
		return backendIP6TablesLegacy
	}
	return backendIP6Tables
}

func (im *IPTablesManager) checkConnbytesSupport(ipt string) error {
	if err, ok := im.connbytesSupport[ipt]; ok {
		return err
	}

	connbytesSpec := []string{"-p", "tcp", "-m", "connbytes", "--connbytes-dir", "original",
		"--connbytes-mode", "packets", "--connbytes", "0:10"}
	ctdirOK, ctdirErr := im.probeModuleInTempChain(ipt, "filter", slices.Concat(connbytesSpec, iptCtdirMatch(true, "ORIGINAL"), []string{"-j", "ACCEPT"}))
	im.ctdirSupport[ipt] = ctdirOK
	if ctdirOK {
		im.connbytesSupport[ipt] = nil
		log.Tracef("IPTABLES[%s]: connbytes and conntrack direction matches are available", ipt)
		return nil
	}

	supported, probeErr := im.probeModuleInTempChain(ipt, "filter", slices.Concat(connbytesSpec, []string{"-j", "ACCEPT"}))
	if supported {
		im.connbytesSupport[ipt] = nil
		log.Tracef("IPTABLES[%s]: connbytes module is available", ipt)
		log.Warnf("IPTABLES[%s]: the conntrack direction match was rejected (%v), so the %s queue rules select TCP packets by port alone and b4 tells a client's packets from a server's replies by their ports; load the xt_conntrack kernel module to have them selected by conntrack direction", ipt, ctdirErr, iptFamilyLabel(ipt))
		return nil
	}

	err := fmt.Errorf("xt_connbytes kernel module is not available for %s (%w) - install it with: modprobe xt_connbytes (or apt install xtables-addons-common / linux-modules-extra-$(uname -r))", ipt, probeErr)
	if kmodPresent("xt_connbytes") {
		err = fmt.Errorf("%s rejected the connbytes match although the xt_connbytes kernel module is present (%w) - the iptables match library is missing (OpenWrt/Entware: opkg install iptables-mod-conntrack-extra) or another program kept rewriting the filter table while b4 was probing it", ipt, probeErr)
	}
	im.connbytesSupport[ipt] = err
	return err
}

func (im *IPTablesManager) checkNFQueueSupport(ipt string) error {
	if err, ok := im.nfqueueSupport[ipt]; ok {
		return err
	}

	supported, probeErr := im.probeModuleInTempChain(ipt, "mangle", []string{"-j", "NFQUEUE", "--queue-num", "0", "--queue-bypass"})
	if supported {
		im.nfqueueSupport[ipt] = nil
		log.Tracef("IPTABLES[%s]: NFQUEUE target is available", ipt)
		return nil
	}

	err := fmt.Errorf("%s rejected the NFQUEUE target (%w), so b4 cannot intercept packets - the usual cause is a missing queue module: load it with 'modprobe nfnetlink_queue xt_NFQUEUE' (OpenWrt/Entware: opkg install kmod-nfnetlink-queue kmod-ipt-nfqueue iptables-mod-nfqueue; Debian/Ubuntu: apt install linux-modules-extra-$(uname -r)), or switch b4 to TUN mode (queue.mode = \"tun\"), which does not need NFQUEUE", ipt, probeErr)
	im.nfqueueSupport[ipt] = err
	return err
}

// hasMultiportSupport checks if iptables multiport module is available
func (im *IPTablesManager) hasMultiportSupport(ipt string) bool {
	if result, ok := im.multiportSupport[ipt]; ok {
		return result
	}

	supported, _ := im.probeModuleInTempChain(ipt, "filter", []string{"-p", "tcp", "-m", "multiport", "--dports", "80,443", "-j", "ACCEPT"})
	im.multiportSupport[ipt] = supported
	if supported {
		log.Tracef("IPTABLES[%s]: multiport module is available", ipt)
	} else {
		log.Warnf("IPTABLES[%s]: multiport module not available, using individual port rules", ipt)
	}
	return supported
}

func (im *IPTablesManager) hasConnmarkSupport(ipt string) bool {
	if result, ok := im.connmarkSupport[ipt]; ok {
		return result
	}

	matchOK, _ := im.probeModuleInTempChain(ipt, "mangle", []string{"-m", "connmark", "--mark", "0x8000/0x8000", "-j", "RETURN"})
	targetOK, _ := im.probeModuleInTempChain(ipt, "mangle", []string{"-j", "CONNMARK", "--save-mark", "--nfmask", "0x8000", "--ctmask", "0x8000"})
	supported := matchOK && targetOK
	im.connmarkSupport[ipt] = supported
	if supported {
		log.Tracef("IPTABLES[%s]: connmark module is available", ipt)
	} else {
		log.Warnf("IPTABLES[%s]: connmark module not available, so the replies to b4's own lookups and probes reach its queue rules like those of a device", ipt)
	}
	return supported
}

var (
	socketMatchProven   sync.Map
	socketMatchUnusable sync.Map
	socketMatchWarned   sync.Map
)

func (im *IPTablesManager) hasSocketMatchSupport(ipt string) bool {
	if result, ok := im.socketSupport[ipt]; ok {
		return result
	}
	supported := im.probeSocketMatch(ipt)
	if im.socketSupport == nil {
		im.socketSupport = make(map[string]bool)
	}
	im.socketSupport[ipt] = supported
	return supported
}

func (im *IPTablesManager) probeSocketMatch(ipt string) bool {
	const module = "xt_socket"
	_, proven := socketMatchProven.Load(ipt)
	if !proven {
		if err := cachedProbeFailure(&socketMatchUnusable, ipt, module); err != nil {
			warnOwnReplySocketMissing(fmt.Sprintf("IPTABLES[%s]", ipt), "the socket match", err, "")
			return false
		}
	}
	spec := []string{"-m", "socket", "-j", "RETURN"}
	supported, err := im.probeModuleInTempChain(ipt, "mangle", spec)
	if !supported {
		loadKernelModuleList(module)
		supported, err = im.probeModuleInTempChain(ipt, "mangle", spec)
	}
	switch {
	case supported:
		socketMatchProven.Store(ipt, true)
		log.Tracef("IPTABLES[%s]: socket match is available", ipt)
	case proven:
		log.Debugf("IPTABLES[%s]: the socket match probe failed (%v) after it had worked, keeping the socket match", ipt, err)
		supported = true
	default:
		cacheProbeFailure(&socketMatchUnusable, ipt, module, err)
		warnOwnReplySocketMissing(fmt.Sprintf("IPTABLES[%s]", ipt), "the socket match", err, kmodMissingHint([]string{module}))
	}
	return supported
}

func warnOwnReplySocketMissing(label, what string, err error, hint string) {
	if _, warned := socketMatchWarned.LoadOrStore(label, true); warned {
		log.Debugf("%s: %s is still not available: %v", label, what, err)
		return
	}
	msg := fmt.Sprintf("%s: %s is not available (%v), so b4 keeps out of its queue the replies of every connection whose connection mark has all bits of the queue mark, not only those of its own lookups and probes. Firmware that writes its own connection marks, such as ASUS firmware with AiProtection on, gives such marks to device connections, and b4 then sees none of their SYN-ACKs, resets or DNS answers", label, what, err)
	if hint != "" {
		msg += ". " + hint
	}
	log.Warnf("%s", msg)
}

const ipsetProbeSet = "b4_ipset_probe"

var ipsetProbeMu sync.Mutex

var errNoProbeChain = errors.New("could not create probe chain")

var errProbeChainGone = errors.New("another program kept rewriting the table of the probe chain")

var probeChainMu sync.Mutex

var ipsetMatchProbe = func(im *IPTablesManager, ipt string) error {
	ipsetProbeMu.Lock()
	defer ipsetProbeMu.Unlock()
	family, set := "inet", ipsetProbeSet
	if strings.HasPrefix(ipt, "ip6") {
		family, set = "inet6", ipsetProbeSet+"6"
	}
	_, _ = run("ipset", "destroy", set)
	if _, err := run("ipset", "create", set, "hash:net", "family", family, "-exist"); err != nil {
		return fmt.Errorf("ipset does not work on this kernel (%v)", err)
	}
	defer func() { _, _ = run("ipset", "destroy", set) }()
	if ok, err := im.probeModuleInTempChain(ipt, "mangle", []string{"-m", "set", "--match-set", set, "dst", "-j", "RETURN"}); !ok {
		return fmt.Errorf("%s rejected the set match, which needs the xt_set kernel module and the iptables set extension (%w)", ipt, err)
	}
	return nil
}

func (im *IPTablesManager) ipsetUnusable(ipt string, teardown bool) string {
	if !hasBinary("ipset") {
		return "ipset binary not found (install ipset via your system package manager)"
	}
	if teardown {
		return ""
	}
	err, probed := im.ipsetSupport[ipt]
	if !probed {
		err = ipsetMatchProbe(im, ipt)
		if im.ipsetSupport == nil {
			im.ipsetSupport = make(map[string]error)
		}
		im.ipsetSupport[ipt] = err
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

const (
	probeAttempts   = 3
	probeRetryDelay = 300 * time.Millisecond
)

var probeSleep = time.Sleep

func (im *IPTablesManager) probeModuleInTempChain(ipt, table string, testSpec []string) (bool, error) {
	const tmpChain = "B4_MODULE_TEST"
	probeChainMu.Lock()
	defer probeChainMu.Unlock()
	var err error
	var chainGone bool
	for attempt := 1; attempt <= probeAttempts; attempt++ {
		chainGone, err = im.probeOnce(ipt, table, tmpChain, testSpec)
		if err == nil {
			return true, nil
		}
		if !chainGone || attempt == probeAttempts {
			break
		}
		log.Debugf("IPTABLES[%s]: another program rewrote the %s table while b4 was probing it (attempt %d of %d), retrying", ipt, table, attempt, probeAttempts)
		probeSleep(probeRetryDelay)
	}
	if chainGone {
		return false, fmt.Errorf("%w: %w", errProbeChainGone, err)
	}
	return false, err
}

func (im *IPTablesManager) probeOnce(ipt, table, tmpChain string, testSpec []string) (chainGone bool, err error) {
	_, _ = run(ipt, "-w", "-t", table, "-F", tmpChain)
	xout, xerr := run(ipt, "-w", "-t", table, "-X", tmpChain)
	if _, err := run(ipt, "-w", "-t", table, "-N", tmpChain); err != nil {
		if dscpTransient(xout, xerr) {
			return false, fmt.Errorf("could not clear probe chain %s: %w", tmpChain, xerr)
		}
		return im.existsChain(ipt, table, tmpChain), fmt.Errorf("%w %s: %w", errNoProbeChain, tmpChain, err)
	}
	defer func() {
		_, _ = run(ipt, "-w", "-t", table, "-F", tmpChain)
		_, _ = run(ipt, "-w", "-t", table, "-X", tmpChain)
	}()
	if _, err = run(append([]string{ipt, "-w", "-t", table, "-A", tmpChain}, testSpec...)...); err == nil {
		return false, nil
	}
	return !im.existsChain(ipt, table, tmpChain), err
}

func (im *IPTablesManager) existsChain(ipt, table, chain string) bool {
	_, err := run(ipt, "-w", "-t", table, "-S", chain)
	return err == nil
}

func (im *IPTablesManager) ensureChain(ipt, table, chain string) {
	if !im.existsChain(ipt, table, chain) {
		_, _ = run(ipt, "-w", "-t", table, "-N", chain)
	}
}

func (im *IPTablesManager) existsRule(ipt, table, chain string, spec []string) bool {
	_, err := run(append([]string{ipt, "-w", "-t", table, "-C", chain}, spec...)...)
	return err == nil
}

func (im *IPTablesManager) delAll(ipt, table, chain string, spec []string) bool {
	for {
		out, err := run(append([]string{ipt, "-w", "-t", table, "-D", chain}, spec...)...)
		if err != nil {
			return iptReportsAbsent(out, err) || strings.Contains(iptErrText(out, err), "does a matching rule exist")
		}
	}
}

type Rule struct {
	manager   *IPTablesManager
	IPT       string
	Table     string
	Chain     string
	Spec      []string
	Action    string
	BelowDSCP bool
	Position  int
}

func (r Rule) Apply() error {
	if r.manager.existsRule(r.IPT, r.Table, r.Chain, r.Spec) {
		return nil
	}
	op := "-A"
	var slot []string
	if strings.ToUpper(r.Action) == "I" {
		op = "-I"
		switch {
		case r.BelowDSCP:
			slot = dscpCaptureSlot(r.IPT)
		case r.Position > 1:
			slot = []string{strconv.Itoa(r.Position)}
		}
	}
	args := append([]string{r.IPT, "-w", "-t", r.Table, op, r.Chain}, slot...)
	_, err := run(append(args, r.Spec...)...)
	if err != nil {
		return fmt.Errorf("failed to apply rule [%s %s %s %s]: %w", r.IPT, r.Table, r.Chain, strings.Join(r.Spec, " "), err)
	}
	return nil
}

func (r Rule) Remove() {
	if keepManualRules {
		_, _ = run(append([]string{r.IPT, "-w", "-t", r.Table, "-D", r.Chain}, r.Spec...)...)
		return
	}
	r.manager.delAll(r.IPT, r.Table, r.Chain, r.Spec)
}

type Chain struct {
	manager *IPTablesManager
	IPT     string
	Table   string
	Name    string
}

func (c Chain) Ensure() {
	c.manager.ensureChain(c.IPT, c.Table, c.Name)
}

func (c Chain) Remove() {
	if c.manager.existsChain(c.IPT, c.Table, c.Name) {
		_, _ = run(c.IPT, "-w", "-t", c.Table, "-F", c.Name)
		_, _ = run(c.IPT, "-w", "-t", c.Table, "-X", c.Name)
	}
}

type SysctlSetting struct {
	Name    string
	Desired string
}

func b4SysctlSettings() []SysctlSetting {
	return []SysctlSetting{
		{Name: "net.netfilter.nf_conntrack_checksum", Desired: "0"},
		{Name: "net.netfilter.nf_conntrack_tcp_be_liberal", Desired: "1"},
	}
}

func (ipt *IPTablesManager) buildNFQSpec(queueStart, threads int) []string {
	if threads > 1 {
		start := strconv.Itoa(queueStart)
		end := strconv.Itoa(queueStart + threads - 1)
		return []string{"-j", "NFQUEUE", "--queue-balance", start + ":" + end, "--queue-bypass"}
	}
	return []string{"-j", "NFQUEUE", "--queue-num", strconv.Itoa(queueStart), "--queue-bypass"}
}

func isSysctlNumber(v string) bool {
	if v == "" {
		return false
	}
	for _, c := range v {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func (s SysctlSetting) Apply() {
	snap, err := readSysctlSnapshot()
	if err != nil {
		if sysctlSnapFirstWarning("read " + s.Name) {
			log.Errorf("TABLES: leaving %s as it is: the saved conntrack settings could not be read (%v), and b4 does not record a new original value over them. It stays as it is until b4 can read them, and this is logged once until reading works again", s.Name, err)
		} else {
			log.Tracef("TABLES: still leaving %s as it is: %v", s.Name, err)
		}
		return
	}
	sysctlSnapForgetWarning("read " + s.Name)
	if isSysctlNumber(snap[s.Name]) {
		sysctlSnapshotInUse(s.Name)
	} else {
		cur := getSysctl(s.Name)
		if !isSysctlNumber(cur) {
			log.Infof("TABLES: leaving %s alone for now: reading it gave %q rather than a number, so b4 would have nothing to put back on exit. b4 tries again on its next rules pass", s.Name, cur)
			return
		}
		snap[s.Name] = cur
		if err := saveSysctlSnapshot(snap); err != nil {
			if sysctlSnapFirstWarning("save " + s.Name) {
				log.Errorf("TABLES: leaving %s at %q rather than setting it to %s: b4 could not save its current value to put back on exit (%v). It stays as it is until b4 can save that value, and this is logged once until saving works again", s.Name, cur, s.Desired, err)
			} else {
				log.Tracef("TABLES: still leaving %s at %q: %v", s.Name, cur, err)
			}
			return
		}
		sysctlSnapForgetWarning("save " + s.Name)
	}
	setSysctl(s.Name, s.Desired)
	if s.Name == conntrackLiberalSysctl {
		warnIfStrictConntrackBites(snap[s.Name])
	}
}

func (s SysctlSetting) RevertBack() {
	if s.Name == conntrackLiberalSysctl && conntrackStrictWouldBite() {
		log.Warnf("TABLES: b4 is leaving %s at 1 rather than putting this router's 0 back: this firewall drops what strict TCP window tracking marks invalid, so restoring it would stop a large download finishing. A reboot resets it and b4 sets it again on the way up", conntrackLiberalSysctl)
		return
	}
	snap, err := readSysctlSnapshot()
	if err != nil {
		if sysctlSnapFirstWarning("revert read " + s.Name) {
			log.Warnf("TABLES: not putting %s back now: the saved conntrack settings could not be read (%v). This is logged once until reading works again", s.Name, err)
		} else {
			log.Tracef("TABLES: still not putting %s back: %v", s.Name, err)
		}
		return
	}
	sysctlSnapForgetWarning("revert read " + s.Name)
	v, ok := snap[s.Name]
	if !ok {
		return
	}
	if isSysctlNumber(v) {
		setSysctl(s.Name, v)
	} else {
		log.Warnf("TABLES: not putting %s back: the value b4 saved for it is %q, not a number", s.Name, v)
	}
	if sysctlSnapshotKeepsRestored(s.Name) {
		return
	}
	delete(snap, s.Name)
	if err := saveSysctlSnapshot(snap); err != nil {
		log.Warnf("TABLES: could not remove %s from the saved conntrack settings: %v", s.Name, err)
	}
}

type IPSet struct {
	Name    string
	Family  string // "inet" for IPv4, "inet6" for IPv6
	Entries []string
	MaxElem int
	Type    string

	collected *captureCollectedSet
}

func (s IPSet) Create() error {
	kind := s.Type
	if kind == "" {
		kind = "hash:net"
	}
	args := []string{"ipset", "create", s.Name, kind, "family", s.Family}
	if s.MaxElem > 0 {
		args = append(args, "maxelem", strconv.Itoa(s.MaxElem))
	}
	if _, err := run(append(args, "-exist")...); err != nil {
		return fmt.Errorf("failed to create ipset %s: %w", s.Name, err)
	}
	if _, err := run("ipset", "flush", s.Name); err != nil {
		return fmt.Errorf("failed to flush ipset %s: %w", s.Name, err)
	}

	entries := expandZeroPrefix(s.Entries)

	const batchSize = 10000
	for i := 0; i < len(entries); i += batchSize {
		end := i + batchSize
		if end > len(entries) {
			end = len(entries)
		}
		var sb strings.Builder
		for _, entry := range entries[i:end] {
			fmt.Fprintf(&sb, "add %s %s\n", s.Name, entry)
		}
		cmd := exec.Command("ipset", "restore", "-exist")
		cmd.Stdin = strings.NewReader(sb.String())
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("failed to populate ipset %s (batch %d-%d): %w (%s)", s.Name, i, end, err, strings.TrimSpace(out.String()))
		}
	}

	log.Tracef("Created ipset %s with %d entries", s.Name, len(entries))
	return nil
}

func (s IPSet) Destroy() {
	if _, err := run("ipset", "destroy", s.Name); err != nil {
		log.Tracef("Failed to destroy ipset %s: %v", s.Name, err)
	}
}

type Manifest struct {
	IPSets         []IPSet
	Chains         []Chain
	Rules          []Rule
	Stale          []Rule
	Sysctls        []SysctlSetting
	DNSQueries     map[string]dnsQueryPlacement
	ECHOnlyDNS     []string
	DirectionExact map[string]bool
}

func (m Manifest) Apply() error {
	for _, s := range m.IPSets {
		if err := s.Create(); err != nil {
			return err
		}
	}
	for _, c := range m.Chains {
		c.Ensure()
	}
	for _, r := range m.Rules {
		if err := r.Apply(); err != nil {
			return err
		}
	}
	for _, r := range m.Stale {
		r.Remove()
	}
	for _, s := range m.Sysctls {
		s.Apply()
	}
	return nil
}

func (m Manifest) RemoveRules() {
	removed := map[string]bool{}
	for i := len(m.Rules) - 1; i >= 0; i-- {
		r := m.Rules[i]
		key := strings.Join(append([]string{r.IPT, r.Table, r.Chain}, r.Spec...), " ")
		if keepManualRules && removed[key] {
			continue
		}
		removed[key] = true
		r.Remove()
	}
}

func (m Manifest) RemoveChains() {
	for i := len(m.Chains) - 1; i >= 0; i-- {
		m.Chains[i].Remove()
	}
}

func (m Manifest) DestroyIPSets() {
	for _, s := range m.IPSets {
		s.Destroy()
	}
}

func (m Manifest) RevertSysctls() {
	for _, s := range m.Sysctls {
		s.RevertBack()
	}
}

func iptFamilyLabel(ipt string) string {
	if strings.HasPrefix(ipt, "ip6") {
		return "IPv6"
	}
	return "IPv4"
}

func (manager *IPTablesManager) applyBinaries() []string {
	cfg := manager.cfg
	var ipts []string
	if cfg.Queue.IPv4Enabled && hasBinary(manager.iptablesBin()) {
		ipts = append(ipts, manager.iptablesBin())
	}
	if cfg.Queue.IPv6Enabled && hasBinary(manager.ip6tablesBin()) {
		ipts = append(ipts, manager.ip6tablesBin())
	}
	return ipts
}

func (manager *IPTablesManager) teardownBinaries() []string {
	var ipts []string
	for _, bin := range []string{manager.iptablesBin(), manager.ip6tablesBin()} {
		if hasBinary(bin) {
			ipts = append(ipts, bin)
		}
	}
	return ipts
}

func (manager *IPTablesManager) usableApplyBinaries() ([]string, error) {
	for _, bin := range []string{manager.iptablesBin(), manager.ip6tablesBin()} {
		if manager.cfg.IPFamilyEnabled(bin == manager.ip6tablesBin()) && !hasBinary(bin) {
			log.Warnf("IPTABLES[%s]: %s rules skipped, the %s binary was not found", bin, iptFamilyLabel(bin), bin)
		}
	}
	ipts := manager.applyBinaries()
	if len(ipts) == 0 {
		return nil, errors.New("no valid iptables binaries found")
	}
	var usable []string
	var lastErr error
	for _, ipt := range ipts {
		if err := manager.checkNFQueueSupport(ipt); err != nil {
			log.Warnf("IPTABLES[%s]: %s rules skipped, %v", ipt, iptFamilyLabel(ipt), err)
			lastErr = err
			continue
		}
		if err := manager.checkConnbytesSupport(ipt); err != nil {
			log.Warnf("IPTABLES[%s]: %s rules skipped, %v", ipt, iptFamilyLabel(ipt), err)
			lastErr = err
			continue
		}
		usable = append(usable, ipt)
	}
	if len(usable) == 0 {
		if lastErr == nil {
			lastErr = errors.New("no valid iptables binaries found")
		}
		return nil, lastErr
	}
	return usable, nil
}

const refusedProbeInterval = time.Minute

var (
	refusedBinaries map[string]bool
	refusedProbedAt time.Time
)

func (manager *IPTablesManager) findRefusedBinaries() map[string]bool {
	refused := map[string]bool{}
	for _, bin := range manager.applyBinaries() {
		err := errors.Join(manager.nfqueueSupport[bin], manager.connbytesSupport[bin])
		refused[bin] = err != nil && !dscpIptProbeBusy(err)
	}
	return refused
}

func (manager *IPTablesManager) buildManifest() (Manifest, error) {
	ipts, err := manager.usableApplyBinaries()
	if err != nil {
		return Manifest{}, err
	}
	return manager.buildManifestFor(ipts, false), nil
}

var errNoIPTables = errors.New("no valid iptables binaries found")

func (manager *IPTablesManager) buildTeardownManifest() (Manifest, error) {
	ipts := manager.teardownBinaries()
	if len(ipts) == 0 {
		return Manifest{}, errNoIPTables
	}
	if !keepManualRules {
		return manager.buildManifestFor(ipts, true), nil
	}
	var capturing, echOnly []string
	for _, ipt := range ipts {
		switch {
		case !iptChainGone(ipt, "mangle", iptChainName):
			capturing = append(capturing, ipt)
		case !iptChainGone(ipt, "mangle", captureChainPre):
			echOnly = append(echOnly, ipt)
		}
	}
	m := manager.buildManifestFor(capturing, true)
	for _, ipt := range echOnly {
		chains, rules, _ := manager.buildECHOnlyDNSManifest(ipt, captureChainPre)
		m.Chains = append(m.Chains, chains...)
		m.Rules = append(m.Rules, rules...)
	}
	return m, nil
}

func iptMarkAccept(mark uint) string {
	if mark == 0 {
		return "0x8000/0x8000"
	}
	return fmt.Sprintf("0x%x/0x%x", mark, mark)
}

func iptCtdirMatch(on bool, dir string) []string {
	if !on {
		return nil
	}
	return []string{"-m", "conntrack", "--ctdir", dir}
}

func iptConnmarkSave(value, mask, save uint) []string {
	saveHex := fmt.Sprintf("0x%x", save)
	return []string{"-m", "mark", "--mark", fmt.Sprintf("0x%x/0x%x", value, mask), "-j", "CONNMARK",
		"--save-mark", "--nfmask", saveHex, "--ctmask", saveHex}
}

func iptOwnConnmarkSave(mark uint) []string {
	return iptConnmarkSave(mark, mark|engine.ClientMark|engine.InjectedMarkBit, mark)
}

func iptInjectedConnmarkSave(mark uint) []string {
	return iptConnmarkSave(mark|engine.InjectedMarkBit, mark|engine.ClientMark|engine.InjectedMarkBit, engine.InjectedMarkBit)
}

func iptInjectedConnmarkMatch(mark uint) string {
	return fmt.Sprintf("0x%x/0x%x", engine.InjectedMarkBit, engine.InjectedMarkBit|mark)
}

func iptInjectedReplyReturn(mark uint) []string {
	return []string{"-p", "tcp", "-m", "connmark", "--mark", iptInjectedConnmarkMatch(mark), "--tcp-flags", "SYN,RST", "NONE", "-j", "RETURN"}
}

func iptOwnReplyReturn(markAccept string, replyDir, socket bool) []string {
	spec := append([]string{"-m", "connmark", "--mark", markAccept}, iptCtdirMatch(replyDir, "REPLY")...)
	if socket {
		spec = append(spec, "-m", "socket")
	}
	return append(spec, "-j", "RETURN")
}

func (manager *IPTablesManager) ownReplyReturnRules(ipt, chain, markAccept string, replyDir, teardown bool) (Rule, []Rule) {
	socket := teardown || manager.hasSocketMatchSupport(ipt)
	own := Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chain, Action: "I", Spec: iptOwnReplyReturn(markAccept, replyDir, socket)}
	var stale []Rule
	for _, dir := range []bool{false, true} {
		for _, sk := range []bool{false, true} {
			if dir != replyDir || sk != socket {
				r := own
				r.Spec = iptOwnReplyReturn(markAccept, dir, sk)
				stale = append(stale, r)
			}
		}
	}
	return own, stale
}

func (manager *IPTablesManager) queueRulesMatchDirection(ipt string, teardown bool) bool {
	if supported, probed := manager.ctdirSupport[ipt]; probed {
		return supported
	}
	return teardown
}

func queueJumpsFromForward(cfg *config.Config) bool {
	return routeDeviceGateFor(cfg).enabled
}

func (manager *IPTablesManager) forwardGateRules(ipt string, gate routeDeviceGate) []Rule {
	var rules []Rule
	target, action := iptChainName, "A"
	if gate.blacklist {
		rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: iptForwardChainName, Action: "A",
			Spec: []string{"-j", iptChainName}})
		target, action = "RETURN", "I"
	}
	v6 := strings.HasPrefix(ipt, "ip6")
	for _, m := range gate.matches {
		match, ok := iptMatchArgs(m, v6)
		if !ok {
			continue
		}
		rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: iptForwardChainName, Action: action,
			Spec: append(match, "-j", target)})
	}
	return rules
}

func ownPacketMark(mark uint) (value, mask uint32) {
	if mark == 0 {
		mark = 0x8000
	}
	value = uint32(mark)
	return value, (config.SelfDialSkipMatchMask &^ (engine.InjectedMarkBit | config.TelegramSetDialMark)) | value
}

func iptOwnPacketMark(mark uint) string {
	value, mask := ownPacketMark(mark)
	if mask == ^uint32(0) {
		return fmt.Sprintf("0x%x", value)
	}
	return fmt.Sprintf("0x%x/0x%x", value, mask)
}

func nftOwnPacketMark(mark uint) (mask, value string) {
	v, m := ownPacketMark(mark)
	return fmt.Sprintf("0x%x", m), fmt.Sprintf("0x%x", v)
}

func (manager *IPTablesManager) buildManifestFor(ipts []string, teardown bool) Manifest {
	cfg := manager.cfg
	queueNum := cfg.Queue.StartNum
	threads := cfg.Queue.Threads
	chainName := iptChainName
	preChainName := "B4_PREROUTING"
	markAccept := iptMarkAccept(cfg.Queue.Mark)
	ownPacket := iptOwnPacketMark(cfg.Queue.Mark)

	var ipsets []IPSet
	var chains []Chain
	var rules []Rule
	var stale []Rule
	dnsQueries := map[string]dnsQueryPlacement{}
	directionExact := map[string]bool{}

	for _, ipt := range ipts {
		ch := Chain{manager: manager, IPT: ipt, Table: "mangle", Name: chainName}
		chains = append(chains, ch)
		preCh := Chain{manager: manager, IPT: ipt, Table: "mangle", Name: preChainName}
		chains = append(chains, preCh)

		tcpConnbytesRange := fmt.Sprintf("0:%d", cfg.Queue.TCPConnBytesLimit)
		udpConnbytesRange := fmt.Sprintf("0:%d", cfg.Queue.UDPConnBytesLimit)

		placement := dnsHeldMangle
		if !teardown {
			placement = manager.dnsQueryPlacementFor(ipt)
			dnsQueries[ipt] = placement
		} else if keepManualRules {
			placement = installedDNSQueryPlacement(ipt)
		}

		dnsSpec := append(
			[]string{"-p", "udp", "--dport", "53"},
			manager.buildNFQSpec(queueNum, threads)...,
		)

		dnsResponseSpec := append(
			dnsAnswerMatch(placement != dnsHeldMangle),
			manager.buildNFQSpec(queueNum, threads)...,
		)

		// Collect and normalize TCP ports (default: 443)
		tcpPorts := cfg.CollectTCPPorts()
		for i, p := range tcpPorts {
			tcpPorts[i] = strings.ReplaceAll(p, "-", ":")
		}

		ctdir := manager.queueRulesMatchDirection(ipt, teardown)
		if !teardown {
			directionExact[ipt] = ctdir
		}
		replyDir, originalDir := iptCtdirMatch(ctdir, "REPLY"), iptCtdirMatch(ctdir, "ORIGINAL")

		// TCP response and SYN-ACK rules (PREROUTING)
		if manager.hasMultiportSupport(ipt) {
			tcpPortChunks := chunkPorts(tcpPorts, 15)
			for _, chunk := range tcpPortChunks {
				portList := strings.Join(chunk, ",")
				tcpResponseSpec := slices.Concat(
					[]string{"-p", "tcp", "-m", "multiport", "--sports", portList,
						"-m", "connbytes", "--connbytes-dir", "reply",
						"--connbytes-mode", "packets", "--connbytes", tcpConnbytesRange},
					replyDir,
					manager.buildNFQSpec(queueNum, threads),
				)
				synackSpec := slices.Concat(
					[]string{"-p", "tcp", "-m", "multiport", "--sports", portList,
						"--tcp-flags", "SYN,ACK", "SYN,ACK"},
					replyDir,
					manager.buildNFQSpec(queueNum, threads),
				)
				rstSpec := slices.Concat(
					[]string{"-p", "tcp", "-m", "multiport", "--sports", portList,
						"--tcp-flags", "RST", "RST"},
					replyDir,
					manager.buildNFQSpec(queueNum, threads),
				)
				rules = append(rules,
					Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: preChainName, Action: "I", Spec: tcpResponseSpec},
					Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: preChainName, Action: "I", Spec: synackSpec},
					Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: preChainName, Action: "I", Spec: rstSpec},
				)
			}
		} else {
			for _, port := range tcpPorts {
				tcpResponseSpec := slices.Concat(
					[]string{"-p", "tcp", "--sport", port,
						"-m", "connbytes", "--connbytes-dir", "reply",
						"--connbytes-mode", "packets", "--connbytes", tcpConnbytesRange},
					replyDir,
					manager.buildNFQSpec(queueNum, threads),
				)
				synackSpec := slices.Concat(
					[]string{"-p", "tcp", "--sport", port, "--tcp-flags", "SYN,ACK", "SYN,ACK"},
					replyDir,
					manager.buildNFQSpec(queueNum, threads),
				)
				rstSpec := slices.Concat(
					[]string{"-p", "tcp", "--sport", port, "--tcp-flags", "RST", "RST"},
					replyDir,
					manager.buildNFQSpec(queueNum, threads),
				)
				rules = append(rules,
					Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: preChainName, Action: "I", Spec: tcpResponseSpec},
					Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: preChainName, Action: "I", Spec: synackSpec},
					Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: preChainName, Action: "I", Spec: rstSpec},
				)
			}
		}

		if placement == dnsHeldMangle {
			rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: preChainName, Action: "I", Spec: dnsSpec})
		}
		rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: preChainName, Action: "I", Spec: dnsResponseSpec})

		rules = append(rules,
			Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chainName, Action: "I", Spec: iptMarkReturn(ownPacket)},
			Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chainName, Action: "I", Position: iptLocalDeliveryPosition,
				Spec: iptLocalDeliveryReturn()},
			Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chainName, Action: "I", Position: iptRouterOwnProxyPosition,
				Spec: iptRouterOwnProxyReturn()},
			Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chainName, Action: "A",
				Spec: []string{"-m", "mark", "--mark", telegramBridgeMarkMatch(), "-j", "RETURN"}},
			Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chainName, Action: "A",
				Spec: []string{"-m", "mark", "--mark", selfDialNoDPIMarkMatch(), "-j", "RETURN"}},
		)
		for _, mark := range captureProxySetMarks(cfg) {
			rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chainName, Action: "A",
				Spec: []string{"-m", "mark", "--mark", routeSetMarkRule(mark), "-j", "RETURN"}})
		}

		dupIPv4, dupIPv6 := cfg.CollectDuplicateIPs()
		var dupIPs []string
		var dupSetName string
		var dupSetFamily string
		if strings.HasPrefix(ipt, "iptables") {
			dupIPs = dupIPv4
			dupSetName = "b4_dup_v4"
			dupSetFamily = "inet"
		} else {
			dupIPs = dupIPv6
			dupSetName = "b4_dup_v6"
			dupSetFamily = "inet6"
		}
		dupQueueRules := func(setName string) []Rule {
			var out []Rule
			if manager.hasMultiportSupport(ipt) {
				for _, chunk := range chunkPorts(tcpPorts, 15) {
					dupSpec := slices.Concat(
						[]string{"-p", "tcp", "-m", "set", "--match-set", setName, "dst",
							"-m", "multiport", "--dports", strings.Join(chunk, ",")},
						originalDir,
						manager.buildNFQSpec(queueNum, threads),
					)
					out = append(out,
						Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chainName, Action: "A", Spec: dupSpec},
					)
				}
				return out
			}
			for _, port := range tcpPorts {
				dupSpec := slices.Concat(
					[]string{"-p", "tcp", "-m", "set", "--match-set", setName, "dst",
						"--dport", port},
					originalDir,
					manager.buildNFQSpec(queueNum, threads),
				)
				out = append(out,
					Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chainName, Action: "A", Spec: dupSpec},
				)
			}
			return out
		}
		dupSkip := ""
		if len(dupIPs) > 0 {
			dupSkip = manager.ipsetUnusable(ipt, teardown)
		}
		if dupSkip != "" {
			log.Warnf("%s; skipping duplicate-IPs rules for %s", dupSkip, dupSetName)
		} else if len(dupIPs) > 0 {
			ipsets = append(ipsets, IPSet{Name: dupSetName, Family: dupSetFamily, Entries: dupIPs})
			rules = append(rules, dupQueueRules(dupSetName)...)
		}
		collectedV6 := dupSetFamily == "inet6"
		if collectedDup, used := captureCollectedDupFill(cfg, collectedV6); used && captureCollectedEmitted(cfg) {
			collectedName := captureCollectedDupName(collectedV6)
			if reason := manager.ipsetUnusable(ipt, teardown); reason != "" {
				if !teardown {
					log.Warnf("%s; skipping the duplicate rules for collected addresses (%s)", reason, collectedName)
				}
			} else {
				collectedRules := dupQueueRules(collectedName)
				ipsets = append(ipsets, IPSet{Name: collectedName, Family: dupSetFamily, Type: "hash:ip", Entries: collectedDup,
					collected: &captureCollectedSet{v6: collectedV6, entries: slices.Clone(collectedDup), rules: collectedRules}})
				rules = append(rules, collectedRules...)
			}
		}

		// TCP outbound rules (B4 chain)
		if manager.hasMultiportSupport(ipt) {
			for _, chunk := range chunkPorts(tcpPorts, 15) {
				tcpSpec := slices.Concat(
					[]string{"-p", "tcp", "-m", "multiport", "--dports", strings.Join(chunk, ","),
						"-m", "connbytes", "--connbytes-dir", "original",
						"--connbytes-mode", "packets", "--connbytes", tcpConnbytesRange},
					originalDir,
					manager.buildNFQSpec(queueNum, threads),
				)
				rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chainName, Action: "A", Spec: tcpSpec})
			}
		} else {
			for _, port := range tcpPorts {
				tcpSpec := slices.Concat(
					[]string{"-p", "tcp", "--dport", port,
						"-m", "connbytes", "--connbytes-dir", "original",
						"--connbytes-mode", "packets", "--connbytes", tcpConnbytesRange},
					originalDir,
					manager.buildNFQSpec(queueNum, threads),
				)
				rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chainName, Action: "A", Spec: tcpSpec})
			}
		}

		udpPorts := cfg.CollectUDPPorts()
		for i, p := range udpPorts {
			udpPorts[i] = strings.ReplaceAll(p, "-", ":")
		}

		if placement != dnsHeldMangle {
			rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chainName, Action: "A", Spec: iptDNSQueryCaptureReturn()})
		}

		if manager.hasMultiportSupport(ipt) {
			// Use multiport for efficiency (batches up to 15 ports per rule)
			udpPortChunks := chunkPorts(udpPorts, 15)
			for _, chunk := range udpPortChunks {
				udpPortSpec := []string{"-p", "udp", "-m", "multiport", "--dports", strings.Join(chunk, ",")}
				udpSpec := append(
					append(udpPortSpec,
						"-m", "connbytes", "--connbytes-dir", "original",
						"--connbytes-mode", "packets", "--connbytes", udpConnbytesRange),
					manager.buildNFQSpec(queueNum, threads)...,
				)
				rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chainName, Action: "A", Spec: udpSpec})
			}
		} else {
			// Fallback: create individual rules for each port/range
			for _, port := range udpPorts {
				udpPortSpec := []string{"-p", "udp", "--dport", port}
				udpSpec := append(
					append(udpPortSpec,
						"-m", "connbytes", "--connbytes-dir", "original",
						"--connbytes-mode", "packets", "--connbytes", udpConnbytesRange),
					manager.buildNFQSpec(queueNum, threads)...,
				)
				rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: chainName, Action: "A", Spec: udpSpec})
			}
		}

		gate := routeDeviceGateFor(cfg)
		if teardown || gate.enabled {
			chains = append(chains, Chain{manager: manager, IPT: ipt, Table: "mangle", Name: iptForwardChainName})
		}
		if gate.enabled {
			rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "FORWARD", Action: "A",
				Spec: []string{"-j", iptForwardChainName}})
			rules = append(rules, manager.forwardGateRules(ipt, gate)...)
		} else {
			rules = append(rules,
				Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "POSTROUTING", Action: "I",
					Spec: []string{"-j", chainName}, BelowDSCP: true},
			)
		}

		rules = append(rules,
			Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "PREROUTING", Action: "I",
				Spec: []string{"-j", preChainName}},
			Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "OUTPUT", Action: "I", Spec: dnsResponseSpec},
		)
		if placement == dnsHeldMangle {
			rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "OUTPUT", Action: "I", Spec: dnsSpec})
		}
		rules = append(rules,
			Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "OUTPUT", Action: "I",
				Spec: []string{"-m", "mark", "--mark", markAccept, "-j", "ACCEPT"}},
		)
		if teardown || queueJumpsFromForward(cfg) {
			rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "OUTPUT", Action: "A",
				Spec: []string{"-j", chainName}})
		}

		if cfg.Queue.Mark != 0 && manager.hasConnmarkSupport(ipt) {
			mark := cfg.Queue.Mark
			rules = append(rules,
				Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "OUTPUT", Action: "I", Spec: iptOwnConnmarkSave(mark)},
				Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "OUTPUT", Action: "I", Spec: iptInjectedConnmarkSave(mark)},
			)
			if teardown || !cfg.AnySetTCPIncoming() {
				rules = append(rules, Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: preChainName, Action: "I", Spec: iptInjectedReplyReturn(mark)})
			}
			own, ownStale := manager.ownReplyReturnRules(ipt, preChainName, markAccept, ctdir, teardown)
			rules = append(rules, own)
			if teardown && !keepManualRules {
				rules = append(rules,
					Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "OUTPUT", Action: "I", Spec: iptConnmarkSave(mark, mark|engine.ClientMark, mark)},
					Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "OUTPUT", Action: "I", Spec: iptConnmarkSave(mark, mark, mark)},
				)
			} else {
				stale = append(stale, ownStale...)
			}
		}

		switch {
		case placement == dnsCopied:
			chains = append(chains, Chain{manager: manager, IPT: ipt, Table: "mangle", Name: iptDNSCopyChainName})
			rules = append(rules, iptDNSCopyRules(manager, ipt, ownPacket, uint16(dnsCopyGroup.Load()))...)
		case teardown && KernelDropsHeldTwin():
			chains = append(chains, Chain{manager: manager, IPT: ipt, Table: "mangle", Name: iptDNSCopyChainName})
			rules = append(rules, iptDNSCopyJumps(manager, ipt)...)
		}

		if placement == dnsHeldRaw || (teardown && RawTablePresent(ipt)) {
			chains = append(chains, Chain{manager: manager, IPT: ipt, Table: "raw", Name: iptRawChainName})
			rules = append(rules, iptRawDNSQueueRules(manager, ipt, ownPacket, dnsSpec)...)
		}
	}

	var echOnly []string
	if !teardown {
		echOnly = manager.echOnlyBinaries()
		for _, ipt := range echOnly {
			ec, er, es := manager.buildECHOnlyDNSManifest(ipt, preChainName)
			chains = append(chains, ec...)
			rules = append(rules, er...)
			stale = append(stale, es...)
		}
	}

	if cfg.System.Tables.Masquerade.Enabled {
		for _, ipt := range ipts {
			mc, mr := manager.buildMasqueradeManifest(ipt)
			chains = append(chains, mc...)
			rules = append(rules, mr...)
		}
	}

	if dnsTCPWanted(cfg) {
		for _, ipt := range append(append([]string(nil), ipts...), echOnly...) {
			isV6 := ipt == manager.ip6tablesBin()
			if !dnsTCPEnabledFamily(cfg, isV6) || !hasNATRedirectSupport(ipt, cfg.DNSTCPListenPort()) {
				continue
			}
			dc, dr := manager.buildDNSTCPManifest(ipt)
			chains = append(chains, dc...)
			rules = append(rules, dr...)
		}
	}

	mssIPSets, mssRules := manager.buildMSSManifestFor(ipts, preChainName, teardown)
	ipsets = append(ipsets, mssIPSets...)
	rules = append(rules, mssRules...)

	return Manifest{IPSets: ipsets, Chains: chains, Rules: rules, Stale: stale, Sysctls: b4SysctlSettings(), DNSQueries: dnsQueries, ECHOnlyDNS: echOnly, DirectionExact: directionExact}
}

func (manager *IPTablesManager) mssClampBinaries() []string {
	return manager.applyBinaries()
}

func (manager *IPTablesManager) buildMSSManifest(preChain string) (mssIPSets []IPSet, mssRules []Rule) {
	return manager.buildMSSManifestFor(manager.mssClampBinaries(), preChain, false)
}

func (manager *IPTablesManager) buildMSSManifestFor(ipts []string, preChain string, teardown bool) (mssIPSets []IPSet, mssRules []Rule) {
	cfg := manager.cfg
	global, globalSize := cfg.HasGlobalMSSClamp()
	deviceClamps := cfg.CollectDeviceMSSClamps()
	setClamps := cfg.CollectSetMSSClamps()
	if !global && len(deviceClamps) == 0 && len(setClamps) == 0 {
		return nil, nil
	}
	log.Infof("IPTABLES: adding MSS clamp rules")

	for _, ipt := range ipts {
		// Emit order matters: rules use `-I` (insert at top), so the LAST
		// rule emitted ends up FIRST in chain. TCPMSS does not terminate,
		// so the LAST matching rule wins. To get the precedence
		// per-set > per-device > global (matching nftables semantics),
		// emit per-set first (bottom of chain), then per-device, then global (top).

		isV6 := strings.HasPrefix(ipt, "ip6")
		for _, e := range setClamps {
			var ips []string
			var setName, setFamily string
			if isV6 {
				ips = e.IPv6
				setName = fmt.Sprintf("b4_mss_%d_v6", e.SetIdx)
				setFamily = "inet6"
			} else {
				ips = e.IPv4
				setName = fmt.Sprintf("b4_mss_%d_v4", e.SetIdx)
				setFamily = "inet"
			}
			collected := e.Collected && captureCollectedEmitted(cfg)
			if collected && setHasSourceForFamily(e.Sources, isV6) {
				collectedName := captureCollectedMSSName(e.SetIdx, isV6)
				if reason := manager.ipsetUnusable(ipt, teardown); reason != "" {
					if !teardown {
						log.Warnf("%s; skipping the per-set MSS clamp of set %q for collected addresses", reason, e.SetID)
					}
				} else {
					entries := captureCollectedMSSEntries(cfg, e, isV6)
					collectedRules := manager.setMSSRules(ipt, preChain, e, collectedName, isV6)
					mssIPSets = append(mssIPSets, IPSet{Name: collectedName, Family: setFamily, Type: "hash:ip", Entries: entries,
						collected: &captureCollectedSet{setID: e.SetID, v6: isV6, entries: slices.Clone(entries), rules: collectedRules}})
					mssRules = append(mssRules, collectedRules...)
					log.Infof("IPTABLES[%s]: per-set MSS clamp for the collected addresses of set %q (size: %d, addresses: %d)",
						ipt, e.SetID, e.Size, len(entries))
				}
			}
			hasIPs := len(ips) > 0
			macOnly := mssClampMACOnly(cfg, e)
			if !hasIPs && !macOnly {
				if mssClampUnresolved(cfg, e) && !collected {
					log.Infof("IPTABLES[%s]: per-set MSS clamp for set %q skipped: its IP targets resolve to no addresses yet", ipt, e.SetID)
				}
				continue
			}
			if !setHasSourceForFamily(e.Sources, isV6) {
				continue
			}
			if hasIPs {
				if reason := manager.ipsetUnusable(ipt, teardown); reason != "" {
					log.Warnf("%s; skipping per-set MSS for set %q", reason, e.SetID)
					continue
				}
			}
			matchSet := ""
			if hasIPs {
				mssIPSets = append(mssIPSets, IPSet{Name: setName, Family: setFamily, Entries: ips})
				matchSet = setName
			}
			mssRules = append(mssRules, manager.setMSSRules(ipt, preChain, e, matchSet, isV6)...)
			log.Infof("IPTABLES[%s]: per-set MSS clamp for set %q (size: %d, ips=%d sources=%d)",
				ipt, e.SetID, e.Size, len(ips), len(e.Sources))
		}

		if len(deviceClamps) > 0 {
			replyMinSize := 1460
			needsUnscopedReply := false
			for size, matches := range deviceClamps {
				tcpMSSSpec := fmt.Sprintf("%d", size)
				sized := 0
				for _, m := range matches {
					out, ok := iptSourceMatchArgs(m, isV6)
					if !ok {
						continue
					}
					spec := append(out, "-p", "tcp", "--dport", "443",
						"--tcp-flags", "SYN,RST", "SYN", "-j", "TCPMSS", "--set-mss", tcpMSSSpec)
					mssRules = append(mssRules,
						Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "FORWARD", Action: "I", Spec: spec},
					)
					sized++
					back, backOK := iptReplyMatchArgs(m, isV6)
					if !backOK {
						needsUnscopedReply = true
						if size < replyMinSize {
							replyMinSize = size
						}
						continue
					}
					reply := append(back, "-p", "tcp", "--sport", "443",
						"--tcp-flags", "SYN,RST", "SYN", "-j", "TCPMSS", "--set-mss", tcpMSSSpec)
					mssRules = append(mssRules,
						Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "FORWARD", Action: "I", Spec: reply},
					)
				}
				if sized == 0 {
					continue
				}
				log.Infof("IPTABLES[%s]: per-device MSS clamp for %d devices (size: %d)", ipt, sized, size)
			}

			if !global && needsUnscopedReply {
				mssRules = append(mssRules,
					Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "FORWARD", Action: "I",
						Spec: []string{"-p", "tcp", "--sport", "443",
							"--tcp-flags", "SYN,RST", "SYN", "-j", "TCPMSS", "--set-mss", fmt.Sprintf("%d", replyMinSize)}},
				)
			}
		}

		if global {
			tcpMSSSpec := fmt.Sprintf("%d", globalSize)
			mssRules = append(mssRules,
				Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "OUTPUT", Action: "I",
					Spec: []string{"-p", "tcp", "--dport", "443", "--tcp-flags", "SYN,RST", "SYN", "-j", "TCPMSS", "--set-mss", tcpMSSSpec}},
				Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "FORWARD", Action: "I",
					Spec: []string{"-p", "tcp", "--dport", "443", "--tcp-flags", "SYN,RST", "SYN", "-j", "TCPMSS", "--set-mss", tcpMSSSpec}},
				Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: preChain, Action: "I",
					Spec: []string{"-p", "tcp", "--sport", "443", "--tcp-flags", "SYN,RST", "SYN", "-j", "TCPMSS", "--set-mss", tcpMSSSpec}},
			)
			log.Infof("IPTABLES[%s]: global MSS clamp enabled (size: %d)", ipt, globalSize)
		}
	}
	return mssIPSets, mssRules
}

func (manager *IPTablesManager) setMSSRules(ipt, preChain string, e config.SetMSSClampEntry, setName string, isV6 bool) []Rule {
	tcpMSSSpec := fmt.Sprintf("%d", e.Size)
	var rules []Rule
	if len(e.Sources) > 0 {
		for _, src := range e.Sources {
			out, ok := iptSourceMatchArgs(src, isV6)
			if !ok {
				continue
			}
			for _, mac := range e.ExcludedMACs {
				out = append(out, "-m", "mac", "!", "--mac-source", mac)
			}
			spec := append(out, "-p", "tcp", "--dport", "443")
			if setName != "" {
				spec = append(spec, "-m", "set", "--match-set", setName, "dst")
			}
			spec = append(spec, "--tcp-flags", "SYN,RST", "SYN", "-j", "TCPMSS", "--set-mss", tcpMSSSpec)
			rules = append(rules,
				Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "FORWARD", Action: "I", Spec: spec},
			)
			back, backOK := iptReplyMatchArgs(src, isV6)
			if !backOK || len(e.ExcludedMACs) > 0 {
				continue
			}
			reply := append(back, "-p", "tcp", "--sport", "443")
			if setName != "" {
				reply = append(reply, "-m", "set", "--match-set", setName, "src")
			}
			reply = append(reply, "--tcp-flags", "SYN,RST", "SYN", "-j", "TCPMSS", "--set-mss", tcpMSSSpec)
			rules = append(rules,
				Rule{manager: manager, IPT: ipt, Table: "mangle", Chain: "FORWARD", Action: "I", Spec: reply},
			)
		}
		return rules
	}
	if setName == "" {
		return nil
	}
	return []Rule{
		{manager: manager, IPT: ipt, Table: "mangle", Chain: "OUTPUT", Action: "I",
			Spec: []string{"-p", "tcp", "--dport", "443",
				"-m", "set", "--match-set", setName, "dst",
				"--tcp-flags", "SYN,RST", "SYN", "-j", "TCPMSS", "--set-mss", tcpMSSSpec}},
		{manager: manager, IPT: ipt, Table: "mangle", Chain: "FORWARD", Action: "I",
			Spec: []string{"-p", "tcp", "--dport", "443",
				"-m", "set", "--match-set", setName, "dst",
				"--tcp-flags", "SYN,RST", "SYN", "-j", "TCPMSS", "--set-mss", tcpMSSSpec}},
		{manager: manager, IPT: ipt, Table: "mangle", Chain: preChain, Action: "I",
			Spec: []string{"-p", "tcp", "--sport", "443",
				"-m", "set", "--match-set", setName, "src",
				"--tcp-flags", "SYN,RST", "SYN", "-j", "TCPMSS", "--set-mss", tcpMSSSpec}},
	}
}

func (manager *IPTablesManager) ApplyMSSClamp() error {
	sets, rules := manager.buildMSSManifest("PREROUTING")
	if len(sets) == 0 && len(rules) == 0 {
		return nil
	}
	return Manifest{IPSets: sets, Rules: rules}.Apply()
}

func (manager *IPTablesManager) ClearMSSClamp() {
	ipts := manager.teardownBinaries()
	if keepManualRules {
		ipts = manager.mssClampBinaries()
	}
	sets, rules := manager.buildMSSManifestFor(ipts, "PREROUTING", true)
	m := Manifest{IPSets: sets, Rules: rules}
	m.RemoveRules()
	m.DestroyIPSets()
}

func (ipt *IPTablesManager) Apply() error {
	log.Infof("IPTABLES: adding rules")
	withdrawUDPDropSets()
	loadKernelModules()
	m, err := ipt.buildManifest()
	if err != nil {
		noteQueueDirectionExact(false, false)
		return err
	}
	narrowQueueDirectionExact(m.directionExactFamilies())
	if moves := append(dnsQueryPlacementMoves(m.DNSQueries), queueDirectionMoves(m.DirectionExact)...); len(moves) > 0 {
		for _, move := range moves {
			log.Infof("%s", move)
		}
		if err := ipt.Clear(); err != nil {
			log.Warnf("IPTABLES: clearing the rules before rebuilding them failed: %v", err)
		}
	}
	result := m.Apply()
	if trusted := ipt.cfg.DNSTrustedInterfaces(); len(trusted) > 0 {
		for _, chain := range m.Chains {
			if chain.Name == dnsTCPChainName && iptDNSTCPIngressInstalled(chain.IPT, trusted) {
				ipt.pruneDNSTCPIngress(chain.IPT, trusted)
			}
		}
	}
	noteQueueRulesApplied(m.DirectionExact, result == nil)
	refusedBinaries = ipt.findRefusedBinaries()
	if ipt.cfg.IPv6Uncaptured() {
		config.NoteIPv6CaptureFailed()
	}
	if result == nil {
		for _, s := range m.IPSets {
			if s.collected != nil {
				captureCollectedRecord(s.Name, s.collected)
			}
		}
		ipt.dropUnusedDNSQueryPlacement(m.DNSQueries)
		warnPortChangingDNSNat(m.DNSQueries)
		for _, bin := range m.ECHOnlyDNS {
			label := iptFamilyLabel(bin)
			log.Infof("IPTABLES[%s]: %s support is off, so %s DNS answers are queued only to remove ECH keys for the sets that ask for it", bin, label, label)
		}
	}
	noteDNSQueryPlacement(m.DNSQueries)

	if log.Level(log.CurLevel.Load()) >= log.LevelTrace {
		iptablesTrace, _ := run("sh", "-c", "cat /proc/net/netfilter/nfnetlink_queue && "+ipt.iptablesBin()+" -t mangle -vnL --line-numbers")
		log.Tracef("Current iptables mangle table:\n%s", iptablesTrace)
	}
	return result
}

func (ipt *IPTablesManager) Clear() error {
	m, err := ipt.buildTeardownManifest()
	if err != nil {
		return err
	}

	ipt.clearB4JumpRules()
	noteDNSQueryPlacement(nil)
	noteQueueRulesCleared()

	m.RemoveRules()
	time.Sleep(30 * time.Millisecond)
	m.RemoveChains()
	for _, bin := range ipt.teardownBinaries() {
		ipt.teardownMasqueradeChain(bin)
		ipt.teardownDNSTCPChain(bin)
	}
	m.DestroyIPSets()
	destroyOrphanMSSIPSets()
	if !keepManualRules {
		m.RevertSysctls()
	}
	return nil
}

func destroyOrphanMSSIPSets() {
	if !hasBinary("ipset") {
		return
	}
	out, err := run("ipset", "list", "-name")
	if err != nil {
		return
	}
	for _, name := range strings.Split(out, "\n") {
		name = strings.TrimSpace(name)
		if strings.HasPrefix(name, "b4_mss_") || name == captureCollectedDupName(false) || name == captureCollectedDupName(true) {
			_, _ = run("ipset", "destroy", name)
		}
	}
}

func iptDeleteListedLines(iptBin, table, chain string, match func(line string) bool) {
	for {
		out, err := run(iptBin, "-w", "-t", table, "-nL", chain, "--line-numbers")
		if err != nil {
			return
		}
		removed := false
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			if _, convErr := strconv.Atoi(fields[0]); convErr != nil {
				continue
			}
			if !match(line) {
				continue
			}
			if _, derr := run(iptBin, "-w", "-t", table, "-D", chain, fields[0]); derr == nil {
				removed = true
				break
			}
		}
		if !removed {
			break
		}
	}
}

func iptListLineTarget(line string) string {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return ""
	}
	return fields[1]
}

func (ipt *IPTablesManager) clearB4JumpRules() {
	for _, iptBin := range ipt.teardownBinaries() {
		// Clean POSTROUTING
		for {
			_, err := run(iptBin, "-w", "-t", "mangle", "-D", "POSTROUTING", "-j", "B4")
			if err != nil {
				break
			}
		}

		// Clean FORWARD
		iptDeleteListedLines(iptBin, "mangle", "FORWARD", func(line string) bool {
			target := iptListLineTarget(line)
			return target == "B4" || target == iptForwardChainName || (!keepManualRules && target == "RETURN" && strings.Contains(line, "MAC "))
		})

		for {
			_, err := run(iptBin, "-w", "-t", "mangle", "-D", "PREROUTING", "-j", "B4_PREROUTING")
			if err != nil {
				break
			}
		}

		for !keepManualRules {
			out, _ := run(iptBin, "-w", "-t", "mangle", "--line-numbers", "-nL", "PREROUTING")
			lines := strings.Split(out, "\n")
			removed := false
			for _, line := range lines {
				isDNS := strings.Contains(line, "spt:53") && strings.Contains(line, "NFQUEUE")
				isTCP := strings.Contains(line, "tcp") && strings.Contains(line, "NFQUEUE")
				if isDNS || isTCP {
					parts := strings.Fields(line)
					if len(parts) > 0 {
						if _, err := run(iptBin, "-w", "-t", "mangle", "-D", "PREROUTING", parts[0]); err == nil {
							removed = true
							break
						}
					}
				}
			}
			if !removed {
				break
			}
		}

		// Clean OUTPUT - parse and remove any B4 mark rules
		iptDeleteListedLines(iptBin, "mangle", "OUTPUT", func(line string) bool {
			return !keepManualRules && iptListLineTarget(line) == "ACCEPT" && strings.Contains(line, "mark match")
		})

		for {
			_, err := run(iptBin, "-w", "-t", "mangle", "-D", "OUTPUT", "-j", "B4")
			if err != nil {
				break
			}
		}

		for !keepManualRules {
			out, _ := run(iptBin, "-w", "-t", "mangle", "--line-numbers", "-nL", "OUTPUT")
			lines := strings.Split(out, "\n")
			removed := false
			for _, line := range lines {
				if (strings.Contains(line, "spt:53") || strings.Contains(line, "dpt:53")) && strings.Contains(line, "NFQUEUE") {
					parts := strings.Fields(line)
					if len(parts) > 0 {
						if _, err := run(iptBin, "-w", "-t", "mangle", "-D", "OUTPUT", parts[0]); err == nil {
							removed = true
							break
						}
					}
				}
			}
			if !removed {
				break
			}
		}

		if RawTablePresent(iptBin) {
			iptRemoveRawDNSJumps(iptBin)
		}

		ipt.clearMasqueradeReturns(iptBin)

		// Clean MSS clamp rules (TCPMSS target) from OUTPUT, FORWARD, PREROUTING
		for _, chain := range []string{"OUTPUT", "FORWARD", "PREROUTING"} {
			iptDeleteListedLines(iptBin, "mangle", chain, func(line string) bool {
				return iptListLineTarget(line) == "TCPMSS" && strings.Contains(line, "TCPMSS set ") && (!keepManualRules || strings.Contains(line, "match-set b4_mss_"))
			})
		}
	}
}

func multiportSlots(port string) int {
	if strings.ContainsAny(port, ":-") {
		return 2
	}
	return 1
}

func chunkPorts(ports []string, maxSize int) [][]string {
	if len(ports) == 0 {
		return [][]string{ports}
	}
	var chunks [][]string
	start, used := 0, 0
	for i, port := range ports {
		cost := multiportSlots(port)
		if used+cost > maxSize && i > start {
			chunks = append(chunks, ports[start:i])
			start, used = i, 0
		}
		used += cost
	}
	return append(chunks, ports[start:])
}
