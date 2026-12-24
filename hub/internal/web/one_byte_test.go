package web

import (
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4hub/internal/testkit"
)

func setWithCustomFake(payload, lengthMode string) config.SetConfig {
	set := testkit.SampleSet("Custom fake", "example.org")
	set.Faking.SNI = true
	set.Faking.SNIType = config.FakePayloadCustom
	set.Faking.CustomPayload = payload
	set.Faking.FakeLenMode = lengthMode
	return set
}

func TestOneByteFakeIsDescribedByItsByte(t *testing.T) {
	for name, tc := range map[string]struct {
		payload, lengthMode, code string
		unreadable                bool
	}{
		"one byte":                             {payload: "\x16", code: "one_byte"},
		"one byte repeated to the real length": {payload: "\x16", lengthMode: "match", code: "custom", unreadable: true},
		"another single byte":                  {payload: "\x17", code: "custom", unreadable: true},
		"a longer payload":                     {payload: "\x16\x03\x01", code: "custom", unreadable: true},
	} {
		set := setWithCustomFake(tc.payload, tc.lengthMode)
		fake := termOf(Techniques(&set, nil), TechFake)
		if fake == nil || fake.Params["payload"] != tc.code {
			t.Errorf("%s: want the payload code %q, got %+v", name, tc.code, fake)
		}
		names := EmittedNames(&set, nil)
		if unreadable := len(names) == 1 && names[0].Unreadable; unreadable != tc.unreadable || (!tc.unreadable && len(names) != 0) {
			t.Errorf("%s: want an unreadable name %v, got %+v", name, tc.unreadable, names)
		}
	}
}

func TestLabelSplitIsListedOnlyForCombo(t *testing.T) {
	for strategy, listed := range map[string]bool{"combo": true, "disorder": false} {
		set := testkit.SampleSet("Label split", "example.org")
		set.Fragmentation.Strategy = strategy
		set.Fragmentation.Combo.LabelSplit = true
		frag := termOf(Techniques(&set, nil), TechFrag)
		if frag == nil || (frag.Params["label_split"] == true) != listed {
			t.Errorf("%s: want the label split listed %v, got %+v", strategy, listed, frag)
		}
	}
}

func TestSharedOneByteSetShowsItsPayloadInTheConsole(t *testing.T) {
	f := newFixture(t, password)
	id, _ := f.shareAs(testkit.Identity(t), setWithCustomFake("\x16", ""), authorAddress)

	entry := entryOf(f.setsView().Pending, id, 1)
	if entry == nil {
		t.Fatal("the shared set is not in the queue")
	}
	fake := termOf(entry.Strategy, TechFake)
	if fake == nil || fake.Params["payload"] != "one_byte" || len(entry.Emitted) != 0 {
		t.Errorf("the queue entry must describe the byte and list no server name: %+v, %+v", fake, entry.Emitted)
	}
}
