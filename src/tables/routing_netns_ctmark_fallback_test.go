package tables

import (
	"net"
	"strconv"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

const (
	fbObserver = "b4fbobs"
	fbFirmware = "b4fbfw"
)

func fbNft(t *testing.T, args ...string) {
	t.Helper()
	netnsRun(t, append([]string{"nft", "add"}, args...)...)
}

func fbOverwriteConnectionMark(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { _, _ = run("nft", "delete", "table", "inet", fbFirmware) })
	fbNft(t, "table", "inet", fbFirmware)
	for _, hook := range []string{"prerouting", "output"} {
		fbNft(t, "chain", "inet", fbFirmware, hook, "{ type filter hook "+hook+" priority -100 ; }")
		fbNft(t, "rule", "inet", fbFirmware, hook, "ct", "mark", "set", "0x10c3d")
	}
}

func fbCountPerInterface(t *testing.T) func() (uplink, vpn int) {
	t.Helper()
	t.Cleanup(func() { _, _ = run("nft", "delete", "table", "inet", fbObserver) })
	fbNft(t, "table", "inet", fbObserver)
	for _, dev := range []string{tgsUplink, tgsVPN} {
		fbNft(t, "chain", "inet", fbObserver, dev, "{ type filter hook postrouting priority 300 ; }")
		fbNft(t, "rule", "inet", fbObserver, dev, "oifname", dev, "ip", "daddr", tgsTarget, "tcp", "dport", strconv.Itoa(tgsPort), "counter")
	}
	count := func(dev string) int {
		return gwNftPackets(netnsRun(t, "nft", "list", "chain", "inet", fbObserver, dev))
	}
	return func() (int, int) { return count(tgsUplink), count(tgsVPN) }
}

func TestNetnsAConnectionStaysInTheSetWhereTheFirmwareOverwritesTheConnectionMark(t *testing.T) {
	netnsRequire(t)
	if !nftWorking() {
		t.Skip("nftables is not usable here")
	}
	for _, engine := range []string{backendNFTables, backendIPTables} {
		for _, learned := range []bool{false, true} {
			name := engine + "/listed address"
			if learned {
				name = engine + "/learned address"
			}
			t.Run(name, func(t *testing.T) {
				routeForgetCTMarkVerdict()
				t.Cleanup(routeForgetCTMarkVerdict)
				routeCTMarkHeld.Store(false)

				var set *config.SetConfig
				rig := tgsSetUp(t, engine, func(s *config.SetConfig) {
					s.Routing.RouterTraffic = config.RouterTrafficInclude
					target := tgsTarget
					if learned {
						target = netnsTarget
					}
					s.Targets.IPs, s.Targets.IpsToMatch = []string{target}, []string{target}
					set = s
				})
				if learned {
					RoutingLearnIP(netnsGatewayConfig(engine, set), set, net.ParseIP(tgsTarget))
				}
				fbOverwriteConnectionMark(t)
				counts := fbCountPerInterface(t)

				for _, c := range []struct {
					from string
					dial func() error
				}{
					{"a device", func() error { return rig.lan.inside(func() error { return tgsDial(0) }) }},
					{"the router", func() error { return tgsDial(0) }},
				} {
					uplinkBefore, vpnBefore := counts()
					err := c.dial()
					uplink, vpn := counts()
					uplink, vpn = uplink-uplinkBefore, vpn-vpnBefore
					t.Logf("connection from %s: %d packets by the uplink, %d by the set's interface, dial error %v", c.from, uplink, vpn, err)
					if err != nil || uplink != 0 || vpn < 2 {
						netnsLogState(t, engine)
						t.Errorf("a connection from %s sent %d packets by the uplink and %d by the set's interface (%v): "+
							"with the connection mark overwritten every packet needs the set's mark, not only the first", c.from, uplink, vpn, err)
					}
				}
			})
		}
	}
}
