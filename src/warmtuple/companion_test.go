package warmtuple

import (
	"net/netip"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func ownReuseConfig() *config.Config {
	cfg := config.NewConfig()
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "video", "Video", true
	set.Targets.SNIDomains = []string{"googlevideo.com"}
	set.TCP.IPBlockDetect.Enabled, set.TCP.IPBlockDetect.Action = true, "collect"
	set.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	set.TCP.WSSizeReuse.Enabled = true
	cfg.Sets = []*config.SetConfig{&set}
	return &cfg
}

func TestTheRelayTakesOnlyTheCompanionsOwnCollectedAddresses(t *testing.T) {
	cfg := ownReuseConfig()
	view := cfg.WithCollectedIPsFrom([]string{"203.0.113.9"}, map[string]string{"203.0.113.9": "video"})
	target := netip.MustParseAddrPort("203.0.113.9:443")
	if reuseSet(view, "video", target) != nil {
		t.Fatal("the relay accepts the producer itself, so its own connections would lose its strategy")
	}
	if reuseSet(view, config.CompanionSetID("video"), target) == nil {
		t.Fatal("the relay refuses an address the companion's producer collected")
	}
	if reuseSet(view, config.CompanionSetID("video"), netip.MustParseAddrPort("203.0.113.10:443")) != nil {
		t.Fatal("the relay accepts an address nobody collected")
	}
}

func TestAPoolOnlyPublishKeepsWarmLeasesWithACompanion(t *testing.T) {
	cfg := ownReuseConfig()
	previous := cfg.WithCollectedIPsFrom([]string{"203.0.113.9"}, map[string]string{"203.0.113.9": "video"})
	next := cfg.WithCollectedIPsFrom([]string{"203.0.113.9", "203.0.113.10"}, map[string]string{"203.0.113.9": "video", "203.0.113.10": "video"})
	if len(previous.Sets) != 2 {
		t.Fatalf("setup: %d sets in the view, want the producer and its companion", len(previous.Sets))
	}
	if !collectedOnlyUpdate(previous, next) {
		t.Fatal("a publish that only adds a collected address counts as a config change, so it drops every warm lease")
	}
	changed := ownReuseConfig()
	changed.Sets[0].TCP.WSSize.Window = 2
	if collectedOnlyUpdate(previous, changed.WithCollectedIPs(nil)) {
		t.Fatal("a real change of the producer counts as a pool-only publish")
	}
}
