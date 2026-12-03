package tables

import (
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func sourceIPSyncRig(t *testing.T) *mockRouteBackend {
	t.Helper()
	familyResetGlobals(t)
	stubRetryState(t)
	gwIsolate(t)
	gwStubCommands(t)
	stubBinaries(t, "ip", backendIPTables)
	gwStubHost(t, map[string][]string{"lo": {"192.0.2.10/24"}})
	be := &mockRouteBackend{}
	routeEngine = be
	return be
}

func sourceIPSyncConfig(t *testing.T, sources ...string) *config.Config {
	t.Helper()
	cfg := familyTestConfig(true, true)
	set := gwTestSet("vlans", "lo", "")
	set.Targets.SourceIPs = sources
	cfg.Sets = []*config.SetConfig{set}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	return cfg
}

func takeSetOps(be *mockRouteBackend) []string {
	ops := be.setOps
	be.setOps = nil
	return ops
}

func TestTheMonitorRestoringASourceIPSetNeverEmptiesItsSourceSets(t *testing.T) {
	be := sourceIPSyncRig(t)
	cfg := sourceIPSyncConfig(t, "10.10.0.0/24", "2001:db8:10::/64")
	RoutingSyncConfig(cfg)
	s4, s6 := sourceIPSetNames("vlans")
	if ops := takeSetOps(be); !slices.Contains(ops, "add "+s4) || !slices.Contains(ops, "add "+s6) {
		t.Fatalf("the first sync did not load the source sets: %v", ops)
	}
	for round := 1; round <= 2; round++ {
		RoutingForceResync(cfg)
		for _, op := range takeSetOps(be) {
			if op == "flush "+s4 || op == "flush "+s6 || op == "destroy "+s4 || op == "destroy "+s6 || strings.HasPrefix(op, "del b4r_vlans") && strings.Contains(op, "_s") {
				t.Errorf("restore %d emptied a source set that the live rules still match against: %s", round, op)
			}
		}
	}
}

func TestASourceIPSetSwapsItsPrefixesByAddingBeforeRemoving(t *testing.T) {
	be := sourceIPSyncRig(t)
	var added, removed []string
	be.addElementsFn = func(name string, ips []string, _ int) {
		if strings.HasSuffix(name, "_s4") {
			added = append(added, ips...)
		}
	}
	be.delElementsFn = func(name string, ips []string) {
		if strings.HasSuffix(name, "_s4") {
			removed = append(removed, ips...)
		}
	}
	RoutingSyncConfig(sourceIPSyncConfig(t, "10.10.0.0/24", "10.20.0.0/24"))
	takeSetOps(be)
	added = nil
	RoutingSyncConfig(sourceIPSyncConfig(t, "10.10.0.0/24", "10.30.0.0/24"))
	s4, _ := sourceIPSetNames("vlans")
	ops := takeSetOps(be)
	add, del := slices.Index(ops, "add "+s4), slices.Index(ops, "del "+s4)
	if add < 0 || del < 0 || del < add || slices.Contains(ops, "flush "+s4) {
		t.Fatalf("want the new prefixes added before the old one is removed and no flush, got %v", ops)
	}
	if !slices.Contains(added, "10.30.0.0/24") || !slices.Equal(removed, []string{"10.20.0.0/24"}) {
		t.Errorf("added %v and removed %v, want 10.30.0.0/24 added and only 10.20.0.0/24 removed", added, removed)
	}
}

func TestASourceIPSetForgetsNoPrefixAFailedLoadMayHaveLeftBehind(t *testing.T) {
	familyResetGlobals(t)
	be := &mockRouteBackend{}
	var removed []string
	be.delElementsFn = func(name string, ips []string) { removed = append(removed, ips...) }
	load := func(sources ...string) error {
		cfg := sourceIPSyncConfig(t, sources...)
		return routePrepareSourceIPs(be, cfg, cfg.Sets[0])
	}
	if err := load("10.10.0.0/24", "10.20.0.0/24"); err != nil {
		t.Fatal(err)
	}
	be.addFails = true
	if err := load("10.10.0.0/24", "10.30.0.0/24"); err == nil {
		t.Fatal("a refused load of the source set went unreported")
	}
	be.addFails = false
	if err := load("10.10.0.0/24"); err != nil {
		t.Fatal(err)
	}
	slices.Sort(removed)
	if !slices.Equal(removed, []string{"10.20.0.0/24", "10.30.0.0/24"}) {
		t.Errorf("removed %v, want both the prefix of the first list and the one the failed load may have added", removed)
	}
}

func TestAnNftSourceSetIsRefilledInOneTransaction(t *testing.T) {
	r := sourceIPRigFor(t, backendNFTables, config.RoutingModeInterface, []string{"10.10.0.0/24", "10.20.0.0/24"}, false)
	var execs []string
	fake := run
	run = func(args ...string) (string, error) {
		execs = append(execs, strings.Join(args, " "))
		return fake(args...)
	}
	s4, _ := sourceIPSetNames(r.set.Id)
	add := func(elements string) string {
		return "add element inet " + routeNftTable + " " + s4 + " { " + elements + " }\n"
	}
	for _, round := range []struct {
		name    string
		sources []string
		want    string
	}{
		{"first load", nil, "nft -f -\nflush set inet " + routeNftTable + " " + s4 + "\n" + add("10.10.0.0/24, 10.20.0.0/24")},
		{"unchanged list", nil, "nft -f -\n" + add("10.10.0.0/24, 10.20.0.0/24")},
		{"changed list", []string{"10.10.0.0/24"}, "nft -f -\nflush set inet " + routeNftTable + " " + s4 + "\n" + add("10.10.0.0/24")},
	} {
		if round.sources != nil {
			r.set.Targets.SourceIPs = round.sources
			if err := r.cfg.Validate(); err != nil {
				t.Fatal(err)
			}
		}
		r.scripts, execs = nil, nil
		if err := r.install(); err != nil {
			t.Fatalf("%s: %v", round.name, err)
		}
		if !slices.Contains(r.scripts, round.want) {
			t.Errorf("%s: want the source set loaded by the one nft script\n%s\ngot\n%s", round.name, round.want, strings.Join(r.scripts, "\n"))
		}
		for _, line := range execs {
			if strings.HasPrefix(line, "nft flush set") && strings.HasSuffix(line, s4) {
				t.Errorf("%s: the source set was emptied on its own before it was refilled: %s", round.name, line)
			}
		}
	}
}

func TestASourceIPSetDropsTheSourceSetOfAFamilyThatLostItsLastAddress(t *testing.T) {
	be := sourceIPSyncRig(t)
	s4, s6 := sourceIPSetNames("vlans")
	RoutingSyncConfig(sourceIPSyncConfig(t, "10.10.0.0/24", "2001:db8:10::/64"))
	takeSetOps(be)

	RoutingSyncConfig(sourceIPSyncConfig(t, "10.10.0.0/24"))
	ops := takeSetOps(be)
	if !slices.Contains(ops, "destroy "+s6) || slices.Contains(ops, "destroy "+s4) {
		t.Fatalf("an IPv6 family left without addresses must drop %s and keep %s: %v", s6, s4, ops)
	}

	RoutingSyncConfig(sourceIPSyncConfig(t))
	if ops := takeSetOps(be); !slices.Contains(ops, "destroy "+s4) {
		t.Fatalf("a set whose source IPs were cleared kept %s: %v", s4, ops)
	}
	if len(routeSourceIPApplied) != 0 {
		t.Errorf("the record of loaded source sets outlived them: %v", routeSourceIPApplied)
	}

	RoutingSyncConfig(sourceIPSyncConfig(t, "10.10.0.0/24"))
	takeSetOps(be)
	RoutingSyncConfig(familyTestConfig(true, true))
	if ops := takeSetOps(be); !slices.Contains(ops, "destroy "+s4) {
		t.Fatalf("a removed set kept its source set %s: %v", s4, ops)
	}
}

func refuseSourceGuards(t *testing.T) *bool {
	t.Helper()
	logged := runLogged
	refuse := false
	runLogged = func(op string, args ...string) bool {
		if refuse && strings.Contains(strings.Join(args, " "), "--match-set") {
			return false
		}
		return logged(op, args...)
	}
	t.Cleanup(func() { runLogged = logged })
	return &refuse
}

func TestAFailedRebuildPutsTheOldSourceListBackIntoTheSourceSet(t *testing.T) {
	be := sourceIPSyncRig(t)
	refuse := refuseSourceGuards(t)
	var removed []string
	be.delElementsFn = func(name string, ips []string) {
		if strings.HasSuffix(name, "_s4") {
			removed = append(removed, ips...)
		}
	}
	RoutingSyncConfig(sourceIPSyncConfig(t, "192.0.2.0/24"))
	*refuse = true
	RoutingSyncConfig(sourceIPSyncConfig(t, "192.0.2.0/24", "203.0.113.0/24"))
	*refuse = false
	s4, _ := sourceIPSetNames("vlans")
	if got := routeSourceIPApplied["vlans"][s4]; !slices.Equal(got, []string{"192.0.2.0/24"}) {
		t.Errorf("after a failed rebuild %s holds %v, want the old list under the old rules", s4, got)
	}
	if !slices.Contains(removed, "203.0.113.0/24") {
		t.Errorf("the prefix of the failed rebuild stayed in %s: removed %v", s4, removed)
	}
}

func TestAForcedResyncOfAFailingEditPutsTheOldSourceListBack(t *testing.T) {
	sourceIPSyncRig(t)
	refuse := refuseSourceGuards(t)
	RoutingSyncConfig(sourceIPSyncConfig(t, "192.0.2.0/24"))
	*refuse = true
	edited := sourceIPSyncConfig(t, "192.0.2.0/24", "203.0.113.0/24")
	RoutingSyncConfig(edited)
	RoutingForceResync(edited)
	*refuse = false
	s4, _ := sourceIPSetNames("vlans")
	if got := routeSourceIPApplied["vlans"][s4]; !slices.Equal(got, []string{"192.0.2.0/24"}) {
		t.Errorf("after a forced resync of a failing edit %s holds %v, want the list the kept rules were built for", s4, got)
	}
}

func TestAFailedRestoreOfTheSourceListIsRetriedOnTheNextSync(t *testing.T) {
	be := sourceIPSyncRig(t)
	refuse := refuseSourceGuards(t)
	old := sourceIPSyncConfig(t, "192.0.2.0/24")
	RoutingSyncConfig(old)
	*refuse = true
	be.addElementsFn = func(name string, ips []string, _ int) {
		be.addFails = *refuse && slices.Equal(ips, []string{"192.0.2.0/24"})
	}
	RoutingSyncConfig(sourceIPSyncConfig(t, "192.0.2.0/24", "203.0.113.0/24"))
	*refuse = false
	be.addElementsFn, be.addFails = nil, false
	s4, _ := sourceIPSetNames("vlans")
	if got := routeSourceIPApplied["vlans"][s4]; len(got) != 2 {
		t.Fatalf("a restore that failed should record both lists in %s, got %v", s4, got)
	}
	RoutingSyncConfig(old)
	if got := routeSourceIPApplied["vlans"][s4]; !slices.Equal(got, []string{"192.0.2.0/24"}) {
		t.Errorf("the next sync of the old config left %s holding %v, want the old list", s4, got)
	}
}

func TestASetWhoseFirstInstallFailsLeavesNoSourceSetBehind(t *testing.T) {
	be := sourceIPSyncRig(t)
	refuse := refuseSourceGuards(t)
	*refuse = true
	RoutingSyncConfig(sourceIPSyncConfig(t, "192.0.2.0/24"))
	s4, _ := sourceIPSetNames("vlans")
	ops := takeSetOps(be)
	if _, left := routeSourceIPApplied["vlans"]; left || !slices.Contains(ops, "destroy "+s4) {
		t.Errorf("a set whose first install failed kept %s: applied %v, ops %v", s4, routeSourceIPApplied["vlans"], ops)
	}
}
