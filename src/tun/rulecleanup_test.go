package tun

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestCleanupDeletesEveryCopyOfARule(t *testing.T) {
	const copies = 2
	savedState, savedRaw := stateFileCandidates, rawTablePresent
	stateFileCandidates, rawTablePresent = nil, func(string) bool { return true }
	t.Cleanup(func() { stateFileCandidates, rawTablePresent = savedState, savedRaw })

	forwardAndNAT := []string{
		"iptables -D FORWARD -i b4tun0 -j ACCEPT",
		"iptables -D FORWARD -o b4tun0 -j ACCEPT",
		"iptables -t nat -D POSTROUTING -o b4tun0 -j SNAT --to-source 198.51.100.2",
		"iptables -t nat -D POSTROUTING -o b4tun0 -j ACCEPT",
		"iptables -t raw -D OUTPUT -m mark --mark 0x10000000/0x10000000 -j CT --notrack",
		"iptables -t raw -D OUTPUT -m mark --mark 0x20000000/0x20000000 -j CT --notrack",
	}
	clientAndReinject := []string{
		"ip rule del fwmark 0x20000000/0x20000000 lookup main",
		"ip rule del fwmark 0x20000000/0x20000000 lookup 97",
		"ip rule del fwmark 0x10000000/0x10000000 lookup main suppress_prefixlength 0",
		"ip rule del fwmark 0x20000000/0x20000000 lookup local",
		"ip rule del fwmark 0x10000000/0x10000000 lookup local",
		"ip rule del fwmark 0x10000000/0x10000000 lookup 97",
		"ip rule del fwmark 0x10000000 lookup 97",
	}
	manager := func(mark uint, capture string) *routeManager {
		return &routeManager{
			tunName: "b4tun0", srcIP: "198.51.100.2", mark: mark, routeTable: 97, captureTable: 96, resolvedCapture: capture,
			fwdRulesAdded: true, snatAdded: true, natGuardAdded: true, notrackAdded: true, clientNotrackAdded: true,
		}
	}
	wholeDefault := func(mark uint) func() {
		return func() {
			r := manager(mark, "default")
			r.bypassTableClaimed, r.clientBypassAdded, r.queueBypassAdded, r.reinjectLocalAdded = true, true, true, true
			r.bypassGuardAdded = [3]bool{true, true, true}
			r.teardown()
		}
	}

	for name, c := range map[string]struct {
		clean func()
		want  [][]string
	}{
		"port capture": {
			func() {
				r := manager(0x8000, "ports")
				r.captureRulesAdded, r.localGuardAdded = true, true
				r.teardown()
			},
			[][]string{forwardAndNAT, {
				"iptables -t mangle -D PREROUTING -j B4_TUN",
				"iptables -t mangle -D OUTPUT -j B4_TUN",
				"iptables -t mangle -D PREROUTING -j B4_TUN_GATE",
				"ip rule del fwmark 0x40000000/0x40000000 lookup 96",
				"ip rule del fwmark 0x40000000/0x40000000 lookup local",
			}},
		},
		"whole default route": {
			wholeDefault(0x8000),
			[][]string{forwardAndNAT, clientAndReinject, {
				"ip rule del fwmark 0x8000/0x2ffff lookup main",
				"ip rule del fwmark 0x8000/0x2ffff lookup 97",
				"ip rule del fwmark 0x8000/0x2ffff lookup local",
				"ip rule del fwmark 0x8000 lookup 97",
				"ip rule del fwmark 0x8000/0x8000 lookup 97",
			}},
		},
		"whole default route without a queue mark": {
			wholeDefault(0),
			[][]string{forwardAndNAT, clientAndReinject, {
				"ip rule del fwmark 0x0 lookup 97",
				"ip rule del fwmark 0x0/0x0 lookup 97",
			}},
		},
		"leftovers of a previous run": {
			func() { ClearStaleArtifacts(&config.Config{}) },
			[][]string{{
				"iptables -t mangle -D PREROUTING -j B4_TUN_GATE",
				"iptables -t mangle -D PREROUTING -j B4_TUN",
				"iptables -t mangle -D OUTPUT -j B4_TUN_GATE",
				"iptables -t mangle -D OUTPUT -j B4_TUN",
				"iptables -t raw -D OUTPUT -m mark --mark 0x10000000/0x10000000 -j CT --notrack",
				"iptables -t raw -D OUTPUT -m mark --mark 0x20000000/0x20000000 -j CT --notrack",
				"iptables -D FORWARD -i b4tun0 -j ACCEPT",
				"iptables -D FORWARD -o b4tun0 -j ACCEPT",
			}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := stubCapture(t, true, nil)
			got := map[string]int{}
			f.fail = func(cmd string) bool {
				if !strings.Contains(cmd, " -D ") && !strings.HasPrefix(cmd, "ip rule del ") {
					return false
				}
				got[cmd]++
				return got[cmd] > copies
			}
			c.clean()
			want := map[string]int{}
			for _, group := range c.want {
				for _, cmd := range group {
					want[cmd] = copies + 1
				}
			}
			if !maps.Equal(got, want) {
				t.Errorf("each delete must run until it fails\n got %v\nwant %v", got, want)
			}
		})
	}
}

func TestAnIPRuleIsAddedOnlyWhenNoneLikeItIsListed(t *testing.T) {
	const (
		steerAdd    = "ip rule add fwmark 0x40000000/0x40000000 lookup 96 "
		reinjectAdd = "ip rule add fwmark 0x10000000/0x10000000 lookup main suppress_prefixlength 0 "
	)
	for _, c := range []struct {
		name, show      string
		steer, reinject bool
	}{
		{"nothing listed", "", true, true},
		{"both listed", "10:\tfrom all fwmark 0x40000000/0x40000000 lookup 96\n99:\tfrom all fwmark 0x10000000/0x10000000 lookup main suppress_prefixlength 0", false, false},
		{"both listed without a mask", "10:\tfrom all fwmark 0x40000000 lookup 96\n99:\tfrom all fwmark 0x10000000 lookup main suppress_prefixlength 0", false, false},
		{"both listed with another mask", "10:\tfrom all fwmark 0x40000000/0xffffffff lookup 96\n99:\tfrom all fwmark 0x10000000/0xffffffff lookup main suppress_prefixlength 0", false, false},
		{"other tables", "10:\tfrom all fwmark 0x40000000/0x40000000 lookup 97\n99:\tfrom all fwmark 0x10000000/0x10000000 lookup 97 suppress_prefixlength 0", true, true},
		{"other marks", "10:\tfrom all fwmark 0x400000000 lookup 96\n99:\tfrom all fwmark 0x8000/0x8000 lookup main suppress_prefixlength 0", true, true},
		{"main without suppress_prefixlength", "99:\tfrom all fwmark 0x10000000/0x10000000 lookup main", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := stubRules(t, c.show)
			r := portCaptureSetupManager()
			r.ensurePortCapture()
			r.ensureReinjectLocalRule()
			if got := f.index(steerAdd) >= 0; got != c.steer {
				t.Errorf("steer rule added = %v, want %v", got, c.steer)
			}
			if got := f.index(reinjectAdd) >= 0; got != c.reinject {
				t.Errorf("re-inject rule added = %v, want %v", got, c.reinject)
			}
		})
	}
}

func TestAPreviousRunIsReportedOnlyWhenItLeftSomething(t *testing.T) {
	savedRaw := rawTablePresent
	rawTablePresent = func(string) bool { return true }
	t.Cleanup(func() { rawTablePresent = savedRaw })
	cfg := &config.Config{Queue: config.QueueConfig{TUN: config.TUNConfig{DeviceName: "b4tuntest"}}}

	for _, left := range []string{
		"",
		"iptables -t mangle -D OUTPUT -j B4_TUN",
		"iptables -t raw -D OUTPUT -m mark --mark 0x20000000/0x20000000 -j CT --notrack",
		"iptables -D FORWARD -o b4tuntest -j ACCEPT",
	} {
		buf := recordTUNLog(t)
		f := stubCapture(t, true, nil)
		pending := left != ""
		f.fail = func(cmd string) bool {
			if pending && cmd == left {
				pending = false
				return false
			}
			return strings.Contains(cmd, " -D ")
		}
		ClearStaleArtifacts(cfg)
		if got := strings.Contains(buf.String(), "cleared stale TUN-engine artifacts"); got != (left != "") {
			t.Errorf("left behind %q: reported = %v", left, got)
		}
	}
}

func TestCleanupEmptiesAndDeletesBothChains(t *testing.T) {
	want := []string{
		"iptables -t mangle -F B4_TUN_GATE",
		"iptables -t mangle -X B4_TUN_GATE",
		"iptables -t mangle -F B4_TUN",
		"iptables -t mangle -X B4_TUN",
		"ipset destroy b4_tun_dup_v4",
	}
	r := dupRebuildManager()
	r.captureRulesAdded = true
	for name, clean := range map[string]func(){
		"teardown":                    r.teardownPortCapture,
		"leftovers of a previous run": func() { ClearStaleArtifacts(&config.Config{}) },
	} {
		f := stubCapture(t, true, nil)
		f.fail = func(cmd string) bool { return strings.Contains(cmd, " -D ") || strings.HasPrefix(cmd, "ip rule del ") }
		clean()
		if at := f.first(want[0]); at < 0 || len(f.calls) < at+len(want) || !slices.Equal(f.calls[at:at+len(want)], want) {
			t.Errorf("%s ran %q, want %q in a row", name, f.calls, want)
		}
	}
}
