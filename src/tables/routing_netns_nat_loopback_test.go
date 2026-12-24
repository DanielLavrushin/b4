package tables

import (
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

const (
	nlSetID     = "netns-nat-loopback"
	nlBridge    = "b4nlbr0"
	nlWan       = "b4nlw0"
	nlVpn       = "b4nlv0"
	nlLanIP     = "10.201.51.1"
	nlLanNet    = "10.201.51.0/24"
	nlClient    = "10.201.51.100"
	nlServer    = "10.201.51.10"
	nlWanIP     = "198.51.100.150"
	nlWanPeer   = "198.51.100.151"
	nlVpnIP     = "10.201.52.1"
	nlVpnPeer   = "10.201.52.2"
	nlInet      = "203.0.113.77"
	nlPort      = "443"
	nlAnswerLAN = "lan-server"
	nlAnswerVPN = "beyond-the-vpn"
	nlAnswerWAN = "beyond-the-wan"
)

type nlRig struct {
	client, outside *gwNode
}

func nlStart(t *testing.T) *nlRig {
	t.Helper()
	gwKeepSysctl(t, "net/ipv4/ip_forward", "1")
	gwKeepSysctl(t, "net/ipv4/conf/all/send_redirects", "0")

	_, _ = run("ip", "link", "del", nlBridge)
	netnsRun(t, "ip", "link", "add", nlBridge, "type", "bridge")
	t.Cleanup(func() { _, _ = run("ip", "link", "del", nlBridge) })
	netnsRun(t, "ip", "addr", "add", nlLanIP+"/24", "dev", nlBridge)
	netnsRun(t, "ip", "link", "set", nlBridge, "up")

	client, server, wan, vpn := gwStartNode(t), gwStartNode(t), gwStartNode(t), gwStartNode(t)
	for _, port := range []struct {
		node                 *gwNode
		router, inside, addr string
	}{
		{client, "b4nlpc", "b4nlc", nlClient},
		{server, "b4nlps", "b4nls", nlServer},
	} {
		port.node.attach(t, port.router, port.inside)
		netnsRun(t, "ip", "link", "set", port.router, "master", nlBridge)
		netnsRun(t, "ip", "link", "set", port.router, "up")
		port.node.run(t, "ip", "addr", "add", port.addr+"/24", "dev", port.inside)
		port.node.run(t, "ip", "route", "add", "default", "via", nlLanIP)
	}
	egdLink(t, wan, nlWan, "b4nlwn", nlWanIP, nlWanPeer)
	egdLink(t, vpn, nlVpn, "b4nlvn", nlVpnIP, nlVpnPeer)
	for _, node := range []*gwNode{wan, vpn} {
		node.run(t, "ip", "addr", "add", nlInet+"/32", "dev", "lo")
	}
	netnsRun(t, "ip", "route", "add", nlInet+"/32", "via", nlWanPeer, "dev", nlWan)

	gwServe(t, server, net.JoinHostPort(nlServer, nlPort), egdAnswer(nlAnswerLAN))
	gwServe(t, vpn, net.JoinHostPort(nlInet, nlPort), egdAnswer(nlAnswerVPN))
	gwServe(t, wan, net.JoinHostPort(nlInet, nlPort), egdAnswer(nlAnswerWAN))

	for _, rule := range [][]string{
		{"PREROUTING", "-d", nlWanIP, "-p", "tcp", "--dport", nlPort, "-j", "DNAT", "--to-destination", net.JoinHostPort(nlServer, nlPort)},
		{"POSTROUTING", "-s", nlLanNet, "-d", nlLanNet, "-o", nlBridge, "-j", "SNAT", "--to-source", nlLanIP},
		{"POSTROUTING", "-s", nlLanNet, "-o", nlWan, "-j", "MASQUERADE"},
	} {
		netnsRun(t, append([]string{"iptables", "-w", "-t", "nat", "-A"}, rule...)...)
		t.Cleanup(func() { _, _ = run(append([]string{"iptables", "-w", "-t", "nat", "-D"}, rule...)...) })
	}
	return &nlRig{client: client, outside: wan}
}

func nlDial(node *gwNode, dst string) string {
	var reply string
	err := node.inside(func() error {
		c, err := net.DialTimeout("tcp4", net.JoinHostPort(dst, nlPort), 1500*time.Millisecond)
		if err != nil {
			return err
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 64)
		n, err := c.Read(buf)
		reply = string(buf[:n])
		return err
	})
	if err != nil {
		return fmt.Sprintf("error: %v", err)
	}
	return reply
}

func nlRejectAddressTypeMatch(t *testing.T) {
	t.Helper()
	t.Cleanup(routeLocalGuardForget)
	routeLocalGuardMu.Lock()
	defer routeLocalGuardMu.Unlock()
	for _, tool := range []string{"nft", "iptables", "ip6tables"} {
		routeLocalGuardRejected[tool] = true
	}
}

func nlInterfaceSet(sources ...string) *config.SetConfig {
	set := netnsGatewaySet(nlSetID, nlVpn, "")
	set.Routing.SourceInterfaces = sources
	set.Targets.IPs = []string{"0.0.0.0/0"}
	set.Targets.IpsToMatch = []string{"0.0.0.0/0"}
	return set
}

func TestNetnsAPortForwardOnTheRoutersAddressIsReachedFromTheLAN(t *testing.T) {
	for _, tc := range []struct {
		name   string
		set    func() *config.SetConfig
		inet   string
		listed bool
	}{
		{"capture only", func() *config.SetConfig {
			set := nlInterfaceSet()
			set.Routing.Enabled = false
			return set
		}, nlAnswerWAN, false},
		{"interface set limited to the LAN", func() *config.SetConfig { return nlInterfaceSet(nlBridge) }, nlAnswerVPN, false},
		{"interface set without a source limit", func() *config.SetConfig { return nlInterfaceSet() }, nlAnswerVPN, false},
		{"interface set on a kernel without the address-type match", func() *config.SetConfig { return nlInterfaceSet() }, nlAnswerVPN, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			netnsGatewayEngines(t, func(t *testing.T, engine string) {
				rig := nlStart(t)
				if got := nlDial(rig.client, nlWanIP); got != nlAnswerLAN {
					t.Fatalf("without b4 a LAN client must reach the port forward by the router's address, got %q", got)
				}
				cfg := netnsGatewayConfig(engine, tc.set())
				seen, stop := netnsMarkedQueueListener(t, uint16(cfg.Queue.StartNum))
				defer stop()
				if tc.listed {
					nlRejectAddressTypeMatch(t)
				}
				netnsGatewayInstall(t, cfg)
				if tc.listed {
					st := netnsGatewayState(t, nlSetID)
					rules := strings.Join(netnsGatewayRules(t, engine, st.chainPre, false), "\n")
					if strings.Contains(rules, "addrtype") || strings.Contains(rules, "fib daddr") || !strings.Contains(rules, nlWanIP) {
						t.Fatalf("the chain must list the router's addresses here, got:\n%s", rules)
					}
				}

				inet := nlDial(rig.client, nlInet)
				inside := nlDial(rig.client, nlWanIP)
				outside := nlDial(rig.outside, nlWanIP)
				t.Logf("LAN to internet %q, LAN to the router's address %q, internet to the router's address %q, queued by mark %v", inet, inside, outside, seen())
				if inet != tc.inet {
					t.Errorf("a LAN client's connection to %s must end %s, got %q", nlInet, tc.inet, inet)
				}
				if inside != nlAnswerLAN {
					t.Errorf("a LAN client must reach the port forward on the router's own address %s, got %q", nlWanIP, inside)
				}
				if outside != nlAnswerLAN {
					t.Errorf("a client on the internet must reach the port forward on the router's own address %s, got %q", nlWanIP, outside)
				}
				if t.Failed() && tc.set().Routing.Enabled {
					st := netnsGatewayState(t, nlSetID)
					t.Logf("%s:\n%s", st.chainPre, strings.Join(netnsGatewayRules(t, engine, st.chainPre, false), "\n"))
				}
			})
		})
	}
}
