package tables

import (
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func deferredEgressCommands(t *testing.T, iface string, killSwitch bool) string {
	t.Helper()
	prevLogged, prevRun, prevDel, prevProto := runLogged, run, routeDelRuleLoop, routeIPSupportsProto
	var cmds []string
	runLogged = func(op string, args ...string) bool { cmds = append(cmds, strings.Join(args, " ")); return true }
	run = func(args ...string) (string, error) { return "", nil }
	routeDelRuleLoop = func(ipv6 bool, mark, table string) {
		ip := "ip"
		if ipv6 {
			ip = "ip -6"
		}
		cmds = append(cmds, ip+" rule del fwmark "+mark+" lookup "+table)
	}
	routeIPSupportsProto = func() bool { return false }
	t.Cleanup(func() {
		runLogged, run, routeDelRuleLoop, routeIPSupportsProto = prevLogged, prevRun, prevDel, prevProto
	})

	st := loopTestState(iface, false)
	st.setID = "deferred"
	st.killSwitch = killSwitch

	routeEnsurePolicyRouting(st, true, false)
	return strings.Join(cmds, "\n")
}

func TestAbsentEgressInterfaceInstallsNoBlackhole(t *testing.T) {
	emitted := deferredEgressCommands(t, "b4-no-such-iface0", false)

	if strings.Contains(emitted, "route replace blackhole default") {
		t.Fatalf("a set without the kill switch whose egress interface has never existed installed a blackhole default route. "+
			"A blackhole does not fall through to the main table, it ends the lookup with EINVAL, so every "+
			"address the set matches is dropped inside the kernel with no ICMP and no reset. With a large "+
			"geosite set that is most of what the network browses, and the router stops forwarding:\n%s", emitted)
	}
}

func TestAbsentEgressInterfaceInstallsNoPolicyRule(t *testing.T) {
	emitted := deferredEgressCommands(t, "b4-no-such-iface0", false)

	if strings.Contains(emitted, "rule add fwmark") {
		t.Fatalf("a set without the kill switch whose egress interface has never existed installed its fwmark rule, steering marked "+
			"packets into a table that cannot carry them:\n%s", emitted)
	}
}

func TestAbsentEgressInterfaceClearsAStaleBlackhole(t *testing.T) {
	emitted := deferredEgressCommands(t, "b4-no-such-iface0", false)

	if !strings.Contains(emitted, "route del blackhole default") {
		t.Fatalf("a blackhole left in the table by an earlier sync must be taken out when the interface is "+
			"gone and the kill switch is off, or it keeps dropping traffic with no rule left to explain it:\n%s", emitted)
	}
}

func TestAbsentEgressInterfaceWithTheKillSwitchIsHeldFromTheStart(t *testing.T) {
	emitted := deferredEgressCommands(t, "b4-no-such-iface0", true)

	blackhole := strings.Index(emitted, "route replace blackhole default")
	rule := strings.Index(emitted, "rule add fwmark")
	if blackhole < 0 || rule < 0 {
		t.Fatalf("a kill-switch set whose output interface has not appeared since b4 started, as after a reboot "+
			"before wg-quick or OpenVPN brings it up, needs its rule and its blackhole, or its traffic is marked, "+
			"finds no rule and leaves by the ordinary uplink with the router's real address:\n%s", emitted)
	}
	if blackhole > rule {
		t.Fatalf("the rule went in before the blackhole, so for a moment the set's traffic was pointed at an empty "+
			"table and fell through to the ordinary uplink:\n%s", emitted)
	}
	live := "rule del fwmark " + routeSetMarkRule(loopTestState("b4-no-such-iface0", false).mark) + " "
	if strings.Contains(emitted, live) || strings.Contains(emitted, "route del blackhole") {
		t.Fatalf("a kill-switch set waiting for its interface took its own rule or blackhole away:\n%s", emitted)
	}
}

func TestARouteWhoseInterfaceNeverAppearedIsPublishedWithoutItsRule(t *testing.T) {
	familyResetGlobals(t)
	rpFilterHarness(t, map[string]string{"all": "0", "lo": "0"})
	prevSeen, prevRoutes := routeIfaceSeen, routeSetRoutes.Load()
	routeIfaceSeen = make(map[string]bool)
	t.Cleanup(func() {
		routeIfaceSeen = prevSeen
		routeSetRoutes.Store(prevRoutes)
	})
	publish := func(iface string, killSwitch bool) SetRoute {
		t.Helper()
		deferredEgressCommands(t, iface, killSwitch)
		st := loopTestState(iface, false)
		st.setID = "deferred"
		st.killSwitch = killSwitch
		routeRuleCache["deferred"] = st
		routePublishMarksLocked()
		r, ok := RoutingSetRoute("deferred")
		if !ok {
			t.Fatal("the set's route was not published")
		}
		return r
	}

	if r := publish("b4-no-such-iface0", false); !r.RuleMissing {
		t.Fatal("a set whose interface never appeared has no ip rule, yet its route was published as installed, so b4's own Telegram dials took its mark and left by the uplink with no warning")
	}
	if r := publish("b4-no-such-iface0", true); r.RuleMissing {
		t.Fatal("a kill-switch set waiting for its interface has its rule and blackhole, yet its route was published as missing, so b4's own Telegram dials skipped its mark and left by the uplink the kill switch closes")
	}
	if r := publish("lo", false); r.RuleMissing {
		t.Fatal("once the interface exists and its rule is added, the route must be published as installed again")
	}
}

func TestARouteWhoseInterfaceIsSeenLaterIsPublishedWithItsRule(t *testing.T) {
	if !hasBinary("ip") {
		t.Skip("no ip binary")
	}
	for name, appear := range map[string]func(*config.Config){
		"link watcher": func(cfg *config.Config) { routeReinstallForInterface(cfg, "lo", func() bool { return false }) },
		"rule check":   RoutingReconcilePolicyRules,
	} {
		t.Run(name, func(t *testing.T) {
			familyResetGlobals(t)
			rpFilterHarness(t, map[string]string{"all": "0", "lo": "0"})
			prevRun, prevProto, prevSeen, prevRoutes := run, routeIPSupportsProto, routeIfaceSeen, routeSetRoutes.Load()
			run = func(args ...string) (string, error) { return "", nil }
			routeIPSupportsProto = func() bool { return false }
			routeIfaceSeen = make(map[string]bool)
			t.Cleanup(func() {
				run, routeIPSupportsProto, routeIfaceSeen = prevRun, prevProto, prevSeen
				routeSetRoutes.Store(prevRoutes)
			})

			cfg := config.NewConfig()
			set := config.NewSetConfig()
			set.Id, set.Enabled = "late", true
			set.Routing.Enabled, set.Routing.Mode, set.Routing.EgressInterface = true, config.RoutingModeInterface, "lo"
			cfg.Sets = []*config.SetConfig{&set}
			st := loopTestState("lo", set.RoutingIncludesRouterTraffic())
			st.setID = "late"
			routeRuleCache["late"] = st
			routePublishMarksLocked()
			if r, ok := RoutingSetRoute("late"); !ok || !r.RuleMissing {
				t.Fatal("before b4 has seen the interface the route has no rule and must be published that way")
			}

			appear(&cfg)
			if r, ok := RoutingSetRoute("late"); !ok || r.RuleMissing {
				t.Fatalf("the %s put the set's rule in place but the route stayed published without it, so b4's own Telegram dials kept leaving as if there were no set", name)
			}
		})
	}
}

func TestPresentEgressInterfaceStillGetsItsRuleAndKillSwitch(t *testing.T) {
	rpFilterHarness(t, map[string]string{"all": "0", "lo": "0"})
	prevSeen := routeIfaceSeen
	routeIfaceSeen = make(map[string]bool)
	t.Cleanup(func() { routeIfaceSeen = prevSeen })
	emitted := deferredEgressCommands(t, "lo", true)

	if !strings.Contains(emitted, "rule add fwmark") {
		t.Fatalf("an interface that exists must still get its policy rule:\n%s", emitted)
	}
	if !strings.Contains(emitted, "route replace blackhole default") {
		t.Fatalf("the kill switch must still arm for an interface that exists, that is the whole feature:\n%s", emitted)
	}
}

func TestAnInterfaceSetsStandingRuleIsNotAddedAgain(t *testing.T) {
	rpFilterHarness(t, map[string]string{"all": "0", "lo": "0"})
	prevSeen, prevLines := routeIfaceSeen, routeRuleLines
	routeIfaceSeen = make(map[string]bool)
	t.Cleanup(func() {
		routeIfaceSeen = prevSeen
		routeRuleLines = prevLines
	})
	routeRuleLines = func(fam routeFamily) ([]string, bool) {
		return []string{"0:\tfrom all lookup local", "10169:\tfrom all fwmark 0x4d05/0x27fff lookup 169"}, true
	}

	emitted := deferredEgressCommands(t, "lo", true)

	if strings.Contains(emitted, "rule add fwmark") {
		t.Fatalf("the set's rule was standing and a rebuild added it again. An old kernel takes an identical "+
			"rule a second time instead of refusing it (3.16 does, 4.9 refuses it), so on such a router every rebuild and every return of "+
			"the interface leaves one more copy, each walked for every packet the router routes:\n%s", emitted)
	}
	if strings.Contains(emitted, "rule del fwmark 0x4d05/0x27fff") {
		t.Fatalf("the rule in use was deleted during a rebuild:\n%s", emitted)
	}
}

func TestAVanishedInterfaceKeepsItsKillSwitch(t *testing.T) {
	prev := routeIfaceSeen
	routeIfaceSeen = map[string]bool{"b4-gone0": true}
	t.Cleanup(func() { routeIfaceSeen = prev })

	emitted := deferredEgressCommands(t, "b4-gone0", true)

	if !strings.Contains(emitted, "route replace blackhole default") {
		t.Fatalf("an interface that carried the set and then went away must blackhole, not leak. Without the "+
			"blackhole the mark rule still fires, no rule matches the mark, the lookup falls through to the "+
			"main table and the set leaves by the ordinary uplink with the router's real address, which is "+
			"exactly what the kill switch exists to stop:\n%s", emitted)
	}
	if !strings.Contains(emitted, "rule add fwmark") {
		t.Fatalf("the blackhole is only reached through the set's own rule, so the rule has to stay:\n%s", emitted)
	}
}

func TestTheTableIsPopulatedBeforeTrafficIsPointedAtIt(t *testing.T) {
	rpFilterHarness(t, map[string]string{"all": "0", "lo": "0"})
	prevSeen := routeIfaceSeen
	routeIfaceSeen = make(map[string]bool)
	t.Cleanup(func() { routeIfaceSeen = prevSeen })
	emitted := deferredEgressCommands(t, "lo", true)

	route := strings.Index(emitted, "route replace default")
	rule := strings.Index(emitted, "rule add fwmark")
	if route < 0 || rule < 0 {
		t.Fatalf("want both a default route and a policy rule:\n%s", emitted)
	}
	if route > rule {
		t.Fatalf("the policy rule went in before the table had a route in it. For the window between the two "+
			"the table holds nothing but the kill switch, so every packet the set matches is dropped, and if "+
			"the route install fails it stays that way:\n%s", emitted)
	}
}

func TestTheLivePolicyRuleIsNeverDeletedBeforeItIsReAdded(t *testing.T) {
	prev := routeDelRuleLoop
	var deleted []string
	routeDelRuleLoop = func(ipv6 bool, mark, table string) { deleted = append(deleted, mark) }
	t.Cleanup(func() { routeDelRuleLoop = prev })

	const mark = uint32(0x4d05)
	routeDelStaleRuleForms(mark, "169")

	live := routeSetMarkRule(mark)
	for _, m := range deleted {
		if m == live {
			t.Fatalf("b4 asked to delete %q, the very rule it is about to add back. Between the two the packet "+
				"carries the set's mark and nothing points it at the set's table, so it takes the main table "+
				"and leaves by the ordinary uplink with the router's own address", live)
		}
	}
}

func TestStaleRuleShapesAreStillCleanedUp(t *testing.T) {
	prev := routeDelRuleLoop
	var deleted []string
	routeDelRuleLoop = func(ipv6 bool, mark, table string) {
		if !ipv6 {
			deleted = append(deleted, mark)
		}
	}
	t.Cleanup(func() { routeDelRuleLoop = prev })

	const mark = uint32(0x4d05)
	routeDelStaleRuleForms(mark, "169")

	want := []string{"0x4d05/0xffffffff", "0x4d05/0x4d05"}
	for _, w := range want {
		found := false
		for _, d := range deleted {
			if d == w {
				found = true
			}
		}
		if !found {
			t.Fatalf("an older b4 wrote the rule as %q, and a leftover copy still steers traffic into the "+
				"set's table, so it has to go even though the shape in use stays: deleted %v", w, deleted)
		}
	}
}
