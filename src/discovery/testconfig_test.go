package discovery

import (
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestDiscoveryTestsAStrategyWithTheCountsASaveKeeps(t *testing.T) {
	ds := seededSuite(t, false, "counts.example")
	preset := ConfigPreset{Name: "cached", Config: config.NewSetConfig()}
	preset.Config.Fragmentation.SeqOverlapLength = 88888888
	for _, set := range []*config.SetConfig{ds.buildTestConfig(preset).Sets[0], ds.buildTestConfigMulti(preset).Sets[0]} {
		if set.Fragmentation.SeqOverlapLength != config.MaxSeqOverlapLength {
			t.Errorf("Discovery tests with an overlap of %d", set.Fragmentation.SeqOverlapLength)
		}
	}
}
