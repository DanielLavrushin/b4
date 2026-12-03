package watchdog

import (
	"sync/atomic"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestAWatchedSetKeepsItsURLWhenASourceIPSetListsTheSameHost(t *testing.T) {
	watched := config.NewSetConfig()
	watched.Id, watched.Name, watched.Enabled = "watched", "Watched", true
	watched.Targets.DomainsToMatch = []string{"example.com"}
	subnet := config.NewSetConfig()
	subnet.Id, subnet.Name, subnet.Enabled = "subnet", "Subnet", true
	subnet.Targets.DomainsToMatch = []string{"example.com"}
	subnet.Targets.SourceIPs = []string{"192.0.2.0/24"}
	for _, sets := range [][]*config.SetConfig{{&watched, &subnet}, {&subnet, &watched}} {
		cfg := config.NewConfig()
		cfg.Sets = sets
		if err := cfg.Validate(); err != nil {
			t.Fatal(err)
		}
		var ptr atomic.Pointer[config.Config]
		ptr.Store(&cfg)
		w := &Watchdog{engine: NewEngineView(nil, &ptr)}
		u := URLWatchStatus{URL: "https://example.com/", Host: "example.com"}
		if !w.classifyOwnership("watched", &u) {
			t.Errorf("%s listed first: the router's own check goes through the watched set, but the URL was marked %q: %s", sets[0].Name, u.Status, u.LastError)
		}
	}
}
