package tables

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func dnsTCPManifestLines(cfg *config.Config, bin string) []string {
	_, rules := (&IPTablesManager{cfg: cfg}).buildDNSTCPManifest(bin)
	var out []string
	for _, r := range rules {
		out = append(out, r.Chain+" "+r.Action+" "+strings.Join(r.Spec, " "))
	}
	return out
}

func nftDNSTCPCalls(t *testing.T, cfg *config.Config, v6 bool) []string {
	t.Helper()
	dir := fakeNft(t, "", nil)
	if err := NewNFTablesManager(cfg).applyDNSTCPFamily(v6); err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(readLog(t, filepath.Join(dir, "calls"))), "\n")
}

func TestAnEmptyTrustedListEmitsTheDNSOverTCPRulesOfTheReleaseBefore(t *testing.T) {
	cfg := config.NewConfig()
	jump := "-p tcp --dport 53 -j B4_DNSTCP"
	want := []string{
		"B4_DNSTCP I -m mark --mark 0x8000/0x8000 -j RETURN",
		"B4_DNSTCP A -p tcp --dport 53 -j REDIRECT --to-ports 5453",
		"PREROUTING I " + jump,
		"OUTPUT I " + jump,
	}
	if got := dnsTCPManifestLines(&cfg, "iptables"); !slices.Equal(got, want) {
		t.Errorf("iptables DNS-over-TCP rules = %q, want the unscoped rules an upgraded router already has: %q", got, want)
	}
	if got := dnsTCPManifestLines(&cfg, "ip6tables"); !slices.Equal(got, append(slices.Clone(want), "B4_DNSTCP I -d fe80::/10 -j RETURN")) {
		t.Errorf("ip6tables DNS-over-TCP rules = %q", got)
	}

	for _, v6 := range []bool{false, true} {
		family, table := nftDNSTCPTable(v6)
		var want []string
		want = append(want, "add table "+family+" "+table)
		for _, c := range [][2]string{{nftDNSTCPPreChain, "prerouting"}, {nftDNSTCPOutChain, "output"}} {
			prefix := family + " " + table + " " + c[0]
			want = append(want,
				fmt.Sprintf("add chain %s { type nat hook %s priority -100 ; policy accept ; }", prefix, c[1]),
				"flush chain "+prefix,
				"add rule "+prefix+" meta mark & 0x8000 == 0x8000 return")
			if v6 {
				want = append(want, "add rule "+prefix+" ip6 daddr fe80::/10 return")
			}
			want = append(want, "add rule "+prefix+" "+nftRedirect)
		}
		if got := nftDNSTCPCalls(t, &cfg, v6); !slices.Equal(got, want) {
			t.Errorf("%s: nft calls = %q, want the release before's %q", family, got, want)
		}
	}
}

func TestATrustedListRedirectsOnlyTheListedInterfaces(t *testing.T) {
	cfg := config.NewConfig()
	cfg.System.DNS.TrustedInterfaces = []string{"br0", "lan.20", "wan+", "wan*", "br0"}
	for _, bin := range []string{"iptables", "ip6tables"} {
		var got []string
		for _, line := range dnsTCPManifestLines(&cfg, bin) {
			if after, ok := strings.CutPrefix(line, "PREROUTING I "); ok {
				got = append(got, after)
			}
		}
		want := []string{"-i br0 -p tcp --dport 53 -j B4_DNSTCP", "-i lan.20 -p tcp --dport 53 -j B4_DNSTCP"}
		if !slices.Equal(got, want) {
			t.Errorf("%s: PREROUTING jumps = %v, want only %v", bin, got, want)
		}
		if !slices.Contains(dnsTCPManifestLines(&cfg, bin), "OUTPUT I -p tcp --dport 53 -j B4_DNSTCP") {
			t.Errorf("%s: the router's own DNS over TCP lost its redirect", bin)
		}
	}

	for _, v6 := range []bool{false, true} {
		family, table := nftDNSTCPTable(v6)
		var pre, out []string
		for _, line := range nftDNSTCPCalls(t, &cfg, v6) {
			if r, ok := strings.CutPrefix(line, "add rule "+family+" "+table+" "+nftDNSTCPPreChain+" "); ok && strings.Contains(r, "redirect") {
				pre = append(pre, r)
			}
			if r, ok := strings.CutPrefix(line, "add rule "+family+" "+table+" "+nftDNSTCPOutChain+" "); ok && strings.Contains(r, "redirect") {
				out = append(out, r)
			}
		}
		if want := []string{`iifname "br0" ` + nftRedirect, `iifname "lan.20" ` + nftRedirect}; !slices.Equal(pre, want) {
			t.Errorf("%s: prerouting redirects = %q, want %q", family, pre, want)
		}
		if !slices.Equal(out, []string{nftRedirect}) {
			t.Errorf("%s: output redirects = %q, want the unscoped one", family, out)
		}
	}
}

func TestTheNftMonitorReadsTheScopedPreroutingChainOfATrustedList(t *testing.T) {
	intact := []string{nftPaddedReturn, nftRedirect}
	lan := `iifname "br0" ` + nftRedirect
	both := "table inet b4_mangle\ntable ip b4_dnsnat\ntable ip6 b4_dnsnat6\n"
	for _, tc := range []struct {
		name string
		pre  []string
		want bool
	}{
		{"the scoped redirect", []string{nftPaddedReturn, lan}, true},
		{"the unscoped redirect still there", []string{nftPaddedReturn, lan, nftRedirect}, false},
		{"only the unscoped redirect", intact, false},
		{"the listed interface missing", []string{nftPaddedReturn}, false},
		{"the return below the scoped redirect", []string{lan, nftPaddedReturn}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeNft(t, both, dnsTCPChains("ip", nftDNSTCPTableName, tc.pre, intact))
			c := config.NewConfig()
			c.System.DNS.TrustedInterfaces = []string{"br0"}
			if got := NewNFTablesManager(&c).dnsTCPFamilyIntact(false, 0x8000, 5453); got != tc.want {
				t.Errorf("intact = %v, want %v", got, tc.want)
			}
		})
	}
}

func trustedIptRig(t *testing.T, trusted []string, fail func(args []string) bool) (*goldenHost, *config.Config) {
	t.Helper()
	h := newGoldenHost(t)
	goldenIsolate(t, h)
	noteDNSQueryPlacement(nil)
	resetECHOnlyState(t)
	t.Cleanup(func() { noteDNSQueryPlacement(nil) })
	if fail != nil {
		inner := run
		run = func(args ...string) (string, error) {
			if fail(args) {
				h.record(strings.Join(args, " "), "")
				return "iptables: listing refused", errors.New("exit status 1")
			}
			return inner(args...)
		}
		t.Cleanup(func() { run = inner })
	}
	c := config.NewConfig()
	cfg := &c
	cfg.System.Tables.Engine = backendIPTables
	stripECHOnly(t, cfg)
	cfg.System.DNS.TrustedInterfaces = trusted
	return h, cfg
}

func natPreroutingListing(args []string) bool {
	return isIPTablesBinary(args[0]) && slices.Contains(args, "nat") && slices.Contains(args, "PREROUTING") && slices.ContainsFunc(args, goldenIptListFlag)
}

func TestApplyWithATrustedListInstallsEveryRuleWhenThePreroutingListingFails(t *testing.T) {
	h, cfg := trustedIptRig(t, []string{"br0"}, natPreroutingListing)
	if err := AddRules(cfg); err != nil {
		t.Fatalf("AddRules: %v: a refused listing of nat PREROUTING left the router without b4's rules", err)
	}
	pre := goldenIptRules(h, backendIPTables, "nat", "PREROUTING")
	if !slices.Contains(pre, "-i br0 -p tcp --dport 53 -j B4_DNSTCP") {
		t.Errorf("nat PREROUTING = %q, want the listed interface redirected", pre)
	}
	if !(&Monitor{}).checkRules(cfg) {
		t.Error("the monitor finds rules missing after an apply whose PREROUTING listing failed")
	}
}

func TestATrustedListRemovesTheUnscopedJumpOfAnEarlierStart(t *testing.T) {
	h, cfg := trustedIptRig(t, []string{"br0"}, nil)
	nat := h.iptTable(backendIPTables, "nat")
	nat.chains = append(nat.chains, &goldenIptChain{name: dnsTCPChainName})
	nat.chain("PREROUTING").rules = []string{"-p tcp --dport 53 -j B4_DNSTCP"}
	if err := AddRules(cfg); err != nil {
		t.Fatalf("AddRules: %v", err)
	}
	if pre := goldenIptRules(h, backendIPTables, "nat", "PREROUTING"); !slices.Equal(pre, []string{"-i br0 -p tcp --dport 53 -j B4_DNSTCP"}) {
		t.Errorf("nat PREROUTING = %q, want only the listed interface's jump", pre)
	}
}

func TestAFailedApplyKeepsTheUnscopedJumpUntilTheListedJumpsAreIn(t *testing.T) {
	h, cfg := trustedIptRig(t, []string{"br0"}, func(args []string) bool {
		return isIPTablesBinary(args[0]) && slices.Contains(args, "mangle") && slices.Contains(args, "-I") && slices.Contains(args, "B4_PREROUTING")
	})
	nat := h.iptTable(backendIPTables, "nat")
	nat.chains = append(nat.chains, &goldenIptChain{name: dnsTCPChainName})
	nat.chain("PREROUTING").rules = []string{"-p tcp --dport 53 -j B4_DNSTCP"}
	if err := AddRules(cfg); err == nil {
		t.Fatal("AddRules succeeded although every rule into mangle B4_PREROUTING was refused")
	}
	if pre := goldenIptRules(h, backendIPTables, "nat", "PREROUTING"); len(pre) == 0 {
		t.Error("a failed apply removed the unscoped jump before any listed interface's jump was in, so no DNS over TCP was redirected")
	}
}

func TestClearRemovesAStaleTrustedJumpOfAnInterfaceNoLongerListed(t *testing.T) {
	h, cfg := trustedIptRig(t, []string{"br0"}, nil)
	if err := AddRules(cfg); err != nil {
		t.Fatalf("AddRules: %v", err)
	}
	pre := h.iptTable(backendIPTables, "nat").chain("PREROUTING")
	pre.rules = append(pre.rules, "-i old0 -p tcp --dport 53 -j B4_DNSTCP")
	SetDNSTCPListenerReady(false, false)
	if err := ClearRules(cfg); err != nil {
		t.Fatalf("ClearRules: %v", err)
	}
	for _, bin := range []string{backendIPTables, backendIP6Tables} {
		if left := goldenB4Leftovers(h, bin); len(left) > 0 {
			t.Errorf("%s keeps b4 rules after the teardown: %q", bin, left)
		}
	}
}

func TestATeardownWithNoTrustedListWarnsNothingAboutTrustedInterfaces(t *testing.T) {
	h, cfg := trustedIptRig(t, nil, natPreroutingListing)
	if err := AddRules(cfg); err != nil {
		t.Fatalf("AddRules: %v", err)
	}
	buf := captureTablesLog(t)
	SetDNSTCPListenerReady(false, false)
	if err := ClearRules(cfg); err != nil {
		t.Fatalf("ClearRules: %v", err)
	}
	if strings.Contains(buf.String(), "no longer trusted") {
		t.Errorf("a teardown on a router that never had a trusted list warned about interfaces no longer trusted:\n%s", buf.String())
	}
	for _, bin := range []string{backendIPTables, backendIP6Tables} {
		if left := goldenB4Leftovers(h, bin); len(left) > 0 {
			t.Errorf("%s keeps b4 rules after the teardown: %q", bin, left)
		}
	}
}

func TestTheIptablesMonitorReadsBothDNSOverTCPShapes(t *testing.T) {
	for _, trusted := range [][]string{nil, {"br0", "lan.20"}} {
		t.Run(fmt.Sprintf("trusted %v", trusted), func(t *testing.T) {
			h, cfg := trustedIptRig(t, trusted, nil)
			if err := AddRules(cfg); err != nil {
				t.Fatalf("AddRules: %v", err)
			}
			if !(&Monitor{}).checkRules(cfg) {
				t.Fatal("the monitor finds rules missing right after they were installed")
			}
			if !dnsTCPRulesPresent(backendIPTables, cfg) {
				t.Fatal("the DNS-over-TCP rules read as missing right after they were installed")
			}
			if len(trusted) == 0 {
				return
			}
			pre := h.iptTable(backendIPTables, "nat").chain("PREROUTING")
			pre.rules = append(pre.rules, "-p tcp --dport 53 -j B4_DNSTCP")
			if dnsTCPRulesPresent(backendIPTables, cfg) || (&Monitor{}).checkRules(cfg) {
				t.Error("an unscoped jump next to a trusted list reads as intact, so the monitor never prunes it")
			}
		})
	}
}

func TestClearRemovesTheTrustedJumpsWhenThePreroutingListingFails(t *testing.T) {
	h, cfg := trustedIptRig(t, []string{"br0"}, nil)
	if err := AddRules(cfg); err != nil {
		t.Fatalf("AddRules: %v", err)
	}
	inner := run
	run = func(args ...string) (string, error) {
		if natPreroutingListing(args) {
			return "iptables: listing refused", errors.New("exit status 1")
		}
		return inner(args...)
	}
	t.Cleanup(func() { run = inner })
	SetDNSTCPListenerReady(false, false)
	if err := ClearRules(cfg); err != nil {
		t.Fatalf("ClearRules: %v", err)
	}
	for _, bin := range []string{backendIPTables, backendIP6Tables} {
		if left := goldenB4Leftovers(h, bin); len(left) > 0 {
			t.Errorf("%s keeps b4 rules after the teardown: %q", bin, left)
		}
	}
}

func TestIptablesPrunesOnlyOutdatedDNSTCPIngressRulesBySpec(t *testing.T) {
	previousRun := run
	t.Cleanup(func() { run = previousRun })
	listing := " 0 0 B4_DNSTCP tcp -- * * 0.0.0.0/0 0.0.0.0/0 tcp dpt:53\n" +
		" 0 0 B4_DNSTCP tcp    br-old * ::/0 ::/0 tcp dpt:53\n" +
		" 0 0 B4_DNSTCP tcp -- br0 * 0.0.0.0/0 0.0.0.0/0 tcp dpt:53\n" +
		" 0 0 PORT_FORWARD tcp -- wan0 * 0.0.0.0/0 0.0.0.0/0 tcp dpt:443\n"
	var removed []string
	run = func(args ...string) (string, error) {
		switch args[4] {
		case "-L":
			if listing == "" {
				return "", errors.New("exit status 1")
			}
			return listing, nil
		case "-D":
			if spec := strings.Join(args[6:], " "); !slices.Contains(removed, spec) {
				removed = append(removed, spec)
				return "", nil
			}
		}
		return "", errors.New("rule not found")
	}
	(&IPTablesManager{}).pruneDNSTCPIngress("iptables", []string{"br0", "br-missing"})
	if want := []string{"-p tcp --dport 53 -j B4_DNSTCP", "-i br-old -p tcp --dport 53 -j B4_DNSTCP"}; !slices.Equal(removed, want) {
		t.Fatalf("deleted rules %v, want %v", removed, want)
	}

	removed, listing = nil, ""
	(&IPTablesManager{}).pruneDNSTCPIngress("iptables", []string{"br0"})
	if want := []string{"-p tcp --dport 53 -j B4_DNSTCP"}; !slices.Equal(removed, want) {
		t.Fatalf("with the listing refused the prune deleted %v, want the unscoped jump removed by its spec", removed)
	}
}
