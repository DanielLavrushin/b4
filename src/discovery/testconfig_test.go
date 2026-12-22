package discovery

import (
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestDiscoveryTestsAStrategyWithTheCountsASaveKeeps(t *testing.T) {
	ds := seededSuite(t, false, "counts.example")
	preset := ConfigPreset{Name: "cached", Config: config.NewSetConfig()}
	preset.Config.Faking.SNIMutation.GreaseCount = -1
	preset.Config.Faking.SNIMutation.FakeExtCount = -1
	preset.Config.Fragmentation.SeqOverlapLength = 88888888
	for _, set := range []*config.SetConfig{ds.buildTestConfig(preset).Sets[0], ds.buildTestConfigMulti(preset).Sets[0]} {
		mutation := set.Faking.SNIMutation
		if mutation.GreaseCount < 0 || mutation.FakeExtCount < 0 || set.Fragmentation.SeqOverlapLength != config.MaxSeqOverlapLength {
			t.Errorf("Discovery tests with %d GREASE, %d extensions and an overlap of %d", mutation.GreaseCount, mutation.FakeExtCount, set.Fragmentation.SeqOverlapLength)
		}
	}
}
