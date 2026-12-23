package nfq

import (
	"bytes"
	"slices"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sock"
)

func TestComboSendsASegmentOverTheMTUWithoutItsOverlap(t *testing.T) {
	const mtu, seq, realTTL = 1500, uint32(1_000_000), 64
	payload := buildClientHello("overlap.example.org", 200, 0xAB)
	for _, family := range comboFamilies() {
		checksumValid := sock.TCPChecksumValid
		if family.name == "IPv6" {
			checksumValid = sock.TCPChecksumValidV6
		}
		packet := family.packet(payload, seq)
		pi, _ := family.parse(packet)
		longest := mtu - pi.PayloadStart - 1
		for _, c := range []struct {
			name    string
			overlap int
			want    uint32
		}{
			{"the longest overlap that fits", longest, seq - uint32(longest)},
			{"one byte more", longest + 1, seq},
		} {
			t.Run(c.name+" over "+family.name, func(t *testing.T) {
				cfg := config.NewConfig()
				w := newTestWorker(t, &cfg)
				var pieces []PacketInfo
				w.sock = sock.NewRecordingSender(func(p []byte) {
					info, ok := family.parse(p)
					if !ok {
						t.Fatalf("an injected packet does not parse: %x", p)
					}
					if p[family.ttlAt] != realTTL {
						return
					}
					if !checksumValid(p) {
						t.Fatalf("the piece at %d has a bad TCP checksum", info.Seq0)
					}
					last := info.Seq0+uint32(info.PayloadLen) == seq+uint32(len(payload))
					if psh := p[info.IPHdrLen+13]&0x08 != 0; psh != last {
						t.Fatalf("the piece at %d has PSH %v, want it only on the last one", info.Seq0, psh)
					}
					pieces = append(pieces, info)
				})
				set := overlapTestSet(c.overlap, []byte{0x16, 0x03, 0x03, 0x00, 0x00})
				openComboStream(t, w, family.packet, family.parse, seq)
				family.combo(w, &set, packet, family.dst, false)

				slices.SortFunc(pieces, func(a, b PacketInfo) int { return int(int64(a.Seq0) - int64(b.Seq0)) })
				if len(pieces) < 2 {
					t.Fatalf("combo sent %d pieces, so this test proves nothing", len(pieces))
				}
				if pieces[0].Seq0 != c.want {
					t.Fatalf("the first piece starts at %d, want %d", pieces[0].Seq0, c.want)
				}
				var joined []byte
				for _, p := range pieces {
					joined = append(joined, p.Payload...)
				}
				if got := joined[seq-c.want:]; !bytes.Equal(got, payload) {
					t.Fatalf("the pieces rebuild other bytes than the packet held:\n got %x\nwant %x", got, payload)
				}
			})
		}
	}
}
