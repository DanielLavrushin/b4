package tables

import (
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

const kernelWithoutIPSet = "ipset v7.24: Kernel error received: Invalid argument"

type ipsetGapFirewall struct {
	mu       sync.Mutex
	refuse   bool
	creates  int
	commands []string
}

func (f *ipsetGapFirewall) run(args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, strings.Join(args, " "))
	if len(args) >= 3 && args[0] == "ipset" && args[1] == "create" && strings.HasPrefix(args[2], "b4r_") {
		f.creates++
		if f.refuse {
			return kernelWithoutIPSet, errors.New("exit status 1")
		}
	}
	return "", nil
}

func (f *ipsetGapFirewall) setCreates() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.creates
}

func (f *ipsetGapFirewall) accept() {
	f.mu.Lock()
	f.refuse = false
	f.mu.Unlock()
}

func stubIPSetGapState(t *testing.T) {
	t.Helper()
	routeMu.Lock()
	gap, works, warned := routeIPSetGap, routeIPSetWorks, routeIPSetWarned
	routeIPSetGap, routeIPSetWorks, routeIPSetWarned = routeIPSetVerdict{}, "", ""
	routeMu.Unlock()
	blocked := routeIPSetBlocked.Load()
	routeIPSetBlocked.Store(false)
	probe := routeIPSetProbe
	t.Cleanup(func() {
		routeMu.Lock()
		routeIPSetGap, routeIPSetWorks, routeIPSetWarned = gap, works, warned
		routeMu.Unlock()
		routeIPSetBlocked.Store(blocked)
		routeIPSetProbe = probe
	})
}

func TestFamilyResetGlobalsStartsWithoutAnIPSetVerdict(t *testing.T) {
	stubIPSetGapState(t)
	routeIPSetGap = routeIPSetVerdict{detail: kernelWithoutIPSet, at: time.Now()}
	routeIPSetWorks, routeIPSetWarned = backendIPTablesLegacy, backendIPTablesLegacy+"|"+kernelWithoutIPSet
	routeIPSetBlocked.Store(true)
	t.Run("reset", func(t *testing.T) {
		familyResetGlobals(t)
		if routeIPSetWorks != "" {
			t.Errorf("an earlier test's verdict that ipsets work in %s survived the reset, so a later test skips the kernel probe", routeIPSetWorks)
		}
		if routeIPSetGap.detail != "" || routeIPSetWarned != "" {
			t.Error("an earlier test's missing-ipset verdict or warning memo survived the reset")
		}
		if routeIPSetBlocked.Load() {
			t.Error("the DNS path stayed blocked by an earlier test's missing-ipset verdict")
		}
	})
	if routeIPSetWorks != backendIPTablesLegacy || !routeIPSetBlocked.Load() {
		t.Error("the reset did not restore the ipset verdict it found")
	}
}

func ipsetGapSetup(t *testing.T, kernelErr error) (*ipsetGapFirewall, *config.Config, *int) {
	t.Helper()
	familyResetGlobals(t)
	stubRetryState(t)
	forgetInstallFailures(t)
	stubBinaries(t, "ip", "ipset", "nft", backendIPTablesLegacy, backendIP6TablesLegacy)
	fw := &ipsetGapFirewall{refuse: true}
	prevRun := run
	t.Cleanup(func() { run = prevRun })
	run = refuseDeletes(fw.run)
	probes := new(int)
	prevProbe := ipsetMatchProbe
	t.Cleanup(func() { ipsetMatchProbe = prevProbe })
	ipsetMatchProbe = func(*IPTablesManager, string) error {
		*probes++
		return kernelErr
	}

	cfg := familyTestConfig(true, false)
	cfg.System.Tables.Engine = backendIPTablesLegacy
	first := familyTestSet()
	second := familyTestSet()
	second.Id, second.Name = "famtest2", "famtest2"
	second.Routing.FWMark, second.Routing.Table = 0x7e20, 233
	block := familyTestSet()
	block.Id, block.Name = "famblock", "famblock"
	block.Routing.Mode = config.RoutingModeBlock
	cfg.Sets = []*config.SetConfig{first, second, block}
	return fw, cfg, probes
}

func TestRoutingOnAKernelWithoutIPSetReportsItOnceAndStopsTrying(t *testing.T) {
	fw, cfg, probes := ipsetGapSetup(t, errors.New("ipset does not work on this kernel ("+kernelWithoutIPSet+")"))
	buf := captureTablesLog(t)

	RoutingSyncConfig(cfg)

	st := RoutingStatus()
	if !strings.Contains(st.IPSetUnusable, "Invalid argument") {
		t.Fatalf("the status does not say that this kernel cannot use ipsets: %+v", st)
	}
	if st.Backend != backendIPTablesLegacy {
		t.Fatalf("routing left iptables-legacy for %q although the ipset binary is there; the backend choice must stay on the binaries", st.Backend)
	}
	if len(st.SetErrors) != 0 || st.Error != "" || st.Installed != 0 {
		t.Fatalf("a kernel without ipsets is reported as %d raw per-set errors instead of one status: %+v", len(st.SetErrors), st)
	}
	if !st.NextRetry.IsZero() || routingSyncRetryConfig() != nil {
		t.Fatalf("a kernel that cannot use ipsets was queued for the retry schedule")
	}
	if n := fw.setCreates(); n != 1 {
		t.Fatalf("after the first set failed on its ipset the sync still tried %d more sets", n-1)
	}
	if n := logLinesWith(buf.String(), "[ERROR]"); n != 0 {
		t.Fatalf("a kernel without ipsets logged %d ERROR lines:\n%s", n, buf.String())
	}
	if n := logLinesWith(buf.String(), "[WARN]", "no set with routing turned on can install"); n != 1 {
		t.Fatalf("the kernel without ipsets was warned about %d times, want once:\n%s", n, buf.String())
	}

	RoutingSyncConfig(cfg)
	if n := fw.setCreates(); n != 1 {
		t.Fatalf("a sync of the same settings tried to install again on a kernel already known to lack ipsets")
	}

	again := *cfg
	RoutingSyncConfig(&again)
	if n := fw.setCreates(); n != 2 {
		t.Fatalf("a settings change did not check the kernel again, %d set installs in all", n)
	}
	if *probes != 2 {
		t.Fatalf("the kernel was probed %d times over one failed sync, one cached sync and one settings change, want 2", *probes)
	}
	if n := logLinesWith(buf.String(), "[WARN]", "no set with routing turned on can install"); n != 1 {
		t.Fatalf("a settings change on the same kernel repeated the warning:\n%s", buf.String())
	}
}

func TestTheDNSPathStaysQuietOnAKernelWithoutIPSet(t *testing.T) {
	fw, cfg, _ := ipsetGapSetup(t, errors.New("ipset does not work on this kernel ("+kernelWithoutIPSet+")"))
	cfg.Sets[0].Targets.SNIDomains = []string{"example.com"}
	RoutingSyncConfig(cfg)
	buf := captureTablesLog(t)
	set := cfg.Sets[0]
	ageInstallFailure(t, set.Id)

	RoutingHandleDNS(cfg, set, []net.IP{net.ParseIP("198.51.100.80")})
	if waits := RoutingHandleDNSAwait(cfg, set, []net.IP{net.ParseIP("198.51.100.81")}); waits != nil {
		t.Fatalf("a DNS answer waits on a routing install that cannot happen on this kernel")
	}
	routeAsyncSeenMu.Lock()
	claimed := len(routeAsyncSeen)
	routeAsyncSeenMu.Unlock()
	if claimed != 0 {
		t.Fatalf("a DNS answer queued %d addresses for a routing install that cannot happen on this kernel", claimed)
	}
	if n := fw.setCreates(); n != 1 {
		t.Fatalf("a DNS answer tried to install a set again on a kernel known to lack ipsets")
	}
	if n := logLinesWith(buf.String(), "[ERROR]"); n != 0 {
		t.Fatalf("a DNS answer logged an error on a kernel known to lack ipsets:\n%s", buf.String())
	}
}

func TestRoutingInstallsAgainOnceTheKernelTakesIPSets(t *testing.T) {
	fw, cfg, _ := ipsetGapSetup(t, errors.New("ipset does not work on this kernel ("+kernelWithoutIPSet+")"))
	RoutingSyncConfig(cfg)
	if !routeIPSetBlocked.Load() {
		t.Fatal("the DNS path was not told that this kernel cannot use ipsets")
	}
	buf := captureTablesLog(t)

	fw.accept()
	ipsetMatchProbe = func(*IPTablesManager, string) error { return nil }
	loaded := *cfg
	RoutingSyncConfig(&loaded)

	st := RoutingStatus()
	if st.IPSetUnusable != "" || st.Installed == 0 {
		t.Fatalf("once the kernel took ipsets a settings change did not install the sets: %+v", st)
	}
	if routeIPSetBlocked.Load() {
		t.Fatal("the DNS path still skips routing after the sets installed")
	}
	if n := logLinesWith(buf.String(), "[INFO]", "ipsets work in this kernel now"); n != 1 {
		t.Fatalf("the recovery was logged %d times, want once:\n%s", n, buf.String())
	}
}

func TestABusyFirewallDuringTheIPSetProbeKeepsTheRetrySchedule(t *testing.T) {
	_, cfg, _ := ipsetGapSetup(t, errors.New("could not create probe chain: Another app is currently holding the xtables lock"))
	RoutingSyncConfig(cfg)

	st := RoutingStatus()
	if st.IPSetUnusable != "" {
		t.Fatalf("a busy xtables lock during the probe was taken for a kernel without ipsets: %+v", st)
	}
	if len(st.SetErrors) == 0 || routingSyncRetryConfig() == nil {
		t.Fatalf("an inconclusive probe left the failed sets without their errors or their retry: %+v", st)
	}
}

func TestAMangleTableThatCannotTakeTheProbeChainIsNotTakenForAKernelWithoutIPSet(t *testing.T) {
	realProbe := ipsetMatchProbe
	fw, cfg, _ := ipsetGapSetup(t, nil)
	ipsetMatchProbe = realProbe
	firewall := refuseDeletes(fw.run)
	run = func(args ...string) (string, error) {
		if len(args) >= 6 && args[3] == "mangle" && args[4] == "-N" && args[5] == "B4_MODULE_TEST" {
			return "", errors.New("exit status 3 (iptables v1.8.11 (legacy): can't initialize iptables table `mangle': Table does not exist (do you need to insmod?))")
		}
		return firewall(args...)
	}
	RoutingSyncConfig(cfg)

	st := RoutingStatus()
	if st.IPSetUnusable != "" {
		t.Fatalf("a mangle table that refused the probe chain was reported as a kernel without ipsets: %+v", st)
	}
	if len(st.SetErrors) == 0 || routingSyncRetryConfig() == nil {
		t.Fatalf("an inconclusive probe left the failed sets without their errors or their retry: %+v", st)
	}
}

func TestAProbeChainAnotherProgramKeepsRemovingIsNotTakenForAKernelWithoutIPSet(t *testing.T) {
	realProbe := ipsetMatchProbe
	fw, cfg, _ := ipsetGapSetup(t, nil)
	ipsetMatchProbe = realProbe
	prevSleep := probeSleep
	t.Cleanup(func() { probeSleep = prevSleep })
	probeSleep = func(time.Duration) {}
	firewall := refuseDeletes(fw.run)
	run = func(args ...string) (string, error) {
		if len(args) >= 6 && args[3] == "mangle" && (args[4] == "-A" || args[4] == "-S") && args[5] == "B4_MODULE_TEST" {
			return "", errors.New("exit status 1 (iptables: No chain/target/match by that name.)")
		}
		return firewall(args...)
	}
	RoutingSyncConfig(cfg)

	st := RoutingStatus()
	if st.IPSetUnusable != "" {
		t.Fatalf("a probe chain that another program removed on every attempt was reported as a kernel without ipsets: %+v", st)
	}
	if len(st.SetErrors) == 0 || routingSyncRetryConfig() == nil {
		t.Fatalf("an inconclusive probe left the failed sets without their errors or their retry: %+v", st)
	}
}

func TestAFullIPSetTableIsNotTakenForAKernelWithoutIPSet(t *testing.T) {
	const full = "ipset v7.19: Kernel error received: maximal number of sets reached, cannot create more."
	realProbe := ipsetMatchProbe
	fw, cfg, _ := ipsetGapSetup(t, nil)
	ipsetMatchProbe = realProbe
	firewall := refuseDeletes(fw.run)
	run = func(args ...string) (string, error) {
		if len(args) >= 2 && args[0] == "ipset" && args[1] == "create" {
			return full, errors.New("command [" + strings.Join(args, " ") + "] failed: exit status 1 (" + full + ")")
		}
		return firewall(args...)
	}
	RoutingSyncConfig(cfg)

	st := RoutingStatus()
	if st.IPSetUnusable != "" {
		t.Fatalf("a kernel that had run out of sets was reported as a kernel without ipsets: %+v", st)
	}
	if len(st.SetErrors) == 0 || routingSyncRetryConfig() == nil {
		t.Fatalf("a full set table cancelled the retry that installs the sets once a set is freed: %+v", st)
	}
	if routeIPSetBlocked.Load() {
		t.Fatal("a full set table stopped DNS answers from reaching the routing sets already installed")
	}
}

func TestAKernelThatTakesIPSetsIsProbedOnlyOnce(t *testing.T) {
	_, cfg, probes := ipsetGapSetup(t, nil)
	RoutingSyncConfig(cfg)

	st := RoutingStatus()
	if st.IPSetUnusable != "" || len(st.SetErrors) == 0 || routingSyncRetryConfig() == nil {
		t.Fatalf("a set that failed on a kernel that takes ipsets did not keep its per-set error and retry: %+v", st)
	}
	again := *cfg
	RoutingSyncConfig(&again)
	if *probes != 1 {
		t.Fatalf("a kernel already shown to take ipsets was probed again, %d probes", *probes)
	}
}

func TestTheIPSetVerdictIsRecheckedAfterItsInterval(t *testing.T) {
	fw, cfg, probes := ipsetGapSetup(t, errors.New("ipset does not work on this kernel ("+kernelWithoutIPSet+")"))
	RoutingSyncConfig(cfg)
	routeMu.Lock()
	routeIPSetGap.at = time.Now().Add(-2 * routeIPSetRecheck)
	routeMu.Unlock()

	RoutingSyncConfig(cfg)
	if *probes != 2 || fw.setCreates() != 2 {
		t.Fatalf("an old verdict was not checked again: %d probes, %d set installs", *probes, fw.setCreates())
	}
}

func TestCollectedAddressesNoRoutingSetConsumesStayReadyOnAKernelWithoutIPSet(t *testing.T) {
	_, cfg, _ := ipsetGapSetup(t, errors.New("ipset does not work on this kernel ("+kernelWithoutIPSet+")"))
	RoutingSyncConfig(cfg)

	if err := CollectedTargetsReady(cfg); err != nil {
		t.Fatalf("a kernel without ipsets held back collected addresses that no routing set consumes: %v", err)
	}
	consumer := *cfg.Sets[0]
	consumer.Targets.UseCollectedIPs = true
	consumer.Targets.CollectedIPs = []string{"203.0.113.7"}
	withConsumer := *cfg
	withConsumer.Sets = []*config.SetConfig{&consumer}
	if err := CollectedTargetsReady(&withConsumer); err == nil || !strings.Contains(err.Error(), "Invalid argument") {
		t.Fatalf("a routing set that consumes collected addresses is not held back with the kernel's answer: %v", err)
	}
}

func TestARetryThatFindsAKernelWithoutIPSetIsNotLoggedAsASuccess(t *testing.T) {
	_, cfg, probes := ipsetGapSetup(t, nil)
	ipsetMatchProbe = func(*IPTablesManager, string) error {
		*probes++
		if *probes == 1 {
			return errors.New("could not create probe chain: Another app is currently holding the xtables lock")
		}
		return errors.New("ipset does not work on this kernel (" + kernelWithoutIPSet + ")")
	}
	buf := captureTablesLog(t)

	RoutingSyncConfig(cfg)
	routeRetrySync(cfg)

	if RoutingStatus().IPSetUnusable == "" {
		t.Fatalf("the retry's conclusive probe did not record the kernel without ipsets")
	}
	if n := logLinesWith(buf.String(), "retried successfully"); n != 0 {
		t.Fatalf("a retry that found a kernel without ipsets was logged as a success:\n%s", buf.String())
	}
}

func TestAnOutOfMemoryProbeIsNotTakenForAKernelWithoutIPSet(t *testing.T) {
	for _, text := range []string{
		"ipset does not work on this kernel (command [ipset create b4_ipset_probe hash:net family inet -exist] failed: fork/exec /usr/sbin/ipset: cannot allocate memory)",
		"ipset does not work on this kernel (ipset v7.24: Cannot allocate memory)",
		"iptables-legacy rejected the set match, which needs the xt_set kernel module and the iptables set extension (iptables: Memory allocation problem.)",
	} {
		if !ipsetProbeTransient(errors.New(text)) {
			t.Errorf("an out-of-memory probe counts as a kernel without ipsets: %s", text)
		}
	}
	if ipsetProbeTransient(errors.New("ipset does not work on this kernel (" + kernelWithoutIPSet + ")")) {
		t.Errorf("the kernel's own refusal of ipsets counts as a passing condition")
	}
}
