package handler

import (
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sni"
)

func TestTheCopyWarningSeesTheAddressesOfASetThatReusesItsOwn(t *testing.T) {
	cfg := config.NewConfig()
	video := config.NewSetConfig()
	video.Id, video.Name, video.Enabled = "video", "Video", true
	video.Targets.SNIDomains = []string{"googlevideo.com"}
	video.Targets.DomainsToMatch = []string{"googlevideo.com"}
	video.Targets.IPs = []string{"203.0.113.0/24"}
	video.Targets.IpsToMatch = []string{"203.0.113.0/24"}
	video.Targets.IPPriority = true
	video.TCP.IPBlockDetect = config.IPBlockDetectConfig{Enabled: true, Action: "collect"}
	video.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	video.TCP.WSSizeReuse.Enabled = true
	other := config.NewSetConfig()
	other.Id, other.Name, other.Enabled = "other", "Other", true
	other.Targets.SNIDomains = []string{"example.net"}
	other.Targets.DomainsToMatch = []string{"example.net"}
	cfg.Sets = []*config.SetConfig{&video, &other}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if !mcpHoldsAgainstANameSet(sni.NewSuffixSet(cfg.Sets), &cfg, &video) {
		t.Fatal("setup: the base matcher does not hold the set's address against the name set below it")
	}
	view := cfg.WithCollectedIPs(nil)
	if view.GetSetById(config.CompanionSetID("video")) == nil {
		t.Fatal("setup: the view has no companion")
	}
	if !mcpHoldsAgainstANameSet(sni.NewSuffixSet(view.Sets), &cfg, &video) {
		t.Fatal("with the engine's matcher the copy warning misses the set's IP priority, because its addresses sit in its companion")
	}
}
