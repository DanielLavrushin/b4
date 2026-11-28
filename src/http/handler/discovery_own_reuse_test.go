package handler

import (
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestDiscoveryApplyKeepsAnOwnReuseSetValid(t *testing.T) {
	dst := config.NewSetConfig()
	dst.Id, dst.Name, dst.Enabled = "video", "Video", true
	dst.Targets.SNIDomains = []string{"googlevideo.com"}
	dst.TCP.IPBlockDetect.Enabled, dst.TCP.IPBlockDetect.Action = true, "collect"
	dst.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	dst.TCP.WSSizeReuse.Enabled = true
	from := config.NewSetConfig()
	from.Targets.TLSVersion = "1.3"
	from.Targets.IPVersion = "4"
	from.TCP.IPBlockDetect = config.IPBlockDetectConfig{Enabled: true, Action: "block", SynDetect: true, HealDNS: true}
	replaceStrategy(&dst, &from)
	if dst.Targets.TLSVersion != "" || dst.Targets.IPVersion != "" {
		t.Fatalf("a Discovery result gave a set that reuses its own collected addresses a TLS %q or IP %q filter, which Reuse refuses", dst.Targets.TLSVersion, dst.Targets.IPVersion)
	}
	if !dst.ReusesOwnCollected() {
		t.Fatalf("a Discovery result took the set out of its own Reuse mode: detection %+v", dst.TCP.IPBlockDetect)
	}
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{&dst}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("the set no longer saves after the Discovery result: %v", err)
	}
}
