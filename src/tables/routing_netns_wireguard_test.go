package tables

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/netif"
	"golang.org/x/sys/unix"
)

const (
	wgtRouterWAN  = "10.201.60.1"
	wgtServerWAN  = "10.201.60.2"
	wgtRouterTun  = "10.201.61.2"
	wgtServerTun  = "10.201.61.1"
	wgtServerPort = 51830
	wgtProbePort  = 18630
	wgtSetID      = "netns-wireguard-set"
	wgtWAN        = "b4wgw"
	wgtWANPeer    = "b4wgwn"
	wgtLink       = "b4wgc"
	wgtServerLink = "b4wgs"
	wgtFromTable  = "16384"
	wgtFromPrio   = "1156"
)

var wgtRouterPort = 51840

type wgtTool struct {
	path, dir string
}

func wgtRequire(t *testing.T) *wgtTool {
	t.Helper()
	bin, err := exec.LookPath("wg")
	if err != nil {
		t.Skip("wg is not installed")
	}
	raw, err := os.ReadFile(bin)
	if err != nil {
		t.Skipf("read %s: %v", bin, err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "wg")
	if err := os.WriteFile(path, raw, 0o755); err != nil {
		t.Fatalf("copy wg: %v", err)
	}
	return &wgtTool{path: path, dir: dir}
}

func (w *wgtTool) key(t *testing.T, name string) (string, string) {
	t.Helper()
	priv := strings.TrimSpace(netnsRun(t, w.path, "genkey"))
	file := filepath.Join(w.dir, name+".key")
	if err := os.WriteFile(file, []byte(priv+"\n"), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	cmd := exec.Command(w.path, "pubkey")
	cmd.Stdin = strings.NewReader(priv + "\n")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("wg pubkey: %v", err)
	}
	return file, strings.TrimSpace(string(out))
}

func wgtAddLink(t *testing.T, name string) {
	t.Helper()
	_, _ = run("ip", "link", "del", name)
	if out, err := run("ip", "link", "add", name, "type", "wireguard"); err != nil {
		t.Skipf("this kernel creates no wireguard link: %s", strings.TrimSpace(out))
	}
	t.Cleanup(func() { _, _ = run("ip", "link", "del", name) })
	netif.ForgetIface(name)
	if kind := netif.Of(name); kind != netif.KindWireGuard {
		t.Skipf("%s reads as kind %d, not WireGuard: /sys does not show this namespace's links", name, kind)
	}
}

func TestNetnsTheListenPortOfAWireGuardLinkIsReadFromTheKernel(t *testing.T) {
	netnsRequire(t)
	w := wgtRequire(t)
	const fixed, random = "b4wgr0", "b4wgr1"
	wgtAddLink(t, fixed)
	wgtAddLink(t, random)

	port, err := routeTunnelListenPortNetlink(unix.WG_GENL_NAME, unix.WG_GENL_VERSION, fixed)
	if err != nil || port != 0 {
		t.Fatalf("a wireguard link that was never configured or brought up must read port 0 without an error, so b4 treats it as unknown; got %d (%v)", port, err)
	}

	key, _ := w.key(t, "fixed")
	netnsRun(t, w.path, "set", fixed, "private-key", key, "listen-port", "51831")
	port, err = routeTunnelListenPortNetlink(unix.WG_GENL_NAME, unix.WG_GENL_VERSION, fixed)
	if err != nil || port != 51831 {
		t.Fatalf("the listen port set to 51831 must read back as 51831 in host byte order; got %d (%v)", port, err)
	}

	key, _ = w.key(t, "random")
	netnsRun(t, w.path, "set", random, "private-key", key)
	netnsRun(t, "ip", "link", "set", random, "up")
	shown := strings.TrimSpace(netnsRun(t, w.path, "show", random, "listen-port"))
	port, err = routeTunnelListenPortNetlink(unix.WG_GENL_NAME, unix.WG_GENL_VERSION, random)
	if err != nil || port == 0 || strconv.Itoa(int(port)) != shown {
		t.Fatalf("a link that chose its own port when brought up must read the port wg shows, %s; got %d (%v)", shown, port, err)
	}

	if _, err := routeTunnelListenPortNetlink(unix.WG_GENL_NAME, unix.WG_GENL_VERSION, "b4wgnone"); err == nil {
		t.Errorf("asking for a link that does not exist must fail")
	}

	routeForgetTunnelPorts()
	t.Cleanup(routeForgetTunnelPorts)
	if port, tunnel := routeTunnelPortOf(fixed); port != 51831 || !tunnel {
		t.Fatalf("routeTunnelPortOf(%s) = %d, %v; want 51831, true", fixed, port, tunnel)
	}
	netnsRun(t, "ip", "link", "del", fixed)
	if port, tunnel := routeTunnelPortOf(fixed); port != 51831 || !tunnel {
		t.Errorf("a tunnel that went away must keep its last known port, so its guard and rules stay put while it is gone; got %d, %v", port, tunnel)
	}
	if routeTunnelPortMoved(routeState{mode: config.RoutingModeInterface, iface: fixed, tunnel: true, tunnelPort: 51831}) {
		t.Errorf("a tunnel that went away has not moved its port")
	}
}

func TestNetnsAWireGuardTunnelKeepsItsOwnPacketsOutOfASetThatCoversItsServer(t *testing.T) {
	for _, keenetic := range []bool{false, true} {
		name := "a router without per-WAN source rules"
		if keenetic {
			name = "KeeneticOS"
		}
		t.Run(name, func(t *testing.T) {
			netnsGatewayEngines(t, func(t *testing.T, engine string) {
				wgtRun(t, engine, keenetic)
			})
		})
	}
}

func wgtRun(t *testing.T, engine string, keenetic bool) {
	w := wgtRequire(t)
	wgtAddLink(t, wgtLink)

	server := gwStartNode(t)
	server.attach(t, wgtWAN, wgtWANPeer)
	netnsRun(t, "ip", "addr", "add", wgtRouterWAN+"/24", "dev", wgtWAN)
	netnsRun(t, "ip", "link", "set", wgtWAN, "up")
	server.run(t, "ip", "addr", "add", wgtServerWAN+"/24", "dev", wgtWANPeer)
	if out, err := run("nsenter", "-t", strconv.Itoa(server.pid), "-n", "ip", "link", "add", wgtServerLink, "type", "wireguard"); err != nil {
		t.Skipf("the server's namespace creates no wireguard link: %s", strings.TrimSpace(out))
	}

	routerKey, routerPub := w.key(t, "router")
	serverKey, serverPub := w.key(t, "server")
	server.run(t, w.path, "set", wgtServerLink, "private-key", serverKey, "listen-port", strconv.Itoa(wgtServerPort),
		"peer", routerPub, "allowed-ips", wgtRouterTun+"/32")
	server.run(t, "ip", "addr", "add", wgtServerTun+"/24", "dev", wgtServerLink)
	server.run(t, "ip", "link", "set", wgtServerLink, "up")
	netnsRun(t, w.path, "set", wgtLink, "private-key", routerKey,
		"peer", serverPub, "allowed-ips", "0.0.0.0/0", "endpoint", net.JoinHostPort(wgtServerWAN, strconv.Itoa(wgtServerPort)))
	netnsRun(t, "ip", "addr", "add", wgtRouterTun+"/24", "dev", wgtLink)
	netnsRun(t, "ip", "link", "set", wgtLink, "up")
	served := gwServe(t, server, "0.0.0.0:"+strconv.Itoa(wgtProbePort), func(c net.Conn, _ int32) {
		_, _ = c.Write([]byte("ok"))
	})

	if keenetic {
		netnsRun(t, "ip", "route", "replace", wgtServerWAN+"/32", "dev", wgtWAN, "table", wgtFromTable)
		t.Cleanup(func() { _, _ = run("ip", "route", "del", wgtServerWAN+"/32", "table", wgtFromTable) })
		netnsRun(t, "ip", "rule", "add", "priority", wgtFromPrio, "from", wgtRouterWAN, "lookup", wgtFromTable)
		t.Cleanup(func() {
			_, _ = run("ip", "rule", "del", "priority", wgtFromPrio, "from", wgtRouterWAN, "lookup", wgtFromTable)
		})
		stubDNSKernel(t, keeneticDNSKernel)
	} else {
		stubDNSKernel(t, unaffectedDNSKernel)
	}

	if err := wgtDial(wgtServerTun, 3); err != nil {
		t.Skipf("the tunnel carries nothing before b4 is involved (%v), so this namespace cannot run the test", err)
	}

	reader := routeTunnelListenPort
	t.Cleanup(func() {
		routeTunnelListenPort = reader
		routeForgetTunnelPorts()
	})
	routeTunnelListenPort = func(string, uint8, string) (uint16, error) {
		return 0, errors.New("unreadable in this step of the test")
	}
	routeForgetTunnelPorts()

	s := netnsGatewaySet(wgtSetID, wgtLink, "")
	s.Targets.IPs = []string{wgtServerWAN}
	s.Targets.IpsToMatch = []string{wgtServerWAN}
	cfg := netnsGatewayConfig(engine, s)
	netnsGatewayInstall(t, cfg)
	wgtRouterPort++
	netnsRun(t, w.path, "set", wgtLink, "listen-port", strconv.Itoa(wgtRouterPort))
	st := netnsGatewayState(t, wgtSetID)
	if !st.routerOut || !st.tunnel || st.tunnelPort != 0 {
		t.Fatalf("with the port unreadable the set into %s must route the router's own traffic and know it as a tunnel with no port, got routerOut=%v tunnel=%v port=%d", wgtLink, st.routerOut, st.tunnel, st.tunnelPort)
	}
	netnsAddProxyTargetIP(t, engine, st, wgtServerWAN)

	if keenetic {
		if router, main := kpolSetRules(t, st); router || !main {
			t.Fatalf("with the tunnel's port unknown on KeeneticOS b4 must leave out the rule at 1000 and keep the set's own rule (at 1000: %v, own: %v):\n%s", router, main, netnsRuleLines(t))
		}
		if err := wgtDial(wgtServerTun, 3); err != nil {
			netnsLogState(t, engine)
			t.Fatalf("with the rule at 1000 left out, KeeneticOS's rule 'from %s lookup %s' keeps the tunnel's own packets on the WAN, so the tunnel must pass: %v", wgtRouterWAN, wgtFromTable, err)
		}
		rule := routeRouterRuleArgs(routeFamily{name: "v4"}, "add", st.mark, st.table)
		netnsRun(t, rule...)
		if err := wgtDial(wgtServerTun, 1); err == nil {
			t.Fatalf("control: a rule at 1000 with no guard in the set's chain must send the tunnel's own packets into the tunnel, as the review measured, yet the tunnel still passed:\n%s", netnsRuleLines(t))
		}
		netnsRun(t, routeRouterRuleArgs(routeFamily{name: "v4"}, "del", st.mark, st.table)...)
		if router, _ := kpolSetRules(t, st); router {
			t.Fatalf("the control's rule at 1000 must be gone before b4 is asked to add its own:\n%s", netnsRuleLines(t))
		}
	} else if err := wgtDial(wgtServerTun, 1); err == nil {
		netnsLogState(t, engine)
		t.Fatalf("control: with no guard the set's mark on the tunnel's own packets to %s must send them into %s, so the tunnel must stop passing, yet it passed", wgtServerWAN, wgtLink)
	}

	m, published := newLockTestMonitor(t)
	published.Store(cfg)
	m.backend = engine
	m.snapshotRoutingIfaces(cfg)
	routeTunnelListenPort = reader
	if !routeTunnelPortsToRebuild() {
		t.Fatalf("with the port readable again the monitor must see the tunnel's port as moved from unknown")
	}
	if !m.reconcileRouting(false) {
		t.Fatalf("the monitor's pass must rebuild the set once the tunnel's port reads")
	}
	st = netnsGatewayState(t, wgtSetID)
	shown := strings.TrimSpace(netnsRun(t, w.path, "show", wgtLink, "listen-port"))
	if strconv.Itoa(int(st.tunnelPort)) != shown {
		t.Fatalf("the set must carry the tunnel's listen port %s, got %d", shown, st.tunnelPort)
	}
	if !wgtGuardListed(t, engine, st) {
		netnsLogState(t, engine)
		t.Fatalf("the set's chain %s has no rule returning UDP from source port %s", st.chainOut, shown)
	}
	if keenetic {
		if router, _ := kpolSetRules(t, st); !router {
			t.Fatalf("with the tunnel's port known on KeeneticOS the set gets its rule at 1000:\n%s", netnsRuleLines(t))
		}
	}
	if routeTunnelPortsToRebuild() {
		t.Errorf("after the rebuild the tunnel's port must no longer read as moved, or the monitor rebuilds on every pass")
	}

	if err := wgtDial(wgtServerTun, 3); err != nil {
		netnsLogState(t, engine)
		t.Fatalf("with the guard in place the tunnel's own packets, their connection already carrying the set's mark, must leave by the WAN again and the tunnel must pass: %v", err)
	}

	wgtRouterPort++
	netnsRun(t, w.path, "set", wgtLink, "listen-port", strconv.Itoa(wgtRouterPort))
	RoutingReinstallForInterface(cfg, wgtLink)
	st = netnsGatewayState(t, wgtSetID)
	if int(st.tunnelPort) != wgtRouterPort || !wgtGuardListed(t, engine, st) {
		netnsLogState(t, engine)
		t.Fatalf("a tunnel that comes back on another port must have its set rebuilt for the new port when the link watcher reinstalls it, got port %d, want %d", st.tunnelPort, wgtRouterPort)
	}
	if err := wgtDial(wgtServerTun, 3); err != nil {
		netnsLogState(t, engine)
		t.Fatalf("with the guard on the new port %d the tunnel must pass: %v", wgtRouterPort, err)
	}
	before := len(served.seen())
	if err := wgtDial(wgtServerWAN, 3); err != nil {
		netnsLogState(t, engine)
		t.Fatalf("the router's own connection to the set's address %s must still be answered: %v", wgtServerWAN, err)
	}
	if seen := served.seen()[before:]; len(seen) == 0 || !slices.Contains(seen, wgtRouterTun) {
		netnsLogState(t, engine)
		t.Errorf("the router's own connection to the set's address %s must still go through the tunnel, the guard covering only the tunnel's own packets; the server saw it from %v", wgtServerWAN, seen)
	}
}

func wgtDial(addr string, attempts int) error {
	var err error
	for i := 0; i < attempts; i++ {
		var c net.Conn
		c, err = net.DialTimeout("tcp4", net.JoinHostPort(addr, strconv.Itoa(wgtProbePort)), 2*time.Second)
		if err != nil {
			continue
		}
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 8)
		n, rerr := c.Read(buf)
		_ = c.Close()
		if string(buf[:n]) == "ok" {
			return nil
		}
		err = rerr
	}
	return err
}

func wgtGuardListed(t *testing.T, engine string, st routeState) bool {
	t.Helper()
	port := strconv.Itoa(int(st.tunnelPort))
	if engine == backendNFTables {
		out := netnsRun(t, "nft", "list", "chain", "inet", routeNftTable, st.chainOut)
		return strings.Contains(out, "udp sport "+port+" return")
	}
	out := netnsRun(t, engine, "-w", "-t", "mangle", "-S", st.chainOut)
	return strings.Contains(out, "-p udp -m udp --sport "+port+" -j RETURN")
}
