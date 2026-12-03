package config

import (
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"testing"
)

func sourceIPConfig(t *testing.T, entries ...string) *Config {
	t.Helper()
	cfg := NewConfig()
	set := NewSetConfig()
	set.Id, set.Name = "source", "Source"
	set.Targets.SourceIPs = entries
	cfg.Sets = []*SetConfig{&set}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	return &cfg
}

func TestSourceIPMatching(t *testing.T) {
	cfg := sourceIPConfig(t, " 192.168.88.99/24 ", "10.10.10.20-10.10.10.50", "203.0.113.7", "2001:db8:88::/64", "2001:db8:99::a-2001:db8:99::f", "::ffff:198.51.100.0/120")
	set := cfg.Sets[0]
	for _, c := range []struct {
		ip   string
		want bool
	}{
		{"192.168.88.0", true}, {"192.168.88.255", true}, {"192.168.89.1", false},
		{"10.10.10.19", false}, {"10.10.10.20", true}, {"10.10.10.50", true}, {"10.10.10.51", false},
		{"203.0.113.7", true}, {"203.0.113.8", false}, {"2001:db8:88::1", true}, {"2001:db8:89::1", false},
		{"2001:db8:99::9", false}, {"2001:db8:99::a", true}, {"2001:db8:99::f", true}, {"2001:db8:99::10", false},
		{"198.51.100.1", true}, {"::ffff:198.51.100.1", true}, {"", false},
	} {
		if got := set.MatchesSourceIP(net.ParseIP(c.ip)); got != c.want {
			t.Errorf("%q: matched %v, want %v", c.ip, got, c.want)
		}
	}
}

func TestSourceIPValidationRejectsInvalidEntries(t *testing.T) {
	for _, value := range []string{"192.168.1.1/33", "2001:db8::/129", "::ffff:192.0.2.1/80", "bad", "host.example", "192.168.1.2-192.168.1.1", "192.168.1.1-2001:db8::1", "1.1.1.1-2.2.2.2-3.3.3.3", "fe80::1%eth0", "fe80::1%eth0-fe80::2%eth0", "1.2.3.4:443"} {
		t.Run(value, func(t *testing.T) {
			cfg := NewConfig()
			set := NewSetConfig()
			set.Targets.SourceIPs = []string{"192.168.0.0/16", value}
			cfg.Sets = []*SetConfig{&set}
			var ve *ValidationError
			if !errors.As(cfg.Validate(), &ve) || findField(ve, "sets[0].targets.source_ips[1]", "invalid_source_ip") == nil {
				t.Fatalf("expected indexed source validation error, got %+v", ve)
			}
		})
	}
}

func TestSourceIPDefaultsCloneAndCatchAll(t *testing.T) {
	for _, raw := range []string{`{}`, `{"source_ips":null}`, `{"source_ips":[]}`} {
		set := NewSetConfig()
		if err := json.Unmarshal([]byte(raw), &set.Targets); err != nil {
			t.Fatal(err)
		}
		if set.HasSourceIPs() || !set.MatchesSourceIP(nil) {
			t.Fatalf("legacy config restricted: %s", raw)
		}
	}
	cfg := sourceIPConfig(t, "0.0.0.0/0")
	if !cfg.Sets[0].MatchesSourceIP(net.ParseIP("1.2.3.4")) || cfg.Sets[0].MatchesSourceIP(net.ParseIP("2001:db8::1")) {
		t.Fatal("IPv4 catch-all crossed address families")
	}
	cfg.Sets[0].Targets.SourceIPs = []string{"::/0"}
	clone := cfg.Clone()
	if !clone.Sets[0].MatchesSourceIP(net.ParseIP("2001:db8::1")) || clone.Sets[0].MatchesSourceIP(net.ParseIP("1.2.3.4")) {
		t.Fatal("cloned source prefixes were not rebuilt")
	}
	clone.Sets[0].Targets.SourceIPs[0] = "2001:db8::1"
	if cfg.Sets[0].Targets.SourceIPs[0] != "::/0" {
		t.Fatal("clone shares source input slice")
	}
}

func TestSourceIPRangeCoverAndFailClosed(t *testing.T) {
	for _, value := range []string{"0.0.0.0-255.255.255.255", "::-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", "192.0.2.1-192.0.2.1"} {
		prefixes, err := ParseSourceIPs(value)
		if err != nil || len(prefixes) != 1 {
			t.Fatalf("%s: %v %v", value, prefixes, err)
		}
	}
	set := NewSetConfig()
	set.Targets.SourceIPs = []string{"192.0.2.0/24"}
	if set.MatchesSourceIP(net.ParseIP("192.0.2.1")) {
		t.Fatal("uncompiled source selector widened to all clients")
	}
}

func TestSourceIPv6BoundsPreserveAddressFamily(t *testing.T) {
	for _, value := range []string{"::/80", "::fffe:0:0/96", "::/96"} {
		prefix := netip.MustParsePrefix(value)
		last := sourcePrefixLast(prefix)
		if !last.Is6() || !prefix.Contains(last) {
			t.Fatalf("%s has last address %s in the wrong family", value, last)
		}
		for _, outside := range sourceIPOutside(netip.MustParsePrefix("::/0"), []netip.Prefix{prefix}) {
			if !outside.IsValid() || outside.Overlaps(prefix) {
				t.Fatalf("%s produced an invalid outside prefix %s", value, outside)
			}
		}
	}
}

func TestSourceIPMSSIntersectionAndDeviceExclusion(t *testing.T) {
	cfg := sourceIPConfig(t, "192.0.2.0/24")
	set := cfg.Sets[0]
	set.MSSClamp.Enabled = true
	set.MSSClamp.Size = 88
	set.Targets.SourceDevices = []string{"02:00:00:00:00:01"}
	cfg.Queue.Devices.Devices = []Device{{MAC: set.Targets.SourceDevices[0], IP: "192.0.2.7", IsManual: true}}
	entries := cfg.CollectSetMSSClamps()
	if len(entries) != 1 || len(entries[0].Sources) != 1 || entries[0].Sources[0].IP != "192.0.2.7/32" {
		t.Fatalf("MSS inclusion widened: %+v", entries)
	}
	set.Targets.SourceDevicesExclude = true
	entries = cfg.CollectSetMSSClamps()
	for _, ip := range []string{"192.0.2.6", "192.0.2.7", "192.0.2.8", "192.0.3.1"} {
		addr := netip.MustParseAddr(ip)
		matches := false
		for _, source := range entries[0].Sources {
			matches = matches || netip.MustParsePrefix(source.IP).Contains(addr)
		}
		if want := ip == "192.0.2.6" || ip == "192.0.2.8"; matches != want {
			t.Errorf("MSS exclusion %s: %v", ip, matches)
		}
	}
}

func TestAFailedValidateStillCompilesTheSourceIPsOfEverySet(t *testing.T) {
	broken := NewSetConfig()
	broken.Id, broken.Name = "broken", "Broken"
	broken.DNS.Enabled, broken.DNS.DoHURL = true, "http://resolver.example/dns-query"
	scoped := NewSetConfig()
	scoped.Id, scoped.Name = "scoped", "Scoped"
	scoped.Targets.SourceIPs = []string{"192.0.2.0/24"}
	cfg := NewConfig()
	cfg.Sets = []*SetConfig{&broken, &scoped}
	if cfg.Validate() == nil {
		t.Fatal("setup: the plain DoH URL must fail validation")
	}
	if !scoped.MatchesSourceIP(net.ParseIP("192.0.2.7")) {
		t.Fatal("a set after the one that failed lost its source IPs: it would match no client and its guards would refuse every address")
	}
}

func TestBlankSourceIPEntriesAreNoSourceFilter(t *testing.T) {
	set := NewSetConfig()
	set.Targets.SourceIPs = []string{"", " "}
	if set.HasSourceIPs() || set.HasSourceFilter() {
		t.Fatal("blank entries restrict nothing, so the set has no source filter")
	}
}

func TestOneBadSourceIPEntryGivesOneFieldError(t *testing.T) {
	cfg := NewConfig()
	set := NewSetConfig()
	set.Id, set.Name = "source", "Source"
	set.Targets.SourceIPs = []string{"192.0.2.0/99"}
	cfg.Sets = []*SetConfig{&set}
	var ve *ValidationError
	if !errors.As(cfg.Validate(), &ve) {
		t.Fatal("an invalid source IP must fail validation")
	}
	if len(ve.Fields) != 1 || ve.Fields[0].Code != "invalid_source_ip" {
		t.Fatalf("fields %+v, want the one invalid_source_ip error", ve.Fields)
	}
}
