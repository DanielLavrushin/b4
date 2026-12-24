package uicheck

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/discovery"
)

func TestStrategyPresetsAreValidSetsAndNamedInBothLocales(t *testing.T) {
	var presets []struct {
		Key string          `json:"key"`
		Set json.RawMessage `json:"set"`
	}
	if err := json.Unmarshal([]byte(readUI(t, "models/strategyPresets.json")), &presets); err != nil {
		t.Fatal(err)
	}
	if len(presets) == 0 {
		t.Fatal("no strategy presets")
	}

	discovered := map[string]config.SetConfig{}
	for _, p := range discovery.GetPhase1Presets() {
		discovered[p.Name] = p.Config
	}
	for _, preset := range presets {
		requireKeysInBothLocales(t, []string{"sets.preset.name." + preset.Key, "sets.preset.note." + preset.Key})

		var fields struct {
			TCP           config.TCPConfig           `json:"tcp"`
			Fragmentation config.FragmentationConfig `json:"fragmentation"`
			Faking        config.FakingConfig        `json:"faking"`
		}
		strict := json.NewDecoder(bytes.NewReader(preset.Set))
		strict.DisallowUnknownFields()
		if err := strict.Decode(&fields); err != nil {
			t.Errorf("%s: %v", preset.Key, err)
			continue
		}

		set := config.NewSetConfig()
		if err := json.Unmarshal(preset.Set, &set); err != nil {
			t.Errorf("%s: %v", preset.Key, err)
			continue
		}
		set.Id, set.Enabled, set.Targets.SNIDomains = "a", true, []string{"example.org"}
		before, _ := json.Marshal(set)
		cfg := config.NewConfig()
		cfg.Sets = []*config.SetConfig{&set}
		if err := cfg.Validate(); err != nil {
			t.Errorf("%s: a set with this preset cannot be saved: %v", preset.Key, err)
		}
		if after, _ := json.Marshal(set); !bytes.Equal(before, after) {
			t.Errorf("%s: saving changes the preset, so the editor would not recognize it:\n%s\n%s", preset.Key, before, after)
		}
		if name := map[string]string{"oneByte": "fake-one-byte", "labels": "combo-labels"}[preset.Key]; name != "" {
			found, ok := discovered[name]
			if !ok {
				t.Fatalf("Discovery has no %s preset", name)
			}
			if set.Fragmentation.Strategy != found.Fragmentation.Strategy || set.Faking.Strategy != found.Faking.Strategy ||
				set.Faking.SNIType != found.Faking.SNIType || set.Faking.CustomPayload != found.Faking.CustomPayload ||
				set.Fragmentation.Combo != found.Fragmentation.Combo || !reflect.DeepEqual(set.TCP.WSSize, found.TCP.WSSize) {
				t.Errorf("the preset %s and Discovery's %s are different strategies", preset.Key, name)
			}
		}
	}
	if !strings.Contains(readUI(t, "components/sets/StrategyPreset.tsx"), "sets.preset.name.${key}") {
		t.Error("the preset select does not show the preset names")
	}
}
