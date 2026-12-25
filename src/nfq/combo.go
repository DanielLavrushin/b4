package nfq

import (
	"encoding/binary"
	"net"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sock"
)

func (w *Worker) sendComboFragments(cfg *config.SetConfig, packet []byte, dst net.IP, fakes bool) {
	w.sendCombo(&tcpOverIPv4, cfg, packet, dst, fakes)
}

func (w *Worker) sendComboFragmentsV6(cfg *config.SetConfig, packet []byte, dst net.IP, fakes bool) {
	w.sendCombo(&tcpOverIPv6, cfg, packet, dst, fakes)
}

func (w *Worker) sendCombo(ip *tcpFamily, cfg *config.SetConfig, packet []byte, dst net.IP, fakes bool) {
	pi, ok := ip.parse(packet)
	if !ok || pi.PayloadLen < 20 {
		_ = ip.send(w, packet, dst)
		return
	}

	combo := &cfg.Fragmentation.Combo

	if fakes && combo.DecoyEnabled {
		ip.decoy(w, cfg, packet, pi, dst)
	}

	splits := GetComboSplitPoints(pi.Payload, pi.PayloadLen, combo, cfg.Fragmentation.MiddleSNI)
	splits = uniqueSorted(splits, pi.PayloadLen)

	if len(splits) < 1 {
		splits = []int{pi.PayloadLen / 2}
	}

	seqovlPattern := cfg.Fragmentation.SeqOverlapBytes
	seqovlLen := len(seqovlPattern)

	segments := make([]Segment, 0, len(splits)+1)
	prevEnd := 0

	for idx, splitPos := range splits {
		if splitPos <= prevEnd {
			continue
		}
		seg := ip.segment(packet, pi, pi.Payload[prevEnd:splitPos], uint32(prevEnd), uint16(idx))
		segments = append(segments, Segment{Data: seg, Seq: pi.Seq0 + uint32(prevEnd)})
		prevEnd = splitPos
	}

	if prevEnd < pi.PayloadLen {
		seg := ip.segment(packet, pi, pi.Payload[prevEnd:], uint32(prevEnd), uint16(len(segments)))
		segments = append(segments, Segment{Data: seg, Seq: pi.Seq0 + uint32(prevEnd)})
	}

	if len(segments) == 0 {
		_ = ip.send(w, packet, dst)
		return
	}

	if seqovlLength := cfg.Fragmentation.SeqOverlapLength; seqovlLength > 0 && seqovlLen > 0 && startsMessage(pi.Payload) && w.streams.Starts(packet, pi.IPHdrLen, pi.Seq0) {
		first := segments[0]
		startOff := int(first.Seq - pi.Seq0)
		payloadLen := len(first.Data) - pi.PayloadStart
		if startOff >= 0 && startOff+payloadLen <= pi.PayloadLen {
			origPayload := pi.Payload[startOff : startOff+payloadLen]
			segments[0] = Segment{
				Data:  ip.seqOverlap(packet, pi, origPayload, startOff, seqovlLength, seqovlPattern, 0),
				Plain: first.Data,
				Seq:   pi.Seq0 + uint32(startOff) - uint32(seqovlLength),
			}
		}
	}

	r := w.rand()
	ShuffleSegments(segments, combo.ShuffleMode, r)
	SetMaxSeqPSH(segments, pi.IPHdrLen, ip.fixChecksum)

	firstDelayMs := config.ResolveRange(combo.FirstDelayMs, combo.FirstDelayMsMax)
	if firstDelayMs <= 0 {
		firstDelayMs = 100
	}
	jitterMaxUs := config.ResolveRange(combo.JitterMaxUs, combo.JitterMaxUsMax)
	if jitterMaxUs <= 0 {
		jitterMaxUs = 2000
	}

	perSegment := fakesPerSegment(combo.FakePerSegCount, combo.FakePerSegCountMax)

	for i, seg := range segments {
		w.sendOverlapped(cfg, seg, dst, func(seg Segment) error {
			if combo.FakePerSegment || i == 0 {
				w.sendOverlapFakes(ip, cfg, packet, pi, seg, dst, perSegment)
			}
			return ip.send(w, seg.Data, dst)
		})

		if i == 0 {
			jitter := r.Intn(firstDelayMs/3 + 1)
			w.sleep(time.Duration(firstDelayMs+jitter) * time.Millisecond)
		} else if i < len(segments)-1 {
			w.sleep(time.Duration(r.Intn(jitterMaxUs)) * time.Microsecond)
		}
	}
}

const decoyMaxLen = 680

func decoyBlob(fk *config.FakingConfig, blob, realPayload []byte) []byte {
	if len(fk.TLSMod) > 0 {
		blob = sock.ApplyTLSMod(blob, realPayload, sock.ParseTLSMod(fk.TLSMod))
	}
	if len(blob) > decoyMaxLen {
		blob = blob[:decoyMaxLen]
		sock.FixTLSRecordLength(blob)
	}
	return blob
}

func (w *Worker) sendDecoyPacket(cfg *config.SetConfig, packet []byte, pi PacketInfo, dst net.IP) {

	w.tracef("sendDecoyPacket: Sending decoy fragment packet to %s, set: %s", dst.String(), cfg.Name)
	fakeBlob := sock.GetPayload(&cfg.Faking)

	if len(fakeBlob) < 3 {
		w.warnf("Not enough fake payload for fragmentation, need at least 3 bytes")
		return
	}

	fakeBlob = decoyBlob(&cfg.Faking, fakeBlob, pi.Payload)

	// Build fake packet with this blob as payload
	fakePacket := make([]byte, pi.PayloadStart+len(fakeBlob))
	copy(fakePacket[:pi.PayloadStart], packet[:pi.PayloadStart])
	copy(fakePacket[pi.PayloadStart:], fakeBlob)

	// Update IP length
	binary.BigEndian.PutUint16(fakePacket[2:4], uint16(len(fakePacket)))

	// Set dynamic TTL so it looks plausible to DPI but won't reach server
	fakePacket[8] = dynamicTTL(packet, false, cfg.Faking.TTL)

	sock.FixIPv4Checksum(fakePacket[:pi.IPHdrLen])
	sock.FixTCPChecksum(fakePacket)

	splitPos := 2
	decoy := pi
	decoy.ID0 = sock.DistinctIPID(pi.ID0)

	// Segment 1: first 2 bytes, WITH MD5
	seg1 := BuildSegmentV4(fakePacket, decoy, fakeBlob[:splitPos], 0, 0)
	ClearPSH(seg1, pi.IPHdrLen)
	sock.FixTCPChecksum(seg1)

	// Segment 2: rest of fake blob, WITH MD5
	seg2 := BuildSegmentV4(fakePacket, decoy, fakeBlob[splitPos:], uint32(splitPos), 1)

	_ = w.sock.SendIPv4(seg1, dst)
	w.sleep(50 * time.Microsecond)
	_ = w.sock.SendIPv4(seg2, dst)

	if seg2d := config.ResolveSeg2Delay(cfg.TCP.Seg2Delay, cfg.TCP.Seg2DelayMax); seg2d > 0 {
		w.sleep(time.Duration(seg2d) * time.Millisecond)
	}
}
