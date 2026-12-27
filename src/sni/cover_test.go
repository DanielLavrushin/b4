package sni

import (
	"fmt"
	"math/rand"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

var coverGeoSite = map[string][]string{
	"meta":      {"facebook.com", "fbcdn.net", "regexp:^ig-[a-z]+\\.example$"},
	"instagram": {"instagram.com", "cdninstagram.com"},
	"social":    {"facebook.com", "instagram.com", "cdninstagram.com"},
	"youtube":   {"youtube.com", "ytimg.com"},
}

var coverGeoIP = map[string][]string{
	"facebook": {"157.240.0.0/16", "2a03:2880::/32"},
	"meta-net": {"157.240.0.0/16", "2a03:2880::/32", "31.13.24.0/21"},
	"google":   {"142.250.0.0/15"},
}

var coverASN = map[string][]string{
	"32934": {"31.13.24.0/21"},
	"15169": {"8.8.8.0/24"},
}

type coverTargets struct {
	geosite []string
	geoip   []string
	asns    []string
	domains []string
	ips     []string
}

func coverSet(id string, t coverTargets) *config.SetConfig {
	set := &config.SetConfig{Id: id, Name: id, Enabled: true}
	set.Targets.GeoSiteCategories = t.geosite
	set.Targets.GeoIpCategories = t.geoip
	set.Targets.ASNs = t.asns
	set.Targets.SNIDomains = t.domains
	set.Targets.IPs = t.ips
	for _, category := range t.geosite {
		set.Targets.DomainsToMatch = append(set.Targets.DomainsToMatch, coverGeoSite[categoryKey(category)]...)
	}
	set.Targets.DomainsToMatch = append(set.Targets.DomainsToMatch, t.domains...)
	for _, category := range t.geoip {
		set.Targets.IpsToMatch = append(set.Targets.IpsToMatch, coverGeoIP[categoryKey(category)]...)
	}
	for _, asn := range t.asns {
		set.Targets.IpsToMatch = append(set.Targets.IpsToMatch, coverASN[asnKey(asn)]...)
	}
	set.Targets.IpsToMatch = append(set.Targets.IpsToMatch, t.ips...)
	return set
}

var defaultPorts = CapturedPorts(&config.Config{})

func expectCover(t *testing.T, got Cover, geosite, geoip, asns []string, idle bool) {
	t.Helper()
	if !slices.Equal(got.GeoSite, geosite) || !slices.Equal(got.GeoIP, geoip) || !slices.Equal(got.ASNs, asns) || got.Idle != idle {
		t.Errorf("cover = %+v, want geosite %v geoip %v asns %v idle %v", got, geosite, geoip, asns, idle)
	}
}

func TestCoverNamesTheCategoriesAnEarlierSetTakes(t *testing.T) {
	owner := coverSet("community", coverTargets{geosite: []string{"meta", "instagram"}, geoip: []string{"facebook"}, asns: []string{"AS32934"}})
	coverage := CoverageOf(owner, defaultPorts)

	same := coverSet("local", coverTargets{geosite: []string{"Meta", " instagram "}, geoip: []string{"FACEBOOK"}, asns: []string{"32934"}})
	expectCover(t, coverage.Of(same), []string{"Meta", "instagram"}, []string{"FACEBOOK"}, []string{"32934"}, true)

	wider := coverSet("wider", coverTargets{geosite: []string{"meta", "youtube"}, geoip: []string{"facebook", "google"}, asns: []string{"32934", "15169"}})
	expectCover(t, coverage.Of(wider), []string{"meta"}, []string{"facebook"}, []string{"32934"}, false)

	other := coverSet("other", coverTargets{geosite: []string{"youtube"}})
	if got := coverage.Of(other); !got.Empty() {
		t.Errorf("a set that shares nothing with the owner must report nothing, got %+v", got)
	}
}

func TestCoverAgreesWithTheMatcher(t *testing.T) {
	owner := coverSet("community", coverTargets{geosite: []string{"meta", "instagram"}, geoip: []string{"facebook"}})
	local := coverSet("local", coverTargets{geosite: []string{"meta", "instagram"}, geoip: []string{"facebook"}})
	if !CoverageOf(owner, defaultPorts).Of(local).Idle {
		t.Fatalf("the later set lists nothing of its own, so it must read as idle")
	}

	matcher := NewSuffixSet([]*config.SetConfig{owner, local})
	for _, host := range []string{"instagram.com", "static.cdninstagram.com", "facebook.com", "ig-feed.example"} {
		if matched, set := matcher.MatchSNIWithSource(host, "aa:bb:cc:00:00:01"); !matched || set.Id != owner.Id {
			t.Errorf("%s must match the earlier set, got %v", host, set)
		}
	}
	for _, addr := range []string{"157.240.1.1", "2a03:2880::1"} {
		if matched, set := matcher.MatchIPWithSource(net.ParseIP(addr), "aa:bb:cc:00:00:01"); !matched || set.Id != owner.Id {
			t.Errorf("%s must match the earlier set, got %v", addr, set)
		}
	}
}

func TestCoverCountsManualEntriesTheOwnerExpandsTo(t *testing.T) {
	owner := coverSet("community", coverTargets{geosite: []string{"instagram"}, geoip: []string{"facebook"}})
	coverage := CoverageOf(owner, defaultPorts)

	listed := coverSet("listed", coverTargets{domains: []string{"Instagram.com.", "cdninstagram.com"}, ips: []string{"157.240.0.0/16"}})
	expectCover(t, coverage.Of(listed), nil, nil, nil, true)

	narrower := coverSet("narrower", coverTargets{domains: []string{"api.instagram.com"}})
	expectCover(t, coverage.Of(narrower), nil, nil, nil, false)

	subnet := coverSet("subnet", coverTargets{ips: []string{"157.240.1.0/24"}})
	expectCover(t, coverage.Of(subnet), nil, nil, nil, false)

	matcher := NewSuffixSet([]*config.SetConfig{owner, listed, narrower, subnet})
	if _, set := matcher.MatchSNIWithSource("instagram.com", ""); set == nil || set.Id != owner.Id {
		t.Errorf("an exact name the owner expands to must match the owner, got %v", set)
	}
	if _, set := matcher.MatchSNIWithSource("api.instagram.com", ""); set == nil || set.Id != narrower.Id {
		t.Errorf("a more specific name must stay with the set that lists it, got %v", set)
	}
	if _, set := matcher.MatchIPWithSource(net.ParseIP("157.240.1.9"), ""); set == nil || set.Id != subnet.Id {
		t.Errorf("a more specific network must stay with the set that lists it, got %v", set)
	}
}

func TestCoverReadsIdlenessFromExpandedTargets(t *testing.T) {
	owner := coverSet("community", coverTargets{geosite: []string{"social"}, geoip: []string{"meta-net"}})
	coverage := CoverageOf(owner, defaultPorts)

	inside := coverSet("inside", coverTargets{geosite: []string{"social", "instagram"}, geoip: []string{"meta-net", "facebook"}})
	expectCover(t, coverage.Of(inside), []string{"social"}, []string{"meta-net"}, nil, true)

	partly := coverSet("partly", coverTargets{geosite: []string{"social", "meta"}})
	expectCover(t, coverage.Of(partly), []string{"social"}, nil, nil, false)

	pending := coverSet("pending", coverTargets{geosite: []string{"social"}, asns: []string{"13335"}})
	if len(pending.Targets.IpsToMatch) != 0 {
		t.Fatalf("the fixture must leave AS13335 without prefixes, got %v", pending.Targets.IpsToMatch)
	}
	expectCover(t, coverage.Of(pending), []string{"social"}, nil, nil, false)

	absent := coverSet("absent", coverTargets{geosite: []string{"social", "no-such-category"}})
	expectCover(t, coverage.Of(absent), []string{"social"}, nil, nil, true)

	matcher := NewSuffixSet([]*config.SetConfig{owner, inside, partly})
	for _, host := range inside.Targets.DomainsToMatch {
		if _, set := matcher.MatchSNIWithSource(host, ""); set == nil || set.Id != owner.Id {
			t.Errorf("%s: a category whose entries all sit in the owner's must match the owner, got %v", host, set)
		}
	}
	for _, addr := range []string{"157.240.1.1", "2a03:2880::1"} {
		if _, set := matcher.MatchIPWithSource(net.ParseIP(addr), ""); set == nil || set.Id != owner.Id {
			t.Errorf("%s: must match the owner, got %v", addr, set)
		}
	}
	if _, set := matcher.MatchSNIWithSource("static.fbcdn.net", ""); set == nil || set.Id != partly.Id {
		t.Errorf("a name outside the owner's categories must stay with the set that lists it, got %v", set)
	}
}

func TestCoverCountsANetworkTiledBySmallerPrefixes(t *testing.T) {
	owner := coverSet("community", coverTargets{ips: []string{
		"203.0.113.0/25", "203.0.113.128/26", "203.0.113.192/27", "203.0.113.224/27", "203.0.113.200/30",
		"198.51.100.0/25", "198.51.100.128/26", "198.51.100.192/27", "198.51.100.224/28",
		"2001:db8::/33", "2001:db8:8000::/33",
		"10.0.0.0/8",
		"192.0.2.0/25",
	}})
	coverage := CoverageOf(owner, defaultPorts)

	tiled := coverSet("tiled", coverTargets{ips: []string{"203.0.113.0/24", "2001:db8::/32", "203.0.113.128/25"}})
	expectCover(t, coverage.Of(tiled), nil, nil, nil, true)

	holed := coverSet("holed", coverTargets{ips: []string{"198.51.100.0/24"}})
	narrower := coverSet("narrower", coverTargets{ips: []string{"10.1.0.0/16"}})
	single := coverSet("single", coverTargets{ips: []string{"192.0.2.7"}})
	for _, set := range []*config.SetConfig{holed, narrower, single} {
		if got := coverage.Of(set); !got.Empty() {
			t.Errorf("%s: keeps addresses of its own, so it must report nothing, got %+v", set.Name, got)
		}
	}
	if got := CoverageOf(nil, defaultPorts).Of(tiled); !got.Empty() {
		t.Errorf("without an owner nothing is taken, got %+v", got)
	}

	matcher := NewSuffixSet([]*config.SetConfig{owner, tiled, holed, narrower, single})
	owned := func(addr string) string {
		_, set := matcher.MatchIPWithSource(net.ParseIP(addr), "")
		if set == nil {
			return ""
		}
		return set.Id
	}
	for _, addr := range []string{"203.0.113.0", "203.0.113.127", "203.0.113.130", "203.0.113.201", "203.0.113.255", "2001:db8::1", "2001:db8:ffff::1"} {
		if got := owned(addr); got != owner.Id {
			t.Errorf("%s lies in a smaller prefix of the owner, so it must match the owner, got %q", addr, got)
		}
	}
	for addr, want := range map[string]string{
		"198.51.100.1":   owner.Id,
		"198.51.100.250": holed.Id,
		"10.1.2.3":       narrower.Id,
		"192.0.2.7":      single.Id,
	} {
		if got := owned(addr); got != want {
			t.Errorf("%s must match %q, got %q", addr, want, got)
		}
	}
}

func TestCoverAgreesWithTheMatcherOnRandomPrefixes(t *testing.T) {
	random := rand.New(rand.NewSource(564))
	prefix := func() (string, uint32, int) {
		ones := 24 + random.Intn(7)
		base := uint32(198)<<24 | uint32(18)<<16 | uint32(random.Intn(256))
		base &^= 1<<(32-ones) - 1
		return fmt.Sprintf("198.18.0.%d/%d", base&0xff, ones), base, 1 << (32 - ones)
	}

	idle, live := 0, 0
	for trial := 0; trial < 2000; trial++ {
		var listed []string
		for i := random.Intn(10); i > 0; i-- {
			entry, _, _ := prefix()
			listed = append(listed, entry)
		}
		entry, base, size := prefix()
		owner := coverSet("community", coverTargets{ips: listed})
		local := coverSet("local", coverTargets{ips: []string{entry}})

		matcher := NewSuffixSet([]*config.SetConfig{owner, local})
		kept := 0
		for i := 0; i < size; i++ {
			addr := base + uint32(i)
			_, set := matcher.MatchIPWithSource(net.IPv4(byte(addr>>24), byte(addr>>16), byte(addr>>8), byte(addr)), "")
			if set != nil && set.Id == local.Id {
				kept++
			}
		}

		got := CoverageOf(owner, defaultPorts).Of(local).Idle
		if got != (kept == 0) {
			t.Fatalf("owner %v, local %s: the matcher leaves the local set %d of %d addresses, idle reported as %v", listed, entry, kept, size, got)
		}
		if got {
			idle++
		} else {
			live++
		}
	}
	if idle < 50 || live < 50 {
		t.Fatalf("the trials must cover both outcomes, got %d idle and %d live", idle, live)
	}
}

func TestCoverLeavesSetsTheOwnerCannotOutrank(t *testing.T) {
	targets := coverTargets{geosite: []string{"instagram"}}

	scoped := coverSet("scoped", targets)
	scoped.Targets.SourceDevices = []string{"aa:bb:cc:dd:ee:ff"}
	disabled := coverSet("disabled", targets)
	disabled.Enabled = false
	tls12 := coverSet("tls12", targets)
	tls12.Targets.TLSVersion = "1.2"
	ipv6 := coverSet("ipv6", targets)
	ipv6.Targets.IPVersion = "6"
	plain := coverSet("plain", targets)

	open := CoverageOf(coverSet("community", targets), defaultPorts)
	for _, set := range []*config.SetConfig{scoped, disabled} {
		if got := open.Of(set); !got.Empty() {
			t.Errorf("%s: must report nothing, got %+v", set.Name, got)
		}
	}
	for _, set := range []*config.SetConfig{tls12, ipv6, plain} {
		expectCover(t, open.Of(set), []string{"instagram"}, nil, nil, true)
	}

	narrow := coverSet("community", targets)
	narrow.Targets.TLSVersion = "1.3"
	narrowed := CoverageOf(narrow, defaultPorts)
	for _, set := range []*config.SetConfig{plain, tls12} {
		if got := narrowed.Of(set); !got.Empty() {
			t.Errorf("%s: an owner limited to TLS 1.3 leaves the other connections to it, got %+v", set.Name, got)
		}
	}
	tls13 := coverSet("tls13", targets)
	tls13.Targets.TLSVersion = "1.3"
	expectCover(t, narrowed.Of(tls13), []string{"instagram"}, nil, nil, true)

	matcher := NewSuffixSet([]*config.SetConfig{narrow, plain})
	if _, set := matcher.MatchSNIWithSourceTLS("instagram.com", "", 0x0303, 4); set == nil || set.Id != plain.Id {
		t.Errorf("a TLS 1.2 connection must fall to the set without a TLS filter, got %v", set)
	}

	for name, owner := range map[string]*config.SetConfig{"nil": nil, "disabled": disabled, "scoped": scoped} {
		if got := CoverageOf(owner, defaultPorts).Of(plain); !got.Empty() {
			t.Errorf("%s owner: takes nothing, got %+v", name, got)
		}
	}
	if got := open.Of(open.owner); !got.Empty() {
		t.Errorf("a set takes nothing from itself, got %+v", got)
	}
}

func TestCoverTakesNothingForABlockSetScopedToInterfaces(t *testing.T) {
	targets := coverTargets{geosite: []string{"instagram"}}
	scoped := coverSet("community", targets)
	scoped.Routing = config.RoutingConfig{Enabled: true, Mode: config.RoutingModeBlock, SourceInterfaces: []string{"br1"}}
	local := coverSet("local", targets)
	if !scoped.BlockRoutingScoped() {
		t.Fatal("the fixture must be a block set scoped to source interfaces")
	}

	before := CoverageOf(scoped, defaultPorts).Of(local)
	if !before.Empty() {
		t.Errorf("a block set scoped to interfaces leaves the other interfaces to the sets below, got %+v", before)
	}
	matcher := NewSuffixSet([]*config.SetConfig{scoped, local})
	elsewhere := SetFilter(func(set *config.SetConfig) bool { return set.Id != scoped.Id })
	if _, set := matcher.MatchSNIWithSource("instagram.com", "", elsewhere); set == nil || set.Id != local.Id {
		t.Errorf("a connection from another interface must match the set below, got %v", set)
	}

	reapplied := coverSet("community", targets)
	reapplied.Routing = config.RoutingConfig{Enabled: true, Mode: config.RoutingModeBlock}
	expectCover(t, CoverageOf(reapplied, defaultPorts).Of(local).Since(before), []string{"instagram"}, nil, nil, true)

	routed := coverSet("community", targets)
	routed.Routing = config.RoutingConfig{Enabled: true, Mode: config.RoutingModeInterface, SourceInterfaces: []string{"br1"}}
	expectCover(t, CoverageOf(routed, defaultPorts).Of(local), []string{"instagram"}, nil, nil, true)
}

func TestCoverKeepsSetsThatActByAddress(t *testing.T) {
	targets := coverTargets{geosite: []string{"instagram"}, geoip: []string{"facebook"}}
	owner := coverSet("community", targets)
	coverage := CoverageOf(owner, defaultPorts)

	routed := coverSet("routed", targets)
	routed.Routing = config.RoutingConfig{Enabled: true, Mode: config.RoutingModeInterface, EgressInterface: "wg0"}
	blocked := coverSet("blocked", targets)
	blocked.Routing = config.RoutingConfig{Enabled: true, Mode: config.RoutingModeBlock}
	clamped := coverSet("clamped", targets)
	clamped.MSSClamp.Enabled = true
	clamped.MSSClamp.Size = 1200
	marked := coverSet("marked", targets)
	marked.DSCP = config.SetDSCPConfig{Enabled: true, Value: 31}
	reusing := coverSet("reusing", targets)
	reusing.TCP.WSSizeReuse.Enabled = true
	collected := coverSet("collected", targets)
	collected.Targets.UseCollectedIPs = true
	for _, set := range []*config.SetConfig{routed, blocked, clamped, marked, reusing, collected} {
		expectCover(t, coverage.Of(set), []string{"instagram"}, []string{"facebook"}, nil, false)
	}

	cfg := &config.Config{Sets: []*config.SetConfig{owner, routed, blocked, clamped, marked}}
	if routing := cfg.RoutingSets(); !slices.Contains(routing, routed) || !slices.Contains(routing, blocked) {
		t.Errorf("routing goes by address, so both sets must still be planned below the owner: %v", routing)
	}
	if clamps := cfg.CollectSetMSSClamps(); len(clamps) != 1 || clamps[0].SetID != clamped.Id {
		t.Errorf("the clamp goes by address, so it must still be collected below the owner: %+v", clamps)
	}

	plain := coverSet("plain", targets)
	clampOff := coverSet("clamp off", targets)
	clampOff.MSSClamp.Size = 1200
	markOff := coverSet("mark off", targets)
	markOff.DSCP = config.SetDSCPConfig{Value: 31}
	for _, set := range []*config.SetConfig{plain, clampOff, markOff} {
		expectCover(t, coverage.Of(set), []string{"instagram"}, []string{"facebook"}, nil, true)
	}

	emptied := coverSet("emptied", coverTargets{})
	emptied.Routing = config.RoutingConfig{Enabled: true, Mode: config.RoutingModeInterface, EgressInterface: "wg0"}
	if got := coverage.Of(emptied); !got.Idle {
		t.Errorf("a routed set with no addresses or domains left routes nothing, got %+v", got)
	}
	names := coverSet("names", coverTargets{geosite: []string{"instagram"}})
	names.MSSClamp.Enabled = true
	names.MSSClamp.Size = 1200
	expectCover(t, coverage.Of(names), []string{"instagram"}, nil, nil, true)
}

func TestCoverKeepsSetsThatMatchWithoutDestinations(t *testing.T) {
	owner := coverSet("community", coverTargets{geosite: []string{"instagram"}})
	coverage := CoverageOf(owner, defaultPorts)

	voice := coverSet("voice", coverTargets{geosite: []string{"instagram"}})
	voice.UDP.FilterL7 = []string{"stun"}
	expectCover(t, coverage.Of(voice), []string{"instagram"}, nil, nil, false)

	ports := coverSet("ports", coverTargets{})
	ports.TCP.DPortFilter = "443"
	if got := coverage.Of(ports); !got.Empty() {
		t.Errorf("a set matched by port alone loses nothing, got %+v", got)
	}

	empty := coverSet("empty", coverTargets{})
	if got := coverage.Of(empty); !got.Idle {
		t.Errorf("a set with no targets and no ports matches nothing, got %+v", got)
	}
	if got := coverage.Of(empty).Since(CoverageOf(nil, defaultPorts).Of(empty)); !got.Empty() {
		t.Errorf("a set that matched nothing before is not news, got %+v", got)
	}
}

func TestCoverSinceReportsOnlyWhatChanged(t *testing.T) {
	before := Cover{GeoSite: []string{"meta"}, GeoIP: []string{"facebook"}, ASNs: []string{"AS32934"}}
	after := Cover{GeoSite: []string{"Meta", "instagram"}, GeoIP: []string{"facebook"}, ASNs: []string{"32934", "15169"}, Idle: true}
	expectCover(t, after.Since(before), []string{"instagram"}, nil, []string{"15169"}, true)

	if got := after.Since(after); !got.Empty() {
		t.Errorf("nothing changed, got %+v", got)
	}
	if !after.Since(Cover{}).Idle {
		t.Errorf("a set that was not idle before must be reported as idle now")
	}
}

func TestCoverJoinAddsUpWhatTwoOwnersTook(t *testing.T) {
	first := Cover{GeoSite: []string{"meta"}, ASNs: []string{"AS32934"}}
	second := Cover{GeoSite: []string{"Meta", "instagram"}, GeoIP: []string{"facebook"}, ASNs: []string{"32934", "15169"}, Idle: true}
	expectCover(t, first.Join(second), []string{"meta", "instagram"}, []string{"facebook"}, []string{"AS32934", "15169"}, true)
	expectCover(t, first.Join(Cover{}), []string{"meta"}, nil, []string{"AS32934"}, false)
	if len(first.GeoSite) != 1 || len(second.GeoSite) != 2 {
		t.Errorf("joining must not change its operands: %+v %+v", first, second)
	}
}

func TestCoverNamesTheManualDomainsAnEarlierSetLists(t *testing.T) {
	owner := coverSet("community", coverTargets{geosite: []string{"instagram"}, domains: []string{"Video.Example", "a.test"}})
	local := coverSet("local", coverTargets{domains: []string{"video.example", "A.test", "sub.a.test", "instagram.com", "b.test"}})
	got := CoverageOf(owner, defaultPorts).Of(local)
	if want := []string{"video.example", "A.test"}; !slices.Equal(got.Domains, want) || got.Idle || got.Empty() {
		t.Errorf("only the entries both sets list by hand are named: got %+v, want %v", got, want)
	}

	scoped := coverSet("scoped", coverTargets{domains: []string{"video.example"}})
	scoped.Targets.SourceDevices = []string{"aa:bb:cc:dd:ee:ff"}
	if got := CoverageOf(owner, defaultPorts).Of(scoped); len(got.Domains) != 0 {
		t.Errorf("a set limited to a device keeps its domains, got %+v", got)
	}

	before := Cover{Domains: []string{"VIDEO.example"}}
	if got := got.Since(before); !slices.Equal(got.Domains, []string{"A.test"}) {
		t.Errorf("a domain taken before is no news, got %+v", got)
	}
	if got := before.Join(got); !slices.Equal(got.Domains, []string{"VIDEO.example", "A.test"}) {
		t.Errorf("two owners add up without repeats, got %+v", got)
	}
}

func TestCoverNamesSharedDomainsWhateverTheVersionFilters(t *testing.T) {
	names := coverTargets{domains: []string{"video.example"}}
	filtered := func(id, tls, ip string) *config.SetConfig {
		set := coverSet(id, names)
		set.Targets.TLSVersion, set.Targets.IPVersion = tls, ip
		return set
	}
	for name, c := range map[string]struct {
		owner, local *config.SetConfig
		idle         bool
	}{
		"TLS 1.3 out of all":        {filtered("owner", "1.3", ""), filtered("local", "", ""), false},
		"IPv4 out of all":           {filtered("owner", "", "4"), filtered("local", "", ""), false},
		"the same version":          {filtered("owner", "1.3", "4"), filtered("local", "1.3", "4"), true},
		"all versions":              {filtered("owner", "", ""), filtered("local", "1.2", "6"), true},
		"another TLS version":       {filtered("owner", "1.3", ""), filtered("local", "1.2", ""), false},
		"another IP version":        {filtered("owner", "", "4"), filtered("local", "", "6"), false},
		"one filter on either side": {filtered("owner", "1.3", ""), filtered("local", "", "4"), false},
	} {
		if got := CoverageOf(c.owner, defaultPorts).Of(c.local); len(got.Domains) != 1 || got.Idle != c.idle {
			t.Errorf("%s: want the domain named and idle %v, got %+v", name, c.idle, got)
		}
	}
	tls13, tls12 := filtered("owner", "1.3", ""), filtered("local", "1.2", "")
	for when, sets := range map[string][]*config.SetConfig{"local": {tls12}, "owner": {tls13, tls12}} {
		if _, set := NewSuffixSet(sets).MatchSNIOnPort("video.example", "", 0x0304, 4, TakesTCPPort(443)); set == nil || set.Id != when {
			t.Errorf("a TLS 1.3 connection falls to the set for TLS 1.2 only while no other set takes it: want %s, got %v", when, set)
		}
	}
}

func TestCoverBeforeForgetsDomainsTheNextOwnerTakesMoreOf(t *testing.T) {
	names := coverTargets{geosite: []string{"youtube"}, domains: []string{"video.example"}}
	type filters struct{ tcp, udp, tls, ip string }
	set := func(id string, f filters) *config.SetConfig {
		out := portedSet(id, f.tcp, f.udp, names)
		out.Targets.TLSVersion, out.Targets.IPVersion = f.tls, f.ip
		return out
	}
	for name, c := range map[string]struct {
		former, next, local filters
		known               bool
	}{
		"the same filters":                          {filters{tcp: "80", udp: "443"}, filters{tcp: "80", udp: "443"}, filters{}, true},
		"fewer ports":                               {filters{tcp: "80,443"}, filters{tcp: "443"}, filters{}, true},
		"HTTPS as well":                             {filters{tcp: "80"}, filters{tcp: "80,443"}, filters{}, false},
		"QUIC as well":                              {filters{tcp: "443", udp: "80"}, filters{tcp: "443", udp: "80,443"}, filters{}, false},
		"DNS as well":                               {filters{tcp: "443", udp: "443"}, filters{tcp: "443", udp: "53,443"}, filters{udp: "53,443"}, true},
		"a port nothing captured before":            {filters{tcp: "443"}, filters{tcp: "443,8443"}, filters{}, true},
		"a port the set below leaves out":           {filters{tcp: "443"}, filters{tcp: "80,443"}, filters{tcp: "443"}, true},
		"every TLS version":                         {filters{tls: "1.3"}, filters{}, filters{}, false},
		"another TLS version":                       {filters{tls: "1.3"}, filters{tls: "1.2"}, filters{}, false},
		"a TLS version the set below is limited to": {filters{tls: "1.3"}, filters{}, filters{tls: "1.3"}, true},
		"every IP version":                          {filters{ip: "4"}, filters{}, filters{}, false},
		"an IP version the set below is limited to": {filters{ip: "4"}, filters{}, filters{ip: "4"}, true},
		"fewer versions":                            {filters{}, filters{tls: "1.3", ip: "4"}, filters{}, true},
	} {
		former, next, local := set("community", c.former), set("community", c.next), set("local", c.local)
		coverage := portedCoverage(former, local, portedSet("web", "80", "80", coverTargets{}))
		(&config.Config{Sets: []*config.SetConfig{next}}).BuildSetPortRanges()
		of, before := coverage.Of(local), coverage.Before(local, next)
		if len(of.Domains) != 1 || (len(before.Domains) == 1) != c.known {
			t.Errorf("%s: the domain must count as known: %v, got %+v out of %+v", name, c.known, before, of)
		}
		if !slices.Equal(before.GeoSite, of.GeoSite) || before.Idle != of.Idle {
			t.Errorf("%s: only the domains change, got %+v out of %+v", name, before, of)
		}
	}
	if got := CoverageOf(nil, defaultPorts).Before(set("local", filters{}), set("community", filters{})); len(got.Domains) != 0 {
		t.Errorf("no former owner takes nothing, got %+v", got)
	}
}

func TestCoverageYieldsToASetThatCouldTakeItsTargets(t *testing.T) {
	owner := coverSet("community", coverTargets{geosite: []string{"instagram"}, domains: []string{"Video.example"}, asns: []string{"AS32934"}, ips: []string{"192.0.2.0/24"}})
	owner.Targets.ASNs = append(owner.Targets.ASNs, "AS13335")
	coverage := CoverageOf(owner, defaultPorts)
	unresolved := coverSet("unresolved", coverTargets{})
	unresolved.Targets.ASNs = []string{"13335"}
	collected := coverSet("collected", coverTargets{})
	collected.Targets.UseCollectedIPs, collected.Targets.CollectedIPs = true, []string{"192.0.2.0/24"}
	disabled := coverSet("disabled", coverTargets{domains: []string{"video.example"}})
	disabled.Enabled = false
	scoped := coverSet("scoped", coverTargets{domains: []string{"video.example"}})
	scoped.Targets.SourceDevices = []string{"aa:bb:cc:dd:ee:ff"}
	priority := func(change func(*config.SetConfig)) *config.SetConfig {
		set := coverSet("priority", coverTargets{ips: []string{"198.51.100.0/24"}})
		set.Targets.IPPriority = true
		change(set)
		return set
	}
	fromCategory := coverSet("category", coverTargets{domains: []string{"b.test"}})
	fromCategory.Targets.DomainsToMatch = append(fromCategory.Targets.DomainsToMatch, `regexp:^cdn\d\.b\.test$`)
	for name, c := range map[string]struct {
		set  *config.SetConfig
		want bool
	}{
		"a domain":                       {coverSet("local", coverTargets{domains: []string{"b.test", "video.EXAMPLE"}}), true},
		"a domain of its category":       {coverSet("local", coverTargets{domains: []string{"instagram.com"}}), true},
		"a network":                      {coverSet("local", coverTargets{ips: []string{"192.0.2.0/24"}}), true},
		"an ASN without addresses":       {unresolved, true},
		"a collected network":            {collected, true},
		"nothing in common":              {coverSet("local", coverTargets{domains: []string{"b.test"}, ips: []string{"198.51.100.0/24"}}), false},
		"a more specific domain":         {coverSet("local", coverTargets{domains: []string{"www.video.example"}}), false},
		"a pattern":                      {coverSet("local", coverTargets{domains: []string{`regexp:^rr[1-8]\.video\.example$`}}), true},
		"a pattern of a category":        {fromCategory, false},
		"IP priority":                    {priority(func(*config.SetConfig) {}), true},
		"IP priority without addresses":  {priority(func(set *config.SetConfig) { set.Targets.IpsToMatch = nil }), false},
		"IP priority with a TLS version": {priority(func(set *config.SetConfig) { set.Targets.TLSVersion = "1.3" }), false},
		"a set that is off":              {disabled, false},
		"a set limited to a device":      {scoped, false},
		"the set itself":                 {owner, false},
		"no set":                         {nil, false},
		"a set with an unreadable entry": {coverSet("local", coverTargets{domains: []string{" "}, ips: []string{"nonsense"}}), false},
	} {
		if got := coverage.YieldsTo(c.set); got != c.want {
			t.Errorf("%s: could take a target = %v, want %v", name, got, c.want)
		}
	}
	pattern := CoverageOf(coverSet("community", coverTargets{domains: []string{`regexp:^cdn\d\.`}}), defaultPorts)
	if !pattern.YieldsTo(coverSet("local", coverTargets{domains: []string{"b.test"}})) {
		t.Error("a set with domains could take names the owner lists by a pattern")
	}
	if pattern.YieldsTo(coverSet("local", coverTargets{ips: []string{"192.0.2.0/24"}})) {
		t.Error("a set without domains takes no names")
	}
	addresses := CoverageOf(coverSet("community", coverTargets{ips: []string{"192.0.2.0/24"}}), defaultPorts)
	for _, set := range []*config.SetConfig{priority(func(*config.SetConfig) {}), coverSet("local", coverTargets{domains: []string{`regexp:.*`}})} {
		if addresses.YieldsTo(set) {
			t.Errorf("an owner without domains has no names for %s to take", set.Id)
		}
	}
	if CoverageOf(nil, defaultPorts).YieldsTo(owner) {
		t.Error("no owner loses nothing")
	}
}

func TestCoverSinceSkipsASetThatWasAlreadyIdle(t *testing.T) {
	older := coverSet("community", coverTargets{geosite: []string{"social"}})
	newer := coverSet("community", coverTargets{geosite: []string{"social", "instagram", "youtube"}})

	inside := coverSet("inside", coverTargets{geosite: []string{"social", "instagram"}})
	before, after := CoverageOf(older, defaultPorts).Of(inside), CoverageOf(newer, defaultPorts).Of(inside)
	if !before.Idle || !after.Idle {
		t.Fatalf("the set must handle nothing under either version: before %+v, after %+v", before, after)
	}
	if got := after.Since(before); !got.Empty() {
		t.Errorf("a set that handled nothing before the update lost nothing to it, got %+v", got)
	}

	wider := coverSet("wider", coverTargets{geosite: []string{"social", "youtube"}})
	expectCover(t, CoverageOf(newer, defaultPorts).Of(wider).Since(CoverageOf(older, defaultPorts).Of(wider)), []string{"youtube"}, nil, nil, true)

	still := coverSet("still", coverTargets{geosite: []string{"social", "youtube"}, domains: []string{"example.org"}})
	expectCover(t, CoverageOf(newer, defaultPorts).Of(still).Since(CoverageOf(older, defaultPorts).Of(still)), []string{"youtube"}, nil, nil, false)
}

func portedSet(id, tcp, udp string, t coverTargets) *config.SetConfig {
	set := coverSet(id, t)
	set.TCP.DPortFilter, set.UDP.DPortFilter = tcp, udp
	return set
}

func portedCoverage(sets ...*config.SetConfig) *Coverage {
	cfg := &config.Config{Sets: sets}
	cfg.BuildSetPortRanges()
	return CoverageOf(sets[0], CapturedPorts(cfg))
}

func TestCoverKeepsASetThatTakesPortsTheOwnerLeavesOut(t *testing.T) {
	names := coverTargets{geosite: []string{"youtube"}}
	addresses := coverTargets{geoip: []string{"facebook"}}
	type ports struct{ tcp, udp string }
	for name, c := range map[string]struct {
		owner, local ports
		others       []ports
		targets      coverTargets
		idle         bool
	}{
		"a set for DNS":                                  {owner: ports{"53", "53"}, targets: names},
		"a set for plain HTTP":                           {owner: ports{"80", ""}, targets: names},
		"a set for QUIC leaves TLS":                      {owner: ports{"80", "443"}, targets: names},
		"a set for TLS leaves QUIC":                      {owner: ports{"443", "53"}, targets: names},
		"HTTP stays below a set for HTTPS":               {owner: ports{"443", ""}, local: ports{"80,443", ""}, targets: names},
		"HTTP captured for a third set stays":            {owner: ports{"443", ""}, others: []ports{{"80", ""}}, targets: names},
		"UDP captured for a third set stays":             {owner: ports{"", "443"}, others: []ports{{"", "3478"}}, targets: names},
		"b4 captures no port but 443":                    {owner: ports{"443", "443"}, targets: names, idle: true},
		"the owner's own ports are captured and taken":   {owner: ports{"443,2053,8443", "443,50000-50100"}, targets: names, idle: true},
		"DNS captured for a third set goes by name only": {owner: ports{"443", "443"}, others: []ports{{"", "53"}}, targets: names, idle: true},
		"a DNS set below gets no query":                  {owner: ports{"443", "443"}, local: ports{"443", "53"}, targets: names, idle: true},
		"DNS over TCP can go to the set below":           {owner: ports{"443", "443"}, local: ports{"53", "53"}, targets: names},
		"the same filter":                                {owner: ports{"80", "80"}, local: ports{"80", "80"}, targets: names, idle: true},
		"a narrower filter below":                        {owner: ports{"80,443", ""}, local: ports{"443", ""}, targets: names, idle: true},
		"addresses never pass to the next set":           {owner: ports{"80", "80"}, targets: addresses, idle: true},
	} {
		t.Run(name, func(t *testing.T) {
			owner := portedSet("community", c.owner.tcp, c.owner.udp, c.targets)
			local := portedSet("local", c.local.tcp, c.local.udp, c.targets)
			sets := []*config.SetConfig{owner, local}
			for i, o := range c.others {
				sets = append(sets, portedSet(fmt.Sprintf("other-%d", i), o.tcp, o.udp, coverTargets{domains: []string{"other.example"}}))
			}
			expectCover(t, portedCoverage(sets...).Of(local), c.targets.geosite, c.targets.geoip, nil, c.idle)
		})
	}

	calls := portedSet("calls", "", "50000-50100", coverTargets{})
	calls.UDP.FilterL7 = []string{config.UDPL7STUN}
	owner, local := portedSet("community", "", "443", names), portedSet("local", "", "", names)
	expectCover(t, portedCoverage(owner, local, calls).Of(local), names.geosite, nil, nil, true)
}

func TestCoverAgreesWithTheMatcherOnRandomPorts(t *testing.T) {
	random := rand.New(rand.NewSource(832))
	pick := func(from []string) string { return from[random.Intn(len(from))] }
	some := func(from []string) []string {
		return slices.DeleteFunc(slices.Clone(from), func(string) bool { return random.Intn(3) == 0 })
	}
	filters := []string{"", "", "", "443", "53", "80", "80,443", "443,8000-8003", "8002-8005", "53,443"}
	names := []string{"a.test", "www.a.test", "b.test"}
	networks := []string{"198.18.0.0/24", "198.18.1.0/24"}

	idle, live, byPort := 0, 0, 0
	for trial := 0; trial < 20000; trial++ {
		set := func(id string, listed []string) *config.SetConfig {
			targets := coverTargets{domains: some(listed)}
			if random.Intn(4) == 0 {
				targets.ips = some(networks)
			}
			return portedSet(id, pick(filters), pick(filters), targets)
		}
		cfg := &config.Config{Sets: []*config.SetConfig{set("community", names), set("local", names), set("third", []string{"other.test"})}}
		cfg.BuildSetPortRanges()
		cfg.BuildTCPPortMap()
		owner, local := cfg.Sets[0], cfg.Sets[1]
		if !local.HasIPOrDomainTargets() {
			continue
		}
		matcher := NewSuffixSet(cfg.Sets)

		reaches := false
		for _, addr := range networks {
			ip, _, _ := net.ParseCIDR(addr)
			_, set := matcher.MatchIPWithSource(ip, "")
			reaches = reaches || set == local
		}
		for _, name := range local.Targets.DomainsToMatch {
			_, set := matcher.MatchSNIWithSource(name, "")
			reaches = reaches || set == local
		}
		onPort := false
		udpPorts := config.ParsePortRanges(strings.Join(cfg.CollectUDPPorts(), ","))
		for _, port := range []uint16{config.DNSPort, 80, 443, 8000, 8001, 8002, 8003, 8004, 8005} {
			tcp := cfg.IsTCPPort(port)
			udp := port != config.DNSPort && slices.ContainsFunc(udpPorts, func(r config.PortRange) bool { return r.Min <= port && port <= r.Max })
			for _, name := range local.Targets.DomainsToMatch {
				_, byTCP := matcher.MatchSNIOnPort(name, "", 0x0304, 4, TakesTCPPort(port))
				_, byUDP := matcher.MatchSNIOnPort(name, "", 0x0304, 4, TakesUDPPort(port))
				onPort = onPort || tcp && byTCP == local || udp && byUDP == local
			}
		}

		got := CoverageOf(owner, CapturedPorts(cfg)).Of(local).Idle
		if got == (reaches || onPort) {
			t.Fatalf("owner tcp %q udp %q %v, local tcp %q udp %q %v, third tcp %q udp %q: the matcher leaves the local set something %v, by port %v, idle reported as %v",
				owner.TCP.DPortFilter, owner.UDP.DPortFilter, owner.Targets.DomainsToMatch, local.TCP.DPortFilter, local.UDP.DPortFilter, local.Targets.DomainsToMatch, cfg.Sets[2].TCP.DPortFilter, cfg.Sets[2].UDP.DPortFilter, reaches, onPort, got)
		}
		switch {
		case got:
			idle++
		case !reaches:
			byPort++
		default:
			live++
		}
	}
	if idle < 500 || live < 500 || byPort < 500 {
		t.Fatalf("the trials must cover every outcome, got %d idle, %d live and %d live by port alone", idle, live, byPort)
	}
}
