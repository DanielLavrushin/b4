package nfq

import (
	"net"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sni"
)

func TestSourceIPPacketScopeAndSettledScope(t *testing.T) {
	cfg := config.NewConfig()
	set := config.NewSetConfig()
	set.Id, set.Name = "subnet", "Subnet"
	set.Targets.SourceIPs = []string{"192.0.2.0/24", "2001:db8::/64"}
	cfg.Sets = []*config.SetConfig{&set}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	matcher := sni.NewSuffixSet(cfg.Sets)
	if (*ingressScope)(nil).filter().Keeps(&set) {
		t.Fatal("an absent client scope admitted a source-filtered set")
	}
	if !matcher.ScopesSources() || matcher.ScopesBlockSets() {
		t.Fatal("source filter activation depends on block routing")
	}
	for _, c := range []struct {
		ip   string
		want bool
	}{{"192.0.2.7", true}, {"198.51.100.1", false}, {"2001:db8::1", true}, {"2001:db9::1", false}, {"", false}} {
		scope := clientScopeIn(matcher, net.ParseIP(c.ip), "")
		if scope == nil || scope.filter().Keeps(&set) != c.want {
			t.Fatalf("scope %s: %+v", c.ip, scope)
		}
		scope.resolved = true
		settled := scope.settled()
		if settled.filter().Keeps(&set) != c.want {
			t.Fatalf("settled scope lost %s", c.ip)
		}
		if len(scope.client) > 0 {
			scope.client[0] ^= 0xff
			if settled.filter().Keeps(&set) != c.want {
				t.Fatal("settled scope shares packet address storage")
			}
		}
	}
}

func TestSourceIPsChooseDifferentStrategiesWithoutRegisteredDevices(t *testing.T) {
	plain := newSetOrderNameSet("plain", "Plain", 2, 3, "example.com")
	scoped := newSetOrderNameSet("subnet", "Subnet", 3, 5, "example.com")
	scoped.Targets.SourceIPs = []string{setOrderClient + "/32"}
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{plain, scoped}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	h := newSetOrderHarness(t, nil, []*config.SetConfig{plain, scoped})
	first := newSetOrderConn(setOrderGoogleAddr, 43001, 1000).from(setOrderClient)
	second := newSetOrderConn(setOrderGoogleAddr, 43002, 2000).from(setOrderOtherClient)
	expectSetOrder(t, "inside subnet", h.hello(t, first, "example.com"), "Subnet", true)
	expectSetOrder(t, "outside subnet same destination", h.hello(t, second, "example.com"), "Plain", true)
	expectSetOrder(t, "cached inside subnet", h.data(t, first), "Subnet", true)
	expectSetOrder(t, "cached outside subnet", h.data(t, second), "Plain", true)
	updated := *scoped
	updated.Targets.SourceIPs = []string{setOrderOtherClient + "/32"}
	cfg.Sets = []*config.SetConfig{plain, &updated}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	h.reload(t, []*config.SetConfig{plain, &updated})
	third := newSetOrderConn(setOrderGoogleAddr, 43003, 3000).from(setOrderClient)
	fourth := newSetOrderConn(setOrderGoogleAddr, 43004, 4000).from(setOrderOtherClient)
	expectSetOrder(t, "reload removes first client", h.hello(t, third, "example.com"), "Plain", true)
	expectSetOrder(t, "reload admits second client", h.hello(t, fourth, "example.com"), "Subnet", true)
}
