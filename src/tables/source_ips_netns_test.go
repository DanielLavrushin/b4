package tables

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

func TestNetnsSourceIPGuardsSelectOriginalClients(t *testing.T) {
	netnsRequire(t)
	netnsRun(t, "ip", "link", "set", "lo", "up")
	for _, key := range []string{"net.ipv6.conf.all.disable_ipv6=0", "net.ipv6.conf.lo.disable_ipv6=0"} {
		netnsRun(t, "sysctl", "-w", key)
	}
	clients := []string{"192.0.2.1", "198.51.100.1", "2001:db8::1", "2001:db9::1"}
	for _, client := range clients {
		bits := "/32"
		if strings.Contains(client, ":") {
			bits = "/128"
		}
		netnsRun(t, "ip", "addr", "add", client+bits, "dev", "lo", "nodad")
		t.Cleanup(func() { _, _ = run("ip", "addr", "del", client+bits, "dev", "lo") })
	}
	for _, backend := range []routeBackend{&routeNftBackend{}, &routeIptBackend{}, &routeIptBackend{legacy: true}} {
		t.Run(backend.name(), func(t *testing.T) {
			if backend.name() == backendNFTables && !hasBinary("nft") {
				t.Skip("nft is not installed")
			}
			if backend.name() == backendIPTablesLegacy {
				setDSCPLegacyLock(t)
			}
			for _, deviceMode := range []string{"none", "include", "exclude", "ipv4-only", "several-prefixes"} {
				t.Run(deviceMode, func(t *testing.T) { sourceIPDatagrams(t, backend, clients, deviceMode) })
			}
		})
	}
}

func sourceIPDatagrams(t *testing.T, backend routeBackend, clients []string, deviceMode string) {
	t.Helper()
	cfg, set := sourceRuleConfig(t)
	switch deviceMode {
	case "ipv4-only":
		set.Targets.SourceIPs = set.Targets.SourceIPs[:1]
	case "several-prefixes":
		set.Targets.SourceIPs = []string{"203.0.113.0/24", "192.0.2.0/24", "2001:db8:1::/64", "2001:db8::/64"}
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { routeDropSourceIPSets(backend, set.Id) })
	if deviceMode == "include" || deviceMode == "exclude" {
		set.Targets.SourceDevices = []string{"02:00:00:00:00:01"}
		set.Targets.SourceDevicesExclude = deviceMode == "exclude"
		cfg.Queue.Devices.Devices = []config.Device{{MAC: set.Targets.SourceDevices[0], IP: clients[0], IsManual: true}}
	}
	gate := routeSetDeviceGate(cfg, set)
	const chain = "B4_SOURCE_IP_TEST"
	nft := backend.name() == backendNFTables
	if nft {
		netnsDropNftTable(t, routeNftTable)
		netnsRun(t, "nft", "add", "table", "inet", routeNftTable)
		netnsRun(t, "nft", "add", "chain", "inet", routeNftTable, "source_output", "{", "type", "filter", "hook", "output", "priority", "-140", ";", "policy", "accept", ";", "}")
		netnsRun(t, "nft", "add", "chain", "inet", routeNftTable, chain)
		nftEmitGatedJump("source_output", chain, false, gate)
	} else {
		for _, v6 := range []bool{false, true} {
			cmd := iptCmdFor(v6, isLegacyIptBackend(backend))
			if out, err := run(cmd, "-w", "-t", "mangle", "-N", chain); err != nil {
				if v6 {
					cfg.Queue.IPv6Enabled = false
					t.Logf("%s unavailable in this kernel, testing IPv4 only: %v: %s", cmd, err, out)
					break
				}
				t.Skipf("%s unavailable in this kernel: %v: %s", cmd, err, out)
			}
			t.Cleanup(func() {
				iptDeleteJumpsTo(cmd, "mangle", "OUTPUT", chain)
				_, _ = run(cmd, "-w", "-t", "mangle", "-F", chain)
				_, _ = run(cmd, "-w", "-t", "mangle", "-X", chain)
			})
			iptEmitGatedJump(cmd, "mangle", "OUTPUT", chain, false, gate)
		}
	}
	if err := routePrepareSourceIPs(backend, cfg, set); err != nil {
		t.Fatal(err)
	}
	if err := routeSourceIPGuard(backend, cfg, set, chain, "mangle"); err != nil {
		t.Fatal(err)
	}
	routeAddBlacklistGate(backend, "mangle", chain, true, true, gate)
	drops := 0
	for _, family := range []struct {
		network, target string
		offset          int
	}{{"udp4", "127.0.0.1", 0}, {"udp6", "::1", 2}} {
		if family.offset == 2 && !cfg.Queue.IPv6Enabled {
			t.Run("ipv6", func(t *testing.T) { t.Skip("the kernel has no IPv6 legacy netfilter table") })
			continue
		}
		server, err := net.ListenUDP(family.network, &net.UDPAddr{IP: net.ParseIP(family.target)})
		if err != nil {
			t.Fatal(err)
		}
		defer server.Close()
		port := strconv.Itoa(server.LocalAddr().(*net.UDPAddr).Port)
		if nft {
			netnsRun(t, "nft", "add", "rule", "inet", routeNftTable, chain, "udp", "dport", port, "counter", "drop")
		} else {
			netnsRun(t, iptCmdFor(family.offset == 2, isLegacyIptBackend(backend)), "-w", "-t", "mangle", "-A", chain, "-p", "udp", "--dport", port, "-j", "DROP")
		}
		for i := family.offset; i < family.offset+2; i++ {
			wantDrop := i%2 == 0
			if deviceMode == "ipv4-only" && i >= 2 {
				wantDrop = false
			}
			if deviceMode == "include" {
				wantDrop = i == 0
			}
			if deviceMode == "exclude" && i == 0 {
				wantDrop = false
			}
			client, err := net.DialUDP(family.network, &net.UDPAddr{IP: net.ParseIP(clients[i])}, server.LocalAddr().(*net.UDPAddr))
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.Write([]byte("source-filter"))
			client.Close()
			if err != nil && !wantDrop {
				t.Fatal(err)
			}
			server.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
			_, _, err = server.ReadFromUDP(make([]byte, 64))
			if (err != nil) != wantDrop {
				t.Fatalf("%s %s: receive error %v, want dropped %v", backend.name(), clients[i], err, wantDrop)
			}
			if wantDrop {
				drops++
			}
		}
	}
	if drops == 0 && (cfg.Queue.IPv6Enabled || deviceMode != "exclude") {
		t.Fatal("test sent no packet through the selected-source rule")
	}
	if nft {
		out := netnsRun(t, "nft", "list", "chain", "inet", routeNftTable, chain)
		if !strings.Contains(out, "counter packets 1 ") {
			t.Fatalf("no source-selected packet counted:\n%s", out)
		}
		table, err := routeNftListRouteTable()
		if err != nil {
			t.Fatal(err)
		}
		st := routeState{setID: set.Id, mode: config.RoutingModeBlock, chainPre: chain, set: set}
		if !routeNftSourceGuardsPresent(cfg, st, func() map[string]map[string]bool { return routeNftChainRules(table) }) {
			t.Fatalf("monitor does not recognize emitted source guards:\n%s", table)
		}
	} else {
		for _, v6 := range []bool{false, true} {
			if v6 && !cfg.Queue.IPv6Enabled {
				continue
			}
			out := netnsRun(t, iptCmdFor(v6, isLegacyIptBackend(backend)), "-w", "-t", "mangle", "-L", chain, "-n", "-v", "-x")
			st := routeState{setID: set.Id, mode: config.RoutingModeBlock, chainPre: chain, set: set}
			if !routeIptSourceGuardsPresent(cfg, st, "filter", v6, parseIptDump(out)) {
				t.Fatalf("monitor does not recognize %s source guards:\n%s", fmt.Sprint(v6), out)
			}
		}
	}
}
