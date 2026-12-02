package sni

import (
	"net"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func sourceMatcher(t *testing.T, sets ...*config.SetConfig) *SuffixSet {
	t.Helper()
	cfg := config.NewConfig()
	cfg.Sets = sets
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	return NewSuffixSet(sets)
}

func TestSourceIPsCombineWithDevicesAndFallback(t *testing.T) {
	plain := nameSet("plain", "example.com")
	scoped := nameSet("scoped", "example.com")
	scoped.Targets.SourceIPs = []string{"192.0.2.0/24", "2001:db8::/64"}
	for _, exclude := range []bool{false, true} {
		scoped.Targets.SourceDevices = []string{priorityMAC}
		scoped.Targets.SourceDevicesExclude = exclude
		ss := sourceMatcher(t, plain, scoped)
		for _, c := range []struct {
			ip, mac string
			listed  bool
		}{
			{"192.0.2.1", priorityMAC, true}, {"192.0.2.1", otherMAC, false},
			{"2001:db8::1", priorityMAC, true}, {"192.0.2.1", "", false},
			{"198.51.100.1", priorityMAC, true}, {"", priorityMAC, true},
		} {
			want := "plain"
			if scoped.MatchesSourceIP(net.ParseIP(c.ip)) && c.listed != exclude {
				want = "scoped"
			}
			m, set := ss.MatchSNIWithSourceTLS("example.com", c.mac, 0x0304, 4, SourceIPFilter(net.ParseIP(c.ip)))
			wantSet(t, c.ip+"/"+c.mac, m, set, want)
		}
	}
}

func TestSourceIPPriorityUsesExistingOrderAndDestinationRules(t *testing.T) {
	plain := nameSet("plain", "example.com")
	wide := nameSet("wide", "example.com")
	wide.Targets.SourceIPs = []string{"192.0.0.0/16"}
	narrow := nameSet("narrow", "example.com")
	narrow.Targets.SourceIPs = []string{"192.0.2.0/24"}
	device := onDevices(nameSet("device", "example.com"), priorityMAC)
	keep := SourceIPFilter(net.ParseIP("192.0.2.1"))
	for _, c := range []struct {
		sets []*config.SetConfig
		want string
	}{
		{[]*config.SetConfig{plain, wide, narrow}, "wide"},
		{[]*config.SetConfig{plain, narrow, wide}, "narrow"},
		{[]*config.SetConfig{plain, device, wide}, "device"},
		{[]*config.SetConfig{plain, wide, device}, "wide"},
	} {
		ss := sourceMatcher(t, c.sets...)
		m, set := ss.MatchSNIWithSourceTLS("example.com", priorityMAC, 0x0304, 4, keep)
		wantSet(t, c.want, m, set, c.want)
	}
	addr := addressSet("addr", true, "203.0.113.0/24")
	ss := sourceMatcher(t, addr, wide)
	if ss.AddressHolds(addr, 24, wide, "") {
		t.Fatal("general IP priority beat source-scoped name")
	}
	addr.Targets.SourceIPs = []string{"192.0.2.0/24"}
	ss = sourceMatcher(t, addr, wide)
	if !ss.AddressHolds(addr, 24, wide, "") {
		t.Fatal("equally source-scoped priority lost list order")
	}
	plain.Targets.IpsToMatch = []string{"203.0.113.7/32"}
	wide.Targets.IpsToMatch = []string{"203.0.0.0/16"}
	ss = sourceMatcher(t, plain, wide)
	m, set, prefix := ss.MatchIPWithSourceDetail(net.ParseIP("203.0.113.7"), "", keep)
	wantSet(t, "scoped address tier", m, set, "wide")
	if prefix != 16 {
		t.Fatalf("prefix %d", prefix)
	}
}

func TestSourceIPFilterSurvivesVersionFallbackAndLearnedCache(t *testing.T) {
	scoped := nameSet("scoped", "example.com")
	scoped.Targets.SourceIPs = []string{"192.0.2.0/24"}
	scoped.Targets.TLSVersion = "1.2"
	plain := nameSet("plain", "example.com")
	ss := sourceMatcher(t, plain, scoped)
	inside, outside := SourceIPFilter(net.ParseIP("192.0.2.1")), SourceIPFilter(net.ParseIP("198.51.100.1"))
	ss.LearnIPToDomain(net.ParseIP("203.0.113.7"), "example.com", scoped)
	m, set, _ := ss.MatchLearnedIPWithSource(net.ParseIP("203.0.113.7"), "", outside)
	wantSet(t, "learned match outside", m, set, "plain")
	m, set, _ = ss.MatchLearnedIPWithSource(net.ParseIP("203.0.113.7"), "", inside)
	wantSet(t, "learned match inside", m, set, "scoped")
	ss.LearnIPToDomain(net.ParseIP("203.0.113.8"), "example.com", plain)
	m, set, _ = ss.MatchLearnedIPWithSource(net.ParseIP("203.0.113.8"), "", inside)
	wantSet(t, "general learned match is reranked inside", m, set, "scoped")
	m, set, _ = ss.MatchLearnedIPWithSource(net.ParseIP("203.0.113.8"), "", outside)
	wantSet(t, "reranking does not leak to the next client", m, set, "plain")
	ss = sourceMatcher(t, scoped)
	m, set = ss.MatchSNIWithSourceTLS("example.com", "", 0x0304, 6, outside)
	wantSet(t, "version fallback still rejects source", m, set, "")
}

func TestSourceIPPortSelectorsPreserveListOrder(t *testing.T) {
	plain, scoped := idSet("plain"), idSet("scoped")
	scoped.Targets.SourceIPs = []string{"192.0.2.0/24"}
	for _, set := range []*config.SetConfig{plain, scoped} {
		set.TCP.DPortFilter = "443"
		set.UDP.DPortFilter = "51820"
	}
	for _, sets := range [][]*config.SetConfig{{plain, scoped}, {scoped, plain}} {
		ss := sourceMatcher(t, sets...)
		for _, ip := range []string{"192.0.2.1", "198.51.100.1"} {
			want := "plain"
			if sets[0] == scoped && ip == "192.0.2.1" {
				want = "scoped"
			}
			keep := SourceIPFilter(net.ParseIP(ip))
			m, set := ss.MatchTCPPort(443, "", keep)
			wantSet(t, "TCP "+ip, m, set, want)
			m, set = ss.MatchUDPPort(51820, "", keep)
			wantSet(t, "UDP "+ip, m, set, want)
		}
	}
}
