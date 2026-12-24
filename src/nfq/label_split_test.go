package nfq

import (
	"bytes"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func labelSplitSet() config.SetConfig {
	set := config.NewSetConfig()
	set.Faking.SNI = false
	set.Fragmentation.Strategy = "combo"
	set.Fragmentation.MiddleSNI = false
	set.Fragmentation.Combo.ExtensionSplit = false
	set.Fragmentation.Combo.LabelSplit = true
	set.Fragmentation.Combo.FirstDelayMs = 1
	set.Fragmentation.Combo.JitterMaxUs = 1
	return set
}

func TestLabelSplitCutsEveryPartOfTheNameButTheLast(t *testing.T) {
	for host, want := range map[string]string{
		"youtubei.googleapis.com": "yout|ubei.googl|eapis.com",
		"i.ytimg.com":             "i|.yti|mg.com",
		"dr.dk":                   "d|r.dk",
		"x.com":                   "x|.com",
		"localhost":               "local|host",
	} {
		hello := buildClientHello(host, 40, 0xAB)
		start, _, ok := locateSNI(hello)
		if !ok {
			t.Fatalf("%s: the test hello has no name", host)
		}
		got, last := "", start
		for _, cut := range GetComboSplitPoints(hello, len(hello), &config.ComboFragConfig{LabelSplit: true}, false) {
			got += string(hello[last:cut]) + "|"
			last = cut
		}
		if got += string(hello[last : start+len(host)]); got != want {
			t.Errorf("%s is cut as %q, want %q", host, got, want)
		}
	}
	if cuts := GetComboSplitPoints(buildClientHelloWithoutSNI(), 200, &config.ComboFragConfig{LabelSplit: true}, false); len(cuts) != 0 {
		t.Errorf("a hello without a name is cut at %v", cuts)
	}
}

func TestNoPieceOfALabelSplitCarriesAWholeLabel(t *testing.T) {
	const seq = uint32(1_000_000)
	for _, tc := range []struct {
		host      string
		middleSNI bool
		pieces    int
	}{
		{"rr4---sn-axq7sn7e.googlevideo.com", false, 4},
		{"i.ytimg.com", true, 5},
	} {
		for _, f := range comboFamilies() {
			t.Run(tc.host+" "+f.name, func(t *testing.T) {
				hello := buildClientHello(tc.host, 200, 0xAB)
				cfg := config.NewConfig()
				w := newTestWorker(t, &cfg)
				sent := captureInjected(t, w)
				set := labelSplitSet()
				set.Fragmentation.MiddleSNI = tc.middleSNI
				f.combo(w, &set, f.packet(hello, seq), f.dst, true)

				joined := make([]byte, len(hello))
				pieces := sent()
				for _, p := range pieces {
					pi, ok := f.parse(p)
					if !ok {
						t.Fatalf("a piece does not parse: %x", p)
					}
					if len(pi.Payload) == 0 {
						t.Error("a piece is empty")
					}
					for _, label := range strings.Split(tc.host, ".")[:2] {
						if len(label) > 1 && bytes.Contains(pi.Payload, []byte(label)) {
							t.Errorf("a piece carries %q whole", label)
						}
					}
					copy(joined[pi.Seq0-seq:], pi.Payload)
				}
				if len(pieces) != tc.pieces {
					t.Errorf("sent %d pieces, want %d", len(pieces), tc.pieces)
				}
				if !bytes.Equal(joined, hello) {
					t.Error("the pieces do not add up to the hello")
				}
			})
		}
	}
}
