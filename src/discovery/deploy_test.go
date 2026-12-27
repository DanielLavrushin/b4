package discovery

import (
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/nfq"
)

func TestATestedConfigReachesTheWorkerAndGetsTimeToSettle(t *testing.T) {
	const settle = 40 * time.Millisecond
	preset := ConfigPreset{Name: "tested"}
	stored := config.NewSetConfig()
	stored.Name = "tested"
	domains := []string{"a.example"}

	cases := map[string]func(*DiscoverySuite){
		"one domain":  func(ds *DiscoverySuite) { ds.testPresetInternal(preset) },
		"all domains": func(ds *DiscoverySuite) { ds.testPresetAllDomains(preset) },
		"confirmation": func(ds *DiscoverySuite) {
			ds.confirmPreset(preset.Name, &stored, domains)
		},
		"system addresses": func(ds *DiscoverySuite) {
			ds.checkSystemAddresses(preset.Name, &stored, ds.Domains, map[string][]string{})
		},
		"page hosts": func(ds *DiscoverySuite) {
			if err := ds.applyHostConfig(ds.confirmConfig(&stored, domains)); err != nil {
				t.Error(err)
			}
		},
	}
	for name, run := range cases {
		ds := presetRunSuite(t, 1, domains...)
		ds.Domain, ds.CheckURL = ds.Domains[0].Domain, ds.Domains[0].CheckURL
		ds.cfg.System.Checker.ConfigPropagateMs = int(settle / time.Millisecond)
		ds.pool = nfq.NewPool(ds.cfg)
		t.Cleanup(ds.pool.Stop)
		close(ds.cancel)
		<-ds.ctx.Done()

		start := time.Now()
		run(ds)

		if took := time.Since(start); took < settle {
			t.Errorf("%s: went on after %s, before the %s the worker gets to take the config", name, took, settle)
		}
		if sets := ds.pool.GetFirstWorkerConfig().Sets; len(sets) != 1 || sets[0].Name != "tested" {
			t.Errorf("%s: the worker must run the tested set, got %d sets", name, len(sets))
		}
	}
}
