package sock

import (
	"encoding/binary"
	"net"

	"github.com/daniellavrushin/b4/config"
)

const maxUDPFakeLenV6 = config.MaxUDPFakeLen - 20

func BuildUDPPacketV6(srcIP, dstIP net.IP, srcPort, dstPort uint16, payload []byte) []byte {
	src := srcIP.To16()
	dst := dstIP.To16()
	if src == nil || dst == nil || srcIP.To4() != nil || dstIP.To4() != nil {
		return nil
	}
	if len(payload) > 0xffff-8 {
		return nil
	}

	pkt := make([]byte, 40+8+len(payload))

	pkt[0] = 0x60
	binary.BigEndian.PutUint16(pkt[4:6], uint16(8+len(payload)))
	pkt[6] = 17
	pkt[7] = 64
	copy(pkt[8:24], src)
	copy(pkt[24:40], dst)

	binary.BigEndian.PutUint16(pkt[40:42], srcPort)
	binary.BigEndian.PutUint16(pkt[42:44], dstPort)
	binary.BigEndian.PutUint16(pkt[44:46], uint16(8+len(payload)))
	copy(pkt[48:], payload)

	FixUDPChecksumV6(pkt)
	return pkt
}

func udpChecksumIPv6(pkt []byte) {
	if len(pkt) < 48 {
		return
	}

	ipv6HdrLen := 40
	udpOffset := ipv6HdrLen
	udpLen := int(binary.BigEndian.Uint16(pkt[udpOffset+4 : udpOffset+6]))

	sum := addWords(17+uint32(udpLen), pkt[8:40])
	pkt[udpOffset+6], pkt[udpOffset+7] = 0, 0
	checksum := udpFoldChecksum(addWords(sum, pkt[udpOffset:udpOffset+udpLen]))
	binary.BigEndian.PutUint16(pkt[udpOffset+6:udpOffset+8], checksum)
}

func BuildFakeUDPFromOriginalV6(orig []byte, fakeLen int, hopLimit uint8, payload []byte) ([]byte, bool) {
	if len(orig) < 48 || orig[0]>>4 != 6 {
		return nil, false
	}

	ipv6HdrLen := 40
	if len(orig) < ipv6HdrLen+8 || orig[6] != 17 || fakeLen < 0 {
		return nil, false
	}
	fakeLen = min(fakeLen, maxUDPFakeLenV6)

	out := make([]byte, ipv6HdrLen+8+fakeLen)

	copy(out, orig[:ipv6HdrLen])

	out[7] = fakeTTLOrDefault(hopLimit)

	binary.BigEndian.PutUint16(out[4:6], uint16(8+fakeLen))

	copy(out[ipv6HdrLen:], orig[ipv6HdrLen:ipv6HdrLen+8])

	binary.BigEndian.PutUint16(out[ipv6HdrLen+4:ipv6HdrLen+6], uint16(8+fakeLen))

	if len(payload) > 0 {
		copy(out[ipv6HdrLen+8:ipv6HdrLen+8+fakeLen], payload)
	}

	udpChecksumIPv6(out)

	return out, true
}

func IPv6FragmentUDP(orig []byte, split int) ([][]byte, bool) {
	if len(orig) < 48 || orig[0]>>4 != 6 {
		return nil, false
	}

	ipv6HdrLen := 40
	if len(orig) < ipv6HdrLen+8 || orig[6] != 17 {
		return nil, false
	}

	payloadLen := int(binary.BigEndian.Uint16(orig[4:6]))
	if payloadLen < 8 || ipv6HdrLen+payloadLen > len(orig) {
		return nil, false
	}

	udp := orig[ipv6HdrLen : ipv6HdrLen+payloadLen]
	if len(udp) < 8 {
		return nil, false
	}

	payload := udp[8:]
	if split < 1 || split >= len(payload) {
		split = 8
	}

	firstData := 8 + split
	firstDataAligned := firstData - (firstData % 8)
	if firstDataAligned < 8 {
		firstDataAligned = 8
	}
	if firstDataAligned >= len(udp) {
		return nil, false
	}

	first, second := ipv6Fragments(orig, payloadLen, firstDataAligned)
	return [][]byte{second, first}, true
}
