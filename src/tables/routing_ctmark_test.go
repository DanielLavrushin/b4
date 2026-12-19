package tables

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func ctmarkDump(restored, claimed uint64) string {
	return fmt.Sprintf(`Chain b4r_test_pre (1 references)
    pkts      bytes target     prot opt in     out     source               destination
       4      212 RETURN     all  --  *      *       0.0.0.0/0            0.0.0.0/0            mark match 0x8000/0x8000
      16    18670 RETURN     all  --  xray0  *       0.0.0.0/0            0.0.0.0/0
%[1]d     4000 CONNMARK   all  --  br0    *       0.0.0.0/0            0.0.0.0/0            connmark match  0x40000000/0x40000000 ctdir ORIGINAL ! ctstate NEW CONNMARK restore mask 0x27fff
%[2]d    19890 MARK       all  --  br0    *       0.0.0.0/0            0.0.0.0/0            ctstate NEW match-set b4r_test_v4 dst MARK xset 0x5179/0x27fff
%[2]d    19890 CONNMARK   all  --  br0    *       0.0.0.0/0            0.0.0.0/0            ctstate NEW match-set b4r_test_v4 dst CONNMARK or 0x40000000
%[2]d    19890 CONNMARK   all  --  br0    *       0.0.0.0/0            0.0.0.0/0            ctstate NEW match-set b4r_test_v4 dst CONNMARK save mask 0x27fff
`, restored, claimed)
}

func TestASilentConnectionMarkIsNoticed(t *testing.T) {
	claimed, ok := routeCountChainHits(ctmarkDump(0, 80), func(l string) bool {
		return strings.Contains(l, "CONNMARK") && strings.Contains(l, "ctstate NEW")
	})
	if !ok {
		t.Fatal("the claim rules must be found in real iptables output")
	}
	if claimed != 160 {
		t.Fatalf("two claim rules of 80 packets each add up to 160, got %d", claimed)
	}

	restored, ok := routeCountChainHits(ctmarkDump(0, 80), func(l string) bool {
		return strings.Contains(l, "CONNMARK") && strings.Contains(l, "restore")
	})
	if !ok || restored != 0 {
		t.Fatalf("the restore rule must be found and read as zero, got %d ok=%v", restored, ok)
	}
}

func TestAWorkingConnectionMarkIsLeftAlone(t *testing.T) {
	restored, ok := routeCountChainHits(ctmarkDump(1, 80), func(l string) bool {
		return strings.Contains(l, "CONNMARK") && strings.Contains(l, "restore")
	})
	if !ok || restored == 0 {
		t.Fatalf("a router that keeps the connection mark shows restores, got %d ok=%v", restored, ok)
	}
}

func TestTheFallbackIsOnlyEmittedWhenTheMarkIsNotHeld(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)

	be := &mockRouteBackend{}
	routeAddMarkFallbackRules(be, "b4r_test_pre", false, "b4r_test_v4", 0x5179, []string{"br0"})
	if len(be.chainOps["b4r_test_pre"]) != 0 {
		t.Fatalf("while the connection mark is trusted the routing decision is carried on the connection, so "+
			"marking every packet again would route a flow that was deliberately left alone: %v",
			be.chainOps["b4r_test_pre"])
	}

	routeCTMarkHeld.Store(false)
	be = &mockRouteBackend{}
	routeAddMarkFallbackRules(be, "b4r_test_pre", false, "b4r_test_v4", 0x5179, []string{"br0", "br1"})
	if got := len(be.chainOps["b4r_test_pre"]); got != 2 {
		t.Fatalf("want one fallback per source interface, got %d in %v", got, be.chainOps["b4r_test_pre"])
	}
}

func TestTheFallbackIsEmittedWhereIptablesCannotHoldTheConnectionMark(t *testing.T) {
	familyResetGlobals(t)
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)
	stubBinaries(t, backendIPTables, backendIPTablesLegacy)
	origRun := run
	t.Cleanup(func() { run = origRun })

	connmarkRule := func(args []string) bool {
		return slices.Contains(args, "connmark") || slices.Contains(args, "CONNMARK")
	}
	for _, c := range []struct {
		name   string
		answer func(args []string) (string, error)
		want   int
		why    string
	}{
		{"connmark refused", func(args []string) (string, error) {
			if connmarkRule(args) {
				return "iptables v1.8.11 (legacy): Couldn't load match `connmark':No such file or directory", errors.New("exit status 2")
			}
			return "", nil
		}, 1, "without the connmark match the CONNMARK save and restore never install, so the verdict that the connection keeps its mark is never checked and only the first packet of each connection is routed"},
		{"connmark works", func(args []string) (string, error) { return "", nil }, 0,
			"a router that keeps the connection mark carries the routing decision on the connection"},
		{"probe chain removed by another program", func(args []string) (string, error) {
			if connmarkRule(args) || slices.Contains(args, "-S") {
				return "iptables: No chain/target/match by that name.", errors.New("exit status 1")
			}
			return "", nil
		}, 0, "a probe chain another program removed says nothing about the kernel, and the verdict is kept for the life of the process"},
		{"xtables lock held", func(args []string) (string, error) {
			if connmarkRule(args) {
				return "Another app is currently holding the xtables lock. Stopped waiting after 5s.", errors.New("exit status 4")
			}
			return "", nil
		}, 0, "a busy firewall says nothing about the kernel, and the verdict is kept for the life of the process"},
		{"out of memory", func(args []string) (string, error) {
			if connmarkRule(args) {
				return "iptables: Memory allocation problem.", errors.New("exit status 1")
			}
			return "", nil
		}, 0, "a moment of low memory says nothing about the kernel, and the verdict is kept for the life of the process"},
	} {
		t.Run(c.name, func(t *testing.T) {
			routeForgetCollectedConnmark()
			run = refuseDeletes(func(args ...string) (string, error) { return c.answer(args) })
			cmds := stickyIptRules(t, func(be *routeIptBackend) {
				be.legacy = true
				routeAddMarkFallbackRules(be, "b4r_test_pre", false, "b4r_test_v4", 0x5179, nil)
			})
			if got := countLinesWith(cmds, "--ctdir ORIGINAL -j MARK"); got != c.want {
				t.Fatalf("got %d fallback rules, want %d: %s:\n%s", got, c.want, c.why, strings.Join(cmds, "\n"))
			}
			if !routeCTMarkIsHeld() {
				t.Fatal("the fallback must not flip the stored verdict, which the monitor compares on every tick")
			}
		})
	}
}

func TestASetWaitsForAConclusiveConnmarkProbeBeforeItInstalls(t *testing.T) {
	familyResetGlobals(t)
	gwIsolate(t)
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)
	fw := stubRevertFirewall(t)
	stubBinaries(t, "ip", backendIPTables, backendIP6Tables, "ipset")
	cfg := familyTestConfig(true, false)
	set := gwTestSet("probe", "lo", "")
	cfg.Sets = []*config.SetConfig{set}
	st := gwResolvedState(cfg, set)
	be := &routeIptBackend{}

	busy := true
	modelled := run
	run = func(args ...string) (string, error) {
		if slices.Contains(args, "B4_CONNMARK_PROBE") && (slices.Contains(args, "connmark") || slices.Contains(args, "CONNMARK")) {
			if busy {
				return "Another app is currently holding the xtables lock. Stopped waiting after 5s.", errors.New("exit status 4")
			}
			return "iptables v1.8.11 (legacy): Couldn't load match `connmark':No such file or directory", errors.New("exit status 2")
		}
		return modelled(args...)
	}

	for attempt := 1; attempt <= 2; attempt++ {
		if err := routeEnsureRule(be, cfg, set, st, nil); err == nil {
			t.Fatalf("attempt %d: the set installed while the firewall had not answered whether it holds the connection mark; "+
				"nothing rebuilds an installed set when the probe later answers, so on a kernel without connmark it would route only the first packet of each connection", attempt)
		}
		for i, rules := range fw.setChains(be, st) {
			if len(rules) != 0 {
				t.Fatalf("attempt %d left %d rules in chain %d of a set that waits for the probe:\n%s", attempt, len(rules), i, strings.Join(rules, "\n"))
			}
		}
	}

	busy = false
	if err := routeEnsureRule(be, cfg, set, st, nil); err != nil {
		t.Fatalf("the retry after the firewall answered failed: %v", err)
	}
	if got := countLinesWith(fw.chainRules(be, st.chainPre, true), "--ctdir ORIGINAL -j MARK"); got == 0 {
		t.Fatalf("the retry installed the set without the per-packet mark on a firewall that refused the connmark match:\n%s",
			strings.Join(fw.chainRules(be, st.chainPre, true), "\n"))
	}
}

func TestAConnmarkProbeThatRanOutOfMemoryIsAskedAgainOnceMemoryIsBack(t *testing.T) {
	familyResetGlobals(t)
	gwIsolate(t)
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)
	fw := stubRevertFirewall(t)
	stubBinaries(t, "ip", backendIPTables, backendIP6Tables, "ipset")
	cfg := familyTestConfig(true, false)
	set := gwTestSet("probe", "lo", "")
	cfg.Sets = []*config.SetConfig{set}
	st := gwResolvedState(cfg, set)
	be := &routeIptBackend{}

	short := true
	modelled := run
	run = func(args ...string) (string, error) {
		if short && slices.Contains(args, "B4_CONNMARK_PROBE") && (slices.Contains(args, "connmark") || slices.Contains(args, "CONNMARK")) {
			return "iptables: Memory allocation problem.", errors.New("exit status 1")
		}
		return modelled(args...)
	}

	if err := routeEnsureRule(be, cfg, set, st, nil); err == nil {
		t.Fatal("the set installed on a connmark probe that ran out of memory, which answers nothing about the kernel")
	}
	short = false
	if err := routeEnsureRule(be, cfg, set, st, nil); err != nil {
		t.Fatalf("the retry once memory was back failed: %v", err)
	}
	if got := countLinesWith(fw.chainRules(be, st.chainPre, true), "--ctdir ORIGINAL -j MARK"); got != 0 {
		t.Fatalf("a moment of low memory left the per-packet fallback on a firewall that holds the connection mark:\n%s",
			strings.Join(fw.chainRules(be, st.chainPre, true), "\n"))
	}
	if !routeCollectedConnmarkUsable(be.legacy) {
		t.Fatal("a moment of low memory left the collected-IP guards off for the life of the process")
	}
}

func TestTheFallbackNeverOverwritesAMarkAlreadySet(t *testing.T) {
	cmds := stickyIptRules(t, func(be *routeIptBackend) {
		be.addMarkFallbackRule("b4r_test_pre", false, "b4r_test_v4", 0x5179, "br0")
	})
	c := cmds[0]
	if !strings.Contains(c, "-m mark --mark 0x0/0x27fff") {
		t.Fatalf("the fallback must only touch a packet the restore left unmarked, or it undoes the sticky "+
			"decision on every router where the connection mark does work: %q", c)
	}
	if !strings.Contains(c, "--match-set b4r_test_v4 dst") {
		t.Fatalf("the fallback must still be scoped to the set's destinations: %q", c)
	}
	if !strings.Contains(c, "-i br0") {
		t.Fatalf("the fallback must keep the set's source scope: %q", c)
	}
}

func TestOneQuietTickIsNotEnoughToGiveUpOnTheConnectionMark(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)

	if routeCTMarkSilent.Add(1) >= routeCTMarkConfirmations {
		t.Fatal("one look is not evidence: right after a restart every connection the set has claimed is still " +
			"in its handshake, so no packet has come back to be restored yet and a healthy router would be " +
			"mistaken for one that eats the mark")
	}
	if !routeCTMarkIsHeld() {
		t.Fatal("the mark must still be trusted after a single quiet look")
	}
}

func TestTheVerdictSurvivesARestart(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)

	dir := t.TempDir()
	cfg := config.NewConfig()
	cfg.ConfigPath = filepath.Join(dir, "config.json")

	routeLoadCTMarkVerdict(&cfg)
	if !routeCTMarkIsHeld() {
		t.Fatal("with no state on disk the connection mark starts out trusted")
	}

	routeCTMarkHeld.Store(false)
	routeSaveCTMarkVerdict()

	routeForgetCTMarkVerdict()
	routeLoadCTMarkVerdict(&cfg)
	if routeCTMarkIsHeld() {
		t.Fatal("whether the router keeps a connection mark is a property of its firmware, not of one b4 " +
			"process. Re-learning it after every restart costs every connection the set matches until the " +
			"check has enough packets to go on, which is the window the user hits on every deploy")
	}
}

func TestNoConfigPathMeansNoStateFile(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)

	cfg := config.NewConfig()
	cfg.ConfigPath = ""
	if p := routeCTMarkStatePath(&cfg); p != "" {
		t.Fatalf("without a config path there is nowhere safe to write, got %q", p)
	}
	routeLoadCTMarkVerdict(&cfg)
	routeSaveCTMarkVerdict()
	if !routeCTMarkIsHeld() {
		t.Fatal("a missing config path must leave the verdict alone rather than assume the worst")
	}
}

func TestTheFallbackReachesTheRoutersOwnTrafficToo(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)
	routeCTMarkHeld.Store(false)

	be := &mockRouteBackend{}
	cfg := familyTestConfig(true, false)
	set := familyTestSet()
	set.Routing.SourceInterfaces = nil
	set.Routing.RouterTraffic = config.RouterTrafficInclude

	st := buildRouteState(cfg, set)
	if !st.routerOut || st.srcScoped {
		t.Fatalf("this set must carry the router's own traffic for the case to exist: routerOut=%v srcScoped=%v",
			st.routerOut, st.srcScoped)
	}
	routeAddOutChainRules(be, cfg, nil, st, routeSetDeviceGate(cfg, set))

	fallbacks := 0
	for _, op := range be.chainOps[st.chainOut] {
		if op == "fallback" {
			fallbacks++
		}
	}
	if fallbacks == 0 {
		t.Fatalf("on a router that does not keep the connection mark, the set marks the first packet the "+
			"router sends and restores nothing after it, so every packet but the first leaves by the ordinary "+
			"uplink while the connection was made through the set's interface, and the far end drops it. That "+
			"is the same split path the fallback exists to close on the forwarding side: %v",
			be.chainOps[st.chainOut])
	}
}

const conntrackWithTag = `ipv4     2 tcp      6 299 ESTABLISHED src=192.168.1.100 dst=1.2.3.4 sport=1 dport=443 packets=9 bytes=1 src=1.2.3.4 dst=192.168.1.100 sport=443 dport=1 packets=1 bytes=1 [ASSURED] mark=1073762169 use=2
ipv4     2 udp      17 27 src=192.168.1.100 dst=8.8.8.8 sport=2 dport=53 packets=1 bytes=1 mark=0 use=2
`

const conntrackWithoutTag = `ipv4     2 tcp      6 299 ESTABLISHED src=192.168.1.100 dst=1.2.3.4 sport=1 dport=443 packets=9 bytes=1 src=1.2.3.4 dst=192.168.1.100 sport=443 dport=1 packets=1 bytes=1 [ASSURED] mark=7545 use=2
ipv4     2 udp      17 27 src=192.168.1.100 dst=8.8.8.8 sport=2 dport=53 packets=1 bytes=1 mark=6248 use=2
`

func writeConntrack(t *testing.T, body string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "nf_conntrack")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := conntrackPath
	conntrackPath = p
	t.Cleanup(func() { conntrackPath = prev })
}

func TestAQuietRestoreRuleAloneIsNotEvidence(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)
	writeConntrack(t, conntrackWithTag)

	quiet := ctmarkDump(0, 80)
	routeCheckCTMarkIn(quiet)
	routeCheckCTMarkIn(quiet)
	routeCheckCTMarkIn(quiet)

	if !routeCTMarkIsHeld() {
		t.Fatal("a set whose destinations never answer, or that only carries one-packet flows like DNS, claims " +
			"connection after connection without a single later packet in the original direction. The restore " +
			"rule is quiet for a reason that has nothing to do with the router keeping the mark, and the " +
			"connection table still shows b4's claim, so switching to fallback here would put every " +
			"established flow back at risk of being re-evaluated mid-connection")
	}
}

func TestTheVerdictFlipsWhenTheClaimIsNotOnTheConnection(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)
	writeConntrack(t, conntrackWithoutTag)

	quiet := ctmarkDump(0, 80)
	routeCheckCTMarkIn(quiet)
	if !routeCTMarkIsHeld() {
		t.Fatal("one look is not enough")
	}
	routeCheckCTMarkIn(quiet)
	if routeCTMarkIsHeld() {
		t.Fatal("b4 claimed 80 connections and the connection table carries its tag on none of them, which is " +
			"positive evidence that something else owns the mark rather than an inference from silence")
	}
}

func TestAnUnreadableConnectionTableDecidesNothing(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)
	prev := conntrackPath
	conntrackPath = filepath.Join(t.TempDir(), "absent")
	t.Cleanup(func() { conntrackPath = prev })

	quiet := ctmarkDump(0, 80)
	for i := 0; i < 5; i++ {
		routeCheckCTMarkIn(quiet)
	}
	if !routeCTMarkIsHeld() {
		t.Fatal("without the connection table b4 cannot tell the two cases apart, and guessing wrong costs " +
			"every established flow, so it must leave the verdict alone")
	}
}

func TestTwoQuietSetsAreOneObservationNotTwo(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)
	writeConntrack(t, conntrackWithoutTag)

	quiet := parseIptDump(ctmarkDump(0, 80))
	two := map[string]iptChainInfo{
		"b4r_a_pre": quiet["b4r_test_pre"],
		"b4r_b_pre": quiet["b4r_test_pre"],
	}

	routeCheckCTMarkFromDump(two)
	if !routeCTMarkIsHeld() {
		t.Fatal("two routed sets read in the same monitor pass are one look at the router, not two. Counting " +
			"them separately lets a second set stand in for the second tick and settles the question inside a " +
			"single pass, right after a restart when every claimed connection is still in its handshake")
	}

	routeCheckCTMarkFromDump(two)
	if routeCTMarkIsHeld() {
		t.Fatal("a second pass is a genuine second look and must be allowed to settle it")
	}
}

const conntrackTagOnlyOnAConnectionThatHasNotAnswered = `ipv4     2 tcp      6 118 SYN_SENT src=192.168.1.100 dst=1.2.3.4 sport=1 dport=443 packets=1 bytes=60 [UNREPLIED] src=1.2.3.4 dst=192.168.1.100 sport=443 dport=1 packets=0 bytes=0 mark=1073762169 use=2
ipv4     2 tcp      6 299 ESTABLISHED src=192.168.1.100 dst=1.2.3.4 sport=2 dport=443 packets=9 bytes=1 src=1.2.3.4 dst=192.168.1.100 sport=443 dport=2 packets=7 bytes=1 [ASSURED] mark=68669 use=2
`

func TestAClaimOnAConnectionThatHasNotAnsweredIsNotEvidence(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)
	writeConntrack(t, conntrackTagOnlyOnAConnectionThatHasNotAnswered)

	quiet := ctmarkDump(0, 80)
	routeCheckCTMarkIn(quiet)
	if !routeCTMarkIsHeld() {
		t.Fatal("one look is not enough")
	}
	routeCheckCTMarkIn(quiet)
	if routeCTMarkIsHeld() {
		t.Fatal("b4 writes the claim on the first packet, so a connection still in its handshake carries it on " +
			"every router, including the ones whose firmware owns the connection mark and overwrites it a " +
			"moment later. Reading that as proof settles the question for the life of the process, and the set " +
			"then routes the first packet of each connection through its interface and every packet after it " +
			"by the ordinary uplink")
	}
}

func TestAReplyingConnectionThatKeepsTheClaimStillSettlesIt(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)
	writeConntrack(t, conntrackWithTag)

	quiet := ctmarkDump(0, 80)
	routeCheckCTMarkIn(quiet)
	routeCheckCTMarkIn(quiet)
	routeCheckCTMarkIn(quiet)

	if !routeCTMarkIsHeld() {
		t.Fatal("a connection that has answered and still carries b4's claim is the one piece of positive " +
			"evidence that this router keeps the mark, and it must keep the set on the sticky path")
	}
}

func TestNATIsNotGatedOnTheConnectionMark(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)
	if !routeCTMarkIsHeld() {
		t.Fatal("this case only exists while the connection mark is trusted")
	}

	cmds := stickyIptRules(t, func(be *routeIptBackend) {
		be.addMasqueradeRule("b4r_test_nat", 0x5179, "xray0", false)
		be.addSNATRule("b4r_test_nat", "b4r_test_v4", "xray0", "10.0.0.1", 0x5179, false)
	})
	if len(cmds) != 2 {
		t.Fatalf("want one masquerade and one snat rule, got %v", cmds)
	}
	for _, c := range cmds {
		if strings.Contains(c, "connmark") {
			t.Fatalf("the source rewrite must not depend on the connection mark: b4 re-originates a packet "+
				"from its own socket whenever it fragments or fakes one, and that copy carries the set mark "+
				"but no claim on its connection, so the packet leaves the set's interface with the client's "+
				"own address and the far end answers where nothing is listening: %q", c)
		}
		if !strings.Contains(c, "-m mark --mark 0x5179/0x27fff") || !strings.Contains(c, "-o xray0") {
			t.Fatalf("the rule must stay scoped to the set's mark and its interface: %q", c)
		}
	}
}

func TestNftNATIsNotGatedOnTheConnectionMark(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)

	prev := runLogged
	var cmds []string
	runLogged = func(op string, args ...string) bool {
		cmds = append(cmds, strings.Join(args, " "))
		return true
	}
	t.Cleanup(func() { runLogged = prev })

	be := &routeNftBackend{}
	be.addMasqueradeRule("b4r_test_snat", 0x5179, "xray0", false)
	be.addSNATRule("b4r_test_snat", "b4r_test_v4", "xray0", "10.0.0.1", 0x5179, false)

	if len(cmds) == 0 {
		t.Fatal("no nft rules emitted")
	}
	for _, c := range cmds {
		if strings.Contains(c, "ct mark") {
			t.Fatalf("nftables must not gate the source rewrite on the connection mark either: %q", c)
		}
	}
}

const conntrackNothingHasAnsweredYet = `ipv4     2 tcp      6 118 SYN_SENT src=192.168.1.100 dst=1.2.3.4 sport=1 dport=443 packets=1 bytes=60 [UNREPLIED] src=1.2.3.4 dst=192.168.1.100 sport=443 dport=1 packets=0 bytes=0 mark=1073762169 use=2
ipv4     2 tcp      6 118 SYN_SENT src=192.168.1.100 dst=1.2.3.5 sport=2 dport=443 packets=1 bytes=60 [UNREPLIED] src=1.2.3.5 dst=192.168.1.100 sport=443 dport=2 packets=0 bytes=0 mark=1073762169 use=2
`

func TestAConnectionTableWhereNothingHasAnsweredDecidesNothing(t *testing.T) {
	routeForgetCTMarkVerdict()
	t.Cleanup(routeForgetCTMarkVerdict)
	writeConntrack(t, conntrackNothingHasAnsweredYet)

	quiet := ctmarkDump(0, 80)
	for i := 0; i < 5; i++ {
		routeCheckCTMarkIn(quiet)
	}
	if !routeCTMarkIsHeld() {
		t.Fatal("a connection table in which nothing has answered says nothing either way: on a router that " +
			"does keep the mark the restore rule has simply had no packet to act on yet, and giving up there " +
			"would put the set on per-packet marking for the life of the install on the strength of a sample " +
			"that never had the evidence in it")
	}
}

const conntrackProxiedWithoutTag = `ipv4     2 tcp      6 299 ESTABLISHED src=10.201.3.100 dst=198.51.100.7 sport=2 dport=443 packets=9 bytes=1 src=198.51.100.7 dst=10.201.3.100 sport=443 dport=2 packets=7 bytes=1 [ASSURED] mark=144333 use=2
`

func TestACollectedGuardTagIsNotAnInterfaceClaim(t *testing.T) {
	for _, guard := range []string{"b4r_proxy_v4c", "b4r_proxy_v6c"} {
		t.Run(guard, func(t *testing.T) {
			routeForgetCTMarkVerdict()
			t.Cleanup(routeForgetCTMarkVerdict)
			writeConntrack(t, conntrackProxiedWithoutTag)

			dump := ctmarkDump(0, 0) + `
Chain b4r_proxy_pre (1 references)
    pkts      bytes target     prot opt in     out     source               destination
      40     2400 CONNMARK   tcp  --  *      *       0.0.0.0/0            0.0.0.0/0            match-set ` + guard + ` dst tcp flags:0x17/0x02 ctstate NEW CONNMARK xset 0x233cd/0x27fff
      40     2400 CONNMARK   udp  --  *      *       0.0.0.0/0            0.0.0.0/0            match-set ` + guard + ` dst ctstate NEW CONNMARK xset 0x233cd/0x27fff
`
			chains := parseIptDump(dump)
			routeCheckCTMarkFromDump(chains)
			routeCheckCTMarkFromDump(chains)
			if !routeCTMarkIsHeld() {
				t.Fatal("an idle interface set next to a proxy consumer whose collected guard tagged 80 new connections gave up on the connection mark: the tag writes the proxy's mark without the interface claim bit, so those connections can never carry that bit, and counting the tag as an interface claim turns every answered proxied connection into evidence that the router overwrites the mark")
			}
		})
	}
}
