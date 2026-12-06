package tables

import (
	"errors"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func stubTunnelPort(t *testing.T, port uint16, err error) {
	t.Helper()
	prev := routeTunnelListenPort
	routeForgetTunnelPorts()
	t.Cleanup(func() {
		routeTunnelListenPort = prev
		routeForgetTunnelPorts()
	})
	routeTunnelListenPort = func(string, uint8, string) (uint16, error) { return port, err }
}

func TestTheTunnelPortGuardSitsAheadOfEveryRuleThatMarksTheSet(t *testing.T) {
	loopTestSysfs(t)
	cfg := config.NewConfig()

	st := loopTestState("wg0", true)
	st.tunnel, st.tunnelPort = true, 51820
	be := &mockRouteBackend{}
	if err := routeAddOutChainRules(be, &cfg, nil, st, routeDeviceGate{}); err != nil {
		t.Fatal(err)
	}
	ops := be.chainOps[st.chainOut]
	guard := indexOfOp(ops, "tunnel-port-guard 51820")
	for _, marking := range []int{indexOfPrefix(ops, "injected "), indexOfOp(ops, "restore"), indexOfPrefix(ops, "mark ")} {
		if guard < 0 || marking < 0 || guard > marking {
			t.Fatalf("the tunnel's own packets to its server, and b4's re-sent copies of them, must leave the "+
				"set's chain before every rule that gives the set's mark, or they are routed into the tunnel itself: %v", ops)
		}
	}

	alone := st
	alone.routerOut = false
	be = &mockRouteBackend{}
	if err := routeAddOutChainRules(be, &cfg, nil, alone, routeDeviceGate{}); err != nil {
		t.Fatal(err)
	}
	ops = be.chainOps[alone.chainOut]
	if guard, injected := indexOfOp(ops, "tunnel-port-guard 51820"), indexOfPrefix(ops, "injected "); guard < 0 || injected < 0 || guard > injected {
		t.Errorf("a set that leaves the router's traffic alone still marks b4's re-sent packets, a UDP strategy's "+
			"copies of the tunnel's own included, so it needs the guard above that rule: %v", ops)
	}

	unknown := st
	unknown.tunnelPort = 0
	be = &mockRouteBackend{}
	if err := routeAddOutChainRules(be, &cfg, nil, unknown, routeDeviceGate{}); err != nil {
		t.Fatal(err)
	}
	if indexOfPrefix(be.chainOps[unknown.chainOut], "tunnel-port-guard") >= 0 {
		t.Errorf("a tunnel whose port is unknown gets no tunnel port guard: %v", be.chainOps[unknown.chainOut])
	}
}

func TestKeeneticOSHoldsBackTheRouterTrafficRuleWhileTheTunnelsPortIsUnknown(t *testing.T) {
	stubDNSKernel(t, keeneticDNSKernel)
	st := loopTestState("wg0", true)

	st.tunnel, st.tunnelPort = true, 0
	if routeRouterRuleWanted(st) {
		t.Errorf("without the tunnel's port the set's chain cannot keep the tunnel's own packets out, and the rule " +
			"at 1000 would then beat KeeneticOS's WAN source rules for them and send them into the tunnel")
	}
	st.tunnelPort = 51820
	if !routeRouterRuleWanted(st) {
		t.Errorf("a tunnel whose port is known has its guard, so the set gets the rule at 1000")
	}
	st.tunnel, st.tunnelPort = false, 0
	if !routeRouterRuleWanted(st) {
		t.Errorf("an interface that is no kernel tunnel has no port to know, so the set gets the rule at 1000")
	}
}

func TestAnUnreadableTunnelPortIsWarnedAboutOncePerSetAndTheLastKnownPortIsKept(t *testing.T) {
	loopTestSysfs(t)
	stubDNSKernel(t, unaffectedDNSKernel)
	buf := captureTablesLog(t)
	stubTunnelPort(t, 0, errors.New("stub: unreadable"))

	st := loopTestState("wg0", true)
	st.setID = "tunnel-port-set"
	routeResolveTunnelPort(&st)
	routeResolveTunnelPort(&st)
	if !st.tunnel || st.tunnelPort != 0 {
		t.Fatalf("wg0 is a WireGuard link with no readable port, got tunnel=%v port=%d", st.tunnel, st.tunnelPort)
	}
	if n := strings.Count(buf.String(), "could not read the listen port of wg0"); n != 1 {
		t.Fatalf("the unreadable port has to be warned about once per set, got %d warnings:\n%s", n, buf.String())
	}
	if !strings.Contains(buf.String(), "cannot keep the tunnel's own packets out of set 'tunnel-port-set'") {
		t.Errorf("off KeeneticOS the warning names the loop the missing guard leaves open:\n%s", buf.String())
	}

	stubDNSKernel(t, keeneticDNSKernel)
	keenetic := loopTestState("wg0", true)
	keenetic.setID = "keenetic-set"
	routeResolveTunnelPort(&keenetic)
	if text := buf.String(); !strings.Contains(text, "set 'keenetic-set' gets no rule for the router's own connections ahead of KeeneticOS's WAN rules") ||
		strings.Contains(text, "out of set 'keenetic-set'") {
		t.Errorf("on KeeneticOS the WAN source rules keep the tunnel's packets on the WAN while the rule at 1000 is "+
			"held back, so the warning says that rule is missing, not that the tunnel loops:\n%s", text)
	}
	stubDNSKernel(t, unaffectedDNSKernel)

	stubTunnelPort(t, 51820, nil)
	routeResolveTunnelPort(&st)
	if st.tunnelPort != 51820 {
		t.Fatalf("the port read from the kernel must reach the set, got %d", st.tunnelPort)
	}
	routeTunnelListenPort = func(string, uint8, string) (uint16, error) { return 0, errors.New("stub: link gone") }
	routeResolveTunnelPort(&st)
	if st.tunnelPort != 51820 {
		t.Errorf("a tunnel that went away keeps its last known port, so its guard stays while it is gone; got %d", st.tunnelPort)
	}
	if n := strings.Count(buf.String(), "set 'tunnel-port-set'"); n != 1 {
		t.Errorf("a known last port leaves nothing to warn about, got %d warnings:\n%s", n, buf.String())
	}

	other := loopTestState("eth1", true)
	routeResolveTunnelPort(&other)
	if other.tunnel || other.tunnelPort != 0 {
		t.Errorf("eth1 is no kernel tunnel, got tunnel=%v port=%d", other.tunnel, other.tunnelPort)
	}

	stubTunnelPort(t, 51822, nil)
	alone := loopTestState("wg0", false)
	routeResolveTunnelPort(&alone)
	if !alone.tunnel || alone.tunnelPort != 51822 {
		t.Errorf("a set that leaves the router's traffic alone still gets the guard, so it needs the port too, "+
			"got tunnel=%v port=%d", alone.tunnel, alone.tunnelPort)
	}

	stubTunnelPort(t, 0, errors.New("stub: unreadable"))
	alone = loopTestState("wg0", false)
	alone.setID = "alone-set"
	routeResolveTunnelPort(&alone)
	if !strings.Contains(buf.String(), "out of set 'alone-set'") {
		t.Errorf("a set that leaves the router's traffic alone still marks b4's re-sent copies of the tunnel's "+
			"packets, so its missing guard is warned about too:\n%s", buf.String())
	}
	stubDNSKernel(t, keeneticDNSKernel)
	quiet := loopTestState("wg0", false)
	quiet.setID = "keenetic-alone-set"
	routeResolveTunnelPort(&quiet)
	if strings.Contains(buf.String(), "keenetic-alone-set") {
		t.Errorf("on KeeneticOS the WAN source rules keep the tunnel's packets on the WAN for a set that gets no "+
			"rule at 1000, so there is nothing to warn about:\n%s", buf.String())
	}
	stubTunnelPort(t, 51823, nil)
	routeResolveTunnelPort(&quiet)
	if !quiet.tunnel || quiet.tunnelPort != 51823 {
		t.Errorf("on KeeneticOS too, a set that leaves the router's traffic alone gets the guard, so it needs the "+
			"port, got tunnel=%v port=%d", quiet.tunnel, quiet.tunnelPort)
	}
}

func TestTheMonitorRebuildsASetWhoseTunnelListensOnAnotherPort(t *testing.T) {
	loopTestSysfs(t)
	st := loopTestState("wg0", true)
	st.tunnel, st.tunnelPort = true, 51820
	routeMu.Lock()
	prevCache := routeRuleCache
	routeRuleCache = map[string]routeState{"tunnel-port-set": st}
	routeMu.Unlock()
	t.Cleanup(func() {
		routeMu.Lock()
		routeRuleCache = prevCache
		routeMu.Unlock()
	})

	for _, c := range []struct {
		port  uint16
		err   error
		moved bool
	}{
		{51820, nil, false},
		{51821, nil, true},
		{0, nil, false},
		{0, errors.New("stub: link gone"), false},
	} {
		stubTunnelPort(t, c.port, c.err)
		if got := routeTunnelPortsToRebuild(); got != c.moved {
			t.Errorf("the kernel reads port %d (err %v) for a set built with 51820: moved=%v, want %v", c.port, c.err, got, c.moved)
		}
	}

	stubTunnelPort(t, 51821, nil)
	routeMu.Lock()
	routeSyncRetry = &config.Config{}
	routeMu.Unlock()
	t.Cleanup(func() {
		routeMu.Lock()
		routeSyncRetry = nil
		routeMu.Unlock()
	})
	if routeTunnelPortsToRebuild() {
		t.Errorf("while a failed sync waits for its retry, the retry rebuilds the set with its backoff; the monitor " +
			"must not rebuild it on every pass, and log each time, while the install keeps failing")
	}
	routeMu.Lock()
	routeSyncRetry = nil
	routeMu.Unlock()

	stubTunnelPort(t, 0, errors.New("stub: unreadable"))
	for iface, want := range map[string]bool{"wg0": true, "eth1": false} {
		plain := loopTestState(iface, true)
		routeMu.Lock()
		routeRuleCache = map[string]routeState{"tunnel-port-set": plain}
		routeMu.Unlock()
		if got := routeTunnelPortsToRebuild(); got != want {
			t.Errorf("a set built while %s did not read as a kernel tunnel: rebuild=%v, want %v; a link that reads as "+
				"WireGuard only later must be rebuilt even when its port cannot be read, so the set warns and, on "+
				"KeeneticOS, drops the rule at 1000", iface, got, want)
		}
	}

	moved := st
	moved.tunnelPort = 51821
	if routeStateEqual(st, moved) {
		t.Errorf("two states with different tunnel ports must differ, or a sync keeps the guard on the old port")
	}

	before := loopTestState("wg0", true)
	now := before
	now.tunnel = true
	if routeStateEqual(before, now) {
		t.Errorf("a link that reads as a tunnel only now, its port still unread, must differ from the state built " +
			"before, or the sync keeps the old state and the monitor rebuilds the same set on every pass")
	}
}

func TestARefusedTunnelPortGuardFailsTheSetInstall(t *testing.T) {
	for _, engine := range []string{backendNFTables, backendIPTables} {
		t.Run(engine, func(t *testing.T) {
			familyResetGlobals(t)
			gwIsolate(t)
			fw := stubRevertFirewall(t)
			stubBinaries(t, "ip", backendIPTables, backendIP6Tables, "ipset")
			cfg := familyTestConfig(true, true)
			set := gwTestSet("tunguard", "lo", "")
			cfg.Sets = []*config.SetConfig{set}
			st := gwResolvedState(cfg, set)
			st.tunnel, st.tunnelPort = true, 51820
			var be routeBackend = &routeNftBackend{}
			guard := "udp sport 51820 return"
			if engine == backendIPTables {
				be = &routeIptBackend{}
				guard = "-A " + st.chainOut + " -p udp --sport 51820 -j RETURN"
			}

			fw.refuseRules(guard)
			if err := routeEnsureRule(be, cfg, set, st, nil); err == nil {
				t.Fatalf("the tunnel port guard was refused, yet the install reported success and left the set marking the tunnel's own packets to its server:\n%s",
					strings.Join(fw.chainRules(be, st.chainOut, true), "\n"))
			}
			for i, rules := range fw.setChains(be, st) {
				if len(rules) != 0 {
					t.Fatalf("the failed install left %d rules in chain %d:\n%s", len(rules), i, strings.Join(rules, "\n"))
				}
			}

			fw.refuseRules("")
			if err := routeEnsureRule(be, cfg, set, st, nil); err != nil {
				t.Fatalf("routeEnsureRule with the guard accepted: %v", err)
			}
			if !strings.Contains(strings.Join(fw.chainRules(be, st.chainOut, true), "\n"), "51820") {
				t.Fatalf("the accepted install has no tunnel port guard in %s", st.chainOut)
			}
		})
	}
}

func TestAnIP6tablesRefusalOfTheTunnelGuardLeavesAnIPv4OnlyInstallAlone(t *testing.T) {
	familyResetGlobals(t)
	gwIsolate(t)
	fw := stubRevertFirewall(t)
	stubBinaries(t, "ip", backendIPTables, backendIP6Tables, "ipset")
	cfg := familyTestConfig(true, false)
	set := gwTestSet("tunguard4", "lo", "")
	cfg.Sets = []*config.SetConfig{set}
	st := gwResolvedState(cfg, set)
	st.tunnel, st.tunnelPort = true, 51820
	logged := runLogged
	runLogged = func(op string, args ...string) bool {
		if len(args) > 0 && args[0] == backendIP6Tables && strings.Contains(strings.Join(args, " "), "--sport 51820") {
			return false
		}
		return logged(op, args...)
	}
	be := &routeIptBackend{}
	if err := routeEnsureRule(be, cfg, set, st, nil); err != nil {
		t.Fatalf("IPv6 is off and ip6tables has no usable mangle table, which ensureChain already treats as non-fatal; the guard's ip6tables copy must not fail the set: %v", err)
	}
	rules := strings.Join(fw.chainRules(be, st.chainOut, true), "\n")
	if !strings.Contains(rules, backendIPTables+" -p udp --sport 51820 -j RETURN") {
		t.Fatalf("the IPv4 tunnel guard is missing from %s:\n%s", st.chainOut, rules)
	}
}

func TestAnIP6tablesRefusalOfTheTunnelGuardFailsTheSetWhenIPv6IsOn(t *testing.T) {
	familyResetGlobals(t)
	gwIsolate(t)
	fw := stubRevertFirewall(t)
	stubBinaries(t, "ip", backendIPTables, backendIP6Tables, "ipset")
	cfg := familyTestConfig(true, true)
	set := gwTestSet("tunguard6", "lo", "")
	cfg.Sets = []*config.SetConfig{set}
	st := gwResolvedState(cfg, set)
	st.tunnel, st.tunnelPort = true, 51820
	logged := runLogged
	runLogged = func(op string, args ...string) bool {
		if len(args) > 0 && args[0] == backendIP6Tables && strings.Contains(strings.Join(args, " "), "--sport 51820") {
			return false
		}
		return logged(op, args...)
	}
	be := &routeIptBackend{}
	if err := routeEnsureRule(be, cfg, set, st, nil); err == nil {
		t.Fatalf("IPv6 is on and the ip6tables copy of the tunnel guard was refused, yet the set installed and marks the tunnel's IPv6 packets to its server:\n%s", strings.Join(fw.chainRules(be, st.chainOut, true), "\n"))
	}
	for i, rules := range fw.setChains(be, st) {
		if len(rules) != 0 {
			t.Fatalf("the failed install left %d rules in chain %d:\n%s", len(rules), i, strings.Join(rules, "\n"))
		}
	}
}
