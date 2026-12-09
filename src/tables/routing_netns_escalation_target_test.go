package tables

import (
	"encoding/json"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/socks5"
	"github.com/daniellavrushin/b4/tproxy"
)

const (
	escTargetNsSourceID = "netns-esc-source"
	escTargetNsBackupID = "netns-esc-backup"
	escTargetNsUpstream = 31911
	escTargetNsSitePort = 443

	escTargetNsTun       = "b4et"
	escTargetNsTunPeer   = "b4etn"
	escTargetNsTunRouter = "10.201.24.1"
	escTargetNsTunNode   = "10.201.24.2"
)

const escTargetNsBackupJSON = `{
  "b4_version": "1.95.0",
  "name": "Inst-Auto-Proxy",
  "udp": {"mode": "reject", "filter_quic": "all"},
  "fragmentation": {"strategy": "none"},
  "faking": {"sni": false},
  "enabled": true,
  "routing": {"enabled": true, "mode": "proxy", "upstream": {"host": "127.0.0.1", "port": 31911}}
}`

func escTargetNsConfig(t *testing.T, engine, extra string) (*config.Config, *config.SetConfig) {
	t.Helper()
	cfg := netnsConfig(engine)

	source := config.NewSetConfig()
	source.Id = escTargetNsSourceID
	source.Name = "Insta"
	source.Enabled = true
	source.Targets.SNIDomains = []string{"instagram.com"}
	source.Escalate.To = escTargetNsBackupID

	backup := config.NewSetConfig()
	if err := json.Unmarshal([]byte(escTargetNsBackupJSON), &backup); err != nil {
		t.Fatalf("decode the backup set: %v", err)
	}
	if extra != "" {
		if err := json.Unmarshal([]byte(extra), &backup); err != nil {
			t.Fatalf("decode the backup set's extra fields: %v", err)
		}
	}
	backup.Id = escTargetNsBackupID

	cfg.Sets = []*config.SetConfig{&source, &backup}
	escTargetNsPrepare(t, cfg)
	return cfg, &backup
}

func escTargetNsPrepare(t *testing.T, cfg *config.Config) {
	t.Helper()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	cfg.LoadTargets()
}

func escTargetNsServeWhoami(t *testing.T, n *gwNode, tag, host string, port int) {
	t.Helper()
	var ln net.Listener
	if err := n.inside(func() (err error) {
		ln, err = net.Listen("tcp4", net.JoinHostPort(host, strconv.Itoa(port)))
		return err
	}); err != nil {
		t.Fatalf("tcp listen on %s:%d: %v", host, port, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(2 * time.Second))
				buf := make([]byte, 256)
				size, err := c.Read(buf)
				if err != nil {
					return
				}
				from, _, _ := net.SplitHostPort(c.RemoteAddr().String())
				_, _ = c.Write([]byte(tag + "from=" + from + " " + string(buf[:size])))
			}(conn)
		}
	}()
}

func escTargetNsUpstreamServer(t *testing.T) {
	t.Helper()
	upCfg := config.NewConfig()
	upCfg.System.Socks5.Enabled = true
	upCfg.System.Socks5.BindAddress = "127.0.0.1"
	upCfg.System.Socks5.Port = escTargetNsUpstream
	upstream := socks5.NewServer(&upCfg)
	if err := upstream.Start(); err != nil {
		t.Fatalf("SOCKS5 upstream: %v", err)
	}
	t.Cleanup(func() { _ = upstream.Stop() })
}

func escTargetNsEscalate(t *testing.T, cfg *config.Config, backup *config.SetConfig) {
	t.Helper()
	for _, done := range RoutingHandleDNSAwait(cfg, backup, []net.IP{net.ParseIP(quicNsMatched)}) {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the escalated address was not written into the backup set's routing within 5 s")
		}
	}
}

func netnsEscalationIntoAProxySetCase(t *testing.T, engine, extra string, targetless bool) {
	netnsRequire(t)
	netnsSetupLinks(t)
	netnsRequireEngine(t, engine)
	client, inet, _ := quicNsRig(t)
	cfg, backup := escTargetNsConfig(t, engine, extra)

	escTargetNsUpstreamServer(t)
	escTargetNsServeWhoami(t, inet, "", quicNsMatched, escTargetNsSitePort)
	udpPortsNsInstall(t, cfg)
	mgr := tproxy.NewManager(nil)
	mgr.SyncConfig(cfg)
	t.Cleanup(mgr.Stop)
	_, port := proxyMarkAndPort(cfg, backup)

	direct := "reply=from=" + quicNsClient + " "
	viaProxy := "reply=from=" + quicNsWANRouter + " "
	if got := quicNsTCP(client, quicNsMatched, escTargetNsSitePort, "before"); got != direct+"before" {
		t.Fatalf("before the escalation the site answered %q; it must be reached directly", got)
	}

	escTargetNsEscalate(t, cfg, backup)
	_, installed := routeRuleCache[escTargetNsBackupID]
	if got := quicNsTCP(client, quicNsMatched, escTargetNsSitePort, "escalated"); got != viaProxy+"escalated" {
		netnsLogState(t, engine)
		t.Errorf("after the site escalated to the proxy set, a new connection to it: %s, want it relayed by the set's SOCKS5 upstream (%q); backup rules installed: %t, listener: %+v",
			got, viaProxy+"escalated", installed, mgr.ListenerStatus(escTargetNsBackupID, port))
	}

	RoutingSyncConfig(cfg)
	mgr.SyncConfig(cfg)
	_, installed = routeRuleCache[escTargetNsBackupID]
	if got := quicNsTCP(client, quicNsMatched, escTargetNsSitePort, "resynced"); got != viaProxy+"resynced" {
		netnsLogState(t, engine)
		t.Errorf("after the next routing sync, a new connection to the escalated site: %s, want it still relayed by the set's SOCKS5 upstream (%q); backup rules installed: %t, listener: %+v",
			got, viaProxy+"resynced", installed, mgr.ListenerStatus(escTargetNsBackupID, port))
	}
	if !targetless {
		return
	}

	cfg.Sets[0].Escalate.To = ""
	escTargetNsPrepare(t, cfg)
	RoutingSyncConfig(cfg)
	mgr.SyncConfig(cfg)
	escTargetNsEscalate(t, cfg, backup)
	_, installed = routeRuleCache[escTargetNsBackupID]
	if got := quicNsTCP(client, quicNsMatched, escTargetNsSitePort, "unlinked"); got != direct+"unlinked" {
		netnsLogState(t, engine)
		t.Errorf("after the escalation link is removed, an address still written for the backup: %s, want the site reached directly (%q); backup rules installed: %t, listener: %+v",
			got, direct+"unlinked", installed, mgr.ListenerStatus(escTargetNsBackupID, port))
	}
}

func netnsEscalationIntoAProxySet(t *testing.T, engine string) {
	for _, c := range []struct {
		name, extra string
		targetless  bool
	}{
		{"as reported", "", true},
		{"with a DNS server", `{"dns": {"enabled": true, "doh_url": "https://common.dot.dns.yandex.net/dns-query"}}`, true},
		{"with a placeholder domain", `{"targets": {"sni_domains": ["example-dummy.invalid"]}}`, false},
	} {
		t.Run(c.name, func(t *testing.T) { netnsEscalationIntoAProxySetCase(t, engine, c.extra, c.targetless) })
	}
}

func TestNetnsEscalationIntoAProxySet(t *testing.T) {
	netnsEscalationIntoAProxySet(t, backendIPTables)
}

func TestNetnsEscalationIntoAProxySetNft(t *testing.T) {
	netnsEscalationIntoAProxySet(t, backendNFTables)
}

func TestNetnsEscalationIntoAProxySetLegacy(t *testing.T) {
	netnsEscalationIntoAProxySet(t, backendIPTablesLegacy)
}

func escTargetNsTunnelNode(t *testing.T) *gwNode {
	t.Helper()
	tun := gwStartNode(t)
	tun.attach(t, escTargetNsTun, escTargetNsTunPeer)
	netnsRun(t, "ip", "addr", "add", escTargetNsTunRouter+"/24", "dev", escTargetNsTun)
	netnsRun(t, "ip", "link", "set", escTargetNsTun, "up")
	tun.run(t, "ip", "addr", "add", escTargetNsTunNode+"/24", "dev", escTargetNsTunPeer)
	tun.run(t, "ip", "addr", "add", quicNsMatched+"/32", "dev", "lo")
	tun.run(t, "ip", "route", "add", "default", "via", escTargetNsTunRouter)
	for _, iface := range []string{"all", "default", escTargetNsTun} {
		gwKeepSysctl(t, "net/ipv4/conf/"+iface+"/rp_filter", "0")
	}
	return tun
}

func netnsEscalationIntoAnInterfaceSet(t *testing.T, engine string) {
	netnsRequire(t)
	netnsSetupLinks(t)
	netnsRequireEngine(t, engine)
	client, inet, _ := quicNsRig(t)
	tun := escTargetNsTunnelNode(t)
	cfg, backup := escTargetNsConfig(t, engine, `{"routing": {"mode": "interface", "egress_interface": "`+escTargetNsTun+`"}}`)

	escTargetNsServeWhoami(t, inet, "", quicNsMatched, escTargetNsSitePort)
	escTargetNsServeWhoami(t, tun, "tunnel ", quicNsMatched, escTargetNsSitePort)
	udpPortsNsInstall(t, cfg)

	direct := "reply=from=" + quicNsClient + " "
	viaTunnel := "reply=tunnel from=" + escTargetNsTunRouter + " "
	expect := func(msg, want, why string) {
		t.Helper()
		_, installed := routeRuleCache[escTargetNsBackupID]
		if got := quicNsTCP(client, quicNsMatched, escTargetNsSitePort, msg); got != want+msg {
			netnsLogState(t, engine)
			t.Errorf("%s, a new connection to the escalated site: %s, want %q; backup rules installed: %t", why, got, want+msg, installed)
		}
	}

	expect("before", direct, "before the escalation")
	escTargetNsEscalate(t, cfg, backup)
	expect("escalated", viaTunnel, "after the site escalated to the interface set")
	RoutingSyncConfig(cfg)
	expect("resynced", viaTunnel, "after the next routing sync")

	cfg.Sets[0].Escalate.To = ""
	escTargetNsPrepare(t, cfg)
	RoutingSyncConfig(cfg)
	escTargetNsEscalate(t, cfg, backup)
	expect("unlinked", direct, "after the escalation link is removed")
}

func TestNetnsEscalationIntoAnInterfaceSet(t *testing.T) {
	netnsEscalationIntoAnInterfaceSet(t, backendIPTables)
}

func TestNetnsEscalationIntoAnInterfaceSetNft(t *testing.T) {
	netnsEscalationIntoAnInterfaceSet(t, backendNFTables)
}

func TestNetnsEscalationIntoAnInterfaceSetLegacy(t *testing.T) {
	netnsEscalationIntoAnInterfaceSet(t, backendIPTablesLegacy)
}
