package sock

import (
	"encoding/binary"

	"github.com/daniellavrushin/b4/utils"
)

// IPv6FragmentPacket creates IPv6 fragments using Fragment extension headers
// This implements true IPv6 fragmentation (IP-level)
func IPv6FragmentPacket(packet []byte, splitPos int) ([][]byte, bool) {
	if len(packet) < 40 || packet[0]>>4 != 6 {
		return nil, false
	}

	ipv6HdrLen := 40
	nextHeader := packet[6]

	// Only handle plain TCP/UDP (no extension headers for now)
	if nextHeader != 6 && nextHeader != 17 {
		return nil, false
	}

	payloadLen := int(binary.BigEndian.Uint16(packet[4:6]))
	if payloadLen < 8 || ipv6HdrLen+payloadLen > len(packet) {
		return nil, false
	}

	// Align split position to 8-byte boundary (required by IPv6 fragmentation)
	splitPos = (splitPos + 7) &^ 7
	if splitPos >= payloadLen {
		splitPos = payloadLen - 8
		if splitPos < 8 {
			return nil, false
		}
	}

	first, second := ipv6Fragments(packet, payloadLen, splitPos)
	return [][]byte{first, second}, true
}

func ipv6Fragments(packet []byte, payloadLen, split int) (first, second []byte) {
	identification := utils.RandUint32()
	fragment := func(from, to int, more uint16) []byte {
		frag := make([]byte, 40+8+to-from)
		copy(frag, packet[:40])
		binary.BigEndian.PutUint16(frag[4:6], uint16(8+to-from))
		frag[6] = 44
		frag[40] = packet[6]
		binary.BigEndian.PutUint16(frag[42:44], uint16(from)&^7|more)
		binary.BigEndian.PutUint32(frag[44:48], identification)
		copy(frag[48:], packet[40+from:40+to])
		return frag
	}
	return fragment(0, split, 1), fragment(split, payloadLen, 0)
}
