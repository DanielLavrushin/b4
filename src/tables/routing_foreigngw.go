package tables

import (
	"net"
	"strconv"
	"strings"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

func routeForeignDefaultGateway(iface, table string, ipv6 bool) string {
	fam, dump := routeFamily{name: "v4"}, "-4"
	if ipv6 {
		fam, dump = routeFamily{name: "v6", flag: []string{"-6"}}, "-6"
	}
	out, err := run("ip", dump, "route", "show", "table", "all")
	if err != nil {
		return ""
	}
	rules, _ := routeRuleLines(fam)
	own := routeOwnTableNames(rules, table)
	defaults := make(map[string]string)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "default" || routeRuleField(line, "dev") != iface {
			continue
		}
		gw, tbl := routeRuleField(line, "via"), routeRuleField(line, "table")
		ip := net.ParseIP(gw)
		if ip == nil || (ip.To4() == nil) != ipv6 || tbl == "" || own[tbl] || routeRuleField(line, "proto") == routeProtoID {
			continue
		}
		if _, ok := defaults[tbl]; !ok {
			defaults[tbl] = gw
		}
	}
	for _, line := range rules {
		from, _, _ := strings.Cut(routeRuleField(line, "from"), "/")
		if gw, ok := defaults[routeRuleField(line, "lookup")]; ok && routeIfaceHasAddr(iface, from) {
			return gw
		}
	}
	agreed := ""
	for _, gw := range defaults {
		if agreed != "" && gw != agreed {
			return ""
		}
		agreed = gw
	}
	return agreed
}

func routeOwnTableNames(rules []string, table string) map[string]bool {
	own := map[string]bool{table: true, "main": true, "local": true, "default": true, "254": true, "255": true, "253": true}
	for _, st := range routeRuleCache {
		if st.table <= 0 {
			continue
		}
		own[strconv.Itoa(st.table)] = true
		if name, ok := routeTableName(st.table); ok {
			own[name] = true
		}
	}
	for _, line := range rules {
		if routeRuleIsOwn(line) {
			own[routeRuleField(line, "lookup")] = true
		}
	}
	return own
}

func routeIfaceHasAddr(iface, addr string) bool {
	ip := net.ParseIP(addr)
	ifc, err := net.InterfaceByName(iface)
	if ip == nil || err != nil {
		return false
	}
	addrs, err := ifc.Addrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}

func routeNextHopFamily(v6 bool) string {
	if v6 {
		return "IPv6"
	}
	return "IPv4"
}

type routeNextHop int

const (
	routeNextHopNone routeNextHop = iota
	routeNextHopVia
	routeNextHopMissing
	routeNextHopFailed
)

type routeNextHopRetry struct {
	iface, advice string
	wait, gap     int
}

const routeNextHopRetryMaxGap = 64

func routeRetryNextHops(ipv4, ipv6 bool) {
	for _, st := range routeRuleCache {
		if config.RoutingUsesTProxy(st.mode) || st.iface == "" || st.table <= 0 {
			continue
		}
		table := strconv.Itoa(st.table)
		for _, v6 := range []bool{false, true} {
			if v6 && !(ipv6 && st.ipv6) || !v6 && !(ipv4 && st.ipv4) {
				continue
			}
			held, _ := routeGatewayWarned.Load(st.setID + "|nexthop|" + routeNextHopFamily(v6))
			retry, ok := held.(*routeNextHopRetry)
			if !ok {
				continue
			}
			if retry.wait > 0 {
				retry.wait--
				continue
			}
			retry.gap = min(max(2*retry.gap, 1), routeNextHopRetryMaxGap)
			retry.wait = retry.gap
			src, gw := routeGetIfaceAddr(st.iface, v6), st.gwV4
			if v6 {
				gw = st.gwV6
			}
			if gw == "" {
				if found, _ := routeDefaultGatewayForIface(st.iface, table, v6); found == "" {
					continue
				}
			}
			if egress := routeUsableEgressIP(st, st.iface, v6); egress != "" {
				src = egress
			}
			routeNoteNextHop(st, st.iface, src, routeReplaceDefaultRoute(st.iface, src, gw, table, v6), v6, false)
		}
	}
}

func routeNoteNextHop(st routeState, iface, src string, hop routeNextHop, v6, installed bool) {
	family := routeNextHopFamily(v6)
	key := st.setID + "|nexthop|" + family
	if hop == routeNextHopFailed {
		held, _ := routeGatewayWarned.Load(key)
		if prev, ok := held.(*routeNextHopRetry); ok && installed {
			prev.wait, prev.gap = 0, 0
		}
		return
	}
	if hop != routeNextHopMissing {
		held, _ := routeGatewayWarned.LoadAndDelete(key)
		if prev, _ := held.(*routeNextHopRetry); hop == routeNextHopVia && prev != nil && prev.advice != "" {
			log.Infof("Routing: set '%s' now has a gateway for its %s traffic on %s", routeStateSetName(st), family, iface)
		}
		return
	}
	held, _ := routeGatewayWarned.Load(key)
	prev, warned := held.(*routeNextHopRetry)
	if warned && !installed {
		return
	}
	if src == "" {
		routeGatewayWarned.Store(key, &routeNextHopRetry{iface: iface})
		return
	}
	advice := "fill in the set's Gateway (routing.egress_gateway) with that router's address"
	if own := routeAddrForFamily(st.egressGW, v6); own != "" {
		advice = "the set's Gateway (routing.egress_gateway) holds " + own + ", which b4 could not use or install as the next hop on " +
			iface + ", so it has to be replaced with the address of a router on that link"
	} else if gw := net.ParseIP(st.egressGW); gw != nil && (gw.To4() == nil) != v6 && (v6 && st.ipv4 || !v6 && st.ipv6) {
		advice = "the set's Gateway (routing.egress_gateway) holds the " + routeNextHopFamily(!v6) + " address " + st.egressGW +
			" and takes one address, so the " + family + " router's address would replace it there"
	}
	routeGatewayWarned.Store(key, &routeNextHopRetry{iface: iface, advice: advice})
	if warned && prev.iface == iface && prev.advice == advice {
		return
	}
	log.Warnf("Routing: set '%s' sends its %s traffic straight out of %s without a gateway: b4 found no %s router through %s that it could install, in main or in another routing table. On a link like this every address the set reaches must answer on the link itself, so behind a router its connections get no answer; %s", routeStateSetName(st), family, iface, family, iface, advice)
}
