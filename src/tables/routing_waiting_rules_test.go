package tables

import (
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

func waitingRulesReconcile(t *testing.T, present []string, st routeState, seen map[string]bool) []string {
	t.Helper()

	prevLines, prevLogged, prevCache, prevGone, prevSeen, prevProto :=
		routeRuleLines, runLogged, routeRuleCache, routePolicyRuleGone, routeIfaceSeen, routeIPSupportsProto
	t.Cleanup(func() {
		routeRuleLines = prevLines
		runLogged = prevLogged
		routeRuleCache = prevCache
		routePolicyRuleGone = prevGone
		routeIfaceSeen = prevSeen
		routeIPSupportsProto = prevProto
	})

	hasBinaryCache.Store("ip", true)
	routeIPSupportsProto = func() bool { return true }

	routeRuleLines = func(fam routeFamily) ([]string, bool) { return present, true }
	var cmds []string
	runLogged = func(op string, args ...string) bool { cmds = append(cmds, strings.Join(args, " ")); return true }

	routeRuleCache = map[string]routeState{"set-a": st}
	routePolicyRuleGone = make(map[string]bool)
	routeIfaceSeen = seen

	routeReconcilePolicyRules(true, false)
	routeReconcileKillSwitches(true, false)
	return cmds
}

func waitingSet(iface string, killSwitch, routerOut bool) routeState {
	return routeState{
		mode:       config.RoutingModeInterface,
		mark:       0x6c53,
		table:      190,
		iface:      iface,
		ipv4:       true,
		killSwitch: killSwitch,
		routerOut:  routerOut,
	}
}

func TestTheMonitorKeepsAWaitingKillSwitchSetHeld(t *testing.T) {
	cmds := waitingRulesReconcile(t,
		[]string{"0:\tfrom all lookup local", "32766:\tfrom all lookup main"},
		waitingSet("b4-no-such-iface0", true, false),
		map[string]bool{})

	joined := strings.Join(cmds, "\n")
	if !strings.Contains(joined, "ip rule add fwmark 0x6c53/0x27fff lookup 190 priority 10190") {
		t.Fatalf("the set has the kill switch on and its interface has not appeared yet, so its rule has to lead "+
			"to the blackhole in its table. Without the rule the marked traffic never reaches that table and "+
			"leaves by the ordinary uplink, which is what the kill switch exists to stop:\n%s", joined)
	}
	if !strings.Contains(joined, "ip route replace blackhole default metric 4096 proto 155 table 190") {
		t.Fatalf("the monitor took the kill switch's blackhole out of the table of a set whose interface has not "+
			"appeared yet, so the rule now falls through to the next one and the set's traffic leaves by the "+
			"ordinary uplink:\n%s", joined)
	}
	if strings.Contains(joined, "route del blackhole") {
		t.Fatalf("the blackhole of a waiting set with the kill switch on was deleted:\n%s", joined)
	}
}

func TestTheMonitorLeavesAWaitingSetWithoutTheKillSwitchUnrouted(t *testing.T) {
	cmds := waitingRulesReconcile(t,
		[]string{"0:\tfrom all lookup local", "32766:\tfrom all lookup main"},
		waitingSet("b4-no-such-iface0", false, false),
		map[string]bool{})

	joined := strings.Join(cmds, "\n")
	if strings.Contains(joined, "rule add") || strings.Contains(joined, "route replace blackhole") {
		t.Fatalf("without the kill switch a set whose interface has never appeared keeps today's behaviour: no rule "+
			"and no blackhole, so its traffic takes the ordinary uplink until the interface comes up:\n%s", joined)
	}
}

const routerRuleV4 = "ip rule add fwmark 0x6c53/0x27fff iif lo lookup 190 priority 1000"

func TestTheRouterTrafficRuleIsPutBackOnKeeneticOS(t *testing.T) {
	stubDNSKernel(t, keeneticDNSKernel)
	cmds := waitingRulesReconcile(t,
		[]string{
			"0:\tfrom all lookup local",
			"1154:\tfrom 10.0.0.2 lookup 16386",
			"10190:\tfrom all fwmark 0x6c53/0x27fff lookup 190",
			"32766:\tfrom all lookup main",
		},
		waitingSet("lo", false, true),
		map[string]bool{"lo": true})

	joined := strings.Join(cmds, "\n")
	if !strings.Contains(joined, routerRuleV4) {
		t.Fatalf("on KeeneticOS a rule 'from <WAN address> lookup 1638x' at 1154 and up catches the router's own "+
			"connections for a routed set before the set's rule at 10190, so they leave by the WAN whose address "+
			"the socket took. The monitor has to put the rule at 1000 back when NDMS drops it:\n%s", joined)
	}
}

func TestTheRouterTrafficRuleAlreadyThereIsLeftAlone(t *testing.T) {
	stubDNSKernel(t, keeneticDNSKernel)
	cmds := waitingRulesReconcile(t,
		[]string{
			"0:\tfrom all lookup local",
			"1000:\tfrom all fwmark 0x6c53/0x27fff iif lo lookup 190",
			"10190:\tfrom all fwmark 0x6c53/0x27fff lookup 190",
			"32766:\tfrom all lookup main",
		},
		waitingSet("lo", false, true),
		map[string]bool{"lo": true})

	for _, cmd := range cmds {
		if strings.Contains(cmd, "rule") {
			t.Fatalf("both rules were already there, so the monitor must not add or delete one: %v", cmds)
		}
	}
}

func TestTheRouterTrafficRuleIsRemovedWhenNoSetRoutesTheRoutersTraffic(t *testing.T) {
	stubDNSKernel(t, keeneticDNSKernel)
	cmds := waitingRulesReconcile(t,
		[]string{
			"0:\tfrom all lookup local",
			"1000:\tfrom all fwmark 0x6c53/0x27fff iif lo lookup 190",
			"10190:\tfrom all fwmark 0x6c53/0x27fff lookup 190",
			"32766:\tfrom all lookup main",
		},
		waitingSet("lo", false, false),
		map[string]bool{"lo": true})

	joined := strings.Join(cmds, "\n")
	want := "ip rule del fwmark 0x6c53/0x27fff iif lo lookup 190 priority 1000"
	if !strings.Contains(joined, want) {
		t.Fatalf("the set no longer routes the router's own traffic, so the rule at 1000 must go, deleted with its "+
			"mask, iif and priority so the kernel cannot match the set's rule at 10190 instead:\n%s", joined)
	}
	if strings.Contains(joined, "priority 10190") {
		t.Fatalf("removing the router-traffic rule touched the set's own rule:\n%s", joined)
	}
}

func TestTheReconcileLeavesTheRouterTrafficRuleOfASetThatFailedToReinstall(t *testing.T) {
	stubDNSKernel(t, keeneticDNSKernel)
	cmds := waitingRulesReconcile(t,
		[]string{
			"0:\tfrom all lookup local",
			"1000:\tfrom all fwmark 0x6c53/0x27fff iif lo lookup 190",
			"1000:\tfrom all fwmark 0x4d05/0x27fff iif lo lookup 169",
			"10169:\tfrom all fwmark 0x4d05/0x27fff lookup 169",
			"10190:\tfrom all fwmark 0x6c53/0x27fff lookup 190",
			"32766:\tfrom all lookup main",
		},
		waitingSet("lo", false, true),
		map[string]bool{"lo": true})

	for _, c := range cmds {
		if strings.Contains(c, " rule del ") && strings.Contains(c, "lookup 169") {
			t.Fatalf("the set on table 169 is not in the cache because its reinstall failed after a forced resync, "+
				"while its chains still mark the router's own connections; deleting its rule at 1000 sends them out "+
				"by KeeneticOS's WAN source rules until the retried sync puts the set back:\n%s", strings.Join(cmds, "\n"))
		}
	}
}

type routerRuleRun struct {
	cmds    []string
	present []string
	be      *mockRouteBackend
}

func routerRuleRig(t *testing.T) *routerRuleRun {
	t.Helper()
	familyResetGlobals(t)
	stubRetryState(t)
	routeMu.Lock()
	routeSyncRetryBase = time.Hour
	routeMu.Unlock()
	gwIsolate(t)
	gwStubCommands(t)
	stubBinaries(t, "ip")
	stubDNSKernel(t, keeneticDNSKernel)
	gwStubHost(t, map[string][]string{"lo": {"192.0.2.10/24"}})

	r := &routerRuleRun{be: &mockRouteBackend{}}
	run = func(args ...string) (string, error) {
		line := strings.Join(args, " ")
		r.cmds = append(r.cmds, line)
		if strings.Contains(line, " rule del ") || strings.Contains(line, " -D ") {
			return "", errors.New("stub: no such rule")
		}
		return "", nil
	}
	runLogged = func(op string, args ...string) bool {
		r.cmds = append(r.cmds, strings.Join(args, " "))
		return true
	}
	prevLines := routeRuleLines
	t.Cleanup(func() { routeRuleLines = prevLines })
	routeRuleLines = func(routeFamily) ([]string, bool) { return r.present, true }
	routeEngine = r.be
	return r
}

func (r *routerRuleRun) installed(st routeState) {
	table := strconv.Itoa(st.table)
	r.present = []string{
		"0:\tfrom all lookup local",
		"1000:\tfrom all fwmark " + routeSetMarkRule(st.mark) + " iif lo lookup " + table,
		strconv.Itoa(routePolicyRuleBase+st.table) + ":\tfrom all fwmark " + routeSetMarkRule(st.mark) + " lookup " + table,
		"32766:\tfrom all lookup main",
	}
}

func (r *routerRuleRun) droppedRouterRule() bool {
	for _, c := range r.cmds {
		if strings.Contains(c, " rule del ") && strings.Contains(c, "priority 1000") {
			return true
		}
	}
	return false
}

func routerTrafficSet(id, traffic string) *config.SetConfig {
	s := gwTestSet(id, "lo", "")
	s.Routing.FWMark, s.Routing.Table = 0, 0
	s.Routing.RouterTraffic = traffic
	return s
}

func TestAForcedResyncKeepsTheRouterTrafficRuleOfAFailedSetWhoseTableASiblingShares(t *testing.T) {
	r := routerRuleRig(t)
	a := routerTrafficSet("router-too", config.RouterTrafficInclude)
	b := routerTrafficSet("devices-only", config.RouterTrafficExclude)
	cfg := familyTestConfig(true, false)
	cfg.Sets = []*config.SetConfig{a, b}
	RoutingSyncConfig(cfg)

	stA, stB := routeRuleCache[a.Id], routeRuleCache[b.Id]
	if stA.mark == 0 || stA.mark != stB.mark || stA.table != stB.table || !stA.routerOut || stB.routerOut {
		t.Fatalf("the two sets on one interface have to share a mark and a table, one routing the router's traffic "+
			"and one not: %+v / %+v", stA, stB)
	}
	r.installed(stA)

	r.be.ensureChainFn = func(chain string, _ bool) error {
		if chain == stA.chainPre {
			return errors.New("stub: xtables lock busy")
		}
		return nil
	}
	r.cmds = nil
	RoutingForceResync(cfg)
	if _, cached := routeRuleCache[a.Id]; cached {
		t.Fatalf("the set whose chain could not be made has to be out of the cache for this case")
	}
	RoutingReconcilePolicyRules(cfg)

	if r.droppedRouterRule() {
		t.Fatalf("the set that routes the router's traffic failed to reinstall, so it is out of the cache while "+
			"its old chains still mark the router's connections; its sibling on the same mark and table does not "+
			"route them, and deleting the shared rule at 1000 sends them out by KeeneticOS's WAN source rules "+
			"until the retried sync succeeds:\n%s", strings.Join(r.cmds, "\n"))
	}
}

func TestAnUnrelatedSetThatKeepsFailingDoesNotKeepAStaleRouterTrafficRule(t *testing.T) {
	r := routerRuleRig(t)
	cfg := familyTestConfig(true, false)
	cfg.Sets = []*config.SetConfig{routerTrafficSet("router-too", config.RouterTrafficInclude)}
	RoutingSyncConfig(cfg)
	r.installed(routeRuleCache["router-too"])

	unrelated := gwTestSet("unrelated", "lo", "")
	unrelatedChain, _, _ := routeBuildChainNames(unrelated.Id)
	r.be.ensureChainFn = func(chain string, _ bool) error {
		if chain == unrelatedChain {
			return errors.New("stub: keeps failing")
		}
		return nil
	}
	next := familyTestConfig(true, false)
	next.Sets = []*config.SetConfig{routerTrafficSet("router-too", config.RouterTrafficExclude), unrelated}
	r.cmds = nil
	RoutingSyncConfig(next)
	if routingSyncRetryConfig() == nil {
		t.Fatalf("the unrelated set has to fail and leave a retry pending for this case")
	}
	if !r.droppedRouterRule() {
		t.Fatalf("the set no longer routes the router's traffic, so its rule at 1000 has to go in this sync; a "+
			"set on another mark and table that keeps failing has no claim on it, yet the rule stayed until that "+
			"set recovered or b4 restarted:\n%s", strings.Join(r.cmds, "\n"))
	}
}

func TestAForcedResyncKeepsTheRouterTrafficRuleOfAFailingSetThatWasGivenANewTable(t *testing.T) {
	r := routerRuleRig(t)
	a := routerTrafficSet("router-too", config.RouterTrafficInclude)
	b := routerTrafficSet("devices-only", config.RouterTrafficExclude)
	cfg := familyTestConfig(true, false)
	cfg.Sets = []*config.SetConfig{a, b}
	RoutingSyncConfig(cfg)
	stA := routeRuleCache[a.Id]
	r.installed(stA)
	r.be.ensureChainFn = func(chain string, _ bool) error {
		if chain == stA.chainPre {
			return errors.New("stub: xtables lock busy")
		}
		return nil
	}

	pinned := routerTrafficSet("router-too", config.RouterTrafficInclude)
	pinned.Routing.FWMark, pinned.Routing.Table = 0x7e20, 233
	next := familyTestConfig(true, false)
	next.Sets = []*config.SetConfig{pinned, b}
	RoutingSyncConfig(next)
	r.cmds = nil
	RoutingForceResync(next)
	RoutingReconcilePolicyRules(next)

	if r.droppedRouterRule() {
		t.Fatalf("the set was given a table of its own while its chains could not be rebuilt, so its old chains still "+
			"mark the router's connections with the old mark; after the forced resync only its sibling is on that "+
			"mark and table, and deleting the rule at 1000 there sends them out by KeeneticOS's WAN source "+
			"rules until the set installs:\n%s", strings.Join(r.cmds, "\n"))
	}
}

func TestAForcedResyncThatFailsAtTheBaseKeepsTheSharedRouterTrafficRule(t *testing.T) {
	r := routerRuleRig(t)
	a := routerTrafficSet("router-too", config.RouterTrafficInclude)
	b := routerTrafficSet("devices-only", config.RouterTrafficExclude)
	b.Targets.SNIDomains = []string{"example.org"}
	b.Targets.DomainsToMatch = []string{"example.org"}
	cfg := familyTestConfig(true, false)
	cfg.Sets = []*config.SetConfig{a, b}
	RoutingSyncConfig(cfg)
	r.installed(routeRuleCache[a.Id])

	var baseFails atomic.Bool
	var baseCalls atomic.Int32
	baseFails.Store(true)
	r.be.ensureBaseFn = func() error {
		baseCalls.Add(1)
		if baseFails.Load() {
			return errors.New("stub: nft add table refused")
		}
		return nil
	}
	RoutingForceResync(cfg)

	routePhaseMu.Lock()
	baseFails.Store(false)
	RoutingHandleDNS(cfg, b, []net.IP{net.ParseIP("198.51.100.9")})
	baseFails.Store(true)
	called := baseCalls.Load()
	routePhaseMu.Unlock()
	waitUntil(t, "the hurried retry to reach the base", func() bool { return baseCalls.Load() > called })
	waitUntil(t, "the hurried retry to finish", func() bool {
		if !routePhaseMu.TryLock() {
			return false
		}
		routePhaseMu.Unlock()
		return true
	})
	routeMu.Lock()
	_, cachedA := routeRuleCache[a.Id]
	_, cachedB := routeRuleCache[b.Id]
	routeMu.Unlock()
	if cachedA || !cachedB {
		t.Fatalf("for this case the sibling has to be back from a DNS answer while the set that routes the "+
			"router's traffic is not, got cachedA=%v cachedB=%v", cachedA, cachedB)
	}

	r.cmds = nil
	RoutingReconcilePolicyRules(cfg)
	if r.droppedRouterRule() {
		t.Fatalf("the forced resync emptied the cache and then stopped at the base, so the set that routes the "+
			"router's traffic was never reinstalled while its chains still mark those connections; its sibling "+
			"came back from a DNS answer, and the reconcile took the shared rule at 1000 as the sibling's:\n%s",
			strings.Join(r.cmds, "\n"))
	}
}

func TestASetLeavingASharedPairInTheSameSaveTakesTheOldPairsRulesWithIt(t *testing.T) {
	routerRuleRig(t)
	var deleted []string
	routeDelRuleLoop = func(v6 bool, mark, table string) { deleted = append(deleted, mark+" lookup "+table) }
	pinnedTo := func(id, traffic, mode string, table int) *config.SetConfig {
		s := gwTestSet(id, "lo", "")
		s.Routing.FWMark, s.Routing.Table = 0x7e10, table
		s.Routing.RouterTraffic = traffic
		s.Routing.Mode = mode
		return s
	}
	cfg := familyTestConfig(true, false)
	cfg.Sets = []*config.SetConfig{
		pinnedTo("router-too", config.RouterTrafficInclude, config.RoutingModeInterface, 160),
		pinnedTo("devices-only", config.RouterTrafficExclude, config.RoutingModeInterface, 160),
	}
	RoutingSyncConfig(cfg)
	if st := routeRuleCache["devices-only"]; st.mark != 0x7e10 || st.table != 160 {
		t.Fatalf("both sets have to keep the pinned mark and table for this case, got 0x%x/%d", st.mark, st.table)
	}

	next := familyTestConfig(true, false)
	next.Sets = []*config.SetConfig{
		pinnedTo("router-too", config.RouterTrafficInclude, config.RoutingModeInterface, 150),
		pinnedTo("devices-only", config.RouterTrafficExclude, config.RoutingModeBlock, 160),
	}
	deleted = nil
	RoutingSyncConfig(next)
	current := routeSetMarkRule(0x7e10)
	if !slices.Contains(deleted, current+" lookup 160") {
		t.Fatalf("in one save one set moved to table 150 and the other became a block set, so no set marks 0x7e10 "+
			"for table 160 any more; its rules there stay ahead of the moved set's own and send its traffic, the "+
			"router's included, into table 160: %v", deleted)
	}
	if slices.Contains(deleted, current+" lookup 150") {
		t.Fatalf("the cleanup deleted the rules of the moved set's new table: %v", deleted)
	}
}

func retireDeletes(t *testing.T, old, cur routeState, others ...routeState) []string {
	t.Helper()
	prevRun, prevDel := run, routeDelRuleLoop
	t.Cleanup(func() { run, routeDelRuleLoop = prevRun, prevDel })
	var deleted []string
	routeDelRuleLoop = func(v6 bool, mark, table string) { deleted = append(deleted, mark+" lookup "+table) }
	run = func(args ...string) (string, error) {
		if line := strings.Join(args, " "); strings.Contains(line, " rule del ") || strings.Contains(line, " -D ") {
			return "", errors.New("stub: no such rule")
		}
		return "", nil
	}
	hasBinaryCache.Store("ip", true)

	routeMu.Lock()
	defer routeMu.Unlock()
	prevCache := routeRuleCache
	defer func() { routeRuleCache = prevCache }()
	routeRuleCache = map[string]routeState{}
	for i, st := range others {
		routeRuleCache["other-"+strconv.Itoa(i)] = st
	}
	retire := routeCleanupForRebuild(nil, old, cur)
	routeRuleCache["set-a"] = cur
	retire()
	return deleted
}

func deletedFor(deleted []string, mark, table string) bool {
	for _, d := range deleted {
		if strings.HasPrefix(d, mark+"/") && strings.HasSuffix(d, " lookup "+table) {
			return true
		}
	}
	return false
}

func TestAPinnedSetMovedToAnotherTableTakesItsRulesOffTheOldOne(t *testing.T) {
	old := waitingSet("lo", false, true)
	cur := old
	cur.table = 191
	deleted := retireDeletes(t, old, cur)
	if !deletedFor(deleted, "0x6c53", "190") {
		t.Fatalf("the set kept its pinned mark and moved from table 190 to 191; its rules for 190, the one at "+
			"1000 among them, have to go, or the router's marked connections keep matching the old table first: %v", deleted)
	}
	if deletedFor(deleted, "0x6c53", "191") {
		t.Fatalf("retiring the old table deleted the rules of the new one: %v", deleted)
	}
}

func TestAMovedSetTakesItsRulesOffATableAnotherSetStillUses(t *testing.T) {
	old := waitingSet("lo", false, true)
	cur := old
	cur.table = 191
	other := waitingSet("lo", false, false)
	other.mark = 0x6c54
	deleted := retireDeletes(t, old, cur, other)
	if !deletedFor(deleted, "0x6c53", "190") {
		t.Fatalf("another set with its own mark stays on table 190, but no set marks 0x6c53 for that table any "+
			"more; the moved set's rules there, the one at 1000 among them, match first and send its traffic by the "+
			"other set's route: %v", deleted)
	}
	if deletedFor(deleted, "0x6c54", "190") {
		t.Fatalf("retiring the moved set deleted the rules of the set that stays on table 190: %v", deleted)
	}
}

func TestASetThatChangesItsMarkTakesItsRuleOffTheOldTableWhileItsOldMarkLivesOn(t *testing.T) {
	old := waitingSet("lo", false, true)
	cur := old
	cur.mark, cur.table = 0x6c55, 192
	moved := waitingSet("lo", false, true)
	moved.table = 191
	deleted := retireDeletes(t, old, cur, moved)
	if !deletedFor(deleted, "0x6c53", "190") {
		t.Fatalf("both sets left table 190, one keeping mark 0x6c53 on table 191 and this one taking a new mark; "+
			"the rule 0x6c53 -> 190 belongs to neither now and has to go: %v", deleted)
	}
	if deletedFor(deleted, "0x6c53", "191") {
		t.Fatalf("retiring the old table deleted the rule the other set still uses on 191: %v", deleted)
	}
}

func TestASetSharingTheOldMarkAndTableKeepsTheRule(t *testing.T) {
	old := waitingSet("lo", false, true)
	cur := old
	cur.table = 191
	deleted := retireDeletes(t, old, cur, waitingSet("lo", false, false))
	if deletedFor(deleted, "0x6c53", "190") {
		t.Fatalf("another set still marks 0x6c53 for table 190, so the rule is still in use: %v", deleted)
	}
}

func TestNoRouterTrafficRuleOffKeeneticOS(t *testing.T) {
	stubDNSKernel(t, unaffectedDNSKernel)
	cmds := waitingRulesReconcile(t,
		[]string{
			"0:\tfrom all lookup local",
			"10190:\tfrom all fwmark 0x6c53/0x27fff lookup 190",
			"32766:\tfrom all lookup main",
		},
		waitingSet("lo", false, true),
		map[string]bool{"lo": true})

	if joined := strings.Join(cmds, "\n"); strings.Contains(joined, "priority 1000") {
		t.Fatalf("only KeeneticOS puts per-WAN source rules ahead of b4's; elsewhere the rule at 1000 has nothing "+
			"to beat:\n%s", joined)
	}
}

func TestTheRouterTrafficRuleCountsAsB4sOwn(t *testing.T) {
	if !routeRuleIsOwn("1000:\tfrom all fwmark 0x6c53/0x27fff iif lo lookup 190") {
		t.Fatal("the router-traffic rule b4 adds at 1000 is not recognised as b4's, so the startup sweep leaves " +
			"one behind after a crash and table allocation reads the set's table as taken by another program")
	}
	if routeRuleIsOwn("1000:\tfrom all fwmark 0x6c53/0x27fff lookup 190") {
		t.Fatal("a rule at 1000 without 'iif lo' is somebody else's, never b4's")
	}
}

const sweptRouterRule = "ip rule del fwmark 0x6c53/0x27fff iif lo lookup 190 priority 1000"

func TestTheSweepRemovesALeftoverRouterTrafficRule(t *testing.T) {
	f := &sweepFixture{
		rules: "0:\tfrom all lookup local\n" +
			"1000:\tfrom all fwmark 0x6c53/0x27fff iif lo lookup 190\n" +
			"32766:\tfrom all lookup main\n",
		tables: map[string]string{},
	}
	f.install(t, true)

	routeSweepOwnRules()

	f.mustRunOnce(t, sweptRouterRule)
	for _, cmd := range f.executed {
		if strings.HasPrefix(cmd, "ip route") {
			t.Fatalf("the router-traffic rule names the set's table but carries no priority that says it is "+
				"b4's, so the sweep must not flush routes on its account: %s", cmd)
		}
	}
	if len(f.deleted) != 0 {
		t.Fatalf("a delete without 'iif lo' and the priority also takes the set's rule at 10190 on every kernel: %v", f.deleted)
	}
}

func TestTheSweepEmptiesTheTableBeforeTheRouterTrafficRuleGoes(t *testing.T) {
	f := &sweepFixture{
		rules: "0:\tfrom all lookup local\n" +
			"1000:\tfrom all fwmark 0x6c53/0x27fff iif lo lookup 190\n" +
			"10190:\tfrom all fwmark 0x6c53/0x27fff lookup 190\n" +
			"32766:\tfrom all lookup main\n",
		tables: map[string]string{"190": "blackhole default metric 4096 proto 155\n"},
	}
	f.install(t, true)

	routeSweepOwnRules()

	blackhole := "ip route del blackhole default metric 4096 proto 155 table 190"
	f.mustRunOnce(t, blackhole, sweptRouterRule)
	f.mustRunBefore(t, blackhole, "ip rule del fwmark 0x6c53/0x27fff lookup 190")
	f.mustRunBefore(t, blackhole, sweptRouterRule)
}

func routerRuleEnsure(t *testing.T, routerOut bool, present []string) []string {
	t.Helper()
	gwIsolate(t)
	stubDNSKernel(t, keeneticDNSKernel)
	prevLogged, prevRun, prevDel, prevProto, prevLines := runLogged, run, routeDelRuleLoop, routeIPSupportsProto, routeRuleLines
	t.Cleanup(func() {
		runLogged, run, routeDelRuleLoop, routeIPSupportsProto, routeRuleLines = prevLogged, prevRun, prevDel, prevProto, prevLines
	})
	var cmds []string
	runLogged = func(op string, args ...string) bool { cmds = append(cmds, strings.Join(args, " ")); return true }
	run = func(args ...string) (string, error) {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, " rule del ") || strings.Contains(joined, " -D ") {
			return "", errors.New("stub: no such rule")
		}
		return "", nil
	}
	routeDelRuleLoop = func(bool, string, string) {}
	routeIPSupportsProto = func() bool { return false }
	routeRuleLines = func(routeFamily) ([]string, bool) { return present, true }

	st := loopTestState("lo", routerOut)
	st.ipv4, st.ipv6 = true, true

	routeMu.Lock()
	prevCache := routeRuleCache
	routeRuleCache = map[string]routeState{}
	routeEnsurePolicyRouting(st, true, true)
	routeRuleCache = prevCache
	routeMu.Unlock()
	return cmds
}

func indexOfCmd(cmds []string, prefix string) int {
	for i, c := range cmds {
		if strings.HasPrefix(c, prefix) {
			return i
		}
	}
	return -1
}

func TestASetThatRoutesTheRoutersTrafficGetsTheRuleAheadOfKeeneticOSsWANRules(t *testing.T) {
	cmds := routerRuleEnsure(t, true, []string{"0:\tfrom all lookup local", "32766:\tfrom all lookup main"})

	v4 := indexOfCmd(cmds, "ip rule add fwmark 0x4d05/0x27fff iif lo lookup 169 priority 1000")
	v6 := indexOfCmd(cmds, "ip -6 rule add fwmark 0x4d05/0x27fff iif lo lookup 169 priority 1000")
	if v4 < 0 || v6 < 0 {
		t.Fatalf("the router's own connections take a WAN address before they are marked, and KeeneticOS's "+
			"'from <address> lookup 1638x' rules at 1154 and up then win over the set's rule at 10169; both "+
			"families need the rule at 1000:\n%s", strings.Join(cmds, "\n"))
	}
	route := indexOfCmd(cmds, "ip route replace default dev lo")
	if route < 0 || route > v4 {
		t.Fatalf("the rule went in before the set's table had its route, so for that moment the router's own "+
			"connections were sent to an empty table:\n%s", strings.Join(cmds, "\n"))
	}
}

func TestASetInstalledBeforeTheOthersAreBackLeavesTheRouterTrafficRuleInPlace(t *testing.T) {
	cmds := routerRuleEnsure(t, false, []string{
		"0:\tfrom all lookup local",
		"1000:\tfrom all fwmark 0x4d05/0x27fff iif lo lookup 169",
		"10169:\tfrom all fwmark 0x4d05/0x27fff lookup 169",
		"32766:\tfrom all lookup main",
	})

	for _, c := range cmds {
		if strings.Contains(c, " rule del ") && strings.Contains(c, "priority 1000") {
			t.Fatalf("a full resync empties the cache and installs the sets one by one, so a set that leaves the "+
				"router's traffic alone can come before the set on the same table that routes it; deleting the rule "+
				"here sends the router's own connections out by KeeneticOS's WAN rules until the end of the sync. "+
				"Only the reconcile, which sees every set, removes it:\n%s", strings.Join(cmds, "\n"))
		}
	}
	if indexOfCmd(cmds, "ip rule add fwmark 0x4d05/0x27fff iif lo") >= 0 {
		t.Fatalf("a set that does not route the router's traffic got the router-traffic rule:\n%s", strings.Join(cmds, "\n"))
	}
}

func TestTheRouterTrafficRuleDoesNotMakeTheSetsTableLookTaken(t *testing.T) {
	stubRtTableNames(t, map[int]string{})
	targets := map[string][]string{"190": {
		"1000:\tfrom all fwmark 0x6c53/0x27fff iif lo lookup 190",
		"10190:\tfrom all fwmark 0x6c53/0x27fff lookup 190",
	}}
	if refs := routeRuleRefsIn(targets, 190); len(refs) != 0 {
		t.Fatalf("table allocation reads b4's own router-traffic rule as another program's, so the next full "+
			"resync moves the set to a new table and leaves the old rules behind: %v", refs)
	}
}
