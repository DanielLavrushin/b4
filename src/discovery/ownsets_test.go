package discovery

import (
	"bytes"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func liveSet(id, name string, edit func(*config.SetConfig)) *config.SetConfig {
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = id, name, true
	if edit != nil {
		edit(&set)
	}
	return &set
}

func triedNames(sets []triedSet) []string {
	var names []string
	for _, s := range sets {
		names = append(names, s.name)
	}
	return names
}

func presetNames(presets []ConfigPreset) []string {
	var names []string
	for _, p := range presets {
		names = append(names, p.Name)
	}
	return names
}

func TestOnlyEnabledUnroutedSetsForEveryDeviceAreTried(t *testing.T) {
	sets := []*config.SetConfig{
		liveSet("1", "youtube", nil),
		liveSet("2", "off", func(s *config.SetConfig) { s.Enabled = false }),
		liveSet("3", "proxied", func(s *config.SetConfig) { s.Routing.Enabled, s.Routing.Mode = true, "proxy" }),
		liveSet("4", "blocked", func(s *config.SetConfig) { s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock }),
		liveSet("5", "kids", func(s *config.SetConfig) { s.Targets.SourceDevices = []string{"aa:bb:cc:dd:ee:ff"} }),
		liveSet("6", "lan part", func(s *config.SetConfig) { s.Targets.SourceIPs = []string{"192.168.1.10"} }),
		liveSet("7", "all but tv", func(s *config.SetConfig) {
			s.Targets.SourceDevices = []string{"aa:bb:cc:dd:ee:ff"}
			s.Targets.SourceDevicesExclude = true
		}),
		liveSet("8", "run set", nil),
		liveSet("9", "discord voice", func(s *config.SetConfig) {
			s.UDP.FilterL7 = []string{config.UDPL7Discord}
			s.UDP.DPortFilter = "50000-65535"
		}),
		nil,
	}

	got := triedNames(setsToTry(sets, "8"))
	if want := []string{"youtube", "all but tv"}; !slices.Equal(got, want) {
		t.Fatalf("tried %v, want %v: disabled and routed sets apply no strategy, a set for some devices only is no place for a new site, the run's own set is tested as set-current, and a set for some UDP protocols cannot take a site", got, want)
	}
}

func TestEachStrategyOfTheSetsIsTestedOnce(t *testing.T) {
	ds := setRunFixture(t, "a.example")
	ds.cfg = &config.Config{ConfigPath: filepath.Join(t.TempDir(), "b4.json")}
	tcp := func(s *config.SetConfig) { s.Fragmentation.Strategy = "tcp" }
	ds.triedSets = setsToTry([]*config.SetConfig{
		liveSet("1", "apps", nil),
		liveSet("2", "video", nil),
		liveSet("3", "ntc", tcp),
		liveSet("4", "ntc", func(s *config.SetConfig) { s.Fragmentation.Strategy = "oob" }),
		liveSet("5", "twin of the run set", func(s *config.SetConfig) { s.Fragmentation.Strategy = "disorder" }),
	}, "")
	current := strategyPreset(presetSetCurrent, "", FamilyCurrent, liveSet("run", "run", func(s *config.SetConfig) {
		s.Fragmentation.Strategy = "disorder"
		s.TCP.DPortFilter = "443"
		s.UDP.DPortFilter = "443"
		s.UDP.FilterSTUN = !s.UDP.FilterSTUN
	}))

	got := presetNames(ds.setPresetsToTry(&current))
	if want := []string{"set:apps", "set:ntc#3", "set:ntc#4"}; !slices.Equal(got, want) {
		t.Fatalf("presets %v, want %v: two sets with one strategy are one test, the run set's strategy is already tested, and a repeated set name carries the set's ID", got, want)
	}
}

func TestASetWhoseFakeCannotBeLoadedIsNotTested(t *testing.T) {
	ds := setRunFixture(t, "a.example")
	ds.cfg = &config.Config{ConfigPath: filepath.Join(t.TempDir(), "b4.json")}
	ds.triedSets = setsToTry([]*config.SetConfig{liveSet("1", "gone", func(s *config.SetConfig) {
		s.Faking.SNIType = config.FakePayloadCapture
		s.Faking.PayloadFile = "captures/missing.bin"
	})}, "")

	if got := ds.setPresetsToTry(nil); len(got) != 0 {
		t.Fatalf("a test with another fake would not test the set's strategy, got %v", presetNames(got))
	}
}

func TestACachedTwinOfASetStrategyIsNotTestedAgain(t *testing.T) {
	set := strategyPreset("set:combo", "", FamilySet, liveSet("1", "combo", nil))
	entry := func(edit func(*config.SetConfig)) CacheEntry {
		sc := set.Config
		edit(&sc)
		return CacheEntry{Config: sc, Family: FamilyCombo, SuccessCount: 1}
	}
	cached := storedCache(t, filepath.Join(t.TempDir(), "b4.json"),
		entry(func(*config.SetConfig) {}),
		entry(func(s *config.SetConfig) { s.TCP.WSSizeReuse = config.WSSizeReuseConfig{} }),
		entry(func(s *config.SetConfig) { s.TCP.Seg2Delay += 7 }),
		entry(func(s *config.SetConfig) { s.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 6} }),
		entry(func(s *config.SetConfig) { s.Fragmentation.SNIPosition = 5 }),
		entry(func(s *config.SetConfig) { s.Fragmentation.Strategy = "tcp" }),
	).GetCachedPresets()

	got := presetNames(withoutSetTwins(cached, []ConfigPreset{set}))
	if want := []string{"cached-3-combo", "cached-4-combo", "cached-5-combo", "cached-6-combo"}; !slices.Equal(got, want) {
		t.Fatalf("cached presets %v, want %v: the entry the probe would send as the set's strategy is the same test, also when it was written before a setting with a default existed, while a different delay, window size or split position is another test", got, want)
	}
}

func TestACachedStrategyThatAddsAWindowSizeToASetsIsStillTested(t *testing.T) {
	var env *cacheRun
	var run atomic.Pointer[DiscoverySuite]
	env = newCacheRun(t, func([]byte) bool {
		tested := env.pool.GetFirstWorkerConfig().Sets[0]
		if !isSetPreset(tested.Name) {
			env.running.Store(run.Load())
		}
		return tested.TCP.WSSize.Enabled
	})
	set := liveSet("set-1", "mine", nil)
	sized := stripTargets(*SetRunStrategy(set))
	sized.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 6}
	storedCache(t, env.cfg.ConfigPath, CacheEntry{Config: sized, Family: FamilyCombo, SuccessCount: 9, Speed: 1000})

	ds := env.suite()
	ds.triedSets = setsToTry([]*config.SetConfig{set}, "")
	run.Store(ds)
	RegisterSuite(ds.CheckSuite)
	ds.RunDiscovery()

	results := ds.DomainDiscoveryResults[cacheRunDomain].Results
	if r := results["set:mine"]; r == nil || r.Status != CheckStatusFailed {
		t.Fatalf("the set's strategy without a window size must be tested and fail, got %+v", r)
	}
	if r := results["cached-1-combo"]; r == nil || r.Status != CheckStatusComplete {
		t.Fatalf("the remembered winner sends a window size the set does not, so it is another test and must be run, got %+v", r)
	}
}

func TestASetStrategyWinsATieButNotACoverage(t *testing.T) {
	result := func(phase DiscoveryPhase, priority int) *DomainPresetResult {
		r := presetResult(CheckStatusComplete, 1000)
		r.Phase, r.Priority = phase, priority
		return r
	}
	ds := suiteWithResults(map[string]map[string]*DomainPresetResult{
		"a.example": {
			presetNoBypass:          presetResult(CheckStatusFailed, 0),
			"cached-1-combo":        result(PhaseCached, 0),
			"community-video-v2":    result(PhaseCached, 0),
			"combo-pastseq":         result(PhaseBaseline, 1),
			setPresetPrefix + "yt":  result(PhaseCached, 0),
			setPresetPrefix + "zzz": result(PhaseCached, 0),
		},
		"b.example": {
			presetNoBypass:   presetResult(CheckStatusFailed, 0),
			"cached-1-combo": result(PhaseCached, 0),
		},
	})
	ds.determineBest()
	ds.buildStrategyGroups()

	if len(ds.StrategyGroups) != 1 || ds.StrategyGroups[0].WinnerPreset != "cached-1-combo" {
		t.Fatalf("a strategy that loads more sites wins over a set's: %+v", ds.StrategyGroups)
	}

	delete(ds.domainResults, "b.example")
	ds.buildStrategyGroups()
	if len(ds.StrategyGroups) != 1 || ds.StrategyGroups[0].WinnerPreset != setPresetPrefix+"yt" {
		t.Fatalf("on a tie the strategy a set already uses wins, so the site can join that set: %+v", ds.StrategyGroups)
	}
}

func TestASetStrategyThatPassedStaysOutOfTheCache(t *testing.T) {
	ds := cachedSuite(t, []string{"a.example"})
	ds.put("a.example", presetNoBypass, CheckStatusFailed, PhaseBaseline, 0)
	ds.putCached("a.example", strategyPreset("set:yt", "", FamilySet, liveSet("1", "yt", nil)), CheckStatusComplete)

	ds.saveResultsToCache()

	if n := len(ds.discoveryCache.Entries); n != 0 {
		t.Fatalf("the strategy lives in the set already, got %d cache entries", n)
	}
}

func TestARunTestsASetStrategyWithItsOwnFakeInsteadOfItsCachedTwin(t *testing.T) {
	capture := bytes.Repeat([]byte{0x16, 0x03, 0x01, 0x7a}, 64)
	env := newCacheRun(t, func(fake []byte) bool { return bytes.Equal(fake, capture) })
	cfgPath := env.cfg.ConfigPath
	file := writeCapture(t, cfgPath, "tls_capture_mine.bin", capture)

	set := liveSet("set-1", "mine", func(s *config.SetConfig) {
		s.Faking.SNIType = config.FakePayloadCapture
		s.Faking.PayloadFile = file
	})
	twin := stripTargets(*SetRunStrategy(set))
	storedCache(t, cfgPath, CacheEntry{Config: twin, Family: FamilyCombo, SuccessCount: 9, Speed: 1000})

	ds := env.suite()
	ds.triedSets = setsToTry([]*config.SetConfig{set}, "")
	env.running.Store(ds)
	RegisterSuite(ds.CheckSuite)
	ds.RunDiscovery()

	results := ds.DomainDiscoveryResults[cacheRunDomain].Results
	if r := results["set:mine"]; r == nil || r.Status != CheckStatusComplete || r.Family != FamilySet {
		t.Fatalf("the set's strategy must be tested and pass, got %+v", r)
	}
	for i, payload := range env.fakes.of("set:mine") {
		if !bytes.Equal(payload, capture) {
			t.Fatalf("fetch %d of the set's strategy went out with a %d byte fake, the set sends its capture", i, len(payload))
		}
	}
	if r := results["cached-1-combo"]; r != nil {
		t.Errorf("the cached twin of the set's strategy is the same test, got %+v", r)
	}
	if len(ds.StrategyGroups) == 0 || ds.StrategyGroups[0].WinnerPreset != "set:mine" {
		t.Errorf("the set's strategy must win the group, got %+v", ds.StrategyGroups)
	}
	if ds.TotalChecks < len(GetPhase1Presets())+1 {
		t.Errorf("the progress total must count the set's test, got %d", ds.TotalChecks)
	}
}

func TestARepeatedSetNameAlwaysCarriesTheSetID(t *testing.T) {
	sets := []*config.SetConfig{
		liveSet("1", "youtube", func(s *config.SetConfig) { s.Targets.SourceDevices = []string{"aa:bb:cc:dd:ee:ff"} }),
		liveSet("2", "youtube", nil),
		liveSet("3", "ntc", nil),
	}
	var got []string
	for _, s := range setsToTry(sets, "") {
		got = append(got, s.preset)
	}
	if want := []string{"set:youtube#2", "set:ntc"}; !slices.Equal(got, want) {
		t.Fatalf("presets %v, want %v: the Apply dialog finds the set a strategy came from by this name, so a name another set shares, tried or not, is never left bare", got, want)
	}
}

func TestInASetRunAnotherSetStrategyDoesNotWinATieWithTheSetsOwn(t *testing.T) {
	tied := func() *DomainPresetResult {
		r := presetResult(CheckStatusComplete, 1000)
		r.Phase = PhaseCached
		return r
	}
	ds := suiteWithResults(map[string]map[string]*DomainPresetResult{
		"a.example": {
			presetNoBypass:            presetResult(CheckStatusFailed, 0),
			presetSetCurrent:          tied(),
			setPresetPrefix + "other": tied(),
		},
	})
	ds.SetId = "run"
	ds.determineBest()
	ds.buildStrategyGroups()

	if len(ds.StrategyGroups) != 1 || ds.StrategyGroups[0].WinnerPreset != presetSetCurrent {
		t.Fatalf("the site is already in the run's set, so a strategy of another set that loads no more sites must not replace the set's own: %+v", ds.StrategyGroups)
	}
}

func TestOnTheTUNCarrierASetStrategyActingOnRepliesLeavesItsCachedTwinInTheRun(t *testing.T) {
	ds := setRunFixture(t, "a.example")
	ds.cfg = &config.Config{ConfigPath: filepath.Join(t.TempDir(), "b4.json")}
	ds.carrier = true
	ds.triedSets = setsToTry([]*config.SetConfig{liveSet("1", "yt", func(s *config.SetConfig) { s.TCP.RSTProtection.Enabled = true })}, "")
	twin := ConfigPreset{Name: "cached-1-combo", Config: *SetRunStrategy(liveSet("2", "twin", nil))}

	sets := ds.setPresetsToTry(nil)
	if len(sets) != 0 {
		t.Fatalf("the carrier cannot test RST protection, so the set's strategy is not tried, got %v", presetNames(sets))
	}
	if got := presetNames(withoutSetTwins([]ConfigPreset{twin}, sets)); !slices.Equal(got, []string{twin.Name}) {
		t.Fatalf("cached presets %v: the twin without RST protection can be tested on the carrier and stays in the run", got)
	}
}

func TestTheDeadEndRetestTriesTheSetStrategiesWithTheirOwnFake(t *testing.T) {
	env := newCacheRun(t, func([]byte) bool { return false })
	ds := NewDiscoverySuite([]string{"http://" + cacheRunDomain + ":" + env.port + "/"}, env.pool, true, false, nil, 1, "", "ipv4", 0)
	t.Cleanup(ds.ctxCancel)
	ds.cfg = env.pool.GetFirstWorkerConfig()
	random := testedShape(t, env.cfg.ConfigPath, "combo-pastseq")
	random.Faking.SNIType = config.FakePayloadRandom
	ds.setPresets = []ConfigPreset{strategyPreset(setPresetPrefix+"yt", "", FamilySet, &random)}
	dead := func() *DomainPresetResult {
		return &DomainPresetResult{Status: CheckStatusFailed, StatusCode: http.StatusForbidden}
	}
	ds.domainResults[cacheRunDomain].Results = map[string]*DomainPresetResult{presetNoBypass: dead(), setPresetPrefix + "yt": dead()}

	ds.upgradeDeadEndCheckURLs(GetPhase1Presets()[:1], nil)

	fakes := env.fakes.of(setPresetPrefix + "yt")
	if len(fakes) == 0 {
		t.Fatal("the http answer told nothing about the set's strategy, so it must be tried on the https address")
	}
	for i, payload := range fakes {
		if len(payload) != randomFakeSize {
			t.Errorf("fetch %d of the set's strategy went out with a %d byte fake, the set sends %d random bytes", i, len(payload), randomFakeSize)
		}
	}
}

func TestTheDeadEndRetestTriesTheSetsCurrentStrategyWithItsOwnFake(t *testing.T) {
	env := newCacheRun(t, func([]byte) bool { return false })
	ds := NewDiscoverySuite([]string{"http://" + cacheRunDomain + ":" + env.port + "/"}, env.pool, true, false, nil, 1, "", "ipv4", 0)
	t.Cleanup(ds.ctxCancel)
	ds.cfg = env.pool.GetFirstWorkerConfig()
	random := testedShape(t, env.cfg.ConfigPath, "combo-pastseq")
	random.Faking.SNIType = config.FakePayloadRandom
	ds.SetId = "set-a"
	ds.setStrategy = &random
	dead := func() *DomainPresetResult {
		return &DomainPresetResult{Status: CheckStatusFailed, StatusCode: http.StatusForbidden}
	}
	ds.domainResults[cacheRunDomain].Results = map[string]*DomainPresetResult{presetNoBypass: dead(), presetSetCurrent: dead()}

	ds.upgradeDeadEndCheckURLs(GetPhase1Presets()[:1], nil)

	fakes := env.fakes.of(presetSetCurrent)
	if len(fakes) == 0 {
		t.Fatal("the http answer told nothing about the set's current strategy, so it must be tried on the https address")
	}
	for i, payload := range fakes {
		if len(payload) != randomFakeSize {
			t.Errorf("fetch %d of the set's current strategy went out with a %d byte fake, the set sends %d random bytes", i, len(payload), randomFakeSize)
		}
	}
}

func TestASetStrategyLeavesTheSetsPortsBehind(t *testing.T) {
	ds := setRunFixture(t, "a.example")
	ds.cfg = &config.Config{ConfigPath: filepath.Join(t.TempDir(), "b4.json")}
	ds.triedSets = setsToTry([]*config.SetConfig{liveSet("1", "http", func(s *config.SetConfig) {
		s.Fragmentation.Strategy = "tcp"
		s.TCP.DPortFilter = "80"
		s.UDP.DPortFilter = "50000-50100"
		s.UDP.FilterSTUN = false
	})}, "")

	presets := ds.setPresetsToTry(nil)
	if len(presets) != 1 {
		t.Fatalf("presets %v, want the strategy of set http", presetNames(presets))
	}
	got := presets[0].Config
	if got.TCP.DPortFilter != "" || got.UDP.DPortFilter != "" || !got.UDP.FilterSTUN {
		t.Fatalf("a new set made from this strategy would keep tcp ports %q, udp ports %q and filter_stun %v of the set it came from, so it would not handle the site it was tested on", got.TCP.DPortFilter, got.UDP.DPortFilter, got.UDP.FilterSTUN)
	}
	if got.Fragmentation.Strategy != "tcp" {
		t.Fatalf("the strategy itself must stay, got fragmentation %q", got.Fragmentation.Strategy)
	}
}

func appliedFixSet(t *testing.T, ds *DiscoverySuite, fix string, family StrategyFamily, name string) *config.SetConfig {
	t.Helper()
	ds.cfg = &config.Config{}
	scoped := ds.scopePresetToDomains(fix, ds.plainFixSet(fix, family), []string{"a.example"})
	body, err := json.Marshal(scoped)
	if err != nil {
		t.Fatal(err)
	}
	set := config.NewSetConfig()
	if err := json.Unmarshal(body, &set); err != nil {
		t.Fatal(err)
	}
	set.Id, set.Name = name, name
	config.ApplySetDefaultsKeepingFakeType(&set)
	saved := config.NewConfig()
	saved.Sets = []*config.SetConfig{&set}
	path := filepath.Join(t.TempDir(), "b4.json")
	if err := saved.SaveToFile(path); err != nil {
		t.Fatal(err)
	}
	loaded := config.NewConfig()
	if _, err := loaded.LoadWithMigration(path); err != nil {
		t.Fatal(err)
	}
	if err := loaded.Validate(); err != nil {
		t.Fatal(err)
	}
	return loaded.Sets[0]
}

func TestASetMadeFromAFixWithoutPacketChangesIsNotTried(t *testing.T) {
	honest := setRunFixture(t, "a.example")
	honest.discoveredDNS = config.DNSConfig{Enabled: true, TargetDNS: "9.9.9.9"}
	honest.dnsResults["a.example"] = &DNSDiscoveryResult{IsPoisoned: true, ExpectedIPs: []string{"203.0.113.7"}}
	pinned := setRunFixture(t, "a.example")
	pinned.dnsResults["a.example"] = &DNSDiscoveryResult{AlternativeIPs: []string{"203.0.113.9"}, TransportBlocked: true}

	redirect := appliedFixSet(t, honest, presetDNSRedirect, FamilyDNSRedirect, "redirect")
	address := appliedFixSet(t, pinned, presetAltAddress, FamilyAltAddress, "address")
	ech := appliedFixSet(t, honest, presetECHStrip, FamilyECHStrip, "ech")
	if !address.TCP.IPBlockDetect.Enabled || !ech.DNS.StripECH {
		t.Fatalf("the fixture must carry what Apply stores: ip_block_detect %v on the address set, strip_ech %v on the ech set", address.TCP.IPBlockDetect.Enabled, ech.DNS.StripECH)
	}
	acting := func(name string, edit func(*config.SetConfig)) *config.SetConfig {
		set := *redirect
		set.Id, set.Name = name, name
		edit(&set)
		return &set
	}

	got := triedNames(setsToTry([]*config.SetConfig{
		redirect,
		address,
		ech,
		liveSet("4", "youtube", nil),
		acting("wssize", func(s *config.SetConfig) { s.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1} }),
		acting("drop sack", func(s *config.SetConfig) { s.TCP.DropSACK = true }),
		acting("quic", func(s *config.SetConfig) { s.UDP.Mode = config.UDPModeDrop }),
	}, ""))
	if want := []string{"youtube", "wssize", "drop sack", "quic"}; !slices.Equal(got, want) {
		t.Fatalf("tried %v, want %v: a set that changes no packets only repeats the test without b4, and one that changes even a single packet setting is a strategy to try", got, want)
	}
}
