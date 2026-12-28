package tables

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

const tunDNSTCPNftScript = `#!/bin/sh
d="${0%/nft}"
printf '%s\n' "$*" >> "$d/calls"
t="$d/t.$3.$4"
c="$d/c.$3.$4.$5"
missing() {
	printf 'Error: No such file or directory\n' >&2
	exit 1
}
case "$1 $2" in
"list tables")
	for f in "$d"/t.*; do
		if [ -s "$f" ]; then IFS= read -r line < "$f"; printf '%s\n' "$line"; fi
	done
	;;
"list chain")
	[ -s "$c" ] || missing
	printf 'table %s %s {\n\tchain %s {\n' "$3" "$4" "$5"
	{
		IFS= read -r line
		while IFS= read -r line; do printf '\t\t%s\n' "$line"; done
	} < "$c"
	printf '\t}\n}\n'
	;;
"add table")
	if [ -s "$d/refuse.$3" ]; then printf 'Error: Could not process rule: No such file or directory\n' >&2; exit 1; fi
	printf 'table %s %s\n' "$3" "$4" > "$t"
	;;
"add chain")
	[ -s "$t" ] || missing
	[ -s "$c" ] || printf 'chain\n' > "$c"
	;;
"flush chain")
	[ -s "$c" ] || missing
	printf 'chain\n' > "$c"
	;;
"flush table")
	[ -s "$t" ] || missing
	for f in "$d/c.$3.$4."*; do
		if [ -s "$f" ]; then printf 'chain\n' > "$f"; fi
	done
	;;
"add rule")
	[ -s "$c" ] || missing
	shift 5
	printf '%s\n' "$*" >> "$c"
	;;
"delete table")
	[ -s "$t" ] || missing
	: > "$t"
	for f in "$d/c.$3.$4."*; do
		if [ -e "$f" ]; then : > "$f"; fi
	done
	;;
esac
exit 0
`

type tunNftStub struct {
	dir  string
	read int
}

func newTUNNftStub(t *testing.T) *tunNftStub {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nft"), []byte(tunDNSTCPNftScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return &tunNftStub{dir: dir}
}

func (s *tunNftStub) chain(family, table, chain string) []string {
	raw, err := os.ReadFile(filepath.Join(s.dir, "c."+family+"."+table+"."+chain))
	if err != nil || len(raw) == 0 {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")[1:]
	if len(lines) == 0 {
		return nil
	}
	return lines
}

func (s *tunNftStub) table(family, table string) bool {
	info, err := os.Stat(filepath.Join(s.dir, "t."+family+"."+table))
	return err == nil && info.Size() > 0
}

func (s *tunNftStub) drop(family, table string) {
	matches, _ := filepath.Glob(filepath.Join(s.dir, "c."+family+"."+table+".*"))
	for _, f := range append(matches, filepath.Join(s.dir, "t."+family+"."+table)) {
		_ = os.WriteFile(f, nil, 0o644)
	}
}

func (s *tunNftStub) refuse(t *testing.T, family string, on bool) {
	t.Helper()
	var mark []byte
	if on {
		mark = []byte("refuse\n")
	}
	if err := os.WriteFile(filepath.Join(s.dir, "refuse."+family), mark, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (s *tunNftStub) take() []string {
	raw, _ := os.ReadFile(filepath.Join(s.dir, "calls"))
	if len(raw) <= s.read {
		return nil
	}
	chunk := strings.TrimSuffix(string(raw[s.read:]), "\n")
	s.read = len(raw)
	return strings.Split(chunk, "\n")
}

func tunDNSTCPConfig(backend string) *config.Config {
	cfg := newTUNTestConfig()
	cfg.System.Tables.Engine = backend
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "dns", "dns", true
	set.DNS.Enabled = true
	set.DNS.TargetDNS = "9.9.9.9"
	cfg.Sets = append(cfg.Sets, &set)
	return cfg
}

func tunDNSTCPRig(t *testing.T, backend string) (*goldenHost, *config.Config) {
	t.Helper()
	h := newGoldenHost(t)
	goldenIsolate(t, h)
	resetECHOnlyState(t)
	ready4, ready6 := dnsTCPListenerReadyV4.Load(), dnsTCPListenerReadyV6.Load()
	SetDNSTCPListenerReady(true, false)
	natRedirectMu.Lock()
	prevNat := natRedirectCache
	natRedirectCache = map[string]bool{}
	for _, bin := range goldenIptBinaries {
		natRedirectCache[bin] = true
	}
	natRedirectMu.Unlock()
	cfg := tunDNSTCPConfig(backend)
	t.Cleanup(func() {
		ClearTUNFirewall(cfg)
		tunFirewallClosed.Store(false)
		masqLast.Store(nil)
		mssLast.Store(nil)
		SetDNSTCPListenerReady(ready4, ready6)
		natRedirectMu.Lock()
		natRedirectCache = prevNat
		natRedirectMu.Unlock()
	})
	return h, cfg
}

func tunDNSTCPMonitor(cfg *config.Config, backend string) *Monitor {
	m := newTUNTestMonitor(cfg)
	m.backend = backend
	return m
}

func iptMutations(lines []string) []string {
	var out []string
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) > 0 && isIPTablesBinary(f[0]) && slices.ContainsFunc(f, func(a string) bool {
			return a == "-A" || a == "-I" || a == "-D" || a == "-N" || a == "-F" || a == "-X"
		}) {
			out = append(out, line)
		}
	}
	return out
}

func nftMutations(lines []string) []string {
	var out []string
	for _, line := range lines {
		if line != "" && !strings.HasPrefix(line, "list ") {
			out = append(out, line)
		}
	}
	return out
}

func tunDNSTCPWantChain(cfg *config.Config, port int) []string {
	return []string{goldenIptCanon(iptMarkReturn(dnsTCPMarkAccept(cfg))), goldenIptCanon(dnsTCPRedirectSpec(port))}
}

func TestTUNFirewallRedirectsDNSOverTCPIPTables(t *testing.T) {
	for _, tc := range []struct {
		name         string
		ipv6, ready6 bool
	}{
		{"IPv6 off", false, true},
		{"IPv6 on and its listener ready", true, true},
		{"IPv6 on and its listener not ready", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, cfg := tunDNSTCPRig(t, backendIPTables)
			cfg.Queue.IPv6Enabled = tc.ipv6
			SetDNSTCPListenerReady(true, tc.ready6)
			if err := RefreshTUNFirewall(cfg); err != nil {
				t.Fatalf("refresh: %v", err)
			}

			if got, want := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(cfg, 5453); !slices.Equal(got, want) {
				t.Fatalf("%s = %q, want the return for b4's own connections and then the redirect to the listener %q", dnsTCPChainName, got, want)
			}
			jump := goldenIptCanon(dnsTCPJumpSpec())
			for _, chain := range []string{"PREROUTING", "OUTPUT"} {
				if rules := goldenIptRules(h, backendIPTables, "nat", chain); len(rules) == 0 || rules[0] != jump {
					t.Errorf("nat %s = %q, want the jump to %s at the top", chain, rules, dnsTCPChainName)
				}
			}

			v6 := goldenIptRules(h, backendIP6Tables, "nat", dnsTCPChainName)
			if !(tc.ipv6 && tc.ready6) {
				if v6 != nil || len(goldenIptRules(h, backendIP6Tables, "nat", "PREROUTING")) > 0 {
					t.Fatalf("ip6tables got DNS over TCP rules %q while IPv6 is off or its listener is not ready", v6)
				}
				return
			}
			want6 := []string{goldenIptCanon(dnsTCPLinkLocalReturnSpec()), goldenIptCanon(iptMarkReturn(dnsTCPMarkAccept(cfg))), goldenIptCanon(dnsTCPRedirectSpec(5453))}
			if !slices.Equal(v6, want6) {
				t.Fatalf("ip6tables %s = %q, want %q", dnsTCPChainName, v6, want6)
			}
			for _, chain := range []string{"PREROUTING", "OUTPUT"} {
				if rules := goldenIptRules(h, backendIP6Tables, "nat", chain); len(rules) == 0 || rules[0] != jump {
					t.Errorf("ip6tables nat %s = %q, want the jump to %s at the top", chain, rules, dnsTCPChainName)
				}
			}
		})
	}
}

func TestTUNFirewallRedirectsDNSOverTCPNftables(t *testing.T) {
	for _, tc := range []struct {
		name         string
		ipv6, ready6 bool
	}{
		{"IPv6 off", false, true},
		{"IPv6 on and its listener ready", true, true},
		{"IPv6 on and its listener not ready", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, cfg := tunDNSTCPRig(t, backendNFTables)
			nft := newTUNNftStub(t)
			cfg.Queue.IPv6Enabled = tc.ipv6
			SetDNSTCPListenerReady(true, tc.ready6)
			if err := RefreshTUNFirewall(cfg); err != nil {
				t.Fatalf("refresh: %v", err)
			}

			want := []string{"meta mark & 0x8000 == 0x8000 return", "tcp dport 53 redirect to :5453"}
			for _, chain := range []string{nftDNSTCPPreChain, nftDNSTCPOutChain} {
				if got := nft.chain("ip", nftDNSTCPTableName, chain); !slices.Equal(got, want) {
					t.Errorf("ip %s %s = %q, want %q", nftDNSTCPTableName, chain, got, want)
				}
			}
			if has6 := nft.table("ip6", nftDNSTCPTableName6); has6 != (tc.ipv6 && tc.ready6) {
				t.Fatalf("ip6 %s present = %v, want it only while IPv6 is on and its listener is ready", nftDNSTCPTableName6, has6)
			}
			if !(tc.ipv6 && tc.ready6) {
				return
			}
			want6 := []string{"meta mark & 0x8000 == 0x8000 return", "ip6 daddr fe80::/10 return", "tcp dport 53 redirect to :5453"}
			for _, chain := range []string{nftDNSTCPPreChain, nftDNSTCPOutChain} {
				if got := nft.chain("ip6", nftDNSTCPTableName6, chain); !slices.Equal(got, want6) {
					t.Errorf("ip6 %s %s = %q, want %q", nftDNSTCPTableName6, chain, got, want6)
				}
			}
		})
	}
}

func TestTUNDNSOverTCPRedirectFollowsSettings(t *testing.T) {
	jump := goldenIptCanon(dnsTCPJumpSpec())
	for _, tc := range []struct {
		name   string
		change func(cfg *config.Config)
		check  func(t *testing.T, h *goldenHost, cfg *config.Config)
	}{
		{"the listener port", func(cfg *config.Config) { cfg.System.DNS.TCPPort = 5454 }, func(t *testing.T, h *goldenHost, cfg *config.Config) {
			if got, want := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(cfg, 5454); !slices.Equal(got, want) {
				t.Errorf("%s = %q, want one return and one redirect to the new port %q", dnsTCPChainName, got, want)
			}
		}},
		{"the queue mark", func(cfg *config.Config) { cfg.Queue.Mark = 0x400000 }, func(t *testing.T, h *goldenHost, cfg *config.Config) {
			if got, want := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(cfg, 5453); !slices.Equal(got, want) {
				t.Errorf("%s = %q, want one return for the new mark ahead of the redirect %q", dnsTCPChainName, got, want)
			}
		}},
		{"the trusted interfaces", func(cfg *config.Config) { cfg.System.DNS.TrustedInterfaces = []string{"br0"} }, func(t *testing.T, h *goldenHost, cfg *config.Config) {
			want := []string{goldenIptCanon(iptDNSTCPIngressSpec("br0"))}
			if got := goldenIptRules(h, backendIPTables, "nat", "PREROUTING"); !slices.Equal(got, want) {
				t.Errorf("nat PREROUTING = %q, want only the jump for br0 %q", got, want)
			}
		}},
		{"DNS over TCP turned off", func(cfg *config.Config) { cfg.System.DNS.TCPDisabled = true }, func(t *testing.T, h *goldenHost, cfg *config.Config) {
			if h.ipt[backendIPTables]["nat"].chain(dnsTCPChainName) != nil {
				t.Errorf("%s is still there after DNS over TCP was turned off", dnsTCPChainName)
			}
			for _, chain := range []string{"PREROUTING", "OUTPUT"} {
				if rules := goldenIptRules(h, backendIPTables, "nat", chain); slices.Contains(rules, jump) {
					t.Errorf("nat %s still jumps to %s: %q", chain, dnsTCPChainName, rules)
				}
			}
		}},
		{"the listener stopped", func(*config.Config) { SetDNSTCPListenerReady(false, false) }, func(t *testing.T, h *goldenHost, cfg *config.Config) {
			if h.ipt[backendIPTables]["nat"].chain(dnsTCPChainName) != nil || slices.Contains(goldenIptRules(h, backendIPTables, "nat", "OUTPUT"), jump) {
				t.Errorf("the redirect stayed after the listener stopped")
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, cfg := tunDNSTCPRig(t, backendIPTables)
			if err := RefreshTUNFirewall(cfg); err != nil {
				t.Fatalf("refresh: %v", err)
			}
			if got := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName); len(got) != 2 {
				t.Fatalf("the first refresh built %s = %q", dnsTCPChainName, got)
			}
			h.take()
			if err := RefreshTUNFirewall(cfg); err != nil {
				t.Fatalf("refresh: %v", err)
			}
			if lines := h.take(); len(lines) != 0 {
				t.Fatalf("a refresh with nothing changed ran commands: %q", lines)
			}

			c := *cfg
			next := &c
			tc.change(next)
			if err := RefreshTUNFirewall(next); err != nil {
				t.Fatalf("refresh: %v", err)
			}
			tc.check(t, h, next)
			h.take()
			if err := RefreshTUNFirewall(next); err != nil {
				t.Fatalf("refresh: %v", err)
			}
			if lines := iptMutations(h.take()); len(lines) != 0 {
				t.Fatalf("a second refresh with the same settings changed the firewall: %q", lines)
			}
		})
	}
}

func TestTUNDNSOverTCPPortChangeThatFailsLeavesNoRedirectToTheOldPort(t *testing.T) {
	h, cfg := tunDNSTCPRig(t, backendIPTables)
	if err := RefreshTUNFirewall(cfg); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	inner := run
	refuse := true
	run = func(args ...string) (string, error) {
		if refuse && strings.Contains(strings.Join(args, " "), "-A "+dnsTCPChainName) {
			return "iptables: Resource temporarily unavailable.", errors.New("exit status 4")
		}
		return inner(args...)
	}
	t.Cleanup(func() { run = inner })

	c := *cfg
	next := &c
	next.System.DNS.TCPPort = 5454
	if err := RefreshTUNFirewall(next); err == nil {
		t.Fatal("a failed redirect for the new port returned no error")
	}
	for _, rule := range goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName) {
		if strings.Contains(rule, "--to-ports 5453") {
			t.Fatalf("the redirect to the old port stayed after the new one failed, so DNS over TCP goes to a closed port: %q", goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName))
		}
	}

	refuse = false
	m := tunDNSTCPMonitor(next, backendIPTables)
	before, _ := RulesRestores()
	m.tick(false)
	if got, want := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(next, 5454); !slices.Equal(got, want) {
		t.Fatalf("after the monitor retried, %s = %q, want %q", dnsTCPChainName, got, want)
	}
	if after, _ := RulesRestores(); after != before {
		t.Errorf("a retry of a redirect that failed to apply counted as rules another service removed (%d -> %d)", before, after)
	}
}

func TestTUNMonitorRestoresDNSOverTCPRedirect(t *testing.T) {
	t.Run(backendIPTables, func(t *testing.T) {
		h, cfg := tunDNSTCPRig(t, backendIPTables)
		if err := RefreshTUNFirewall(cfg); err != nil {
			t.Fatalf("refresh: %v", err)
		}
		m := tunDNSTCPMonitor(cfg, backendIPTables)
		nat := h.ipt[backendIPTables]["nat"]
		if nat == nil {
			t.Fatal("the refresh created no nat table, so there is no redirect for the monitor to keep")
		}
		jump := goldenIptCanon(dnsTCPJumpSpec())
		for _, lose := range []struct {
			what  string
			chain string
			rule  string
		}{
			{"the return for b4's own connections", dnsTCPChainName, tunDNSTCPWantChain(cfg, 5453)[0]},
			{"the OUTPUT jump", "OUTPUT", jump},
			{"the PREROUTING jump", "PREROUTING", jump},
		} {
			c := nat.chain(lose.chain)
			c.rules = slices.DeleteFunc(c.rules, func(r string) bool { return r == lose.rule })
			before, _ := RulesRestores()
			m.tick(false)
			if after, _ := RulesRestores(); after != before+1 {
				t.Errorf("%s was removed and the monitor counted %d restores, want 1", lose.what, after-before)
			}
			if got, want := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(cfg, 5453); !slices.Equal(got, want) {
				t.Errorf("after %s was restored, %s = %q, want %q", lose.what, dnsTCPChainName, got, want)
			}
			if rules := nat.chain(lose.chain).rules; len(rules) == 0 || (lose.chain != dnsTCPChainName && rules[0] != jump) {
				t.Errorf("%s was not put back: nat %s = %q", lose.what, lose.chain, rules)
			}
			h.take()
			m.tick(false)
			if lines := iptMutations(h.take()); len(lines) != 0 {
				t.Fatalf("the tick after the restore changed the firewall again, so the check does not match what is emitted: %q", lines)
			}
		}
	})

	t.Run(backendNFTables, func(t *testing.T) {
		_, cfg := tunDNSTCPRig(t, backendNFTables)
		nft := newTUNNftStub(t)
		if err := RefreshTUNFirewall(cfg); err != nil {
			t.Fatalf("refresh: %v", err)
		}
		m := tunDNSTCPMonitor(cfg, backendNFTables)
		nft.drop("ip", nftDNSTCPTableName)
		before, _ := RulesRestores()
		m.tick(false)
		if after, _ := RulesRestores(); after != before+1 {
			t.Errorf("the table was removed and the monitor counted %d restores, want 1", after-before)
		}
		if !nft.table("ip", nftDNSTCPTableName) || len(nft.chain("ip", nftDNSTCPTableName, nftDNSTCPOutChain)) != 2 {
			t.Fatalf("the monitor did not put ip %s back", nftDNSTCPTableName)
		}
		nft.take()
		m.tick(false)
		if lines := nftMutations(nft.take()); len(lines) != 0 {
			t.Fatalf("the tick after the restore changed the firewall again: %q", lines)
		}
	})
}

func TestTUNMonitorInstallsRedirectWhenListenerBecomesReady(t *testing.T) {
	for _, backend := range []string{backendIPTables, backendNFTables} {
		t.Run(backend, func(t *testing.T) {
			h, cfg := tunDNSTCPRig(t, backend)
			nft := newTUNNftStub(t)
			SetDNSTCPListenerReady(false, false)
			if err := RefreshTUNFirewall(cfg); err != nil {
				t.Fatalf("refresh: %v", err)
			}
			for _, line := range h.take() {
				if strings.Contains(line, "-t nat") || strings.Contains(line, nftDNSTCPTableName) {
					t.Fatalf("a refresh with the listener down touched nat: %s", line)
				}
			}
			if lines := nft.take(); len(lines) != 0 {
				t.Fatalf("a refresh with the listener down ran nft: %q", lines)
			}

			SetDNSTCPListenerReady(true, false)
			m := tunDNSTCPMonitor(cfg, backend)
			before, _ := RulesRestores()
			m.tick(false)
			if after, _ := RulesRestores(); after != before {
				t.Errorf("installing the redirect for a listener that came up counted as a restore of removed rules (%d -> %d)", before, after)
			}
			installed := len(goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName)) == 2
			if backend == backendNFTables {
				installed = len(nft.chain("ip", nftDNSTCPTableName, nftDNSTCPPreChain)) == 2
			}
			if !installed {
				t.Fatal("the monitor did not install the redirect once the listener was ready")
			}
		})
	}
}

func TestTUNDNSOverTCPMarkChangeThatFailsLeavesNoRedirectWithoutItsReturn(t *testing.T) {
	h, cfg := tunDNSTCPRig(t, backendIPTables)
	if err := RefreshTUNFirewall(cfg); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	inner := run
	refuse := true
	run = func(args ...string) (string, error) {
		line := strings.Join(args, " ")
		if refuse && strings.Contains(line, "-I "+dnsTCPChainName) && strings.Contains(line, "0x400000") {
			return "iptables: Resource temporarily unavailable.", errors.New("exit status 4")
		}
		return inner(args...)
	}
	t.Cleanup(func() { run = inner })

	c := *cfg
	next := &c
	next.Queue.Mark = 0x400000
	if err := RefreshTUNFirewall(next); err == nil {
		t.Fatal("a redirect whose RETURN failed returned no error")
	}
	chain := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName)
	for _, rule := range chain {
		if strings.Contains(rule, "REDIRECT") {
			t.Fatalf("the redirect stayed without a RETURN for the mark b4 dials with, so its own upstream queries loop back into it: %q", chain)
		}
	}
	for _, hook := range []string{"PREROUTING", "OUTPUT"} {
		for _, rule := range goldenIptRules(h, backendIPTables, "nat", hook) {
			if strings.Contains(rule, "-j "+dnsTCPChainName) {
				t.Fatalf("a %s jump to %s stayed after its build failed: %q", hook, dnsTCPChainName, rule)
			}
		}
	}

	refuse = false
	tunDNSTCPMonitor(next, backendIPTables).tick(false)
	if got, want := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(next, 5453); !slices.Equal(got, want) {
		t.Fatalf("after the monitor retried, %s = %q, want %q", dnsTCPChainName, got, want)
	}
}

func tunDNSTCPRunFails(args []string, out string, timeout bool) (string, error) {
	line := strings.Join(args, " ")
	if timeout {
		return "", fmt.Errorf("command [%s] gave up after %v: %w", line, iptCommandTimeout, context.DeadlineExceeded)
	}
	return out, fmt.Errorf("command [%s] failed: exit status 4 (%s)", line, out)
}

func TestTUNMonitorKeepsAnIntactDNSOverTCPRedirectThroughAHeldLock(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprintf("iptables timeout=%v", timeout), func(t *testing.T) {
			h, cfg := tunDNSTCPRig(t, backendIPTables)
			if err := RefreshTUNFirewall(cfg); err != nil {
				t.Fatalf("refresh: %v", err)
			}
			held := true
			inner := run
			run = func(args ...string) (string, error) {
				if len(args) > 2 && args[0] == "ip" && slices.Contains(args, "rule") && slices.Contains(args, "del") {
					return "RTNETLINK answers: No such file or directory", errors.New("exit status 2")
				}
				if held && len(args) > 0 && isIPTablesBinary(args[0]) {
					return tunDNSTCPRunFails(args, "Another app is currently holding the xtables lock.", timeout)
				}
				return inner(args...)
			}
			t.Cleanup(func() { run = inner })

			m := tunDNSTCPMonitor(cfg, backendIPTables)
			before, _ := RulesRestores()
			for i := 0; i < 2*nftDNSTCPFailStreak; i++ {
				m.tick(false)
			}
			if after, _ := RulesRestores(); after-before > 1 {
				t.Errorf("a held lock counted %d restores of an intact redirect, want at most 1", after-before)
			}
			held = false
			h.take()
			for i := 0; i < 2; i++ {
				m.tick(false)
			}
			for _, line := range iptMutations(h.take()) {
				if strings.Contains(line, dnsTCPChainName) {
					t.Errorf("the lock came free and the monitor changed the intact redirect: %s", line)
				}
			}
			if got, want := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(cfg, 5453); !slices.Equal(got, want) {
				t.Fatalf("after a held lock came free, %s = %q, want %q", dnsTCPChainName, got, want)
			}
			jump := goldenIptCanon(dnsTCPJumpSpec())
			for _, hook := range []string{"PREROUTING", "OUTPUT"} {
				if rules := goldenIptRules(h, backendIPTables, "nat", hook); !slices.Equal(rules, []string{jump}) {
					t.Errorf("after a held lock came free, nat %s = %q, want one jump %q", hook, rules, jump)
				}
			}
		})
	}

	t.Run("nftables timeout", func(t *testing.T) {
		_, cfg := tunDNSTCPRig(t, backendNFTables)
		nft := newTUNNftStub(t)
		held := false
		holdTUNDNSTCPLock(t, &held)
		hang := strings.Replace(tunDNSTCPNftScript, "missing() {", "while [ -s \"$d/hang\" ]; do :; done\nmissing() {", 1)
		if err := os.WriteFile(filepath.Join(nft.dir, "nft"), []byte(hang), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := RefreshTUNFirewall(cfg); err != nil {
			t.Fatalf("refresh: %v", err)
		}
		prev := iptCommandTimeout
		t.Cleanup(func() { iptCommandTimeout = prev })
		iptCommandTimeout = 50 * time.Millisecond
		if err := os.WriteFile(filepath.Join(nft.dir, "hang"), []byte("hang\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		m := tunDNSTCPMonitor(cfg, backendNFTables)
		before, _ := RulesRestores()
		for i := 0; i < 2*nftDNSTCPFailStreak; i++ {
			m.tick(false)
		}
		if after, _ := RulesRestores(); after-before > 1 {
			t.Errorf("a hung nft counted %d restores of an intact redirect, want at most 1", after-before)
		}
		if err := os.WriteFile(filepath.Join(nft.dir, "hang"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		iptCommandTimeout = prev
		for i := 0; i < 2; i++ {
			m.tick(false)
		}
		if got := nft.chain("ip", nftDNSTCPTableName, nftDNSTCPOutChain); len(got) != 2 {
			t.Fatalf("after nft answered again, ip %s %s = %q, want the RETURN and the redirect", nftDNSTCPTableName, nftDNSTCPOutChain, got)
		}
	})
}

func TestTUNMonitorGivesADNSOverTCPFamilyUpOnlyForFailuresAHeldLockDidNotCause(t *testing.T) {
	_, cfg := tunDNSTCPRig(t, backendIPTables)
	busy, refused := false, 0
	inner := run
	run = func(args ...string) (string, error) {
		if len(args) > 2 && args[0] == "ip" && slices.Contains(args, "rule") && slices.Contains(args, "del") {
			return "RTNETLINK answers: No such file or directory", errors.New("exit status 2")
		}
		if busy && len(args) > 0 && isIPTablesBinary(args[0]) {
			return tunDNSTCPRunFails(args, "Another app is currently holding the xtables lock.", false)
		}
		if strings.Contains(strings.Join(args, " "), "-A "+dnsTCPChainName) {
			refused++
			return tunDNSTCPRunFails(args, "iptables: No chain/target/match by that name.", false)
		}
		return inner(args...)
	}
	t.Cleanup(func() { run = inner })

	if err := RefreshTUNFirewall(cfg); err == nil {
		t.Fatal("a redirect that could not be built returned no error")
	}
	m := tunDNSTCPMonitor(cfg, backendIPTables)
	busy = true
	for i := 0; i < 2*nftDNSTCPFailStreak; i++ {
		m.tick(false)
	}
	busy = false
	for i := 0; i < 2*nftDNSTCPFailStreak; i++ {
		m.tick(false)
	}
	if refused != nftDNSTCPFailStreak {
		t.Errorf("the redirect was refused %d times, want %d: ticks under a held lock must neither use up nor stop the retries", refused, nftDNSTCPFailStreak)
	}
}

func TestTUNMonitorRemovesARedirectItGaveUpOnOnceTheLockIsFree(t *testing.T) {
	h, cfg := tunDNSTCPRig(t, backendIPTables)
	if err := RefreshTUNFirewall(cfg); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	inner := run
	held := true
	run = func(args ...string) (string, error) {
		if len(args) > 2 && args[0] == "ip" && slices.Contains(args, "rule") && slices.Contains(args, "del") {
			return "RTNETLINK answers: No such file or directory", errors.New("exit status 2")
		}
		if line := strings.Join(args, " "); strings.Contains(line, "-I "+dnsTCPChainName) && strings.Contains(line, "0x400000") {
			return tunDNSTCPRunFails(args, "iptables: No chain/target/match by that name.", false)
		}
		if held && len(args) > 0 && args[0] == "iptables" {
			return tunDNSTCPRunFails(args, "Another app is currently holding the xtables lock.", false)
		}
		return inner(args...)
	}
	t.Cleanup(func() { run = inner })

	c := *cfg
	next := &c
	next.Queue.Mark = 0x400000
	if err := RefreshTUNFirewall(next); err == nil {
		t.Fatal("a redirect built under a held lock returned no error")
	}
	m := tunDNSTCPMonitor(next, backendIPTables)
	for i := 0; i < nftDNSTCPFailStreak+1; i++ {
		m.tick(false)
	}
	held = false
	m.tick(false)
	if chain := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName); len(chain) > 0 {
		t.Fatalf("after the monitor gave up and the lock came free, %s still holds %q, so the redirect stays without a RETURN for the mark b4 dials with", dnsTCPChainName, chain)
	}
	for _, hook := range []string{"PREROUTING", "OUTPUT"} {
		for _, rule := range goldenIptRules(h, backendIPTables, "nat", hook) {
			if strings.Contains(rule, "-j "+dnsTCPChainName) {
				t.Fatalf("a %s jump to %s stayed after the monitor gave up on it: %q", hook, dnsTCPChainName, rule)
			}
		}
	}
}

func TestTUNMonitorStopsRetryingADNSOverTCPFamilyThatKeepsFailing(t *testing.T) {
	for _, backend := range []string{backendIPTables, backendNFTables} {
		t.Run(backend, func(t *testing.T) {
			_, cfg := tunDNSTCPRig(t, backend)
			nft := newTUNNftStub(t)
			nft.refuse(t, "ip", true)
			refused := 0
			inner := run
			run = func(args ...string) (string, error) {
				if strings.Contains(strings.Join(args, " "), "-A "+dnsTCPChainName) {
					refused++
					return tunDNSTCPRunFails(args, "iptables: No chain/target/match by that name.", false)
				}
				return inner(args...)
			}
			t.Cleanup(func() { run = inner })

			if err := RefreshTUNFirewall(cfg); err == nil {
				t.Fatal("a redirect that could not be built returned no error")
			}
			m := tunDNSTCPMonitor(cfg, backend)
			before, _ := RulesRestores()
			attempts := func() int {
				if backend == backendNFTables {
					n := 0
					for _, line := range nft.take() {
						if line == "add table ip "+nftDNSTCPTableName {
							n++
						}
					}
					return n
				}
				n := refused
				refused = 0
				return n
			}
			attempts()
			for i := 0; i < 2*nftDNSTCPFailStreak; i++ {
				m.tick(false)
			}
			if got := attempts(); got != nftDNSTCPFailStreak-1 {
				t.Errorf("the monitor tried the failing redirect %d times, want %d before it stops", got, nftDNSTCPFailStreak-1)
			}
			if after, _ := RulesRestores(); after != before {
				t.Errorf("a redirect that never built counted %d restores", after-before)
			}
		})
	}
}

func TestTUNMonitorRestoresOnlyTheDNSOverTCPFamilyThatWasRemoved(t *testing.T) {
	_, cfg := tunDNSTCPRig(t, backendNFTables)
	nft := newTUNNftStub(t)
	cfg.Queue.IPv6Enabled = true
	SetDNSTCPListenerReady(true, true)
	if err := RefreshTUNFirewall(cfg); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	m := tunDNSTCPMonitor(cfg, backendNFTables)
	touched := func(family string) []string {
		var out []string
		for _, line := range nftMutations(nft.take()) {
			if f := strings.Fields(line); len(f) > 2 && f[2] == family {
				out = append(out, line)
			}
		}
		return out
	}

	nft.take()
	nft.drop("ip6", nftDNSTCPTableName6)
	m.tick(false)
	if lines := touched("ip"); len(lines) != 0 {
		t.Errorf("putting the IPv6 redirect back rebuilt the intact IPv4 one: %q", lines)
	}
	if !nft.table("ip6", nftDNSTCPTableName6) {
		t.Fatalf("the monitor did not put ip6 %s back", nftDNSTCPTableName6)
	}

	nft.refuse(t, "ip6", true)
	nft.drop("ip6", nftDNSTCPTableName6)
	for i := 0; i < 2*nftDNSTCPFailStreak; i++ {
		m.tick(false)
	}
	nft.take()
	nft.drop("ip", nftDNSTCPTableName)
	before, _ := RulesRestores()
	m.tick(false)
	if lines := touched("ip6"); len(lines) != 0 {
		t.Errorf("restoring the IPv4 redirect retried the IPv6 one, which had stopped being retried: %q", lines)
	}
	if after, _ := RulesRestores(); after != before+1 {
		t.Errorf("the IPv4 table was removed and the monitor counted %d restores, want 1", after-before)
	}
	if !nft.table("ip", nftDNSTCPTableName) {
		t.Fatalf("the monitor did not put ip %s back", nftDNSTCPTableName)
	}

	nft.refuse(t, "ip6", false)
	if err := m.ForceRestore(); err != nil {
		t.Fatalf("force restore: %v", err)
	}
	if !nft.table("ip6", nftDNSTCPTableName6) {
		t.Error("a manual restore did not retry the IPv6 redirect that had stopped being retried")
	}
}

func TestTUNForceRestoreReappliesDNSOverTCP(t *testing.T) {
	h, cfg := tunDNSTCPRig(t, backendIPTables)
	if err := RefreshTUNFirewall(cfg); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	nat := h.ipt[backendIPTables]["nat"]
	if nat == nil {
		t.Fatal("the refresh created no nat table, so there is no redirect to restore")
	}
	nat.chain(dnsTCPChainName).rules = nil
	for _, chain := range []string{"PREROUTING", "OUTPUT"} {
		nat.chain(chain).rules = nil
	}

	if err := tunDNSTCPMonitor(cfg, backendIPTables).ForceRestore(); err != nil {
		t.Fatalf("force restore: %v", err)
	}
	if got, want := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(cfg, 5453); !slices.Equal(got, want) {
		t.Fatalf("after a manual restore %s = %q, want %q", dnsTCPChainName, got, want)
	}
	for _, chain := range []string{"PREROUTING", "OUTPUT"} {
		if len(nat.chain(chain).rules) != 1 {
			t.Errorf("after a manual restore nat %s = %q, want the jump", chain, nat.chain(chain).rules)
		}
	}
}

func TestClearTUNFirewallRemovesDNSOverTCP(t *testing.T) {
	t.Run(backendIPTables, func(t *testing.T) {
		h, cfg := tunDNSTCPRig(t, backendIPTables)
		cfg.Queue.IPv6Enabled = true
		SetDNSTCPListenerReady(true, true)
		if err := RefreshTUNFirewall(cfg); err != nil {
			t.Fatalf("refresh: %v", err)
		}
		if goldenIptRules(h, backendIP6Tables, "nat", dnsTCPChainName) == nil {
			t.Fatal("the refresh built no IPv6 redirect")
		}
		ClearTUNFirewall(cfg)
		for _, bin := range []string{backendIPTables, backendIP6Tables} {
			if h.ipt[bin]["nat"].chain(dnsTCPChainName) != nil {
				t.Errorf("%s: %s is still there after the TUN firewall was cleared", bin, dnsTCPChainName)
			}
			for _, chain := range []string{"PREROUTING", "OUTPUT"} {
				if rules := goldenIptRules(h, bin, "nat", chain); len(rules) != 0 {
					t.Errorf("%s: nat %s = %q after the TUN firewall was cleared", bin, chain, rules)
				}
			}
		}
	})

	t.Run(backendNFTables, func(t *testing.T) {
		_, cfg := tunDNSTCPRig(t, backendNFTables)
		nft := newTUNNftStub(t)
		cfg.Queue.IPv6Enabled = true
		SetDNSTCPListenerReady(true, true)
		if err := RefreshTUNFirewall(cfg); err != nil {
			t.Fatalf("refresh: %v", err)
		}
		if !nft.table("ip", nftDNSTCPTableName) || !nft.table("ip6", nftDNSTCPTableName6) {
			t.Fatal("the refresh built no DNS over TCP tables for both families")
		}
		ClearTUNFirewall(cfg)
		if nft.table("ip", nftDNSTCPTableName) || nft.table("ip6", nftDNSTCPTableName6) {
			t.Error("the DNS over TCP tables are still there after the TUN firewall was cleared")
		}
	})
}

func tunDNSTCPSkipped(backend string) *config.Config {
	cfg := tunDNSTCPConfig(backend)
	cfg.System.Tables.SkipSetup = true
	cfg.System.Tables.Masquerade.Enabled = true
	cfg.System.Tables.DSCP = config.DSCPConfig{Enabled: true, Value: 7}
	cfg.Queue.MSSClamp.Enabled, cfg.Queue.MSSClamp.Size = true, 1200
	return cfg
}

func TestStoppingAfterSkipSetupWasSwitchedOnRemovesTheTUNDNSOverTCPRedirect(t *testing.T) {
	for _, tc := range []struct {
		name  string
		apply func(cfg *config.Config) error
	}{
		{"applied at start", ApplyDNSTCPOnly},
		{"applied by a save that turned the switch off", RefreshTUNFirewall},
	} {
		t.Run(tc.name+"/"+backendIPTables, func(t *testing.T) {
			h, cfg := tunDNSTCPRig(t, backendIPTables)
			cfg.Queue.IPv6Enabled = true
			SetDNSTCPListenerReady(true, true)
			if err := tc.apply(cfg); err != nil {
				t.Fatalf("apply: %v", err)
			}
			for _, bin := range []string{backendIPTables, backendIP6Tables} {
				if goldenIptRules(h, bin, "nat", dnsTCPChainName) == nil {
					t.Fatalf("%s: no redirect was built", bin)
				}
			}
			ClearTUNFirewallAtStop(tunDNSTCPSkipped(backendIPTables))
			for _, bin := range []string{backendIPTables, backendIP6Tables} {
				if h.ipt[bin]["nat"].chain(dnsTCPChainName) != nil {
					t.Errorf("%s: %s is still there after b4 stopped with the switch turned on", bin, dnsTCPChainName)
				}
				for _, chain := range []string{"PREROUTING", "OUTPUT"} {
					if rules := goldenIptRules(h, bin, "nat", chain); len(rules) != 0 {
						t.Errorf("%s: nat %s = %q after the stop", bin, chain, rules)
					}
				}
			}
		})

		t.Run(tc.name+"/"+backendNFTables, func(t *testing.T) {
			_, cfg := tunDNSTCPRig(t, backendNFTables)
			nft := newTUNNftStub(t)
			cfg.Queue.IPv6Enabled = true
			SetDNSTCPListenerReady(true, true)
			if err := tc.apply(cfg); err != nil {
				t.Fatalf("apply: %v", err)
			}
			if !nft.table("ip", nftDNSTCPTableName) || !nft.table("ip6", nftDNSTCPTableName6) {
				t.Fatal("no DNS over TCP tables were built for both families")
			}
			ClearTUNFirewallAtStop(tunDNSTCPSkipped(backendNFTables))
			if nft.table("ip", nftDNSTCPTableName) || nft.table("ip6", nftDNSTCPTableName6) {
				t.Error("the DNS over TCP tables are still there after b4 stopped with the switch turned on")
			}
		})
	}
}

func tunStopApplied(t *testing.T, cfg *config.Config) *config.Config {
	t.Helper()
	skipped := tunDNSTCPSkipped(cfg.System.Tables.Engine)
	next := *skipped
	next.System.Tables.SkipSetup = false
	ApplyConntrackSysctls()
	masqLast.Store(nil)
	mssLast.Store(nil)
	if err := RefreshTUNFirewall(&next); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if masqApplied.Load() == nil || mssApplied.Load() == nil || dscpApplied.Load() == nil {
		t.Fatal("the masquerade, the MSS clamp and the DSCP stamp were not all applied")
	}
	return skipped
}

func TestStoppingAfterSkipSetupWasSwitchedOnRemovesTheOtherTUNRules(t *testing.T) {
	t.Run(backendIPTables, func(t *testing.T) {
		h, cfg := tunDNSTCPRig(t, backendIPTables)
		h.addManualRules(t)
		before := h.firewallState()
		ClearTUNFirewallAtStop(tunStopApplied(t, cfg))
		if after := h.firewallState(); after != before {
			t.Errorf("after a stop with the switch turned on the firewall is\n%s\nwant it as it was before b4 started\n%s", after, before)
		}
	})

	t.Run(backendNFTables, func(t *testing.T) {
		h, cfg := tunDNSTCPRig(t, backendNFTables)
		nft := newTUNNftStub(t)
		var deleted []string
		run = func(args ...string) (string, error) {
			line := strings.Join(args, " ")
			switch {
			case strings.HasSuffix(line, "list table inet "+nftTableName):
				return "tcp dport 443 tcp option maxseg size set 1200\n", nil
			case strings.HasPrefix(line, "nft -a list chain inet "+nftTableName+" "):
				return "tcp dport 443 tcp option maxseg size set 1200 # handle 7\n", nil
			case strings.HasPrefix(line, "nft delete rule inet "+nftTableName+" "):
				deleted = append(deleted, args[5])
				return "", nil
			}
			return h.run(args...)
		}
		skipped := tunStopApplied(t, cfg)
		deleted = nil
		if !nft.table("ip", nftNatTableName) || !nft.table("inet", nftTableName) || h.nft["inet "+dscpNftTable] == nil {
			t.Fatal("the masquerade, MSS clamp and DSCP tables were not all built")
		}
		ClearTUNFirewallAtStop(skipped)
		if nft.table("ip", nftNatTableName) {
			t.Error("the masquerade table is still there after the stop")
		}
		if want := []string{"prerouting", "output", "forward"}; !slices.Equal(deleted, want) {
			t.Errorf("the stop removed the MSS clamp from %q, want %q", deleted, want)
		}
		if h.nft["inet "+dscpNftTable] != nil {
			t.Error("the DSCP table is still there after the stop")
		}
	})
}

func TestStoppingInTUNModeWithSkipSetupOnKeepsACopyOfTheMSSClampAddedByHand(t *testing.T) {
	h, cfg := tunDNSTCPRig(t, backendIPTables)
	skipped := tunStopApplied(t, cfg)
	copies := h.copyRulesByHand(t, backendIPTables, "FORWARD")
	ClearTUNFirewallAtStop(skipped)
	if left := goldenIptRules(h, backendIPTables, "mangle", "FORWARD"); !slices.Equal(left, copies) {
		t.Errorf("mangle FORWARD = %q, want the rules added by hand while the switch was on: %q", left, copies)
	}
}

func TestStoppingInTUNModeWithSkipSetupOffStillSweepsTheOldQueueMarkReturn(t *testing.T) {
	h, cfg := tunDNSTCPRig(t, backendIPTables)
	h.addManualRules(t)
	live := *tunStopApplied(t, cfg)
	live.System.Tables.SkipSetup = false
	ClearTUNFirewallAtStop(&live)
	if rules := goldenIptRules(h, backendIPTables, "nat", "POSTROUTING"); len(rules) != 0 {
		t.Errorf("nat POSTROUTING = %q, want the RETURN on the queue mark swept while b4 manages the firewall", rules)
	}
}

func TestClearInstalledRulesWithSkipSetupOnRemovesTheTUNMSSClamp(t *testing.T) {
	for _, backend := range []string{backendIPTables, backendIPTablesLegacy} {
		for _, mode := range []string{"tun", "nfqueue"} {
			t.Run(backend+"/"+mode, func(t *testing.T) {
				h, _ := tunDNSTCPRig(t, backend)
				h.addManualRules(t)
				cfg := skipSetupStopConfig(backend)
				cfg.Queue.Mode = mode
				ipt := NewIPTablesManager(cfg, backend == backendIPTablesLegacy)
				clamp := strings.Fields("-p tcp --sport 443 --tcp-flags SYN,RST SYN -j TCPMSS --set-mss 1200")
				apply := RefreshTUNFirewall
				if mode == "nfqueue" {
					apply = AddRules
					for _, bin := range ipt.teardownBinaries() {
						if out, err := h.run(append([]string{bin, "-w", "-t", "mangle", "-A", "PREROUTING"}, clamp...)...); err != nil {
							t.Fatalf("%s: %v %s", bin, err, out)
						}
					}
				}
				before := h.firewallState()

				if err := apply(cfg); err != nil {
					t.Fatalf("apply: %v", err)
				}
				for _, bin := range ipt.teardownBinaries() {
					if !ipt.existsRule(bin, "mangle", "PREROUTING", clamp) {
						t.Fatalf("%s: the global MSS clamp is not in PREROUTING", bin)
					}
				}
				forgetAppliedRules(t)

				if err := ClearInstalledRules(skipSetupTurnedOn(cfg), mode == "tun"); err != nil {
					t.Fatalf("clear: %v", err)
				}
				if after := h.firewallState(); after != before {
					t.Errorf("after --clear-tables with the switch on the firewall is\n%s\nwant it as it was before b4 started\n%s", after, before)
				}
			})
		}
	}
}

func TestClearingInTUNModeWithSkipSetupOnKeepsRulesAddedByHand(t *testing.T) {
	clamp := "-p tcp --dport 443 --tcp-flags SYN,RST SYN -j TCPMSS --set-mss 1200"
	clientReturn := "-m mark --mark 0x20000000/0x20000000 -j RETURN"
	for name, clearAll := range map[string]func(*testing.T, *config.Config){
		"stop": func(_ *testing.T, cfg *config.Config) { ClearTUNFirewallAtStop(cfg) },
		"clear-tables": func(t *testing.T, cfg *config.Config) {
			forgetAppliedRules(t)
			if err := ClearInstalledRules(cfg, true); err != nil {
				t.Fatalf("clear-tables: %v", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := tunDNSTCPRig(t, backendIPTables)
			cfg := skipSetupStopConfig(backendIPTables)
			cfg.Queue.Mode, cfg.Queue.IPv6Enabled = "tun", false
			if err := RefreshTUNFirewall(cfg); err != nil {
				t.Fatalf("apply: %v", err)
			}
			copies := map[string][]string{}
			for _, chain := range []string{"PREROUTING", "OUTPUT", "FORWARD"} {
				copies[chain] = h.copyRulesByHand(t, backendIPTables, chain)
			}
			h.addByHand(t, backendIP6Tables, "mangle", "FORWARD", clamp)
			for _, bin := range []string{backendIPTables, backendIP6Tables} {
				h.addByHand(t, bin, "nat", "POSTROUTING", clientReturn)
			}
			clearAll(t, skipSetupTurnedOn(cfg))
			for chain, want := range copies {
				h.wantOnly(t, backendIPTables, "mangle", chain, want)
			}
			h.wantOnly(t, backendIP6Tables, "mangle", "FORWARD", []string{clamp})
			for _, bin := range []string{backendIPTables, backendIP6Tables} {
				h.wantOnly(t, bin, "nat", "POSTROUTING", []string{clientReturn})
			}
		})
	}
}

func TestClearTablesWithSkipSetupOnLeavesTheMSSClampAloneAfterACleanTUNStop(t *testing.T) {
	h, _ := tunDNSTCPRig(t, backendIPTables)
	cfg := skipSetupStopConfig(backendIPTables)
	cfg.Queue.Mode = "tun"
	if err := RefreshTUNFirewall(cfg); err != nil {
		t.Fatalf("apply: %v", err)
	}
	copies := h.copyRulesByHand(t, backendIPTables, "FORWARD")
	ClearTUNFirewallAtStop(skipSetupTurnedOn(cfg))
	forgetAppliedRules(t)
	if err := ClearInstalledRules(skipSetupTurnedOn(cfg), false); err != nil {
		t.Fatalf("clear-tables: %v", err)
	}
	h.wantOnly(t, backendIPTables, "mangle", "FORWARD", copies)
}

func TestStoppingWithSkipSetupOnSinceStartRunsNoFirewallCommand(t *testing.T) {
	for _, backend := range []string{backendIPTables, backendNFTables} {
		t.Run(backend, func(t *testing.T) {
			h, _ := tunDNSTCPRig(t, backend)
			nft := newTUNNftStub(t)
			if err := saveSysctlSnapshot(map[string]string{conntrackLiberalSysctl: "0"}); err != nil {
				t.Fatal(err)
			}
			h.take()
			nft.take()
			ClearTUNFirewallAtStop(tunDNSTCPSkipped(backend))
			if lines := append(h.take(), nft.take()...); len(lines) != 0 {
				t.Fatalf("stopping b4 with the switch on since start ran %q", lines)
			}
		})
	}
}

func TestTUNDNSOverTCPGuards(t *testing.T) {
	t.Run("nat REDIRECT unavailable", func(t *testing.T) {
		h, cfg := tunDNSTCPRig(t, backendIPTables)
		natRedirectMu.Lock()
		natRedirectCache[backendIPTables] = false
		natRedirectMu.Unlock()
		if err := RefreshTUNFirewall(cfg); err != nil {
			t.Fatalf("refresh without nat REDIRECT: %v", err)
		}
		for _, line := range h.take() {
			if strings.Contains(line, "-t nat") {
				t.Fatalf("the redirect was tried without nat REDIRECT: %s", line)
			}
		}
		m := tunDNSTCPMonitor(cfg, backendIPTables)
		m.tick(false)
		for _, line := range h.take() {
			if strings.Contains(line, "-t nat") {
				t.Fatalf("the monitor tried the redirect without nat REDIRECT: %s", line)
			}
		}
	})

	t.Run("skip_setup", func(t *testing.T) {
		h, cfg := tunDNSTCPRig(t, backendIPTables)
		cfg.System.Tables.SkipSetup = true
		if err := RefreshTUNFirewall(cfg); err != nil {
			t.Fatalf("refresh: %v", err)
		}
		if lines := h.take(); len(lines) != 0 {
			t.Fatalf("a refresh with skip_setup ran commands: %q", lines)
		}
	})
}
