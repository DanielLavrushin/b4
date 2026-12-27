package discovery

import (
	"slices"
	"testing"

	"github.com/daniellavrushin/b4/log"
)

func TestTheRunLogTellsAFirstSuccessFromABetterOne(t *testing.T) {
	steps := []struct {
		preset string
		status CheckStatus
		speed  float64
	}{
		{presetNoBypass, CheckStatusComplete, 8192},
		{"slow", CheckStatusComplete, 1024},
		{"broken", CheckStatusFailed, 9216},
		{"slower", CheckStatusComplete, 512},
		{"fast", CheckStatusComplete, 4096},
	}
	cases := []struct {
		name   string
		record func(*DiscoverySuite, ConfigPreset, CheckResult)
		want   []string
	}{
		{"one domain", (*DiscoverySuite).recordResult, []string{
			"★ First success: slow at 1.00 KB/s",
			"★ New best: fast at 4.00 KB/s (+300%)",
		}},
		{"all domains", func(ds *DiscoverySuite, preset ConfigPreset, result CheckResult) {
			ds.recordResultsMulti(preset, map[string]CheckResult{"a.example": result})
		}, []string{
			"  ★ [a.example] First success: slow at 1.00 KB/s",
			"  ★ [a.example] New best: fast at 4.00 KB/s (+300%)",
		}},
	}
	for _, tc := range cases {
		wholeRunLog(t)
		ds := setRunFixture(t, "a.example")
		ds.Domain = "a.example"
		for _, step := range steps {
			tc.record(ds, ConfigPreset{Name: step.preset}, CheckResult{Status: step.status, Speed: step.speed})
		}
		if got := log.GetDiscoveryHub().Snapshot(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: logged %q, want %q", tc.name, got, tc.want)
		}
		if ds.SuccessfulChecks != 4 || ds.FailedChecks != 1 {
			t.Errorf("%s: counted %d passed and %d failed checks, want 4 and 1", tc.name, ds.SuccessfulChecks, ds.FailedChecks)
		}
		if dr := ds.domainResults["a.example"]; dr.BestPreset != "fast" || dr.BestSpeed != 4096 || !dr.BestSuccess {
			t.Errorf("%s: best is %q at %.0f, want fast at 4096", tc.name, dr.BestPreset, dr.BestSpeed)
		}
	}
}

func TestOnlyARunOverAllDomainsLeavesOutAnUntriedResult(t *testing.T) {
	untried := CheckResult{Status: CheckStatusFailed, untried: true}
	ds := setRunFixture(t, "a.example")
	ds.Domain = "a.example"

	ds.recordResultsMulti(ConfigPreset{Name: "multi"}, map[string]CheckResult{"a.example": untried})
	ds.recordResult(ConfigPreset{Name: "single"}, untried)

	results := ds.domainResults["a.example"].Results
	if results["multi"] != nil || results["single"] == nil || ds.FailedChecks != 1 {
		t.Errorf("want only the single-domain result stored and counted, got %v with %d failed checks", results, ds.FailedChecks)
	}
}
