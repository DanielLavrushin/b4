package nfq

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func ipidReporterSet() config.SetConfig {
	set := config.NewSetConfig()
	set.Fragmentation.Strategy = "combo"
	set.Fragmentation.MiddleSNI = true
	set.Fragmentation.ReverseOrder = true
	set.Fragmentation.Combo.FirstByteSplit = true
	set.Fragmentation.Combo.ExtensionSplit = true
	set.Fragmentation.Combo.ShuffleMode = "full"
	set.Fragmentation.Combo.FirstDelayMs = 1
	set.Fragmentation.Combo.JitterMaxUs = 1
	set.Fragmentation.SeqOverlapLength = 681
	set.Fragmentation.SeqOverlapBytes = []byte{0x16, 0x03, 0x03, 0x00, 0x00}
	set.Faking.SNI = true
	set.Faking.Strategy = "pastseq"
	set.Faking.SeqOffset = 10000
	set.Faking.SNISeqLength = 1
	set.Faking.SNIType = config.FakePayloadSTUN
	set.Faking.TTL = 7
	return set
}

func isRealSegment(p, stream []byte, seq uint32, realTTL byte, frag *config.FragmentationConfig) bool {
	pi, ok := ExtractPacketInfoV4(p)
	if !ok || pi.PayloadLen == 0 || p[8] != realTTL || !rfc1071TCPChecksumValid(p) {
		return false
	}
	for _, ovl := range []int{0, frag.SeqOverlapLength} {
		if ovl > pi.PayloadLen || (ovl > 0 && len(frag.SeqOverlapBytes) == 0) {
			continue
		}
		start := int64(pi.Seq0) + int64(ovl) - int64(seq)
		end := int64(pi.Seq0) + int64(pi.PayloadLen) - int64(seq)
		if start < 0 || end > int64(len(stream)) {
			continue
		}
		prefix := true
		for i := 0; i < ovl; i++ {
			prefix = prefix && pi.Payload[i] == frag.SeqOverlapBytes[i%len(frag.SeqOverlapBytes)]
		}
		if prefix && bytes.Equal(pi.Payload[ovl:], stream[start:end]) {
			return true
		}
	}
	return false
}

func TestNoFakeSharesAnIPIDWithARealPacket(t *testing.T) {
	const seq, realTTL = uint32(1_000_000), 64
	for _, tc := range []struct {
		name string
		set  func() config.SetConfig
	}{
		{"combo with an overlap fake, the set of the report", ipidReporterSet},
		{"combo with a decoy, a fake before every segment and twenty fake hellos", func() config.SetConfig {
			set := ipidReporterSet()
			set.Fragmentation.Combo.DecoyEnabled = true
			set.Fragmentation.Combo.FakePerSegment = true
			set.Fragmentation.Combo.FakePerSegCount = 3
			set.Faking.SNISeqLength = 20
			return set
		}},
		{"disorder with a fake before every segment", func() config.SetConfig {
			set := ipidReporterSet()
			set.Fragmentation.Strategy = "disorder"
			set.Fragmentation.SeqOverlapLength = 3
			set.Fragmentation.Disorder.FakePerSegment = true
			set.Fragmentation.Disorder.FakePerSegCount = 2
			set.Fragmentation.Disorder.MinJitterUs = 1
			set.Fragmentation.Disorder.MaxJitterUs = 2
			return set
		}},
		{"OOB", func() config.SetConfig {
			set := ipidReporterSet()
			set.Fragmentation.Strategy = "oob"
			return set
		}},
		{"TCP split with desync combo, post-desync and oscillating windows", func() config.SetConfig {
			set := ipidReporterSet()
			set.Fragmentation.Strategy = "tcp"
			set.TCP.Desync.Mode = "combo"
			set.TCP.Desync.PostDesync = true
			set.TCP.Win.Mode = "oscillate"
			return set
		}},
		{"TCP split with the full desync sequence and zero windows", func() config.SetConfig {
			set := ipidReporterSet()
			set.Fragmentation.Strategy = "tcp"
			set.TCP.Desync.Mode = "full"
			set.TCP.Win.Mode = "zero"
			return set
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hello := buildClientHello("rr1---sn-test.googlevideo.com", 1900, 0xAB)
			dst := net.IPv4(1, 2, 3, 4)
			for run := 0; run < 10; run++ {
				firstID, secondID := uint16(5572), uint16(5573)
				if run%2 == 1 {
					firstID, secondID = 0, 0
				}
				cfg := config.NewConfig()
				w := newTestWorker(t, &cfg)
				sent := captureInjected(t, w)
				set := tc.set()
				openComboStream(t, w, makeV4TCPPacket, ExtractPacketInfoV4, seq)
				p1 := makeV4TCPPacket(hello[:1400], seq)
				binary.BigEndian.PutUint16(p1[4:6], firstID)
				p2 := makeV4TCPPacket(hello[1400:], seq+1400)
				binary.BigEndian.PutUint16(p2[4:6], secondID)
				w.dropAndInjectTCP(&set, p1, dst, true)
				w.dropAndInjectTCP(&set, p2, dst, true)

				real := map[uint16]bool{firstID: true, secondID: true}
				var fakes [][]byte
				lowTTL := 0
				for _, p := range sent() {
					if isRealSegment(p, hello, seq, realTTL, &set.Fragmentation) {
						real[binary.BigEndian.Uint16(p[4:6])] = true
						continue
					}
					fakes = append(fakes, p)
					if p[8] != realTTL {
						lowTTL++
					}
				}
				if lowTTL == 0 {
					t.Fatal("no low-TTL fake went out, so this test proves nothing")
				}
				for _, f := range fakes {
					if id := binary.BigEndian.Uint16(f[4:6]); real[id] {
						pi, _ := ExtractPacketInfoV4(f)
						t.Fatalf("run %d: a fake (TTL %d, flags 0x%02x, %d bytes) carries IP ID %d, the ID of a real packet of the same connection", run, f[8], f[pi.IPHdrLen+13], pi.PayloadLen, id)
					}
				}
			}
		})
	}
}

func TestAFakeSYNNeverCarriesTheIPIDOfTheRealSYN(t *testing.T) {
	const synID = uint16(5571)
	dst := net.IPv4(1, 2, 3, 4)
	for _, tc := range []struct {
		name string
		send func(*Worker, *config.SetConfig, []byte, int)
	}{
		{"fake SYN", func(w *Worker, set *config.SetConfig, syn []byte, ihl int) { w.sendFakeSyn(set, syn, ihl, 20) }},
		{"fake SYN with a TCP MD5 option", func(w *Worker, set *config.SetConfig, syn []byte, ihl int) {
			w.sendFakeSynWithMD5(set, syn, ihl, dst)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.NewConfig()
			w := newTestWorker(t, &cfg)
			sent := captureInjected(t, w)
			set := ipidReporterSet()
			syn, ihl := comboSyn(t, makeV4TCPPacket, ExtractPacketInfoV4, 999_999)
			binary.BigEndian.PutUint16(syn[4:6], synID)
			tc.send(w, &set, syn, ihl)
			fakes := sent()
			if len(fakes) == 0 {
				t.Fatal("no fake SYN went out, so this test proves nothing")
			}
			for _, f := range fakes {
				if id := binary.BigEndian.Uint16(f[4:6]); min(id-synID, synID-id) < 1000 {
					t.Fatalf("a fake SYN (TTL %d) carries IP ID %d, which the real SYN (%d) or the client's next packets carry too", f[8], id, synID)
				}
			}
		})
	}
}
