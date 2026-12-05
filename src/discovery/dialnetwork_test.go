package discovery

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

func suiteWithQueue(ipVersion string, v4, v6 bool) *DiscoverySuite {
	return &DiscoverySuite{
		ipVersion: ipVersion,
		cfg: &config.Config{
			Queue: config.QueueConfig{IPv4Enabled: v4, IPv6Enabled: v6},
		},
	}
}

func TestDialNetworkFollowsQueueFamilies(t *testing.T) {
	tests := []struct {
		name      string
		ipVersion string
		v4, v6    bool
		want      string
	}{
		{"explicit ipv4 wins over queue", "ipv4", false, true, "tcp4"},
		{"explicit ipv6 wins over queue", "ipv6", true, false, "tcp6"},
		{"auto with default queue pins ipv4", "auto", true, false, "tcp4"},
		{"auto with ipv6-only queue pins ipv6", "auto", false, true, "tcp6"},
		{"auto with dual-stack queue stays unforced", "auto", true, true, ""},
		{"auto with no family enabled stays unforced", "auto", false, false, ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ds := suiteWithQueue(tc.ipVersion, tc.v4, tc.v6)
			if got := ds.dialNetwork(); got != tc.want {
				t.Fatalf("dialNetwork() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDiscoveryProbesTheFamilyTheMainRulesCapture(t *testing.T) {
	t.Cleanup(config.ClearCapturedFamilies)
	for _, tc := range []struct {
		name                 string
		v4, v6               bool
		ipVersion            string
		captured4, captured6 bool
		dial, lookup         string
	}{
		{"IPv6 on but captured only over IPv4", true, true, "auto", true, false, "tcp4", "ip4"},
		{"IPv4 on but captured only over IPv6", true, true, "auto", false, true, "tcp6", "ip6"},
		{"both captured", true, true, "auto", true, true, "", "ip4"},
		{"an explicit IP version wins over the capture", true, true, "ipv6", true, false, "tcp6", "ip6"},
		{"no family switched on stays unforced", false, false, "auto", true, false, "", "ip4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config.SetCapturedFamilies(tc.captured4, tc.captured6)
			main := config.NewConfig()
			main.Queue.IPv4Enabled, main.Queue.IPv6Enabled = tc.v4, tc.v6
			pool := discoveryPoolConfig(&main, 537, 1, 0x100000, 0x200000)

			ds := &DiscoverySuite{ipVersion: tc.ipVersion, cfg: pool}
			if got := ds.dialNetwork(); got != tc.dial {
				t.Errorf("dialNetwork() = %q, want %q", got, tc.dial)
			}
			p := &DNSProber{ipVersion: tc.ipVersion, cfg: pool}
			if got := p.ipNetwork(); got != tc.lookup {
				t.Errorf("ipNetwork() = %q, want %q", got, tc.lookup)
			}
		})
	}
}

func TestDialNetworkWithoutConfigStaysUnforced(t *testing.T) {
	ds := &DiscoverySuite{ipVersion: "auto"}
	if got := ds.dialNetwork(); got != "" {
		t.Fatalf("dialNetwork() = %q, want %q", got, "")
	}
}

func TestDialContextOverridesRequestedFamily(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no IPv4 loopback available: %v", err)
	}
	defer ln.Close()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()

	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}

	ds := suiteWithQueue("auto", true, false)
	dial := ds.dialContext(2*time.Second, "blocked.example", "127.0.0.1")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	conn, err := dial(ctx, "tcp6", net.JoinHostPort("blocked.example", port))
	if err != nil {
		t.Fatalf("dial with forced tcp4 failed: %v", err)
	}
	defer conn.Close()

	if _, ok := conn.RemoteAddr().(*net.TCPAddr); !ok {
		t.Fatalf("unexpected remote addr type %T", conn.RemoteAddr())
	}
	if got := conn.RemoteAddr().(*net.TCPAddr).IP.To4(); got == nil {
		t.Fatalf("expected IPv4 remote addr, got %s", conn.RemoteAddr())
	}
}
