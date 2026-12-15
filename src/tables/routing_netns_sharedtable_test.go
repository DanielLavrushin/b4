package tables

import (
	"fmt"
	"strings"
	"testing"
)

func TestNetnsSharedTableLeavesNoB4DefaultRouteBehind(t *testing.T) {
	netnsGatewayEngines(t, func(t *testing.T, engine string) {
		netnsProbeRouteProtocolsAfresh(t)
		const table = 221
		d0 := netnsGatewaySet("netns-sharedtable-d0", netnsPrimary, "")
		d0.Routing.FWMark, d0.Routing.Table = 0x6c71, table
		d1 := netnsGatewaySet("netns-sharedtable-d1", netnsSecondary, "")
		d1.Routing.FWMark, d1.Routing.Table = 0x6c72, table
		tableStr := fmt.Sprint(table)
		netnsRun(t, "ip", "route", "add", "default", "dev", netnsPrimary, "metric", "100", "table", tableStr)
		t.Cleanup(func() {
			_, _ = run("ip", "route", "del", "default", "dev", netnsPrimary, "metric", "100", "table", tableStr)
		})
		netnsGatewayInstall(t, netnsGatewayConfig(engine, d0, d1))

		protoRoutes := func() string {
			return strings.TrimSpace(netnsRun(t, "ip", "route", "show", "table", tableStr, "proto", routeProtoID))
		}
		if got := protoRoutes(); !strings.Contains(got, "default") || !strings.Contains(got, "dev "+netnsSecondary) || strings.Contains(got, "dev "+netnsPrimary) {
			t.Fatalf("the second set's proto %s default route must replace the first set's in table %d, got:\n%s", routeProtoID, table, got)
		}

		RoutingSyncConfig(netnsGatewayConfig(engine, d0))
		RoutingSyncConfig(netnsGatewayConfig(engine))

		if got := protoRoutes(); got != "" {
			t.Errorf("with both sets off table %d, b4's proto %s default routes must all be gone; the last set's cleanup has to reach the route the other interface's set left:\n%s", table, routeProtoID, got)
		}
		all := netnsRun(t, "ip", "route", "show", "table", tableStr)
		if !strings.Contains(all, "default") || !strings.Contains(all, "metric 100") {
			t.Errorf("the default route without proto %s that table %d held before the sets must survive their cleanup:\n%s", routeProtoID, table, all)
		}
	})
}
