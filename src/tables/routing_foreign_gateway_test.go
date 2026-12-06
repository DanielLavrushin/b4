package tables

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

type foreignGatewayRun struct {
	routes []string
	ran    []string
}

func foreignGatewayRoute(t *testing.T, iface string, linkType int, tableAll string, rules []string) *foreignGatewayRun {
	t.Helper()
	prevRun, prevLogged, prevProto, prevLines, prevCache := run, runLogged, routeIPSupportsProto, routeRuleLines, routeRuleCache
	t.Cleanup(func() {
		run, runLogged, routeIPSupportsProto, routeRuleLines, routeRuleCache = prevRun, prevLogged, prevProto, prevLines, prevCache
	})
	gwStubLinks(t, map[string]int{iface: linkType})
	stubRtTableNames(t, map[int]string{})
	routeIPSupportsProto = func() bool { return true }
	routeRuleCache = map[string]routeState{}
	routeRuleLines = func(routeFamily) ([]string, bool) { return rules, true }

	r := &foreignGatewayRun{}
	run = func(args ...string) (string, error) {
		line := strings.Join(args, " ")
		r.ran = append(r.ran, line)
		if line == "ip -4 route show table all" {
			return tableAll, nil
		}
		return "", nil
	}
	runLogged = func(op string, args ...string) bool {
		r.routes = append(r.routes, strings.Join(args, " "))
		return true
	}
	routeReplaceDefaultRoute(iface, "", "", "150", false)
	return r
}

func (r *foreignGatewayRun) only(t *testing.T, want, why string) {
	t.Helper()
	if len(r.routes) != 1 || r.routes[0] != want {
		t.Fatalf("%s\nwant: %s\ngot:\n%s", why, want, strings.Join(r.routes, "\n"))
	}
}

const foreignDirect = "ip route replace default dev lo proto 155 table 150"

func TestTheTableARuleForTheInterfacesAddressNamesGivesTheNextHop(t *testing.T) {
	r := foreignGatewayRoute(t, "lo", routeArphrdEther,
		"default via 10.20.0.1 dev lo table 16386 proto static\n"+
			"default via 10.30.0.1 dev lo table 16390 proto static\n"+
			"local 127.0.0.1 dev lo table local proto kernel scope host src 127.0.0.1\n",
		[]string{
			"0:\tfrom all lookup local",
			"1154:\tfrom 127.0.0.1 lookup 16386",
			"32766:\tfrom all lookup main",
		})
	r.only(t, "ip route replace default via 10.20.0.1 dev lo proto 155 table 150",
		"on KeeneticOS a second WAN's default route lives only in the table its 'from <address> lookup 1638x' "+
			"rule names, never in main. Without that next hop the set's table gets 'default dev <iface>' and every "+
			"destination is ARPed for on the link, so nothing answers")
}

func TestTablesThatAgreeOnTheInterfacesGatewayGiveTheNextHop(t *testing.T) {
	r := foreignGatewayRoute(t, "lo", routeArphrdEther,
		"default via 10.20.0.1 dev lo table 16386 proto static\n"+
			"default via 10.20.0.1 dev lo table wan2 proto static\n"+
			"default via 10.99.0.1 dev eth9 table 16390 proto static\n",
		[]string{"0:\tfrom all lookup local", "32766:\tfrom all lookup main"})
	r.only(t, "ip route replace default via 10.20.0.1 dev lo proto 155 table 150",
		"every table with a default through the interface names the same router, so that router is the next hop")
}

func TestAnIPv6DefaultInAnotherTableIsNoIPv4NextHop(t *testing.T) {
	r := foreignGatewayRoute(t, "lo", routeArphrdEther,
		"default via 10.20.0.1 dev lo table 16386 proto static\n"+
			"default via fe80::1 dev lo table 16390 proto static metric 1024 pref medium\n"+
			"default via 2001:db8::1 dev lo table 16391 proto static metric 1024 pref medium\n",
		[]string{"0:\tfrom all lookup local", "32766:\tfrom all lookup main"})
	r.only(t, "ip route replace default via 10.20.0.1 dev lo proto 155 table 150",
		"a dump of every table can carry IPv6 routes as well; an IPv6 router through the interface is no "+
			"candidate for the IPv4 route and must not make the IPv4 tables look as if they disagree")
	for _, line := range r.ran {
		if strings.HasPrefix(line, "ip route show table all") {
			t.Fatalf("the IPv4 lookup asked for every table without -4, so iproute2 dumps both families: %v", r.ran)
		}
	}
}

func TestTablesThatDisagreeOnTheInterfacesGatewayGiveNoNextHop(t *testing.T) {
	r := foreignGatewayRoute(t, "lo", routeArphrdEther,
		"default via 10.20.0.1 dev lo table 16386 proto static\n"+
			"default via 10.30.0.1 dev lo table 16390 proto static\n",
		[]string{"0:\tfrom all lookup local", "32766:\tfrom all lookup main"})
	r.only(t, foreignDirect, "two tables name different routers on the interface and no rule ties one to its "+
		"address, so b4 cannot tell which one the set should use and the set's table gets 'default dev lo'")
}

func TestB4sOwnTablesNeverGiveTheNextHop(t *testing.T) {
	r := foreignGatewayRoute(t, "lo", routeArphrdEther,
		"default via 10.40.0.1 dev lo table 150\n"+
			"default via 10.50.0.1 dev lo table 200 proto 155\n",
		[]string{"0:\tfrom all lookup local", "32766:\tfrom all lookup main"})
	r.only(t, foreignDirect, "the set's own table and any route b4 tagged with its proto are b4's earlier "+
		"output; reading a next hop back from them keeps a stale gateway alive after the user removed it")
}

func TestOnlyAnEthernetLinkLooksForTheNextHopInOtherTables(t *testing.T) {
	r := foreignGatewayRoute(t, "lo", gwLinkTun,
		"default via 10.20.0.1 dev lo table 16386 proto static\n",
		[]string{"0:\tfrom all lookup local", "1154:\tfrom 127.0.0.1 lookup 16386", "32766:\tfrom all lookup main"})
	r.only(t, foreignDirect, "a tunnel, WireGuard or PPP link needs no next hop, so its route stays 'default dev'")
	for _, line := range r.ran {
		if strings.Contains(line, "route show table all") {
			t.Fatalf("a non-Ethernet link read every routing table for a next hop it does not need: %v", r.ran)
		}
	}
}

func TestASetSentOutOfAnEthernetLinkWithoutAGatewayIsWarnedOnce(t *testing.T) {
	gwIsolate(t)
	buf := captureTablesLog(t)
	prevLogged, prevRun, prevDel, prevProto := runLogged, run, routeDelRuleLoop, routeIPSupportsProto
	t.Cleanup(func() {
		runLogged, run, routeDelRuleLoop, routeIPSupportsProto = prevLogged, prevRun, prevDel, prevProto
	})
	runLogged = func(string, ...string) bool { return true }
	run = func(args ...string) (string, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, " rule del ") || strings.Contains(joined, " -D ") {
			return "", errors.New("stub: no such rule")
		}
		return "", nil
	}
	routeDelRuleLoop = func(bool, string, string) {}
	routeIPSupportsProto = func() bool { return false }

	st := loopTestState("lo", false)
	st.setID = "c0ffee-set-id"
	st.set = &config.SetConfig{Id: st.setID, Name: "Second WAN"}

	routeMu.Lock()
	prevCache := routeRuleCache
	routeRuleCache = map[string]routeState{}
	routeEnsurePolicyRouting(st, true, false)
	routeEnsurePolicyRouting(st, true, false)
	routeRuleCache = prevCache
	routeMu.Unlock()

	var warned []string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "without a gateway") {
			warned = append(warned, line)
		}
	}
	if len(warned) != 1 {
		t.Fatalf("a set sent straight out of an Ethernet link gets no answer from anything behind a router, and "+
			"the only fix is the set's Gateway field, so that has to be said once per set, got %d warnings:\n%s",
			len(warned), buf.String())
	}
	if !strings.Contains(warned[0], "set 'Second WAN'") || !strings.Contains(warned[0], "Gateway") {
		t.Fatalf("the warning has to name the set and the Gateway field the user fills in: %q", warned[0])
	}
}

type nextHopRetryRun struct {
	cfg    *config.Config
	st     routeState
	dumps  int
	viaFor int
}

func nextHopRetryRig(t *testing.T, tableAll string, viaAccepted bool, mods ...func(*routeState)) *nextHopRetryRun {
	t.Helper()
	gwIsolate(t)
	stubRtTableNames(t, map[int]string{})
	prevRun, prevLogged, prevDel, prevProto, prevLines, prevCache := run, runLogged, routeDelRuleLoop, routeIPSupportsProto, routeRuleLines, routeRuleCache
	t.Cleanup(func() {
		routeMu.Lock()
		run, runLogged, routeDelRuleLoop, routeIPSupportsProto, routeRuleLines, routeRuleCache = prevRun, prevLogged, prevDel, prevProto, prevLines, prevCache
		routeMu.Unlock()
	})
	cfg := config.NewConfig()
	r := &nextHopRetryRun{cfg: &cfg}
	r.cfg.Queue.IPv4Enabled, r.cfg.Queue.IPv6Enabled = true, false
	run = func(args ...string) (string, error) {
		line := strings.Join(args, " ")
		if strings.Contains(line, " rule del ") || strings.Contains(line, " -D ") {
			return "", errors.New("stub: no such rule")
		}
		if strings.HasSuffix(line, "route show table all") {
			r.dumps++
			if line == "ip -4 route show table all" {
				return tableAll, nil
			}
		}
		return "", nil
	}
	runLogged = func(op string, args ...string) bool {
		if strings.Contains(strings.Join(args, " "), " via ") {
			r.viaFor++
			return viaAccepted
		}
		return true
	}
	routeDelRuleLoop = func(bool, string, string) {}
	routeIPSupportsProto = func() bool { return false }
	routeRuleLines = func(routeFamily) ([]string, bool) {
		return []string{"0:\tfrom all lookup local", "32766:\tfrom all lookup main"}, true
	}

	st := loopTestState("lo", false)
	st.setID = "c0ffee-retry"
	st.set = &config.SetConfig{Id: st.setID, Name: "Second WAN"}
	st.ipv4 = true
	for _, mod := range mods {
		mod(&st)
	}
	r.st = st
	routeMu.Lock()
	routeRuleCache = map[string]routeState{st.setID: st}
	routeMu.Unlock()
	r.reinstall()
	return r
}

func (r *nextHopRetryRun) reinstall() {
	routeMu.Lock()
	routeEnsurePolicyRouting(r.st, true, false)
	routeMu.Unlock()
}

func (r *nextHopRetryRun) passes(n int, count func() int) []int {
	var tried []int
	for pass := 1; pass <= n; pass++ {
		before := count()
		RoutingReconcilePolicyRules(r.cfg)
		if count() > before {
			tried = append(tried, pass)
		}
	}
	return tried
}

func TestASetWithoutAGatewayLooksForOneAgainAtOnceThenLessOften(t *testing.T) {
	r := nextHopRetryRig(t, "", true)
	tried := r.passes(200, func() int { return r.dumps })
	want := []int{1, 3, 6, 11, 20, 37, 70, 135, 200}
	if !slices.Equal(tried, want) {
		t.Fatalf("the monitor's first pass after the set was installed has to look for a next hop at once, so a "+
			"second WAN that gets its gateway a moment later is picked up within one monitor_interval; after that "+
			"every miss doubles the wait, up to 64 passes, so a set that never gets one does not dump every routing "+
			"table on each pass for as long as b4 runs\nwant the lookups on passes %v\ngot %v", want, tried)
	}
}

func TestAGatewayTheKernelRefusesIsTriedLessAndLessOften(t *testing.T) {
	buf := captureTablesLog(t)
	r := nextHopRetryRig(t, "default via 10.20.0.1 dev lo table 16386 proto static\n", false)
	tried := r.passes(40, func() int { return r.viaFor })
	want := []int{1, 3, 6, 11, 20, 37}
	if !slices.Equal(tried, want) {
		t.Fatalf("another table names a router through the interface, but the kernel refuses a route via it; "+
			"writing it again on every pass logs a failed ip route on each one, so the retries have to space out "+
			"too\nwant the attempts on passes %v\ngot %v", want, tried)
	}
	if n := strings.Count(buf.String(), "without a gateway"); n != 1 {
		t.Fatalf("the set still has no next hop after every attempt; it is said once, got %d:\n%s", n, buf.String())
	}
	if strings.Contains(buf.String(), "now has a gateway") {
		t.Fatalf("a refused route is no gateway, yet the set was reported as having one:\n%s", buf.String())
	}
}

func TestAReinstallThatStillFindsNoGatewayLooksAgainOnTheNextPass(t *testing.T) {
	r := nextHopRetryRig(t, "", true)
	r.passes(40, func() int { return r.dumps })
	r.reinstall()
	tried := r.passes(3, func() int { return r.dumps })
	if len(tried) == 0 || tried[0] != 1 {
		t.Fatalf("a reinstall comes from a link event or a rebuild, the moments a second WAN's table is being "+
			"filled; if that reinstall still misses, the set has to be looked at again on the next monitor pass, "+
			"not after the wait grown while the link was gone, got lookups on passes %v", tried)
	}
}

func TestARouteTheKernelRefusesOutrightIsTriedLessAndLessOften(t *testing.T) {
	r := nextHopRetryRig(t, "default via 10.20.0.1 dev lo table 16386 proto static\n", false)
	refuseVia := runLogged
	runLogged = func(op string, args ...string) bool {
		if strings.Contains(strings.Join(args, " "), "route replace default") {
			refuseVia(op, args...)
			return false
		}
		return refuseVia(op, args...)
	}
	tried := r.passes(40, func() int { return r.viaFor })
	want := []int{1, 3, 6, 11, 20, 37}
	if !slices.Equal(tried, want) {
		t.Fatalf("the kernel refuses both the route via the router and the direct one; a retry from the monitor "+
			"that fails like that must keep its wait, or every pass logs two failed ip routes\nwant the attempts on "+
			"passes %v\ngot %v", want, tried)
	}
}

func TestAReinstallWhoseRouteTheKernelRefusesLooksAgainOnTheNextPass(t *testing.T) {
	r := nextHopRetryRig(t, "", true)
	r.passes(40, func() int { return r.dumps })
	accept := runLogged
	runLogged = func(op string, args ...string) bool {
		if strings.Contains(strings.Join(args, " "), "route replace default") {
			return false
		}
		return accept(op, args...)
	}
	r.reinstall()
	runLogged = accept
	tried := r.passes(3, func() int { return r.dumps })
	if len(tried) == 0 || tried[0] != 1 {
		t.Fatalf("a reinstall comes from a link event or a rebuild; when the kernel refuses its default route there, "+
			"the set has to be looked at again on the next monitor pass, not after the wait grown while no gateway "+
			"was found, got lookups on passes %v", tried)
	}
}

func TestALinkThatNeedsNoNextHopDoesNotClaimAGateway(t *testing.T) {
	buf := captureTablesLog(t)
	r := nextHopRetryRig(t, "", true)
	if !strings.Contains(buf.String(), "without a gateway") {
		t.Fatalf("the rig's Ethernet link without a gateway has to warn first:\n%s", buf.String())
	}
	gwStubLinks(t, map[string]int{"lo": gwLinkTun})
	r.reinstall()
	if strings.Contains(buf.String(), "now has a gateway") {
		t.Fatalf("the set's link is now a tunnel and its table got 'default dev lo'; that needs no next hop, but it "+
			"is no gateway either, so the log must not say one was found:\n%s", buf.String())
	}
	tried := r.passes(3, func() int { return r.dumps })
	if len(tried) != 0 {
		t.Fatalf("a set that needs no next hop any more must drop out of the retry, got lookups on passes %v", tried)
	}
}

func TestTheNoGatewayWarningDoesNotAskForAGatewayTheSetAlreadyHasForTheOtherFamily(t *testing.T) {
	buf := captureTablesLog(t)
	nextHopRetryRig(t, "", true, func(st *routeState) {
		st.egressGW = "2001:db8:60::1"
		st.gwV6 = "2001:db8:60::1"
		st.ipv6 = true
	})
	var warned string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "without a gateway") {
			warned = line
		}
	}
	if warned == "" {
		t.Fatalf("the set's IPv4 traffic has no next hop and has to be warned about:\n%s", buf.String())
	}
	if strings.Contains(warned, "fill in the set's Gateway") || !strings.Contains(warned, "2001:db8:60::1") {
		t.Fatalf("the Gateway field holds one address and the set's is IPv6; telling the user to fill it in with "+
			"the IPv4 router would take the IPv6 one away, so the warning has to name the address that is there "+
			"and say that the field takes one: %q", warned)
	}
}

func gatewaySyncRig(t *testing.T, addrs ...string) *lockedBuffer {
	t.Helper()
	familyResetGlobals(t)
	stubRetryState(t)
	gwIsolate(t)
	gwStubCommands(t)
	inner := run
	run = func(args ...string) (string, error) {
		line := strings.Join(args, " ")
		if strings.Contains(line, " rule del ") || strings.Contains(line, " -D ") {
			return "", errors.New("stub: no such rule")
		}
		return inner(args...)
	}
	stubBinaries(t, "ip")
	gwStubHost(t, map[string][]string{"lo": addrs})
	routeEngine = &mockRouteBackend{}
	return captureTablesLog(t)
}

func noGatewayWarnings(buf *lockedBuffer) []string {
	var out []string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "straight out of") {
			out = append(out, line)
		}
	}
	return out
}

func TestTheNoGatewayWarningClaimsNothingForAnIPv6GatewayB4Refused(t *testing.T) {
	buf := gatewaySyncRig(t, "192.0.2.10/24")
	cfg := familyTestConfig(true, true)
	cfg.Sets = []*config.SetConfig{gwTestSet("refused", "lo", "2001:db8:60::1")}
	RoutingSyncConfig(cfg)
	if gw := gwCachedState(t, "refused").gwV6; gw != "" {
		t.Fatalf("the rig's link has no IPv6 network, so b4 has to refuse the IPv6 gateway, got %q", gw)
	}
	warned := noGatewayWarnings(buf)
	if len(warned) != 1 {
		t.Fatalf("the set's IPv4 traffic has no next hop and has to be warned about once, got %d:\n%s", len(warned), buf.String())
	}
	if strings.Contains(warned[0], "serves") || !strings.Contains(warned[0], "2001:db8:60::1") {
		t.Fatalf("b4 refused the IPv6 gateway one line earlier, so it serves no traffic; the warning may name the "+
			"address in the field, but must not say it carries the set's IPv6 traffic: %q", warned[0])
	}
}

func TestNoWarningClaimsADirectRouteTheKernelRefused(t *testing.T) {
	buf := gatewaySyncRig(t, "192.0.2.10/24")
	inner := runLogged
	runLogged = func(op string, args ...string) bool {
		if strings.Contains(strings.Join(args, " "), "route replace default") {
			return false
		}
		return inner(op, args...)
	}
	cfg := familyTestConfig(true, false)
	cfg.Sets = []*config.SetConfig{gwTestSet("link-down", "lo", "")}
	RoutingSyncConfig(cfg)
	if warned := noGatewayWarnings(buf); len(warned) != 0 {
		t.Fatalf("the kernel refused the route without a gateway too, as it does on a link that is down, so the "+
			"set's table got no default route at all; saying the set sends its traffic straight out of the "+
			"interface is false:\n%s", strings.Join(warned, "\n"))
	}
}

func TestTheNoGatewayWarningIsRepeatedWhenItsAdviceChanges(t *testing.T) {
	buf := gatewaySyncRig(t, "192.0.2.10/24", "2001:db8:60::10/64")
	cfg := familyTestConfig(true, false)
	cfg.Sets = []*config.SetConfig{gwTestSet("toggle", "lo", "2001:db8:60::1")}
	RoutingSyncConfig(cfg)
	next := familyTestConfig(true, true)
	next.Sets = []*config.SetConfig{gwTestSet("toggle", "lo", "2001:db8:60::1")}
	RoutingSyncConfig(next)

	warned := noGatewayWarnings(buf)
	if len(warned) != 2 {
		t.Fatalf("turning IPv6 on makes the IPv6 Gateway count, so the advice for the IPv4 next hop changes and has "+
			"to be logged again; otherwise the only line left still says to put the IPv4 router into the field, "+
			"which would take the IPv6 gateway away. Got %d warnings:\n%s", len(warned), buf.String())
	}
	if !strings.Contains(warned[0], "fill in the set's Gateway") || strings.Contains(warned[1], "fill in the set's Gateway") {
		t.Fatalf("with IPv6 off the field is free for the IPv4 router; with IPv6 on it is not:\n%s\n%s", warned[0], warned[1])
	}
}

func TestWithIPv6OffTheNoGatewayWarningStillAsksForTheIPv4Router(t *testing.T) {
	buf := captureTablesLog(t)
	nextHopRetryRig(t, "", true, func(st *routeState) { st.egressGW = "2001:db8:60::1" })
	var warned string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "without a gateway") {
			warned = line
		}
	}
	if !strings.Contains(warned, "fill in the set's Gateway") {
		t.Fatalf("with IPv6 support off b4 ignores the set's IPv6 Gateway, so replacing it with the IPv4 router "+
			"takes nothing away and is the fix; the warning has to say so: %q", warned)
	}
}

func TestTheNoGatewayWarningDoesNotAskToFillInAGatewayB4CouldNotUse(t *testing.T) {
	buf := gatewaySyncRig(t, "192.0.2.10/24")
	cfg := familyTestConfig(true, false)
	cfg.Sets = []*config.SetConfig{gwTestSet("off-link", "lo", "198.51.100.1")}
	RoutingSyncConfig(cfg)
	if gw := gwCachedState(t, "off-link").gwV4; gw != "" {
		t.Fatalf("198.51.100.1 is not on the rig's link, so b4 has to refuse it as the gateway, got %q", gw)
	}
	warned := noGatewayWarnings(buf)
	if len(warned) != 1 {
		t.Fatalf("the set's IPv4 traffic has no next hop and has to be warned about once, got %d:\n%s", len(warned), buf.String())
	}
	if strings.Contains(warned[0], "fill in the set's Gateway") || !strings.Contains(warned[0], "holds 198.51.100.1") {
		t.Fatalf("the Gateway field already holds 198.51.100.1, so asking to fill it in sends the user looking for an "+
			"empty field; the warning has to name the address that is there and say it must be replaced: %q", warned[0])
	}
}

func TestARefusedSetGatewayIsTriedAgainOnALinkWithoutAnotherRouter(t *testing.T) {
	buf := captureTablesLog(t)
	r := nextHopRetryRig(t, "", false, func(st *routeState) {
		st.egressGW = "192.0.2.1"
		st.gwV4 = "192.0.2.1"
	})
	if !strings.Contains(buf.String(), "without a gateway") || !strings.Contains(buf.String(), "holds 192.0.2.1") {
		t.Fatalf("precondition: the kernel refused the set's Gateway and the link has no other router, so the set "+
			"has to be on 'default dev lo' with the no-gateway warning naming its Gateway:\n%s", buf.String())
	}
	var setGateway []string
	runLogged = func(op string, args ...string) bool {
		line := strings.Join(args, " ")
		if strings.Contains(line, " via 192.0.2.1 dev lo") {
			setGateway = append(setGateway, line)
		}
		return true
	}
	tried := r.passes(3, func() int { return len(setGateway) })
	if len(tried) == 0 || tried[0] != 1 {
		t.Fatalf("the set's Gateway 192.0.2.1 passed b4's own check and only the kernel refused it; the monitor's "+
			"next pass has to try it again even though no other router is found on the link, got attempts on "+
			"passes %v", tried)
	}
	if !strings.Contains(buf.String(), "now has a gateway") {
		t.Fatalf("the retry installed the set's Gateway, so the earlier warning has to be answered:\n%s", buf.String())
	}
}

func TestASetGatewayTheKernelKeepsRefusingIsTriedLessAndLessOften(t *testing.T) {
	buf := captureTablesLog(t)
	r := nextHopRetryRig(t, "", false, func(st *routeState) {
		st.egressGW = "192.0.2.1"
		st.gwV4 = "192.0.2.1"
	})
	tried := r.passes(40, func() int { return r.viaFor })
	want := []int{1, 3, 6, 11, 20, 37}
	if !slices.Equal(tried, want) {
		t.Fatalf("a set Gateway the kernel keeps refusing has to be retried, but with the same growing wait as "+
			"an automatic one, or every pass logs a failed ip route\nwant the attempts on passes %v\ngot %v", want, tried)
	}
	if n := strings.Count(buf.String(), "without a gateway"); n != 1 {
		t.Fatalf("the set still has no next hop after every attempt; it is said once, got %d:\n%s", n, buf.String())
	}
	if strings.Contains(buf.String(), "now has a gateway") {
		t.Fatalf("a refused route is no gateway, yet the set was reported as having one:\n%s", buf.String())
	}
}

func TestALateIPv6GatewayOnALinkWithOnlyALinkLocalAddressIsPickedUp(t *testing.T) {
	if src := routeGetIfaceAddr("lo", true); src != "" {
		t.Skipf("lo carries %s on this host; the probe needs a link whose IPv6 addresses are not global", src)
	}
	gwIsolate(t)
	stubRtTableNames(t, map[int]string{})
	buf := captureTablesLog(t)
	prevRun, prevLogged, prevDel, prevProto, prevLines, prevCache := run, runLogged, routeDelRuleLoop, routeIPSupportsProto, routeRuleLines, routeRuleCache
	t.Cleanup(func() {
		routeMu.Lock()
		run, runLogged, routeDelRuleLoop, routeIPSupportsProto, routeRuleLines, routeRuleCache = prevRun, prevLogged, prevDel, prevProto, prevLines, prevCache
		routeMu.Unlock()
	})

	raArrived := false
	var shows int
	run = func(args ...string) (string, error) {
		line := strings.Join(args, " ")
		if strings.Contains(line, " rule del ") || strings.Contains(line, " -D ") || strings.Contains(line, " route del ") {
			return "", errors.New("stub: no such entry")
		}
		if line == "ip -6 route show table all" {
			shows++
		}
		if raArrived && line == "ip -6 route show default dev lo" {
			return "default via fe80::1 dev lo proto ra metric 1024 expires 1790sec hoplimit 64 pref medium\n", nil
		}
		return "", nil
	}
	var routes []string
	runLogged = func(op string, args ...string) bool {
		routes = append(routes, strings.Join(args, " "))
		return true
	}
	routeDelRuleLoop = func(bool, string, string) {}
	routeIPSupportsProto = func() bool { return false }
	routeRuleLines = func(routeFamily) ([]string, bool) {
		return []string{"0:\tfrom all lookup local", "32766:\tfrom all lookup main"}, true
	}

	cfg := config.NewConfig()
	cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled = false, true
	st := loopTestState("lo", false)
	st.setID = "c0ffee-ll6"
	st.set = &config.SetConfig{Id: st.setID, Name: "PD-only WAN"}
	st.ipv6 = true

	routeMu.Lock()
	routeRuleCache = map[string]routeState{st.setID: st}
	routeEnsurePolicyRouting(st, false, true)
	routeMu.Unlock()

	direct := false
	for _, r := range routes {
		if strings.HasPrefix(r, "ip -6 route replace default dev lo ") {
			direct = true
		}
		if strings.Contains(r, " via ") {
			t.Fatalf("the rig has no IPv6 router yet, but the install already took one: %q", r)
		}
	}
	if !direct {
		t.Fatalf("with no IPv6 router on the link the set's table has to get 'default dev lo' first:\n%s", strings.Join(routes, "\n"))
	}

	raArrived = true
	routes = nil
	for pass := 0; pass < 3; pass++ {
		RoutingReconcilePolicyRules(&cfg)
	}
	via := ""
	for _, r := range routes {
		if strings.HasPrefix(r, "ip -6 route replace default via fe80::1 dev lo") {
			via = r
		}
	}
	if via == "" {
		t.Fatalf("the link's only IPv6 address is link-local, so routeGetIfaceAddr gives no source; the router "+
			"announced afterwards changes no address, so no resync comes, and only the monitor's next-hop retry can "+
			"replace 'default dev lo' with the router. Three monitor passes installed no route via fe80::1:\n%s",
			strings.Join(routes, "\n"))
	}
	if strings.Contains(via, " src ") {
		t.Fatalf("the link has no global IPv6 address, so the route via the router must leave src unset: %q", via)
	}
	if strings.Contains(buf.String(), "without a gateway") || strings.Contains(buf.String(), "now has a gateway") {
		t.Fatalf("an fe80-only link reads like a link without IPv6, so the silent retry says nothing either way:\n%s", buf.String())
	}
	before := shows
	RoutingReconcilePolicyRules(&cfg)
	if shows != before {
		t.Fatalf("the router was taken, so the retry has to stop; a later pass still searched every table")
	}
}
