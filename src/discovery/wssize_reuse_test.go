package discovery

import (
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestDiscoveryNeverWarmsClientTuples(t *testing.T) {
	set := config.NewSetConfig()
	set.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	set.TCP.WSSizeReuse = config.WSSizeReuseConfig{Enabled: true, MaxAgeSeconds: 45}
	strategy := SetRunStrategy(&set)
	if strategy.TCP.WSSizeReuse.Enabled || !set.TCP.WSSizeReuse.Enabled {
		t.Fatal("discovery policy escaped or live set changed")
	}
	ds := setRunFixture(t, "a.example")
	ds.Domain = "a.example"
	ds.cfg = &config.Config{ConfigPath: t.TempDir() + "/b4.json"}
	preset := ConfigPreset{Name: "reuse", Config: set}
	for _, c := range []*config.Config{ds.buildTestConfig(preset), ds.buildTestConfigMulti(preset)} {
		if c.Sets[0].TCP.WSSizeReuse.Enabled {
			t.Fatal("probe warms client tuples")
		}
	}
	c := config.NewConfig()
	c.Sets = []*config.SetConfig{&set}
	pool := discoveryPoolConfig(&c, 540, 1, 0x123, 0x124)
	if !pool.Queue.IsDiscovery || pool.Sets[0].TCP.WSSizeReuse.Enabled {
		t.Fatal("discovery pool retained local policy")
	}
}

func TestDiscoveryPoolKeepsTheSYNOfASetThatReusesItsOwnAddresses(t *testing.T) {
	own := config.NewSetConfig()
	own.Id, own.Enabled = "video", true
	own.Targets.SNIDomains = []string{"googlevideo.com"}
	own.TCP.IPBlockDetect = config.IPBlockDetectConfig{Enabled: true, Action: "collect"}
	own.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	own.TCP.WSSizeReuse.Enabled = true
	if !own.ReusesOwnCollected() {
		t.Fatal("setup: the set does not reuse its own collected addresses")
	}
	c := config.NewConfig()
	c.Sets = []*config.SetConfig{&own}
	pool := discoveryPoolConfig(&c, 540, 1, 0x123, 0x124)
	if pool.Sets[0].TCP.WSSize.Rewrites() {
		t.Fatal("inside a Discovery pool the set rewrites the window of its SYNs, which the live set never does for its own connections")
	}
	if !c.Sets[0].TCP.WSSize.Enabled || !c.Sets[0].TCP.WSSizeReuse.Enabled {
		t.Fatal("the live set changed")
	}
	if SetRunStrategy(&own).TCP.WSSize.Rewrites() {
		t.Fatal("a set run tests the set's current strategy with the SYN window rewrite, which the live set never applies to the connections it matches by name")
	}
	applied := own
	applied.AdoptStrategy(SetRunStrategy(&own))
	if !applied.TCP.WSSize.Enabled || !applied.ReusesOwnCollected() {
		t.Fatal("applying the set run's strategy turned the set's window off")
	}
}
