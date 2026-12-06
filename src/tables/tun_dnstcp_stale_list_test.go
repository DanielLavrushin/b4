package tables

import (
	"errors"
	"slices"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

type tunDNSTCPDeleteRig struct {
	h             *goldenHost
	last          *config.Config
	logged        *lockedBuffer
	held, refused bool
	listings      int
}

func tunDNSTCPPortsChangedWhileDeletesFail(t *testing.T) *tunDNSTCPDeleteRig {
	t.Helper()
	h, cfg := tunDNSTCPRig(t, backendIPTables)
	if err := RefreshTUNFirewall(cfg); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	r := &tunDNSTCPDeleteRig{h: h, refused: true}
	holdTUNDNSTCPLock(t, &r.held)
	inner := run
	run = func(args ...string) (string, error) {
		if len(args) > 0 && isIPTablesBinary(args[0]) {
			if slices.Contains(args, "-S") && args[len(args)-1] == dnsTCPChainName {
				r.listings++
			}
			if r.refused && slices.ContainsFunc(args, func(a string) bool { return a == "-D" || a == "-F" || a == "-X" }) {
				return "Another app is currently holding the xtables lock.", errors.New("exit status 4")
			}
		}
		return inner(args...)
	}
	t.Cleanup(func() { run = inner })
	r.logged = captureTablesLog(t)

	for _, port := range []int{5454, 5455, 5454, 5455} {
		c := *cfg
		c.System.DNS.TCPPort = port
		r.last = &c
		if err := RefreshTUNFirewall(r.last); err != nil {
			t.Fatalf("refresh to port %d: %v", port, err)
		}
	}
	if n := logLinesWith(r.logged.String(), "could not be removed yet"); n != 3 {
		t.Errorf("the redirects to 5453, 5454 and 5455 each failed to go, yet %d warnings were logged, want one per redirect left behind", n)
	}
	return r
}

func TestTUNDNSOverTCPPortChangedTwiceWhileDeletesFailLeavesOnlyTheLastPort(t *testing.T) {
	r := tunDNSTCPPortsChangedWhileDeletesFail(t)
	r.refused = false
	m := tunDNSTCPMonitor(r.last, backendIPTables)
	for i := 0; i < 3; i++ {
		m.tick(false)
	}
	if got, want := goldenIptRules(r.h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(r.last, 5455); !slices.Equal(got, want) {
		t.Fatalf("after the deletes came free and the monitor ran, %s = %q, want %q: a redirect to an earlier port ahead of the live one sends DNS over TCP to a closed port", dnsTCPChainName, got, want)
	}
}

func TestTUNDNSOverTCPStopUnderAHeldLockWaitsOnceForAllTheRedirectsLeftBehind(t *testing.T) {
	r := tunDNSTCPPortsChangedWhileDeletesFail(t)
	r.held, r.listings = true, 0
	ClearTUNFirewallAtStop(r.last)
	if r.listings != 2 {
		t.Errorf("b4 stopped under a held lock with three redirects waiting for removal and listed %s %d times, want twice: once for the live redirect and once for the waiting ones, since every listing can wait out the lock", dnsTCPChainName, r.listings)
	}
	ClearTUNFirewallAtStop(r.last)
	if n := logLinesWith(r.logged.String(), "redirect (IPv4) could not be removed"); n != 1 {
		t.Errorf("b4 stopped twice with redirects it could not remove and logged %d warnings about them, want one: the first stop gives up on them", n)
	}
}

func TestTUNDNSOverTCPRedirectsLeftOnBothEnginesWhileDeletesFailAreAllRemoved(t *testing.T) {
	for _, tc := range []struct {
		name string
		free func(cfg *config.Config)
	}{
		{"by the monitor", func(cfg *config.Config) {
			m := tunDNSTCPMonitor(cfg, backendNFTables)
			for i := 0; i < 2; i++ {
				m.tick(false)
			}
		}},
		{"at stop", func(cfg *config.Config) { ClearTUNFirewallAtStop(cfg) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			holdTUNNftMutations(t, nft, true)
			offNft := on
			offNft.System.DNS.TCPDisabled = true
			SetDNSTCPListenerReady(false, false)
			_ = RefreshTUNFirewall(&offNft)
			if len(tunDNSTCPLeftover(h)) == 0 || !nft.table("ip", nftDNSTCPTableName) {
				t.Fatal("a held lock let a teardown through, so this test proves nothing")
			}

			held = false
			holdTUNNftMutations(t, nft, false)
			tc.free(&offNft)
			if left := tunDNSTCPLeftover(h); len(left) > 0 {
				t.Errorf("DNS over TCP was turned off on iptables and then on nftables while both refused deletes, and the iptables redirect stays: %q", left)
			}
			if nft.table("ip", nftDNSTCPTableName) {
				t.Errorf("DNS over TCP was turned off on iptables and then on nftables while both refused deletes, and the nftables table %s stays", nftDNSTCPTableName)
			}
		})
	}
}
