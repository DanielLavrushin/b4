package watchdog

import (
	"sync/atomic"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestAWatchedURLBelongsToTheSetThatTakesItsPort(t *testing.T) {
	for _, c := range []struct {
		url, watchedPorts, otherPorts string
		watchedFirst                  bool
	}{
		{"https://example.com/", "", "53", false},
		{"http://example.com/", "80", "", true},
		{"https://example.com:8443/", "8443", "", true},
		{"http://example.com/", "", "443", false},
		{"example.com:8443", "8443", "", true},
		{"example.com", "443", "8443", false},
	} {
		watched, other := config.NewSetConfig(), config.NewSetConfig()
		watched.Id, watched.Name, watched.Enabled = "watched", "Watched", true
		other.Id, other.Name, other.Enabled = "other", "Other", true
		watched.Targets.DomainsToMatch, other.Targets.DomainsToMatch = []string{"example.com"}, []string{"example.com"}
		watched.TCP.DPortFilter, other.TCP.DPortFilter = c.watchedPorts, c.otherPorts
		cfg := config.NewConfig()
		cfg.Sets = []*config.SetConfig{&other, &watched}
		if c.watchedFirst {
			cfg.Sets = []*config.SetConfig{&watched, &other}
		}
		if err := cfg.Validate(); err != nil {
			t.Fatal(err)
		}
		cfg.BuildTCPPortMap()
		cfg.BuildSetPortRanges()
		var ptr atomic.Pointer[config.Config]
		ptr.Store(&cfg)
		w := &Watchdog{engine: NewEngineView(nil, &ptr)}
		u := URLWatchStatus{URL: checkedURL(c.url), Host: "example.com"}
		if !w.classifyOwnership("watched", &u) {
			t.Errorf("%s with ports %q next to a set with ports %q was marked %q: %s", c.url, c.watchedPorts, c.otherPorts, u.Status, u.LastError)
		}
		cfg.System.Checker.Watchdog.Domains = []string{c.url}
		if owner := w.legacyOwners(&cfg)[c.url]; owner == nil || owner.Id != "watched" {
			t.Errorf("%s in the domain list belongs to %v, want watched", c.url, owner)
		}
	}
}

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

func TestTwoWatchedURLsOfOneHostEachBelongToTheSetForTheirPort(t *testing.T) {
	plain, tls := config.NewSetConfig(), config.NewSetConfig()
	plain.Id, plain.Name, plain.Enabled, plain.TCP.DPortFilter = "plain", "Plain", true, "80"
	tls.Id, tls.Name, tls.Enabled = "tls", "TLS", true
	plain.Targets.DomainsToMatch, tls.Targets.DomainsToMatch = []string{"example.com"}, []string{"example.com"}
	tls.Targets.SNIDomains = tls.Targets.DomainsToMatch
	tls.Discovery.Watchdog = true
	for _, c := range []struct{ urls, probed []string }{
		{[]string{"http://example.com/", "https://example.com/"}, []string{"https://other.example/"}},
		{[]string{"https://example.com/", "http://example.com/"}, []string{"https://other.example/"}},
		{[]string{"http://example.com/", "https://example.com/"}, []string{"https://example.com/"}},
		{[]string{"http://example.com/"}, []string{"https://example.com/"}},
	} {
		urls := c.urls
		tls.Discovery.URLs = c.probed
		cfg := config.NewConfig()
		cfg.Sets = []*config.SetConfig{&plain, &tls}
		cfg.System.Checker.Watchdog.Domains = urls
		if err := cfg.Validate(); err != nil {
			t.Fatal(err)
		}
		cfg.BuildTCPPortMap()
		cfg.BuildSetPortRanges()
		var ptr atomic.Pointer[config.Config]
		ptr.Store(&cfg)
		domains := New(&ptr, nil, nil).GetState().Domains
		if len(domains) != len(urls) {
			t.Fatalf("%v: %d entries, want %d", urls, len(domains), len(urls))
		}
		for _, d := range domains {
			owner, watcher := "tls", "tls"
			if d.Domain == "http://example.com/" {
				owner, watcher = "plain", ""
			}
			if d.OwnerSetId != owner || d.WatchedBySetId != watcher {
				t.Errorf("%v next to a set that watches %v: %s belongs to %q and is watched by %q, want %q and %q", urls, c.probed, d.Domain, d.OwnerSetId, d.WatchedBySetId, owner, watcher)
			}
		}
	}
}
