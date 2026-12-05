package config

import "testing"

func TestHandledNetworkIsTheFamilyTheRunningEngineProcesses(t *testing.T) {
	t.Cleanup(func() { SetRunningEngineTUN(false) })
	for _, tc := range []struct {
		name       string
		ipv4, ipv6 bool
		mode       string
		running    bool
		want       string
	}{
		{"both families", true, true, "nfqueue", false, ""},
		{"IPv4 only", true, false, "nfqueue", false, "tcp4"},
		{"IPv6 only", false, true, "nfqueue", false, "tcp6"},
		{"neither", false, false, "nfqueue", false, "tcp4"},
		{"TUN handles no IPv6", true, true, "tun", true, "tcp4"},
		{"TUN handles IPv4 whatever the switch says", false, true, "tun", true, "tcp4"},
		{"a saved switch to TUN waits for the restart", true, true, "tun", false, ""},
		{"a saved switch away from TUN waits for the restart", true, true, "nfqueue", true, "tcp4"},
	} {
		SetRunningEngineTUN(tc.running)
		cfg := NewConfig()
		cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled, cfg.Queue.Mode = tc.ipv4, tc.ipv6, tc.mode
		if got := cfg.HandledNetwork(); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestHandledNetworkFollowsTheCapturedFamilies(t *testing.T) {
	t.Cleanup(func() {
		SetRunningEngineTUN(false)
		ClearCapturedFamilies()
	})
	for _, tc := range []struct {
		name                   string
		ipv4, ipv6             bool
		captured4, captured6   bool
		running, discoveryPool bool
		want                   string
	}{
		{"IPv6 on but captured only over IPv4", true, true, true, false, false, false, "tcp4"},
		{"IPv4 on but captured only over IPv6", true, true, false, true, false, false, "tcp6"},
		{"both captured", true, true, true, true, false, false, ""},
		{"IPv6 only, both captured", false, true, true, true, false, false, "tcp6"},
		{"IPv4 only, both captured", true, false, true, true, false, false, "tcp4"},
		{"TUN whatever the capture", true, true, false, true, true, false, "tcp4"},
		{"the Discovery pool's config follows the main capture", true, true, true, false, false, true, "tcp4"},
	} {
		SetRunningEngineTUN(tc.running)
		SetCapturedFamilies(tc.captured4, tc.captured6)
		main := NewConfig()
		main.Queue.IPv4Enabled, main.Queue.IPv6Enabled = tc.ipv4, tc.ipv6
		cfg := &main
		if tc.discoveryPool {
			cfg = main.Clone()
			cfg.Queue.IsDiscovery = true
			cfg.System.Tables.SkipSetup = true
		}
		if got := cfg.HandledNetwork(); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	ClearCapturedFamilies()
	SetRunningEngineTUN(false)
	cfg := NewConfig()
	cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled = true, true
	if got := cfg.HandledNetwork(); got != "" {
		t.Errorf("with nothing published the switches decide: %q, want %q", got, "")
	}
}
