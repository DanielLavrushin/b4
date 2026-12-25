package sock

import (
	"encoding/binary"
)

// StripSACKFromTCP removes SACK from TCP options in packet
func StripSACKFromTCP(packet []byte) []byte {
	ipHdrLen := int((packet[0] & 0x0F) * 4)
	tcpHdrLen := int((packet[ipHdrLen+12] >> 4) * 4)

	if tcpHdrLen <= 20 {
		return packet // No options
	}

	opts := withoutSACK(packet[ipHdrLen+20 : ipHdrLen+tcpHdrLen])
	newPkt := replaceTCPOptions(packet, ipHdrLen, tcpHdrLen, opts)

	// Update lengths
	binary.BigEndian.PutUint16(newPkt[2:4], uint16(len(newPkt)))
	FixIPv4Checksum(newPkt[:ipHdrLen])
	FixTCPChecksum(newPkt)

	return newPkt
}

func StripSACKFromTCPv6(packet []byte) []byte {
	ipv6HdrLen := 40
	if len(packet) < ipv6HdrLen+20 || packet[0]>>4 != 6 || packet[6] != 6 {
		return packet
	}

	tcpHdrLen := int((packet[ipv6HdrLen+12] >> 4) * 4)

	if tcpHdrLen <= 20 {
		return packet
	}

	opts := withoutSACK(packet[ipv6HdrLen+20 : ipv6HdrLen+tcpHdrLen])
	newPkt := replaceTCPOptions(packet, ipv6HdrLen, tcpHdrLen, opts)

	binary.BigEndian.PutUint16(newPkt[4:6], uint16(len(newPkt)-ipv6HdrLen))
	FixTCPChecksumV6(newPkt)

	return newPkt
}

func withoutSACK(opts []byte) []byte {
	kept := make([]byte, 0, len(opts))
	for i := 0; i < len(opts); {
		kind := opts[i]
		if kind == 0 {
			break
		}
		if kind == 1 {
			kept = append(kept, 1)
			i++
			continue
		}
		if i+1 >= len(opts) {
			break
		}
		length := int(opts[i+1])
		if length < 2 || i+length > len(opts) {
			break
		}
		// Skip SACK (5) and SACK-Permitted (4)
		if kind != 4 && kind != 5 {
			kept = append(kept, opts[i:i+length]...)
		}
		i += length
	}
	for len(kept)%4 != 0 {
		kept = append(kept, 0)
	}
	return kept
}

func replaceTCPOptions(packet []byte, ipHdrLen, tcpHdrLen int, opts []byte) []byte {
	newPkt := make([]byte, 0, len(packet)-tcpHdrLen+20+len(opts))
	newPkt = append(newPkt, packet[:ipHdrLen+20]...)
	newPkt = append(newPkt, opts...)
	newPkt = append(newPkt, packet[ipHdrLen+tcpHdrLen:]...)
	newPkt[ipHdrLen+12] = byte((20+len(opts))/4) << 4
	return newPkt
}
