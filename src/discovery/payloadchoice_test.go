package discovery

import (
	"reflect"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestAPresetIsTestedWithThePayloadAskedForAndKeepsItsOwn(t *testing.T) {
	ds := presetRunSuite(t, 1, "a.example")
	ds.Domain, ds.CheckURL = ds.Domains[0].Domain, ds.Domains[0].CheckURL
	close(ds.finish)
	<-ds.ctx.Done()
	ds.bestPayload = config.FakePayloadDefault2
	ds.customPayloads = []CustomPayload{{Name: "site", Filepath: "captures/site.bin", Data: []byte("hello")}}

	preset := presetByName(t, GetPhase1Presets(), "combo-pastseq")
	own := preset.Config.Faking
	best := own
	ds.applyBestPayload(&best)

	cases := []struct {
		name       string
		got        config.FakingConfig
		sniType    int
		file, data string
	}{
		{"best", best, config.FakePayloadDefault2, "", ""},
		{"built-in", ds.testPresetWithPayload(preset, config.FakePayloadDefault1).Set.Faking, config.FakePayloadDefault1, "", ""},
		{"custom", ds.testPresetWithPayload(preset, customPayloadID(0)).Set.Faking, config.FakePayloadCapture, "captures/site.bin", "hello"},
		{"unknown custom", ds.testPresetWithPayload(preset, customPayloadID(1)).Set.Faking, config.FakePayloadCapture, "", ""},
	}
	for _, tc := range cases {
		if tc.got.SNIType != tc.sniType || tc.got.PayloadFile != tc.file || string(tc.got.PayloadData) != tc.data {
			t.Errorf("%s: sends type %d from %q with %q, want type %d from %q with %q", tc.name, tc.got.SNIType, tc.got.PayloadFile, tc.got.PayloadData, tc.sniType, tc.file, tc.data)
		}
	}
	if !reflect.DeepEqual(preset.Config.Faking, own) {
		t.Error("testing a preset with another payload must not change the preset")
	}
}
