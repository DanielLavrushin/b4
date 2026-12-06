package tables

import (
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func resolvePinned(t *testing.T, mark uint32, table int) (uint32, int) {
	t.Helper()
	origCache := routeRuleCache
	origAuto := routeIfaceAuto
	origForeign := routeTableForeignRoutes
	origRun := run
	proxyTableMu.Lock()
	chosen, resolved := proxyTableChosen, proxyTableResolved
	proxyTableMu.Unlock()
	t.Cleanup(func() {
		routeRuleCache = origCache
		routeIfaceAuto = origAuto
		routeTableForeignRoutes = origForeign
		run = origRun
		proxyTableMu.Lock()
		proxyTableChosen, proxyTableResolved = chosen, resolved
		proxyTableMu.Unlock()
	})
	routeRuleCache = make(map[string]routeState)
	routeIfaceAuto = make(map[string]routeState)
	routeTableForeignRoutes = func(int, string) bool { return false }
	run = func(...string) (string, error) { return "", nil }
	proxyTableForget()
	stubRtTableNames(t, map[int]string{})

	cfg := config.NewConfig()
	set := config.NewSetConfig()
	set.Id, set.Name = "pinned", "pinned"
	set.Routing.EgressInterface = "eth0"
	set.Routing.FWMark = mark
	set.Routing.Table = table
	return routeResolveIDs(&cfg, &set)
}

func TestPinnedKernelTableIsRefused(t *testing.T) {
	for _, pinned := range []int{253, 254, 255} {
		_, table := resolvePinned(t, 0x10, pinned)
		if table == pinned {
			t.Errorf("pinned table %d was accepted; b4 would install the set's default route into the kernel's own table and delete it on cleanup", pinned)
		}
		if config.IsReservedRouteTable(table) || table <= 0 {
			t.Errorf("pinned table %d got table %d, want a free table b4 assigns", pinned, table)
		}
	}
}

func TestPinnedOrdinaryTableIsKept(t *testing.T) {
	for _, pinned := range []int{1, 100, 252, 256, 9999} {
		mark, table := resolvePinned(t, 0x10, pinned)
		if mark != 0x10 || table != pinned {
			t.Errorf("pinned 0x10/%d resolved to 0x%x/%d, want it kept", pinned, mark, table)
		}
	}
}

func TestPinnedTableIsKeptAfterAProxySetChoseTheProxyTable(t *testing.T) {
	proxyTableMu.Lock()
	chosen, resolved := proxyTableChosen, proxyTableResolved
	proxyTableMu.Unlock()
	pick := routePickProxyTable
	t.Cleanup(func() {
		routePickProxyTable = pick
		proxyTableMu.Lock()
		proxyTableChosen, proxyTableResolved = chosen, resolved
		proxyTableMu.Unlock()
	})
	routePickProxyTable = func(map[int]bool) int { return proxyLocalDeliveryTable }
	proxyTableForget()

	cfg := config.NewConfig()
	buildRouteState(&cfg, quicTestSet(true, false))
	if got := proxyTableIfChosen(); got != proxyLocalDeliveryTable {
		t.Fatalf("a proxy set's buildRouteState left the proxy table at %d, want %d", got, proxyLocalDeliveryTable)
	}

	if mark, table := resolvePinned(t, 0x10, proxyLocalDeliveryTable); mark != 0x10 || table != proxyLocalDeliveryTable {
		t.Errorf("after a proxy set chose table %d, pinned 0x10/%d resolved to 0x%x/%d, want it kept", proxyLocalDeliveryTable, proxyLocalDeliveryTable, mark, table)
	}
}
