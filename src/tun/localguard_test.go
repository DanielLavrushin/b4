package tun

import (
	"bytes"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/log"
)

const (
	stockRules = "0:\tfrom all lookup local\n32766:\tfrom all lookup main\n32767:\tfrom all lookup default\n"
	rosRules   = "200:\tfrom all lookup local\n32766:\tfrom all lookup main\n32767:\tfrom all lookup default\n"
)

func TestTheLocalGuardIsNeededOnlyWhenTheLocalTableComesAfterTheCaptureRule(t *testing.T) {
	cases := []struct {
		name string
		show string
		want bool
	}{
		{"stock rules", stockRules, false},
		{"RouterOS container rules", rosRules, true},
		{"RouterOS rules before the image fixes main", "200:\tfrom all lookup local\n2147483646:\tfrom all lookup main\n2147483647:\tfrom all lookup default\n", true},
		{"local table at the capture priority", "10:\tfrom all lookup local\n32766:\tfrom all lookup main\n", true},
		{"local table just above the capture rule", "9:\tfrom all lookup local\n32766:\tfrom all lookup main\n", false},
		{"local table by number", "0:\tfrom all lookup 255\n32766:\tfrom all lookup main\n", false},
		{"no rule for the local table", "32766:\tfrom all lookup main\n", true},
		{"only a narrowed local rule comes first", "0:\tfrom 10.0.0.0/8 lookup local\n200:\tfrom all lookup local\n", true},
		{"only a marked local rule comes first", "9:\tfrom all fwmark 0x40000000/0x40000000 lookup local\n200:\tfrom all lookup local\n", true},
		{"stock rules next to b4's own", "0:\tfrom all lookup local\n9:\tfrom all fwmark 0x40000000/0x40000000 lookup local\n10:\tfrom all fwmark 0x40000000/0x40000000 lookup 96\n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := localGuardNeeded(c.show, 10); got != c.want {
				t.Errorf("localGuardNeeded = %v, want %v for\n%s", got, c.want, c.show)
			}
		})
	}
}

type ruleRecorder struct {
	show  string
	calls []string
	fail  func(cmd string) bool
}

func stubRules(t *testing.T, show string) *ruleRecorder {
	t.Helper()
	f := &ruleRecorder{show: show}
	orig := run
	t.Cleanup(func() { run = orig })
	run = func(args ...string) (string, error) {
		cmd := strings.Join(args, " ")
		f.calls = append(f.calls, cmd)
		if f.fail != nil && f.fail(cmd) {
			return "", errors.New("fake failure")
		}
		switch {
		case cmd == "ip rule show":
			return f.show, nil
		case strings.HasPrefix(cmd, "ip rule del "), strings.Contains(cmd, " -D "):
			return "", errors.New("No such file or directory")
		}
		return "", nil
	}
	return f
}

func (f *ruleRecorder) index(prefix string) int {
	return slices.IndexFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

const guardAdd = "ip rule add fwmark 0x40000000/0x40000000 lookup local priority 9"

func TestTheCaptureSetupAddsTheLocalGuardBeforeTheSteerRule(t *testing.T) {
	f := stubRules(t, rosRules)
	r := &routeManager{tunName: "b4tun0", captureTable: 96}
	if err := r.setupCaptureTable(); err != nil {
		t.Fatal(err)
	}
	guard := f.index(guardAdd)
	steer := f.index("ip rule add fwmark 0x40000000/0x40000000 lookup 96 priority 10")
	if guard < 0 || steer < 0 || guard > steer {
		t.Fatalf("the rule that looks up the local table must go in before the capture rule, so no steered packet for this device ever reaches b4tun0; calls:\n%s", strings.Join(f.calls, "\n"))
	}
	if !r.localGuardAdded {
		t.Error("the guard was added but not recorded, so teardown would leave it")
	}
}

func TestTheCaptureSetupLeavesStockRulesAlone(t *testing.T) {
	f := stubRules(t, stockRules)
	r := &routeManager{tunName: "b4tun0", captureTable: 96}
	if err := r.setupCaptureTable(); err != nil {
		t.Fatal(err)
	}
	if i := f.index("ip rule add fwmark 0x40000000/0x40000000 lookup local"); i >= 0 {
		t.Errorf("the local table already comes first, yet b4 ran %q", f.calls[i])
	}
	if r.localGuardAdded {
		t.Error("no guard was needed, yet one is recorded")
	}
}

func reconcilingManager(guardAdded bool) *routeManager {
	return &routeManager{tunName: "b4tun0", resolvedCapture: "ports", captureTable: 96, capturePrio: 10, localGuardAdded: guardAdded}
}

func TestReconcileRestoresTheLocalGuardBeforeTheSteerRule(t *testing.T) {
	f := stubRules(t, rosRules)
	r := reconcilingManager(true)
	r.ensurePortCapture()
	guard := f.index(guardAdd)
	steer := f.index("ip rule add fwmark 0x40000000/0x40000000 lookup 96 priority 10")
	if guard < 0 {
		t.Fatalf("a guard removed outside b4 was not restored by the reconcile; calls:\n%s", strings.Join(f.calls, "\n"))
	}
	if steer >= 0 && steer < guard {
		t.Errorf("the reconcile restored the capture rule before the guard, so packets for this device were steered into b4tun0 in between; calls:\n%s", strings.Join(f.calls, "\n"))
	}

	f.calls = nil
	f.show = "9:\tfrom all fwmark 0x40000000/0x40000000 lookup local\n10:\tfrom all fwmark 0x40000000/0x40000000 lookup 96\n" + rosRules
	r.ensurePortCapture()
	if i := f.index("ip rule add"); i >= 0 {
		t.Errorf("both rules are in place, yet the reconcile ran %q", f.calls[i])
	}
}

func TestReconcileLeavesStockRulesAlone(t *testing.T) {
	f := stubRules(t, "0:\tfrom all lookup local\n10:\tfrom all fwmark 0x40000000/0x40000000 lookup 96\n32766:\tfrom all lookup main\n")
	r := reconcilingManager(false)
	r.ensurePortCapture()
	if i := f.index("ip rule add"); i >= 0 {
		t.Errorf("the local table already comes first, yet the reconcile ran %q", f.calls[i])
	}
}

func TestAFailedLocalGuardIsRetriedAtEveryReconcile(t *testing.T) {
	f := stubRules(t, rosRules)
	f.fail = func(cmd string) bool {
		return strings.HasPrefix(cmd, "ip rule add fwmark 0x40000000/0x40000000 lookup local")
	}
	r := reconcilingManager(false)
	r.ensurePortCapture()
	r.ensurePortCapture()
	adds := 0
	for _, c := range f.calls {
		if c == guardAdd {
			adds++
		}
	}
	if adds != 2 {
		t.Errorf("the guard add ran %d times over two reconciles, want 2", adds)
	}
	if r.localGuardAdded || !r.localGuardWarned {
		t.Errorf("after failed adds: added=%v warned=%v, want added=false warned=true", r.localGuardAdded, r.localGuardWarned)
	}
}

func TestOnlyAnUnnarrowedRuleWithTheSteerMaskCountsAsTheLocalGuard(t *testing.T) {
	cases := []struct {
		name  string
		guard string
		added bool
	}{
		{"narrowed by an input interface", "9:\tfrom all iif eth1 fwmark 0x40000000/0x40000000 lookup local\n", true},
		{"narrowed by a source", "9:\tfrom 10.0.0.0/8 fwmark 0x40000000/0x40000000 lookup local\n", true},
		{"the steer value without its mask", "9:\tfrom all fwmark 0x40000000 lookup local\n", true},
		{"b4's own guard", "9:\tfrom all fwmark 0x40000000/0x40000000 lookup local\n", false},
		{"b4's own guard as busybox prints it", "9:\tfrom all fwmark 0x40000000/0x40000000 lookup local \n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := stubRules(t, c.guard+rosRules)
			r := reconcilingManager(false)
			r.ensureLocalGuard()
			if got := f.index(guardAdd) >= 0; got != c.added {
				t.Errorf("with %q at the guard priority, guard added = %v, want %v: only a rule for every packet with the steer mark and mask keeps all answers for this device out of b4tun0", strings.TrimSpace(c.guard), got, c.added)
			}
		})
	}
}

func TestTeardownRemovesTheLocalGuardByItsMarkOnly(t *testing.T) {
	for _, captureAdded := range []bool{true, false} {
		f := stubRules(t, rosRules)
		r := &routeManager{tunName: "b4tun0", captureTable: 96, capturePrio: 10, captureRulesAdded: captureAdded, localGuardAdded: true}
		r.teardownPortCapture()
		if f.index("ip rule del fwmark 0x40000000/0x40000000 lookup local") < 0 {
			t.Errorf("captureRulesAdded=%v: teardown left the guard; calls: %q", captureAdded, f.calls)
		}
		for _, c := range f.calls {
			if strings.HasPrefix(c, "ip rule del") && strings.Contains(c, "lookup local") && !strings.Contains(c, "fwmark 0x40000000/0x40000000") {
				t.Errorf("captureRulesAdded=%v: %q could delete the system's local rule", captureAdded, c)
			}
		}
		if r.localGuardAdded {
			t.Errorf("captureRulesAdded=%v: the guard is still recorded after teardown", captureAdded)
		}
	}
}

func TestTheSweepRemovesALeftoverLocalGuardAndNeverTheSystemRule(t *testing.T) {
	out := strings.Join([]string{
		"0:\tfrom all lookup local",
		"3:\tfrom all fwmark 0x40000000/0x40000000 lookup local",
		"9:\tfrom all fwmark 0x40000000/0x40000000 lookup local",
		"10:\tfrom all fwmark 0x40000000/0x40000000 lookup 96",
		"50:\tfrom all fwmark 0x40000000/0x40000000 lookup local",
		"9:\tfrom all fwmark 0x1234 lookup local",
		"9:\tfrom 10.0.0.0/8 fwmark 0x40000000/0x40000000 lookup local",
		"200:\tfrom all lookup local",
		"32766:\tfrom all lookup main",
	}, "\n")
	dels, flush := planTunRuleSweep(out, ownedTunTables(0), 0x8000)
	want := strings.Join([]string{
		"ip rule del priority 3 fwmark 0x40000000/0x40000000 lookup local",
		"ip rule del priority 9 fwmark 0x40000000/0x40000000 lookup local",
		"ip rule del priority 10 fwmark 0x40000000/0x40000000 lookup 96",
	}, "\n")
	if got := joinDels(dels); got != want {
		t.Errorf("sweep deletes\n%s\nwant\n%s", got, want)
	}
	if slices.Contains(flush, "local") || slices.Contains(flush, "255") {
		t.Errorf("the sweep would flush the local table: %v", flush)
	}
}

func TestTheCapturePriorityIgnoresB4sOwnRules(t *testing.T) {
	stubRules(t, "0:\tfrom all lookup local\n9:\tfrom all fwmark 0x40000000/0x40000000 lookup local\n9:\tfrom all fwmark 0x40000000/0x40000000 lookup 95\n32766:\tfrom all lookup main\n")
	if got := (&routeManager{}).pickCapturePriority(); got != defaultCapturePrio {
		t.Errorf("rules left by b4 itself moved the capture priority to %d, want %d; every restart would push it lower", got, defaultCapturePrio)
	}
	stubRules(t, "0:\tfrom all lookup local\n7:\tfrom all fwmark 0x10 lookup 120\n32766:\tfrom all lookup main\n")
	if got := (&routeManager{}).pickCapturePriority(); got != 6 {
		t.Errorf("a foreign rule at 7 gave capture priority %d, want 6", got)
	}
}

const (
	clientGuardAdd   = "ip rule add fwmark 0x20000000/0x20000000 lookup local priority 87"
	reinjectGuardAdd = "ip rule add fwmark 0x10000000/0x10000000 lookup local priority 98"
	queueGuardAdd    = "ip rule add fwmark 0x8000/0x2ffff lookup local priority 90"
)

func TestWholeDefaultCaptureAddsTheLocalGuardsBeforeItsBypassRules(t *testing.T) {
	f := stubRules(t, rosRules)
	r := &routeManager{tunName: "b4tun0", outIface: "eth0", routeTable: 97, mark: 0x8000}
	if err := r.setupDefaultCapture(""); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ guard, rules string }{
		{clientGuardAdd, "ip rule add fwmark 0x20000000/0x20000000 lookup "},
		{reinjectGuardAdd, "ip rule add fwmark 0x10000000/0x10000000 lookup "},
		{queueGuardAdd, "ip rule add fwmark 0x8000/0x2ffff lookup "},
	} {
		guard := f.index(c.guard)
		if guard < 0 {
			t.Fatalf("%q was not run, so b4's packets for this device's own addresses leave on the wire; calls:\n%s", c.guard, strings.Join(f.calls, "\n"))
		}
		for i, call := range f.calls {
			if strings.HasPrefix(call, c.rules) && !strings.Contains(call, "lookup local") && i < guard {
				t.Errorf("%q ran before %q; calls:\n%s", call, c.guard, strings.Join(f.calls, "\n"))
			}
		}
	}
	if r.bypassGuardAdded != [3]bool{true, true, true} {
		t.Error("the guards were added but not recorded, so teardown would leave them")
	}
}

func TestWholeDefaultCaptureAddsOnlyTheLocalGuardsTheSystemRulesNeed(t *testing.T) {
	cases := []struct {
		name           string
		show           string
		client, inject bool
	}{
		{"stock rules", stockRules, false, false},
		{"RouterOS container rules", rosRules, true, true},
		{"local table between the two bypass pairs", "90:\tfrom all lookup local\n32766:\tfrom all lookup main\n", true, false},
		{"local table just above the client bypass", "87:\tfrom all lookup local\n32766:\tfrom all lookup main\n", false, false},
		{"guards already in place", "87:\tfrom all fwmark 0x20000000/0x20000000 lookup local\n98:\tfrom all fwmark 0x10000000/0x10000000 lookup local\n" + rosRules, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := stubRules(t, c.show)
			r := &routeManager{tunName: "b4tun0", resolvedCapture: "default", outIface: "eth0", routeTable: 97}
			r.ensureBypass()
			if got := f.index(clientGuardAdd) >= 0; got != c.client {
				t.Errorf("client-direction guard added = %v, want %v; calls:\n%s", got, c.client, strings.Join(f.calls, "\n"))
			}
			if got := f.index(reinjectGuardAdd) >= 0; got != c.inject {
				t.Errorf("re-inject guard added = %v, want %v; calls:\n%s", got, c.inject, strings.Join(f.calls, "\n"))
			}
		})
	}
}

func TestFirewallLeftUntilTheTUNRoutingIsTornDown(t *testing.T) {
	saved := stateFileCandidates
	stateFileCandidates = []string{filepath.Join(t.TempDir(), "b4-tun.state")}
	t.Cleanup(func() { stateFileCandidates = saved })
	stubRules(t, rosRules)
	if FirewallLeft() {
		t.Error("without a state file no TUN run has left firewall rules")
	}
	for _, capture := range []string{"ports", "default"} {
		for _, skip := range []bool{false, true} {
			r := &routeManager{tunName: "b4tun0", resolvedCapture: capture, routeTable: 97, mark: 0x8000, skipTables: skip}
			r.saveState()
			if got := FirewallLeft(); got == skip {
				t.Errorf("capture %s, Skip Setup at start %v: FirewallLeft() = %v while the TUN run is not torn down", capture, skip, got)
			}
			r.teardown()
			if FirewallLeft() {
				t.Errorf("capture %s, Skip Setup at start %v: FirewallLeft() is still true after the teardown", capture, skip)
			}
		}
	}
}

func TestTeardownRemovesTheWholeDefaultLocalGuardsByTheirMarksOnly(t *testing.T) {
	saved := stateFileCandidates
	stateFileCandidates = []string{filepath.Join(t.TempDir(), "b4-tun.state")}
	t.Cleanup(func() { stateFileCandidates = saved })
	f := stubRules(t, rosRules)
	r := &routeManager{tunName: "b4tun0", resolvedCapture: "default", routeTable: 97, mark: 0x8000, bypassGuardAdded: [3]bool{true, true, true}, skipTables: true}
	r.teardown()
	for _, mark := range []string{"0x20000000/0x20000000", "0x10000000/0x10000000", r.queueMarkMatch()} {
		if f.index("ip rule del fwmark "+mark+" lookup local") < 0 {
			t.Errorf("teardown left the guard for mark %s; calls: %q", mark, f.calls)
		}
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "ip rule del") && strings.Contains(c, "lookup local") && !strings.Contains(c, "fwmark 0x") {
			t.Errorf("%q could delete the system's local rule", c)
		}
	}
	if r.bypassGuardAdded != [3]bool{} {
		t.Error("the guards are still recorded after teardown")
	}
}

func recordTUNLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	log.StartRecording(buf, log.LevelInfo)
	t.Cleanup(func() { log.StopRecording(buf) })
	return buf
}

func TestEachWholeDefaultLocalGuardWarnsOnceAboutItsOwnFailedAdd(t *testing.T) {
	for _, c := range []struct {
		name    string
		failing []string
	}{
		{"every add fails", []string{clientGuardAdd, reinjectGuardAdd, queueGuardAdd}},
		{"only the client-direction add fails", []string{clientGuardAdd}},
	} {
		t.Run(c.name, func(t *testing.T) {
			buf := recordTUNLog(t)
			f := stubRules(t, rosRules)
			f.fail = func(cmd string) bool { return slices.Contains(c.failing, cmd) }
			r := &routeManager{tunName: "b4tun0", outIface: "eth0", routeTable: 97, mark: 0x8000}
			r.ensureBypassGuards()
			r.ensureBypassGuards()
			for _, g := range r.bypassGuards() {
				want := 0
				if slices.Contains(c.failing, strings.Join(localLookupRuleArgs("add", g.mark, g.before-1), " ")) {
					want = 1
				}
				if n := strings.Count(buf.String(), "with mark "+g.mark+" for this device's own addresses on this device could not be added"); n != want {
					t.Errorf("the failed add for mark %s was reported %d times over two reconciles, want %d; log:\n%s", g.mark, n, want, buf.String())
				}
			}
		})
	}
}

func TestAWholeDefaultLocalGuardIsReportedRestoredOnlyAfterItWasAdded(t *testing.T) {
	buf := recordTUNLog(t)
	f := stubRules(t, "90:\tfrom all lookup local\n32766:\tfrom all lookup main\n")
	r := &routeManager{tunName: "b4tun0", outIface: "eth0", routeTable: 97}
	r.ensureBypassGuards()
	f.show = "87:\tfrom all fwmark 0x20000000/0x20000000 lookup local\n" + rosRules
	r.ensureBypassGuards()
	if strings.Contains(buf.String(), "restored the rule that looks up the local routing table for mark "+reinjectMarkMatch()) {
		t.Errorf("the re-inject guard, added for the first time, was logged as restored; log:\n%s", buf.String())
	}
	f.show = "98:\tfrom all fwmark 0x10000000/0x10000000 lookup local\n" + rosRules
	r.ensureBypassGuards()
	if !strings.Contains(buf.String(), "restored the rule that looks up the local routing table for mark "+clientMarkMatch()) {
		t.Errorf("the client-direction guard, added at setup and then removed, was not logged as restored; log:\n%s", buf.String())
	}
}

func TestTheSweepRemovesLeftoverWholeDefaultLocalGuards(t *testing.T) {
	out := strings.Join([]string{
		"87:\tfrom all fwmark 0x20000000/0x20000000 lookup local",
		"88:\tfrom all fwmark 0x20000000/0x20000000 lookup main suppress_prefixlength 0",
		"98:\tfrom all fwmark 0x10000000/0x10000000 lookup local",
		"87:\tfrom all fwmark 0x10000000/0x10000000 lookup local",
		"98:\tfrom all fwmark 0x1234 lookup local",
		"200:\tfrom all lookup local",
	}, "\n")
	dels, _ := planTunRuleSweep(out, ownedTunTables(0), 0x8000)
	want := strings.Join([]string{
		"ip rule del priority 87 fwmark 0x20000000/0x20000000 lookup local",
		"ip rule del priority 88 fwmark 0x20000000/0x20000000 lookup main",
		"ip rule del priority 98 fwmark 0x10000000/0x10000000 lookup local",
	}, "\n")
	if got := joinDels(dels); got != want {
		t.Errorf("sweep deletes\n%s\nwant\n%s", got, want)
	}
}

func TestWholeDefaultAddsTheQueueMarksUplinkRuleOnlyWithItsMainRule(t *testing.T) {
	buf := recordTUNLog(t)
	f := stubRules(t, stockRules)
	f.fail = func(cmd string) bool { return strings.Contains(cmd, "suppress_prefixlength") }
	r := &routeManager{tunName: "b4tun0", outIface: "eth0", routeTable: 97, mark: 0x8000}
	r.ensureQueueBypass()
	r.ensureQueueBypass()
	for _, c := range f.calls {
		if strings.HasPrefix(c, "ip rule add") && strings.HasSuffix(c, "priority 92") {
			t.Fatalf("%q ran although the rule at 91 was refused, so b4's own packets to the LAN would leave by the uplink; calls:\n%s", c, strings.Join(f.calls, "\n"))
		}
	}
	if r.queueBypassAdded {
		t.Fatal("the pair is recorded as added although its main rule was refused")
	}
	if n := strings.Count(buf.String(), "rejected the rule that keeps b4's own connections"); n != 1 {
		t.Fatalf("the refused rule was reported %d times over two reconciles, want once; log:\n%s", n, buf.String())
	}
}

func TestEachRefusedWholeDefaultRuleWarnsOnceUntilItIsAdded(t *testing.T) {
	for _, c := range []struct {
		name     string
		refused  func(cmd string) bool
		warnings []string
	}{
		{
			"ip refuses suppress_prefixlength",
			func(cmd string) bool { return strings.Contains(cmd, "suppress_prefixlength") },
			[]string{
				"rejected the rule that keeps b4's client-direction packets",
				"rejected the rule that lets re-injected packets",
				"rejected the rule that keeps b4's own connections",
			},
		},
		{
			"the client-direction rule into the uplink table fails",
			func(cmd string) bool { return cmd == "ip rule add fwmark 0x20000000/0x20000000 lookup 97 priority 89" },
			[]string{"failed to add the client-direction bypass route rule"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			buf := recordTUNLog(t)
			f := stubRules(t, stockRules)
			refuse := true
			f.fail = func(cmd string) bool { return refuse && c.refused(cmd) }
			r := &routeManager{tunName: "b4tun0", resolvedCapture: "default", outIface: "eth0", routeTable: 97, mark: 0x8000}
			reconcile := func(passes int) {
				for range passes {
					r.ensureBypass()
					r.ensureDefaultCapture()
				}
			}
			expect := func(want int, when string) {
				t.Helper()
				for _, w := range c.warnings {
					if n := strings.Count(buf.String(), w); n != want {
						t.Errorf("%s: %q was logged %d times, want %d; log:\n%s", when, w, n, want, buf.String())
					}
				}
			}
			reconcile(3)
			expect(1, "three reconciles with the rule refused")
			refuse = false
			reconcile(1)
			refuse = true
			reconcile(2)
			expect(2, "the rule added once, then refused again")
		})
	}
}

func TestReconcileRestoresTheReinjectRuleBesideTheQueueMarksRule(t *testing.T) {
	r := &routeManager{tunName: "b4tun0", resolvedCapture: "default", outIface: "eth0", routeTable: 97, mark: 0x8000}
	show := stockRules + "92:\tfrom all fwmark " + r.queueMarkMatch() + " lookup 97\n"
	f := stubRules(t, show)
	r.ensureBypass()
	if f.index("ip rule add fwmark 0x10000000/0x10000000 lookup 97 priority 100") < 0 {
		t.Fatalf("the reinject rule at 100 is missing and the queue mark's rule at 92 must not stand in for it; calls:\n%s", strings.Join(f.calls, "\n"))
	}
}
