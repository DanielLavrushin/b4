package sock

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestAFakeIPIDStaysClearOfTheConnectionsOwnIDs(t *testing.T) {
	const repeats = 20
	for _, original := range []uint16{0, 1, 5572, 0xF000, 0xFFFF} {
		for _, r := range []uint16{0, 1, 0x7FFF, 1<<16 - 2*fakeIPIDGap, 1<<16 - 2*fakeIPIDGap + 1, 0xFFFF} {
			base := distinctIPID(original, r)
			for k := uint16(0); k < repeats; k++ {
				ahead := base + k - original
				if ahead < fakeIPIDGap-repeats || ahead > 1<<16-fakeIPIDGap+repeats {
					t.Fatalf("original %d, r %d: fake %d of a run carries ID %d, only %d IDs from the original", original, r, k, base+k, min(ahead, -ahead))
				}
			}
		}
	}
}

func TestNoFakeOfARunCarriesIPIDZero(t *testing.T) {
	const run = 20
	for i := 0; i < 1_000_000; i++ {
		if id := DistinctIPID(5572); id == 0 || id > 1<<16-run {
			t.Fatalf("a run of %d fakes that starts at IP ID %d reaches 0, which the kernel replaces with an ID of its own when DF is clear", run, id)
		}
	}
}

func TestAFakeUDPDatagramStaysClearOfTheClientsNextIPIDs(t *testing.T) {
	orig := make([]byte, 28+40)
	orig[0] = 0x45
	binary.BigEndian.PutUint16(orig[2:4], uint16(len(orig)))
	binary.BigEndian.PutUint16(orig[4:6], 5572)
	orig[8] = 64
	orig[9] = 17
	binary.BigEndian.PutUint16(orig[24:26], 48)
	for i := 0; i < 1000; i++ {
		fake, ok := BuildFakeUDPFromOriginalV4(orig, 32, 7, nil)
		if !ok {
			t.Fatal("no fake datagram was built")
		}
		id := binary.BigEndian.Uint16(fake[4:6])
		if ahead := id - 5572; ahead < fakeIPIDGap || ahead > 1<<16-fakeIPIDGap {
			t.Fatalf("the fake datagram carries IP ID %d, %d from the original's, which the client's next datagrams reach", id, min(ahead, -ahead))
		}
	}
}

func TestAFakeHelloNeverCarriesTheIPIDOfItsOriginal(t *testing.T) {
	original := make([]byte, 60)
	original[0] = 0x45
	binary.BigEndian.PutUint16(original[2:4], uint16(len(original)))
	binary.BigEndian.PutUint16(original[4:6], 5572)
	original[8] = 64
	original[9] = 6
	original[32] = 5 << 4
	cfg := config.NewSetConfig()
	ids := map[uint16]bool{}
	for i := 0; i < 1000; i++ {
		fake := BuildFakeSNIPacketV4(original, &cfg)
		if fake == nil {
			t.Fatal("no fake was built")
		}
		id := binary.BigEndian.Uint16(fake[4:6])
		if ahead := id - 5572; ahead < fakeIPIDGap || ahead > 1<<16-fakeIPIDGap {
			t.Fatalf("the fake carries IP ID %d, %d from the original's", id, min(ahead, -ahead))
		}
		ids[id] = true
	}
	if len(ids) < 500 {
		t.Fatalf("1000 fakes carried only %d different IP IDs, so they are not random", len(ids))
	}
}

func TestAnIPv6FakeKeepsItsPayloadLength(t *testing.T) {
	original := make([]byte, 60)
	original[0] = 0x60
	binary.BigEndian.PutUint16(original[4:6], 20)
	fake := cloneBytes(original)
	SetDistinctIPID(fake, original)
	if !bytes.Equal(fake, original) {
		t.Fatalf("an IPv6 packet has no IP ID, but bytes 4 and 5, its payload length, became %d", binary.BigEndian.Uint16(fake[4:6]))
	}
}

func TestTheFragmentsOfAPacketWithIPIDZeroShareANonZeroID(t *testing.T) {
	for _, tc := range []struct {
		name  string
		proto byte
		split func([]byte, int) ([][]byte, bool)
	}{
		{"TCP packet", 6, IPv4FragmentPacket},
		{"UDP datagram", 17, IPv4FragmentUDP},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lastUse := map[uint16]int{}
			for i := 0; i < 2*fakeIPIDGap; i++ {
				for _, original := range []uint16{0, 5572} {
					packet := make([]byte, 20+400)
					packet[0] = 0x45
					binary.BigEndian.PutUint16(packet[2:4], uint16(len(packet)))
					binary.BigEndian.PutUint16(packet[4:6], original)
					packet[6] = 0x40
					packet[8] = 64
					packet[9] = tc.proto
					frags, ok := tc.split(packet, 100)
					if !ok {
						t.Fatal("the packet was not split")
					}
					first, second := binary.BigEndian.Uint16(frags[0][4:6]), binary.BigEndian.Uint16(frags[1][4:6])
					if first != second {
						t.Fatalf("original %d: the fragments carry IP IDs %d and %d, so the server cannot join them", original, first, second)
					}
					if original != 0 && first != original {
						t.Fatalf("the fragments carry IP ID %d, not the original's %d", first, original)
					}
					if first == 0 {
						t.Fatal("the fragments carry IP ID 0, which the kernel replaces with a different ID for each of them")
					}
					if original != 0 {
						continue
					}
					if first >= fakeIPIDGap {
						t.Fatalf("the fragments carry IP ID %d, which a fake of the same packet can carry too", first)
					}
					if last, used := lastUse[first]; used && i-last < fakeIPIDGap-1 {
						t.Fatalf("packets %d and %d got fragments with the same IP ID %d, so the server can join pieces of different packets", last, i, first)
					}
					lastUse[first] = i
				}
			}
		})
	}
}
