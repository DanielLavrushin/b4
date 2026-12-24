package tables

import (
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

func capturedFamiliesManager(t *testing.T, has4, has6 bool) (*IPTablesManager, *config.Config) {
	t.Helper()
	noteQueueRulesCleared()
	t.Cleanup(noteQueueRulesCleared)
	noteDNSQueryPlacement(nil)
	t.Cleanup(func() { noteDNSQueryPlacement(nil) })
	stubDNSKernel(t, unaffectedDNSKernel)
	stubBinaryPresence(t, map[string]bool{backendIPTables: has4, backendIP6Tables: has6, "ipset": false})
	recordFirewall(t, func(args []string) bool {
		return args[0] == "ip" && (slices.Contains(args, "del") || slices.Contains(args, "delete"))
	})
	cfg := config.NewConfig()
	cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled = true, true
	manager := NewIPTablesManager(&cfg, false)
	stubProbes(manager, backendIPTables, backendIP6Tables)
	return manager, &cfg
}

func TestChecksDialTheFamilyTheIPTablesRulesCapture(t *testing.T) {
	for _, tc := range []struct {
		name       string
		has4, has6 bool
		prepare    func(*IPTablesManager)
		want       string
		notFound   string
	}{
		{"ip6tables missing", true, false, nil, "tcp4", backendIP6Tables},
		{"ip6tables without NFQUEUE", true, true, func(m *IPTablesManager) { failProbe(m, backendIP6Tables) }, "tcp4", ""},
		{"ip6tables without connbytes", true, true, func(m *IPTablesManager) {
			m.connbytesSupport[backendIP6Tables] = errors.New("xt_connbytes missing")
		}, "tcp4", ""},
		{"iptables missing", false, true, nil, "tcp6", backendIPTables},
		{"ip6tables without the conntrack direction match still captures IPv6", true, true, func(m *IPTablesManager) {
			m.ctdirSupport[backendIP6Tables] = false
		}, "", ""},
		{"both families captured", true, true, nil, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, cfg := capturedFamiliesManager(t, tc.has4, tc.has6)
			if tc.prepare != nil {
				tc.prepare(manager)
			}
			buf := captureTablesLog(t)

			if err := manager.Apply(); err != nil {
				t.Fatalf("Apply: %v", err)
			}
			if got := cfg.IPv6CaptureFailed(); got != (tc.want == "tcp4") {
				t.Errorf("IPv6 capture reported as failed: %v, with checks dialing %q", got, tc.want)
			}
			if got := cfg.HandledNetwork(); got != tc.want {
				t.Errorf("with both IP versions switched on, checks dial %q, want %q: the family the rules capture", got, tc.want)
			}
			for _, bin := range []string{backendIPTables, backendIP6Tables} {
				want := 0
				if bin == tc.notFound {
					want = 1
				}
				if n := logLinesWith(buf.String(), "IPTABLES["+bin+"]", iptFamilyLabel(bin)+" rules skipped", "not found"); n != want {
					t.Errorf("%d log lines say %s was not found, want %d:\n%s", n, bin, want, buf.String())
				}
			}

			if err := manager.Clear(); err != nil {
				t.Fatalf("Clear: %v", err)
			}
			if got := cfg.HandledNetwork(); got != "" {
				t.Errorf("after the rules are cleared the switches decide again, got %q", got)
			}
			if cfg.IPv6CaptureFailed() {
				t.Error("after the rules are cleared no IPv6 capture failure is reported")
			}
		})
	}
}

func TestAnIPTablesApplyThatBuildsNoRulesKeepsThePreviousFamilies(t *testing.T) {
	manager, cfg := capturedFamiliesManager(t, true, false)
	if err := manager.Apply(); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := cfg.HandledNetwork(); got != "tcp4" {
		t.Fatalf("the first apply captures IPv4 only, so checks dial tcp4, got %q", got)
	}

	failed := NewIPTablesManager(cfg, false)
	failProbe(failed, backendIPTables)
	if err := failed.Apply(); err == nil {
		t.Fatal("an apply without a usable binary must fail")
	}
	if got := cfg.HandledNetwork(); got != "tcp4" {
		t.Errorf("an apply that built no rules leaves the IPv4-only rules of the previous apply in place, so checks still dial tcp4, got %q", got)
	}
}

func TestAnIPTablesApplyWithAFailingLaterRuleStillCapturesOnlyIPv4(t *testing.T) {
	manager, cfg := capturedFamiliesManager(t, true, false)
	cfg.System.Tables.Masquerade.Enabled = true
	recordFirewall(t, func(args []string) bool {
		if args[0] == "ip" && (slices.Contains(args, "del") || slices.Contains(args, "delete")) {
			return true
		}
		return slices.Contains(args, "nat") && (slices.Contains(args, "-A") || slices.Contains(args, "-I"))
	})

	if err := manager.Apply(); err == nil {
		t.Fatal("the refused masquerade rule must fail the apply")
	}
	if got := cfg.HandledNetwork(); got != "tcp4" {
		t.Errorf("the capture rules went in for IPv4 only before the masquerade rule failed, so checks dial tcp4, got %q", got)
	}
}

func TestASavedIPv6SwitchIsNotAFailedCaptureUntilTheRulesAreRefreshed(t *testing.T) {
	manager, cfg := capturedFamiliesManager(t, true, false)
	cfg.Queue.IPv6Enabled = false
	if err := manager.Apply(); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	cfg.Queue.IPv6Enabled = true
	if cfg.IPv6CaptureFailed() {
		t.Error("the rules in place were never asked for IPv6, so ip6tables is not to blame yet")
	}
	if err := manager.Apply(); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !cfg.IPv6CaptureFailed() {
		t.Error("the refreshed rules were asked for IPv6 and could not capture it")
	}
}

func TestASavedIPv6SwitchWaitsForTheNFTablesRules(t *testing.T) {
	noteQueueRulesCleared()
	t.Cleanup(noteQueueRulesCleared)
	newDirectionRig(t)
	applied := directionConfig(backendNFTables)
	applied.Queue.IPv6Enabled = false
	if err := AddRules(applied); err != nil {
		t.Fatalf("AddRules: %v", err)
	}

	saved := directionConfig(backendNFTables)
	if got := saved.HandledNetwork(); got != "tcp4" {
		t.Errorf("the nftables rules in place capture IPv4 only until the saved IPv6 switch reaches them, so checks dial tcp4, got %q", got)
	}
	if saved.IPv6CaptureFailed() {
		t.Error("a saved IPv6 switch the nftables rules have not caught up with is not a failed capture")
	}
}

func TestAddRulesUnderSkipSetupPublishesNothing(t *testing.T) {
	_, cfg := capturedFamiliesManager(t, true, false)
	cfg.System.Tables.SkipSetup = true

	if err := AddRules(cfg); err != nil {
		t.Fatalf("AddRules: %v", err)
	}
	if got := cfg.HandledNetwork(); got != "" {
		t.Errorf("b4 adds no rules under skip_setup, so the switches decide, got %q", got)
	}
}

func TestTheMonitorLeavesOutABinaryTheApplyCouldNotUse(t *testing.T) {
	const unsupported, lockHeld = "exit status 2", "Another app is currently holding the xtables lock"
	for _, tc := range []struct {
		name    string
		bin     string
		target  string
		reason  string
		present bool
	}{
		{"ip6tables without NFQUEUE", backendIP6Tables, "NFQUEUE", unsupported, true},
		{"ip6tables without connbytes", backendIP6Tables, "connbytes", unsupported, true},
		{"iptables without NFQUEUE", backendIPTables, "NFQUEUE", unsupported, true},
		{"ip6tables while another program holds the lock", backendIP6Tables, "NFQUEUE", lockHeld, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noteQueueRulesCleared()
			t.Cleanup(noteQueueRulesCleared)
			rig := newDirectionRig(t)
			refusing := true
			rig.refuse = func(args []string) bool {
				return refusing && args[0] == tc.bin && slices.Contains(args, "B4_MODULE_TEST") && slices.Contains(args, tc.target)
			}
			refused := run
			run = func(args ...string) (string, error) {
				out, err := refused(args...)
				if err != nil && rig.refuse(args) {
					err = errors.New(tc.reason)
				}
				return out, err
			}
			cfg := directionConfig(backendIPTables)
			if err := AddRules(cfg); err != nil {
				t.Fatalf("AddRules: %v", err)
			}

			m := &Monitor{}
			if got := m.checkRules(cfg); got != tc.present {
				t.Fatalf("after the apply the monitor finds the rules in place: %v, want %v", got, tc.present)
			}

			refusing = false
			if err := AddRules(cfg); err != nil {
				t.Fatalf("AddRules: %v", err)
			}
			if !m.checkRules(cfg) {
				t.Fatal("the monitor finds rules missing although both binaries took them")
			}
			rig.h.iptTable(tc.bin, "mangle").chain(iptChainName).rules = nil
			if m.checkRules(cfg) {
				t.Errorf("%s works again, so the monitor must notice that its queue rules are gone", tc.bin)
			}
		})
	}
}

func TestTheMonitorProbesARefusedBinaryAgain(t *testing.T) {
	for _, tc := range []struct {
		name      string
		bin       string
		target    string
		works     bool
		requested bool
		waited    bool
		restored  bool
	}{
		{"ip6tables works by the next probe", backendIP6Tables, "NFQUEUE", true, false, true, true},
		{"iptables works by the next probe", backendIPTables, "NFQUEUE", true, false, true, true},
		{"ip6tables works when a firewall rewrite asks for a check", backendIP6Tables, "NFQUEUE", true, true, false, true},
		{"the next probe is not due yet", backendIP6Tables, "NFQUEUE", true, false, false, false},
		{"ip6tables is refused by the next probe too", backendIP6Tables, "NFQUEUE", false, false, true, false},
		{"ip6tables still lacks connbytes at the next probe", backendIP6Tables, "connbytes", false, false, true, false},
		{"ip6tables is refused when a firewall rewrite asks for a check", backendIP6Tables, "NFQUEUE", false, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noteQueueRulesCleared()
			t.Cleanup(noteQueueRulesCleared)
			rig := newDirectionRig(t)
			works := false
			rig.refuse = func(args []string) bool {
				return !works && args[0] == tc.bin && slices.Contains(args, "B4_MODULE_TEST") && slices.Contains(args, tc.target)
			}
			cfg := directionConfig(backendIPTables)
			if err := AddRules(cfg); err != nil {
				t.Fatalf("AddRules: %v", err)
			}
			probedAt := refusedProbedAt
			t.Cleanup(func() { refusedProbedAt = probedAt })
			refusedProbedAt = time.Now()
			if tc.waited {
				refusedProbedAt = refusedProbedAt.Add(-refusedProbeInterval)
			}
			works = tc.works

			m := &Monitor{cfgPtr: &atomic.Pointer[config.Config]{}, backend: backendIPTables}
			m.cfgPtr.Store(cfg)
			if _, restored := m.ensureRules(tc.requested); restored != tc.restored {
				t.Errorf("the monitor restored the rules: %v, want %v", restored, tc.restored)
			}
			queued := iptListingQueuesTCP(rig.h.iptTable(tc.bin, "mangle").save(iptChainName), iptChainName)
			if queued != tc.restored {
				t.Errorf("%s queues TCP: %v, want %v", tc.bin, queued, tc.restored)
			}
			if _, restored := m.ensureRules(false); restored {
				t.Error("the monitor restores the rules again on the following check")
			}
		})
	}
}

func TestOneFailedProbeDuringARestoreCostsIPv4OneCheck(t *testing.T) {
	noteQueueRulesCleared()
	t.Cleanup(noteQueueRulesCleared)
	probedAt := refusedProbedAt
	t.Cleanup(func() { refusedProbedAt = probedAt })
	refusedProbedAt = time.Time{}
	rig := newDirectionRig(t)
	killed := false
	rig.refuse = func(args []string) bool {
		return killed && args[0] == backendIPTables && slices.Contains(args, "B4_MODULE_TEST") && slices.Contains(args, "NFQUEUE")
	}
	cfg := directionConfig(backendIPTables)
	if err := AddRules(cfg); err != nil {
		t.Fatalf("AddRules: %v", err)
	}
	m := &Monitor{cfgPtr: &atomic.Pointer[config.Config]{}, backend: backendIPTables}
	m.cfgPtr.Store(cfg)
	if _, restored := m.ensureRules(false); restored {
		t.Fatal("the monitor restored rules that were in place")
	}

	rig.h.iptTable(backendIPTables, "mangle").chain(iptChainName).rules = nil
	killed = true
	m.ensureRules(false)
	killed = false
	m.ensureRules(false)
	if !iptListingQueuesTCP(rig.h.iptTable(backendIPTables, "mangle").save(iptChainName), iptChainName) {
		t.Error("one failed probe during a restore left IPv4 without its queue rules after the next check")
	}
}
