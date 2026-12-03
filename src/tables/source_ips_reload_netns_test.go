package tables

import (
	"net"
	"strconv"
	"testing"
	"time"
)

func TestNetnsANarrowedSourceIPListLetsTheRemovedClientPass(t *testing.T) {
	netnsRequire(t)
	netnsRun(t, "ip", "link", "set", "lo", "up")
	clients := []string{"192.0.2.1", "192.0.2.129"}
	for _, client := range clients {
		netnsRun(t, "ip", "addr", "add", client+"/32", "dev", "lo")
		t.Cleanup(func() { _, _ = run("ip", "addr", "del", client+"/32", "dev", "lo") })
	}
	for _, backend := range []routeBackend{&routeNftBackend{}, &routeIptBackend{}, &routeIptBackend{legacy: true}} {
		t.Run(backend.name(), func(t *testing.T) {
			if backend.name() == backendNFTables && !hasBinary("nft") {
				t.Skip("nft is not installed")
			}
			if backend.name() == backendIPTablesLegacy {
				setDSCPLegacyLock(t)
			}
			sourceIPReloads(t, backend, clients)
		})
	}
}

func sourceIPReloads(t *testing.T, backend routeBackend, clients []string) {
	t.Helper()
	cfg, set := sourceRuleConfig(t)
	cfg.Queue.IPv6Enabled = false
	set.Targets.SourceIPs = []string{"192.0.2.0/25", "192.0.2.128/25"}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	port := strconv.Itoa(server.LocalAddr().(*net.UDPAddr).Port)

	const chain = "B4_SOURCE_IP_RELOAD"
	t.Cleanup(func() { routeDropSourceIPSets(backend, set.Id) })
	flush := []string{"nft", "flush", "chain", "inet", routeNftTable, chain}
	if backend.name() == backendNFTables {
		netnsDropNftTable(t, routeNftTable)
		netnsRun(t, "nft", "add", "table", "inet", routeNftTable)
		netnsRun(t, "nft", "add", "chain", "inet", routeNftTable, "source_output", "{", "type", "filter", "hook", "output", "priority", "-140", ";", "policy", "accept", ";", "}")
		netnsRun(t, "nft", "add", "chain", "inet", routeNftTable, chain)
		netnsRun(t, "nft", "add", "rule", "inet", routeNftTable, "source_output", "jump", chain)
	} else {
		cmd := iptCmdFor(false, isLegacyIptBackend(backend))
		if out, err := run(cmd, "-w", "-t", "mangle", "-N", chain); err != nil {
			t.Skipf("%s unavailable in this kernel: %v: %s", cmd, err, out)
		}
		t.Cleanup(func() {
			iptDeleteJumpsTo(cmd, "mangle", "OUTPUT", chain)
			_, _ = run(cmd, "-w", "-t", "mangle", "-F", chain)
			_, _ = run(cmd, "-w", "-t", "mangle", "-X", chain)
		})
		netnsRun(t, cmd, "-w", "-t", "mangle", "-A", "OUTPUT", "-j", chain)
		flush = []string{cmd, "-w", "-t", "mangle", "-F", chain}
	}

	load := func(step string) {
		if err := cfg.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := routePrepareSourceIPs(backend, cfg, set); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
	}
	load("first load")
	if err := routeSourceIPGuard(backend, cfg, set, chain, "mangle"); err != nil {
		t.Fatal(err)
	}
	if backend.name() == backendNFTables {
		netnsRun(t, "nft", "add", "rule", "inet", routeNftTable, chain, "udp", "dport", port, "drop")
	} else {
		netnsRun(t, iptCmdFor(false, isLegacyIptBackend(backend)), "-w", "-t", "mangle", "-A", chain, "-p", "udp", "--dport", port, "-j", "DROP")
	}

	delivered := func(client string) bool {
		conn, err := net.DialUDP("udp4", &net.UDPAddr{IP: net.ParseIP(client)}, server.LocalAddr().(*net.UDPAddr))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = conn.Write([]byte("source-reload"))
		conn.Close()
		_ = server.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		_, _, err = server.ReadFromUDP(make([]byte, 64))
		return err == nil
	}
	expect := func(step string, passes map[string]bool) {
		t.Helper()
		for _, client := range clients {
			if got := delivered(client); got != passes[client] {
				t.Errorf("%s: a datagram from %s passed the guard %v, want %v", step, client, got, passes[client])
			}
		}
	}

	expect("first load", map[string]bool{clients[0]: false, clients[1]: false})
	load("unchanged reload")
	expect("unchanged reload", map[string]bool{clients[0]: false, clients[1]: false})
	set.Targets.SourceIPs = []string{"192.0.2.0/25"}
	load("narrowed list")
	expect("narrowed list", map[string]bool{clients[0]: false, clients[1]: true})

	netnsRun(t, flush...)
	routeDropSourceIPSets(backend, set.Id)
	s4, _ := routeBuildSourceSetNames(set.Id)
	if backend.hasIPSet(s4) {
		t.Errorf("%s survived the drop once no rule used it", s4)
	}
}
