package sni

import (
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func overlapSet(name string, enabled bool, domains ...string) *config.SetConfig {
	set := &config.SetConfig{Name: name, Enabled: enabled}
	set.Targets.SNIDomains = domains
	return set
}

func fromSources(set *config.SetConfig, sources ...string) *config.SetConfig {
	set.Targets.SourceIPs = sources
	return set
}

func TestFindDomainOverlaps(t *testing.T) {
	tests := []struct {
		name     string
		sets     []*config.SetConfig
		expected map[string][]string
	}{
		{
			name: "same domain in two enabled sets",
			sets: []*config.SetConfig{
				overlapSet("Fake SNI", true, "zona.media", "meduza.io"),
				overlapSet("multidisorder-combo", true, "meduza.io", "zona.media"),
			},
			expected: map[string][]string{
				"zona.media": {"Fake SNI", "multidisorder-combo"},
				"meduza.io":  {"Fake SNI", "multidisorder-combo"},
			},
		},
		{
			name: "disabled set does not overlap",
			sets: []*config.SetConfig{
				overlapSet("first", true, "meduza.io"),
				overlapSet("second", false, "meduza.io"),
			},
			expected: map[string][]string{},
		},
		{
			name: "different domains do not overlap",
			sets: []*config.SetConfig{
				overlapSet("first", true, "meduza.io"),
				overlapSet("second", true, "zona.media"),
			},
			expected: map[string][]string{},
		},
		{
			name: "parent and subdomain do not overlap",
			sets: []*config.SetConfig{
				overlapSet("first", true, "meduza.io"),
				overlapSet("second", true, "www.meduza.io"),
			},
			expected: map[string][]string{},
		},
		{
			name: "entries are canonicalized before comparing",
			sets: []*config.SetConfig{
				overlapSet("first", true, "Meduza.IO."),
				overlapSet("second", true, "meduza.io"),
			},
			expected: map[string][]string{
				"meduza.io": {"first", "second"},
			},
		},
		{
			name: "duplicate entry inside one set is not an overlap",
			sets: []*config.SetConfig{
				overlapSet("first", true, "meduza.io", "meduza.io"),
			},
			expected: map[string][]string{},
		},
		{
			name: "sets separated by source IPs around one fallback do not overlap",
			sets: []*config.SetConfig{
				fromSources(overlapSet("vlan10", true, "meduza.io"), "192.168.10.0/24"),
				fromSources(overlapSet("vlan20", true, "meduza.io"), "192.168.20.0/24", "10.0.0.5-10.0.0.9"),
				overlapSet("fallback", true, "meduza.io"),
			},
			expected: map[string][]string{},
		},
		{
			name: "a device set and a fallback overlap as before",
			sets: []*config.SetConfig{
				onDevices(overlapSet("phone", true, "meduza.io"), priorityMAC),
				overlapSet("fallback", true, "meduza.io"),
			},
			expected: map[string][]string{
				"meduza.io": {"phone", "fallback"},
			},
		},
		{
			name: "a device set and a source IP set on the same entry overlap in either order",
			sets: []*config.SetConfig{
				fromSources(overlapSet("vlan10", true, "meduza.io", "rutracker.org"), "192.168.10.0/24"),
				onDevices(overlapSet("phone", true, "meduza.io", "rutracker.org"), priorityMAC),
				fromSources(overlapSet("vlan20", true, "rutracker.org"), "192.168.20.0/24"),
			},
			expected: map[string][]string{
				"meduza.io":     {"vlan10", "phone"},
				"rutracker.org": {"vlan10", "phone", "vlan20"},
			},
		},
		{
			name: "source IP sets with nested ranges overlap",
			sets: []*config.SetConfig{
				fromSources(overlapSet("lan-wide", true, "meduza.io"), "192.168.0.0/16"),
				fromSources(overlapSet("lan-narrow", true, "meduza.io"), "192.168.10.0/24"),
			},
			expected: map[string][]string{
				"meduza.io": {"lan-wide", "lan-narrow"},
			},
		},
		{
			name: "two sets without a source filter still overlap next to a scoped one",
			sets: []*config.SetConfig{
				fromSources(overlapSet("vlan10", true, "meduza.io"), "192.168.10.0/24"),
				overlapSet("first", true, "meduza.io"),
				overlapSet("second", true, "meduza.io"),
			},
			expected: map[string][]string{
				"meduza.io": {"vlan10", "first", "second"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			overlaps := FindDomainOverlaps(tc.sets)
			if len(overlaps) != len(tc.expected) {
				t.Fatalf("got %d overlaps, want %d: %+v", len(overlaps), len(tc.expected), overlaps)
			}
			for _, o := range overlaps {
				want, ok := tc.expected[o.Entry]
				if !ok {
					t.Fatalf("unexpected overlap for %q", o.Entry)
				}
				if len(o.SetNames) != len(want) {
					t.Fatalf("%q: got sets %v, want %v", o.Entry, o.SetNames, want)
				}
				for i := range want {
					if o.SetNames[i] != want[i] {
						t.Fatalf("%q: got sets %v, want %v (config order)", o.Entry, o.SetNames, want)
					}
				}
			}
		})
	}
}
