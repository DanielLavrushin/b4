package discovery

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/daniellavrushin/b4/config"
)

const setPresetPrefix = "set:"

type triedSet struct {
	id       string
	name     string
	preset   string
	strategy *config.SetConfig
}

func isSetPreset(name string) bool {
	return strings.HasPrefix(name, setPresetPrefix)
}

func setsToTry(sets []*config.SetConfig, runSetID string) []triedSet {
	named := map[string]int{}
	for _, set := range sets {
		if set != nil {
			named[set.Name]++
		}
	}
	var out []triedSet
	for _, set := range sets {
		if set == nil || !set.Enabled || set.Routing.Enabled || set.Id == runSetID || set.SelectsL7() {
			continue
		}
		if set.HasSourceIPs() || len(set.Targets.SourceDevices) > 0 && !set.Targets.SourceDevicesExclude {
			continue
		}
		strategy := SetRunStrategy(set)
		if isPlainFixStrategy(strategy) {
			continue
		}
		preset := setPresetPrefix + set.Name
		if named[set.Name] > 1 {
			preset += "#" + set.Id
		}
		out = append(out, triedSet{id: set.Id, name: set.Name, preset: preset, strategy: strategy})
	}
	return out
}

func isPlainFixStrategy(strategy *config.SetConfig) bool {
	plain := plainFixPreset("", FamilyDNSRedirect).Config
	config.ApplySetDefaultsKeepingFakeType(&plain)
	plain.TCP.IPBlockDetect = strategy.TCP.IPBlockDetect
	plain.DNS.StripECH = strategy.DNS.StripECH
	return sameStrategy(&plain, strategy)
}

func strategyPreset(name, description string, family StrategyFamily, src *config.SetConfig) ConfigPreset {
	set := config.NewSetConfig()
	set.TCP = src.TCP
	set.UDP = src.UDP
	set.Fragmentation = src.Fragmentation
	set.Faking = src.Faking
	set.DNS.StripECH = src.DNS.StripECH
	return ConfigPreset{
		Name:         name,
		Description:  description,
		Family:       family,
		Phase:        PhaseCached,
		Config:       set,
		FixedPayload: true,
	}
}

func sameStrategy(a, b *config.SetConfig) bool {
	aTCP, bTCP := a.TCP, b.TCP
	aTCP.DPortFilter, bTCP.DPortFilter = "", ""
	aUDP, bUDP := a.UDP, b.UDP
	aUDP.FakePayloadData, bUDP.FakePayloadData = nil, nil
	aUDP.DPortFilter, bUDP.DPortFilter = "", ""
	aUDP.FilterSTUN, bUDP.FilterSTUN = false, false
	aFrag, bFrag := a.Fragmentation, b.Fragmentation
	aFrag.SeqOverlapBytes, bFrag.SeqOverlapBytes = nil, nil
	aFaking, bFaking := a.Faking, b.Faking
	aFaking.PayloadData, bFaking.PayloadData = nil, nil
	return reflect.DeepEqual(aTCP, bTCP) &&
		reflect.DeepEqual(aUDP, bUDP) &&
		reflect.DeepEqual(aFrag, bFrag) &&
		reflect.DeepEqual(aFaking, bFaking) &&
		a.DNS.StripECH == b.DNS.StripECH
}

func (ds *DiscoverySuite) setPresetsToTry(current *ConfigPreset) []ConfigPreset {
	var presets []ConfigPreset
	for _, s := range ds.triedSets {
		preset := strategyPreset(s.preset, fmt.Sprintf("The strategy of set %s", s.name), FamilySet, s.strategy)
		preset.Config.TCP.DPortFilter = config.DefaultSetConfig.TCP.DPortFilter
		preset.Config.UDP.DPortFilter = config.DefaultSetConfig.UDP.DPortFilter
		preset.Config.UDP.FilterSTUN = config.DefaultSetConfig.UDP.FilterSTUN
		if current != nil && sameStrategy(&current.Config, &preset.Config) || containsStrategy(presets, &preset.Config) {
			continue
		}
		if ds.skipOnCarrier(preset) {
			continue
		}
		presets = append(presets, preset)
	}
	return ds.presetsWithPayloads(presets)
}

func containsStrategy(presets []ConfigPreset, set *config.SetConfig) bool {
	for i := range presets {
		if sameStrategy(&presets[i].Config, set) {
			return true
		}
	}
	return false
}

func withoutSetTwins(cached, sets []ConfigPreset) []ConfigPreset {
	if len(sets) == 0 {
		return cached
	}
	out := make([]ConfigPreset, 0, len(cached))
	for _, preset := range cached {
		tested := preset.Config
		config.ApplySetDefaultsKeepingFakeType(&tested)
		if !containsStrategy(sets, &tested) {
			out = append(out, preset)
		}
	}
	return out
}
