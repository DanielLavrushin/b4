package tun

import (
	"strings"
	"testing"
	"time"
)

func TestExtractField(t *testing.T) {
	cases := []struct {
		name    string
		line    string
		keyword string
		want    string
	}{
		{"gateway present", "default via 94.189.76.193 dev eth0", "via", "94.189.76.193"},
		{"dev present", "default via 1.2.3.4 dev eth0 src 10.0.0.1", "dev", "eth0"},
		{"src present", "default via 1.2.3.4 dev eth0 src 10.0.0.1", "src", "10.0.0.1"},
		{"keyword missing", "default dev ppp0", "via", ""},
		{"src missing", "default via 1.2.3.4 dev eth0", "src", ""},
		{"keyword at end", "default via", "via", ""},
		{"empty line", "", "via", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := extractField(c.line, c.keyword); got != c.want {
				t.Errorf("extractField(%q, %q) = %q, want %q", c.line, c.keyword, got, c.want)
			}
		})
	}
}

func TestExtractGateway(t *testing.T) {
	cases := []struct {
		name string
		line string
		want string
	}{
		{"via present", "default via 94.189.76.193 dev eth0", "94.189.76.193"},
		{"via with src", "default via 1.2.3.4 dev eth0 src 10.0.0.1", "1.2.3.4"},
		{"point-to-point no gateway", "default dev ppp0", ""},
		{"empty", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := extractGateway(c.line); got != c.want {
				t.Errorf("extractGateway(%q) = %q, want %q", c.line, got, c.want)
			}
		})
	}
}

func TestRecheckBeforeStartDoesNotBlock(t *testing.T) {
	done := make(chan struct{})
	go func() {
		(&Engine{}).Recheck()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Recheck blocked on an engine that never started")
	}
}

func TestIPTablesBinaryFallsBackToLegacyOnlyWhenPlainCannotReachTheKernel(t *testing.T) {
	saved := iptablesReachable
	t.Cleanup(func() {
		iptablesReachable = saved
		iptablesChoice.Clear()
	})
	cases := []struct {
		name      string
		reachable map[string]bool
		want      string
	}{
		{"plain works", map[string]bool{"iptables": true, "iptables-legacy": true}, "iptables"},
		{"only legacy works", map[string]bool{"iptables-legacy": true}, "iptables-legacy"},
		{"neither works", map[string]bool{}, "iptables"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			iptablesChoice.Clear()
			probes := 0
			iptablesReachable = func(bin string) bool {
				probes++
				return c.reachable[bin]
			}
			if got := iptablesBinary("iptables"); got != c.want {
				t.Fatalf("iptablesBinary = %q, want %q", got, c.want)
			}
			if got := IPTablesBinary(); got != c.want {
				t.Fatalf("IPTablesBinary = %q, want %q", got, c.want)
			}
			before := probes
			iptablesBinary("iptables")
			if probes != before {
				t.Fatalf("the choice was probed again (%d probes, then %d)", before, probes)
			}
		})
	}
	iptablesChoice.Clear()
	if got := IPTablesBinary(); got != "iptables" {
		t.Fatalf("IPTablesBinary before any probe = %q, want iptables", got)
	}
}

func TestIPTablesCommandsRunTheChosenBinary(t *testing.T) {
	t.Cleanup(iptablesChoice.Clear)
	iptablesChoice.Clear()
	iptablesChoice.Store("iptables", "iptables-legacy")
	iptablesChoice.Store("ip6tables", "ip6tables")

	cases := []struct {
		args []string
		bin  string
	}{
		{[]string{"iptables", "-t", "mangle", "-F", tunCaptureChain}, "iptables-legacy"},
		{[]string{"ip6tables", "-t", "mangle", "-F", tunCaptureChain}, "ip6tables"},
		{[]string{"ip", "route", "show"}, "ip"},
	}
	for _, c := range cases {
		args := append([]string(nil), c.args...)
		got := iptablesArgv(args)
		if got[0] != c.bin {
			t.Errorf("%v runs %q, want %q", c.args, got[0], c.bin)
		}
		if tail := got[len(got)-(len(c.args)-1):]; strings.Join(tail, " ") != strings.Join(c.args[1:], " ") {
			t.Errorf("%v ends with %v, want %v", c.args, tail, c.args[1:])
		}
		if args[0] != c.args[0] {
			t.Errorf("the caller's argv changed to %v", args)
		}
	}
}
