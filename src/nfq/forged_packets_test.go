package nfq

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sock"
)

func recordWire(t *testing.T, original []byte, send func(w *Worker)) (events []string, packets [][]byte) {
	t.Helper()
	cfg := config.NewConfig()
	w := newTestWorker(t, &cfg)
	w.clock = func(d time.Duration) { events = append(events, d.String()) }
	w.sock = sock.NewRecordingSender(func(p []byte) {
		events = append(events, describeWirePacket(original, p))
		packets = append(packets, p)
	})
	send(w)
	return events, packets
}

func describeWirePacket(original, p []byte) string {
	l3 := checksumHoleL3(p[0] >> 4)
	ttl, lengthFits := p[7], int(binary.BigEndian.Uint16(p[4:6])) == len(p)-l3
	if p[0]>>4 == IPv4 {
		ttl, lengthFits = p[8], int(binary.BigEndian.Uint16(p[2:4])) == len(p) && ipv4HeaderChecksumValid(p[:l3])
	}
	if !lengthFits {
		return "broken IP header"
	}
	checksum := "wrong"
	flipped := bytes.Clone(p)
	flipped[l3+16] ^= 0xFF
	if rfc1071TCPChecksumValid(p) {
		checksum = "good"
	} else if rfc1071TCPChecksumValid(flipped) {
		checksum = "flipped"
	}
	moved := func(at int) int32 {
		return int32(binary.BigEndian.Uint32(p[l3+at:]) - binary.BigEndian.Uint32(original[l3+at:]))
	}
	ack := "none"
	if binary.BigEndian.Uint32(p[l3+8:]) != 0 {
		ack = fmt.Sprintf("%+d", moved(8))
	}
	return fmt.Sprintf("%02x seq%+d ack %s ttl %d data %d %s", p[l3+13], moved(4), ack, ttl, len(p)-l3-int(p[l3+12]>>4)*4, checksum)
}

func onlyPackets(events []string) []string {
	return slices.DeleteFunc(slices.Clone(events), func(e string) bool { return !strings.Contains(e, " ") })
}

func TestDesyncFakesKeepTheirFlagsSequenceTTLAndFlippedChecksum(t *testing.T) {
	full := []string{
		"02 seq-100000 ack +0 ttl 7 data 0 flipped",
		"04 seq+0 ack +0 ttl 7 data 0 flipped",
		"04 seq+100 ack +0 ttl 7 data 0 flipped",
		"04 seq+200 ack +0 ttl 7 data 0 flipped",
		"18 seq+0 ack +0 ttl 7 data 0 flipped",
		"39 seq+0 ack +0 ttl 7 data 0 flipped",
	}
	for _, tc := range []struct {
		mode   string
		v4, v6 []string
	}{
		{mode: "rst", v4: []string{
			"04 seq-10000 ack none ttl 7 data 0 flipped",
			"14 seq+0 ack +0 ttl 7 data 0 flipped",
			"04 seq+10000 ack none ttl 7 data 0 flipped",
			"14 seq+15000 ack +0 ttl 7 data 0 flipped",
		}},
		{mode: "fin", v4: []string{
			"11 seq-50000 ack +0 ttl 7 data 0 flipped",
			"11 seq-60000 ack +0 ttl 7 data 0 flipped",
			"11 seq-70000 ack +0 ttl 7 data 0 flipped",
			"11 seq-80000 ack +0 ttl 7 data 0 flipped",
		}},
		{mode: "ack", v4: []string{
			"10 random seq ack +100000 ttl 7 data 0 flipped",
			"10 random seq ack +200000 ttl 6 data 0 flipped",
			"10 random seq ack +300000 ttl 5 data 0 flipped",
			"10 random seq ack +400000 ttl 4 data 0 flipped",
		}},
		{mode: "combo", v4: []string{
			"04 seq-10000 ack none ttl 7 data 0 flipped",
			"11 seq-50000 ack +0 ttl 7 data 0 flipped",
			"10 random seq ack +100000 ttl 7 data 0 flipped",
			"10 random seq ack +200000 ttl 6 data 0 flipped",
		}},
		{mode: "full", v4: full, v6: full[:4]},
		{mode: "post", v4: []string{
			"04 seq+0 ack +0 ttl 7 data 0 flipped",
			"14 seq+50 ack +0 ttl 7 data 0 flipped",
			"11 seq+51 ack +0 ttl 7 data 0 flipped",
			"04 seq-10000 ack +0 ttl 7 data 0 flipped",
			"14 seq+100000 ack +0 ttl 7 data 0 flipped",
		}, v6: []string{
			"14 seq+50 ack +0 ttl 7 data 0 flipped",
		}},
	} {
		for _, ver := range []byte{IPv4, IPv6} {
			t.Run(fmt.Sprintf("%s/v%d", tc.mode, ver), func(t *testing.T) {
				set := config.NewSetConfig()
				set.TCP.Desync.Mode, set.TCP.Desync.TTL, set.TCP.Desync.Count = tc.mode, 7, 4
				set.Faking.TTL = 7
				original := checksumHoleTCPPacket(ver, 65535, make([]byte, 50))
				dst := checksumHoleDst(original)
				events, _ := recordWire(t, original, func(w *Worker) {
					switch {
					case tc.mode == "post" && ver == IPv4:
						w.sendPostDesyncRST(&set, original, 20, dst)
					case tc.mode == "post":
						w.sendPostDesyncRSTv6(&set, original, dst)
					case ver == IPv4:
						w.ExecuteDesyncIPv4(&set, original, dst)
					default:
						w.ExecuteDesyncIPv6(&set, original, dst)
					}
				})

				got := onlyPackets(events)
				for i, e := range got {
					if strings.HasPrefix(e, "10 seq") {
						got[i] = "10 random seq " + e[strings.Index(e, "ack"):]
					}
				}
				want := tc.v4
				if ver == IPv6 && tc.v6 != nil {
					want = tc.v6
				}
				if !slices.Equal(got, want) {
					t.Fatalf("sent\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
				}
			})
		}
	}
}

func TestAFakeSynMovesItsSequenceAndCutsItsPayloadAsTheSetAsks(t *testing.T) {
	for _, tc := range []struct {
		strategy         string
		isn              uint32
		offset           int32
		synTTL           uint8
		fakeLen          int
		want             string
		timestampOlderBy uint32
	}{
		{strategy: "ttl", isn: 1_000_000, want: "02 seq+0 ack none ttl 7 data 0 flipped"},
		{strategy: "ttl", isn: 1_000_000, synTTL: 9, fakeLen: 100, want: "02 seq+0 ack none ttl 9 data 100 flipped"},
		{strategy: "ttl", isn: 1_000_000, fakeLen: 1400, want: "02 seq+0 ack none ttl 7 data 1200 flipped"},
		{strategy: "randseq", isn: 1_000_000, want: "02 seq+100000 ack none ttl 7 data 0 flipped"},
		{strategy: "randseq", isn: 1_000_000, offset: 500, want: "02 seq+500 ack none ttl 7 data 0 flipped"},
		{strategy: "pastseq", isn: 1_000_000, want: "02 seq-10000 ack none ttl 7 data 0 flipped"},
		{strategy: "pastseq", isn: 1_000_000, offset: 500, want: "02 seq-500 ack none ttl 7 data 0 flipped"},
		{strategy: "pastseq", isn: 10_000, want: "02 seq+0 ack none ttl 7 data 0 flipped"},
		{strategy: "timestamp", isn: 1_000_000, want: "02 seq+0 ack none ttl 7 data 0 flipped", timestampOlderBy: 600_000},
	} {
		for _, ver := range []byte{IPv4, IPv6} {
			t.Run(fmt.Sprintf("%s offset %d isn %d len %d/v%d", tc.strategy, tc.offset, tc.isn, tc.fakeLen, ver), func(t *testing.T) {
				set := config.NewSetConfig()
				set.Faking.Strategy, set.Faking.SeqOffset, set.Faking.TimestampDecrease = tc.strategy, tc.offset, 0
				set.Faking.SNIType, set.Faking.TTL = config.FakePayloadZero, 7
				set.TCP.SynTTL, set.TCP.SynFakeLen = tc.synTTL, tc.fakeLen
				syn := fastOpenSyn(ver, nil, tc.isn)
				l3 := checksumHoleL3(ver)
				events, packets := recordWire(t, syn, func(w *Worker) {
					if ver == IPv4 {
						w.sendFakeSyn(&set, syn, l3, len(syn)-l3)
					} else {
						w.sendFakeSynV6(&set, syn, l3, len(syn)-l3)
					}
				})

				if !slices.Equal(events, []string{tc.want}) {
					t.Fatalf("sent %q, want %q", events, tc.want)
				}
				timestamp := l3 + 20 + 8
				if older := binary.BigEndian.Uint32(syn[timestamp:]) - binary.BigEndian.Uint32(packets[0][timestamp:]); older != tc.timestampOlderBy {
					t.Fatalf("the fake SYN's timestamp is %d older than the real one, want %d", older, tc.timestampOlderBy)
				}
			})
		}
	}
}

func TestTheIncomingBurstAnswersTheServerWithTheFlagsOfItsMode(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		flags []byte
	}{
		{"reset", []byte{0x04, 0x04}},
		{"fin", []byte{0x01, 0x01}},
		{"desync", []byte{0x04, 0x01, 0x10, 0x04, 0x01, 0x10}},
		{"unknown", nil},
	} {
		for _, ver := range []byte{IPv4, IPv6} {
			t.Run(fmt.Sprintf("%s/v%d", tc.mode, ver), func(t *testing.T) {
				payload := make([]byte, 1024)
				fromServer := checksumHoleTCPPacket(ver, 65535, payload)
				l3, addresses, half := checksumHoleL3(ver), fromServer[12:20], 4
				if ver == IPv6 {
					addresses, half = fromServer[8:40], 16
				}
				copy(addresses, slices.Concat(addresses[half:], addresses[:half]))

				set := config.NewSetConfig()
				in := &set.TCP.Incoming
				in.Mode, in.Min, in.Max, in.FakeCount, in.FakeTTL = tc.mode, 1, 1, 2, 9
				_, packets := recordWire(t, fromServer, func(w *Worker) {
					w.connTracker.RegisterOutgoing("client:443->server:51234", &set, false)
					w.HandleIncoming(&verdictCtx{}, ver, fromServer, l3, addresses[:half], "client", 443, "server", 51234, payload)
				})

				if len(packets) != len(tc.flags) {
					t.Fatalf("sent %d packets, want %d", len(packets), len(tc.flags))
				}
				for i, got := range packets {
					tcp := make([]byte, 20)
					copy(tcp[0:2], fromServer[l3+2:l3+4])
					copy(tcp[2:4], fromServer[l3:l3+2])
					copy(tcp[4:8], fromServer[l3+8:l3+12])
					tcp[12], tcp[13] = 0x50, tc.flags[i]
					want := checksumHolePacket(ver, ipProtoTCP, tcp)
					if ver == IPv4 {
						want[8] = in.FakeTTL
						copy(want[4:6], got[4:6])
						sock.FixIPv4Checksum(want[:20])
					} else {
						want[7] = in.FakeTTL
					}
					fixTCPChecksumFor(want)
					if !bytes.Equal(got, want) {
						t.Fatalf("packet %d is\n%x, want\n%x", i, got, want)
					}
				}
			})
		}
	}
}

func TestSplitSendersPauseBetweenPacketsAndKeepTheOrderOfTheSet(t *testing.T) {
	hello := buildClientHello("www.example.org", 100, 0xAB)
	sniStart, sniEnd, _ := locateSNI(hello)
	middle := sniStart + (sniEnd-sniStart)/2
	for _, tc := range []struct {
		strategy  string
		payload   []byte
		middleSNI bool
		ttl, char byte
		packets   []string
		ids       []uint16
		reversed  []int
	}{
		{"oob", hello, false, 7, 'z', []string{
			"38 seq+0 ack +0 ttl 64 data 4 good",
			"38 seq+4 ack +0 ttl 7 data 1 flipped",
			fmt.Sprintf("18 seq+4 ack +0 ttl 64 data %d good", len(hello)-4),
		}, []uint16{0, 0, 2}, []int{2, 1, 0}},
		{"oob", hello, true, 0, 0, []string{
			fmt.Sprintf("38 seq+0 ack +0 ttl 64 data %d good", middle),
			fmt.Sprintf("38 seq%+d ack +0 ttl 3 data 1 flipped", middle),
			fmt.Sprintf("18 seq%+d ack +0 ttl 64 data %d good", middle, len(hello)-middle),
		}, []uint16{0, 0, 2}, []int{2, 1, 0}},
		{"oob", hello[:4], true, 0, 0, []string{
			"38 seq+0 ack +0 ttl 64 data 2 good",
			"38 seq+2 ack +0 ttl 3 data 1 flipped",
			"18 seq+2 ack +0 ttl 64 data 2 good",
		}, []uint16{0, 0, 2}, []int{2, 1, 0}},
		{"oob", hello[:1], true, 0, 0, []string{
			"38 seq+0 ack +0 ttl 64 data 1 good",
			"38 seq+1 ack +0 ttl 3 data 1 flipped",
			"18 seq+1 ack +0 ttl 64 data 0 good",
		}, []uint16{0, 0, 2}, []int{2, 1, 0}},
		{"tcp", hello, true, 0, 0, []string{
			"38 seq+0 ack +0 ttl 64 data 4 good",
			fmt.Sprintf("38 seq+4 ack +0 ttl 64 data %d good", middle-4),
			fmt.Sprintf("38 seq%+d ack +0 ttl 64 data %d good", middle, len(hello)-middle),
		}, []uint16{0, 1, 2}, []int{1, 0, 2}},
	} {
		for _, ver := range []byte{IPv4, IPv6} {
			for _, reverse := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s of %d bytes, middle %v/v%d/reverse %v", tc.strategy, len(tc.payload), tc.middleSNI, ver, reverse), func(t *testing.T) {
					set := config.NewSetConfig()
					set.Faking.Strategy, set.Faking.TTL = "tcp_check", tc.ttl
					set.TCP.Seg2Delay, set.TCP.Seg2DelayMax = 10, 10
					frag := &set.Fragmentation
					frag.ReverseOrder, frag.MiddleSNI = reverse, tc.middleSNI
					frag.OOBPosition, frag.OOBPositionMax, frag.OOBChar = 4, 4, tc.char
					frag.SNIPosition, frag.SNIPositionMax = 4, 4

					l3 := checksumHoleL3(ver)
					original := checksumHoleTCPPacket(ver, 65535, tc.payload)
					original[l3+13] |= 0x20
					original[l3+19] = 7
					fixTCPChecksumFor(original)
					dst := checksumHoleDst(original)
					events, packets := recordWire(t, original, func(w *Worker) {
						switch {
						case tc.strategy == "oob" && ver == IPv4:
							w.sendOOBFragments(&set, original, dst)
						case tc.strategy == "oob":
							w.sendOOBFragmentsV6(&set, original, dst)
						case ver == IPv4:
							w.sendTCPFragments(&set, original, dst)
						default:
							w.sendTCPSegmentsv6(&set, original, dst)
						}
					})

					order := []int{0, 1, 2}
					if reverse {
						order = tc.reversed
					}
					want := []string{tc.packets[order[0]], "10ms", tc.packets[order[1]], "10ms", tc.packets[order[2]]}
					if !slices.Equal(events, want) {
						t.Fatalf("sent\n%s\nwant\n%s", strings.Join(events, "\n"), strings.Join(want, "\n"))
					}
					for i, p := range packets {
						if tc.strategy == "oob" && order[i] == 1 {
							if char := cmp.Or(tc.char, 'x'); p[l3+20] != char || p[l3+19] != 1 {
								t.Fatalf("the OOB byte is %q with urgent pointer %d, want %q and 1", p[l3+20], p[l3+19], char)
							}
							continue
						}
						if id := binary.BigEndian.Uint16(p[4:6]) - binary.BigEndian.Uint16(original[4:6]); ver == IPv4 && id != tc.ids[order[i]] {
							t.Fatalf("segment %d carries IP ID +%d, want +%d", order[i], id, tc.ids[order[i]])
						}
					}
				})
			}
		}
	}
}

func TestTheMD5SumOOBFakeIsHandedToTheSocketWithAFlippedIPChecksum(t *testing.T) {
	fake := sendOOBFakeFor(t, "md5sum", checksumHoleTCPPacket(IPv4, 65535, make([]byte, 50)))
	fake[10] ^= 0xFF
	if !ipv4HeaderChecksumValid(fake[:20]) {
		t.Fatalf("the IPv4 header checksum is not the right one with its first byte flipped: %x", fake[:20])
	}
}
