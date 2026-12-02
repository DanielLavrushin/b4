package tables

import (
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func sourceRuleConfig(t *testing.T) (*config.Config, *config.SetConfig) {
	t.Helper()
	cfg := config.NewConfig()
	cfg.Queue.IPv6Enabled = true
	set := config.NewSetConfig()
	set.Id, set.Name = "source", "Source"
	set.Targets.SourceIPs = []string{"192.0.2.0/24", "2001:db8::/64"}
	set.Routing.Enabled, set.Routing.EgressInterface = true, "eth9"
	cfg.Sets = []*config.SetConfig{&set}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	return &cfg, &set
}

func TestSourceIPRoutingGuardsBothBackendsAndFamilies(t *testing.T) {
	cfg, set := sourceRuleConfig(t)
	stubBinaries(t, backendIPTables, backendIP6Tables, backendIPTablesLegacy, backendIP6TablesLegacy)
	s4, s6 := routeBuildSourceSetNames(set.Id)
	for _, backend := range []routeBackend{&routeIptBackend{}, &routeIptBackend{legacy: true}, &routeNftBackend{}} {
		rules := captureRules(t, func() {
			if err := routeSourceIPGuard(backend, cfg, set, "source_pre", "mangle"); err != nil {
				t.Fatal(err)
			}
		})
		want := []string{
			"nft add rule inet " + routeNftTable + " source_pre ip saddr != @" + s4 + " return",
			"nft add rule inet " + routeNftTable + " source_pre ip6 saddr != @" + s6 + " return",
		}
		if backend.name() != backendNFTables {
			legacy := isLegacyIptBackend(backend)
			want = []string{
				iptCmdFor(false, legacy) + " -w -t mangle -A source_pre -m set ! --match-set " + s4 + " src -j RETURN",
				iptCmdFor(true, legacy) + " -w -t mangle -A source_pre -m set ! --match-set " + s6 + " src -j RETURN",
			}
		}
		var got []string
		for _, rule := range rules {
			got = append(got, strings.Join(rule, " "))
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s emitted\n  %s\nwant\n  %s", backend.name(), strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		}
	}
	before := buildRouteState(cfg, set)
	set.Targets.SourceIPs = []string{"198.51.100.0/24"}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	after := buildRouteState(cfg, set)
	if routeStateSameConfig(before, after) {
		t.Fatal("source change skipped routing rebuild")
	}
}

func TestSourceIPRoutingGuardFailureAndEmptySelector(t *testing.T) {
	cfg, set := sourceRuleConfig(t)
	original := runLogged
	runLogged = func(string, ...string) bool { return false }
	t.Cleanup(func() { runLogged = original })
	if err := routeSourceIPGuard(&routeNftBackend{}, cfg, set, "source_pre", "mangle"); err == nil {
		t.Fatal("source guard failure ignored")
	}
	set.Targets.SourceIPs = nil
	if err := routeSourceIPGuard(&routeNftBackend{}, cfg, set, "source_pre", "mangle"); err != nil {
		t.Fatal(err)
	}
}

func TestSourceIPMSSRulesKeepMACAndSubnetTogether(t *testing.T) {
	cfg, set := sourceRuleConfig(t)
	set.MSSClamp.Enabled = true
	set.MSSClamp.Size = 88
	set.Targets.SourceDevices = []string{"AA:BB:CC:DD:EE:FF"}
	entries := cfg.CollectSetMSSClamps()
	manager := &IPTablesManager{}
	rules := manager.setMSSRules("iptables", "PREROUTING", entries[0], "destinations", false)
	if len(rules) != 1 {
		t.Fatalf("MSS rule count %d", len(rules))
	}
	spec := strings.Join(rules[0].Spec, " ")
	for _, want := range []string{"-s 192.0.2.0/24", "--mac-source AA:BB:CC:DD:EE:FF", "--match-set destinations dst"} {
		if !strings.Contains(spec, want) {
			t.Fatalf("missing %s in %s", want, spec)
		}
	}
}
