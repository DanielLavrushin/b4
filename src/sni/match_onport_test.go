package sni

import (
	"net"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func onPorts(set *config.SetConfig, tcp, udp uint16) *config.SetConfig {
	set.TCPPortRanges = []config.PortRange{{Min: tcp, Max: tcp}}
	set.UDPPortRanges = []config.PortRange{{Min: udp, Max: udp}}
	return set
}

func TestMatchSNIOnPort(t *testing.T) {
	const mine = "AA:BB:CC:DD:EE:01"
	name := func(set *config.SetConfig) string {
		if set == nil {
			return ""
		}
		return set.Name
	}
	device := func(set *config.SetConfig) *config.SetConfig {
		set.Targets.SourceDevices = []string{mine}
		return set
	}
	tls12 := func(set *config.SetConfig) *config.SetConfig {
		set.Targets.TLSVersion = "1.2"
		return set
	}
	for _, c := range []struct {
		name         string
		sets         []*config.SetConfig
		tcp          uint16
		first, taker string
	}{
		{"the first set takes the port", []*config.SetConfig{onPorts(makeSetWithDomains("a", "example.com"), 443, 53), makeSetWithDomains("b", "example.com")}, 443, "a", "a"},
		{"the first set leaves the port out", []*config.SetConfig{onPorts(makeSetWithDomains("a", "example.com"), 53, 443), makeSetWithDomains("b", "example.com")}, 443, "a", "b"},
		{"every set leaves the port out", []*config.SetConfig{onPorts(makeSetWithDomains("a", "example.com"), 53, 443), onPorts(makeSetWithDomains("b", "example.com"), 80, 443)}, 443, "a", ""},
		{"a pattern leaves the port to a catch-all", []*config.SetConfig{onPorts(makeSetWithDomains("a", "regexp:^www"), 53, 53), makeSetWithDomains("b", "regexp:.*")}, 443, "a", "b"},
		{"the device's own set leaves the port out", []*config.SetConfig{makeSetWithDomains("b", "example.com"), device(onPorts(makeSetWithDomains("a", "example.com"), 53, 53))}, 443, "a", "b"},
		{"the next set wants another TLS version", []*config.SetConfig{onPorts(makeSetWithDomains("a", "example.com"), 53, 53), tls12(makeSetWithDomains("b", "example.com")), makeSetWithDomains("c", "example.com")}, 443, "a", "c"},
		{"a longer entry leaves the port out", []*config.SetConfig{onPorts(makeSetWithDomains("a", "www.example.com"), 53, 53), makeSetWithDomains("b", "example.com")}, 443, "a", ""},
		{"no set lists the name", []*config.SetConfig{makeSetWithDomains("a", "other.example")}, 443, "", ""},
	} {
		first, taker := NewSuffixSet(c.sets).MatchSNIOnPort("www.example.com", mine, 0x0304, 4, TakesTCPPort(c.tcp))
		if name(first) != c.first || name(taker) != c.taker {
			t.Errorf("%s: first %q, taker %q; want %q and %q", c.name, name(first), name(taker), c.first, c.taker)
		}
	}
	if first, taker := (*SuffixSet)(nil).MatchSNIOnPort("www.example.com", mine, 0, 0, TakesTCPPort(443)); first != nil || taker != nil {
		t.Errorf("no matcher: %v and %v, want no set", first, taker)
	}
}

func TestThePortDoesNotLetAnUnknownClientIntoASetForSomeAddresses(t *testing.T) {
	limited := nameSet("limited", "example.com")
	limited.TCP.DPortFilter = "53"
	scoped := nameSet("scoped", "example.com")
	scoped.Targets.SourceIPs = []string{"192.0.2.0/24"}
	s := sourceMatcher(t, limited, scoped)
	if _, taker := s.MatchSNIOnPort("example.com", "", 0, 0, TakesTCPPort(443)); taker != nil {
		t.Errorf("without a client address the name went to %q, want no set", taker.Name)
	}
	if _, taker := s.MatchSNIOnPort("example.com", "", 0, 0, TakesTCPPort(443), SourceIPFilter(net.ParseIP("192.0.2.7"))); taker == nil || taker.Id != scoped.Id {
		t.Errorf("a client inside the set's addresses got %v, want scoped", taker)
	}
}

func TestTheShownSetIsTheNextOneOnThePortWhicheverClientsItServes(t *testing.T) {
	device := func(name, entry string) *config.SetConfig {
		return onDevices(makeSetWithDomains(name, entry), "AA:BB:CC:DD:EE:01")
	}
	addresses := makeSetWithDomains("addresses", "example.com")
	addresses.Targets.SourceIPs = []string{"192.0.2.0/24"}
	general := makeSetWithDomains("general", "example.com")
	dns := onPorts(makeSetWithDomains("dns", "example.com"), 53, 53)
	shown := func(sets ...*config.SetConfig) string {
		if set := NewSuffixSet(sets).AnyDeviceSiteSet("WWW.example.com", ServesTCPSite(443)); set != nil {
			return set.Name
		}
		return ""
	}
	for _, c := range []struct {
		sets []*config.SetConfig
		want string
	}{
		{[]*config.SetConfig{device("tv", "example.com")}, "tv"},
		{[]*config.SetConfig{device("tv", "example.com"), general}, "tv"},
		{[]*config.SetConfig{general, device("tv", "example.com")}, "general"},
		{[]*config.SetConfig{device("tv", "regexp:^www"), general}, "tv"},
		{[]*config.SetConfig{device("tv", "regexp:.*"), general}, "general"},
		{[]*config.SetConfig{device("tv", "regexp:.*")}, "tv"},
		{[]*config.SetConfig{addresses, general}, "addresses"},
	} {
		if alone := shown(c.sets...); alone != c.want {
			t.Errorf("%s first: shown %q, want %q", c.sets[0].Name, alone, c.want)
		}
		if below := shown(append([]*config.SetConfig{dns}, c.sets...)...); below != c.want {
			t.Errorf("%s first, below a set for port 53: shown %q, want %q", c.sets[0].Name, below, c.want)
		}
	}
	if set := shown(dns, onPorts(device("tv", "example.com"), 80, 80)); set != "dns" {
		t.Errorf("no set takes the port: shown %q, want the first set", set)
	}
}
