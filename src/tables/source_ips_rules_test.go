package tables

import (
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

type sourceIPRig struct {
	fw      *revertFirewall
	scripts []string
	be      routeBackend
	cfg     *config.Config
	set     *config.SetConfig
	st      routeState
}

func sourceIPRigFor(t *testing.T, engine, mode string, sources []string, ipv6 bool) *sourceIPRig {
	t.Helper()
	familyResetGlobals(t)
	gwIsolate(t)
	r := &sourceIPRig{fw: stubRevertFirewall(t)}
	stubBinaries(t, "ip", backendIPTables, backendIP6Tables, "ipset")
	prevSysctl, prevStdin, prevNft := writeSysctl, runStdin, runNftStdin
	t.Cleanup(func() { writeSysctl, runStdin, runNftStdin = prevSysctl, prevStdin, prevNft })
	writeSysctl = func(string, string) {}
	runStdin = func(stdin string, args ...string) error {
		r.scripts = append(r.scripts, strings.Join(args, " ")+"\n"+stdin)
		return nil
	}
	runNftStdin = func(script string) (string, error) {
		r.scripts = append(r.scripts, "nft -f -\n"+script)
		return "", nil
	}
	set := gwTestSet("vlans", "lo", "")
	set.Routing.Mode = mode
	set.Targets.IpsToMatch = []string{"198.51.100.7", "2001:db8:ff::7"}
	set.Targets.SourceIPs = sources
	if mode != config.RoutingModeInterface {
		set.Routing.EgressInterface = ""
		set.Routing.FWMark = 0
		set.Routing.Table = 0
		set.Routing.Upstream.Host = "127.0.0.1"
		set.Routing.Upstream.Port = 2001
	}
	r.cfg = familyTestConfig(true, ipv6)
	r.cfg.Sets = []*config.SetConfig{set}
	if err := r.cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	r.set = set
	r.st = gwResolvedState(r.cfg, set)
	r.be = &routeNftBackend{}
	if engine == backendIPTables {
		r.be = &routeIptBackend{}
	}
	return r
}

func (r *sourceIPRig) install() error {
	switch r.st.mode {
	case config.RoutingModeProxy:
		return routeEnsureProxyRule(r.be, r.cfg, r.set, r.st, nil)
	case config.RoutingModeBlock:
		return routeEnsureBlockRule(r.be, r.cfg, r.set, r.st, nil)
	}
	return routeEnsureRule(r.be, r.cfg, r.set, r.st, nil)
}

func (r *sourceIPRig) rules(cmd, table, chain string) []string {
	var out []string
	if r.be.name() == backendNFTables {
		for _, rule := range r.fw.nft[chain] {
			out = append(out, rule.text)
		}
		return out
	}
	for _, rule := range r.fw.ipt[cmd+"|"+table+"|"+chain] {
		out = append(out, strings.Join(rule, " "))
	}
	return out
}

func (r *sourceIPRig) guardedChains() []routeChainRef {
	var chains []routeChainRef
	for _, c := range routeStateChains(r.st) {
		if c.table != "nat" {
			chains = append(chains, c)
		}
	}
	return chains
}

func sourceIPSetNames(setID string) (string, string) {
	s := routeSanitizeSetID(setID)
	return "b4r_" + s + "_s4", "b4r_" + s + "_s6"
}

func sourceIPGuardText(engine, family, name string) string {
	if engine == backendNFTables {
		if name == "" {
			return "meta nfproto " + map[string]string{"ip": "ipv4", "ip6": "ipv6"}[family] + " return"
		}
		return family + " saddr != @" + name + " return"
	}
	if name == "" {
		return "-j RETURN"
	}
	return "-m set ! --match-set " + name + " src -j RETURN"
}

func countRulesWithText(rules []string, text string) int {
	n := 0
	for _, rule := range rules {
		if rule == text {
			n++
		}
	}
	return n
}

func TestASourceIPSetGuardsEachChainWithOneRulePerFamily(t *testing.T) {
	sources := []string{"10.10.0.0/24", "10.20.0.0/24", "2001:db8:10::/64"}
	for _, engine := range []string{backendNFTables, backendIPTables} {
		for _, mode := range []string{config.RoutingModeInterface, config.RoutingModeProxy, config.RoutingModeBlock} {
			t.Run(engine+"/"+mode, func(t *testing.T) {
				r := sourceIPRigFor(t, engine, mode, sources, true)
				if err := r.install(); err != nil {
					t.Fatalf("install: %v", err)
				}
				s4, s6 := sourceIPSetNames(r.set.Id)
				if len(r.guardedChains()) < 1 {
					t.Fatal("no guarded chain")
				}
				for _, c := range r.guardedChains() {
					v4 := r.rules(backendIPTables, c.table, c.chain)
					v6 := r.rules(backendIP6Tables, c.table, c.chain)
					if engine == backendNFTables {
						v6 = v4
					}
					if n := countRulesWithText(v4, sourceIPGuardText(engine, "ip", s4)); n != 1 {
						t.Errorf("%s holds %d IPv4 source guards, want one matching set %s:\n  %s", c.chain, n, s4, strings.Join(v4, "\n  "))
					}
					if n := countRulesWithText(v6, sourceIPGuardText(engine, "ip6", s6)); n != 1 {
						t.Errorf("%s holds %d IPv6 source guards, want one matching set %s:\n  %s", c.chain, n, s6, strings.Join(v6, "\n  "))
					}
					for _, rule := range append(slices.Clone(v4), v6...) {
						if strings.Contains(rule, "saddr 0.0.0.0/") || strings.Contains(rule, "saddr ::/") || strings.HasPrefix(rule, "-s ") {
							t.Errorf("%s still carries a per-prefix source return: %s", c.chain, rule)
						}
					}
				}
				loaded := strings.Join(r.scripts, "\n")
				for _, want := range []string{s4, "10.10.0.0/24", "10.20.0.0/24", s6, "2001:db8:10::/64"} {
					if !strings.Contains(loaded, want) {
						t.Errorf("the allowed prefixes were not loaded into the source sets (missing %q):\n%s", want, loaded)
					}
				}
			})
		}
	}
}

func TestASourceIPFamilyWithNoAllowedAddressReturnsUnconditionally(t *testing.T) {
	for _, engine := range []string{backendNFTables, backendIPTables} {
		t.Run(engine, func(t *testing.T) {
			r := sourceIPRigFor(t, engine, config.RoutingModeInterface, []string{"10.10.0.0/24"}, true)
			if err := r.install(); err != nil {
				t.Fatalf("install: %v", err)
			}
			s4, _ := sourceIPSetNames(r.set.Id)
			for _, chain := range []string{r.st.chainPre, r.st.chainOut} {
				v4 := r.rules(backendIPTables, "mangle", chain)
				v6 := r.rules(backendIP6Tables, "mangle", chain)
				if engine == backendNFTables {
					v6 = v4
				}
				if n := countRulesWithText(v4, sourceIPGuardText(engine, "ip", s4)); n != 1 {
					t.Errorf("%s holds %d IPv4 source guards, want one:\n  %s", chain, n, strings.Join(v4, "\n  "))
				}
				if n := countRulesWithText(v6, sourceIPGuardText(engine, "ip6", "")); n != 1 {
					t.Errorf("%s holds %d unconditional IPv6 returns, want one for a family with no allowed address:\n  %s", chain, n, strings.Join(v6, "\n  "))
				}
			}
		})
	}
}

func TestASourceIPSetInstallsItsIPv4RulesWhereIp6tablesIsMissing(t *testing.T) {
	for _, mode := range []string{config.RoutingModeInterface, config.RoutingModeProxy, config.RoutingModeBlock} {
		t.Run(mode, func(t *testing.T) {
			r := sourceIPRigFor(t, backendIPTables, mode, []string{"10.10.0.0/24", "2001:db8:10::/64"}, true)
			prev, had := hasBinaryCache.Load(backendIP6Tables)
			t.Cleanup(func() {
				if had {
					hasBinaryCache.Store(backendIP6Tables, prev)
				} else {
					hasBinaryCache.Delete(backendIP6Tables)
				}
			})
			hasBinaryCache.Store(backendIP6Tables, false)
			missing := func(args []string) bool { return len(args) > 0 && args[0] == backendIP6Tables }
			fakeRun := run
			run = func(args ...string) (string, error) {
				if missing(args) {
					return "", errDeleteRefused
				}
				return fakeRun(args...)
			}
			runLogged = func(op string, args ...string) bool {
				_, err := run(args...)
				return err == nil
			}
			if err := r.install(); err != nil {
				t.Fatalf("a set limited by source IPs failed to install on a router without ip6tables: %v", err)
			}
			s4, _ := sourceIPSetNames(r.set.Id)
			c := r.guardedChains()[0]
			if n := countRulesWithText(r.rules(backendIPTables, c.table, c.chain), sourceIPGuardText(backendIPTables, "ip", s4)); n != 1 {
				t.Errorf("%s holds %d IPv4 source guards, want one", c.chain, n)
			}
		})
	}
}

func TestTheRedirectDropStaysTheFirstRuleOfASourceIPSetsOutChain(t *testing.T) {
	for _, engine := range []string{backendNFTables, backendIPTables} {
		for _, sources := range [][]string{nil, {"192.168.10.0/24"}} {
			t.Run(engine+"/"+strings.Join(sources, ","), func(t *testing.T) {
				r := sourceIPRigFor(t, engine, config.RoutingModeInterface, sources, false)
				r.set.Routing.EgressInterface = "eth1"
				r.set.Routing.EgressGateway = "192.168.88.1"
				r.st = gwResolvedState(r.cfg, r.set)
				r.st.gwV4 = "192.168.88.1"
				r.st.gwPeersV4 = []string{"192.168.88.1"}
				if err := r.install(); err != nil {
					t.Fatalf("install: %v", err)
				}
				out := r.rules(backendIPTables, "mangle", r.st.chainOut)
				if len(out) == 0 || !strings.Contains(out[0], "redirect") {
					t.Fatalf("the ICMP redirect drop is not the first rule of %s:\n  %s", r.st.chainOut, strings.Join(out, "\n  "))
				}
			})
		}
	}
}

func TestAProxySetScopedOnlyBySourceIPsRoutesUDPByPortBehindItsGuard(t *testing.T) {
	for _, engine := range []string{backendNFTables, backendIPTables} {
		t.Run(engine, func(t *testing.T) {
			r := sourceIPRigFor(t, engine, config.RoutingModeProxy, []string{"192.168.10.0/24"}, false)
			r.set.Targets.IpsToMatch = nil
			r.set.Targets.IPs = nil
			r.set.Routing.Upstream.UDP = true
			r.set.UDP.DPortFilter = "50000-50100"
			if err := r.cfg.Validate(); err != nil {
				t.Fatalf("validate: %v", err)
			}
			r.st = gwResolvedState(r.cfg, r.set)
			if r.st.udpPorts == "" {
				t.Fatal("the set does not route UDP by port")
			}
			if err := r.install(); err != nil {
				t.Fatalf("a proxy set limited by source IPs refused to route UDP by port: %v", err)
			}
			s4, _ := sourceIPSetNames(r.set.Id)
			pre := r.rules(backendIPTables, "mangle", r.st.chainPre)
			guard, port := -1, -1
			for i, rule := range pre {
				if rule == sourceIPGuardText(engine, "ip", s4) {
					guard = i
				}
				if strings.Contains(rule, "50000") && port < 0 {
					port = i
				}
			}
			if guard < 0 || port < 0 || port < guard {
				t.Fatalf("want the UDP port rule after the source guard, got guard at %d and port rule at %d:\n  %s", guard, port, strings.Join(pre, "\n  "))
			}
		})
	}
}

func TestTheReplyClampOfASourceIPSetWithAnExcludedDeviceIsSkippedOnBothBackends(t *testing.T) {
	build := func() *config.Config {
		cfg := mssCfgWithDevices(config.Device{MAC: "AA:BB:CC:DD:EE:01", IP: "192.168.10.5"})
		set := mssClampSet("s1", 88, []string{"203.0.113.7"}, []string{"AA:BB:CC:DD:EE:01"})
		set.Targets.SourceIPs = []string{"192.168.10.0/24"}
		set.Targets.SourceDevicesExclude = true
		cfg.Sets = []*config.SetConfig{set}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("validate: %v", err)
		}
		return cfg
	}
	for _, spec := range mssSpecs(t, build(), backendIPTables) {
		if strings.Contains(spec, "--sport 443") {
			t.Errorf("iptables clamps the reply of a set with an excluded device: %s", spec)
		}
	}
	forward := 0
	for _, spec := range nftSpecs(t, build()) {
		if strings.Contains(spec, "tcp sport 443") {
			t.Errorf("nftables clamps the reply of a set with an excluded device, unlike iptables: %s", spec)
		}
		if strings.Contains(spec, "tcp dport 443") {
			forward++
		}
	}
	if forward == 0 {
		t.Fatal("nftables emitted no forward clamp at all")
	}
}

func TestBlankSourceIPEntriesDoNotRebuildARoutedSet(t *testing.T) {
	build := func(sources []string) routeState {
		cfg := familyTestConfig(true, true)
		set := gwTestSet("blank", "eth9", "")
		set.Targets.SourceIPs = sources
		cfg.Sets = []*config.SetConfig{set}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("validate: %v", err)
		}
		return buildRouteState(cfg, set)
	}
	if !routeStateSameConfig(build(nil), build([]string{"  "})) {
		t.Error("a blank source IP entry rebuilds a set it does not restrict")
	}
	if !routeStateSameConfig(build([]string{"192.0.2.0/24"}), build([]string{"192.0.2.0/24", " "})) {
		t.Error("a blank source IP entry next to a real one rebuilds the set")
	}
	if routeStateSameConfig(build([]string{"192.0.2.0/24"}), build([]string{"198.51.100.0/24"})) {
		t.Error("a changed source IP list skips the rebuild")
	}
}
