package config

import (
	"reflect"
	"slices"
	"testing"
)

func TestAnAddressIsListedOncePerClampedSetAndOnceForAllDuplicatingSets(t *testing.T) {
	setWith := func(ips ...string) *SetConfig {
		set := NewSetConfig()
		set.Enabled = true
		set.Targets.IpsToMatch = ips
		set.MSSClamp.Enabled = true
		set.MSSClamp.Size = 1200
		set.TCP.Duplicate.Enabled = true
		return &set
	}
	cfg := NewConfig()
	cfg.Sets = []*SetConfig{
		setWith("192.0.2.2", "2001:DB8::1", "192.0.2.1", "2001:db8::1", " 192.0.2.2 ", "x"),
		setWith("192.0.2.1", "192.0.2.3"),
	}

	var clamped [][]string
	for _, entry := range cfg.CollectSetMSSClamps() {
		clamped = append(clamped, entry.IPv4, entry.IPv6)
	}
	if want := [][]string{{"192.0.2.2", "192.0.2.1"}, {"2001:db8::1"}, {"192.0.2.1", "192.0.2.3"}, nil}; !reflect.DeepEqual(clamped, want) {
		t.Errorf("clamped addresses = %q, want %q", clamped, want)
	}

	v4, v6 := cfg.CollectDuplicateIPs()
	if want := []string{"192.0.2.2", "192.0.2.1", "192.0.2.3"}; !slices.Equal(v4, want) {
		t.Errorf("duplicated IPv4 = %q, want %q", v4, want)
	}
	if want := []string{"2001:db8::1"}; !slices.Equal(v6, want) {
		t.Errorf("duplicated IPv6 = %q, want %q", v6, want)
	}
}

func TestAnSNIThatIsAlreadyMatchedStillJoinsTheSetsOwnList(t *testing.T) {
	targets := &TargetsConfig{DomainsToMatch: []string{"example.com"}}
	if err := targets.AppendSNI("example.com"); err == nil || err.Error() != "SNI 'example.com' already exists in the set" {
		t.Errorf("error = %v", err)
	}
	if !slices.Equal(targets.SNIDomains, []string{"example.com"}) || !slices.Equal(targets.DomainsToMatch, []string{"example.com"}) {
		t.Errorf("SNIDomains = %q, DomainsToMatch = %q", targets.SNIDomains, targets.DomainsToMatch)
	}
}

func TestBlankSourcesDoNotScopeRouting(t *testing.T) {
	cases := []struct {
		name       string
		interfaces []string
		devices    []string
		exclude    bool
		ips        []string
		want       bool
	}{
		{"nothing", nil, nil, false, nil, false},
		{"only blanks", []string{" "}, []string{""}, false, []string{" "}, false},
		{"an interface", []string{"", "br0"}, nil, false, nil, true},
		{"an interface and excluded devices", []string{"br0"}, []string{"AA:BB:CC:DD:EE:FF"}, true, nil, true},
		{"a device", nil, []string{"", "AA:BB:CC:DD:EE:FF"}, false, nil, true},
		{"excluded devices", nil, []string{"AA:BB:CC:DD:EE:FF"}, true, nil, false},
		{"a source address", nil, nil, true, []string{"192.0.2.1"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			set := NewSetConfig()
			set.Routing.SourceInterfaces = tc.interfaces
			set.Targets.SourceDevices = tc.devices
			set.Targets.SourceDevicesExclude = tc.exclude
			set.Targets.SourceIPs = tc.ips
			if got := set.RoutingSourceScoped(); got != tc.want {
				t.Errorf("RoutingSourceScoped() = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestAnEmptyL7ClassIsNeverSelected(t *testing.T) {
	set := NewSetConfig()
	set.UDP.FilterL7 = []string{"", "stun"}
	if set.SelectsL7Class("") || !set.SelectsL7Class("stun") || set.SelectsL7Class("discord") {
		t.Error("only a class that is named and listed is selected")
	}
}
