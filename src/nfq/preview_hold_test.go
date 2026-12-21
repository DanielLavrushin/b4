package nfq

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sock"
)

type previewCase struct {
	name string
	mod  func(*config.SetConfig)
}

func previewFixedCases() []previewCase {
	cases := []previewCase{
		{"default", nil},
		{"syn fakes", func(s *config.SetConfig) {
			s.TCP.SynFake, s.TCP.SynFakeLen, s.Faking.TCPMD5, s.TCP.DropSACK = true, 64, true, true
		}},
		{"overlap", func(s *config.SetConfig) {
			s.Fragmentation.SeqOverlapPattern, s.Fragmentation.SeqOverlapLength = []string{"0x16", "0x03", "0x01"}, 8
		}},
		{"overlap in disorder", func(s *config.SetConfig) {
			s.Fragmentation.Strategy, s.Fragmentation.Disorder.ShuffleMode = "disorder", "reverse"
			s.Fragmentation.SeqOverlapPattern, s.Fragmentation.SeqOverlapLength = []string{"0x16", "0x03", "0x01"}, 8
		}},
		{"decoy", func(s *config.SetConfig) { s.Fragmentation.Combo.DecoyEnabled = true }},
		{"reverse order", func(s *config.SetConfig) { s.Fragmentation.Strategy, s.Fragmentation.ReverseOrder = "tcp", true }},
		{"coalesce", func(s *config.SetConfig) { s.UDP.Mode = config.UDPModeCoalesce }},
		{"window size", func(s *config.SetConfig) { s.TCP.WSSize.Enabled, s.TCP.WSSize.Window = true, 1 }},
	}
	for _, strategy := range []string{"tcp", "ip", "tls", "oob", "disorder", "extsplit", "firstbyte", "hybrid", config.ConfigNone} {
		cases = append(cases, previewCase{"method " + strategy, func(s *config.SetConfig) { s.Fragmentation.Strategy = strategy }})
		cases = append(cases, previewCase{"method " + strategy + " away from the name", func(s *config.SetConfig) {
			s.Fragmentation.Strategy, s.Fragmentation.MiddleSNI = strategy, false
		}})
	}
	for _, mode := range []string{"duplicate", "grease", "padding", "advanced"} {
		cases = append(cases, previewCase{"mutation " + mode, func(s *config.SetConfig) { previewMutate(s, mode) }})
	}
	for _, mode := range []string{"oscillate", "zero", "escalate"} {
		cases = append(cases, previewCase{"window " + mode, func(s *config.SetConfig) { s.TCP.Win.Mode = mode }})
	}
	for _, mode := range []string{"rst", "fin", "full"} {
		cases = append(cases, previewCase{"desync " + mode, func(s *config.SetConfig) {
			s.TCP.Desync.Mode, s.TCP.Desync.Count, s.TCP.Desync.PostDesync = mode, 3, true
		}})
	}
	for _, strategy := range []string{"ttl", "pastseq", "timestamp", "tcp_check", "md5sum"} {
		cases = append(cases, previewCase{"fake " + strategy, func(s *config.SetConfig) { s.Faking.Strategy, s.Faking.SNISeqLength = strategy, 3 }})
	}
	return cases
}

func previewRandomCases() []previewCase {
	return []previewCase{
		{"cut range", func(s *config.SetConfig) {
			s.Fragmentation.Strategy, s.Fragmentation.MiddleSNI = "tcp", false
			s.Fragmentation.SNIPosition, s.Fragmentation.SNIPositionMax = 1, 400
		}},
		{"oob range", func(s *config.SetConfig) {
			s.Fragmentation.Strategy, s.Fragmentation.MiddleSNI = "oob", false
			s.Fragmentation.OOBPosition, s.Fragmentation.OOBPositionMax = 1, 400
		}},
		{"tls record range", func(s *config.SetConfig) {
			s.Fragmentation.Strategy, s.Fragmentation.MiddleSNI = "tls", false
			s.Fragmentation.TLSRecordPosition, s.Fragmentation.TLSRecordPositionMax = 1, 400
		}},
		{"delay range", func(s *config.SetConfig) {
			s.Fragmentation.Strategy, s.TCP.Seg2Delay, s.TCP.Seg2DelayMax = "tcp", 1, 400
		}},
		{"udp delay range", func(s *config.SetConfig) { s.UDP.Seg2Delay, s.UDP.Seg2DelayMax = 1, 400 }},
		{"combo full shuffle", func(s *config.SetConfig) { s.Fragmentation.Combo.ShuffleMode = "full" }},
		{"combo middle shuffle", func(s *config.SetConfig) { s.Fragmentation.Combo.ShuffleMode = "middle" }},
		{"combo delays", func(s *config.SetConfig) {
			s.Fragmentation.Combo.FirstDelayMs, s.Fragmentation.Combo.FirstDelayMsMax = 10, 300
			s.Fragmentation.Combo.JitterMaxUs, s.Fragmentation.Combo.JitterMaxUsMax = 100, 9000
		}},
		{"combo fakes", func(s *config.SetConfig) {
			s.Fragmentation.SeqOverlapPattern, s.Fragmentation.Combo.FakePerSegment = []string{"0x16"}, true
			s.Fragmentation.Combo.FakePerSegCount, s.Fragmentation.Combo.FakePerSegCountMax = 1, 9
		}},
		{"disorder full shuffle", func(s *config.SetConfig) {
			s.Fragmentation.Strategy, s.Fragmentation.Disorder.ShuffleMode = "disorder", "full"
		}},
		{"disorder fakes", func(s *config.SetConfig) {
			s.Fragmentation.Strategy, s.Fragmentation.Disorder.FakePerSegment = "disorder", true
			s.Fragmentation.SeqOverlapPattern = []string{"0x16"}
			s.Fragmentation.Disorder.FakePerSegCount, s.Fragmentation.Disorder.FakePerSegCountMax = 1, 9
		}},
		{"method pool", func(s *config.SetConfig) {
			s.Fragmentation.StrategyPool = []string{"tcp", "ip", "oob", "firstbyte", config.ConfigNone}
		}},
		{"random windows", func(s *config.SetConfig) { s.TCP.Win.Mode = "random" }},
		{"desync ack", func(s *config.SetConfig) { s.TCP.Desync.Mode, s.TCP.Desync.Count = "ack", 3 }},
		{"desync combo", func(s *config.SetConfig) { s.TCP.Desync.Mode = "combo" }},
		{"random fake position", func(s *config.SetConfig) {
			s.Faking.Strategy, s.Faking.SeqOffset, s.Faking.SNISeqLength = "randseq", 0, 3
		}},
		{"mutation reorder", func(s *config.SetConfig) { previewMutate(s, "reorder") }},
		{"mutation full", func(s *config.SetConfig) { previewMutate(s, "full") }},
	}
}

func previewMutate(s *config.SetConfig, mode string) {
	m := &s.Faking.SNIMutation
	m.Mode, m.GreaseCount, m.PaddingSize, m.FakeExtCount, m.FakeSNIs = mode, 3, 64, 4, []string{"ya.ru", "vk.com"}
}

func previewJSON(t *testing.T, c previewCase, seed int64) string {
	t.Helper()
	set := previewAddressSet(c.mod)
	set.UDP.DPortFilter, set.UDPPortRanges = "443,5000", config.ParsePortRanges("443,5000")
	out, err := json.Marshal(RunPreview(&set, previewHello(t), PreviewOptions{Seed: seed}))
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestPreviewHoldsADraw(t *testing.T) {
	for _, c := range append(previewFixedCases(), previewRandomCases()...) {
		t.Run(c.name, func(t *testing.T) {
			first := previewJSON(t, c, 7)
			for range 4 {
				if again := previewJSON(t, c, 7); again != first {
					t.Fatalf("the same draw came out differently\nfirst: %s\nagain: %s", first, again)
				}
			}
		})
	}
}

func TestPreviewDrawsAgain(t *testing.T) {
	for _, c := range previewRandomCases() {
		t.Run(c.name, func(t *testing.T) {
			seen := map[string]bool{}
			for seed := int64(1); seed <= 20; seed++ {
				seen[previewJSON(t, c, seed)] = true
			}
			if len(seen) < 2 {
				t.Errorf("20 draws came out the same: %v", seen)
			}
		})
	}
}

func TestPreviewHoldsADrawAcrossAnEdit(t *testing.T) {
	edits := []previewCase{
		{"fake TTL", func(s *config.SetConfig) { s.Faking.TTL = 3 }},
		{"fake count", func(s *config.SetConfig) { s.Faking.SNISeqLength = 4 }},
		{"another range", func(s *config.SetConfig) { s.Fragmentation.OOBPosition, s.Fragmentation.OOBPositionMax = 2, 90 }},
	}
	pieces := func(mod func(*config.SetConfig)) (cuts []int, gaps []int64) {
		set := previewAddressSet(func(s *config.SetConfig) {
			s.Fragmentation.Strategy, s.Fragmentation.MiddleSNI = "tcp", false
			s.Fragmentation.SNIPosition, s.Fragmentation.SNIPositionMax = 1, 400
			s.TCP.Seg2Delay, s.TCP.Seg2DelayMax = 1, 400
			if mod != nil {
				mod(s)
			}
		})
		for _, p := range RunPreview(&set, previewHello(t), PreviewOptions{Seed: 3}).Hello {
			if p.Step == stepSegment {
				cuts, gaps = append(cuts, p.Seq), append(gaps, p.AtUs)
			}
		}
		return cuts, gaps
	}
	cuts, gaps := pieces(nil)
	if len(cuts) != 2 {
		t.Fatalf("pieces start at %v, want two", cuts)
	}
	for _, e := range edits {
		if c, g := pieces(e.mod); !reflect.DeepEqual(c, cuts) || !reflect.DeepEqual(g, gaps) {
			t.Errorf("%s moved the cut or the delay: %v at %v, want %v at %v", e.name, c, g, cuts, gaps)
		}
	}
}

func TestPreviewSettlesEveryRange(t *testing.T) {
	set := config.NewSetConfig()
	ranges := map[string][2]func() int64{}
	var walk func(path string, v reflect.Value)
	walk = func(path string, v reflect.Value) {
		for i := range v.NumField() {
			f, name := v.Field(i), v.Type().Field(i).Name
			if f.Kind() == reflect.Struct && v.Type().Field(i).IsExported() {
				walk(path+name+".", f)
				continue
			}
			base, ok := strings.CutSuffix(name, "Max")
			if low := v.FieldByName(base); ok && base != "" && low.IsValid() && low.CanInt() && f.CanInt() {
				low.SetInt(2)
				f.SetInt(500)
				ranges[path+name] = [2]func() int64{low.Int, f.Int}
			}
		}
	}
	walk("", reflect.ValueOf(&set).Elem())
	if len(ranges) < 9 {
		t.Fatalf("found only %d ranges: %v", len(ranges), ranges)
	}
	settled := previewSettled(&set, 5)
	value := func(path string) int64 {
		v := reflect.ValueOf(settled).Elem()
		for _, name := range strings.Split(path, ".") {
			v = v.FieldByName(name)
		}
		return v.Int()
	}
	for path := range ranges {
		low, high := value(strings.TrimSuffix(path, "Max")), value(path)
		if high != 0 || low < 2 || low > 500 {
			t.Errorf("%s: settled to %d with a maximum of %d, want one value from 2 to 500 and no maximum", path, low, high)
		}
	}
	if set.TCP.Seg2DelayMax != 500 {
		t.Error("settling changed the caller's set")
	}
}

func TestPreviewSettledPoolStaysAPool(t *testing.T) {
	set := previewAddressSet(func(s *config.SetConfig) {
		s.Faking.SNI, s.Fragmentation.Strategy = false, config.ConfigNone
		s.Fragmentation.StrategyPool = []string{config.ConfigNone}
	})
	random, held := RunPreview(&set, previewHello(t), PreviewOptions{}), RunPreview(&set, previewHello(t), PreviewOptions{Seed: 1})
	if held.Untouched != random.Untouched || held.Strategy != random.Strategy {
		t.Errorf("held draw untouched=%v method %q, want %v and %q", held.Untouched, held.Strategy, random.Untouched, random.Strategy)
	}
}

func TestPreviewNameMatchesTheBytesOfEachPiece(t *testing.T) {
	for _, c := range append(previewFixedCases(), previewRandomCases()...) {
		t.Run(c.name, func(t *testing.T) {
			set := previewAddressSet(c.mod)
			if set.Fragmentation.Strategy == config.ConfigNone {
				t.Skip("one packet")
			}
			w := newTestWorker(t, &config.Config{})
			rec := &previewRecorder{}
			var raws [][]byte
			var steps []string
			w.onStep, w.clock = rec.onStep, func(time.Duration) {}
			w.sock = sock.NewRecordingSender(func(pkt []byte) {
				raws, steps = append(raws, bytes.Clone(pkt)), append(steps, rec.step)
			})
			w.streams.Open(previewSynPacket(), 20, time.Now())
			if burst := w.injectTCP(&set, previewDataPacket(previewHello(t)), previewDst, true); burst != nil {
				burst()
			}
			var p Preview
			p.describeHello(rec.real)
			if p.SNI == "" || p.SNIEnd-p.SNIStart != len(p.SNI) {
				t.Fatalf("name %q at %d-%d", p.SNI, p.SNIStart, p.SNIEnd)
			}
			seen := make([]bool, len(p.SNI))
			for i, raw := range raws {
				d := describePreviewPacket(raw, steps[i], 0, rec.real)
				if d.Step != stepSegment {
					continue
				}
				if d.Overlap > 0 {
					d.Overlap = min(set.Fragmentation.SeqOverlapLength, d.Len)
				}
				data := raw[len(raw)-d.Len:]
				for at := max(d.Seq+d.Overlap, p.SNIStart); at < min(d.Seq+d.Len, p.SNIEnd); at++ {
					if data[at-d.Seq] != p.SNI[at-p.SNIStart] {
						t.Fatalf("byte %d of the hello is %q on the wire and %q in the name, packet %+v", at, data[at-d.Seq], p.SNI[at-p.SNIStart], d)
					}
					seen[at-p.SNIStart] = true
				}
			}
			for i, ok := range seen {
				if !ok {
					t.Errorf("no piece carries letter %d of %q", i, p.SNI)
				}
			}
		})
	}
}

func TestPreviewSynChangesTellsWhenTheAddressMatters(t *testing.T) {
	cases := append(previewFixedCases(), previewRandomCases()...)
	cases = append(cases,
		previewCase{"syn fake", func(s *config.SetConfig) { s.TCP.SynFake = true }},
		previewCase{"md5 syn", func(s *config.SetConfig) { s.Faking.TCPMD5 = true }},
		previewCase{"md5 syn without a method", func(s *config.SetConfig) { s.Faking.TCPMD5, s.Fragmentation.Strategy = true, config.ConfigNone }},
		previewCase{"drop sack", func(s *config.SetConfig) { s.TCP.DropSACK = true }},
		previewCase{"duplicate", func(s *config.SetConfig) { s.TCP.Duplicate.Enabled, s.TCP.Duplicate.Count = true, 3 }},
		previewCase{"duplicate without copies", func(s *config.SetConfig) { s.TCP.Duplicate.Enabled, s.TCP.Duplicate.Count = true, 0 }},
		previewCase{"window size on a set that duplicates", func(s *config.SetConfig) {
			s.TCP.WSSize.Enabled, s.TCP.WSSize.Window = true, 1
			s.TCP.Duplicate.Enabled, s.TCP.Duplicate.Count = true, 0
		}},
	)
	for scale := 1; scale <= config.MaxWSSizeScale; scale++ {
		cases = append(cases, previewCase{fmt.Sprintf("window scale down to %d", scale), func(s *config.SetConfig) {
			s.TCP.WSSize.Enabled, s.TCP.WSSize.Window, s.TCP.WSSize.Scale = true, 0, scale
		}})
	}
	cases = append(cases, previewCase{"window scale removed", func(s *config.SetConfig) {
		s.TCP.WSSize.Enabled, s.TCP.WSSize.Window, s.TCP.WSSize.StripScale = true, 0, true
	}}, previewCase{"window the SYN already has", func(s *config.SetConfig) {
		s.TCP.WSSize.Enabled, s.TCP.WSSize.Window, s.TCP.WSSize.Scale = true, 64240, 0
	}})
	matters := 0
	for _, c := range cases {
		for _, tun := range []bool{false, true} {
			t.Run(c.name, func(t *testing.T) {
				draw := func(domainOnly, known bool) *Preview {
					set := previewAddressSet(c.mod)
					set.Targets.IPs, set.Targets.IpsToMatch, set.Targets.SNIDomains = nil, nil, []string{"youtube.com"}
					set.Targets.DomainOnly = domainOnly
					return RunPreview(&set, previewHello(t), PreviewOptions{AddressKnown: known, TUN: tun, Seed: 7})
				}
				same := func(a, b *Preview) bool {
					return reflect.DeepEqual(a.Syn, b.Syn) && reflect.DeepEqual(a.Hello, b.Hello)
				}
				never, known, unknown := draw(true, true), draw(false, true), draw(false, false)
				if never.SynMatch != SynMatchNever || known.SynMatch != SynMatchKnown {
					t.Fatalf("SYN match %q for domain-only matching and %q without it", never.SynMatch, known.SynMatch)
				}
				if known.SynChanges {
					matters++
				}
				if differ := !same(never, known); differ != known.SynChanges {
					t.Errorf("syn_changes=%v (TUN %v), but matching at the SYN changes the packets: %v", known.SynChanges, tun, differ)
				}
				if !same(never, unknown) {
					t.Errorf("an address the set does not know (TUN %v) is not drawn like a connection matched at its ClientHello", tun)
				}
				if !known.SynMatched || unknown.SynMatched == known.SynChanges {
					t.Errorf("syn_matched %v for a known and %v for an unknown address with syn_changes=%v", known.SynMatched, unknown.SynMatched, known.SynChanges)
				}
			})
		}
	}
	if matters < 8 {
		t.Errorf("the address matters in %d cases, the matrix does not cover the settings that act at the SYN", matters)
	}
}

func TestPreviewHoldKeepsEverySequenceNumberThatIsNotRandom(t *testing.T) {
	cases := append(previewFixedCases(), previewCase{"random fakes with an offset", func(s *config.SetConfig) {
		s.Faking.Strategy, s.Faking.SeqOffset, s.Faking.SNISeqLength = "randseq", 5000, 3
	}}, previewCase{"old fakes without an offset", func(s *config.SetConfig) {
		s.Faking.Strategy, s.Faking.SeqOffset = "pastseq", 0
	}})
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := previewAddressSet(c.mod)
			held, live := RunPreview(&set, previewHello(t), PreviewOptions{Seed: 7}), RunPreview(&set, previewHello(t), PreviewOptions{})
			at := func(pkts []PreviewPacket) (out []string) {
				for _, p := range pkts {
					if p.Step != stepShadow {
						out = append(out, fmt.Sprintf("%s %d+%d", p.Step, p.Seq, p.Len))
					}
				}
				slices.Sort(out)
				return out
			}
			if a, b := at(held.Hello), at(live.Hello); !slices.Equal(a, b) {
				t.Errorf("the held drawing puts packets elsewhere\nheld: %v\nlive: %v", a, b)
			}
		})
	}
}

func TestPreviewDrawsEveryRangeOnItsOwnUpToItsMaximum(t *testing.T) {
	cut := func(seed int64, mod func(*config.SetConfig)) int {
		set := previewAddressSet(func(s *config.SetConfig) {
			s.Fragmentation.Strategy, s.Fragmentation.MiddleSNI = "tcp", false
			s.Fragmentation.SNIPosition, s.Fragmentation.SNIPositionMax = 1, 400
			mod(s)
		})
		return previewSettled(&set, seed).Fragmentation.SNIPosition
	}
	seen, together := map[int]bool{}, 0
	for seed := int64(1); seed <= 40; seed++ {
		alone := cut(seed, func(*config.SetConfig) {})
		if with := cut(seed, func(s *config.SetConfig) { s.UDP.Seg2Delay, s.UDP.Seg2DelayMax = 1, 400 }); with != alone {
			t.Errorf("seed %d: a UDP delay range moves the TCP cut from %d to %d", seed, alone, with)
		}
		pair := previewAddressSet(func(s *config.SetConfig) {
			s.TCP.Seg2Delay, s.TCP.Seg2DelayMax, s.UDP.Seg2Delay, s.UDP.Seg2DelayMax = 1, 400, 1, 400
		})
		if c := previewSettled(&pair, seed); c.TCP.Seg2Delay == c.UDP.Seg2Delay {
			together++
		}
		seen[cut(seed, func(s *config.SetConfig) { s.Fragmentation.SNIPositionMax = 2 })] = true
	}
	if together > 5 {
		t.Errorf("two ranges give the same value for %d of 40 seeds", together)
	}
	if !seen[1] || !seen[2] || len(seen) != 2 {
		t.Errorf("a range of 1 to 2 gives %v, want both ends and nothing else", seen)
	}
}

func TestPreviewFakeNameStartsWhereItsLettersAre(t *testing.T) {
	set := previewAddressSet(nil)
	for _, p := range RunPreview(&set, previewHello(t), PreviewOptions{}).Hello {
		if p.Step != stepFakeHello {
			continue
		}
		field := p.Layout[slices.IndexFunc(p.Layout, func(f PreviewField) bool { return f.Name == "server_name" })]
		if p.SNI == "" || p.SNIStart != field.Start+9 || p.SNIStart+len(p.SNI) != field.End {
			t.Errorf("fake name %q at %d, its field runs from %d to %d", p.SNI, p.SNIStart, field.Start, field.End)
		}
		return
	}
	t.Error("no fake ClientHello drawn")
}

func TestPreviewQUICNamesTheHost(t *testing.T) {
	set := previewAddressSet(nil)
	for _, mode := range []string{config.UDPModeFake, config.UDPModeCoalesce} {
		set.UDP.Mode = mode
		q := RunPreview(&set, previewHello(t), PreviewOptions{}).QUIC
		if q.SNI != "www.youtube.com" || q.SNIEnd-q.SNIStart != len(q.SNI) {
			t.Errorf("%s: name %q at %d-%d", mode, q.SNI, q.SNIStart, q.SNIEnd)
		}
	}
}
