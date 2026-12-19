package handler

import (
	"bufio"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/ctnl"
	"github.com/daniellavrushin/b4/engine"
	"github.com/daniellavrushin/b4/metrics"
	"github.com/daniellavrushin/b4/nfq"
	"github.com/daniellavrushin/b4/tables"
	b4tun "github.com/daniellavrushin/b4/tun"
	"golang.org/x/sys/unix"
)

// @Summary Get system diagnostics
// @Tags System
// @Produce json
// @Success 200 {object} DiagnosticsResponse
// @Security BearerAuth
// @Router /system/diagnostics [get]
func (api *API) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	sendResponse(w, DiagnosticsResponse{Success: true, Data: api.buildDiagnostics()})
}

func (api *API) buildDiagnostics() Diagnostics {
	v, _, _ := api.diagnosticsGroup.Do("diagnostics", func() (any, error) {
		return api.collectDiagnostics(), nil
	})
	return v.(Diagnostics)
}

func (api *API) collectDiagnostics() Diagnostics {
	cfg := api.getCfg()
	serviceManager := api.getServiceManager()
	engine := collectEngineInfo(cfg)
	tun := engine.Mode == "tun"
	tunRules := diagTUNRulesOf(cfg, engine.TUN)
	kernel := collectKernelModules(cfg, tun, tunRules)

	return Diagnostics{
		System:    collectSystemInfo(),
		B4:        collectB4Info(cfg.ConfigPath, serviceManager),
		Kernel:    kernel,
		Tools:     collectTools(),
		Network:   collectNetworkInterfaces(cfg),
		Engine:    engine,
		Firewall:  collectFirewallInfo(firewallConfig(cfg), tun, tunRules, packetQueueWorks(kernel)),
		Geodata:   api.collectGeodataInfo(),
		Upstreams: collectUpstreamHealth(),
		Storage:   collectStorage(),
		Paths:     collectPaths(cfg.ConfigPath, cfg.System.Logging.ErrorFilePath(), cfg.System.Geo.GeoSitePath, cfg.System.Geo.GeoIpPath),
	}
}

func firewallConfig(cfg *config.Config) *config.Config {
	if globalPool == nil || cfg == nil {
		return cfg
	}
	return globalPool.CollectedConfig(cfg)
}

func collectUpstreamHealth() []DiagUpstream {
	if upstreamHealthFunc == nil {
		return nil
	}
	return upstreamHealthFunc()
}

func collectSystemInfo() DiagSystem {
	var uts unix.Utsname
	_ = unix.Uname(&uts)

	hostname, _ := os.Hostname()

	info := DiagSystem{
		Hostname: hostname,
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		Kernel:   unix.ByteSliceToString(uts.Release[:]),
		CPUCores: runtime.NumCPU(),
		IsDocker: isDockerEnvironment(),
	}

	info.Distro = readDistroName()

	if f, err := os.Open("/proc/meminfo"); err == nil {
		defer f.Close()
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "MemTotal:") {
				info.MemTotal = parseMemInfoKB(line) / 1024
			} else if strings.HasPrefix(line, "MemAvailable:") {
				info.MemAvail = parseMemInfoKB(line) / 1024
			}
		}
	}

	return info
}

func readDistroName() string {
	for _, path := range []string{"/etc/os-release", "/etc/openwrt_release"} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), "\"'")
			}
			if strings.HasPrefix(line, "DISTRIB_DESCRIPTION=") {
				return strings.Trim(strings.TrimPrefix(line, "DISTRIB_DESCRIPTION="), "\"'")
			}
		}
	}
	return ""
}

func parseMemInfoKB(line string) uint64 {
	fields := strings.Fields(line)
	if len(fields) >= 2 {
		v, _ := strconv.ParseUint(fields[1], 10, 64)
		return v
	}
	return 0
}

func collectB4Info(configPath, serviceManager string) DiagB4 {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	info := DiagB4{
		BinaryReplaced: binaryReplaced(),
		Version:        Version,
		Commit:         Commit,
		BuildDate:      Date,
		ServiceManager: serviceManager,
		ConfigPath:     configPath,
		Running:        true,
		PID:            os.Getpid(),
		HeapInuse:      mem.HeapInuse,
		HeapSys:        mem.HeapSys,
		Goroutines:     runtime.NumGoroutine(),
		OSThreads:      metrics.GetMetricsCollector().Process().OSThreads,
		OpenFDs:        metrics.OpenFDs(),
		NumGC:          mem.NumGC,
	}

	pid := os.Getpid()
	if data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid)); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "VmRSS:") {
				fields := strings.Fields(line)
				if len(fields) >= 2 {
					kb, _ := strconv.ParseFloat(fields[1], 64)
					info.MemoryMB = fmt.Sprintf("%.1f", kb/1024)
				}
			}
		}
	}

	if btime := readBootTime(); btime > 0 {
		if data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
			fields := strings.Fields(string(data))
			if len(fields) > 21 {
				startTicks, _ := strconv.ParseUint(fields[21], 10, 64)
				clkTck := getClkTck()
				startSec := btime + int64(startTicks/clkTck)
				runningSecs := time.Now().Unix() - startSec
				if runningSecs > 0 {
					if runningSecs < 3600 {
						info.Uptime = fmt.Sprintf("%dm", runningSecs/60)
					} else {
						info.Uptime = fmt.Sprintf("%dh %dm", runningSecs/3600, (runningSecs%3600)/60)
					}
				}
			}
		}
	}

	return info
}

func readBootTime() int64 {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "btime ") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				v, _ := strconv.ParseInt(fields[1], 10, 64)
				return v
			}
		}
	}
	return 0
}

func getClkTck() uint64 {
	data, err := os.ReadFile("/proc/self/auxv")
	if err != nil {
		return 100
	}
	const atClkTck = 17
	wordSize := 8
	if runtime.GOARCH == "arm" || runtime.GOARCH == "mipsle" || runtime.GOARCH == "mips" || runtime.GOARCH == "386" {
		wordSize = 4
	}
	entrySize := wordSize * 2
	for i := 0; i+entrySize <= len(data); i += entrySize {
		var tag, val uint64
		if wordSize == 8 {
			tag = uint64(data[i]) | uint64(data[i+1])<<8 | uint64(data[i+2])<<16 | uint64(data[i+3])<<24 |
				uint64(data[i+4])<<32 | uint64(data[i+5])<<40 | uint64(data[i+6])<<48 | uint64(data[i+7])<<56
			val = uint64(data[i+8]) | uint64(data[i+9])<<8 | uint64(data[i+10])<<16 | uint64(data[i+11])<<24 |
				uint64(data[i+12])<<32 | uint64(data[i+13])<<40 | uint64(data[i+14])<<48 | uint64(data[i+15])<<56
		} else {
			tag = uint64(data[i]) | uint64(data[i+1])<<8 | uint64(data[i+2])<<16 | uint64(data[i+3])<<24
			val = uint64(data[i+4]) | uint64(data[i+5])<<8 | uint64(data[i+6])<<16 | uint64(data[i+7])<<24
		}
		if tag == atClkTck && val > 0 {
			return val
		}
		if tag == 0 {
			break
		}
	}
	return 100
}

func collectPaths(configPath, errorLog, geositePath, geoipPath string) DiagPaths {
	binary, err := os.Executable()
	if err != nil {
		binary = "unknown"
	} else if resolved, rerr := filepath.EvalSymlinks(binary); rerr == nil {
		binary = resolved
	}

	paths := DiagPaths{
		Binary:  binary,
		Config:  configPath,
		Geosite: geositePath,
		Geoip:   geoipPath,
	}

	if errorLog != "" {
		paths.ErrorLog = errorLog
	}

	if configPath != "" {
		paths.DataDir = filepath.Dir(configPath)
	}

	return paths
}

func collectNetworkInterfaces(cfg *config.Config) DiagNetwork {
	ifaces, err := net.Interfaces()
	if err != nil {
		return DiagNetwork{}
	}

	seen := nfq.IfaceTraffic()
	monitored := map[string]bool{}
	filtered := false
	if cfg != nil && len(cfg.Queue.Interfaces) > 0 {
		filtered = true
		for _, name := range cfg.Queue.Interfaces {
			monitored[name] = true
		}
	}

	var result []DiagInterface
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}

		di := DiagInterface{
			Name:      iface.Name,
			Up:        iface.Flags&net.FlagUp != 0,
			MTU:       iface.MTU,
			Monitored: !filtered || monitored[iface.Name],
			Leaving:   seen[iface.Name].Leaving,
			Arriving:  seen[iface.Name].Arriving,
		}

		if len(iface.HardwareAddr) > 0 {
			di.MAC = iface.HardwareAddr.String()
		}

		if addrs, err := iface.Addrs(); err == nil {
			for _, addr := range addrs {
				di.Addrs = append(di.Addrs, addr.String())
			}
		}

		result = append(result, di)
	}

	return DiagNetwork{Interfaces: result}
}

func collectFirewallInfo(cfg *config.Config, tun bool, tunRules diagTUNRules, queueWorks bool) DiagFirewall {
	info := DiagFirewall{
		Backend:          detectFirewallBackend(),
		NFQueueWorks:     queueWorks,
		NFQueueTakenBy:   tables.NFQueueTakenBy(),
		NFQueueInstances: tables.NFQueueInstances(),
	}
	tunIPTables := b4tun.IPTablesBinary()
	iptablesGroups := collectIptablesRuleGroups(tunDumpBackend(info.Backend, tun, tunIPTables), tunRules.device)
	info.Backend = tunFirewallBackend(info.Backend, tunIPTables, tun, tunRules, iptablesGroups)

	info.RuleGroups = append(info.RuleGroups, collectNftRuleGroups()...)
	info.RuleGroups = append(info.RuleGroups, iptablesGroups...)
	info.RuleGroups = append(info.RuleGroups, collectDSCPRuleGroup(cfg)...)
	info.RuleGroups = append(info.RuleGroups, collectPolicyRuleGroup()...)
	info.RuleGroups = append(info.RuleGroups, collectExposureRuleGroup()...)

	info.FlowOffload, info.FlowOffloadGuard = detectFlowOffload()
	info.FlowOffloadSafe = flowOffloadSafe(info.FlowOffload, info.FlowOffloadGuard, cfg)
	info.BridgeNetfilter, info.BridgeNetfilterSafe, info.BridgeNetfilterSysctls, info.BridgeNetfilterAttrs = bridgeNetfilterDiag(readBridgeNetfilter(), cfg)

	if n, last := tables.RulesRestores(); n > 0 {
		info.RulesRestores = n
		info.LastRulesRestore = last.UTC().Format(time.RFC3339)
	}

	counters, _ := nfq.DNSQueryCopyStats()
	info.DNSQueryCopy = dnsQueryCopyDiag(tables.DNSQueryPlacement(), counters)

	info.Routing = collectRoutingInfo(cfg)

	return info
}

func dnsQueryCopyDiag(st tables.DNSQueryState, c nfq.DNSQueryCopyCounters) *DiagDNSQueryCopy {
	if !(st.Applied && st.Affected) && !c.Bound {
		return nil
	}
	d := &DiagDNSQueryCopy{
		Group:                  st.Group,
		Placements:             st.Placements,
		Listening:              c.Bound && c.Alive,
		Copies:                 c.Copies,
		CopiesLost:             c.CopiesLost,
		CopiesIgnored:          c.CopiesIgnored,
		ClaimsAnswer:           c.ClaimsAnswer,
		ClaimsDrop:             c.ClaimsDrop,
		ClaimsQuiet:            c.ClaimsQuiet,
		ClaimsRefused:          c.ClaimsRefused,
		ClaimsLive:             c.ClaimsLive,
		RepliesReplaced:        c.RepliesReplaced,
		RepliesReplaceFallback: c.RepliesReplaceFallback,
		RepliesDropped:         c.RepliesDropped,
		RepliesQuiet:           c.RepliesQuiet,
		RepliesFailedOpen:      c.RepliesFailedOpen,
		Injections:             c.Injections,
		ExpiredUnanswered:      c.ExpiredUnanswered,
	}
	if c.Bound {
		d.Group = c.Group
	}
	var errs []string
	for _, e := range []string{st.CopyError, c.Error} {
		if e == "" || slices.ContainsFunc(errs, func(have string) bool { return strings.Contains(have, e) }) {
			continue
		}
		errs = append(errs, e)
	}
	d.Error = strings.Join(errs, "; ")
	return d
}

func collectRoutingInfo(cfg *config.Config) *DiagRouting {
	sets := 0
	if cfg != nil {
		sets = tables.RoutingSetsWanted(cfg)
		for _, set := range cfg.RoutingSets() {
			if set != nil && set.Enabled && set.Routing.Enabled && cfg.ReuseAwaitsCollectedIPs(set) && len(set.TargetIPs()) == 0 {
				sets--
			}
		}
	}
	st := routingStatus()
	if sets == 0 && st.Installed == 0 && st.Error == "" && len(st.SetErrors) == 0 && st.IPSetUnusable == "" {
		return nil
	}
	info := &DiagRouting{
		Sets:          sets,
		Installed:     st.Installed,
		Backend:       st.Backend,
		MissingTool:   st.MissingTool,
		IPSetUnusable: st.IPSetUnusable,
		Error:         st.Error,
		FailingSince:  diagTimestamp(st.FailingSince),
		LastAttempt:   diagTimestamp(st.LastAttempt),
		NextRetry:     diagTimestamp(st.NextRetry),
	}
	for _, e := range st.SetErrors {
		info.SetErrors = append(info.SetErrors, DiagRoutingError{ID: e.ID, Set: e.Set, Error: e.Error})
	}
	return info
}

func diagTimestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func collectPolicyRuleGroup() []DiagRuleGroup {
	var groups []DiagRuleGroup
	if rules := tables.RoutingPolicyRuleLines(); len(rules) > 0 {
		groups = append(groups, DiagRuleGroup{Title: "ip rule (policy routing)", Rules: rules})
	}
	if table, routes := tables.RoutingProxyTableLines(); len(routes) > 0 {
		groups = append(groups, DiagRuleGroup{Title: fmt.Sprintf("ip route (proxy table %d)", table), Rules: routes})
	}
	return groups
}

var (
	readBridgeNetfilter   = tables.ReadBridgeNetfilter
	routingTProxyFamilies = tables.RoutingTProxyFamilies
	routingStatus         = tables.RoutingStatus
	dscpStatus            = tables.DSCPStatus
	dscpValuesUnwritable  = tables.DSCPSetValuesUnwritable
)

func collectDSCPRuleGroup(cfg *config.Config) []DiagRuleGroup {
	if cfg == nil {
		return nil
	}
	st := dscpStatus(cfg)
	if len(st.Sets) == 0 {
		return nil
	}
	rules := make([]string, 0, len(st.Sets)+len(st.Incapable)+1)
	for _, set := range st.Sets {
		rules = append(rules, diagDSCPSetLine(set))
	}
	for _, bin := range slices.Sorted(maps.Keys(st.Incapable)) {
		rules = append(rules, fmt.Sprintf("%s writes no per-set value: %s", bin, st.Incapable[bin]))
	}
	switch {
	case st.SkipSetup:
		rules = append(rules, "skip_setup is on: no rule installed")
	case st.Backend == "":
		rules = append(rules, "no DSCP rule installed")
	case st.Pending:
		rules = append(rules, "installed with "+st.Backend+", the firewall monitor retries a step that did not apply")
	default:
		rules = append(rules, "installed with "+st.Backend)
	}
	return []DiagRuleGroup{{Title: "Per-set DSCP", Rules: rules}}
}

func diagDSCPSetLine(set tables.DSCPSetState) string {
	head := fmt.Sprintf("%q (%s): DSCP %d", set.Name, set.ID, set.Value)
	if set.Refusal != "" {
		return head + ", refused: " + set.Refusal
	}
	state := "not applied"
	if set.Applied {
		state = "applied"
	}
	return fmt.Sprintf("%s, %s, %d static entries, learned addresses written: %d from DNS answers, %d from TLS/QUIC names, %d from lookups",
		head, state, set.Static, set.LearnedDNS, set.LearnedTLS, set.LearnedPreResolve)
}

func diagFamilies(cfg *config.Config) (ipv4, ipv6 bool) {
	if cfg == nil {
		return true, false
	}
	return cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled
}

func bridgeNetfilterDiag(bn tables.BridgeNetfilter, cfg *config.Config) (bridges []string, safe bool, sysctls, attrs []string) {
	ipv4, ipv6 := routingTProxyFamilies()
	if conflicting := bn.Bridges(ipv4, ipv6); len(conflicting) > 0 {
		sysctls, attrs = bn.Switches(ipv4, ipv6)
		return conflicting, false, sysctls, attrs
	}
	return bn.Bridges(diagFamilies(cfg)), true, nil, nil
}

func detectFirewallBackend() string {
	if _, err := exec.LookPath("nft"); err == nil {
		out, err := exec.Command("nft", "list", "table", "inet", "b4_mangle").CombinedOutput()
		if err == nil && len(out) > 0 {
			return "nftables"
		}
	}

	for _, bin := range []string{"iptables", "iptables-legacy"} {
		if _, err := exec.LookPath(bin); err != nil {
			continue
		}
		out, err := exec.Command(bin, append(tables.WaitArgs(bin), "-t", "mangle", "-S", "B4")...).CombinedOutput()
		if err == nil && len(out) > 0 {
			if bin == "iptables-legacy" {
				return "iptables-legacy"
			}
			return "iptables"
		}
	}

	return "none"
}

type diagTUNRules struct {
	device    string
	skipSetup bool
}

func diagTUNRulesOf(cfg *config.Config, running *DiagTUN) diagTUNRules {
	if running != nil && running.Running {
		return diagTUNRules{device: running.DeviceName, skipSetup: running.skipTables}
	}
	return diagTUNRules{skipSetup: cfg != nil && cfg.System.Tables.SkipSetup}
}

func ruleOnDevice(l, device string) bool {
	if device == "" {
		return false
	}
	f := strings.Fields(l)
	for i := 0; i+1 < len(f); i++ {
		if (f[i] == "-i" || f[i] == "-o") && f[i+1] == device {
			return true
		}
	}
	return false
}

func tunCaptureRule(l string) bool {
	f := strings.Fields(l)
	for i := 0; i+1 < len(f); i++ {
		if (f[i] == "-N" || f[i] == "-A" || f[i] == "-j") && (f[i+1] == "B4_TUN" || f[i+1] == "B4_TUN_GATE") {
			return true
		}
	}
	return false
}

func tunNotrackRule(l string) bool {
	if !strings.Contains(l, "-j CT --notrack") {
		return false
	}
	return strings.Contains(l, diagMarkMatch(engine.ReinjectMarkBit)) || strings.Contains(l, diagMarkMatch(engine.ClientMark))
}

func (r diagTUNRules) owns(l string) bool {
	if tunCaptureRule(l) {
		return true
	}
	return !r.skipSetup && (ruleOnDevice(l, r.device) || tunNotrackRule(l))
}

func tunDumpBackend(backend string, tun bool, tunIPTables string) string {
	if tun && backend == "none" {
		return tunIPTables
	}
	return backend
}

func tunFirewallBackend(backend, tunIPTables string, tun bool, rules diagTUNRules, iptablesGroups []DiagRuleGroup) string {
	if !tun || backend != "none" {
		return backend
	}
	for _, g := range iptablesGroups {
		if slices.ContainsFunc(g.Rules, rules.owns) {
			return tunIPTables
		}
	}
	return backend
}

func collectExposureRuleGroup() []DiagRuleGroup {
	st := tables.ExposureStatus()
	if len(st.Ports) == 0 && len(st.Blocked) == 0 && st.Error == "" {
		return nil
	}
	var rules []string
	for _, p := range st.Ports {
		fams := []string{}
		if p.V4 {
			fams = append(fams, "IPv4")
		}
		if p.V6 {
			fams = append(fams, "IPv6")
		}
		line := fmt.Sprintf("%s tcp/%d %s", p.Service, p.Port, strings.Join(fams, "+"))
		if p.Address != "" {
			line += " on " + p.Address
		}
		rules = append(rules, line)
	}
	for _, b := range st.Blocked {
		rules = append(rules, fmt.Sprintf("%s not opened: %s", b.Service, b.Reason))
	}
	switch {
	case st.SkipSetup:
		rules = append(rules, "skip_setup is on: no rule installed")
	case len(st.Chains) > 0:
		rules = append(rules, "installed in: "+strings.Join(st.Chains, ", "))
	case len(st.Ports) > 0 && st.Error == "":
		rules = append(rules, "installed in: no filtering input chain found")
	}
	if st.Error != "" && !st.SkipSetup {
		rules = append(rules, "failed: "+st.Error)
	}
	return []DiagRuleGroup{{Title: "Expose to internet", Rules: rules}}
}

func collectNftRuleGroups() []DiagRuleGroup {
	if _, err := exec.LookPath("nft"); err != nil {
		return nil
	}

	out, err := exec.Command("nft", "list", "tables").CombinedOutput()
	if err != nil {
		return nil
	}

	var groups []DiagRuleGroup
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[0] != "table" {
			continue
		}
		family, name := f[1], f[2]
		if !strings.HasPrefix(name, "b4_") {
			continue
		}

		tout, terr := exec.Command("nft", "list", "table", family, name).CombinedOutput()
		if terr != nil {
			continue
		}
		if rules := nonEmptyLines(string(tout)); len(rules) > 0 {
			groups = append(groups, DiagRuleGroup{
				Title: fmt.Sprintf("nft %s %s", family, name),
				Rules: rules,
			})
		}
	}

	return groups
}

func collectIptablesRuleGroups(backend, tunDevice string) []DiagRuleGroup {
	bin := "iptables"
	if backend == "iptables-legacy" {
		bin = "iptables-legacy"
	}
	if _, err := exec.LookPath(bin); err != nil {
		return nil
	}
	wait := tables.WaitArgs(bin)
	chains, tableNames := diagRuleSources(bin)

	var groups []DiagRuleGroup

	for _, c := range chains {
		out, err := exec.Command(bin, append(append([]string{}, wait...), "-t", c.table, "-S", c.chain)...).CombinedOutput()
		if err != nil {
			continue
		}
		if rules := nonEmptyLines(string(out)); len(rules) > 0 {
			groups = append(groups, DiagRuleGroup{
				Title: fmt.Sprintf("iptables %s %s", c.table, c.chain),
				Rules: rules,
			})
		}
	}

	for _, table := range tableNames {
		out, err := exec.Command(bin, append(append([]string{}, wait...), "-t", table, "-S")...).CombinedOutput()
		if err != nil {
			continue
		}
		var rules []string
		for _, line := range strings.Split(string(out), "\n") {
			l := strings.TrimSpace(line)
			if l == "" || !isB4IptablesRule(l, tunDevice) {
				continue
			}
			rules = append(rules, l)
		}
		if len(rules) > 0 {
			groups = append(groups, DiagRuleGroup{
				Title: fmt.Sprintf("iptables %s (b4)", table),
				Rules: rules,
			})
		}
	}

	return groups
}

type diagChainRef struct {
	table string
	chain string
}

var rawTablePresent = tables.RawTablePresent

func diagRuleSources(bin string) ([]diagChainRef, []string) {
	raw := rawTablePresent(bin)
	chains := make([]diagChainRef, 0, len(diagB4Chains))
	for _, c := range diagB4Chains {
		if c.table != "raw" || raw {
			chains = append(chains, c)
		}
	}
	tableNames := []string{"mangle", "nat", "filter"}
	if raw {
		tableNames = []string{"mangle", "nat", "raw", "filter"}
	}
	return chains, tableNames
}

var diagB4Chains = []diagChainRef{
	{"filter", "B4_EXPOSE"},
	{"mangle", "B4"},
	{"mangle", "B4_PREROUTING"},
	{"mangle", "B4_FORWARD"},
	{"mangle", "B4_TUN"},
	{"mangle", "B4_TUN_GATE"},
	{"mangle", "B4_DISCOVERY"},
	{"mangle", "B4_DSCP"},
	{"mangle", "B4_DNSCOPY"},
	{"nat", "B4_MASQ"},
	{"nat", "B4_DNSTCP"},
	{"raw", "B4_RAW"},
}

func diagChainAlreadyDumped(l string) bool {
	for _, c := range diagB4Chains {
		if strings.HasPrefix(l, "-N "+c.chain+" ") || l == "-N "+c.chain ||
			strings.HasPrefix(l, "-A "+c.chain+" ") {
			return true
		}
	}
	return false
}

func isB4IptablesRule(l, tunDevice string) bool {
	if diagChainAlreadyDumped(l) {
		return false
	}
	if ruleOnDevice(l, tunDevice) {
		return true
	}
	return strings.Contains(l, "b4_") ||
		strings.Contains(l, "b4r_") ||
		strings.Contains(l, "b4tun") ||
		strings.Contains(l, "NFQUEUE") ||
		strings.Contains(l, "-j B4") ||
		strings.Contains(l, diagMarkMatch(engine.ClientMark)) ||
		strings.Contains(l, diagMarkMatch(engine.ReinjectMarkBit)) ||
		strings.Contains(l, diagMarkMatch(engine.TunSteerMark))
}

func diagMarkMatch(mark int) string {
	return fmt.Sprintf("0x%x/0x%x", mark, mark)
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimRight(line, " \t") == "" {
			continue
		}
		out = append(out, strings.TrimRight(line, " \t"))
	}
	return out
}

func collectEngineInfo(cfg *config.Config) DiagEngine {
	mode := cfg.Queue.Mode
	if mode == "" {
		mode = "nfqueue"
	}

	de := DiagEngine{Mode: mode}
	if f := GetMetricsCollector().GetEngineFailure(); f != nil {
		if f.Mode != "" {
			de.Mode = f.Mode
		}
		de.StartError = f.Error
	}
	if de.Mode == "tun" {
		de.TUN = collectTUNInfo(cfg)
	}

	return de
}

func collectTUNInfo(cfg *config.Config) *DiagTUN {
	tunCfg := cfg.Queue.TUN
	t := &DiagTUN{
		DeviceName:   tunCfg.DeviceName,
		Address:      tunCfg.Address,
		AddressV6:    tunCfg.AddressV6,
		OutInterface: tunCfg.OutInterface,
		OutGateway:   tunCfg.OutGateway,
		RouteTable:   tunCfg.RouteTable,
	}

	if globalTUNEngine != nil {
		di := globalTUNEngine.DiagInfo()
		t.Running = true
		t.skipTables = di.SkipTables
		t.SteerConflicts = di.SteerConflicts
		if di.DeviceName != "" {
			t.DeviceName = di.DeviceName
		}
		if di.Address != "" {
			t.Address = di.Address
		}
		if di.AddressV6 != "" {
			t.AddressV6 = di.AddressV6
		}
		if di.OutInterface != "" {
			t.OutInterface = di.OutInterface
		}
		if di.OutGateway != "" {
			t.OutGateway = di.OutGateway
		}
		if di.RouteTable != 0 {
			t.RouteTable = di.RouteTable
		}
		t.ResolvedSrc = di.ResolvedSrc
		t.Capture = di.Capture
		t.LocalOnly = di.LocalOnly
		t.ReplyCapture = di.ReplyCapture
		t.PacketsForwarded = di.PacketsForwarded
		t.ForwardErrors = di.ForwardErrors
		t.IPv6Dropped = di.IPv6Dropped
		if di.CaptureRules >= 0 {
			present, expected := di.CaptureRules, di.CaptureRulesExpected
			t.CaptureRules = &present
			t.CaptureRulesExpected = &expected
		}
		if di.CaptureRestores > 0 {
			t.CaptureRestores = di.CaptureRestores
			t.LastCaptureRestore = di.LastCaptureRestore.UTC().Format(time.RFC3339)
		}
	}

	if t.DeviceName != "" {
		if iface, err := net.InterfaceByName(t.DeviceName); err == nil {
			t.DeviceUp = iface.Flags&net.FlagUp != 0
			t.MTU = iface.MTU
		}
	}

	return t
}

// detectFlowOffload reports whether netfilter flow offloading is active on the
// system. Offloaded flows take a fast path that skips the forward/postrouting
// hooks where b4's NFQUEUE rules live, so an unguarded flowtable means b4 never
// sees the traffic. Returns "hardware", "software" or "off", plus the smallest
// original-direction packet count that has to pass before a flow is offloaded
// (0 when offloading starts immediately).
func detectFlowOffload() (string, int) {
	if _, err := exec.LookPath("nft"); err == nil {
		out, err := exec.Command("nft", "list", "ruleset").CombinedOutput()
		if err == nil {
			s := string(out)
			hardware := false
			mode := ""
			guard := 0
			for _, line := range strings.Split(s, "\n") {
				l := strings.TrimSpace(line)
				if strings.HasPrefix(l, "flags") && strings.Contains(l, "offload") {
					hardware = true
					continue
				}
				if !strings.Contains(l, "flow add @") && !strings.Contains(l, "flow offload @") {
					continue
				}
				g := nftFlowOffloadGuard(l)
				if mode == "" || g < guard {
					guard = g
				}
				mode = "software"
			}
			if mode != "" {
				if hardware {
					mode = "hardware"
				}
				return mode, guard
			}
		}
	}

	for _, bin := range []string{"iptables", "iptables-legacy"} {
		if _, err := exec.LookPath(bin); err != nil {
			continue
		}
		out, err := exec.Command(bin, append(tables.WaitArgs(bin), "-t", "filter", "-S")...).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "FLOWOFFLOAD") {
			continue
		}
		mode := "software"
		guard := 0
		first := true
		for _, line := range strings.Split(string(out), "\n") {
			if !strings.Contains(line, "FLOWOFFLOAD") {
				continue
			}
			if strings.Contains(line, "--hw") {
				mode = "hardware"
			}
			g := iptablesFlowOffloadGuard(line)
			if first || g < guard {
				guard = g
				first = false
			}
		}
		return mode, guard
	}

	return "off", 0
}

// nftFlowOffloadGuard returns the minimum number of original-direction packets a
// connection must carry before the given nftables flow-offload rule applies.
// Only "ct original packets" guards count: a guard on any other counter cannot
// be compared against b4's original-direction connbytes window.
func nftFlowOffloadGuard(rule string) int {
	idx := strings.Index(rule, "ct original packets")
	if idx < 0 {
		return 0
	}
	rest := strings.TrimSpace(rule[idx+len("ct original packets"):])

	for _, op := range []string{">=", "ge", ">", "gt"} {
		if !strings.HasPrefix(rest, op) {
			continue
		}
		fields := strings.Fields(rest[len(op):])
		if len(fields) == 0 {
			return 0
		}
		n, err := strconv.Atoi(fields[0])
		if err != nil || n <= 0 {
			return 0
		}
		if op == ">" || op == "gt" {
			return n + 1
		}
		return n
	}

	return 0
}

// iptablesFlowOffloadGuard is the xt_FLOWOFFLOAD equivalent of
// nftFlowOffloadGuard, reading the lower bound of an original-direction
// packet-mode connbytes match on the same rule.
func iptablesFlowOffloadGuard(rule string) int {
	if !strings.Contains(rule, "--connbytes-dir original") || !strings.Contains(rule, "--connbytes-mode packets") {
		return 0
	}
	if strings.Contains(rule, "! --connbytes ") {
		return 0
	}
	idx := strings.Index(rule, "--connbytes ")
	if idx < 0 {
		return 0
	}
	fields := strings.Fields(rule[idx+len("--connbytes "):])
	if len(fields) == 0 {
		return 0
	}
	lower, _, _ := strings.Cut(fields[0], ":")
	n, err := strconv.Atoi(lower)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// flowOffloadSafe reports whether an active flowtable still lets b4 do its job:
// every offloaded flow has to stay on the slow path for longer than the widest
// connbytes window b4 queues on. Sets with TCP duplication are queued for the
// whole life of the connection, so no guard is wide enough for them.
func flowOffloadSafe(mode string, guard int, cfg *config.Config) bool {
	if mode == "off" {
		return true
	}
	if guard <= 0 || cfg == nil {
		return false
	}
	if dup4, dup6 := cfg.CollectDuplicateIPs(); len(dup4) > 0 || len(dup6) > 0 {
		return false
	}
	if _, _, used := cfg.CollectedDuplicateIPs(); used {
		return false
	}

	window := cfg.Queue.TCPConnBytesLimit
	if cfg.Queue.UDPConnBytesLimit > window {
		window = cfg.Queue.UDPConnBytesLimit
	}

	return guard > window
}

const packetQueueCapability = "packet_queue"

func packetQueueWorks(k DiagKernel) bool {
	for _, c := range k.Capabilities {
		if c.Name == packetQueueCapability {
			return c.Available
		}
	}
	return false
}

func (api *API) collectGeodataInfo() DiagGeodata {
	info := DiagGeodata{
		GeositeConfigured: api.geodataManager.IsGeositeConfigured(),
		GeoipConfigured:   api.geodataManager.IsGeoipConfigured(),
	}

	if info.GeositeConfigured {
		path := api.geodataManager.GetGeositePath()
		info.GeositePath = path
		if fi, err := os.Stat(path); err == nil {
			info.GeositeSize = formatBytes(uint64(fi.Size()))
		}
	}

	if info.GeoipConfigured {
		path := api.geodataManager.GetGeoipPath()
		info.GeoipPath = path
		if fi, err := os.Stat(path); err == nil {
			info.GeoipSize = formatBytes(uint64(fi.Size()))
		}
	}

	cfg := api.getCfg()
	for _, set := range cfg.Sets {
		info.TotalDomains += len(set.Targets.SNIDomains)
		info.TotalIPs += len(set.Targets.IPs)

		if len(set.Targets.GeoSiteCategories) > 0 && api.geodataManager.IsGeositeConfigured() {
			counts, err := api.geodataManager.GetGeositeCategoryCounts(set.Targets.GeoSiteCategories)
			if err == nil {
				for _, c := range counts {
					info.TotalDomains += c
				}
			}
		}

		if len(set.Targets.GeoIpCategories) > 0 && api.geodataManager.IsGeoipConfigured() {
			counts, err := api.geodataManager.GetGeoipCategoryCounts(set.Targets.GeoIpCategories)
			if err == nil {
				for _, c := range counts {
					info.TotalIPs += c
				}
			}
		}

		asnIPs, _, _ := asnTargetStats(set.Targets)
		info.TotalIPs += asnIPs
	}

	info.ASN = collectASNDiag(cfg)
	return info
}

var tunKernelModules = []string{"tun", "xt_mark", "xt_multiport", "xt_connbytes", "xt_conntrack", "xt_CT", "nf_conntrack", "nf_conntrack_netlink"}

func kernelModuleNames(backend string, st tables.DNSQueryState, tun bool, tunRules diagTUNRules) []string {
	if tun && tunRules.skipSetup {
		return slices.DeleteFunc(slices.Clone(tunKernelModules), func(m string) bool { return m == "xt_CT" })
	}
	if tun {
		return slices.Clone(tunKernelModules)
	}
	if backend == "nftables" {
		return []string{"nft_queue", "nfnetlink_queue", "nft_ct", "nf_conntrack"}
	}
	modules := []string{"xt_NFQUEUE", "nfnetlink_queue", "xt_connbytes", "xt_conntrack", "xt_multiport", "nf_conntrack", "nf_conntrack_netlink"}
	if dnsQueryCopyRelevant(st) {
		modules = append(modules, "xt_NFLOG", "nfnetlink_log")
	}
	return modules
}

func collectKernelModules(cfg *config.Config, tun bool, tunRules diagTUNRules) DiagKernel {
	dnsQueries := tables.DNSQueryPlacement()
	var result DiagKernel

	queueOK, queueMissing, queuePkgs := tables.ProbeNFQueueCapability(cfg)
	result.Capabilities = append(result.Capabilities, packetQueueCapabilityRow(queueOK, queueMissing, queuePkgs, tables.KernelModuleReasons(queueMissing), tun))

	tproxyOK, tproxyMissing, tproxyPkgs := tables.ProbeTProxyCapability(cfg)
	tproxyCap := DiagCapability{
		Name:      "transparent_proxy",
		Available: tproxyOK,
		Missing:   tproxyMissing,
		Packages:  tproxyPkgs,
		Reasons:   tables.KernelModuleReasons(tproxyMissing),
	}
	if bridges, safe, _, _ := bridgeNetfilterDiag(readBridgeNetfilter(), cfg); tproxyOK && !safe {
		tproxyCap.Detail = fmt.Sprintf("TPROXY + socket match available, but bridge netfilter is on for %s, so proxy and mtproto-ws routing modes cannot capture the devices behind these bridges", strings.Join(bridges, ", "))
	} else if tproxyOK {
		tproxyCap.Detail = "TPROXY + socket match available (proxy and mtproto-ws routing modes work)"
	} else {
		tproxyCap.Detail = "TPROXY/socket match unavailable - transparent redirect (proxy and mtproto-ws routing, e.g. Telegram bridge) will not work"
	}
	result.Capabilities = append(result.Capabilities, tproxyCap)
	result.Capabilities = append(result.Capabilities, ipsetCapabilityRows(routingStatus())...)

	connmarkOK, connmarkMissing, connmarkPkgs := tables.ProbeConnmarkCapability(cfg)
	connmarkCap := DiagCapability{
		Name:      "reply_side_bypass",
		Available: connmarkOK,
		Missing:   connmarkMissing,
		Packages:  connmarkPkgs,
		Reasons:   tables.KernelModuleReasons(connmarkMissing),
	}
	if connmarkOK {
		connmarkCap.Detail = "conntrack mark save/restore available (b4 exempts its own marked connections from reply-side processing)"
	} else {
		connmarkCap.Detail = "conntrack mark unavailable — b4 cannot exempt its own upstream (e.g. MTProto WS bridge) from reply-side processing; minor reliability impact"
	}
	result.Capabilities = append(result.Capabilities, connmarkCap)
	result.Capabilities = append(result.Capabilities, quicDropPersistenceRow(cfg))

	listener, _ := nfq.DNSQueryCopyStats()
	result.Capabilities = append(result.Capabilities, dnsQueryCapabilities(dnsQueries, listener)...)
	markKeeneticHints(result.Capabilities, tables.KeeneticOS())

	modules := kernelModuleNames(tables.DetectBackend(cfg), dnsQueries, tun, tunRules)
	result.Modules = make([]DiagModule, 0, len(modules))
	for _, mod := range modules {
		result.Modules = append(result.Modules, DiagModule{Name: mod, Status: tables.KernelModuleStatus(mod)})
	}

	return result
}

func ipsetCapabilityRows(st tables.RoutingState) []DiagCapability {
	if st.IPSetUnusable == "" {
		return nil
	}
	return []DiagCapability{{
		Name:    "ipset",
		Reasons: []string{st.IPSetUnusable},
		Detail:  fmt.Sprintf("ipset unavailable in this kernel - routing sets cannot install through %s", st.Backend),
	}}
}

func packetQueueCapabilityRow(ok bool, missing, pkgs, reasons []string, tun bool) DiagCapability {
	c := DiagCapability{
		Name:      packetQueueCapability,
		Available: ok,
		Missing:   missing,
		Packages:  pkgs,
		Reasons:   reasons,
	}
	switch {
	case ok:
		c.Detail = "NFQUEUE interception available (b4 can inspect and rewrite matched traffic)"
	case tun:
		c.Detail = "NFQUEUE interception unavailable on this firewall backend; TUN mode does not use it"
	default:
		c.Detail = "NFQUEUE interception unavailable - b4 cannot intercept packets on this firewall backend; install the missing modules or switch to TUN mode"
	}
	return c
}

const keeneticNetfilterHint = "keenetic_netfilter"

const conntrackNetlinkModule = "nf_conntrack_netlink"

func quicDropPersistenceRow(cfg *config.Config) DiagCapability {
	if globalTUNEngine == nil {
		return quicDropPersistenceCapability(cfg, nfq.QUICDropPersistenceState(), ctnl.Probe(), ctnl.Stats())
	}
	st := globalTUNEngine.QUICDropPersistence()
	ct := ctnl.CurrentStatus()
	if st.Conntrack {
		ct = ctnl.Probe()
	}
	return tunQUICDropPersistenceCapability(st, ct, ctnl.Stats())
}

func tunQUICDropPersistenceCapability(st b4tun.QUICDropPersistence, ct ctnl.Status, counts ctnl.Counters) DiagCapability {
	c := DiagCapability{Name: "quic_drop_persistence"}
	if st.FirstN {
		c.Available = true
		c.Detail = fmt.Sprintf("A QUIC connection that a set drops, rejects or blocks stays dropped: without xt_connbytes the TUN engine counts the packets of each connection itself and processes every later packet of a dropped connection (since start: %d drops held, %d drops not held)", st.Held, st.Unheld)
		return c
	}

	unheld := st.Unheld + counts.Dropped + counts.Unavailable + counts.Invalid + counts.Busy + counts.Failed
	tally := fmt.Sprintf(" (since start: %d conntrack entries deleted, %d drops not held", counts.Deleted, unheld)
	if counts.Busy > 0 {
		tally += fmt.Sprintf(", %d of them offloaded", counts.Busy)
	}
	tally += ")"

	c.Available = st.Conntrack && ct.Available
	if c.Available {
		c.Detail = "A QUIC connection that a set drops, rejects or blocks stays dropped: b4 deletes its conntrack entry, so its later datagrams are steered into the TUN device again" + tally
		return c
	}
	if !ct.Available {
		c.Missing = []string{conntrackNetlinkModule}
		c.Packages = tables.KernelModulePackages(c.Missing)
		c.Reasons = tables.KernelModuleReasons(c.Missing)
		if ct.Reason != "" {
			c.Reasons = append(c.Reasons, "conntrack netlink: "+ct.Reason)
		}
	}
	c.Detail = "Conntrack netlink is unavailable: a QUIC connection that a set drops, rejects or blocks is dropped for the first datagrams steered into the TUN device, and its later datagrams reach the server" + tally
	return c
}

func quicDropPersistenceCapability(cfg *config.Config, st nfq.QUICDropPersistence, ct ctnl.Status, counts ctnl.Counters) DiagCapability {
	c := DiagCapability{Name: "quic_drop_persistence"}
	var enabled, bySet []string
	for _, f := range []struct {
		name string
		v6   bool
		set  bool
	}{{"IPv4", false, st.NftV4}, {"IPv6", true, st.NftV6}} {
		if !cfg.IPFamilyEnabled(f.v6) {
			continue
		}
		enabled = append(enabled, f.name)
		if f.set {
			bySet = append(bySet, f.name)
		}
	}
	setCovers := len(enabled) > 0 && len(bySet) == len(enabled)
	c.Available = setCovers || ct.Available

	unheld := st.Unpersisted + counts.Dropped + counts.Unavailable + counts.Invalid + counts.Busy + counts.Failed
	tally := fmt.Sprintf(" (since start: %d added to the drop set, %d conntrack entries deleted, %d drops not held", st.NftWritten, counts.Deleted, unheld)
	if counts.Busy > 0 {
		tally += fmt.Sprintf(", %d of them offloaded", counts.Busy)
	}
	tally += ")"

	switch {
	case setCovers && ct.Available:
		c.Detail = fmt.Sprintf("A QUIC connection that a set drops, rejects or blocks stays dropped: b4 adds it to its nftables drop set (%s) and deletes its conntrack entry, so once the set lets it go its datagrams reach b4 again%s", strings.Join(bySet, " and "), tally)
	case setCovers:
		c.Detail = fmt.Sprintf("A QUIC connection that a set drops, rejects or blocks stays dropped while it is in b4's nftables drop set (%s): 2 minutes, or until the firewall rules are rebuilt. Without conntrack netlink (nf_conntrack_netlink) b4 cannot delete its conntrack entry, so after that a connection whose first datagram b4 passed can reach the server%s", strings.Join(bySet, " and "), tally)
	case ct.Available && len(bySet) > 0:
		c.Detail = fmt.Sprintf("A QUIC connection that a set drops, rejects or blocks stays dropped: b4 adds %s connections to its nftables drop set and deletes the conntrack entry of every dropped connection, so their later datagrams reach b4 again%s", strings.Join(bySet, " and "), tally)
	case ct.Available:
		c.Detail = "A QUIC connection that a set drops, rejects or blocks stays dropped: b4 deletes its conntrack entry, so its later datagrams reach b4 again" + tally
	default:
		c.Missing = []string{conntrackNetlinkModule}
		c.Packages = tables.KernelModulePackages(c.Missing)
		c.Reasons = tables.KernelModuleReasons(c.Missing)
		if ct.Reason != "" {
			c.Reasons = append(c.Reasons, "conntrack netlink: "+ct.Reason)
		}
		c.Detail = "Conntrack netlink is unavailable"
		if len(bySet) > 0 {
			c.Detail += fmt.Sprintf(" and b4's nftables drop set holds %s connections only", strings.Join(bySet, " and "))
		}
		c.Detail += ": a QUIC connection that a set drops, rejects or blocks is dropped for the first datagrams b4 queues, and its later datagrams reach the server" + tally
	}
	return c
}

func dnsQueryCopyRelevant(st tables.DNSQueryState) bool {
	if !st.Affected {
		return false
	}
	for _, placement := range st.Placements {
		if placement == "copy" || placement == "mangle" {
			return true
		}
	}
	return false
}

func dnsQueryCapabilities(st tables.DNSQueryState, listener nfq.DNSQueryCopyCounters) []DiagCapability {
	if !st.Applied {
		return nil
	}
	var held, copied []string
	for bin, placement := range st.Placements {
		switch placement {
		case "mangle":
			held = append(held, bin)
		case "copy":
			copied = append(copied, bin)
		}
	}
	slices.Sort(held)
	slices.Sort(copied)

	var caps []DiagCapability
	if !st.KeeneticOS && len(copied) < len(st.Placements) {
		dnsCap := DiagCapability{
			Name:      "dns_before_conntrack",
			Available: len(held) == 0,
			Missing:   st.RawMissing,
			Packages:  st.RawPackages,
			Reasons:   tables.KernelModuleReasons(st.RawMissing),
		}
		if len(held) == 0 {
			dnsCap.Detail = "DNS queries are queued ahead of conntrack"
		} else {
			dnsCap.Detail = fmt.Sprintf("DNS queries are queued after conntrack on %s; kernels before 4.18 (4.14 before 4.14.173) then drop the second of two queries a device sends at once from one socket (A and AAAA)", strings.Join(held, ", "))
		}
		caps = append(caps, dnsCap)
	}
	if !dnsQueryCopyRelevant(st) {
		return caps
	}
	copyCap := DiagCapability{Name: "dns_query_copy", Available: len(held) == 0}
	var details []string
	if len(held) > 0 {
		copyCap.Missing = st.CopyMissing
		copyCap.Packages = st.CopyPackages
		copyCap.Reasons = tables.KernelModuleReasons(st.CopyMissing)
		if st.CopyError != "" {
			copyCap.Reasons = append(copyCap.Reasons, st.CopyError)
		}
		details = append(details, fmt.Sprintf("DNS queries are held after conntrack on %s, and this kernel (%s) drops the second of two queries a device sends at once from one socket", strings.Join(held, ", "), st.Release))
	}
	switch {
	case len(copied) > 0 && !(listener.Bound && listener.Alive):
		copyCap.Available = false
		reason := fmt.Sprintf("b4's NFLOG listener for group %d is not running", st.Group)
		if listener.Error != "" {
			reason = fmt.Sprintf("b4's NFLOG listener for group %d stopped: %s", st.Group, listener.Error)
		}
		copyCap.Reasons = append(copyCap.Reasons, reason)
		details = append(details, fmt.Sprintf("DNS queries are copied with NFLOG (group %d) on %s, but b4 is not reading the copies, so the replies to them pass as they are", st.Group, strings.Join(copied, ", ")))
	case copyCap.Available:
		details = append(details, fmt.Sprintf("DNS queries are copied with NFLOG (group %d) and never held, on %s", st.Group, strings.Join(copied, ", ")))
	}
	copyCap.Detail = strings.Join(details, "; ")
	return append(caps, copyCap)
}

func markKeeneticHints(caps []DiagCapability, keenetic bool) {
	if !keenetic {
		return
	}
	for i := range caps {
		if caps[i].Available || (caps[i].Name == "dns_query_copy" && len(caps[i].Missing) == 0) {
			continue
		}
		caps[i].Hint = keeneticNetfilterHint
	}
}

func collectTools() DiagTools {
	firewallTools := []string{"iptables", "iptables-legacy", "nft"}

	required := []struct {
		name    string
		missing string
	}{
		{"tar", "required for install"},
		{"curl", "required for download"},
	}

	optional := []struct {
		name    string
		missing string
	}{
		{"jq", "config editing won't work"},
		{"sha256sum", "checksum verify skipped"},
		{"nohup", "service may stop on session close"},
		{"modprobe", "kernel modules loaded via insmod"},
		{"ipset", "needed for routing on iptables systems"},
		{"wget", "fallback downloader"},
	}

	result := DiagTools{
		Firewall:   make([]DiagTool, 0, len(firewallTools)),
		Required:   make([]DiagTool, 0, len(required)),
		Optional:   make([]DiagTool, 0, len(optional)),
		SearchPath: os.Getenv("PATH"),
	}
	versions := newToolVersions()

	for _, name := range firewallTools {
		dt := DiagTool{Name: name}
		if path, ok := config.LookupTool(name); ok {
			dt.Found = true
			dt.Detail = path
			dt.Version = versions.of(name, path)
		}
		result.Firewall = append(result.Firewall, dt)
	}

	for _, t := range required {
		dt := DiagTool{Name: t.name}
		if path, ok := config.LookupTool(t.name); ok {
			dt.Found = true
			dt.Detail = path
			dt.Version = versions.of(t.name, path)
		} else {
			dt.Detail = t.missing
		}
		result.Required = append(result.Required, dt)
	}

	for _, t := range optional {
		dt := DiagTool{Name: t.name}
		if path, ok := config.LookupTool(t.name); ok {
			dt.Found = true
			dt.Detail = path
			dt.Version = versions.of(t.name, path)
		} else {
			dt.Detail = t.missing
		}
		result.Optional = append(result.Optional, dt)
	}

	return result
}

func collectStorage() []DiagMount {
	dirs := []string{"/", "/opt", "/tmp", "/jffs", "/mnt/sda1", "/etc/storage"}
	seen := make(map[string]bool)
	var mounts []DiagMount

	for _, dir := range dirs {
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		m := mountInfo(dir)
		if m == nil {
			continue
		}
		key := m.Available + m.Path
		if seen[key] {
			continue
		}
		seen[key] = true
		mounts = append(mounts, *m)
	}

	return mounts
}

func mountInfo(dir string) *DiagMount {
	var stat unix.Statfs_t
	if err := unix.Statfs(dir, &stat); err != nil {
		return nil
	}

	availBytes := stat.Bavail * uint64(stat.Bsize)
	avail := formatBytes(availBytes)

	writable := unix.Access(dir, unix.W_OK) == nil

	return &DiagMount{
		Path:      dir,
		Available: avail,
		Writable:  writable,
	}
}

func formatBytes(b uint64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(b)/(1<<10))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
