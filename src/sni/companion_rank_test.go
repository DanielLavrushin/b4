package sni

import (
	"net"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func companionRankView(t *testing.T) (*config.Config, *config.SetConfig) {
	t.Helper()
	return companionRankViewWith(t, true)
}

func companionRankViewWith(t *testing.T, priority bool) (*config.Config, *config.SetConfig) {
	t.Helper()
	c := config.NewConfig()
	video := config.NewSetConfig()
	video.Id, video.Name, video.Enabled = "video", "Video", true
	video.Targets.SNIDomains = []string{"googlevideo.com"}
	video.Targets.DomainsToMatch = []string{"googlevideo.com"}
	video.Targets.IPs = []string{"203.0.113.0/24"}
	video.Targets.IpsToMatch = []string{"203.0.113.0/24"}
	video.Targets.IPPriority = priority
	video.TCP.IPBlockDetect.Enabled = true
	video.TCP.IPBlockDetect.Action = "collect"
	video.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	video.TCP.WSSizeReuse.Enabled = true
	other := config.NewSetConfig()
	other.Id, other.Name, other.Enabled = "other", "Other", true
	other.Targets.SNIDomains = []string{"example.net"}
	other.Targets.DomainsToMatch = []string{"example.net"}
	later := config.NewSetConfig()
	later.Id, later.Name, later.Enabled = "later", "Later", true
	later.Targets.IPs = []string{"203.0.113.0/24"}
	later.Targets.IpsToMatch = []string{"203.0.113.0/24"}
	c.Sets = []*config.SetConfig{&video, &other, &later}
	if err := c.Validate(); err != nil {
		t.Fatalf("setup: %v", err)
	}
	view := c.WithCollectedIPs(nil)
	if view.GetSetById(config.CompanionSetID("video")) == nil {
		t.Fatal("setup: the view has no companion")
	}
	return view, view.GetSetById("other")
}

func TestACompanionKeepsItsProducersPlaceForAddressOwnership(t *testing.T) {
	view, other := companionRankView(t)
	s := NewSuffixSet(view.Sets)
	matched, owner, prefix := s.MatchIPWithSourceDetail(net.ParseIP("203.0.113.5"), "")
	if !matched || owner.Id != config.CompanionSetID("video") {
		t.Fatalf("203.0.113.5 goes to %v, want the companion that holds the producer's moved addresses ahead of the later set", owner)
	}
	if !s.AddressHolds(owner, prefix, other, "") {
		t.Fatal("the companion's address does not hold against a name set below the producer, the producer's own address did")
	}
	if s.AddressHolds(other, prefix, owner, "") {
		t.Fatal("a name set below the producer holds against the companion")
	}
}

func TestACompanionHoldsItsAddressesOnlyWithTheProducersIPPriority(t *testing.T) {
	view, other := companionRankViewWith(t, false)
	s := NewSuffixSet(view.Sets)
	matched, owner, prefix := s.MatchIPWithSourceDetail(net.ParseIP("203.0.113.5"), "")
	if !matched || owner.Id != config.CompanionSetID("video") {
		t.Fatalf("203.0.113.5 goes to %v, want the producer's companion", owner)
	}
	if s.AddressHolds(owner, prefix, other, "") {
		t.Fatal("with ip_priority off the companion still holds the producer's addresses against a name set below it, which the producer itself does not")
	}
}
