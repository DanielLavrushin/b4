package sock

import (
	"encoding/binary"

	"github.com/daniellavrushin/b4/config"
)

// BuildFakeSNIPacketV6 creates a fake SNI packet for IPv6
func BuildFakeSNIPacketV6(original []byte, cfg *config.SetConfig) []byte {
	if len(original) < 60 || original[0]>>4 != 6 || original[6] != 6 {
		return nil
	}

	// IPv6 header is fixed 40 bytes
	ipv6HdrLen := 40
	tcpHdrLen := int((original[ipv6HdrLen+12] >> 4) * 4)

	var originalTLS []byte
	if len(original) > ipv6HdrLen+tcpHdrLen {
		originalTLS = original[ipv6HdrLen+tcpHdrLen:]
	}

	fakePayload := fakeTCPPayload(&cfg.Faking, originalTLS)

	payloadLen := tcpHdrLen + len(fakePayload)
	if payloadLen > 0xFFFF {
		return nil
	}
	fake := make([]byte, ipv6HdrLen+payloadLen)
	copy(fake[:ipv6HdrLen+tcpHdrLen], original[:ipv6HdrLen+tcpHdrLen])
	copy(fake[ipv6HdrLen+tcpHdrLen:], fakePayload)
	binary.BigEndian.PutUint16(fake[4:6], uint16(payloadLen))

	if cfg.Faking.ApplyTTL || cfg.Faking.Strategy == "ttl" {
		fake[7] = resolveFakeTTL(cfg.Faking.TTL, original[7])
	}

	badsum := applyFakeStrategy(fake, original, ipv6HdrLen, ipv6HdrLen+tcpHdrLen, &cfg.Faking)
	if badsum {
		moveFakeAck(fake[ipv6HdrLen:])
	}

	FixTCPChecksumV6(fake)

	if badsum {
		fake[ipv6HdrLen+16] ^= 0xFF
	}

	return fake
}

// FixTCPChecksumv6 calculates and sets the TCP checksum for IPv6 packets
func FixTCPChecksumV6(packet []byte) {
	if len(packet) < 40 {
		return
	}

	ipv6HdrLen := 40
	tcpOffset := ipv6HdrLen

	// Clear existing checksum
	packet[tcpOffset+16] = 0
	packet[tcpOffset+17] = 0

	// Get payload length from IPv6 header
	payloadLen := int(binary.BigEndian.Uint16(packet[4:6]))

	sum := addWords(6+uint32(payloadLen), packet[8:40])
	checksum := foldChecksum(addWords(sum, packet[tcpOffset:tcpOffset+payloadLen]))
	binary.BigEndian.PutUint16(packet[tcpOffset+16:tcpOffset+18], checksum)
}

func FixUDPChecksumV6(packet []byte) {
	if len(packet) < 48 { // 40 (IPv6) + 8 (UDP min)
		return
	}

	ipv6HdrLen := 40
	udpOffset := ipv6HdrLen

	// Clear existing checksum
	packet[udpOffset+6] = 0
	packet[udpOffset+7] = 0

	// Get payload length from IPv6 header
	payloadLen := int(binary.BigEndian.Uint16(packet[4:6]))

	sum := addWords(17+uint32(payloadLen), packet[8:40])
	checksum := udpFoldChecksum(addWords(sum, packet[udpOffset:udpOffset+payloadLen]))
	binary.BigEndian.PutUint16(packet[udpOffset+6:udpOffset+8], checksum)
}
