package tables

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func natRedirectProbeHost(t *testing.T) (string, func() []string) {
	t.Helper()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep binary")
	}
	rm, err := exec.LookPath("rm")
	if err != nil {
		t.Skip("no rm binary")
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nd='" + dir + "'\n" + `printf '%s\n' "$*" >> "$d/calls"
case " $* " in *" -D "*) exit 1 ;; esac
if [ -e "$d/hold" ]; then
	echo 'Another app is currently holding the xtables lock. Perhaps you want to use the -w option?' >&2
	exit 4
fi
if [ -e "$d/stall" ]; then exec ` + sleep + ` 5; fi
if [ -e "$d/nonat" ]; then
	echo 'iptables v1.8.11 (legacy): Table does not exist (do you need to insmod?)' >&2
	exit 3
fi
op=
for a in "$@"; do case "$a" in -F|-X|-N|-A|-S) op=${a#-} ;; esac; done
if [ "$op" = N ] && [ -e "$d/chain" ]; then echo 'iptables: Chain already exists.' >&2; exit 1; fi
if [ -e "$d/busy$op" ]; then echo 'iptables: Resource temporarily unavailable.' >&2; exit 4; fi
if [ "$op" = N ]; then : > "$d/chain"; exit 0; fi
if [ ! -e "$d/chain" ] || { [ "$op" = A ] && [ -e "$d/refuse" ]; }; then
	echo 'iptables: No chain/target/match by that name.' >&2
	exit 1
fi
if [ "$op" = X ]; then ` + rm + ` -f "$d/chain"; fi
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "iptables"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	goldenKeepSyncMap(t, &iptWaitSupport)
	iptWaitSupport.Store("iptables", true)
	origRun, origRetries, origTimeout := run, iptLockRetries, iptCommandTimeout
	run, iptLockRetries, iptCommandTimeout = runExec, 0, 200*time.Millisecond
	natRedirectMu.Lock()
	prev := natRedirectCache
	natRedirectCache = map[string]bool{}
	natRedirectMu.Unlock()
	t.Cleanup(func() {
		run, iptLockRetries, iptCommandTimeout = origRun, origRetries, origTimeout
		natRedirectMu.Lock()
		natRedirectCache = prev
		natRedirectMu.Unlock()
	})
	calls := func() []string {
		b, _ := os.ReadFile(filepath.Join(dir, "calls"))
		_ = os.Remove(filepath.Join(dir, "calls"))
		return strings.FieldsFunc(string(b), func(r rune) bool { return r == '\n' })
	}
	return dir, calls
}

func setNATRedirectProbeFlags(t *testing.T, dir string, on bool, flags ...string) {
	t.Helper()
	for _, f := range flags {
		p := filepath.Join(dir, f)
		if on {
			if err := os.WriteFile(p, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNATRedirectProbeKeepsOnlyAnAnswerTheFirewallGave(t *testing.T) {
	for _, flag := range []string{"hold", "stall"} {
		t.Run(flag, func(t *testing.T) {
			dir, calls := natRedirectProbeHost(t)
			setNATRedirectProbeFlags(t, dir, true, flag)
			if hasNATRedirectSupport("iptables", 5453) {
				t.Fatal("the probe reported nat REDIRECT while another program held the firewall")
			}
			if len(calls()) == 0 {
				t.Fatal("the probe never ran")
			}
			setNATRedirectProbeFlags(t, dir, false, flag)
			if !hasNATRedirectSupport("iptables", 5453) {
				t.Fatal("a probe that failed only because another program held the firewall was kept as nat REDIRECT unavailable after the firewall came free")
			}
		})
	}

	t.Run("leftover", func(t *testing.T) {
		dir, _ := natRedirectProbeHost(t)
		setNATRedirectProbeFlags(t, dir, true, "busyF", "busyX", "busyA")
		for range 2 {
			if hasNATRedirectSupport("iptables", 5453) {
				t.Fatal("the probe reported nat REDIRECT while another program kept rewriting the nat table")
			}
		}
		setNATRedirectProbeFlags(t, dir, false, "busyF", "busyX", "busyA")
		if !hasNATRedirectSupport("iptables", 5453) {
			t.Fatal("the probe chain b4 could not remove while another program rewrote the nat table was kept as nat REDIRECT unavailable after the table came free")
		}
	})

	for _, flag := range []string{"refuse", "nonat"} {
		t.Run(flag, func(t *testing.T) {
			dir, calls := natRedirectProbeHost(t)
			setNATRedirectProbeFlags(t, dir, true, flag)
			if hasNATRedirectSupport("iptables", 5453) {
				t.Fatal("the probe reported nat REDIRECT the kernel refused")
			}
			calls()
			if hasNATRedirectSupport("iptables", 5453) {
				t.Fatal("the second probe reported nat REDIRECT the kernel refused")
			}
			if again := calls(); len(again) != 0 {
				t.Fatalf("a refused nat REDIRECT was probed again: %q", again)
			}
		})
	}
}

func TestTUNMonitorRedirectsDNSOverTCPAfterAProbeUnderAHeldLock(t *testing.T) {
	h, cfg := tunDNSTCPRig(t, backendIPTables)
	natRedirectMu.Lock()
	delete(natRedirectCache, backendIPTables)
	natRedirectMu.Unlock()
	inner := run
	held, probed := true, 0
	run = func(args ...string) (string, error) {
		if len(args) > 2 && args[0] == "ip" && slices.Contains(args, "rule") && slices.Contains(args, "del") {
			return "RTNETLINK answers: No such file or directory", errors.New("exit status 2")
		}
		if held && len(args) > 0 && isIPTablesBinary(args[0]) {
			if slices.Contains(args, "B4_MODULE_TEST") {
				probed++
			}
			const busy = "Another app is currently holding the xtables lock. Perhaps you want to use the -w option?"
			return busy, fmt.Errorf("command [%s] failed: exit status 4 (%s)", strings.Join(args, " "), busy)
		}
		return inner(args...)
	}
	t.Cleanup(func() { run = inner })

	if err := ApplyDNSTCPOnly(cfg); err != nil {
		t.Fatalf("apply under a held lock: %v", err)
	}
	if probed == 0 {
		t.Fatal("the nat REDIRECT probe never ran under the held lock")
	}
	held = false
	tunDNSTCPMonitor(cfg, backendIPTables).tick(false)
	if got, want := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(cfg, 5453); !slices.Equal(got, want) {
		t.Fatalf("%s = %q once the lock was free, want %q: the probe that failed under the held lock was kept as nat REDIRECT unavailable", dnsTCPChainName, got, want)
	}
}
