package sni

import (
	"fmt"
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

func TestALookupWithoutAClientPassesOverSourceIPSetsAndKeepsDeviceSets(t *testing.T) {
	host, dst, private, learned := "www.example.com", net.ParseIP("203.0.113.7"), net.ParseIP("10.9.0.5"), net.ParseIP("203.0.113.99")
	listed := func(id string) *config.SetConfig {
		s := nameSet(id, "example.com")
		s.Targets.IpsToMatch = []string{"203.0.113.0/24"}
		return s
	}
	ports := func(id string) *config.SetConfig {
		s := idSet(id)
		s.TCP.DPortFilter, s.UDP.DPortFilter = "443", "51820"
		return s
	}
	stun := func(id string) *config.SetConfig {
		s := idSet(id)
		s.UDP.DPortFilter, s.UDP.FilterL7 = "3478", []string{config.UDPL7STUN}
		return s
	}
	privateOnScoped := func(id string) *config.SetConfig {
		s := idSet(id)
		if id == "scoped" {
			s.Targets.IpsToMatch = []string{"10.9.0.0/24"}
		}
		return s
	}
	lookups := []struct {
		name   string
		shape  func(string) *config.SetConfig
		want   string
		raw    bool
		lookup func(ss *SuffixSet, scoped *config.SetConfig) (bool, *config.SetConfig)
	}{
		{"MatchSNI", listed, "plain", true, func(ss *SuffixSet, _ *config.SetConfig) (bool, *config.SetConfig) {
			return ss.MatchSNI(host)
		}},
		{"MatchIP", listed, "plain", true, func(ss *SuffixSet, _ *config.SetConfig) (bool, *config.SetConfig) {
			return ss.MatchIP(dst)
		}},
		{"MatchSNIWithSource", listed, "plain", false, func(ss *SuffixSet, _ *config.SetConfig) (bool, *config.SetConfig) {
			return ss.MatchSNIWithSource(host, "")
		}},
		{"MatchSNIWithSourceTLS", listed, "plain", false, func(ss *SuffixSet, _ *config.SetConfig) (bool, *config.SetConfig) {
			return ss.MatchSNIWithSourceTLS(host, "", 0x0304, 4)
		}},
		{"MatchSNIForUnknownDevice", listed, "plain", false, func(ss *SuffixSet, _ *config.SetConfig) (bool, *config.SetConfig) {
			return ss.MatchSNIForUnknownDevice(host)
		}},
		{"MatchIPWithSource", listed, "plain", false, func(ss *SuffixSet, _ *config.SetConfig) (bool, *config.SetConfig) {
			return ss.MatchIPWithSource(dst, "")
		}},
		{"MatchIPWithSourceDetail", listed, "plain", false, func(ss *SuffixSet, _ *config.SetConfig) (bool, *config.SetConfig) {
			m, set, _ := ss.MatchIPWithSourceDetail(dst, "")
			return m, set
		}},
		{"MatchLearnedIPWithSource", listed, "plain", false, func(ss *SuffixSet, scoped *config.SetConfig) (bool, *config.SetConfig) {
			ss.LearnIPToDomain(learned, "example.com", scoped)
			m, set, _ := ss.MatchLearnedIPWithSource(learned, "")
			return m, set
		}},
		{"SetMatchesSource", listed, "", false, func(_ *SuffixSet, scoped *config.SetConfig) (bool, *config.SetConfig) {
			return SetMatchesSource(scoped, ""), scoped
		}},
		{"MatchTCPPort", ports, "plain", false, func(ss *SuffixSet, _ *config.SetConfig) (bool, *config.SetConfig) {
			return ss.MatchTCPPort(443, "")
		}},
		{"MatchUDPPort", ports, "plain", false, func(ss *SuffixSet, _ *config.SetConfig) (bool, *config.SetConfig) {
			return ss.MatchUDPPort(51820, "")
		}},
		{"MatchUDPL7", stun, "plain", false, func(ss *SuffixSet, _ *config.SetConfig) (bool, *config.SetConfig) {
			return ss.MatchUDPL7(3478, "", config.UDPL7STUN, 4)
		}},
		{"UDPL7Owner", stun, "", false, func(ss *SuffixSet, scoped *config.SetConfig) (bool, *config.SetConfig) {
			owner := ss.UDPL7Owner(scoped.Id, 3478, "", 4)
			return owner != nil, owner
		}},
		{"ListsPrivateTCPTarget", privateOnScoped, "", false, func(ss *SuffixSet, scoped *config.SetConfig) (bool, *config.SetConfig) {
			return ss.ListsPrivateTCPTarget(private, "", 443), scoped
		}},
	}
	scopes := []struct {
		name  string
		scope func(*config.SetConfig)
	}{
		{"source IPs", func(s *config.SetConfig) { s.Targets.SourceIPs = []string{"192.0.2.0/24"} }},
		{"source devices", func(s *config.SetConfig) { s.Targets.SourceDevices = []string{priorityMAC} }},
	}
	for _, sc := range scopes {
		for _, l := range lookups {
			for _, scopedFirst := range []bool{true, false} {
				plain, scoped := l.shape("plain"), l.shape("scoped")
				sc.scope(scoped)
				sets := []*config.SetConfig{plain, scoped}
				if scopedFirst {
					sets = []*config.SetConfig{scoped, plain}
				}
				want := l.want
				if l.raw && sc.name == "source devices" {
					want = sets[0].Id
				}
				matched, set := l.lookup(sourceMatcher(t, sets...), scoped)
				wantSet(t, fmt.Sprintf("%s with a set limited to %s, scoped set first=%t", l.name, sc.name, scopedFirst), matched, set, want)
			}
		}
	}
}

func TestTheClientFilterKeepsAPrivateTargetForClientsInsideASourceIPSet(t *testing.T) {
	scoped := idSet("scoped")
	scoped.Targets.IpsToMatch = []string{"10.9.0.0/24"}
	scoped.Targets.SourceIPs = []string{"192.0.2.0/24"}
	ss := sourceMatcher(t, scoped)
	private := net.ParseIP("10.9.0.5")
	if !ss.ListsPrivateTCPTarget(private, "", 443, ss.ClientIPFilter(net.ParseIP("192.0.2.7"))) {
		t.Error("a client inside the source IP set lost the private target its set lists")
	}
	if ss.ListsPrivateTCPTarget(private, "", 443, ss.ClientIPFilter(net.ParseIP("198.51.100.7"))) {
		t.Error("a client outside the source IP set was given the set's private target")
	}
	if sourceMatcher(t, idSet("plain")).ClientIPFilter(net.ParseIP("192.0.2.7")) != nil {
		t.Error("a matcher without source IP sets needs no client filter")
	}
}

func TestMatchSNIWithoutAClientFallsBackPastSourceIPSetsToTheParentDomainAndRegexes(t *testing.T) {
	scoped := nameSet("scoped", "www.example.com")
	scoped.Targets.SourceIPs = []string{"192.0.2.0/24"}
	parent := nameSet("parent", "example.com")
	pattern := nameSet("pattern", "regexp:^cdn[0-9]+\\.example\\.net$")
	scopedPattern := nameSet("scopedPattern", "regexp:^cdn[0-9]+\\.example\\.net$")
	scopedPattern.Targets.SourceIPs = []string{"192.0.2.0/24"}
	ss := sourceMatcher(t, scoped, parent, scopedPattern, pattern)
	m, set := ss.MatchSNI("www.example.com")
	wantSet(t, "a name listed only by a source IP set", m, set, "parent")
	m, set = ss.MatchSNI("cdn7.example.net")
	wantSet(t, "a regex listed first by a source IP set", m, set, "pattern")
	ss = sourceMatcher(t, scoped)
	m, set = ss.MatchSNI("www.example.com")
	wantSet(t, "a name only a source IP set lists", m, set, "")
}

func TestLearnedAddressesOfANameOnlyASourceIPSetListsSurviveAConfigApply(t *testing.T) {
	scoped := nameSet("scoped", "example.com")
	scoped.Targets.SourceIPs = []string{"192.0.2.0/24"}
	old := sourceMatcher(t, scoped)
	learned := net.ParseIP("203.0.113.99")
	old.LearnIPToDomain(learned, "example.com", scoped)
	fresh := sourceMatcher(t, scoped)
	fresh.TransferLearnedIPs(old)
	m, set, _ := fresh.MatchLearnedIPWithSource(learned, "", SourceIPFilter(net.ParseIP("192.0.2.1")))
	wantSet(t, "a client inside the source IP set after the apply", m, set, "scoped")
	m, set, domain := fresh.MatchLearnedIP(learned)
	wantSet(t, "the learned entry keeps naming the set that learned it", m, set, "scoped")
	if domain != "example.com" {
		t.Fatalf("learned domain %q", domain)
	}
}
