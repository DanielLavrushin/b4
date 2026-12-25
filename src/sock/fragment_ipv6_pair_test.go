package sock

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestBothIPv6FragmentsCarryTheSameIdentificationAndRebuildThePacket(t *testing.T) {
	for _, c := range []struct {
		name     string
		packet   []byte
		fragment func([]byte, int) ([][]byte, bool)
	}{
		{"TCP packet", buildMinimalIPv6TCPPacket(100), IPv6FragmentPacket},
		{"UDP packet", buildMinimalIPv6UDPPacket(100), IPv6FragmentPacket},
		{"UDP datagram", buildMinimalIPv6UDPPacket(100), IPv6FragmentUDP},
	} {
		for split := 1; split < 90; split++ {
			frags, ok := c.fragment(c.packet, split)
			if !ok {
				t.Fatalf("%s split %d: not fragmented", c.name, split)
			}
			head, tail := UDPFragmentsInOrder(frags, binary.BigEndian.Uint16(frags[1][42:44]) == 1)
			if !bytes.Equal(head[44:48], tail[44:48]) {
				t.Fatalf("%s split %d: identifications %x and %x", c.name, split, head[44:48], tail[44:48])
			}
			if got := append(head[48:len(head):len(head)], tail[48:]...); !bytes.Equal(got, c.packet[40:]) {
				t.Fatalf("%s split %d: the fragments do not add up to the payload", c.name, split)
			}
			if offset := binary.BigEndian.Uint16(tail[42:44]); int(offset) != len(head)-48 {
				t.Fatalf("%s split %d: the second fragment declares the offset field %#x behind %d bytes", c.name, split, offset, len(head)-48)
			}
			for _, frag := range frags {
				header := bytes.Clone(c.packet[:40])
				binary.BigEndian.PutUint16(header[4:6], uint16(len(frag)-40))
				header[6] = 44
				if !bytes.Equal(frag[:40], header) || frag[40] != c.packet[6] || frag[41] != 0 {
					t.Fatalf("%s split %d: headers %x", c.name, split, frag[:48])
				}
			}
		}
	}
}

func TestASplitClampedOffTheEightByteGridDeclaresAnOffsetRoundedDown(t *testing.T) {
	frags, ok := IPv6FragmentPacket(buildMinimalIPv6TCPPacket(9), 25)
	if !ok {
		t.Fatal("not fragmented")
	}
	if first, offset := len(frags[0])-48, binary.BigEndian.Uint16(frags[1][42:44]); first != 21 || offset != 0x10 {
		t.Fatalf("the first fragment holds %d bytes and the second declares the offset field %#x, want 21 and 0x10", first, offset)
	}
}
