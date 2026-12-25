package nfq

import (
	"encoding/binary"
	"errors"
	"math/rand"
	"net"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sni"
	"github.com/daniellavrushin/b4/sock"
)

func ExtractPacketInfoV4(packet []byte) (PacketInfo, bool) {
	if len(packet) < 40 {
		return PacketInfo{}, false
	}
	ipHdrLen := int((packet[0] & 0x0F) * 4)
	if len(packet) < ipHdrLen+20 {
		return PacketInfo{}, false
	}
	tcpHdrLen := int((packet[ipHdrLen+12] >> 4) * 4)
	payloadStart := ipHdrLen + tcpHdrLen
	if payloadStart > len(packet) {
		return PacketInfo{}, false
	}
	payloadLen := len(packet) - payloadStart

	return PacketInfo{
		IPHdrLen:     ipHdrLen,
		TCPHdrLen:    tcpHdrLen,
		PayloadStart: payloadStart,
		PayloadLen:   payloadLen,
		Payload:      packet[payloadStart:],
		Seq0:         binary.BigEndian.Uint32(packet[ipHdrLen+4 : ipHdrLen+8]),
		ID0:          binary.BigEndian.Uint16(packet[4:6]),
		IsIPv6:       false,
	}, true
}

func BuildSegmentV4(packet []byte, pi PacketInfo, payloadSlice []byte, seqOffset uint32, idOffset uint16) []byte {
	segLen := pi.PayloadStart + len(payloadSlice)
	seg := make([]byte, segLen)
	copy(seg[:pi.PayloadStart], packet[:pi.PayloadStart])
	copy(seg[pi.PayloadStart:], payloadSlice)

	binary.BigEndian.PutUint32(seg[pi.IPHdrLen+4:pi.IPHdrLen+8], pi.Seq0+seqOffset)
	binary.BigEndian.PutUint16(seg[4:6], pi.ID0+idOffset)
	binary.BigEndian.PutUint16(seg[2:4], uint16(segLen))

	sock.FixIPv4Checksum(seg[:pi.IPHdrLen])
	sock.FixTCPChecksum(seg)
	return seg
}

func ShuffleSegments(segments []Segment, mode string, r *rand.Rand) {
	switch mode {
	case "full":
		for i := len(segments) - 1; i > 0; i-- {
			j := r.Intn(i + 1)
			segments[i], segments[j] = segments[j], segments[i]
		}
	case "reverse":
		for i, j := 0, len(segments)-1; i < j; i, j = i+1, j-1 {
			segments[i], segments[j] = segments[j], segments[i]
		}
	case "middle":
		if len(segments) > 3 {
			middle := segments[1 : len(segments)-1]
			for i := len(middle) - 1; i > 0; i-- {
				j := r.Intn(i + 1)
				middle[i], middle[j] = middle[j], middle[i]
			}
		} else if len(segments) > 1 {
			for i, j := 0, len(segments)-1; i < j; i, j = i+1, j-1 {
				segments[i], segments[j] = segments[j], segments[i]
			}
		}
	}
}

func (w *Worker) SendSegmentsV4(segs [][]byte, dst net.IP, cfg *config.SetConfig) {
	delay := config.ResolveSeg2Delay(cfg.TCP.Seg2Delay, cfg.TCP.Seg2DelayMax)
	if cfg.Fragmentation.ReverseOrder {
		for i := len(segs) - 1; i >= 0; i-- {
			_ = w.sock.SendIPv4(segs[i], dst)
			if i > 0 && delay > 0 {
				w.sleep(time.Duration(delay) * time.Millisecond)
			}
		}
	} else {
		for i, seg := range segs {
			_ = w.sock.SendIPv4(seg, dst)
			if i < len(segs)-1 && delay > 0 {
				w.sleep(time.Duration(delay) * time.Millisecond)
			}
		}
	}
}

func SetPSH(seg []byte, ipHdrLen int) {
	seg[ipHdrLen+13] |= 0x08
}

func ClearPSH(seg []byte, ipHdrLen int) {
	seg[ipHdrLen+13] &^= 0x08
}

func GetSNISplitPoints(payload []byte, payloadLen int, middleSNI bool, sniPosition int) []int {
	var splits []int

	if middleSNI {
		if sniStart, sniEnd, ok := locateSNI(payload); ok && sniEnd > sniStart {
			sniLen := sniEnd - sniStart
			splits = append(splits, sniStart)
			if sniLen > 6 {
				splits = append(splits, sniStart+sniLen/2)
			}
			splits = append(splits, sniEnd)
		}
	}

	if len(splits) == 0 && sniPosition > 0 && sniPosition < payloadLen {
		splits = append(splits, sniPosition)
	}

	return splits
}

func keepOverlapBehind(segments []Segment, first, overlapped uint32) {
	firstAt, overlappedAt := -1, -1
	for i, s := range segments {
		switch s.Seq {
		case first:
			firstAt = i
		case overlapped:
			overlappedAt = i
		}
	}
	if firstAt >= 0 && overlappedAt >= 0 && overlappedAt < firstAt {
		segments[firstAt], segments[overlappedAt] = segments[overlappedAt], segments[firstAt]
	}
}

func orderDisorderSegments(segments []Segment, mode string, first, secondStart uint32, r *rand.Rand) {
	overlapped, overlaps := uint32(0), false
	if len(segments) >= 2 && segments[1].Seq != secondStart {
		overlapped, overlaps = segments[1].Seq, true
	}
	ShuffleSegments(segments, mode, r)
	if overlaps && mode != "reverse" {
		keepOverlapBehind(segments, first, overlapped)
	}
}

func disorderSplitPoints(frag *config.FragmentationConfig, payload []byte, payloadLen int) []int {
	position := 0
	if !frag.MiddleSNI {
		position = frag.Disorder.SplitPosition
	}
	if splits := GetSNISplitPoints(payload, payloadLen, frag.MiddleSNI, position); len(splits) > 0 {
		return splits
	}
	return []int{1, payloadLen / 2, payloadLen * 3 / 4}
}

func (w *Worker) sendSpaced(send func(packet []byte, dst net.IP) error, dst net.IP, delayMs int, packets ...[]byte) {
	for i, packet := range packets {
		if i > 0 && delayMs > 0 {
			w.sleep(time.Duration(delayMs) * time.Millisecond)
		}
		_ = send(packet, dst)
	}
}

func (w *Worker) SendTwoSegmentsV4(seg1, seg2 []byte, dst net.IP, delay int, reverse bool) {
	if reverse {
		w.tracef("Sending two segments in reverse order to %s", dst.String())
		w.sendSpaced(w.sock.SendIPv4, dst, delay, seg2, seg1)
	} else {
		w.tracef("Sending two segments to %s", dst.String())
		w.sendSpaced(w.sock.SendIPv4, dst, delay, seg1, seg2)
	}
}

func uniqueSorted(splits []int, maxVal int) []int {
	seen := make(map[int]bool)
	result := make([]int, 0, len(splits))
	for _, s := range splits {
		if s > 0 && s < maxVal && !seen[s] {
			seen[s] = true
			result = append(result, s)
		}
	}
	sort.Ints(result)
	return result
}

func locateSNI(payload []byte) (start, end int, ok bool) {
	return sni.LocateServerName(payload)
}

func scanSNIExtension(payload []byte) (start, end int, ok bool) {
	return sni.ScanServerName(payload)
}

func locateSNIInRecord(payload []byte) (start, end int, ok bool) {
	return sni.LocateServerNameInRecord(payload)
}

func SetMaxSeqPSH(segments []Segment, ipHdrLen int, fixChecksum func([]byte)) {
	maxSeqIdx := 0
	for i := range segments {
		if segments[i].Seq > segments[maxSeqIdx].Seq {
			maxSeqIdx = i
		}
	}
	for i, seg := range segments {
		for _, data := range [][]byte{seg.Data, seg.Plain} {
			if data == nil {
				continue
			}
			ClearPSH(data, ipHdrLen)
			if i == maxSeqIdx {
				SetPSH(data, ipHdrLen)
			}
			fixChecksum(data)
		}
	}
}

func (w *Worker) sendOverlapped(cfg *config.SetConfig, seg Segment, dst net.IP, send func(Segment) error) {
	err := send(seg)
	if seg.Plain == nil || !errors.Is(err, syscall.EMSGSIZE) {
		return
	}
	w.warnOverlapSend(cfg, len(seg.Data), dst, err)
	_ = send(Segment{Data: seg.Plain, Seq: seg.Seq + uint32(len(seg.Data)-len(seg.Plain))})
}

const maxFakesPerSegment = 11

func fakesPerSegment(count, countMax int) int {
	return min(max(config.ResolveRange(count, countMax), 1), maxFakesPerSegment)
}

func (w *Worker) sendOverlapFakes(ip *tcpFamily, cfg *config.SetConfig, packet []byte, pi PacketInfo, seg Segment, dst net.IP, count int) {
	pattern := cfg.Fragmentation.SeqOverlapBytes
	payloadLen := len(seg.Data) - pi.PayloadStart
	if len(pattern) == 0 || len(pattern) > payloadLen {
		return
	}
	for range count {
		if fake := ip.fakeOverlap(packet, pi, payloadLen, seg.Seq-pi.Seq0, pattern, cfg.Faking.TTL); fake != nil {
			_ = ip.send(w, fake, dst)
			w.sleep(50 * time.Microsecond)
		}
	}
}

func GetComboSplitPoints(payload []byte, payloadLen int, combo *config.ComboFragConfig, middleSNI bool) []int {
	splits := []int{}

	if combo.FirstByteSplit {
		splits = append(splits, 1)
	}

	if combo.ExtensionSplit {
		if extSplit := findPreSNIExtensionPoint(payload); extSplit > 1 && extSplit < payloadLen-5 {
			splits = append(splits, extSplit)
		}
	}

	if middleSNI {
		if sniStart, sniEnd, ok := locateSNI(payload); ok && sniEnd > sniStart {
			sniLen := sniEnd - sniStart
			if sniStart > 2 {
				splits = append(splits, sniStart-1)
			}
			splits = append(splits, sniStart+sniLen/2)
			if sniLen > 15 {
				splits = append(splits, sniStart+sniLen*3/4)
			}
		}
	}

	if combo.LabelSplit {
		splits = append(splits, labelSplitPoints(payload)...)
	}

	return splits
}

func labelSplitPoints(payload []byte) []int {
	start, end, ok := locateSNI(payload)
	if !ok {
		return nil
	}
	labels := strings.Split(string(payload[start:end]), ".")
	if len(labels) > 1 {
		labels = labels[:len(labels)-1]
	}
	cuts := make([]int, 0, len(labels))
	for _, label := range labels {
		cuts = append(cuts, start+(len(label)+1)/2)
		start += len(label) + 1
	}
	return cuts
}

func GetDisorderJitter(disorder *config.DisorderFragConfig) (minJitter, maxJitter int) {
	minJitter = disorder.MinJitterUs
	maxJitter = disorder.MaxJitterUs
	if minJitter <= 0 {
		minJitter = 1000
	}
	if maxJitter <= minJitter {
		maxJitter = minJitter + 2000
	}
	return
}

func BuildValidSplits(splits []int, payloadLen int) []int {
	validSplits := []int{0}
	for _, s := range splits {
		if s > 0 && s < payloadLen {
			validSplits = append(validSplits, s)
		}
	}
	validSplits = append(validSplits, payloadLen)
	return validSplits
}

func BuildSeqOverlapSegmentV4(packet []byte, pi PacketInfo, origPayload []byte, origStartOffset int, seqovlLen int, pattern []byte, idOffset uint16) []byte {
	if seqovlLen <= 0 || len(pattern) == 0 {
		return BuildSegmentV4(packet, pi, origPayload, uint32(origStartOffset), idOffset)
	}
	ext := make([]byte, seqovlLen+len(origPayload))
	for i := 0; i < seqovlLen; i++ {
		ext[i] = pattern[i%len(pattern)]
	}
	copy(ext[seqovlLen:], origPayload)
	seqOffset := uint32(origStartOffset) - uint32(seqovlLen)
	return BuildSegmentV4(packet, pi, ext, seqOffset, idOffset)
}

func BuildFakeOverlapSegmentV4(packet []byte, pi PacketInfo, payloadLen int, seqOffset uint32, fakePattern []byte, fakeTTL uint8) []byte {
	if payloadLen <= 0 {
		return nil
	}

	segLen := pi.PayloadStart + payloadLen
	seg := make([]byte, segLen)
	copy(seg[:pi.PayloadStart], packet[:pi.PayloadStart])

	patLen := len(fakePattern)
	if patLen == 0 {
		for i := 0; i < payloadLen; i++ {
			seg[pi.PayloadStart+i] = byte((i * 7) & 0xFF)
		}
	} else {
		for i := 0; i < payloadLen; i++ {
			seg[pi.PayloadStart+i] = fakePattern[i%patLen]
		}
	}

	binary.BigEndian.PutUint32(seg[pi.IPHdrLen+4:pi.IPHdrLen+8], pi.Seq0+seqOffset)
	binary.BigEndian.PutUint16(seg[4:6], sock.DistinctIPID(pi.ID0))
	binary.BigEndian.PutUint16(seg[2:4], uint16(segLen))

	seg[8] = dynamicTTL(packet, false, fakeTTL)

	seg[pi.IPHdrLen+13] &^= 0x08

	sock.FixIPv4Checksum(seg[:pi.IPHdrLen])
	sock.FixTCPChecksum(seg)
	corruptTCPChecksum(seg, pi.IPHdrLen)

	return seg
}
