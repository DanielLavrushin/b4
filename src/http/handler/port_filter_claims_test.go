package handler

import (
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/discovery"
	"github.com/daniellavrushin/b4/geodat"
	"github.com/daniellavrushin/b4/sni"
)

func claimSet(id string, mutate func(*config.SetConfig), domains ...string) *config.SetConfig {
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = id, id, true
	set.Targets.SNIDomains = domains
	set.Targets.DomainsToMatch = domains
	if mutate != nil {
		mutate(&set)
	}
	return &set
}

func onTCP(ports string) func(*config.SetConfig) {
	return func(set *config.SetConfig) { set.TCP.DPortFilter = ports }
}

func claimsAPI(t *testing.T, sets ...*config.SetConfig) (*API, *http.ServeMux) {
	t.Helper()
	cfg := config.NewConfig()
	cfg.ConfigPath = filepath.Join(t.TempDir(), "b4.json")
	cfg.Sets = sets
	api := &API{cfgPtr: testCfgPtr(&cfg), geodataManager: geodat.NewGeodataManager("", "")}
	api.mux = http.NewServeMux()
	api.RegisterSetsApi()
	api.RegisterDiscoveryApi()
	api.RegisterConvertApi()
	return api, api.mux
}

func holdersOf(api *API, domain string) []string {
	var names []string
	for _, set := range api.getCfg().Sets {
		if domainInList(set.Targets.SNIDomains, domain) {
			names = append(names, set.Name)
		}
	}
	return names
}

func takerOf(api *API, domain string, port uint16) string {
	_, set := sni.NewSuffixSet(api.getCfg().Sets).MatchSNIOnPort(domain, "", 0x0304, 4, sni.TakesTCPPort(port))
	if set == nil {
		return ""
	}
	return set.Name
}

func TestAddDomainLeavesNoPortOfASiteWithoutItsSet(t *testing.T) {
	const site = "example.com"
	plain := func(id string) *config.SetConfig { return claimSet(id, nil, site) }
	with := func(edits ...func(*config.SetConfig)) func(*config.SetConfig) {
		return func(set *config.SetConfig) {
			for _, edit := range edits {
				edit(set)
			}
		}
	}
	captures80 := func(set *config.SetConfig) { set.TCP.HTTPMethodEOL = true }
	off := func(set *config.SetConfig) { set.Enabled = false }
	routed := func(set *config.SetConfig) {
		set.Routing.Enabled, set.Routing.Mode, set.Routing.EgressInterface = true, config.RoutingModeInterface, "wg0"
	}
	oneDevice := func(set *config.SetConfig) { set.Targets.SourceDevices = []string{"AA:BB:CC:DD:EE:FF"} }
	listsOnly := func(domains ...string) func(*config.SetConfig) {
		return func(set *config.SetConfig) { set.Targets.SNIDomains, set.Targets.DomainsToMatch = nil, domains }
	}

	for _, c := range []struct {
		name    string
		sets    []*config.SetConfig
		holders []string
		on443   string
		on80    string
	}{
		{"no port filter takes the domain from a set above and one below",
			[]*config.SetConfig{claimSet("above", captures80, site), claimSet("target", nil), plain("below")},
			[]string{"target"}, "target", "target"},
		{"a set below keeps the ports the filter leaves out",
			[]*config.SetConfig{claimSet("target", onTCP("443")), claimSet("below", captures80, site)},
			[]string{"target", "below"}, "target", "below"},
		{"a set above keeps the domain when it handles another captured port",
			[]*config.SetConfig{claimSet("above", captures80, site), claimSet("target", onTCP("443"))},
			[]string{"above", "target"}, "above", "above"},
		{"a set above gives the domain up when the filter covers its ports",
			[]*config.SetConfig{claimSet("above", onTCP("80"), site), plain("wide"), claimSet("target", onTCP("80,443"))},
			[]string{"target"}, "target", "target"},
		{"a wide set between them would take the domain over",
			[]*config.SetConfig{claimSet("above", onTCP("443"), site), claimSet("wide", captures80, site), claimSet("target", onTCP("443"))},
			[]string{"above", "wide", "target"}, "above", "wide"},
		{"a wide set above both already handles the domain",
			[]*config.SetConfig{claimSet("wide", captures80, site), claimSet("above", onTCP("443"), site), claimSet("target", onTCP("443"))},
			[]string{"wide", "above", "target"}, "wide", "wide"},
		{"a routing set between them would take the domain over",
			[]*config.SetConfig{claimSet("above", onTCP("443"), site), claimSet("routing", with(onTCP("443"), routed), site), claimSet("target", onTCP("443"))},
			[]string{"above", "routing", "target"}, "above", ""},
		{"a category between them would take the domain over",
			[]*config.SetConfig{claimSet("above", onTCP("443"), site), claimSet("category", with(onTCP("443"), listsOnly(site))), claimSet("target", onTCP("443"))},
			[]string{"above", "target"}, "above", ""},
		{"a pattern of a category between them would take the domain over",
			[]*config.SetConfig{claimSet("above", onTCP("443"), site), claimSet("category", with(onTCP("443"), listsOnly(`regexp:^example\.com$`))), claimSet("target", onTCP("443"))},
			[]string{"above", "target"}, "above", ""},
		{"a pattern of a category for other names holds nothing back",
			[]*config.SetConfig{claimSet("category", with(onTCP("443"), listsOnly(`regexp:^video\.example\.net$`))), claimSet("above", onTCP("443"), site), claimSet("target", onTCP("443"))},
			[]string{"target"}, "target", ""},
		{"a set with IP priority between them would keep its addresses",
			[]*config.SetConfig{claimSet("above", onTCP("443"), site), claimSet("addresses", with(onTCP("443"), func(set *config.SetConfig) {
				set.Targets.IPs, set.Targets.IpsToMatch, set.Targets.IPPriority = []string{"203.0.113.0/24"}, []string{"203.0.113.0/24"}, true
			})), claimSet("target", onTCP("443"))},
			[]string{"above", "target"}, "above", ""},
		{"a regexp between them would take a subdomain over",
			[]*config.SetConfig{claimSet("above", onTCP("443"), site), claimSet("pattern", onTCP("443"), `regexp:^cdn\.example\.com$`), claimSet("target", onTCP("443"))},
			[]string{"above", "target"}, "above", ""},
		{"a set above keeps the domain for a TLS version the target leaves out",
			[]*config.SetConfig{claimSet("above", onTCP("443"), site), claimSet("target", with(onTCP("443"), func(set *config.SetConfig) { set.Targets.TLSVersion = "1.3" }))},
			[]string{"above", "target"}, "above", ""},
		{"a set limited to a device neither gives the domain up nor holds it back",
			[]*config.SetConfig{claimSet("device", oneDevice, site), claimSet("above", onTCP("443"), site), claimSet("target", onTCP("443"))},
			[]string{"device", "target"}, "target", ""},
		{"a turned-off set above holds nothing back",
			[]*config.SetConfig{claimSet("off", with(off, routed), site), claimSet("above", onTCP("443"), site), claimSet("target", onTCP("443"))},
			[]string{"off", "target"}, "target", ""},
		{"a UDP filter counts too",
			[]*config.SetConfig{plain("above"), claimSet("target", func(set *config.SetConfig) { set.UDP.DPortFilter = "3478" })},
			[]string{"above", "target"}, "above", "above"},
		{"a routing set above handles every port, not only the captured ones",
			[]*config.SetConfig{claimSet("above", routed, site), claimSet("target", onTCP("443"))},
			[]string{"above", "target"}, "above", "above"},
		{"a set limited to a device takes nothing from the other clients",
			[]*config.SetConfig{plain("above"), claimSet("target", with(onTCP("443"), oneDevice))},
			[]string{"above", "target"}, "above", "above"},
		{"a block set limited to an interface takes nothing from the other networks",
			[]*config.SetConfig{plain("above"), claimSet("target", with(onTCP("443"), func(set *config.SetConfig) {
				set.Routing.Enabled, set.Routing.Mode, set.Routing.SourceInterfaces = true, config.RoutingModeBlock, []string{"br1"}
			}))},
			[]string{"above", "target"}, "above", "above"},
		{"a proxy set limited to an interface takes nothing from the other networks",
			[]*config.SetConfig{plain("above"), claimSet("target", with(onTCP("443"), func(set *config.SetConfig) {
				set.Routing.Enabled, set.Routing.Mode, set.Routing.SourceInterfaces = true, config.RoutingModeProxy, []string{"br1"}
				set.Routing.Upstream.Host, set.Routing.Upstream.Port = "127.0.0.1", 1080
			}))},
			[]string{"above", "target"}, "above", "above"},
		{"a turned-off set takes nothing",
			[]*config.SetConfig{plain("above"), claimSet("target", with(onTCP("443"), off))},
			[]string{"above", "target"}, "above", "above"},
	} {
		t.Run(c.name, func(t *testing.T) {
			api, mux := claimsAPI(t, c.sets...)
			before := holdersOf(api, site)
			rec := postDiscovery(t, mux, "/api/sets/target/add-domain", map[string]any{"domain": site})
			if rec.Code != http.StatusOK {
				t.Fatalf("add-domain: %d (%s)", rec.Code, rec.Body.String())
			}
			holders := holdersOf(api, site)
			if !reflect.DeepEqual(holders, c.holders) {
				t.Errorf("the domain is in %v, want %v", holders, c.holders)
			}
			if moved := movedOf(t, rec); len(moved) != len(before)+1-len(c.holders) {
				t.Errorf("the reply must say what moved: %+v, the domain was in %v and is in %v", moved, before, holders)
			}
			if on443, on80 := takerOf(api, site, 443), takerOf(api, site, 80); on443 != c.on443 || on80 != c.on80 {
				t.Errorf("TCP 443 goes to %q and 80 to %q, want %q and %q", on443, on80, c.on443, c.on80)
			}
		})
	}
}

func TestDiscoveryResultWithAPortFilterLeavesTheOtherSetsTheirDomains(t *testing.T) {
	api, mux := claimsAPI(t, claimSet("old", nil, "example.com", "cdn.example.com"))
	created := claimSet("found", onTCP("443"), "example.com")
	rec := postDiscovery(t, mux, "/api/discovery/add", DiscoveredSetRequest{Set: mustJSON(t, created), Hosts: []string{"cdn.example.com"}})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("add: %d (%s)", rec.Code, rec.Body.String())
	}
	for _, domain := range []string{"example.com", "cdn.example.com"} {
		if holders := holdersOf(api, domain); !reflect.DeepEqual(holders, []string{"found", "old"}) {
			t.Errorf("a new set with a port filter leaves %s where it was: %v", domain, holders)
		}
		if on443, on80 := takerOf(api, domain, 443), takerOf(api, domain, 80); on443 != "found" || on80 != "old" {
			t.Errorf("%s: TCP 443 goes to %q and 80 to %q", domain, on443, on80)
		}
	}

	api, mux = claimsAPI(t, claimSet("target", onTCP("443"), "example.org"), claimSet("old", nil, "example.com", "cdn.example.com"))
	rec = postDiscovery(t, mux, "/api/discovery/replace", DiscoveryReplaceRequest{
		SetId: "target", Set: discoveredStrategy(), StrategyOnly: true, Domains: []string{"example.com"}, Hosts: []string{"cdn.example.com"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("replace: %d (%s)", rec.Code, rec.Body.String())
	}
	for _, domain := range []string{"example.com", "cdn.example.com"} {
		if holders := holdersOf(api, domain); !reflect.DeepEqual(holders, []string{"target", "old"}) {
			t.Errorf("a replaced strategy with a port filter leaves %s where it was: %v", domain, holders)
		}
	}
	if moved := movedOf(t, rec); len(moved) != 0 {
		t.Errorf("nothing moved, got %+v", moved)
	}
}

func TestImportWithAPortFilterLeavesTheOtherSetsTheirDomains(t *testing.T) {
	const line = "--filter-tcp=443 --hostlist-domains=youtube.com --dpi-desync=fake --new --hostlist-domains=vk.com --dpi-desync=fake"
	api, mux := claimsAPI(t, claimSet("old", nil, "youtube.com", "vk.com"))
	rec := postDiscovery(t, mux, "/api/convert/apply", map[string]any{"text": line})
	if rec.Code != http.StatusCreated {
		t.Fatalf("apply: %d (%s)", rec.Code, rec.Body.String())
	}
	var applied ConvertApplyResult
	decodeInto(t, rec, &applied)
	if len(applied.MovedFrom) != 1 || applied.MovedFrom[0].Domain != "vk.com" {
		t.Errorf("only the domain of the set without a port filter moves: %+v", applied.MovedFrom)
	}
	if holders := holdersOf(api, "youtube.com"); len(holders) != 2 || holders[1] != "old" || takerOf(api, "youtube.com", 443) != holders[0] || takerOf(api, "youtube.com", 80) != "old" {
		t.Errorf("the imported set takes youtube.com on 443 alone, holders %v", holders)
	}
}

func TestMCPImportWithAPortFilterAnnouncesNoMove(t *testing.T) {
	t.Cleanup(mcpResetHistory)
	srv, api := newMCPTestServerAPI(t, writableCfg(t))
	session, ctx := connectMCP(t, srv)
	text := "--filter-tcp=443 " + importZapretLine

	preview := decodeImport(t, callImport(t, session, ctx, map[string]any{"text": text}))
	applied := decodeImport(t, callImport(t, session, ctx, map[string]any{"text": text, "apply": "true"}))
	if len(preview.WouldMoveFrom) != 0 || len(applied.MovedFrom) != 0 || strings.Contains(applied.Note, "moved_from") {
		t.Errorf("preview %+v, applied %+v, note %q", preview.WouldMoveFrom, applied.MovedFrom, applied.Note)
	}
	if holders := holdersOf(api, "youtube.com"); len(holders) != 2 || holders[1] != "video" {
		t.Errorf("video must keep youtube.com for its other ports: %v", holders)
	}
}

func TestMCPEditTargetsSaysWhichSetsKeptADomain(t *testing.T) {
	cfg := geoTestCfg(t)
	cfg.System.WebServer.MCP.AllowWrites = true
	cfg.Sets[0].TCP.DPortFilter = "443"
	cfg.Sets[1].Enabled = true
	cfg.Sets[1].Targets.SNIDomains = []string{"example.org"}
	srv, api := newMCPTestServerAPI(t, cfg)
	session, ctx := connectMCP(t, srv)

	out := decodeEditTargets(t, callEditTargets(t, session, ctx, map[string]any{"set": "video", "kind": "sni_domains", "add": "example.org, example.net"}))
	if len(out.MovedFrom) != 0 || strings.Contains(out.Note, "took") {
		t.Errorf("nothing moves into a set with a port filter from one below it: %+v %q", out.MovedFrom, out.Note)
	}
	if !strings.Contains(out.Note, `b4 left example.org in "disabled-set" too:`) || strings.Contains(out.Note, "example.net in") || strings.Contains(out.Note, `in "video"`) {
		t.Errorf("the note must say which other set still lists the domain: %q", out.Note)
	}
	if holders := holdersOf(api, "example.org"); !reflect.DeepEqual(holders, []string{"video", "disabled-set"}) {
		t.Errorf("holders = %v", holders)
	}

	out = decodeEditTargets(t, callEditTargets(t, session, ctx, map[string]any{"set": "video", "kind": "sni_domains", "remove": "example.org"}))
	if strings.Contains(out.Note, "b4 left") {
		t.Errorf("a removal says nothing about the other sets: %q", out.Note)
	}
}

func TestMCPDiscoveryApplyWithAPortFilterLeavesTheOtherSetsTheirDomains(t *testing.T) {
	cfg := probeCfg(t)
	cfg.System.WebServer.MCP.AllowWrites = true
	cfg.ConfigPath = filepath.Join(t.TempDir(), "config.json")
	cfg.Sets = append(cfg.Sets, claimSet("old", nil, "rutracker.org"))
	srv, api := newMCPTestServerAPI(t, cfg)
	session, ctx := connectMCP(t, srv)

	suite := &discovery.CheckSuite{
		Id: "port-filter-run", Status: discovery.CheckStatusComplete,
		DomainDiscoveryResults: map[string]*discovery.DomainDiscoveryResult{
			"rutracker.org": {Domain: "rutracker.org", BestPreset: "combo", BestSuccess: true, Confirmed: 3},
		},
		StrategyGroups: []discovery.StrategyGroup{{WinnerPreset: "combo", Domains: []string{"rutracker.org"}, Set: claimSet("found", func(set *config.SetConfig) {
			set.TCP.DPortFilter = "443"
			set.TCP.ConnBytesLimit = 7
		}, "rutracker.org")}},
	}
	discovery.RegisterSuite(suite)
	t.Cleanup(func() { mcpRememberSuite("") })

	applied := decodeDiscovery(t, callDiscovery(t, session, ctx, map[string]any{"action": "apply", "domain": "rutracker.org", "id": suite.Id}))
	if !applied.Changed || strings.Contains(applied.Note, "took") {
		t.Fatalf("the set must be created and take nothing: %+v", applied)
	}
	if holders := holdersOf(api, "rutracker.org"); len(holders) != 2 || holders[1] != "old" {
		t.Errorf("holders = %v", holders)
	}
}
