package tables

import (
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func netnsDNSTCPConfig(t *testing.T, trusted ...string) *config.Config {
	t.Helper()
	c := config.NewConfig()
	cfg := &c
	cfg.Queue.IPv4Enabled = true
	cfg.Queue.IPv6Enabled = true
	cfg.Queue.Threads = 1
	cfg.Queue.Mark = 0x8000
	cfg.System.Tables.Engine = backendIPTables
	cfg.System.Tables.SkipSetup = false
	stripECHOnly(t, cfg)
	cfg.System.DNS.TrustedInterfaces = trusted
	return cfg
}

func netnsDNSTCPLines(t *testing.T, bin, prefix string) []string {
	t.Helper()
	out, err := run(bin, "-w", "-t", "nat", "-S")
	if err != nil {
		t.Fatalf("%s -t nat -S: %v %s", bin, err, out)
	}
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); strings.Contains(l, dnsTCPChainName) && strings.HasPrefix(l, prefix) {
			lines = append(lines, l)
		}
	}
	slices.Sort(lines)
	return lines
}

func TestNetnsTheTrustedDNSJumpsAreReadAndRemovedThroughTheRealListing(t *testing.T) {
	netnsRequire(t)
	_, _ = run("ip", "link", "set", "lo", "up")
	routeEngine = nil
	defer func() { routeEngine = nil }()

	empty := netnsDNSTCPConfig(t)
	list := netnsDNSTCPConfig(t, "br0", "lan.20")
	defer func() { _ = ClearRules(list) }()
	bins := []string{backendIPTables, backendIP6Tables}
	unscoped := "-A PREROUTING -p tcp -m tcp --dport 53 -j B4_DNSTCP"
	listed := []string{
		"-A PREROUTING -i br0 -p tcp -m tcp --dport 53 -j B4_DNSTCP",
		"-A PREROUTING -i lan.20 -p tcp -m tcp --dport 53 -j B4_DNSTCP",
	}
	expect := func(step string, want []string) {
		t.Helper()
		for _, bin := range bins {
			if got := netnsDNSTCPLines(t, bin, "-A PREROUTING "); !slices.Equal(got, want) {
				t.Errorf("%s: %s nat PREROUTING = %q, want %q", step, bin, got, want)
			}
		}
	}
	addStale := func() {
		t.Helper()
		for _, bin := range bins {
			if _, err := run(bin, "-w", "-t", "nat", "-I", "PREROUTING", "-i", "old0", "-p", "tcp", "--dport", "53", "-j", dnsTCPChainName); err != nil {
				t.Fatalf("%s: inserting a stale jump: %v", bin, err)
			}
		}
	}

	if err := AddRules(empty); err != nil {
		t.Fatalf("AddRules with an empty list: %v", err)
	}
	expect("empty list", []string{unscoped})

	if err := AddRules(list); err != nil {
		t.Fatalf("AddRules with a list over the empty list's rules: %v", err)
	}
	expect("list applied without a clear", listed)
	for _, bin := range bins {
		got, err := iptDNSTCPIngressIfaces(bin)
		slices.Sort(got)
		if err != nil || !slices.Equal(got, []string{"br0", "lan.20"}) {
			t.Errorf("%s: the interfaces read from the real listing = %q, %v; want [br0 lan.20]", bin, got, err)
		}
	}

	addStale()
	if err := AddRules(list); err != nil {
		t.Fatalf("AddRules over a stale jump: %v", err)
	}
	expect("re-apply over a stale jump", listed)

	addStale()
	if err := ClearRules(list); err != nil {
		t.Fatalf("ClearRules: %v", err)
	}
	for _, bin := range bins {
		if left := netnsDNSTCPLines(t, bin, ""); len(left) > 0 {
			t.Errorf("%s keeps %q after Clear with a stale jump", bin, left)
		}
	}
}
