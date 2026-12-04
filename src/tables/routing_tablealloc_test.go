package tables

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestRouteParseRtTables(t *testing.T) {
	names := map[int]string{}
	routeParseRtTables("#\n# reserved values\n#\n255\tlocal\n254\tmain\n253\tdefault\n0\tunspec\n#\n252\tvpn\n1  inr.ruhep # trailing\nbogus\tname\n", names)

	if got := names[252]; got != "vpn" {
		t.Fatalf("252 = %q, want vpn", got)
	}
	if got := names[254]; got != "main" {
		t.Fatalf("254 = %q, want main", got)
	}
	if got := names[1]; got != "inr.ruhep" {
		t.Fatalf("1 = %q, want inr.ruhep", got)
	}
	if _, ok := names[0]; !ok {
		t.Fatalf("0 missing")
	}
}

func TestRouteTableNameReadsRtTablesDir(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "rt_tables")
	if err := os.WriteFile(main, []byte("255 local\n252 vpn\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(dir, "rt_tables.d")
	if err := os.Mkdir(extra, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extra, "mwan3.conf"), []byte("251 mwan3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extra, "ignored.txt"), []byte("250 nope\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldFile, oldDir := rtTablesFile, rtTablesDir
	rtTablesFile, rtTablesDir = main, extra
	routeForgetRtTableNames()
	t.Cleanup(func() {
		rtTablesFile, rtTablesDir = oldFile, oldDir
		routeForgetRtTableNames()
	})

	if name, ok := routeTableName(252); !ok || name != "vpn" {
		t.Fatalf("252 = %q,%v; want vpn,true", name, ok)
	}
	if name, ok := routeTableName(251); !ok || name != "mwan3" {
		t.Fatalf("251 = %q,%v; want mwan3,true", name, ok)
	}
	if _, ok := routeTableName(250); ok {
		t.Fatalf("250 should not be named, .txt files are not read")
	}
}

func TestRouteTableTakenByOthersRejectsANamedTable(t *testing.T) {
	oldNames, oldForeign := routeRtTableNames, routeTableForeignRoutes
	routeRtTableNames = func() map[int]string {
		return map[int]string{255: "local", 254: "main", 253: "default", 252: "vpn"}
	}
	routeTableForeignRoutes = func(int, string) bool { return false }
	routeForgetRtTableNames()
	t.Cleanup(func() {
		routeRtTableNames = oldNames
		routeTableForeignRoutes = oldForeign
		routeForgetRtTableNames()
	})

	if !hasBinary("ip") {
		t.Skip("ip binary not present")
	}
	if !routeTableTakenByOthers(proxyLocalDeliveryTable, "eth0", nil) {
		t.Fatalf("table %d is named 'vpn' in rt_tables and must read as taken", proxyLocalDeliveryTable)
	}
	if routeTableTakenByOthers(137, "eth0", nil) {
		t.Fatalf("table 137 is unnamed and holds no foreign routes, it must read as free")
	}
}

func TestProxyTableCachesTheChoiceUntilCleared(t *testing.T) {
	oldPick := routePickProxyTable
	calls := 0
	routePickProxyTable = func(map[int]bool) int {
		calls++
		return 317
	}
	proxyTableForget()
	t.Cleanup(func() {
		routePickProxyTable = oldPick
		proxyTableForget()
	})

	if got := proxyTable(nil); got != 317 {
		t.Fatalf("proxyTable() = %d, want 317", got)
	}
	if got := proxyTable(nil); got != 317 {
		t.Fatalf("second proxyTable() = %d, want 317", got)
	}
	if calls != 1 {
		t.Fatalf("picker ran %d times, want 1", calls)
	}

	proxyTableForget()
	if got := proxyTable(nil); got != 317 || calls != 2 {
		t.Fatalf("after forget: table=%d calls=%d, want 317 and 2", got, calls)
	}
}

func TestRouteProxyTableCandidatesPrefer252AndAvoidPerSetBand(t *testing.T) {
	cands := routeProxyTableCandidates()
	if len(cands) == 0 || cands[0] != proxyLocalDeliveryTable {
		t.Fatalf("first candidate = %v, want %d", cands, proxyLocalDeliveryTable)
	}
	for _, c := range cands {
		if c >= 100 && c <= 249 {
			t.Fatalf("candidate %d falls inside the per-set routing table band 100-249", c)
		}
		if c == 253 || c == 254 || c == 255 || c == 0 {
			t.Fatalf("candidate %d is a reserved table", c)
		}
	}
}

func TestRouteLineIsProxyLocal(t *testing.T) {
	yes := []string{
		"local default dev lo scope host",
		"local 0.0.0.0/0 dev lo",
		"local ::/0 dev lo",
	}
	for _, l := range yes {
		if !routeLineIsProxyLocal(l) {
			t.Fatalf("%q should read as b4's own local-delivery route", l)
		}
	}
	no := []string{
		"default via 10.0.0.1 dev eth0",
		"local 10.0.0.1 dev eth0 scope host",
		"local default dev eth0",
		"192.168.1.0/24 dev br-lan",
		"",
	}
	for _, l := range no {
		if routeLineIsProxyLocal(l) {
			t.Fatalf("%q should not read as b4's own local-delivery route", l)
		}
	}
}

func TestRouteRuleField(t *testing.T) {
	line := "32764:\tfrom all to 1.0.0.1 lookup vpn"
	if got := routeRuleField(line, "lookup"); got != "vpn" {
		t.Fatalf("lookup = %q, want vpn", got)
	}
	if got := routeRuleField(line, "fwmark"); got != "" {
		t.Fatalf("fwmark = %q, want empty", got)
	}
	line2 := "3:\tfrom all fwmark 0x237a0/0x27fff lookup 252"
	if got := routeRuleField(line2, "fwmark"); got != "0x237a0/0x27fff" {
		t.Fatalf("fwmark = %q", got)
	}
	if got := routeRuleField(line2, "lookup"); got != "252" {
		t.Fatalf("lookup = %q", got)
	}
}

func TestRouteRuleRefsInMatchesByNumberAndByName(t *testing.T) {
	oldNames := routeRtTableNames
	routeRtTableNames = func() map[int]string { return map[int]string{252: "vpn"} }
	routeForgetRtTableNames()
	t.Cleanup(func() {
		routeRtTableNames = oldNames
		routeForgetRtTableNames()
	})

	targets := map[string][]string{
		"vpn":  {"32764:\tfrom all to 1.0.0.1 lookup vpn"},
		"9999": {"100:\tfrom all fwmark 0x10000000/0x10000000 lookup 9999"},
	}
	if refs := routeRuleRefsIn(targets, 252); len(refs) != 1 {
		t.Fatalf("table 252 is named vpn and one rule looks it up, got %v", refs)
	}
	if refs := routeRuleRefsIn(targets, 9999); len(refs) != 1 {
		t.Fatalf("table 9999 is referenced by number, got %v", refs)
	}
	if refs := routeRuleRefsIn(targets, 317); len(refs) != 0 {
		t.Fatalf("table 317 is referenced by nothing, got %v", refs)
	}
}

func TestRouteTableHeldInIgnoresOurOwnLocalRoute(t *testing.T) {
	oldNames := routeRtTableNames
	routeRtTableNames = func() map[int]string { return map[int]string{252: "vpn"} }
	routeForgetRtTableNames()
	t.Cleanup(func() {
		routeRtTableNames = oldNames
		routeForgetRtTableNames()
	})

	if routeTableHeldIn(map[string]bool{}, 252) {
		t.Fatalf("an empty table must read as free even when it has a name")
	}
	if !routeTableHeldIn(map[string]bool{"vpn": true}, 252) {
		t.Fatalf("routes listed under the table's name must count")
	}
	if !routeTableHeldIn(map[string]bool{"317": true}, 317) {
		t.Fatalf("routes listed under the table's number must count")
	}
}

func TestRouteRuleRefsInIgnoresB4sOwnRules(t *testing.T) {
	oldNames := routeRtTableNames
	routeRtTableNames = func() map[int]string { return map[int]string{} }
	routeForgetRtTableNames()
	t.Cleanup(func() {
		routeRtTableNames = oldNames
		routeForgetRtTableNames()
	})

	own := "3:\tfrom all fwmark 0x237a0/0x27fff lookup 252"
	foreign := "32764:\tfrom all to 1.0.0.1 lookup 252"

	if refs := routeRuleRefsIn(map[string][]string{"252": {own}}, 252); len(refs) != 0 {
		t.Fatalf("a rule b4 left behind after an unclean stop must not make 252 look taken, got %v", refs)
	}
	if refs := routeRuleRefsIn(map[string][]string{"252": {own, foreign}}, 252); len(refs) != 1 {
		t.Fatalf("a rule somebody else added must still count, got %v", refs)
	}
}

func TestRouteRuleIsOwn(t *testing.T) {
	if !routeRuleIsOwn("3:\tfrom all fwmark 0x237a0/0x27fff lookup 252") {
		t.Fatalf("a tproxy mark must read as b4's own")
	}
	if routeRuleIsOwn("100:\tfrom all fwmark 0x10000000/0x10000000 lookup 9999") {
		t.Fatalf("the TUN reinject mark is outside the tproxy range")
	}
	if routeRuleIsOwn("32764:\tfrom all to 1.0.0.1 lookup vpn") {
		t.Fatalf("a rule with no fwmark cannot be b4's proxy rule")
	}
}

func TestRouteRuleIsOwnDemandsB4sExactSignature(t *testing.T) {
	stubRtTableNames(t, map[int]string{})
	own := []string{
		"3:\tfrom all fwmark 0x237a0/0x27fff lookup 252",
		"10137:\tfrom all fwmark 0x1f4/0x27fff lookup 137",
	}
	for _, l := range own {
		if !routeRuleIsOwn(l) {
			t.Errorf("b4 installs this rule itself: %q", l)
		}
	}
	foreign := []string{
		"32765:\tfrom all fwmark 0x1/0x1 lookup 300",
		"32765:\tfrom all fwmark 0x237a0/0x27fff lookup 300",
		"10137:\tfrom all fwmark 0x1f4/0x3f00 lookup 137",
		"10200:\tfrom all fwmark 0x1f4/0x27fff lookup 137",
		"1000:\tfrom all fwmark 0x100/0x3f00 lookup 1",
		"32764:\tfrom all to 1.0.0.1 lookup vpn",
		"10137:\tfrom all fwmark 0x1f4 lookup 137",
		"3:\tfrom all fwmark 0x237a0 lookup 252",
	}
	for _, l := range foreign {
		if routeRuleIsOwn(l) {
			t.Errorf("this rule does not carry b4's signature: %q", l)
		}
	}
}

func TestAnUnmaskedRuleIsNeverReadAsB4s(t *testing.T) {
	for _, line := range []string{
		"10229:\tfrom all fwmark 0x5179 lookup 229",
		"3:\tfrom all fwmark 0x20000 lookup 252",
	} {
		if routeRuleIsOwn(line) {
			t.Fatalf("every rule b4 installs carries the 0x27fff mask, for a routed set and for a proxy set "+
				"alike, so a rule without one belongs to another program. Reading it as b4's own drops it from "+
				"the list of foreign references to that table, and b4 then takes a table something else is "+
				"already using: %q", line)
		}
	}
}

func TestRouteRuleIsOwnReadsATableByItsRtTablesName(t *testing.T) {
	stubRtTableNames(t, map[int]string{0: "unspec", 100: "wan0", 137: "vpn"})

	if line := "10137:\tfrom all fwmark 0x1234/0x27fff lookup vpn"; !routeRuleIsOwn(line) {
		t.Errorf("iproute2 prints table 137 as vpn once rt_tables names it, and this is the rule b4 installs into it: %q", line)
	}
	for _, line := range []string{
		"10200:\tfrom all fwmark 0x1234/0x27fff lookup vpn",
		"10137:\tfrom all fwmark 0x1234/0x27fff lookup wan0",
		"10137:\tfrom all fwmark 0x1234/0x27fff lookup other",
		"10137:\tfrom all fwmark 0x1234/0x3f00 lookup vpn",
		"10000:\tfrom all fwmark 0x1234/0x27fff lookup unspec",
	} {
		if routeRuleIsOwn(line) {
			t.Errorf("b4's rule into a table carries the 0x%x mask at priority %d plus that table's number, which is above 0 and has this name, so this one is not b4's: %q", routeSetMarkMask, routePolicyRuleBase, line)
		}
	}
}

func TestRoutePickProxyTableReportsExhaustionInsteadOfClaiming252(t *testing.T) {
	oldNames := routeRtTableNames
	named := map[int]string{}
	for _, c := range routeProxyTableCandidates() {
		named[c] = "taken"
	}
	routeRtTableNames = func() map[int]string { return named }
	routeForgetRtTableNames()
	t.Cleanup(func() {
		routeRtTableNames = oldNames
		routeForgetRtTableNames()
	})

	if !hasBinary("ip") {
		t.Skip("ip binary not present")
	}
	if got := routePickProxyTableExec(nil); got != 0 {
		t.Fatalf("every candidate is taken, so the picker must report exhaustion, got table %d", got)
	}
}

func TestAllocationRefusesWhenEveryTableIsTaken(t *testing.T) {
	prevTaken := routeTableForeignRoutes
	prevNames := routeRtTableNames
	routeTableForeignRoutes = func(int, string) bool { return true }
	routeRtTableNames = func() map[int]string { return map[int]string{} }
	t.Cleanup(func() {
		routeTableForeignRoutes = prevTaken
		routeRtTableNames = prevNames
		routeForgetRtTableNames()
		routeIfaceAuto = make(map[string]routeState)
	})
	routeForgetRtTableNames()
	routeIfaceAuto = make(map[string]routeState)

	cfg := config.NewConfig()
	set := config.NewSetConfig()
	set.Id = "exhausted"
	set.Routing.Enabled = true
	set.Routing.EgressInterface = "wg0"

	mark, table := routeResolveIDs(&cfg, &set)
	if mark != 0 || table != 0 {
		t.Fatalf("with every table between 100 and 249 already carrying another program's routes there is "+
			"nothing left to take. Handing back an occupied one puts b4's default route into a table something "+
			"else steers traffic with, and a zero mark makes the policy rule 'fwmark 0x0/0x27fff', which matches "+
			"nearly every packet on the box: got mark 0x%x table %d", mark, table)
	}
}

func TestRouteLookupMatchesTableTakesTheNumberOrTheName(t *testing.T) {
	oldNames := routeRtTableNames
	routeRtTableNames = func() map[int]string { return map[int]string{100: "wan0", 200: "wan1"} }
	routeForgetRtTableNames()
	t.Cleanup(func() {
		routeRtTableNames = oldNames
		routeForgetRtTableNames()
	})

	if !RouteLookupMatchesTable("100", "100") {
		t.Error("an unnamed table is printed as its number and must still match")
	}
	if !RouteLookupMatchesTable("wan0", "100") {
		t.Error("ip renders a table named in /etc/iproute2/rt_tables by that name, so a rule on table 100 of an " +
			"ASUS router reads as 'lookup wan0' and comparing against the number alone reads it as absent")
	}
	if RouteLookupMatchesTable("wan1", "100") {
		t.Error("another table's name must not match")
	}
	if RouteLookupMatchesTable("wan0", "199") {
		t.Error("a table with no name of its own must not borrow another's")
	}
}

func rtTablesAt(t *testing.T, dir string, contents string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), dir)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "rt_tables"), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestRouteTableNameReadsTheDirectoriesIpFallsBackTo(t *testing.T) {
	fallback := rtTablesAt(t, "share", "190 wgclient\n")

	oldFile, oldDir, oldFallback := rtTablesFile, rtTablesDir, rtTablesFallbackDirs
	rtTablesFile = filepath.Join(t.TempDir(), "absent")
	rtTablesDir = filepath.Join(t.TempDir(), "absent.d")
	rtTablesFallbackDirs = []string{fallback}
	routeForgetRtTableNames()
	t.Cleanup(func() {
		rtTablesFile, rtTablesDir, rtTablesFallbackDirs = oldFile, oldDir, oldFallback
		routeForgetRtTableNames()
	})

	if name, ok := routeTableName(190); !ok || name != "wgclient" {
		t.Fatalf("190 = %q,%v; want wgclient,true. ip reads /etc/iproute2/rt_tables and falls back to the copy "+
			"shipped with the package, and on entware it reads neither, so a name b4 cannot see is still printed "+
			"in 'ip rule show' and every table comparison b4 makes against a number reads a live rule as missing",
			name, ok)
	}
}

func TestTheSystemRtTablesFileWinsOverTheFallback(t *testing.T) {
	fallback := rtTablesAt(t, "share", "190 fromthepackage\n")
	primary := rtTablesAt(t, "etc", "190 fromtheadmin\n")

	oldFile, oldDir, oldFallback := rtTablesFile, rtTablesDir, rtTablesFallbackDirs
	rtTablesFile = filepath.Join(primary, "rt_tables")
	rtTablesDir = filepath.Join(primary, "rt_tables.d")
	rtTablesFallbackDirs = []string{fallback}
	routeForgetRtTableNames()
	t.Cleanup(func() {
		rtTablesFile, rtTablesDir, rtTablesFallbackDirs = oldFile, oldDir, oldFallback
		routeForgetRtTableNames()
	})

	if name, _ := routeTableName(190); name != "fromtheadmin" {
		t.Fatalf("190 = %q, want fromtheadmin; the file an administrator edits has to beat the one the package "+
			"ships, or b4 compares against a name nothing prints", name)
	}
}

func pinnedTableTestSet(id, mode string, table int) *config.SetConfig {
	set := config.NewSetConfig()
	set.Id, set.Name = id, id
	set.Enabled = true
	set.Routing.Enabled = true
	set.Routing.Mode = mode
	set.Routing.EgressInterface = "wg0"
	set.Routing.FWMark = 0x1234
	set.Routing.Table = table
	return &set
}

func stubProxyTablePicker(t *testing.T) {
	t.Helper()
	prevRun, prevNames, prevForeign := run, routeRtTableNames, routeTableForeignRoutes
	prevIP, hadIP := hasBinaryCache.Load("ip")
	origCache, origAuto := routeRuleCache, routeIfaceAuto
	t.Cleanup(func() {
		run, routeRtTableNames, routeTableForeignRoutes = prevRun, prevNames, prevForeign
		routeForgetRtTableNames()
		if hadIP {
			hasBinaryCache.Store("ip", prevIP)
		} else {
			hasBinaryCache.Delete("ip")
		}
		routeRuleCache, routeIfaceAuto = origCache, origAuto
		proxyTableForget()
	})
	run = func(...string) (string, error) { return "", nil }
	routeRtTableNames = func() map[int]string { return map[int]string{} }
	routeTableForeignRoutes = func(int, string) bool { return false }
	routeForgetRtTableNames()
	hasBinaryCache.Store("ip", true)
	routeRuleCache = make(map[string]routeState)
	routeIfaceAuto = make(map[string]routeState)
	proxyTableForget()
}

func TestProxyTablePickerSkipsATablePinnedByASet(t *testing.T) {
	stubProxyTablePicker(t)

	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{pinnedTableTestSet("pinned", config.RoutingModeInterface, proxyLocalDeliveryTable)}
	if got := proxyTable(&cfg); got != proxyLocalDeliveryTable-1 {
		t.Fatalf("a set pins table %d, so transparent proxying must take %d instead of sharing it, got %d",
			proxyLocalDeliveryTable, proxyLocalDeliveryTable-1, got)
	}
}

func TestRouteSetPinnedTablesCountsOnlyTablesASetRoutesInto(t *testing.T) {
	disabled := pinnedTableTestSet("disabled", config.RoutingModeInterface, 252)
	disabled.Enabled = false
	routingOff := pinnedTableTestSet("routing-off", config.RoutingModeInterface, 251)
	routingOff.Routing.Enabled = false
	noMark := pinnedTableTestSet("no-mark", config.RoutingModeInterface, 250)
	noMark.Routing.FWMark = 0
	proxy := pinnedTableTestSet("proxy", config.RoutingModeProxy, 300)
	block := pinnedTableTestSet("block", config.RoutingModeBlock, 301)
	pinned := pinnedTableTestSet("pinned", "", 302)

	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{disabled, routingOff, noMark, proxy, block, pinned, nil}
	got := routeSetPinnedTables(&cfg)
	if len(got) != 1 || !got[302] {
		t.Fatalf("only an enabled interface set with both routing.fwmark and routing.table routes into its pinned table, want {302}, got %v", got)
	}
	if got := routeSetPinnedTables(nil); len(got) != 0 {
		t.Fatalf("no config pins nothing, got %v", got)
	}
}

func TestPinnedTableEqualToTheProxyTableIsRefused(t *testing.T) {
	stubProxyTablePicker(t)
	routePickProxyTable = func(map[int]bool) int { return proxyLocalDeliveryTable }
	t.Cleanup(func() { routePickProxyTable = routePickProxyTableExec })

	cfg := config.NewConfig()
	set := pinnedTableTestSet("pinned", config.RoutingModeInterface, proxyLocalDeliveryTable)

	if mark, table := routeResolveIDs(&cfg, set); mark != 0x1234 || table != proxyLocalDeliveryTable {
		t.Fatalf("before transparent proxying claims a table the pin must hold, got 0x%x/%d", mark, table)
	}

	if got := proxyTable(nil); got != proxyLocalDeliveryTable {
		t.Fatalf("proxyTable() = %d, want %d", got, proxyLocalDeliveryTable)
	}
	mark, table := routeResolveIDs(&cfg, set)
	if table == proxyLocalDeliveryTable || table == 0 || mark == 0 {
		t.Fatalf("table %d is transparent proxying's, so the pinned set must get a table of its own, got 0x%x/%d",
			proxyLocalDeliveryTable, mark, table)
	}

	set.Routing.Table = 199
	if mark, table := routeResolveIDs(&cfg, set); mark != 0x1234 || table != 199 {
		t.Fatalf("a pin on another table must hold, got 0x%x/%d", mark, table)
	}
}

func TestAProxySetRebuiltForAnIPv6ToggleKeepsItsTableFromAPinnedSet(t *testing.T) {
	type step struct {
		name                      string
		pinnedOn, ipv6, failProxy bool
	}
	for _, tc := range []struct {
		name  string
		steps []step
	}{
		{"the reinstall succeeds", []step{
			{"proxy set alone", false, false, false},
			{"pinned set turned on", true, false, false},
			{"IPv6 turned on", true, true, false},
			{"next sync", true, true, false},
		}},
		{"the reinstall fails once", []step{
			{"proxy set alone", false, false, false},
			{"pinned set turned on", true, false, false},
			{"IPv6 turned on, the proxy set's install fails", true, true, true},
			{"retried sync", true, true, false},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubProxyTablePicker(t)
			staticResetGlobals(t)
			t.Cleanup(routeClearSyncRetry)
			run = func(args ...string) (string, error) {
				if slices.ContainsFunc(args, func(a string) bool { return a == "del" || a == "-D" || a == "delete" || a == "flush" }) {
					return "", errors.New("deletes fail in this test")
				}
				return "", nil
			}
			runLogged = func(string, ...string) bool { return false }
			var added, deleted []staticCall
			be := staticSyncBackend(&added, &deleted)
			failProxy := false
			be.ensureChainFn = func(chain string, _ bool) error {
				if failProxy && strings.Contains(chain, "proxyset") {
					return errors.New("the proxy set's chain is refused in this test")
				}
				return nil
			}
			routeEngine = be

			for _, step := range tc.steps {
				failProxy = step.failProxy
				proxy := staticTestSet(config.RoutingModeProxy, []string{"203.0.113.9"})
				proxy.Id, proxy.Name = "proxyset", "proxyset"
				pinned := staticTestSet(config.RoutingModeInterface, []string{"198.51.100.7"})
				pinned.Id, pinned.Name, pinned.Enabled = "pinnedset", "pinnedset", step.pinnedOn
				pinned.Routing.Table = proxyLocalDeliveryTable
				cfg := familyTestConfig(true, step.ipv6)
				cfg.Sets = []*config.SetConfig{proxy, pinned}
				RoutingSyncConfig(cfg)

				proxyAt, pinnedAt := routeRuleCache["proxyset"].table, routeRuleCache["pinnedset"].table
				if chosen := proxyTableIfChosen(); chosen != proxyAt {
					t.Fatalf("%s: the proxy set's state holds table %d, yet b4 remembers %d as the proxy table", step.name, proxyAt, chosen)
				}
				if proxyAt != proxyLocalDeliveryTable {
					t.Fatalf("%s: the proxy set moved from table %d to %d while b4 ran", step.name, proxyLocalDeliveryTable, proxyAt)
				}
				if pinnedAt == proxyAt {
					t.Fatalf("%s: the pinned set shares table %d with the proxy set", step.name, proxyAt)
				}
			}
		})
	}
}
