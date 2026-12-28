package tables

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func appliedResetGlobals(t *testing.T) {
	t.Helper()
	origAdd, origClear, origRun := addRulesFn, clearRulesFn, run
	origApplied, origBackend := rulesAppliedCfg, rulesAppliedBackend
	t.Cleanup(func() {
		addRulesFn, clearRulesFn, run = origAdd, origClear, origRun
		rulesMu.Lock()
		rulesAppliedCfg, rulesAppliedBackend = origApplied, origBackend
		rulesMu.Unlock()
		activeSteering = nil
		discoveryRun.Store(nil)
	})
}

type appliedRuleCalls struct {
	cleared, added []*config.Config
}

func recordRuleCalls(recordApplied bool) *appliedRuleCalls {
	calls := &appliedRuleCalls{}
	clearRulesFn = func(c *config.Config) error {
		calls.cleared = append(calls.cleared, c)
		return nil
	}
	addRulesFn = func(c *config.Config) error {
		calls.added = append(calls.added, c)
		if recordApplied {
			rulesAppliedCfg = c
		}
		return nil
	}
	return calls
}

func appliedTestConfig(mark uint) *config.Config {
	cfg := config.NewConfig()
	cfg.Queue.IPv4Enabled = true
	cfg.Queue.Mark = mark
	return &cfg
}

func appliedDuringDiscovery(t *testing.T, out string, runErr error) (*Monitor, *config.Config, *config.Config) {
	t.Helper()
	hasBinaryCache.Store(backendIPTables, true)
	t.Cleanup(func() { hasBinaryCache.Delete(backendIPTables) })
	run = func(args ...string) (string, error) {
		return out, runErr
	}
	m, ptr := newLockTestMonitor(t)
	rulesAppliedBackend = ""
	applied, published := appliedTestConfig(0x8000), appliedTestConfig(0x4000000)
	ptr.Store(published)
	rulesMu.Lock()
	rulesAppliedCfg = applied
	rulesMu.Unlock()
	activeSteering = &discoverySteering{}
	return m, applied, published
}

func TestRefreshRulesClearsTheRulesThatWereApplied(t *testing.T) {
	appliedResetGlobals(t)
	calls := recordRuleCalls(true)
	before, after := appliedTestConfig(0x8000), appliedTestConfig(0x4000000)

	rulesAppliedCfg = nil
	if err := RefreshRules(before); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if calls.cleared[0] != before {
		t.Errorf("with nothing applied yet, the refresh has only the new configuration to clear with")
	}

	if err := RefreshRules(after); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if calls.cleared[1] != before {
		t.Errorf("the refresh cleared with the new configuration, so rules built from the old one, such as the CONNMARK rule of the old queue mark, stay in the firewall for good")
	}
	if calls.added[1] != after {
		t.Errorf("the refresh must apply the new configuration")
	}
}

func TestClearAppliedRulesClearsWhatWasInstalled(t *testing.T) {
	appliedResetGlobals(t)
	calls := recordRuleCalls(false)
	installed, live := appliedTestConfig(0x8000), appliedTestConfig(0x4000000)

	rulesAppliedCfg = installed
	if err := ClearAppliedRules(live); err != nil {
		t.Fatalf("clear: %v", err)
	}
	rulesAppliedCfg = nil
	if err := ClearAppliedRules(live); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if calls.cleared[0] != installed {
		t.Errorf("stopping b4 cleared with the live configuration although its rules were never applied, so the installed ones stay after stop")
	}
	if calls.cleared[1] != live {
		t.Errorf("with nothing recorded, stopping b4 has only the live configuration to clear with")
	}
}

func (h *goldenHost) firewallState() string {
	var b strings.Builder
	for _, bin := range slices.Sorted(maps.Keys(h.ipt)) {
		for _, table := range slices.Sorted(maps.Keys(h.ipt[bin])) {
			for _, c := range h.ipt[bin][table].chains {
				if !c.builtin || len(c.rules) > 0 {
					fmt.Fprintf(&b, "%s %s %s %q\n", bin, table, c.name, c.rules)
				}
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(h.nft)) {
		b.WriteString(goldenNftRender(key, h.nft[key], h.nft[key].order))
	}
	fmt.Fprintf(&b, "ipsets %q\n", h.ipsets)
	return b.String()
}

func (h *goldenHost) addManualRules(t *testing.T) {
	t.Helper()
	for _, bin := range goldenIptBinaries {
		for _, rule := range []string{
			"mangle -A PREROUTING -p tcp --sport 8443 -j NFQUEUE --queue-num 200",
			"mangle -A PREROUTING -p udp --sport 53 -j NFQUEUE --queue-num 200",
			"mangle -A PREROUTING -p tcp --dport 8443 -j TCPMSS --set-mss 1300",
			"mangle -A FORWARD -m mac --mac-source 02:00:00:00:00:01 -j RETURN",
			"mangle -A FORWARD -p tcp --dport 8443 -j TCPMSS --set-mss 1300",
			"mangle -A OUTPUT -m mark --mark 0x40 -j ACCEPT",
			"mangle -A OUTPUT -p udp --dport 53 -j NFQUEUE --queue-num 200",
			"mangle -A OUTPUT -p tcp --dport 8443 -j TCPMSS --set-mss 1300",
			"nat -A POSTROUTING -m mark --mark 0x8000/0x8000 -j RETURN",
		} {
			if out, err := h.run(append([]string{bin, "-w", "-t"}, strings.Fields(rule)...)...); err != nil {
				t.Fatalf("%s %s: %v %s", bin, rule, err, out)
			}
		}
	}
}

func skipSetupTurnedOn(cfg *config.Config) *config.Config {
	next := *cfg
	next.System.Tables.SkipSetup = true
	return &next
}

func skipSetupStopConfig(backend string) *config.Config {
	cfg := goldenConfig(backend, config.DSCPConfig{Enabled: true, Value: 7})
	cfg.Queue.IPv6Enabled = true
	cfg.Queue.MSSClamp.Enabled, cfg.Queue.MSSClamp.Size = true, 1200
	cfg.Queue.Devices.Enabled, cfg.Queue.Devices.WhiteIsBlack = true, true
	cfg.Queue.Devices.Devices = []config.Device{{MAC: "02:00:00:00:00:02", Selected: true, MSSClamp: 900}}
	cfg.System.Tables.Masquerade.Enabled = true
	return cfg
}

func TestStoppingAfterSkipSetupWasSwitchedOnRemovesOnlyB4Rules(t *testing.T) {
	for _, backend := range []string{backendIPTables, backendIPTablesLegacy, backendNFTables} {
		t.Run(backend, func(t *testing.T) {
			h := newGoldenHost(t)
			goldenIsolate(t, h)
			h.addManualRules(t)
			before := h.firewallState()

			cfg := skipSetupStopConfig(backend)
			if err := AddRules(cfg); err != nil {
				t.Fatalf("add: %v", err)
			}
			if h.firewallState() == before {
				t.Fatal("b4 installed no rules, so there is nothing to remove")
			}
			if err := ClearAppliedRules(skipSetupTurnedOn(cfg)); err != nil {
				t.Fatalf("clear: %v", err)
			}
			if after := h.firewallState(); after != before {
				t.Errorf("after a stop with the switch turned on the firewall is\n%s\nwant it as it was before b4 started\n%s", after, before)
			}
			h.take()
			if err := ClearAppliedRules(skipSetupTurnedOn(cfg)); err != nil {
				t.Fatalf("second clear: %v", err)
			}
			if lines := h.take(); len(lines) != 0 {
				t.Errorf("clearing again with nothing left ran %q", lines)
			}
		})
	}
}

func TestStoppingInNFQUEUEModeAfterSkipSetupWasSwitchedOnRemovesTheDNSOverTCPRedirect(t *testing.T) {
	for _, backend := range []string{backendIPTables, backendIPTablesLegacy, backendNFTables} {
		t.Run(backend, func(t *testing.T) {
			h, cfg := tunDNSTCPRig(t, backend)
			nft := newTUNNftStub(t)
			cfg.Queue.Mode, cfg.Queue.IPv6Enabled = "nfqueue", true
			SetDNSTCPListenerReady(true, true)
			redirects := func() []string {
				var found []string
				for _, bin := range goldenIptBinaries {
					if tb := h.ipt[bin]["nat"]; tb != nil && tb.chain(dnsTCPChainName) != nil {
						found = append(found, bin)
					}
					for _, chain := range []string{"PREROUTING", "OUTPUT"} {
						found = append(found, goldenIptRules(h, bin, "nat", chain)...)
					}
				}
				for family, table := range map[string]string{"ip": nftDNSTCPTableName, "ip6": nftDNSTCPTableName6} {
					if nft.table(family, table) {
						found = append(found, table)
					}
				}
				return found
			}
			if err := AddRules(cfg); err != nil {
				t.Fatalf("add: %v", err)
			}
			if len(redirects()) < 2 {
				t.Fatalf("the redirect was not built for both families: %q", redirects())
			}
			if err := ClearAppliedRules(skipSetupTurnedOn(cfg)); err != nil {
				t.Fatalf("clear: %v", err)
			}
			if left := redirects(); len(left) != 0 {
				t.Errorf("after a stop with the switch turned on the DNS over TCP redirect is still there: %q", left)
			}
		})
	}
}

func TestStoppingInNFQUEUEModeWithSkipSetupOnSinceStartRunsNoFirewallCommand(t *testing.T) {
	for _, backend := range []string{backendIPTables, backendNFTables} {
		t.Run(backend, func(t *testing.T) {
			h := newGoldenHost(t)
			goldenIsolate(t, h)
			if err := saveSysctlSnapshot(map[string]string{collectedAccounting.Name: "0", conntrackLiberalSysctl: "0"}); err != nil {
				t.Fatal(err)
			}
			cfg := skipSetupTurnedOn(skipSetupStopConfig(backend))
			if err := AddRules(cfg); err != nil {
				t.Fatalf("add: %v", err)
			}
			if err := ClearAppliedRules(cfg); err != nil {
				t.Fatalf("clear: %v", err)
			}
			if lines := h.take(); len(lines) != 0 {
				t.Fatalf("stopping b4 with the switch on since start ran %q", lines)
			}
		})
	}
}

func TestClearInstalledRulesIgnoresSkipSetupAndKeepsManualRules(t *testing.T) {
	for _, backend := range []string{backendIPTables, backendIPTablesLegacy, backendNFTables} {
		t.Run(backend, func(t *testing.T) {
			h := newGoldenHost(t)
			goldenIsolate(t, h)
			h.addManualRules(t)
			before := h.firewallState()

			cfg := skipSetupStopConfig(backend)
			sources := goldenSet("golden-source-mss", "")
			sources.Targets.IPs, sources.Targets.IpsToMatch = nil, nil
			sources.Targets.SourceIPs = []string{"192.168.5.0/24"}
			sources.MSSClamp.Enabled, sources.MSSClamp.Size = true, 99
			cfg.Sets = append(cfg.Sets, sources)
			if err := cfg.Validate(); err != nil {
				t.Fatalf("validate: %v", err)
			}
			if err := AddRules(cfg); err != nil {
				t.Fatalf("add: %v", err)
			}
			if h.firewallState() == before {
				t.Fatal("b4 installed no rules, so there is nothing to remove")
			}
			if backend != backendNFTables && !strings.Contains(h.firewallState(), "192.168.5.0/24") {
				t.Fatal("the MSS clamp of the set limited by Source IPs was not installed")
			}
			resetDSCPState(t)
			rulesMu.Lock()
			rulesAppliedCfg, rulesAppliedBackend = nil, ""
			rulesMu.Unlock()

			path := filepath.Join(t.TempDir(), "b4.json")
			if err := skipSetupTurnedOn(cfg).SaveToFile(path); err != nil {
				t.Fatalf("save: %v", err)
			}
			saved := config.NewConfig()
			if _, err := saved.LoadWithMigration(path); err != nil {
				t.Fatalf("load: %v", err)
			}
			if err := clearTablesNFQUEUE(&saved); err != nil {
				t.Fatalf("clear: %v", err)
			}
			if after := h.firewallState(); after != before {
				t.Errorf("after --clear-tables with the switch on the firewall is\n%s\nwant it as it was before b4 started\n%s", after, before)
			}
			if !saved.System.Tables.SkipSetup {
				t.Error("clearing the rules turned the switch off in the caller's configuration")
			}
		})
	}
}

func clearTablesNFQUEUE(cfg *config.Config) error {
	return ClearInstalledRules(cfg, false)
}

func (h *goldenHost) copyRulesByHand(t *testing.T, bin, chain string) []string {
	t.Helper()
	var copies []string
	for _, rule := range goldenIptRules(h, bin, "mangle", chain) {
		if strings.Contains(rule, "-j B4") || strings.Contains(rule, "b4_mss_") {
			continue
		}
		copies = append(copies, rule)
		if out, err := h.run(append([]string{bin, "-w", "-t", "mangle", "-A", chain}, strings.Fields(rule)...)...); err != nil {
			t.Fatalf("%s %s: %v %s", bin, rule, err, out)
		}
	}
	if len(copies) == 0 {
		t.Fatalf("%s: b4 has no rule of its own in mangle %s to copy", bin, chain)
	}
	return copies
}

func TestClearingWithSkipSetupOnKeepsCopiesOfB4RulesAddedByHand(t *testing.T) {
	for name, clearFn := range map[string]func(*config.Config) error{"stop": ClearAppliedRules, "clear-tables": clearTablesNFQUEUE} {
		for _, backend := range []string{backendIPTables, backendIPTablesLegacy} {
			t.Run(name+"/"+backend, func(t *testing.T) {
				h := newGoldenHost(t)
				goldenIsolate(t, h)
				cfg := skipSetupStopConfig(backend)
				if err := AddRules(cfg); err != nil {
					t.Fatalf("add: %v", err)
				}
				copies := h.copyRulesByHand(t, backend, "OUTPUT")
				if err := clearFn(skipSetupTurnedOn(cfg)); err != nil {
					t.Fatalf("clear: %v", err)
				}
				if left := goldenIptRules(h, backend, "mangle", "OUTPUT"); !slices.Equal(left, copies) {
					t.Errorf("mangle OUTPUT = %q, want the rules added by hand while the switch was on: %q", left, copies)
				}
			})
		}
	}
}

func (h *goldenHost) addByHand(t *testing.T, bin, table, chain string, rules ...string) {
	t.Helper()
	for _, rule := range rules {
		if out, err := h.run(append([]string{bin, "-w", "-t", table, "-A", chain}, strings.Fields(rule)...)...); err != nil {
			t.Fatalf("%s %s: %v %s", bin, rule, err, out)
		}
	}
}

func (h *goldenHost) wantOnly(t *testing.T, bin, table, chain string, want []string) {
	t.Helper()
	if left := goldenIptRules(h, bin, table, chain); !slices.Equal(left, want) {
		t.Errorf("%s %s %s = %q, want only the rules added by hand: %q", bin, table, chain, left, want)
	}
}

func forgetAppliedRules(t *testing.T) {
	t.Helper()
	resetDSCPState(t)
	rulesMu.Lock()
	rulesAppliedCfg, rulesAppliedBackend = nil, ""
	rulesMu.Unlock()
	masqApplied.Store(nil)
	mssApplied.Store(nil)
}

func clearedWithSkipSetupOn(t *testing.T, check func(t *testing.T, clearAll func(*config.Config))) {
	t.Helper()
	t.Run("stop", func(t *testing.T) {
		check(t, func(cfg *config.Config) {
			if err := ClearAppliedRules(skipSetupTurnedOn(cfg)); err != nil {
				t.Fatalf("stop: %v", err)
			}
		})
	})
	t.Run("clear-tables", func(t *testing.T) {
		check(t, func(cfg *config.Config) {
			forgetAppliedRules(t)
			if err := clearTablesNFQUEUE(skipSetupTurnedOn(cfg)); err != nil {
				t.Fatalf("clear-tables: %v", err)
			}
		})
	})
}

func TestClearTablesWithSkipSetupOnLeavesTheFirewallAloneWhenB4LeftNoRules(t *testing.T) {
	for _, backend := range []string{backendIPTables, backendIPTablesLegacy} {
		t.Run(backend, func(t *testing.T) {
			h := newGoldenHost(t)
			goldenIsolate(t, h)
			cfg := skipSetupStopConfig(backend)
			if err := AddRules(cfg); err != nil {
				t.Fatalf("add: %v", err)
			}
			copies := map[string][]string{}
			for _, chain := range []string{"OUTPUT", "FORWARD"} {
				copies[chain] = h.copyRulesByHand(t, backend, chain)
			}
			h.addByHand(t, backend, "nat", "POSTROUTING", "-m mark --mark 0x20000000/0x20000000 -j RETURN")
			if err := ClearAppliedRules(skipSetupTurnedOn(cfg)); err != nil {
				t.Fatalf("stop: %v", err)
			}
			stopped := h.firewallState()
			for chain, want := range copies {
				h.wantOnly(t, backend, "mangle", chain, want)
			}
			forgetAppliedRules(t)
			if err := clearTablesNFQUEUE(skipSetupTurnedOn(cfg)); err != nil {
				t.Fatalf("clear-tables: %v", err)
			}
			if after := h.firewallState(); after != stopped {
				t.Errorf("--clear-tables after a clean stop changed the firewall to\n%s\nwant it left as it was\n%s", after, stopped)
			}
		})
	}
}

func TestClearingWithSkipSetupOnRemovesOnlyTheDNSQueueRulesB4Installed(t *testing.T) {
	const query, answer, answerOnly = "-p udp --dport 53 ", "-p udp --sport 53 ", "-p udp --sport 53 ! --dport 53 "
	for _, tc := range []struct {
		name   string
		kernel dnsKernel
		hand   []string
	}{
		{"mangle", dnsKernel{Release: "5.15-ndm", KeeneticOS: true}, []string{answerOnly}},
		{"raw", affectedDNSKernel, []string{query, answer}},
		{"copy", keeneticDNSKernel, []string{query, answer}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearedWithSkipSetupOn(t, func(t *testing.T, clearAll func(*config.Config)) {
				h := newGoldenHost(t)
				goldenIsolate(t, h)
				stubDNSKernel(t, tc.kernel)
				stubDNSCopyListener(t, func() (uint16, error) { return 537, nil })
				cfg := skipSetupStopConfig(backendIPTables)
				before := h.firewallState()
				if err := AddRules(cfg); err != nil {
					t.Fatalf("add: %v", err)
				}
				if got := installedDNSQueryPlacement(backendIPTables).String(); got != tc.name {
					t.Fatalf("DNS queries are placed in %q, want %q", got, tc.name)
				}
				queue := strings.Join(NewIPTablesManager(cfg, false).buildNFQSpec(cfg.Queue.StartNum, cfg.Queue.Threads), " ")
				hand := []string{"-m mark --mark 0x8000/0x8000 -j CONNMARK --save-mark --nfmask 0x8000 --ctmask 0x8000"}
				for _, match := range tc.hand {
					hand = append(hand, match+queue)
				}
				h.addByHand(t, backendIPTables, "mangle", "OUTPUT", hand...)
				clearAll(cfg)
				h.wantOnly(t, backendIPTables, "mangle", "OUTPUT", hand)
				h.ipt[backendIPTables]["mangle"].chain("OUTPUT").rules = nil
				if after := h.firewallState(); after != before {
					t.Errorf("besides the rules added by hand the firewall is\n%s\nwant it as it was before b4 started\n%s", after, before)
				}
			})
		})
	}
}

func TestClearingWithSkipSetupOnRunsNoRawTableCommandOnKeeneticWithoutIt(t *testing.T) {
	clearedWithSkipSetupOn(t, func(t *testing.T, clearAll func(*config.Config)) {
		h := newGoldenHost(t)
		goldenIsolate(t, h)
		stubDNSKernel(t, keeneticDNSKernel)
		stubDNSCopyListener(t, func() (uint16, error) { return 537, nil })
		for _, module := range []string{"iptable_raw", "ip6table_raw"} {
			if err := os.RemoveAll(filepath.Join(kmodSysRoot, module)); err != nil {
				t.Fatal(err)
			}
		}
		cfg := skipSetupStopConfig(backendIPTables)
		if err := AddRules(cfg); err != nil {
			t.Fatalf("add: %v", err)
		}
		h.take()
		clearAll(cfg)
		for _, line := range h.take() {
			if strings.Contains(line, "-t raw") {
				t.Errorf("clearing ran %q, which can load the raw table b4 keeps out of KeeneticOS", line)
			}
		}
	})
}

func TestClearingWithSkipSetupOnKeepsAReturnOnTheClientMarkAddedByHand(t *testing.T) {
	for _, masquerade := range []bool{true, false} {
		t.Run(fmt.Sprintf("masquerade=%v", masquerade), func(t *testing.T) {
			clearedWithSkipSetupOn(t, func(t *testing.T, clearAll func(*config.Config)) {
				h := newGoldenHost(t)
				goldenIsolate(t, h)
				cfg := skipSetupStopConfig(backendIPTables)
				cfg.System.Tables.Masquerade.Enabled = masquerade
				if err := AddRules(cfg); err != nil {
					t.Fatalf("add: %v", err)
				}
				hand := []string{"-m mark --mark 0x20000000/0x20000000 -j RETURN", "-o wan0 -j MASQUERADE"}
				h.addByHand(t, backendIPTables, "nat", "POSTROUTING", hand...)
				clearAll(cfg)
				h.wantOnly(t, backendIPTables, "nat", "POSTROUTING", hand)
			})
		})
	}
}

func TestClearingWithSkipSetupOnLeavesAnAddressFamilyB4DidNotUse(t *testing.T) {
	clearedWithSkipSetupOn(t, func(t *testing.T, clearAll func(*config.Config)) {
		h := newGoldenHost(t)
		goldenIsolate(t, h)
		cfg := skipSetupStopConfig(backendIPTables)
		cfg.Queue.IPv6Enabled = false
		if err := AddRules(cfg); err != nil {
			t.Fatalf("add: %v", err)
		}
		if rules := goldenIptRules(h, backendIP6Tables, "mangle", "OUTPUT"); len(rules) != 0 {
			t.Fatalf("b4 installed %q in ip6tables with IPv6 off", rules)
		}
		accept, clamp := "-m mark --mark 0x8000/0x8000 -j ACCEPT", "-p tcp --dport 443 --tcp-flags SYN,RST SYN -j TCPMSS --set-mss 1200"
		h.addByHand(t, backendIP6Tables, "mangle", "OUTPUT", accept)
		h.addByHand(t, backendIP6Tables, "mangle", "FORWARD", clamp)
		later := *cfg
		later.Queue.IPv6Enabled = true
		clearAll(&later)
		h.wantOnly(t, backendIP6Tables, "mangle", "OUTPUT", []string{accept})
		h.wantOnly(t, backendIP6Tables, "mangle", "FORWARD", []string{clamp})
		h.wantOnly(t, backendIPTables, "mangle", "OUTPUT", nil)
	})
}

func TestClearingWithSkipSetupOnRemovesTheIPv6AnswerRulesInstalledWhileIPv6IsOff(t *testing.T) {
	clearedWithSkipSetupOn(t, func(t *testing.T, clearAll func(*config.Config)) {
		h, cfg := echOnlyRig(t, backendIPTables, true)
		if len(goldenB4Leftovers(h, backendIP6Tables)) == 0 {
			t.Fatal("b4 installed no IPv6 answer rules")
		}
		copies := h.copyRulesByHand(t, backendIP6Tables, "OUTPUT")
		clearAll(cfg)
		h.wantOnly(t, backendIP6Tables, "mangle", "OUTPUT", copies)
		h.ipt[backendIP6Tables]["mangle"].chain("OUTPUT").rules = nil
		if left := goldenB4Leftovers(h, backendIP6Tables); len(left) > 0 {
			t.Errorf("ip6tables keeps b4 rules: %q", left)
		}
	})
}

func TestClearingWithSkipSetupOnRemovesARuleTwoSettingsShareOnlyOnce(t *testing.T) {
	clearedWithSkipSetupOn(t, func(t *testing.T, clearAll func(*config.Config)) {
		h := newGoldenHost(t)
		goldenIsolate(t, h)
		cfg := skipSetupStopConfig(backendIPTables)
		set := goldenSet("same-device", "")
		set.Targets.IPs, set.Targets.IpsToMatch = nil, nil
		set.Targets.SourceDevices = []string{cfg.Queue.Devices.Devices[0].MAC}
		set.MSSClamp.Enabled, set.MSSClamp.Size = true, cfg.Queue.Devices.Devices[0].MSSClamp
		cfg.Sets = append(cfg.Sets, set)
		if err := cfg.Validate(); err != nil {
			t.Fatalf("validate: %v", err)
		}
		_, clamps := NewIPTablesManager(cfg, false).buildMSSManifestFor([]string{backendIPTables}, captureChainPre, true)
		seen, shared := map[string]bool{}, 0
		for _, r := range clamps {
			key := r.Chain + " " + strings.Join(r.Spec, " ")
			if seen[key] {
				shared++
			}
			seen[key] = true
		}
		if shared == 0 {
			t.Fatal("the device and the set do not share an MSS clamp rule")
		}
		if err := AddRules(cfg); err != nil {
			t.Fatalf("add: %v", err)
		}
		copies := h.copyRulesByHand(t, backendIPTables, "FORWARD")
		clearAll(cfg)
		h.wantOnly(t, backendIPTables, "mangle", "FORWARD", copies)
	})
}

func TestClearingWithSkipSetupOnTakesABusyFirewallForOneThatStillHasB4Rules(t *testing.T) {
	clearedWithSkipSetupOn(t, func(t *testing.T, clearAll func(*config.Config)) {
		h := newGoldenHost(t)
		goldenIsolate(t, h)
		cfg := skipSetupStopConfig(backendIPTables)
		if err := AddRules(cfg); err != nil {
			t.Fatalf("add: %v", err)
		}
		busy := map[string]bool{}
		run = func(args ...string) (string, error) {
			if line := strings.Join(args, " "); len(args) > 4 && args[4] == "-S" && !busy[line] {
				busy[line] = true
				return "Another app is currently holding the xtables lock.", errors.New("exit status 4")
			}
			return h.run(args...)
		}
		clearAll(cfg)
		if len(busy) == 0 {
			t.Fatal("no chain was looked up")
		}
		for _, at := range [][2]string{{"mangle", "OUTPUT"}, {"mangle", "FORWARD"}, {"nat", "POSTROUTING"}} {
			for _, bin := range []string{backendIPTables, backendIP6Tables} {
				h.wantOnly(t, bin, at[0], at[1], nil)
			}
		}
	})
}

func TestClearInstalledRulesWithoutAFirewallToolFailsOnlyWithSkipSetupOff(t *testing.T) {
	for _, mode := range []string{"nfqueue", "tun"} {
		t.Run(mode, func(t *testing.T) {
			h := newGoldenHost(t)
			goldenIsolate(t, h)
			for _, bin := range append(slices.Clone(goldenIptBinaries), "nft") {
				hasBinaryCache.Store(bin, false)
			}
			cfg := skipSetupStopConfig("")
			cfg.Queue.Mode = mode
			if err := clearTablesNFQUEUE(skipSetupTurnedOn(cfg)); err != nil {
				t.Errorf("with the switch on and no firewall tool there is nothing to clear, yet --clear-tables failed: %v", err)
			}
			if err := clearTablesNFQUEUE(cfg); err == nil {
				t.Error("with the switch off --clear-tables did not report the missing firewall tool")
			}
		})
	}
}

func TestAStopWithSkipSetupOnLeavesTheConntrackSettingsToClearTables(t *testing.T) {
	for _, mode := range []string{"nfqueue", "tun"} {
		for _, backend := range []string{backendIPTables, backendNFTables} {
			t.Run(mode+"/"+backend, func(t *testing.T) {
				h := newGoldenHost(t)
				goldenIsolate(t, h)
				t.Cleanup(func() { tunFirewallClosed.Store(false) })
				cfg := skipSetupStopConfig(backend)
				cfg.Queue.Mode = mode
				apply, stop := AddRules, ClearAppliedRules
				if mode == "tun" {
					apply = func(*config.Config) error { ApplyConntrackSysctls(); return nil }
					stop = func(c *config.Config) error { ClearTUNFirewallAtStop(c); return nil }
				}
				before := maps.Clone(h.sysctls)
				step := func(name string, fn func(*config.Config) error, c *config.Config, want map[string]string) {
					t.Helper()
					if err := fn(c); err != nil {
						t.Fatalf("%s: %v", name, err)
					}
					if want != nil && !maps.Equal(h.sysctls, want) {
						t.Errorf("%s: the conntrack settings are %v, want %v", name, h.sysctls, want)
					}
				}
				step("apply", apply, cfg, nil)
				step("stop with the switch off", stop, cfg, before)
				step("apply again", apply, cfg, nil)
				running := maps.Clone(h.sysctls)
				if maps.Equal(running, before) {
					t.Fatal("b4 changed no conntrack setting, so there is nothing to leave")
				}
				step("stop with the switch on", stop, skipSetupTurnedOn(cfg), running)
				step("clear-tables with the switch on", clearTablesNFQUEUE, skipSetupTurnedOn(cfg), before)
			})
		}
	}
}

func TestClearRulesWithSkipSetupOffStillSweepsOldRules(t *testing.T) {
	for name, clearFn := range map[string]func(*config.Config) error{"stop": ClearAppliedRules, "clear-tables": clearTablesNFQUEUE} {
		for _, backend := range []string{backendIPTables, backendIPTablesLegacy} {
			t.Run(name+"/"+backend, func(t *testing.T) {
				h := newGoldenHost(t)
				goldenIsolate(t, h)
				h.addManualRules(t)
				if err := clearFn(skipSetupStopConfig(backend)); err != nil {
					t.Fatalf("clear: %v", err)
				}
				for _, at := range [][2]string{{"mangle", "PREROUTING"}, {"mangle", "FORWARD"}, {"mangle", "OUTPUT"}, {"nat", "POSTROUTING"}} {
					if rules := goldenIptRules(h, backend, at[0], at[1]); len(rules) != 0 {
						t.Errorf("%s %s = %q, want the rules that look like those of an older b4 swept while b4 manages the firewall", at[0], at[1], rules)
					}
				}
			})
		}
	}
}

func TestAddRulesDoesNotRecordASkipSetupConfig(t *testing.T) {
	appliedResetGlobals(t)

	installed := config.NewConfig()
	rulesAppliedCfg = &installed

	skip := config.NewConfig()
	skip.System.Tables.SkipSetup = true
	if err := addRules(&skip); err != nil {
		t.Fatalf("addRules: %v", err)
	}
	if rulesAppliedCfg != &installed {
		t.Errorf("a skip_setup configuration installs nothing, yet it replaced the applied one, so the next refresh clears nothing and the installed rules stay")
	}
}

func TestMonitorChecksTheBackendTheRulesWereAppliedWith(t *testing.T) {
	appliedResetGlobals(t)

	m, _ := newLockTestMonitor(t)
	rulesAppliedBackend = ""
	if got := m.firewallBackend(); got != backendIPTables {
		t.Fatalf("with nothing applied the monitor keeps the backend it started with, got %s", got)
	}
	rulesAppliedBackend = backendNFTables
	if got := m.firewallBackend(); got != backendNFTables {
		t.Errorf("after a refresh moved b4's rules to nftables the monitor still checks %s, finds nothing there and rebuilds the rules on every check", got)
	}
}

func TestMonitorLeavesTheRebuildToTheRefreshWhileDiscoveryRuns(t *testing.T) {
	appliedResetGlobals(t)
	calls := recordRuleCalls(false)
	present := "-A B4_PREROUTING -p udp --sport 53 -j NFQUEUE -p tcp --dport 53 -j NFQUEUE -m mark 0x8000 -j B4\n-A B4 -m mark --mark 0x8000/0x88f98000 -j RETURN\n-A B4 -p tcp -m multiport --dports 443 -j NFQUEUE --queue-num 537 --queue-bypass\n-A B4 -p udp -m multiport --dports 443 -j NFQUEUE --queue-num 537 --queue-bypass"
	m, applied, published := appliedDuringDiscovery(t, present, nil)

	for i := 0; i < 3; i++ {
		m.ensureRules(false)
	}
	if len(calls.added) != 0 || len(calls.cleared) != 0 {
		t.Fatalf("the monitor rebuilt the firewall while the refresh for the new queue mark waits for a Discovery run: added %d, cleared %d", len(calls.added), len(calls.cleared))
	}

	activeSteering = nil
	m.ensureRules(false)
	if len(calls.added) != 1 || calls.added[0] != published {
		t.Fatalf("once Discovery ended the monitor must apply the new configuration, added %v", calls.added)
	}
	if len(calls.cleared) != 1 || calls.cleared[0] != applied {
		t.Errorf("the monitor applied the new queue mark over the old rules without clearing them, so the old CONNMARK rule stays for good")
	}
}

func TestMonitorRestoresTheAppliedRulesWhileDiscoveryRuns(t *testing.T) {
	appliedResetGlobals(t)
	calls := recordRuleCalls(false)
	m, applied, _ := appliedDuringDiscovery(t, "", errors.New("chain missing"))

	m.ensureRules(false)
	if len(calls.added) != 1 || calls.added[0] != applied {
		t.Fatalf("rules went missing during a Discovery run; the monitor must put back what is installed, the old queue mark, and leave the switch to the refresh after the run, added %v", calls.added)
	}
	if len(calls.cleared) != 0 {
		t.Errorf("the monitor cleared b4's rules in the middle of a Discovery run")
	}
}

func TestDiscoverySteeringComesBackAfterAFirewallRebuild(t *testing.T) {
	appliedResetGlobals(t)
	stubBinaryPresence(t, map[string]bool{backendIPTables: true, backendIP6Tables: false})
	calls := discoveryRecordRun(t, nil)

	cfg := config.NewConfig()
	cfg.System.Tables.Engine = backendIPTables
	if err := ApplyDiscoverySteeringRules(&cfg, 0x8001, 0x8002, 541, 1, nil, nil); err != nil {
		t.Fatalf("apply: %v", err)
	}

	*calls = nil
	rulesMu.Lock()
	reapplyDiscoverySteering()
	rulesMu.Unlock()
	for _, want := range []string{
		"iptables -w -t mangle -I OUTPUT 1 -j B4_DISCOVERY",
		"iptables -w -t mangle -I B4 1 -m mark --mark 0x8001/0xffffffff -j RETURN",
	} {
		if discoveryCallIndex(*calls, want) < 0 {
			t.Errorf("a firewall rebuild during a run took Discovery's rules with it and they were not put back; missing %q", want)
		}
	}

	ClearDiscoverySteeringRules(&cfg, 0x8001, 0x8002)
	*calls = nil
	rulesMu.Lock()
	reapplyDiscoverySteering()
	rulesMu.Unlock()
	if len(*calls) != 0 {
		t.Errorf("after the run ended a rebuild put Discovery's rules back: %v", *calls)
	}
}

func TestClearRulesUsesTheBackendTheRulesWereAppliedWith(t *testing.T) {
	appliedResetGlobals(t)
	stubBinaryPresence(t, map[string]bool{backendIPTables: true, backendIP6Tables: false})
	prevApplied, prevStale := dscpApplied.Load(), dscpStale.Load()
	dscpApplied.Store(nil)
	dscpStale.Store(nil)
	t.Cleanup(func() {
		dscpApplied.Store(prevApplied)
		dscpStale.Store(prevStale)
	})
	var calls []string
	run = func(args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		return "", errors.New("rule missing")
	}

	installed := appliedTestConfig(0x8000)
	installed.System.Tables.Engine = backendNFTables
	rulesAppliedCfg, rulesAppliedBackend = installed, backendIPTables
	_ = clearRules(installed)

	sawIptables := false
	for _, call := range calls {
		sawIptables = sawIptables || strings.HasPrefix(call, backendIPTables+" ")
	}
	if !sawIptables {
		t.Errorf("the rules were installed with iptables, but the clear detected the backend again and ran no iptables command: %v", calls)
	}
}

func TestDiscoverySteeringMovesWithTheFirewallBackend(t *testing.T) {
	appliedResetGlobals(t)
	stubBinaryPresence(t, map[string]bool{backendIPTables: true, backendIP6Tables: false, "nft": true})
	calls := discoveryRecordRun(t, nil)
	callsTo := func(prefix string) int {
		n := 0
		for _, c := range *calls {
			if strings.HasPrefix(c, prefix) {
				n++
			}
		}
		return n
	}

	cfg := config.NewConfig()
	rulesAppliedBackend = backendIPTables
	if err := ApplyDiscoverySteeringRules(&cfg, 0x8001, 0x8002, 541, 1, nil, nil); err != nil {
		t.Fatalf("apply: %v", err)
	}

	*calls = nil
	rulesAppliedBackend = backendNFTables
	rulesMu.Lock()
	reapplyDiscoverySteering()
	rulesMu.Unlock()
	if discoveryCallIndex(*calls, "iptables -w -t mangle -D OUTPUT -j B4_DISCOVERY") < 0 {
		t.Errorf("the firewall moved to nftables during a run, but the steering on iptables was left in place: %v", *calls)
	}
	if callsTo("nft ") == 0 {
		t.Errorf("the firewall moved to nftables during a run, but the steering was put back on iptables only, so Discovery's packets meet the main queue on nftables: %v", *calls)
	}

	*calls = nil
	ClearDiscoverySteeringRules(&cfg, 0x8001, 0x8002)
	if callsTo("iptables ") != 0 || callsTo("nft ") == 0 {
		t.Errorf("the end of the run must clear the steering where it was last put, on nftables: %v", *calls)
	}
}
