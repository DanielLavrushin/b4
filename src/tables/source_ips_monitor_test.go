package tables

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func sourceIPListingStates(t *testing.T) (*config.Config, map[string]routeState) {
	t.Helper()
	cfg := familyTestConfig(true, true)
	for _, id := range []string{"vlans", "hosts"} {
		set := familyTestSet()
		set.Id, set.Name = id, id
		set.Targets.SourceIPs = map[string][]string{
			"vlans": {"10.10.0.0/24", "10.20.0.0/24", "2001:db8:10::/64"},
			"hosts": {"192.0.2.7"},
		}[id]
		cfg.Sets = append(cfg.Sets, set)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	states := make(map[string]routeState)
	for _, set := range cfg.Sets {
		st := buildRouteState(cfg, set)
		st.set = set
		states[set.Id] = st
	}
	return cfg, states
}

func sourceIPListing(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "source_ips", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func withoutListedRule(chains map[string]iptChainInfo, chain string, drop func(fields []string) bool) map[string]iptChainInfo {
	out := make(map[string]iptChainInfo, len(chains))
	for name, info := range chains {
		if name == chain {
			info.rules = slices.DeleteFunc(slices.Clone(info.rules), func(line string) bool { return drop(strings.Fields(line)) })
		}
		out[name] = info
	}
	return out
}

func TestTheRulesMonitorRecognisesSourceIPGuardsInRealListings(t *testing.T) {
	cfg, states := sourceIPListingStates(t)
	nft := sourceIPListing(t, "nft-terse.txt")
	listed := func() map[string]map[string]bool { return routeNftChainRules(nft) }
	for id, st := range states {
		if !routeNftSourceGuardsPresent(cfg, st, listed) {
			t.Errorf("nftables: the monitor misses the source guards of %s in the listing nft prints", id)
		}
	}
	for _, c := range []struct {
		set, chain, rule string
	}{
		{"vlans", states["vlans"].chainOut, "ip saddr != @b4r_vlans_aa5_s4 return"},
		{"vlans", states["vlans"].chainPre, "ip6 saddr != @b4r_vlans_aa5_s6 return"},
		{"hosts", states["hosts"].chainPre, "meta nfproto ipv6 return"},
	} {
		stripped := func() map[string]map[string]bool {
			rules := routeNftChainRules(nft)
			delete(rules[c.chain], c.rule)
			return rules
		}
		if routeNftSourceGuardsPresent(cfg, states[c.set], stripped) {
			t.Errorf("nftables: the monitor accepts %s without %q", c.chain, c.rule)
		}
	}

	v4 := parseIptDump(sourceIPListing(t, "iptables-nft-mangle.txt"))
	v6 := parseIptDump(sourceIPListing(t, "ip6tables-nft-mangle.txt"))
	for id, st := range states {
		if !routeIptSourceGuardsPresent(cfg, st, "mangle", false, v4) {
			t.Errorf("iptables-nft: the monitor misses the IPv4 source guards of %s", id)
		}
		if !routeIptSourceGuardsPresent(cfg, st, "mangle", true, v6) {
			t.Errorf("ip6tables-nft: the monitor misses the IPv6 source guards of %s", id)
		}
	}
	matchSet := func(fields []string) bool { return slices.Contains(fields, "match-set") }
	if routeIptSourceGuardsPresent(cfg, states["vlans"], "mangle", false, withoutListedRule(v4, states["vlans"].chainOut, matchSet)) {
		t.Error("iptables-nft: the monitor accepts an out chain without its IPv4 source guard")
	}
	unconditional := func(fields []string) bool { return len(fields) == 9 && fields[2] == "RETURN" }
	if routeIptSourceGuardsPresent(cfg, states["hosts"], "mangle", true, withoutListedRule(v6, states["hosts"].chainPre, unconditional)) {
		t.Error("ip6tables-nft: the monitor takes a mark bypass for the unconditional return of a family with no allowed address")
	}

	legacy := parseIptDump("Chain b4r_hosts_14f2_pre (1 references)\n" +
		"    pkts      bytes target     prot opt in     out     source               destination         \n" +
		"       0        0 RETURN     all      *      *       ::/0                 ::/0                 mark match 0x8000/0x8000\n" +
		"       0        0 RETURN     all      *      *       ::/0                 ::/0                \n" +
		"\nChain b4r_hosts_14f2_out (1 references)\n" +
		"       0        0 RETURN     all      *      *       ::/0                 ::/0                \n" +
		"\nChain b4r_vlans_aa5_pre (1 references)\n" +
		"       0        0 RETURN     all      *      *       ::/0                 ::/0                 ! match-set b4r_vlans_aa5_s6 src \n" +
		"\nChain b4r_vlans_aa5_out (1 references)\n" +
		"       0        0 RETURN     all      *      *       ::/0                 ::/0                 ! match-set b4r_vlans_aa5_s6 src \n")
	for id, st := range states {
		if !routeIptSourceGuardsPresent(cfg, st, "mangle", true, legacy) {
			t.Errorf("ip6tables-legacy: the monitor misses the IPv6 source guards of %s in the layout without an opt column", id)
		}
	}

	numeric := parseIptDump("Chain b4r_hosts_14f2_pre (1 references)\n" +
		"       0        0 RETURN     0    --  *      *       ::/0                 ::/0                \n" +
		"\nChain b4r_hosts_14f2_out (1 references)\n" +
		"       0        0 RETURN     0    --  *      *       ::/0                 ::/0                \n")
	if !routeIptSourceGuardsPresent(cfg, states["hosts"], "mangle", true, numeric) {
		t.Error("ip6tables: the monitor misses the unconditional return when the protocol column prints 0")
	}
}

func TestTheRulesMonitorReadsNoRuleListingWithoutASourceIPSet(t *testing.T) {
	cfg := familyTestConfig(true, true)
	set := familyTestSet()
	cfg.Sets = []*config.SetConfig{set}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	st := buildRouteState(cfg, set)
	st.set = set
	parsed := false
	if !routeNftSourceGuardsPresent(cfg, st, func() map[string]map[string]bool { parsed = true; return nil }) {
		t.Fatal("a set without source IP addresses failed the source guard check")
	}
	if parsed {
		t.Error("the monitor parsed the rules of every chain for a set without source IP addresses")
	}
}
