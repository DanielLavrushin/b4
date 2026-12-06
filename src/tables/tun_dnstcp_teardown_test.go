package tables

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func holdTUNDNSTCPLock(t *testing.T, held *bool) {
	t.Helper()
	inner := run
	run = func(args ...string) (string, error) {
		if len(args) > 2 && args[0] == "ip" && slices.Contains(args, "rule") && slices.Contains(args, "del") {
			return "RTNETLINK answers: No such file or directory", errors.New("exit status 2")
		}
		if *held && len(args) > 0 && isIPTablesBinary(args[0]) {
			return "Another app is currently holding the xtables lock.", errors.New("exit status 4")
		}
		return inner(args...)
	}
	t.Cleanup(func() { run = inner })
}

func holdTUNNftMutations(t *testing.T, s *tunNftStub, held bool) {
	t.Helper()
	guard := "if [ -s \"$d/hold\" ] && [ \"$1\" != list ]; then printf 'Error: Could not process rule: Device or resource busy\\n' >&2; exit 1; fi\nmissing() {"
	script := strings.Replace(tunDNSTCPNftScript, "missing() {", guard, 1)
	if err := os.WriteFile(filepath.Join(s.dir, "nft"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	var mark []byte
	if held {
		mark = []byte("hold\n")
	}
	if err := os.WriteFile(filepath.Join(s.dir, "hold"), mark, 0o644); err != nil {
		t.Fatal(err)
	}
}

func tunDNSTCPLeftover(h *goldenHost) []string {
	var left []string
	for _, bin := range []string{backendIPTables, backendIP6Tables} {
		for _, rule := range goldenIptRules(h, bin, "nat", dnsTCPChainName) {
			left = append(left, bin+" "+dnsTCPChainName+" "+rule)
		}
		for _, hook := range []string{"PREROUTING", "OUTPUT"} {
			for _, rule := range goldenIptRules(h, bin, "nat", hook) {
				if strings.HasSuffix(rule, "-j "+dnsTCPChainName) {
					left = append(left, bin+" "+hook+" "+rule)
				}
			}
		}
	}
	return left
}

func tunDNSTCPDisableUnderAHeldLock(t *testing.T) (*goldenHost, *config.Config, *config.Config, *bool) {
	t.Helper()
	h, cfg := tunDNSTCPRig(t, backendIPTables)
	cfg.Queue.IPv6Enabled = true
	SetDNSTCPListenerReady(true, true)
	if err := RefreshTUNFirewall(cfg); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	held := new(bool)
	*held = true
	holdTUNDNSTCPLock(t, held)

	c := *cfg
	next := &c
	next.System.DNS.TCPDisabled = true
	SetDNSTCPListenerReady(false, false)
	_ = RefreshTUNFirewall(next)
	if len(tunDNSTCPLeftover(h)) == 0 {
		t.Fatal("the held lock let the teardown through, so this test proves nothing")
	}
	return h, cfg, next, held
}

func TestTUNDNSOverTCPRedirectLeftByATeardownUnderAHeldLockIsRemovedOnceItIsFree(t *testing.T) {
	t.Run("by the monitor", func(t *testing.T) {
		h, _, next, held := tunDNSTCPDisableUnderAHeldLock(t)
		m := tunDNSTCPMonitor(next, backendIPTables)
		for i := 0; i < 2; i++ {
			m.tick(false)
		}
		*held = false
		m.tick(false)
		if left := tunDNSTCPLeftover(h); len(left) > 0 {
			t.Fatalf("DNS over TCP was turned off under a held lock and the monitor ran with the lock free, yet the redirect to the stopped listener stays: %q", left)
		}
		h.take()
		m.tick(false)
		for _, line := range h.take() {
			if strings.Contains(line, dnsTCPChainName) {
				t.Fatalf("the monitor kept touching %s after the leftover was gone: %s", dnsTCPChainName, line)
			}
		}
	})

	t.Run("at stop", func(t *testing.T) {
		h, _, next, held := tunDNSTCPDisableUnderAHeldLock(t)
		*held = false
		ClearTUNFirewallAtStop(next)
		if left := tunDNSTCPLeftover(h); len(left) > 0 {
			t.Fatalf("DNS over TCP was turned off under a held lock and b4 stopped with the lock free, yet the redirect to the stopped listener stays: %q", left)
		}
	})

	t.Run("turned back on before the lock came free", func(t *testing.T) {
		h, cfg, next, held := tunDNSTCPDisableUnderAHeldLock(t)
		tunDNSTCPMonitor(next, backendIPTables).tick(false)
		*held = false
		SetDNSTCPListenerReady(true, true)
		if err := RefreshTUNFirewall(cfg); err != nil {
			t.Fatalf("refresh: %v", err)
		}
		m := tunDNSTCPMonitor(cfg, backendIPTables)
		before, _ := RulesRestores()
		for i := 0; i < 2; i++ {
			m.tick(false)
		}
		if after, _ := RulesRestores(); after != before {
			t.Errorf("the retried removal took down the redirect DNS over TCP was turned back on for, and the monitor restored it %d times", after-before)
		}
		if got, want := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(cfg, 5453); !slices.Equal(got, want) {
			t.Fatalf("after DNS over TCP was turned back on, %s = %q, want %q", dnsTCPChainName, got, want)
		}
		jump := goldenIptCanon(dnsTCPJumpSpec())
		for _, hook := range []string{"PREROUTING", "OUTPUT"} {
			if rules := goldenIptRules(h, backendIPTables, "nat", hook); !slices.Equal(rules, []string{jump}) {
				t.Errorf("after DNS over TCP was turned back on, nat %s = %q, want one jump %q", hook, rules, jump)
			}
		}
	})
}

func TestTUNDNSOverTCPPortChangeUnderAHeldLockLeavesNoRedirectToTheOldPort(t *testing.T) {
	h, cfg := tunDNSTCPRig(t, backendIPTables)
	if err := RefreshTUNFirewall(cfg); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	held := true
	holdTUNDNSTCPLock(t, &held)

	c := *cfg
	next := &c
	next.System.DNS.TCPPort = 5454
	if err := RefreshTUNFirewall(next); err == nil {
		t.Fatal("a redirect built under a held lock returned no error")
	}
	m := tunDNSTCPMonitor(next, backendIPTables)
	m.tick(false)
	held = false
	for i := 0; i < 2; i++ {
		m.tick(false)
	}
	if got, want := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(next, 5454); !slices.Equal(got, want) {
		t.Fatalf("after the lock came free and the monitor ran, %s = %q, want %q: a redirect to the old port ahead of the new one sends DNS over TCP to a closed port", dnsTCPChainName, got, want)
	}
}

func TestTUNDNSOverTCPNftTableLeftByAFailedDeleteIsRemovedOnceNftAnswers(t *testing.T) {
	for _, tc := range []struct {
		name string
		free func(t *testing.T, nft *tunNftStub, cfg *config.Config)
	}{
		{"by the monitor", func(t *testing.T, nft *tunNftStub, cfg *config.Config) {
			m := tunDNSTCPMonitor(cfg, backendNFTables)
			holdTUNNftMutations(t, nft, true)
			m.tick(false)
			holdTUNNftMutations(t, nft, false)
			m.tick(false)
			if nft.table("ip", nftDNSTCPTableName) || nft.table("ip6", nftDNSTCPTableName6) {
				t.Fatal("DNS over TCP was turned off while nft refused deletes and the monitor ran once nft answered, yet the DNS over TCP tables stay")
			}
			nft.take()
			m.tick(false)
			for _, line := range nft.take() {
				if line == "list tables" || strings.Contains(line, nftDNSTCPTableName) {
					t.Fatalf("the monitor kept probing the DNS over TCP tables after the leftover was gone: %s", line)
				}
			}
		}},
		{"at stop", func(t *testing.T, nft *tunNftStub, cfg *config.Config) {
			holdTUNNftMutations(t, nft, false)
			ClearTUNFirewallAtStop(cfg)
			if nft.table("ip", nftDNSTCPTableName) || nft.table("ip6", nftDNSTCPTableName6) {
				t.Fatal("DNS over TCP was turned off while nft refused deletes and b4 stopped once nft answered, yet the DNS over TCP tables stay")
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, cfg := tunDNSTCPRig(t, backendNFTables)
			nft := newTUNNftStub(t)
			held := false
			holdTUNDNSTCPLock(t, &held)
			cfg.Queue.IPv6Enabled = true
			SetDNSTCPListenerReady(true, true)
			if err := RefreshTUNFirewall(cfg); err != nil {
				t.Fatalf("refresh: %v", err)
			}
			holdTUNNftMutations(t, nft, true)

			c := *cfg
			next := &c
			next.System.DNS.TCPDisabled = true
			SetDNSTCPListenerReady(false, false)
			_ = RefreshTUNFirewall(next)
			if !nft.table("ip", nftDNSTCPTableName) {
				t.Fatal("nft deleted the table despite the hold, so this test proves nothing")
			}
			tc.free(t, nft, next)
		})
	}
}

func TestTUNDNSOverTCPRedirectLeftUnderAHeldLockGoesAfterTheEngineMovesToNftables(t *testing.T) {
	h, cfg := tunDNSTCPRig(t, backendIPTables)
	nft := newTUNNftStub(t)
	if err := RefreshTUNFirewall(cfg); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	held := true
	holdTUNDNSTCPLock(t, &held)
	off := *cfg
	off.System.DNS.TCPDisabled = true
	SetDNSTCPListenerReady(false, false)
	_ = RefreshTUNFirewall(&off)
	on := *cfg
	on.System.Tables.Engine = backendNFTables
	SetDNSTCPListenerReady(true, false)
	if err := RefreshTUNFirewall(&on); err != nil {
		t.Fatalf("refresh on nftables: %v", err)
	}
	held = false
	nft.take()
	tunDNSTCPMonitor(&on, backendIPTables).tick(false)
	if left := tunDNSTCPLeftover(h); len(left) > 0 {
		t.Fatalf("DNS over TCP moved to nftables before the lock came free, yet the iptables redirect stays: %q", left)
	}
	if muts := nftMutations(nft.take()); len(muts) > 0 {
		t.Fatalf("removing the iptables leftover touched the live nftables redirect: %q", muts)
	}
}
