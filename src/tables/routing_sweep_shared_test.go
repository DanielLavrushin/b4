package tables

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const sweepSharedTable = 137

func sweepSharedTableDeletes(t *testing.T, lookup string, foreignV4, foreignV6 bool) []string {
	t.Helper()
	stubBinaries(t, "ip")
	names := map[int]string{}
	if lookup != strconv.Itoa(sweepSharedTable) {
		names[sweepSharedTable] = lookup
	}
	stubRtTableNames(t, names)
	own := fmt.Sprintf("%d:\tfrom all fwmark 0x%x/0x%x lookup %s", routePolicyRuleBase+sweepSharedTable, 0x1234, routeSetMarkMask, lookup)
	foreign := fmt.Sprintf("5000:\tfrom all fwmark 0x500/0xf00 lookup %s", lookup)
	rules := func(withForeign bool) string {
		if withForeign {
			return foreign + "\n" + own
		}
		return own
	}
	routes := map[string]string{}
	for _, table := range []string{strconv.Itoa(sweepSharedTable), lookup} {
		routes["ip route show table "+table] = strings.Join([]string{
			"default via 192.168.9.1 dev ovpn9",
			"blackhole default metric " + routeKillSwitchMetric,
		}, "\n")
		routes["ip -6 route show table "+table] = "default dev ovpn9 metric 1024 pref medium"
	}

	prevRun, prevDel, prevProto := run, routeDelRuleLoop, routeIPSupportsProto
	t.Cleanup(func() { run, routeDelRuleLoop, routeIPSupportsProto = prevRun, prevDel, prevProto })
	routeIPSupportsProto = func() bool { return true }
	var deleted []string
	routeDelRuleLoop = func(ipv6 bool, mark, table string) {
		deleted = append(deleted, fmt.Sprintf("rule del ipv6=%v fwmark %s lookup %s", ipv6, mark, table))
	}
	run = func(args ...string) (string, error) {
		joined := strings.Join(args, " ")
		switch {
		case joined == "ip rule show":
			return rules(foreignV4), nil
		case joined == "ip -6 rule show":
			return rules(foreignV6), nil
		case strings.Contains(joined, " rule del "), strings.Contains(joined, " -D "):
			return "", errors.New("stub: no such rule")
		case strings.Contains(joined, " route del "):
			deleted = append(deleted, joined)
		}
		return routes[joined], nil
	}

	routeSweepOwnRules()
	return deleted
}

func TestTheSweepLeavesAnUntaggedDefaultInATableAnotherServicesRuleAlsoPointsAt(t *testing.T) {
	deleted := sweepSharedTableDeletes(t, strconv.Itoa(sweepSharedTable), true, true)

	for _, cmd := range deleted {
		if strings.Contains(cmd, " del default ") {
			t.Errorf("table %d is also the target of a rule b4 did not add, so its untagged default may belong to that service, and nothing puts it back if b4 does not install there; the sweep deleted it: %s", sweepSharedTable, cmd)
		}
	}
	blackhole := fmt.Sprintf("ip route del blackhole default metric %s table %d", routeKillSwitchMetric, sweepSharedTable)
	if !slices.Contains(deleted, blackhole) {
		t.Errorf("the metric-%s blackhole is b4's kill switch shape and must still be swept from a shared table; deletes run:\n%s", routeKillSwitchMetric, strings.Join(deleted, "\n"))
	}
}

func TestTheSweepJudgesATableSharedInEachAddressFamilyOnItsOwn(t *testing.T) {
	deleted := sweepSharedTableDeletes(t, strconv.Itoa(sweepSharedTable), true, false)

	if slices.Contains(deleted, fmt.Sprintf("ip route del default dev ovpn9 table %d", sweepSharedTable)) {
		t.Errorf("another service's IPv4 rule points at table %d, so the untagged IPv4 default there must stay; deletes run:\n%s", sweepSharedTable, strings.Join(deleted, "\n"))
	}
	v6 := fmt.Sprintf("ip -6 route del default dev ovpn9 metric 1024 table %d", sweepSharedTable)
	if !slices.Contains(deleted, v6) {
		t.Errorf("only b4's leftover IPv6 rule points at table %d, and an IPv6 lookup never reaches a table through an IPv4 rule, so in IPv6 the table is not shared and its untagged default is swept like any other a leftover b4 rule alone reaches; %q never ran. Deletes run:\n%s", sweepSharedTable, v6, strings.Join(deleted, "\n"))
	}
}

func TestTheSweepRemovesB4sRuleAndRoutesFromATableNamedInRtTables(t *testing.T) {
	deleted := sweepSharedTableDeletes(t, "vpn", false, false)

	want := []string{
		fmt.Sprintf("rule del ipv6=false fwmark 0x1234/0x%x lookup %d", routeSetMarkMask, sweepSharedTable),
		fmt.Sprintf("rule del ipv6=true fwmark 0x1234/0x%x lookup %d", routeSetMarkMask, sweepSharedTable),
		fmt.Sprintf("ip route del default dev ovpn9 table %d", sweepSharedTable),
		fmt.Sprintf("ip route del blackhole default metric %s table %d", routeKillSwitchMetric, sweepSharedTable),
		fmt.Sprintf("ip -6 route del default dev ovpn9 metric 1024 table %d", sweepSharedTable),
	}
	for _, cmd := range want {
		if !slices.Contains(deleted, cmd) {
			t.Errorf("ip rule show prints table %d by its rt_tables name, as \"lookup vpn\", and b4's rule into it carries b4's mask and priority %d; the startup sweep must still recognise it as b4's own and remove it with its routes, or they stay until a reboot. %q never ran; deletes run:\n%s",
				sweepSharedTable, routePolicyRuleBase+sweepSharedTable, cmd, strings.Join(deleted, "\n"))
		}
	}
}

func TestTheSweepLeavesAnUntaggedDefaultInANamedTableAnotherServicesRuleAlsoPointsAt(t *testing.T) {
	deleted := sweepSharedTableDeletes(t, "vpn", true, true)

	for _, cmd := range deleted {
		if strings.Contains(cmd, " del default ") {
			t.Errorf("table %d is named vpn and another service's rule also looks it up, so its untagged default may be that service's; the sweep must read the table as shared through its name and keep it, but ran: %s", sweepSharedTable, cmd)
		}
	}
	blackhole := fmt.Sprintf("ip route del blackhole default metric %s table %d", routeKillSwitchMetric, sweepSharedTable)
	if !slices.Contains(deleted, blackhole) {
		t.Errorf("b4's kill switch blackhole must still be swept from a named shared table; deletes run:\n%s", strings.Join(deleted, "\n"))
	}
}
