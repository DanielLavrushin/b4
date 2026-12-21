package tables

import (
	"errors"
	"slices"
	"testing"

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
