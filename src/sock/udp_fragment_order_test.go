package sock

import (
	"encoding/binary"
	"testing"
)

func TestUDPFragmentsInOrderPutsTheOffsetZeroFragmentFirstOnlyForHeadFirst(t *testing.T) {
	offset := func(p []byte) int {
		if p[0]>>4 == 4 {
			return int(binary.BigEndian.Uint16(p[6:8])&0x1fff) * 8
		}
		return int(binary.BigEndian.Uint16(p[42:44]) &^ 7)
	}
	for _, c := range []struct {
		family string
		split  func() ([][]byte, bool)
	}{
		{"IPv4", func() ([][]byte, bool) { return IPv4FragmentUDP(buildMinimalIPv4UDPPacket(100), 20) }},
		{"IPv6", func() ([][]byte, bool) { return IPv6FragmentUDP(buildMinimalIPv6UDPPacket(100), 20) }},
	} {
		frags, ok := c.split()
		if !ok {
			t.Fatalf("%s: the datagram was not fragmented", c.family)
		}
		for _, headFirst := range []bool{true, false} {
			first, second := UDPFragmentsInOrder(frags, headFirst)
			if (offset(first) == 0) != headFirst || offset(first)+offset(second) == 0 {
				t.Errorf("%s headFirst=%v: offsets %d then %d, want the offset-0 fragment first only when head first", c.family, headFirst, offset(first), offset(second))
			}
		}
	}
}
