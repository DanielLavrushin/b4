package discovery

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEveryPhaseAddsItsChecksToTheProgressTotal(t *testing.T) {
	sweep := len(ttlSweepValues)
	combos := len(GetPhase2Presets(FamilyCombo))
	both := []StrategyFamily{FamilyCombo, FamilyDisorder}
	covers := func(domains ...string) ConfigPreset { return ConfigPreset{Name: "early", Domains: domains} }

	cases := []struct {
		name string
		run  func(*DiscoverySuite)
		want int
	}{
		{"fake SNI", func(ds *DiscoverySuite) { ds.optimizeFakeSNI() }, 3 + sweep},
		{"fake SNI with a known TTL", func(ds *DiscoverySuite) { ds.optimalTTL = 5; ds.optimizeFakeSNI() }, 4},
		{"combo", func(ds *DiscoverySuite) { ds.optimizeCombo() }, 11 + sweep + combos},
		{"TCP split", func(ds *DiscoverySuite) { ds.optimizeTCPFrag() }, 6},
		{"TLS record split", func(ds *DiscoverySuite) { ds.optimizeTLSRec() }, 6},
		{"family presets", func(ds *DiscoverySuite) { ds.optimizeWithPresets(FamilyCombo) }, combos},
		{"combinations", func(ds *DiscoverySuite) { ds.runPhase3Multi(both, nil) }, 2 * len(GetCombinationPresets(both, nil))},
		{"early presets", func(ds *DiscoverySuite) {
			ds.retestEarlyPresets([]ConfigPreset{covers("a.example"), covers("a.example", "b.example")})
		}, 3},
	}
	for _, tc := range cases {
		ds := presetRunSuite(t, 1, "a.example", "b.example")
		ds.Domain, ds.CheckURL = ds.Domains[0].Domain, ds.Domains[0].CheckURL
		ds.TotalChecks = 100
		close(ds.finish)
		<-ds.ctx.Done()

		tc.run(ds)

		if got := ds.TotalChecks - 100; got != tc.want || tc.want == 0 {
			t.Errorf("%s: added %d checks, want %d", tc.name, got, tc.want)
		}
	}
}

func TestADomainWhoseLinkIsBadAfterTheDeadEndRetestGivesItsChecksBack(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())

	ds := presetRunSuite(t, 1, "a.example")
	ds.Domains[0].CheckURL = "http://a.example:" + port + "/"
	ds.dnsResults["a.example"] = &DNSDiscoveryResult{ExpectedIPs: []string{"127.0.0.1"}}
	dead := &DomainPresetResult{Status: CheckStatusFailed, StatusCode: http.StatusForbidden}
	ds.domainResults["a.example"].Results = map[string]*DomainPresetResult{presetNoBypass: dead, "combo-pastseq": dead}
	ds.TotalChecks = 100

	ds.upgradeDeadEndCheckURLs(GetPhase1Presets(), nil)

	if ds.domainResults["a.example"].LinkStatus != http.StatusBadRequest {
		t.Fatal("rig: the https address must turn out to be a bad link")
	}
	if ds.TotalChecks != 101 {
		t.Errorf("total is %d, want 101: only the run without a strategy was repeated", ds.TotalChecks)
	}
}

func TestASetRunCountsThePayloadVariantsAndTheRetestOfTheBestOne(t *testing.T) {
	ds := presetRunSuite(t, 1, "a.example", "b.example")
	ds.SetId = "set-a"
	for _, di := range ds.Domains {
		pageOn(t, ds, di.Domain)
		ds.dnsResults[di.Domain] = &DNSDiscoveryResult{ExpectedIPs: []string{"127.0.0.1"}}
	}

	ds.runPhase1Multi([]ConfigPreset{GetPhase1Presets()[0], presetByName(t, GetPhase1Presets(), "combo-pastseq")})

	if want := len(payloadVariants("combo-pastseq")) - 1 + len(ds.Domains); ds.TotalChecks != want {
		t.Errorf("total is %d, want %d: the first payload variant is part of the phase, the others and the retest on every domain are added", ds.TotalChecks, want)
	}
}

func TestTheExtendedSearchAddsEveryCheckItMakes(t *testing.T) {
	ds := presetRunSuite(t, 1, "a.example", "b.example")

	ds.runExtendedSearch()

	if ds.TotalChecks != ds.CompletedChecks || ds.TotalChecks == 0 {
		t.Errorf("total is %d after %d checks, want the same number", ds.TotalChecks, ds.CompletedChecks)
	}
}

func TestAnOptimizedFamilyAddsItsValidationOnEveryDomain(t *testing.T) {
	ds := presetRunSuite(t, 1, "a.example", "b.example")

	ds.runPhase2WithRepresentative([]StrategyFamily{FamilyTLSRec})

	if want := 6 + len(ds.Domains); ds.TotalChecks != want {
		t.Errorf("total is %d, want %d: the search for the split and one check on every domain", ds.TotalChecks, want)
	}
}

func TestCommunityStrategiesAddOneCheckForEveryDomainTheyCover(t *testing.T) {
	env := newCacheRun(t, func([]byte) bool { return false })
	shape := testedShape(t, env.cfg.ConfigPath, "combo-pastseq")
	community := func(name string, domains ...string) ConfigPreset {
		return ConfigPreset{Name: name, Family: FamilyCommunity, Phase: PhaseCached, Config: shape, Domains: domains}
	}
	ds := env.suite()
	ds.hubPresetsFn = func() []ConfigPreset {
		return []ConfigPreset{community("community-a"), community("community-b", cacheRunDomain), community("community-c", "other.example")}
	}
	env.running.Store(ds)
	RegisterSuite(ds.CheckSuite)

	ds.RunDiscovery()

	if want := len(GetPhase1Presets()) + 2; ds.TotalChecks != want {
		t.Errorf("total is %d, want %d: the phase 1 presets and the two strategies that cover the domain", ds.TotalChecks, want)
	}
}
