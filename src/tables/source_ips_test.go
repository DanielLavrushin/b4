package tables

import (
	"net/netip"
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
	for _, backend := range []routeBackend{&routeIptBackend{}, &routeIptBackend{legacy: true}, &routeNftBackend{}} {
		rules := captureRules(t, func() {
			if err := routeSourceIPGuard(backend, cfg, set, "source_pre", "mangle"); err != nil {
				t.Fatal(err)
			}
		})
		for _, c := range []struct {
			ip      string
			blocked bool
		}{{"192.0.2.1", false}, {"192.0.3.1", true}, {"2001:db8::1", false}, {"2001:db9::1", true}} {
			addr := netip.MustParseAddr(c.ip)
			blocked := false
			for _, rule := range rules {
				for _, arg := range rule {
					if prefix, err := netip.ParsePrefix(arg); err == nil {
						blocked = blocked || prefix.Contains(addr)
					}
				}
				if !strings.Contains(strings.Join(rule, " "), "return") && !strings.Contains(strings.Join(rule, " "), "RETURN") {
					t.Fatalf("guard is not a return: %v", rule)
				}
			}
			if blocked != c.blocked {
				t.Errorf("%s %s: blocked %v", backend.name(), c.ip, blocked)
			}
		}
	}
	before := buildRouteState(cfg, set)
	set.Targets.SourceIPs = []string{"198.51.100.0/24"}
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

func TestSourceIPGuardListingsPreserveIPv6MappedPrefixes(t *testing.T) {
	prefix := netip.MustParsePrefix("::ffff:0:0/96")
	nft := routeNftSourceGuards("chain source_pre {\nip6 saddr ::ffff:0.0.0.0/96 return\n}")
	ipt := routeIptSourceGuards(parseIptDump("Chain source_pre (1 references)\n0 0 RETURN all * * ::ffff:0.0.0.0/96 ::/0\n"))
	if !nft["source_pre"][prefix] || !ipt["source_pre"][prefix] {
		t.Fatal("an emitted IPv6 guard was interpreted as an IPv4 rule")
	}
	conditional := routeIptSourceGuards(parseIptDump("Chain source_pre (1 references)\n0 0 RETURN all -- * * 0.0.0.0/0 0.0.0.0/0 mark match 0x8000/0x8000\n"))
	if conditional["source_pre"][netip.MustParsePrefix("0.0.0.0/0")] {
		t.Fatal("a mark bypass was mistaken for a source guard")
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
