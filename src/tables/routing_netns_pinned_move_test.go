package tables

import (
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func netnsHasPinnedRule(rules string, mark uint32, table string) bool {
	for _, line := range strings.Split(rules, "\n") {
		if routeRuleField(line, "fwmark") == routeSetMarkRule(mark) && routeRuleField(line, "lookup") == table {
			return true
		}
	}
	return false
}

func TestNetnsASetLeavingASharedPairInTheSameSaveTakesTheOldRuleWithIt(t *testing.T) {
	netnsGatewayEngines(t, func(t *testing.T, engine string) {
		uplink := gwStartNode(t)
		egdLink(t, uplink, fgwEgress, fgwEgressNode, fgwRouterIP, fgwPeer)

		moved := netnsGatewaySet("netns-moved", fgwEgress, "")
		moved.Routing.FWMark, moved.Routing.Table = 0x6c65, 198
		leaving := netnsGatewaySet("netns-leaving", fgwEgress, "")
		leaving.Routing.FWMark, leaving.Routing.Table = 0x6c65, 198
		netnsGatewayInstall(t, netnsGatewayConfig(engine, moved, leaving))

		next := *moved
		next.Routing.Table = 199
		blocked := *leaving
		blocked.Routing.Mode = config.RoutingModeBlock
		RoutingSyncConfig(netnsGatewayConfig(engine, &next, &blocked))

		rules := netnsRun(t, "ip", "rule", "show")
		if netnsHasPinnedRule(rules, 0x6c65, "198") {
			t.Errorf("in one save one set moved to table 199 and the other became a block set, so no set marks "+
				"0x6c65 for table 198; that rule stays ahead of the moved set's own and sends its traffic into 198:\n%s", rules)
		}
		if !netnsHasPinnedRule(rules, 0x6c65, "199") {
			t.Errorf("the moved set has no rule for its new table 199:\n%s", rules)
		}
	})
}

func TestNetnsASetMovedOffASharedTableTakesOnlyItsOwnRuleWithIt(t *testing.T) {
	netnsGatewayEngines(t, func(t *testing.T, engine string) {
		uplink := gwStartNode(t)
		egdLink(t, uplink, fgwEgress, fgwEgressNode, fgwRouterIP, fgwPeer)

		moved := netnsGatewaySet("netns-moved", fgwEgress, "")
		moved.Routing.FWMark, moved.Routing.Table = 0x6c63, 196
		stays := netnsGatewaySet("netns-stays", fgwEgress, "")
		stays.Routing.FWMark, stays.Routing.Table = 0x6c64, 196
		netnsGatewayInstall(t, netnsGatewayConfig(engine, moved, stays))

		next := *moved
		next.Routing.Table = 197
		RoutingSyncConfig(netnsGatewayConfig(engine, &next, stays))

		rules := netnsRun(t, "ip", "rule", "show")
		has := func(mark uint32, table string) bool { return netnsHasPinnedRule(rules, mark, table) }
		if has(0x6c63, "196") {
			t.Errorf("the set moved from table 196 to 197 while another set stays on 196 with its own mark; its old "+
				"rule there matches before the new one and sends its traffic by the other set's route:\n%s", rules)
		}
		if !has(0x6c64, "196") {
			t.Errorf("retiring the moved set's rule took the rule of the set that stays on table 196:\n%s", rules)
		}
		if !has(0x6c63, "197") {
			t.Errorf("the moved set has no rule for its new table 197:\n%s", rules)
		}
	})
}
