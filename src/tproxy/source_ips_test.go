package tproxy

import (
	"net"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sni"
)

func sourceIPResolver(t *testing.T, sets ...*config.SetConfig) *Resolver {
	t.Helper()
	cfg := config.NewConfig()
	cfg.Sets = sets
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	r := NewResolver(nil)
	r.Set(sni.NewSuffixSet(cfg.Sets))
	return r
}

func TestPassOnSetWithoutAClientFilterPassesOverASourceIPSet(t *testing.T) {
	subnet := proxySetFor("subnet", []string{"example.com"}, []string{"203.0.113.0/24"})
	subnet.Targets.SourceIPs = []string{"192.0.2.0/24"}
	plain := proxySetFor("plain", []string{"example.com"}, []string{"203.0.113.0/24"})
	takes := func(*config.SetConfig, bool) bool { return true }
	for _, sets := range [][]*config.SetConfig{{subnet, plain}, {plain, subnet}} {
		r := sourceIPResolver(t, sets...)
		for _, host := range []string{"www.example.com", ""} {
			if set, _ := r.PassOnSet(host, net.ParseIP("203.0.113.7"), 443, "", nil, takes); set == nil || set.Id != "plain" {
				t.Errorf("%s listed first, host %q: passed on to %v, want plain", sets[0].Id, host, set)
			}
		}
	}
}

func TestAProxySetLimitedToSourceIPsStillReadsTheNameItLearned(t *testing.T) {
	subnet := proxySetFor("subnet", []string{"example.com"}, nil)
	subnet.Targets.SourceIPs = []string{"192.0.2.0/24"}
	r := sourceIPResolver(t, subnet, proxySetFor("plain", []string{"example.com"}, nil))
	dst := net.ParseIP("203.0.113.7")
	r.matcher.Load().LearnIPToDomain(dst, "example.com", subnet)
	if got := r.LearnedName(dst, "subnet"); got != "example.com" {
		t.Fatalf("learned name %q, want example.com: the listener of a source IP set looks up the name its own set learned", got)
	}
}
