package nfq

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"net"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sock"
)

type DesyncAttacker struct {
	mode  string
	ttl   uint8
	count int
}

// dynamicTTL computes a fake TTL that looks plausible to DPI.
// Uses config TTL (user-tuned hop count to DPI) but clamps it to never
// exceed the original packet's TTL, preventing impossible values that DPI detects.
func dynamicTTL(packet []byte, isIPv6 bool, configTTL uint8) uint8 {
	if isIPv6 {
		return sock.FakeTTL(configTTL, packet[7])
	}
	return sock.FakeTTL(configTTL, packet[8])
}

func corruptTCPChecksum(pkt []byte, ipHdrLen int) {
	pkt[ipHdrLen+16] ^= 0xFF
}

func corruptUDPChecksum(pkt []byte, udpOffset int) {
	if len(pkt) < udpOffset+8 {
		return
	}
	field := pkt[udpOffset+6 : udpOffset+8]
	sum := binary.BigEndian.Uint16(field)
	bad := sum ^ 0xFF00
	if bad == 0 {
		bad = sum ^ 0x00FF
	}
	binary.BigEndian.PutUint16(field, bad)
}

func headersOnlyV4(packet []byte, hdrLen int) []byte {
	fake := bytes.Clone(packet[:hdrLen])
	sock.SetDistinctIPID(fake, packet)
	return fake
}

func sealFakeV4(fake []byte, ipHdrLen int, ttl uint8) {
	fake[8] = ttl
	binary.BigEndian.PutUint16(fake[2:4], uint16(len(fake)))
	sock.FixIPv4Checksum(fake[:ipHdrLen])
	sock.FixTCPChecksum(fake)
	corruptTCPChecksum(fake, ipHdrLen)
}

func sealFakeV6(fake []byte, hopLimit uint8) {
	fake[7] = hopLimit
	binary.BigEndian.PutUint16(fake[4:6], uint16(len(fake)-ipv6HdrLen))
	sock.FixTCPChecksumV6(fake)
	corruptTCPChecksum(fake, ipv6HdrLen)
}

func NewDesyncAttacker(cfg *config.TCPConfig) *DesyncAttacker {
	return &DesyncAttacker{
		mode:  cfg.Desync.Mode,
		ttl:   cfg.Desync.TTL,
		count: cfg.Desync.Count,
	}
}

func (w *Worker) ExecuteDesyncIPv4(cfg *config.SetConfig, packet []byte, dst net.IP) {
	if cfg.TCP.Desync.Mode == config.ConfigOff {
		return
	}

	da := NewDesyncAttacker(&cfg.TCP)

	switch da.mode {
	case "rst":
		w.sendDesyncRST(packet, dst, da)
	case "fin":
		w.sendDesyncFIN(packet, dst, da)
	case "ack":
		w.sendDesyncACK(packet, dst, da)
	case "combo":
		w.sendDesyncCombo(packet, dst, da)
	case "full":
		w.sendDesyncFull(packet, dst, da)
	default:
		w.sendDesyncCombo(packet, dst, da)
	}
}

func (w *Worker) sendDesyncRST(packet []byte, dst net.IP, da *DesyncAttacker) {
	ipHdrLen := int((packet[0] & 0x0F) * 4)
	if len(packet) < ipHdrLen+20 {
		return
	}

	w.tracef("Desync: Sending %d fake RST packets", da.count)

	origSeq := binary.BigEndian.Uint32(packet[ipHdrLen+4 : ipHdrLen+8])
	tcpHdrLen := int((packet[ipHdrLen+12] >> 4) * 4)
	if tcpHdrLen < 20 || ipHdrLen+tcpHdrLen > len(packet) {
		return
	}

	for i := 0; i < da.count; i++ {
		fake := headersOnlyV4(packet, ipHdrLen+tcpHdrLen)

		if i%2 == 0 {
			fake[ipHdrLen+13] = 0x04
		} else {
			fake[ipHdrLen+13] = 0x14
		}

		var seqOffset int32
		switch i {
		case 0:
			seqOffset = -10000
		case 1:
			seqOffset = 0
		case 2:
			seqOffset = 10000
		default:
			seqOffset = int32(i * 5000)
		}

		newSeq := uint32(int32(origSeq) + seqOffset)
		binary.BigEndian.PutUint32(fake[ipHdrLen+4:ipHdrLen+8], newSeq)

		if fake[ipHdrLen+13] == 0x04 {
			binary.BigEndian.PutUint32(fake[ipHdrLen+8:ipHdrLen+12], 0)
		}

		sealFakeV4(fake, ipHdrLen, dynamicTTL(packet, false, da.ttl))

		_ = w.sock.SendIPv4(fake, dst)
		w.sleep(100 * time.Microsecond)
	}
}

func (w *Worker) sendDesyncFIN(packet []byte, dst net.IP, da *DesyncAttacker) {
	ipHdrLen := int((packet[0] & 0x0F) * 4)
	if len(packet) < ipHdrLen+20 {
		return
	}

	w.tracef("Desync: Sending %d fake FIN packets", da.count)

	origSeq := binary.BigEndian.Uint32(packet[ipHdrLen+4 : ipHdrLen+8])
	origAck := binary.BigEndian.Uint32(packet[ipHdrLen+8 : ipHdrLen+12])
	tcpHdrLen := int((packet[ipHdrLen+12] >> 4) * 4)
	if tcpHdrLen < 20 || ipHdrLen+tcpHdrLen > len(packet) {
		return
	}

	for i := 0; i < da.count; i++ {
		fake := headersOnlyV4(packet, ipHdrLen+tcpHdrLen)

		fake[ipHdrLen+13] = 0x11

		seqOffset := uint32(50000 + i*10000)
		if origSeq > seqOffset {
			binary.BigEndian.PutUint32(fake[ipHdrLen+4:ipHdrLen+8], origSeq-seqOffset)
		} else {
			binary.BigEndian.PutUint32(fake[ipHdrLen+4:ipHdrLen+8], 1)
		}

		binary.BigEndian.PutUint32(fake[ipHdrLen+8:ipHdrLen+12], origAck)

		sealFakeV4(fake, ipHdrLen, dynamicTTL(packet, false, da.ttl))

		_ = w.sock.SendIPv4(fake, dst)
		w.sleep(200 * time.Microsecond)
	}
}

func (w *Worker) sendDesyncACK(packet []byte, dst net.IP, da *DesyncAttacker) {
	ipHdrLen := int((packet[0] & 0x0F) * 4)
	if len(packet) < ipHdrLen+20 {
		return
	}

	w.tracef("Desync: Sending %d fake ACK packets", da.count)

	origSeq := binary.BigEndian.Uint32(packet[ipHdrLen+4 : ipHdrLen+8])
	origAck := binary.BigEndian.Uint32(packet[ipHdrLen+8 : ipHdrLen+12])
	tcpHdrLen := int((packet[ipHdrLen+12] >> 4) * 4)
	if tcpHdrLen < 20 || ipHdrLen+tcpHdrLen > len(packet) {
		return
	}
	baseTTL := dynamicTTL(packet, false, da.ttl)

	for i := 0; i < da.count; i++ {
		fake := headersOnlyV4(packet, ipHdrLen+tcpHdrLen)

		fake[ipHdrLen+13] = 0x10

		var rb [4]byte
		rand.Read(rb[:])
		futureSeq := origSeq + binary.BigEndian.Uint32(rb[:])
		binary.BigEndian.PutUint32(fake[ipHdrLen+4:ipHdrLen+8], futureSeq)

		futureAck := origAck + uint32(100000*(i+1))
		binary.BigEndian.PutUint32(fake[ipHdrLen+8:ipHdrLen+12], futureAck)

		ttl := baseTTL
		if uint8(i) >= ttl {
			ttl = 1
		} else {
			ttl = ttl - uint8(i)
		}
		if ttl < 1 {
			ttl = 1
		}
		sealFakeV4(fake, ipHdrLen, ttl)

		_ = w.sock.SendIPv4(fake, dst)
		w.sleep(50 * time.Microsecond)
	}
}

func (w *Worker) sendDesyncCombo(packet []byte, dst net.IP, da *DesyncAttacker) {
	w.tracef("Desync: Combo attack (RST+FIN+ACK)")

	w.sendDesyncRST(packet, dst, &DesyncAttacker{ttl: da.ttl, count: 1})
	w.sleep(500 * time.Microsecond)

	w.sendDesyncFIN(packet, dst, &DesyncAttacker{ttl: da.ttl, count: 1})
	w.sleep(500 * time.Microsecond)

	w.sendDesyncACK(packet, dst, &DesyncAttacker{ttl: da.ttl, count: 2})
}

func (w *Worker) sendDesyncFull(packet []byte, dst net.IP, da *DesyncAttacker) {
	ipHdrLen := int((packet[0] & 0x0F) * 4)
	if len(packet) < ipHdrLen+20 {
		return
	}

	w.tracef("Desync: Full attack sequence")

	origSeq := binary.BigEndian.Uint32(packet[ipHdrLen+4 : ipHdrLen+8])
	tcpHdrLen := int((packet[ipHdrLen+12] >> 4) * 4)
	if tcpHdrLen < 20 || ipHdrLen+tcpHdrLen > len(packet) {
		return
	}
	ttl := dynamicTTL(packet, false, da.ttl)

	synFake := headersOnlyV4(packet, ipHdrLen+tcpHdrLen)
	synFake[ipHdrLen+13] = 0x02
	binary.BigEndian.PutUint32(synFake[ipHdrLen+4:ipHdrLen+8], origSeq-100000)
	sealFakeV4(synFake, ipHdrLen, ttl)
	_ = w.sock.SendIPv4(synFake, dst)

	w.sleep(100 * time.Microsecond)

	for i := 0; i < 3; i++ {
		rstFake := headersOnlyV4(packet, ipHdrLen+tcpHdrLen)
		rstFake[ipHdrLen+13] = 0x04

		seq := origSeq + uint32(i*100)
		binary.BigEndian.PutUint32(rstFake[ipHdrLen+4:ipHdrLen+8], seq)

		sealFakeV4(rstFake, ipHdrLen, ttl)

		_ = w.sock.SendIPv4(rstFake, dst)
		w.sleep(50 * time.Microsecond)
	}

	pushFake := headersOnlyV4(packet, ipHdrLen+tcpHdrLen)
	pushFake[ipHdrLen+13] = 0x18
	sealFakeV4(pushFake, ipHdrLen, ttl)
	_ = w.sock.SendIPv4(pushFake, dst)

	w.sleep(100 * time.Microsecond)

	urgFake := headersOnlyV4(packet, ipHdrLen+tcpHdrLen)
	urgFake[ipHdrLen+13] = 0x39
	binary.BigEndian.PutUint16(urgFake[ipHdrLen+18:ipHdrLen+20], 0xFFFF)
	sealFakeV4(urgFake, ipHdrLen, ttl)
	_ = w.sock.SendIPv4(urgFake, dst)
}

func (w *Worker) ExecuteDesyncIPv6(cfg *config.SetConfig, packet []byte, dst net.IP) {
	if cfg.TCP.Desync.Mode == config.ConfigOff {
		return
	}

	if !hasPlainIPv6Header(packet, ipProtoTCP) {
		w.tracef("Desync v6: skipping %s, the TCP header is not at the fixed IPv6 offset", dst.String())
		return
	}

	da := NewDesyncAttacker(&cfg.TCP)

	switch da.mode {
	case "rst":
		w.sendDesyncRSTv6(packet, dst, da)
	case "fin":
		w.sendDesyncFINv6(packet, dst, da)
	case "ack":
		w.sendDesyncACKv6(packet, dst, da)
	case "combo":
		w.sendDesyncCombov6(packet, dst, da)
	case "full":
		w.sendDesyncFullv6(packet, dst, da)
	default:
		w.sendDesyncCombov6(packet, dst, da)
	}
}

func (w *Worker) sendDesyncRSTv6(packet []byte, dst net.IP, da *DesyncAttacker) {
	if len(packet) < ipv6HdrLen+20 {
		return
	}

	origSeq := binary.BigEndian.Uint32(packet[ipv6HdrLen+4 : ipv6HdrLen+8])
	tcpHdrLen := int((packet[ipv6HdrLen+12] >> 4) * 4)
	if tcpHdrLen < 20 || ipv6HdrLen+tcpHdrLen > len(packet) {
		return
	}

	for i := 0; i < da.count; i++ {
		fake := bytes.Clone(packet[:ipv6HdrLen+tcpHdrLen])

		if i%2 == 0 {
			fake[ipv6HdrLen+13] = 0x04
		} else {
			fake[ipv6HdrLen+13] = 0x14
		}

		var seqOffset int32
		switch i {
		case 0:
			seqOffset = -10000
		case 1:
			seqOffset = 0
		case 2:
			seqOffset = 10000
		default:
			seqOffset = int32(i * 5000)
		}

		newSeq := uint32(int32(origSeq) + seqOffset)
		binary.BigEndian.PutUint32(fake[ipv6HdrLen+4:ipv6HdrLen+8], newSeq)

		if fake[ipv6HdrLen+13] == 0x04 {
			binary.BigEndian.PutUint32(fake[ipv6HdrLen+8:ipv6HdrLen+12], 0)
		}

		sealFakeV6(fake, dynamicTTL(packet, true, da.ttl))

		_ = w.sock.SendIPv6(fake, dst)
		w.sleep(100 * time.Microsecond)
	}
}

func (w *Worker) sendDesyncFINv6(packet []byte, dst net.IP, da *DesyncAttacker) {
	if len(packet) < ipv6HdrLen+20 {
		return
	}

	origSeq := binary.BigEndian.Uint32(packet[ipv6HdrLen+4 : ipv6HdrLen+8])
	origAck := binary.BigEndian.Uint32(packet[ipv6HdrLen+8 : ipv6HdrLen+12])
	tcpHdrLen := int((packet[ipv6HdrLen+12] >> 4) * 4)
	if tcpHdrLen < 20 || ipv6HdrLen+tcpHdrLen > len(packet) {
		return
	}

	for i := 0; i < da.count; i++ {
		fake := bytes.Clone(packet[:ipv6HdrLen+tcpHdrLen])

		fake[ipv6HdrLen+13] = 0x11

		seqOffset := uint32(50000 + i*10000)
		if origSeq > seqOffset {
			binary.BigEndian.PutUint32(fake[ipv6HdrLen+4:ipv6HdrLen+8], origSeq-seqOffset)
		} else {
			binary.BigEndian.PutUint32(fake[ipv6HdrLen+4:ipv6HdrLen+8], 1)
		}

		binary.BigEndian.PutUint32(fake[ipv6HdrLen+8:ipv6HdrLen+12], origAck)

		sealFakeV6(fake, dynamicTTL(packet, true, da.ttl))

		_ = w.sock.SendIPv6(fake, dst)
		w.sleep(200 * time.Microsecond)
	}
}

func (w *Worker) sendDesyncACKv6(packet []byte, dst net.IP, da *DesyncAttacker) {
	if len(packet) < ipv6HdrLen+20 {
		return
	}

	origSeq := binary.BigEndian.Uint32(packet[ipv6HdrLen+4 : ipv6HdrLen+8])
	origAck := binary.BigEndian.Uint32(packet[ipv6HdrLen+8 : ipv6HdrLen+12])
	tcpHdrLen := int((packet[ipv6HdrLen+12] >> 4) * 4)
	if tcpHdrLen < 20 || ipv6HdrLen+tcpHdrLen > len(packet) {
		return
	}
	baseTTL := dynamicTTL(packet, true, da.ttl)

	for i := 0; i < da.count; i++ {
		fake := bytes.Clone(packet[:ipv6HdrLen+tcpHdrLen])

		fake[ipv6HdrLen+13] = 0x10

		var rb [4]byte
		rand.Read(rb[:])
		futureSeq := origSeq + binary.BigEndian.Uint32(rb[:])
		binary.BigEndian.PutUint32(fake[ipv6HdrLen+4:ipv6HdrLen+8], futureSeq)

		futureAck := origAck + uint32(100000*(i+1))
		binary.BigEndian.PutUint32(fake[ipv6HdrLen+8:ipv6HdrLen+12], futureAck)

		ttl := baseTTL
		if uint8(i) >= ttl {
			ttl = 1
		} else {
			ttl = ttl - uint8(i)
		}
		if ttl < 1 {
			ttl = 1
		}
		sealFakeV6(fake, ttl)

		_ = w.sock.SendIPv6(fake, dst)
		w.sleep(50 * time.Microsecond)
	}
}

func (w *Worker) sendDesyncCombov6(packet []byte, dst net.IP, da *DesyncAttacker) {
	w.sendDesyncRSTv6(packet, dst, &DesyncAttacker{ttl: da.ttl, count: 1})
	w.sleep(500 * time.Microsecond)

	w.sendDesyncFINv6(packet, dst, &DesyncAttacker{ttl: da.ttl, count: 1})
	w.sleep(500 * time.Microsecond)

	w.sendDesyncACKv6(packet, dst, &DesyncAttacker{ttl: da.ttl, count: 2})
}

func (w *Worker) sendDesyncFullv6(packet []byte, dst net.IP, da *DesyncAttacker) {
	if len(packet) < ipv6HdrLen+20 {
		return
	}

	origSeq := binary.BigEndian.Uint32(packet[ipv6HdrLen+4 : ipv6HdrLen+8])
	tcpHdrLen := int((packet[ipv6HdrLen+12] >> 4) * 4)
	if tcpHdrLen < 20 || ipv6HdrLen+tcpHdrLen > len(packet) {
		return
	}
	ttl := dynamicTTL(packet, true, da.ttl)

	synFake := bytes.Clone(packet[:ipv6HdrLen+tcpHdrLen])
	synFake[ipv6HdrLen+13] = 0x02
	binary.BigEndian.PutUint32(synFake[ipv6HdrLen+4:ipv6HdrLen+8], origSeq-100000)
	sealFakeV6(synFake, ttl)
	_ = w.sock.SendIPv6(synFake, dst)

	w.sleep(100 * time.Microsecond)

	for i := 0; i < 3; i++ {
		rstFake := bytes.Clone(packet[:ipv6HdrLen+tcpHdrLen])
		rstFake[ipv6HdrLen+13] = 0x04

		seq := origSeq + uint32(i*100)
		binary.BigEndian.PutUint32(rstFake[ipv6HdrLen+4:ipv6HdrLen+8], seq)

		sealFakeV6(rstFake, ttl)

		_ = w.sock.SendIPv6(rstFake, dst)
		w.sleep(50 * time.Microsecond)
	}
}
