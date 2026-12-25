package nfq

import (
	"context"
	"net"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestCollectedIPsStopEverywhereTheirRulesCannotRun(t *testing.T) {
	for _, tc := range []struct {
		name  string
		apply func(p *Pool, cfg *config.Config)
		works bool
	}{
		{"nfqueue", func(*Pool, *config.Config) {}, true},
		{"running TUN engine", func(p *Pool, _ *config.Config) { p.collectedEngineTUN = true }, false},
		{"Discovery", func(_ *Pool, cfg *config.Config) { cfg.Queue.IsDiscovery = true }, false},
		{"saved TUN engine", func(_ *Pool, cfg *config.Config) { cfg.Queue.Mode = "tun" }, false},
		{"firewall setup skipped", func(_ *Pool, cfg *config.Config) { cfg.System.Tables.SkipSetup = true }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			installs := 0
			w, p, _ := unseededCollectedRig(t, func(context.Context, *config.Config) error { installs++; return nil })
			cfg := w.getConfig()
			tc.apply(p, cfg)

			if got := p.collectedRelevantLocked(cfg); got != tc.works {
				t.Errorf("collected IPs relevant %v, want %v", got, tc.works)
			}
			hello := helloWatch{setID: cfg.Sets[1].Id, dst: net.ParseIP("1.2.3.4")}
			if _, got := p.collectedProducerLocked(hello); got != tc.works {
				t.Errorf("set may collect %v, want %v", got, tc.works)
			}
			p.collectedReinstall = true
			if got := p.publishCollected(true).outcome == collectedApplied; got != tc.works || installs == 1 != tc.works {
				t.Errorf("published %v with %d installs, want %v", got, installs, tc.works)
			}
		})
	}
}
