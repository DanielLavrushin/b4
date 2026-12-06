package tables

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func failTUNMSSRestore(t *testing.T, cfg *config.Config) *int {
	t.Helper()
	c := *cfg
	c.Queue.MSSClamp.Enabled = true
	c.Queue.MSSClamp.Size = 1360
	mssApplied.Store(&c)
	mssAppliedRules.Store(1)
	refused := new(int)
	inner := run
	run = func(args ...string) (string, error) {
		if len(args) > 0 && isIPTablesBinary(args[0]) && slices.Contains(args, "TCPMSS") && (slices.Contains(args, "-I") || slices.Contains(args, "-A")) {
			*refused++
			return "iptables: No chain/target/match by that name.", errors.New("exit status 1")
		}
		return inner(args...)
	}
	t.Cleanup(func() {
		run = inner
		mssApplied.Store(nil)
		mssAppliedRules.Store(0)
	})
	return refused
}

func TestTUNMonitorRemovesADNSOverTCPRedirectLeftBehindWhileAnotherRuleFailsToRestore(t *testing.T) {
	tick := func(t *testing.T, m *Monitor, refused *int, n int) {
		t.Helper()
		before := *refused
		for i := 0; i < n; i++ {
			m.tick(false)
		}
		if *refused-before < n {
			t.Fatalf("the MSS clamp restore failed %d times in %d ticks, so the monitor never took the failed-check path and this test proves nothing", *refused-before, n)
		}
	}

	t.Run("removed once the lock is free", func(t *testing.T) {
		h, _, next, held := tunDNSTCPDisableUnderAHeldLock(t)
		*held = false
		refused := failTUNMSSRestore(t, next)
		tick(t, tunDNSTCPMonitor(next, backendIPTables), refused, 2)
		if left := tunDNSTCPLeftover(h); len(left) > 0 {
			t.Fatalf("DNS over TCP was turned off under a held lock, the lock came free and the MSS clamp kept failing to restore, yet the redirect to the stopped listener stays: %q", left)
		}
	})

	t.Run("left alone after skip_setup was switched on", func(t *testing.T) {
		h, _, next, held := tunDNSTCPDisableUnderAHeldLock(t)
		*held = false
		refused := failTUNMSSRestore(t, next)
		skipped := *next
		skipped.System.Tables.SkipSetup = true
		h.take()
		tick(t, tunDNSTCPMonitor(&skipped, backendIPTables), refused, 2)
		for _, line := range h.take() {
			if strings.Contains(line, dnsTCPChainName) {
				t.Fatalf("skip_setup was switched on and the monitor still touched %s: %s", dnsTCPChainName, line)
			}
		}
	})
}
