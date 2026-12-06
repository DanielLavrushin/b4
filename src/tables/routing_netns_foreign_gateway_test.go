package tables

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	fgwEgress     = "b4fg0"
	fgwEgressNode = "b4fg0n"
	fgwLan        = "b4fl0"
	fgwLanNode    = "b4fl0n"
	fgwRouterIP   = "10.201.60.1"
	fgwPeer       = "10.201.60.2"
	fgwLanIP      = "10.201.61.1"
	fgwClient     = "10.201.61.100"
	fgwTarget     = "198.51.100.161"
	fgwPort       = 18161
	fgwTable      = "16386"
	fgwSetID      = "netns-foreign-gateway"
)

func TestNetnsASecondWANsGatewayIsTakenFromTheTableItsSourceRuleNames(t *testing.T) {
	netnsGatewayEngines(t, func(t *testing.T, engine string) {
		gwKeepSysctl(t, "net/ipv4/ip_forward", "1")
		uplink, lan := gwStartNode(t), gwStartNode(t)
		egdLink(t, uplink, fgwEgress, fgwEgressNode, fgwRouterIP, fgwPeer)
		egdLink(t, lan, fgwLan, fgwLanNode, fgwLanIP, fgwClient)
		uplink.run(t, "ip", "addr", "add", fgwTarget+"/32", "dev", "lo")
		uplink.run(t, "sh", "-c", "echo 1 > /proc/sys/net/ipv4/conf/all/arp_ignore")
		gwServe(t, uplink, net.JoinHostPort("0.0.0.0", strconv.Itoa(fgwPort)), egdAnswer(fgwEgress))

		netnsRun(t, "ip", "route", "add", "default", "via", fgwPeer, "dev", fgwEgress, "table", fgwTable)
		t.Cleanup(func() { _, _ = run("ip", "route", "flush", "table", fgwTable) })
		netnsRun(t, "ip", "rule", "add", "from", fgwRouterIP, "lookup", fgwTable, "priority", "1154")
		t.Cleanup(func() { _, _ = run("ip", "rule", "del", "from", fgwRouterIP, "lookup", fgwTable, "priority", "1154") })

		set := netnsGatewaySet(fgwSetID, fgwEgress, "")
		set.Targets.IPs = []string{fgwTarget}
		set.Targets.IpsToMatch = []string{fgwTarget}
		cfg := netnsGatewayConfig(engine, set)
		netnsGatewayInstall(t, cfg)
		t.Cleanup(netnsStartQueueListener(t, uint16(cfg.Queue.StartNum)))

		table := strconv.Itoa(netnsGatewayState(t, fgwSetID).table)
		routes := netnsRun(t, "ip", "route", "show", "table", table)
		if !strings.Contains(routes, "default via "+fgwPeer+" dev "+fgwEgress) {
			t.Errorf("the main table has no default through %s, only table %s does, named by the rule for %s's "+
				"address; the set's table must take that next hop instead of 'default dev %s':\n%s",
				fgwEgress, fgwTable, fgwEgress, fgwEgress, routes)
		}

		var reply string
		err := lan.inside(func() error {
			c, err := net.DialTimeout("tcp4", net.JoinHostPort(fgwTarget, strconv.Itoa(fgwPort)), 3*time.Second)
			if err != nil {
				return err
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(3 * time.Second))
			buf := make([]byte, 32)
			n, err := c.Read(buf)
			reply = string(buf[:n])
			return err
		})
		if err != nil || reply != fgwEgress {
			netnsLogState(t, engine)
			t.Errorf("a LAN device's connection to the set's destination must reach it through the uplink's router, "+
				"which answers no ARP for addresses behind it; got reply %q (%v)", reply, err)
		}
	})
}

func TestNetnsASecondWANsGatewayAddedAfterTheSetIsPickedUpByTheMonitor(t *testing.T) {
	netnsGatewayEngines(t, func(t *testing.T, engine string) {
		buf := captureTablesLog(t)
		gwKeepSysctl(t, "net/ipv4/ip_forward", "1")
		uplink, lan := gwStartNode(t), gwStartNode(t)
		egdLink(t, uplink, fgwEgress, fgwEgressNode, fgwRouterIP, fgwPeer)
		egdLink(t, lan, fgwLan, fgwLanNode, fgwLanIP, fgwClient)
		uplink.run(t, "ip", "addr", "add", fgwTarget+"/32", "dev", "lo")
		uplink.run(t, "sh", "-c", "echo 1 > /proc/sys/net/ipv4/conf/all/arp_ignore")
		gwServe(t, uplink, net.JoinHostPort("0.0.0.0", strconv.Itoa(fgwPort)), egdAnswer(fgwEgress))
		netnsRun(t, "ip", "rule", "add", "from", fgwRouterIP, "lookup", fgwTable, "priority", "1154")
		t.Cleanup(func() { _, _ = run("ip", "rule", "del", "from", fgwRouterIP, "lookup", fgwTable, "priority", "1154") })
		t.Cleanup(func() { _, _ = run("ip", "route", "flush", "table", fgwTable) })

		set := netnsGatewaySet(fgwSetID, fgwEgress, "")
		set.Targets.IPs = []string{fgwTarget}
		set.Targets.IpsToMatch = []string{fgwTarget}
		cfg := netnsGatewayConfig(engine, set)
		netnsGatewayInstall(t, cfg)
		t.Cleanup(netnsStartQueueListener(t, uint16(cfg.Queue.StartNum)))

		table := strconv.Itoa(netnsGatewayState(t, fgwSetID).table)
		if routes := netnsRun(t, "ip", "route", "show", "table", table); !strings.Contains(routes, "default dev "+fgwEgress) {
			t.Fatalf("with table %s still empty the set must start on 'default dev %s':\n%s", fgwTable, fgwEgress, routes)
		}
		if !strings.Contains(buf.String(), "without a gateway") {
			t.Fatalf("a set left on 'default dev' of an Ethernet link must say so:\n%s", buf.String())
		}

		netnsRun(t, "ip", "route", "add", "default", "via", fgwPeer, "dev", fgwEgress, "table", fgwTable)
		RoutingReconcilePolicyRules(cfg)

		if routes := netnsRun(t, "ip", "route", "show", "table", table); !strings.Contains(routes, "default via "+fgwPeer+" dev "+fgwEgress) {
			netnsLogState(t, engine)
			t.Fatalf("KeeneticOS fills a second WAN's table after the link comes up, past the reinstall that link "+
				"event set off, so the monitor has to pick the gateway up for a set left without one:\n%s", routes)
		}
		if !strings.Contains(buf.String(), "now has a gateway") {
			t.Errorf("the set's earlier warning has to be answered once the gateway is in place:\n%s", buf.String())
		}
	})
}

func TestNetnsAnIPv6LinkLocalDefaultOnAnotherLinkIsNoNextHopForTheSet(t *testing.T) {
	netnsRequire(t)
	for _, key := range []string{"net/ipv6/conf/all/disable_ipv6", "net/ipv6/conf/default/disable_ipv6"} {
		gwKeepSysctl(t, key, "0")
	}
	uplink, other := gwStartNode(t), gwStartNode(t)
	uplink.attach(t, fgwEgress, fgwEgressNode)
	other.attach(t, fgwLan, fgwLanNode)
	for _, dev := range []string{fgwEgress, fgwLan} {
		netnsRun(t, "ip", "link", "set", dev, "up")
	}
	netnsRun(t, "ip", "-6", "addr", "add", "fe80::60:2/64", "dev", fgwEgress, "nodad")
	netnsRun(t, "ip", "-6", "addr", "add", "fe80::61:2/64", "dev", fgwLan, "nodad")

	netnsRun(t, "ip", "-6", "route", "add", "default", "via", "fe80::1", "dev", fgwLan)
	t.Cleanup(func() { _, _ = run("ip", "-6", "route", "del", "default", "via", "fe80::1", "dev", fgwLan) })
	netnsRun(t, "ip", "-6", "route", "add", "default", "via", "fe80::99", "dev", fgwEgress, "table", fgwTable)
	t.Cleanup(func() { _, _ = run("ip", "-6", "route", "flush", "table", fgwTable) })
	t.Cleanup(func() { _, _ = run("ip", "-6", "route", "flush", "table", "171") })

	routeReplaceDefaultRoute(fgwEgress, "", "", "171", true)

	routes := netnsRun(t, "ip", "-6", "route", "show", "table", "171")
	if !strings.Contains(routes, "default via fe80::99 dev "+fgwEgress) {
		t.Fatalf("main's IPv6 default is a link-local router on %s, which exists only on that link; every link has "+
			"fe80::/64, so it looks reachable through %s too, but the set has to take the router table %s names "+
			"through %s:\n%s", fgwLan, fgwEgress, fgwTable, fgwEgress, routes)
	}
}
