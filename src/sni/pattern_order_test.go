package sni

import (
	"testing"

	"github.com/daniellavrushin/b4/config"
)

const (
	orderHost    = "rr3---sn-jvhnu5g-n8vr.googlevideo.com"
	orderPattern = `regexp:^rr[1-8]---sn-jvhnu5g-n8v(k|r|e7)\.googlevideo\.com$`
	orderMAC     = "aa:bb:cc:dd:ee:ff"
)

func wantOnEveryLookup(t *testing.T, sets []*config.SetConfig, host, want string) {
	t.Helper()
	ss := NewSuffixSet(sets)
	for range 2 {
		m, s := ss.MatchSNI(host)
		wantSet(t, "MatchSNI", m, s, want)
	}
	m, s := ss.MatchSNIWithSourceTLS(host, "", 0x0304, 4)
	wantSet(t, "MatchSNIWithSourceTLS", m, s, want)
	m, s = ss.MatchSNIForUnknownDevice(host)
	wantSet(t, "MatchSNIForUnknownDevice", m, s, want)
}

func TestListOrderDecidesBetweenAPatternAndADomain(t *testing.T) {
	pattern := makeSetWithDomains("pattern", orderPattern)
	parent := makeSetWithDomains("parent", "googlevideo.com")
	exact := makeSetWithDomains("exact", orderHost)
	both := makeSetWithDomains("both", "googlevideo.com", orderPattern)
	other := makeSetWithDomains("other", "example.com", `regexp:^www\.`)

	for _, c := range []struct {
		name string
		sets []*config.SetConfig
		want string
	}{
		{"the pattern above the parent domain", []*config.SetConfig{pattern, parent}, "pattern"},
		{"the parent domain above the pattern", []*config.SetConfig{parent, pattern}, "parent"},
		{"the pattern above the exact name", []*config.SetConfig{pattern, exact}, "pattern"},
		{"the exact name above the pattern", []*config.SetConfig{exact, pattern}, "exact"},
		{"the pattern above two sets with the same domain", []*config.SetConfig{other, pattern, parent, both}, "pattern"},
		{"the pattern between two sets with the same domain", []*config.SetConfig{other, parent, pattern, both}, "parent"},
		{"the pattern between a parent domain and the exact name", []*config.SetConfig{parent, pattern, exact}, "pattern"},
		{"the exact name wins over the parent domain above both", []*config.SetConfig{parent, exact, pattern}, "exact"},
		{"one set with both", []*config.SetConfig{other, both, pattern, parent}, "both"},
	} {
		t.Run(c.name, func(t *testing.T) { wantOnEveryLookup(t, c.sets, orderHost, c.want) })
	}
}

func TestAPatternForEveryNameComesLast(t *testing.T) {
	for _, entry := range []string{"regexp:.*", "regexp:^.*$", "regexp:.+", "regexp:^.+$", "regexp:(.*)", "regexp:^(.*)$", " REGEXP:.* "} {
		all := makeSetWithDomains("all", entry)
		wantOnEveryLookup(t, []*config.SetConfig{all, makeSetWithDomains("domain", "googlevideo.com")}, orderHost, "domain")
		wantOnEveryLookup(t, []*config.SetConfig{all, makeSetWithDomains("pattern", orderPattern)}, orderHost, "pattern")
		wantOnEveryLookup(t, []*config.SetConfig{all, makeSetWithDomains("domain", "example.com")}, orderHost, "all")
		wantOnEveryLookup(t, []*config.SetConfig{all, makeSetWithDomains("second", "regexp:.*")}, orderHost, "all")

		all.Id = "all"
		ss := NewSuffixSet([]*config.SetConfig{all})
		if !ss.SetHasDomain("all", orderHost) || ss.SetHasDomain("other", orderHost) {
			t.Errorf("%q: SetHasDomain does not follow the set that has it", entry)
		}
	}
	for _, pattern := range []string{"", ".", `.*\.com`, "^.*", "googlevideo"} {
		if IsCatchAllPattern(pattern) {
			t.Errorf("%q counts as a pattern for every name", pattern)
		}
	}
}

func TestASetForTheDeviceGoesBeforeAGeneralSetWhicheverListsThePattern(t *testing.T) {
	limited := func(name string, entries ...string) *config.SetConfig {
		s := makeSetWithDomains(name, entries...)
		s.Targets.SourceDevices = []string{orderMAC}
		return s
	}
	for _, c := range []struct {
		name            string
		sets            []*config.SetConfig
		device, another string
	}{
		{"the device's pattern below a domain", []*config.SetConfig{makeSetWithDomains("general", "googlevideo.com"), limited("tv", orderPattern)}, "tv", "general"},
		{"the device's domain below a pattern", []*config.SetConfig{makeSetWithDomains("general", orderPattern), limited("tv", "googlevideo.com")}, "tv", "general"},
		{"every name for the device above a domain", []*config.SetConfig{limited("tv", "regexp:.*"), makeSetWithDomains("general", "googlevideo.com")}, "general", "general"},
		{"every name for the device alone", []*config.SetConfig{limited("tv", "regexp:.*"), makeSetWithDomains("general", "example.com")}, "tv", ""},
	} {
		ss := NewSuffixSet(c.sets)
		m, s := ss.MatchSNIWithSourceTLS(orderHost, orderMAC, 0x0304, 4)
		wantSet(t, c.name+", the device", m, s, c.device)
		m, s = ss.MatchSNIWithSourceTLS(orderHost, "11:22:33:44:55:66", 0x0304, 4)
		wantSet(t, c.name+", another device", m, s, c.another)
		m, s = ss.MatchSNIForUnknownDevice(orderHost)
		wantSet(t, c.name+", an unknown device", m, s, c.another)
	}
}

func TestAPatternAboveADomainKeepsItsConnectionFromAnAddressSetBetweenThem(t *testing.T) {
	pattern := nameSet("pattern", orderPattern)
	parent := nameSet("parent", "googlevideo.com")
	address := addressSet("address", true, "203.0.113.0/24")

	for _, c := range []struct {
		sets []*config.SetConfig
		want string
		held bool
	}{
		{[]*config.SetConfig{pattern, address, parent}, "pattern", false},
		{[]*config.SetConfig{address, pattern, parent}, "pattern", true},
		{[]*config.SetConfig{parent, address, pattern}, "parent", false},
	} {
		ss := NewSuffixSet(c.sets)
		m, s := ss.MatchSNIWithSourceTLS(orderHost, "", 0x0304, 4)
		wantSet(t, "the name", m, s, c.want)
		if held := ss.AddressHolds(address, 24, s, ""); held != c.held {
			t.Errorf("%s: the set with the address holds the connection = %v, want %v", c.want, held, c.held)
		}
	}
}

func TestAVersionFilterThatFitsGoesBeforeTheListOrder(t *testing.T) {
	for _, entries := range [][2]string{{"googlevideo.com", orderPattern}, {orderPattern, "googlevideo.com"}} {
		tls12 := makeSetWithDomains("tls12", entries[0])
		tls12.Targets.TLSVersion = "1.2"
		anyVersion := makeSetWithDomains("any", entries[1])
		ss := NewSuffixSet([]*config.SetConfig{tls12, anyVersion})
		m, s := ss.MatchSNIWithSourceTLS(orderHost, "", 0x0303, 4)
		wantSet(t, entries[0]+" for a TLS 1.2 client", m, s, "tls12")
		m, s = ss.MatchSNIWithSourceTLS(orderHost, "", 0x0304, 4)
		wantSet(t, entries[0]+" for a TLS 1.3 client", m, s, "any")

		m, s = NewSuffixSet([]*config.SetConfig{tls12}).MatchSNIWithSourceTLS(orderHost, "", 0x0304, 4)
		wantSet(t, entries[0]+" alone for a TLS 1.3 client", m, s, "tls12")
	}
}
