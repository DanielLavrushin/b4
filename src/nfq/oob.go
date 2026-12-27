package nfq

import (
	"encoding/binary"
	"net"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sock"
)

const oobFakeTTL = 3

func (w *Worker) oobPlan(frag *config.FragmentationConfig, payload []byte, label any) (pos int, char byte) {
	pos = config.ResolveRange(frag.OOBPosition, frag.OOBPositionMax)
	if pos <= 0 {
		pos = 1
	}

	if frag.MiddleSNI {
		if sniStart, sniEnd, ok := locateSNI(payload); ok && sniEnd > sniStart {
			pos = sniStart + (sniEnd-sniStart)/2
			w.tracef("%s: SNI at %d-%d, injecting at %d", label, sniStart, sniEnd, pos)
		}
	}

	if pos >= len(payload) {
		pos = len(payload) / 2
	}
	if pos <= 0 {
		pos = 1
	}

	char = frag.OOBChar
	if char == 0 {
		char = 'x'
	}

	w.tracef("%s: Injecting fake 0x%02x at pos %d of %d bytes", label, char, pos, len(payload))
	return pos, char
}

func (w *Worker) sendOOBFragments(cfg *config.SetConfig, packet []byte, dst net.IP) {
	pi, ok := ExtractPacketInfoV4(packet)
	if !ok || pi.PayloadLen <= 0 {
		_ = w.sock.SendIPv4(packet, dst)
		return
	}

	oobPos, oobChar := w.oobPlan(&cfg.Fragmentation, pi.Payload, "OOB")
	seg2delay := config.ResolveSeg2Delay(cfg.TCP.Seg2Delay, cfg.TCP.Seg2DelayMax)

	seg1 := BuildSegmentV4(packet, pi, pi.Payload[:oobPos], 0, 0)

	fake := BuildSegmentV4(packet, pi, []byte{oobChar}, uint32(oobPos), 0)
	fake[pi.IPHdrLen+13] |= 0x20
	binary.BigEndian.PutUint16(fake[pi.IPHdrLen+18:pi.IPHdrLen+20], 1)
	fake[8] = cfg.Faking.TTL
	if fake[8] == 0 {
		fake[8] = oobFakeTTL
	}
	sock.SetDistinctIPID(fake, packet)
	sock.FixIPv4Checksum(fake[:pi.IPHdrLen])
	sock.FixTCPChecksum(fake)

	switch cfg.Faking.Strategy {
	case "tcp_check":
		corruptTCPChecksum(fake, pi.IPHdrLen)
	case "md5sum":
		corruptTCPChecksum(fake, pi.IPHdrLen)
		fake[10] ^= 0xFF
	}

	seg2 := BuildSegmentV4(packet, pi, pi.Payload[oobPos:], uint32(oobPos), 2)
	seg2[pi.IPHdrLen+13] &^= 0x20
	binary.BigEndian.PutUint16(seg2[pi.IPHdrLen+18:pi.IPHdrLen+20], 0)
	sock.FixTCPChecksum(seg2)

	if cfg.Fragmentation.ReverseOrder {
		w.sendSpaced(w.sock.SendIPv4, dst, seg2delay, seg2, fake, seg1)
	} else {
		w.sendSpaced(w.sock.SendIPv4, dst, seg2delay, seg1, fake, seg2)
	}

	w.tracef("OOB: Sent seg1=%d, fake=%d (TTL=%d), seg2=%d bytes", len(seg1), len(fake), fake[8], len(seg2))
}

func (w *Worker) sendOOBFragmentsV6(cfg *config.SetConfig, packet []byte, dst net.IP) {
	pi, ok := ExtractPacketInfoV6(packet)
	if !ok || pi.PayloadLen <= 0 {
		_ = w.sock.SendIPv6(packet, dst)
		return
	}

	oobPos, oobChar := w.oobPlan(&cfg.Fragmentation, pi.Payload, "OOB v6")
	seg2delay := config.ResolveSeg2Delay(cfg.TCP.Seg2Delay, cfg.TCP.Seg2DelayMax)

	seg1 := BuildSegmentV6(packet, pi, pi.Payload[:oobPos], 0)

	fake := BuildSegmentV6(packet, pi, []byte{oobChar}, uint32(oobPos))
	fake[pi.IPHdrLen+13] |= 0x20
	binary.BigEndian.PutUint16(fake[pi.IPHdrLen+18:pi.IPHdrLen+20], 1)
	fake[7] = cfg.Faking.TTL
	if fake[7] == 0 {
		fake[7] = oobFakeTTL
	}
	sock.FixTCPChecksumV6(fake)

	switch cfg.Faking.Strategy {
	case "tcp_check", "md5sum":
		corruptTCPChecksum(fake, pi.IPHdrLen)
	}

	seg2 := BuildSegmentV6(packet, pi, pi.Payload[oobPos:], uint32(oobPos))
	seg2[pi.IPHdrLen+13] &^= 0x20
	binary.BigEndian.PutUint16(seg2[pi.IPHdrLen+18:pi.IPHdrLen+20], 0)
	sock.FixTCPChecksumV6(seg2)

	if cfg.Fragmentation.ReverseOrder {
		w.sendSpaced(w.sock.SendIPv6, dst, seg2delay, seg2, fake, seg1)
	} else {
		w.sendSpaced(w.sock.SendIPv6, dst, seg2delay, seg1, fake, seg2)
	}

	w.tracef("OOB v6: Sent seg1=%d, fake=%d (hop=%d), seg2=%d bytes", len(seg1), len(fake), fake[7], len(seg2))
}
