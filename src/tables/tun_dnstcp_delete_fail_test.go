package tables

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestTUNDNSOverTCPPortChangeWhoseOldRedirectFailsToDeleteForANonLockReasonIsRemovedLater(t *testing.T) {
	h, cfg := tunDNSTCPRig(t, backendIPTables)
	if err := RefreshTUNFirewall(cfg); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	held := false
	holdTUNDNSTCPLock(t, &held)
	failing := true
	inner := run
	run = func(args ...string) (string, error) {
		if failing && len(args) > 0 && isIPTablesBinary(args[0]) {
			if i := slices.Index(args, "-D"); i >= 0 && i+1 < len(args) && args[i+1] == dnsTCPChainName {
				return "iptables: Memory allocation problem.", errors.New("exit status 1")
			}
		}
		return inner(args...)
	}
	t.Cleanup(func() { run = inner })

	c := *cfg
	next := &c
	next.System.DNS.TCPPort = 5454
	if err := RefreshTUNFirewall(next); err != nil {
		t.Fatalf("refresh to port 5454: %v", err)
	}
	if got := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName); !slices.Contains(got, goldenIptCanon(dnsTCPRedirectSpec(5453))) {
		t.Fatalf("the failing delete removed the redirect to 5453 anyway, so this test proves nothing: %q", got)
	}
	m := tunDNSTCPMonitor(next, backendIPTables)
	m.tick(false)
	if got := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName); !slices.Contains(got, goldenIptCanon(dnsTCPRedirectSpec(5453))) {
		t.Fatalf("a monitor tick removed the redirect to 5453 while its delete still failed: %q", got)
	}
	failing = false
	for i := 0; i < 2; i++ {
		m.tick(false)
	}
	if got, want := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(next, 5454); !slices.Equal(got, want) {
		t.Fatalf("after a delete that failed for lack of memory came free and the monitor ran, %s = %q, want %q: a redirect to the old port ahead of the new one sends DNS over TCP to a closed port", dnsTCPChainName, got, want)
	}
	h.take()
	m.tick(false)
	if muts := iptMutations(h.take()); len(muts) > 0 {
		t.Fatalf("the monitor kept deleting after the redirect to the old port was gone: %q", muts)
	}
}

func TestDelAllCountsARuleAsGoneOnlyWhenIptablesSaysItIsAbsent(t *testing.T) {
	inner := run
	t.Cleanup(func() { run = inner })
	for _, tc := range []struct {
		out  string
		err  error
		gone bool
	}{
		{"iptables: Bad rule (does a matching rule exist in that chain?).", errors.New("exit status 1"), true},
		{"iptables: No chain/target/match by that name.", errors.New("exit status 1"), true},
		{"iptables v1.8.11 (nf_tables): Chain 'B4_DNSTCP' does not exist", errors.New("exit status 2"), true},
		{"iptables v1.4.21: can't initialize iptables table `nat': Table does not exist (do you need to insmod?)", errors.New("exit status 3"), true},
		{"iptables: Memory allocation problem.", errors.New("exit status 1"), false},
		{"iptables: Invalid argument. Run `dmesg' for more information.", errors.New("exit status 1"), false},
		{"Another app is currently holding the xtables lock. Perhaps you want to use the -w option?", errors.New("exit status 4"), false},
		{"", fmt.Errorf("command [iptables -D] gave up after 15s: %w", context.DeadlineExceeded), false},
		{"", errors.New("command [iptables -D] failed: fork/exec /usr/sbin/iptables: cannot allocate memory"), false},
	} {
		calls := 0
		run = func(args ...string) (string, error) {
			calls++
			return tc.out, tc.err
		}
		gone := (&IPTablesManager{}).delAll(backendIPTables, "nat", dnsTCPChainName, dnsTCPRedirectSpec(5453))
		if gone != tc.gone || calls != 1 {
			t.Errorf("delAll after %q (%v) = %v in %d calls, want %v in one call", tc.out, tc.err, gone, calls, tc.gone)
		}
	}
}
