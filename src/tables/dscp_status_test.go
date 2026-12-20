package tables

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

func dscpStatusRow(t *testing.T, st DSCPState, id string) DSCPSetState {
	t.Helper()
	for _, row := range st.Sets {
		if row.ID == id {
			return row
		}
	}
	t.Fatalf("no status row for set %s in %+v", id, st.Sets)
	return DSCPSetState{}
}

func TestSetDSCPStatusIptables(t *testing.T) {
	h, _ := dscpLearnIptSetup(t, backendIPTables, backendIP6Tables)
	h.probeErr[backendIP6Tables] = errors.New("ip6tables rejected the set match, which needs the xt_set kernel module and the iptables set extension (exit status 2)")
	a := dscpPlanTestSet("a", 31, "10.0.0.0/8", "10.1.0.0/16", "fd00::/16", "not-an-address")
	proxy := dscpPlanTestSet("proxy", 6, "10.2.0.0/16")
	proxy.Routing.Enabled = true
	proxy.Routing.Mode = config.RoutingModeProxy
	only6 := dscpPlanTestSet("only6", 25, "10.3.0.0/16", "fd03::/32")
	only6.Targets.IPVersion = "6"
	off := dscpPlanTestSet("off", 12, "10.4.0.0/16")
	off.DSCP.Enabled = false
	disabled := dscpPlanTestSet("disabled", 14, "10.5.0.0/16")
	disabled.Enabled = false
	cfg := dscpIptTestConfig(7, true, nil, a, proxy, only6, off, disabled)
	dscpLearnApply(t, cfg, backendIPTables)
	dscpLearnStart()
	dscpLearnWaitAll(t, DSCPLearn(cfg, a, dscpLearnIPs("203.0.113.10", "203.0.113.11"), false))
	dscpLearnWaitAll(t, DSCPLearn(cfg, a, dscpLearnIPs("203.0.113.12"), true))

	st := DSCPStatus(cfg)
	if st.Backend != backendIPTables || st.Pending || st.SkipSetup {
		t.Errorf("backend %q, pending %v, skip_setup %v", st.Backend, st.Pending, st.SkipSetup)
	}
	if len(st.Incapable) != 1 || !strings.Contains(st.Incapable[backendIP6Tables], "xt_set") {
		t.Errorf("incapable = %v, want only %s naming xt_set", st.Incapable, backendIP6Tables)
	}
	if len(st.Sets) != 3 {
		t.Fatalf("rows = %+v, want one per enabled set with DSCP on", st.Sets)
	}
	if got := dscpStatusRow(t, st, "a"); got != (DSCPSetState{ID: "a", Name: "a", Value: 31, Applied: true, Static: 3, LearnedDNS: 2, LearnedTLS: 1}) {
		t.Errorf("row a = %+v", got)
	}
	if got := dscpStatusRow(t, st, "proxy"); got != (DSCPSetState{ID: "proxy", Name: "proxy", Value: 6, Refusal: config.DSCPRefusedRoutingProxy}) {
		t.Errorf("a refused set must report only its value and reason, got %+v", got)
	}
	if got := dscpStatusRow(t, st, "only6"); got.Applied || got.Static != 1 || got.Refusal != "" {
		t.Errorf("an IPv6-only set behind an ip6tables without ipset support must read as not applied with one static entry, got %+v", got)
	}

	next := cfg.Clone()
	next.Sets[0].DSCP.Value = 32
	if got := dscpStatusRow(t, DSCPStatus(next), "a"); got.Applied || got.Value != 32 {
		t.Errorf("a value the firewall does not carry yet must read as not applied, got %+v", got)
	}

	grown := cfg.Clone()
	grown.Sets[0].Targets.IpsToMatch = append(grown.Sets[0].Targets.IpsToMatch, "192.0.2.0/24")
	if got := dscpStatusRow(t, DSCPStatus(grown), "a"); got.Applied || got.Value != 31 {
		t.Errorf("targets the firewall does not carry yet must read as not applied, even with the same value, got %+v", got)
	}
	dscpLearnApply(t, grown, backendIPTables)
	if got := dscpStatusRow(t, DSCPStatus(grown), "a"); !got.Applied || got.Static != 4 {
		t.Errorf("once the firewall carries the new targets the set must read as applied again, got %+v", got)
	}
}

func TestSetDSCPStatusShowsACompanionUnderItsProducer(t *testing.T) {
	dscpLearnNftSetup(t)
	video := dscpPlanTestSet("video", 10, "10.1.2.0/24")
	video.Targets.SNIDomains = []string{"googlevideo.com"}
	video.Targets.DomainsToMatch = []string{"googlevideo.com"}
	video.TCP.IPBlockDetect.Enabled = true
	video.TCP.IPBlockDetect.Action = "collect"
	video.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	video.TCP.WSSizeReuse.Enabled = true
	other := dscpPlanTestSet("other", 12, "10.9.0.0/16")
	cfg := dscpSyncNftConfig(config.DSCPConfig{Enabled: true, Value: 7}, video, other)
	view := cfg.WithCollectedIPs(nil)
	if view.GetSetById(config.CompanionSetID("video")) == nil {
		t.Fatal("setup: the view has no companion")
	}
	dscpLearnApply(t, view, backendNFTables)
	st := DSCPStatus(view)
	if len(st.Sets) != 2 {
		t.Fatalf("rows = %+v, want the producer and the other set, without a row for the companion", st.Sets)
	}
	if got := dscpStatusRow(t, st, "video"); !got.Applied || got.Static != 1 {
		t.Errorf("the producer's row must read as applied with the moved address counted, got %+v", got)
	}
	if got := dscpStatusRow(t, st, "other"); !got.Applied {
		t.Errorf("a set next to a companion must read as applied once the firewall carries the view, got %+v", got)
	}
}

func TestSetDSCPStatusNftables(t *testing.T) {
	f, _ := dscpLearnNftSetup(t)
	a := dscpPlanTestSet("a", 31, "10.1.2.0/24", "2001:db8::/32")
	cfg := dscpSyncNftConfig(config.DSCPConfig{Enabled: true, Value: 7}, a)
	dscpLearnApply(t, cfg, backendNFTables)
	st := DSCPStatus(cfg)
	if got := dscpStatusRow(t, st, "a"); st.Backend != backendNFTables || !got.Applied || got.Static != 2 || st.Incapable != nil {
		t.Errorf("backend %q, incapable %v, row %+v", st.Backend, st.Incapable, got)
	}

	stalled := cfg.Clone()
	stalled.Sets[0].DSCP.Value = 25
	f.fail = func(script string) (string, error) {
		if strings.Contains(script, "flush chain inet "+dscpNftTable+" "+dscpNftChain+"\n") {
			return "", fmt.Errorf("command [nft -f -] gave up after 15s: %w", context.DeadlineExceeded)
		}
		return "", nil
	}
	if err := applyDSCPFor(stalled, backendNFTables); err == nil {
		t.Fatal("the stalled swap must be reported")
	}
	st = DSCPStatus(stalled)
	if got := dscpStatusRow(t, st, "a"); !st.Pending || got.Applied {
		t.Errorf("a value whose rules nftables has not confirmed must read as not applied, pending %v, row %+v", st.Pending, got)
	}

	f.fail = func(script string) (string, error) {
		if strings.Contains(script, "vmap") {
			return "Error: syntax error", errors.New("command [nft -f -] failed: exit status 1 (Error: syntax error)")
		}
		return "", nil
	}
	moved := cfg.Clone()
	moved.Sets[0].DSCP.Value = 6
	if err := applyDSCPFor(moved, backendNFTables); err == nil {
		t.Fatal("the rejected per-set rules must be reported")
	}
	st = DSCPStatus(moved)
	if got := dscpStatusRow(t, st, "a"); st.Pending || got.Applied {
		t.Errorf("after the fallback to the global stamp the set must read as not applied, pending %v, row %+v", st.Pending, got)
	}
}

func TestSetDSCPStatusWithoutSetDSCP(t *testing.T) {
	resetDSCPState(t)
	if st := DSCPStatus(nil); st.Sets != nil || st.Backend != "" || st.Incapable != nil {
		t.Errorf("status of no config = %+v", st)
	}
	plain := config.NewSetConfig()
	plain.Id = "plain"
	plain.Targets.IpsToMatch = []string{"10.0.0.0/8"}
	cfg := dscpIptTestConfig(7, true, nil, &plain)
	if st := DSCPStatus(cfg); st.Sets != nil {
		t.Errorf("a config without set DSCP must list no rows, got %+v", st.Sets)
	}

	skipped := dscpIptTestConfig(7, true, nil, dscpPlanTestSet("a", 31, "10.0.0.0/8"))
	skipped.System.Tables.SkipSetup = true
	st := DSCPStatus(skipped)
	if got := dscpStatusRow(t, st, "a"); !st.SkipSetup || got.Applied || got.Static != 1 {
		t.Errorf("skip_setup %v, row %+v", st.SkipSetup, got)
	}
}

func TestDSCPSetValuesUnwritableOnlyWhenNoFamilyTakesThem(t *testing.T) {
	refused := errors.New("rejected the set match, which needs the xt_set kernel module and the iptables set extension (exit status 2)")
	for _, tc := range []struct {
		name    string
		refuse  []string
		blocked bool
	}{
		{"ipsets work", nil, false},
		{"only ip6tables refuses", []string{backendIP6Tables}, false},
		{"both refuse", []string{backendIPTables, backendIP6Tables}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := dscpLearnIptSetup(t, backendIPTables, backendIP6Tables)
			for _, bin := range tc.refuse {
				h.probeErr[bin] = refused
			}
			settled, closed := dscpSyncSettled.Load(), dscpSyncClosed.Load()
			dscpSyncClosed.Store(false)
			t.Cleanup(func() {
				dscpSyncSettled.Store(settled)
				dscpSyncClosed.Store(closed)
			})
			valued := dscpIptTestConfig(0, false, nil, dscpPlanTestSet("a", 31, "10.0.0.0/8", "fd00::/16"))
			valued.System.Tables.Engine = backendIPTables
			dscpSyncPass(valued, false, make(chan struct{}))
			if got := DSCPSetValuesUnwritable(valued, 0); got != tc.blocked {
				t.Errorf("unwritable = %v, want %v: the set editor must say a set's value is not written only when no address family can write it", got, tc.blocked)
			}
			plain := dscpIptTestConfig(0, false, nil)
			plain.System.Tables.Engine = backendIPTables
			dscpSyncPass(plain, false, make(chan struct{}))
			if DSCPSetValuesUnwritable(plain, 0) {
				t.Error("after the last set value was turned off and saved, the set editor still says values are not written, so no set can turn its value on again")
			}
		})
	}
}

func TestDSCPSetValuesUnwritableWaitsForTheSavedChange(t *testing.T) {
	resetDSCPState(t)
	running := dscpSyncRunning.Load()
	t.Cleanup(func() {
		dscpSyncRunning.Store(running)
		dscpSyncWanted.Store(nil)
		dscpSyncSettled.Store(nil)
	})
	saved, before := dscpIptTestConfig(0, false, nil, dscpPlanTestSet("a", 31, "10.0.0.0/8")), config.NewConfig()
	dscpSyncRunning.Store(true)
	dscpSyncSettled.Store(&before)
	dscpSyncWanted.Store(saved)
	go func() {
		time.Sleep(60 * time.Millisecond)
		dscpIptUnwritable.Store(true)
		dscpSyncSettled.Store(saved)
	}()
	if !DSCPSetValuesUnwritable(saved, 5*time.Second) {
		t.Error("System Info answered before the DSCP pass of a save finished, so the set editor misses that the value is not written")
	}

	dscpSyncWanted.Store(&before)
	start := time.Now()
	DSCPSetValuesUnwritable(saved, 100*time.Millisecond)
	if waited := time.Since(start); waited > 2*time.Second {
		t.Errorf("a DSCP pass that never settles held System Info for %v", waited)
	}
}
