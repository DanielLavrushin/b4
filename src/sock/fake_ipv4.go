package sock

import (
	"crypto/rand"
	"encoding/binary"

	"github.com/daniellavrushin/b4/config"
)

func BuildFakeSNIPacketV4(original []byte, cfg *config.SetConfig) []byte {
	if len(original) < 40 || original[0]>>4 != 4 {
		return nil
	}

	ipHdrLen := int((original[0] & 0x0F) * 4)
	tcpHdrLen := int((original[ipHdrLen+12] >> 4) * 4)
	payloadStart := ipHdrLen + tcpHdrLen

	var originalTLS []byte
	if len(original) > payloadStart {
		originalTLS = original[payloadStart:]
	}

	fakePayload := fakeTCPPayload(&cfg.Faking, originalTLS)

	fakeLen := ipHdrLen + tcpHdrLen + len(fakePayload)
	if fakeLen > 0xFFFF {
		return nil
	}
	fake := make([]byte, fakeLen)
	copy(fake[:ipHdrLen+tcpHdrLen], original[:ipHdrLen+tcpHdrLen])
	copy(fake[ipHdrLen+tcpHdrLen:], fakePayload)

	binary.BigEndian.PutUint16(fake[2:4], uint16(fakeLen))
	SetDistinctIPID(fake, original)

	if cfg.Faking.ApplyTTL || cfg.Faking.Strategy == "ttl" {
		fake[8] = FakeTTL(cfg.Faking.TTL, original[8])
	}

	badsum := applyFakeStrategy(fake, original, ipHdrLen, payloadStart, &cfg.Faking)
	if badsum {
		moveFakeAck(fake[ipHdrLen:])
	}

	FixIPv4Checksum(fake[:ipHdrLen])
	FixTCPChecksum(fake)

	if badsum {
		fake[ipHdrLen+16] ^= 0xFF
	}

	return fake
}

func applyFakeStrategy(fake, original []byte, ipHdrLen, payloadStart int, faking *config.FakingConfig) (badsum bool) {
	fakeLen, realLen := len(fake)-payloadStart, len(original)-payloadStart
	seq := fake[ipHdrLen+4 : ipHdrLen+8]

	switch faking.Strategy {
	case "pastseq":
		back := int64(faking.SeqOffset)
		if back == 0 {
			back = 8192
		}
		binary.BigEndian.PutUint32(seq, binary.BigEndian.Uint32(seq)-behindRealData(back, fakeLen))
	case "randseq":
		if faking.SeqOffset == 0 {
			rand.Read(seq)
		} else {
			back := int64(faking.SeqOffset) + int64(realLen)
			binary.BigEndian.PutUint32(seq, binary.BigEndian.Uint32(seq)-behindRealData(back, fakeLen))
		}
	case "timestamp":
		decrease := faking.TimestampDecrease
		if decrease == 0 {
			decrease = config.DefaultTimestampDecrease
		}
		return !DecreaseTCPTimestamp(fake, decrease, original[0]>>4 == 6)
	case "tcp_check":
		return true
	}
	return false
}

func FixIPv4Checksum(ip []byte) {
	if len(ip) < 20 {
		return
	}

	ip[10], ip[11] = 0, 0
	ihl := int((ip[0] & 0x0F) * 4)
	binary.BigEndian.PutUint16(ip[10:12], foldChecksum(addWords(0, ip[:ihl])))
}

func FixTCPChecksum(packet []byte) {
	ipHdrLen := int((packet[0] & 0x0F) * 4)
	tcpOffset := ipHdrLen
	packet[tcpOffset+16] = 0
	packet[tcpOffset+17] = 0
	totalLen := binary.BigEndian.Uint16(packet[2:4])
	tcpLen := int(totalLen) - ipHdrLen
	sum := addWords(6+uint32(uint16(tcpLen)), packet[12:20])
	sum = addWords(sum, packet[tcpOffset:tcpOffset+tcpLen])
	binary.BigEndian.PutUint16(packet[tcpOffset+16:tcpOffset+18], foldChecksum(sum))
}

func FixUDPChecksum(packet []byte, ihl int) {
	if len(packet) < ihl+8 {
		return
	}

	udp := packet[ihl:]
	udpLen := len(udp)

	// Zero checksum field first
	udp[6] = 0
	udp[7] = 0

	sum := addWords(17+uint32(udpLen), packet[12:20:len(packet)])
	checksum := udpFoldChecksum(addWords(sum, udp))

	udp[6] = byte(checksum >> 8)
	udp[7] = byte(checksum)
}
