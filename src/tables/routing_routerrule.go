package tables

import (
	"strconv"

	"github.com/daniellavrushin/b4/config"
)

func routeRouterRuleWanted(st routeState) bool {
	if config.RoutingUsesTProxy(st.mode) || st.iface == "" || st.mark == 0 || !KeeneticOS() || routeTunnelPortUnknown(st) {
		return false
	}
	if st.routerOut {
		return true
	}
	for _, other := range routeRuleCache {
		if config.RoutingUsesTProxy(other.mode) || other.iface == "" {
			continue
		}
		if other.mark == st.mark && other.table == st.table && other.routerOut {
			return true
		}
	}
	return false
}

func routeRouterRuleArgs(fam routeFamily, op string, mark uint32, table int) []string {
	args := append([]string{"ip"}, fam.flag...)
	return append(args, "rule", op, "fwmark", routeSetMarkRule(mark), "iif", "lo",
		"lookup", strconv.Itoa(table), "priority", strconv.Itoa(routeRouterRulePriority))
}

func routeRuleIsRouterRule(line string) bool {
	prio, ok := routeRulePriority(line)
	return ok && prio == routeRouterRulePriority && routeRuleIsOwn(line)
}

func routeRouterRuleInstalled(lines []string, mark uint32, table int) bool {
	want := routeSetMarkRule(mark)
	tableStr := strconv.Itoa(table)
	for _, line := range lines {
		if routeRuleIsRouterRule(line) && routeRuleField(line, "fwmark") == want &&
			RouteLookupMatchesTable(routeRuleField(line, "lookup"), tableStr) {
			return true
		}
	}
	return false
}

func routeRouterRuleKeyed(line string, wanted map[routePolicyRuleKey]struct{}) bool {
	fw, lookup := routeRuleField(line, "fwmark"), routeRuleField(line, "lookup")
	for key := range wanted {
		if key.router() && routeSetMarkRule(key.mark) == fw && RouteLookupMatchesTable(lookup, strconv.Itoa(key.table)) {
			return true
		}
	}
	return false
}

func routeRouterRuleOfCachedSet(line string) bool {
	fw, lookup := routeRuleField(line, "fwmark"), routeRuleField(line, "lookup")
	for _, st := range routeRuleCache {
		if st.mark != 0 && st.table > 0 && routeSetMarkRule(st.mark) == fw && RouteLookupMatchesTable(lookup, strconv.Itoa(st.table)) {
			return true
		}
	}
	return false
}

func routeDropUnwantedRouterRules(fam routeFamily, lines []string, wanted map[routePolicyRuleKey]struct{}) {
	held := make(map[routePolicyRuleKey]struct{}, len(routeRouterRuleHeld))
	for _, key := range routeRouterRuleHeld {
		held[key] = struct{}{}
	}
	for _, line := range lines {
		if !routeRuleIsRouterRule(line) || routeRouterRuleKeyed(line, wanted) ||
			routeRouterRuleKeyed(line, held) || !routeRouterRuleOfCachedSet(line) {
			continue
		}
		args := append([]string{"ip"}, fam.flag...)
		args = append(args, "rule", "del", "fwmark", routeRuleField(line, "fwmark"), "iif", "lo",
			"lookup", routeRuleField(line, "lookup"), "priority", strconv.Itoa(routeRouterRulePriority))
		runLogged("routing: remove router-traffic ip rule "+fam.name, args...)
	}
}
