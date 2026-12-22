package nfq

import (
	"encoding/binary"
	"net"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/quic"
	"github.com/daniellavrushin/b4/sock"
)

// dropAndInjectQUIV6 handles QUIC (UDP) packet manipulation for IPv6
func (w *Worker) dropAndInjectQUICV6(cfg *config.SetConfig, raw []byte, dst net.IP) {
	if !hasPlainIPv6Header(raw, ipProtoUDP) {
		log.Tracef("QUIC v6: passing %s through untouched, the UDP header is not at the fixed IPv6 offset", dst.String())
		_ = w.sock.SendIPv6(raw, dst)
		return
	}

	seg2d := config.ResolveSeg2Delay(cfg.UDP.Seg2Delay, cfg.UDP.Seg2DelayMax)
	if cfg.UDP.Mode != "fake" {
		return
	}

	ipv6HdrLen := 40
	var realPayload []byte
	if len(raw) >= ipv6HdrLen+8 {
		realPayload = raw[ipv6HdrLen+8:]
	}

	if cfg.UDP.FakeSeqLength > 0 {
		for i := 0; i < cfg.UDP.FakeSeqLength; i++ {
			payload, fakeLen := udpFakePayload(&cfg.UDP, min(cfg.UDP.FakeLen, maxUDPFakeLenV6), realPayload)
			fake, ok := sock.BuildFakeUDPFromOriginalV6(raw, fakeLen, cfg.Faking.TTL, payload)
			if ok {
				if cfg.UDP.FakingStrategy == "checksum" {
					corruptUDPChecksum(fake, IPv6HeaderLen)
				}
				if err := w.sock.SendIPv6(fake, dst); err != nil {
					w.warnUDPFakeSend(cfg, len(fake), dst, err)
				}
				if seg2d > 0 {
					w.sleep(time.Duration(seg2d) * time.Millisecond)
				}
			}
		}
	}

	if !quic.LooksLikeQUIC(realPayload) {
		_ = w.sock.SendIPv6(raw, dst)
		return
	}

	splitPos := 24
	if sniOff, sniLen := quic.LocateSNIOffset(realPayload); sniOff > 0 && sniLen > 0 {
		splitPos = sniOff + sniLen/2
	}

	frags, ok := sock.IPv6FragmentUDP(raw, splitPos)
	if !ok {
		_ = w.sock.SendIPv6(raw, dst)
		return
	}

	first, second := sock.UDPFragmentsInOrder(frags, cfg.QUICFragmentsHeadFirst())
	w.SendTwoSegmentsV6(first, second, dst, seg2d, false)
}

func (w *Worker) dropAndInjectTCPv6(cfg *config.SetConfig, raw []byte, dst net.IP, fakes bool) {
	if burst := w.injectTCPv6(cfg, raw, dst, fakes); burst != nil {
		burst()
	}
}

func (w *Worker) injectTCPv6(cfg *config.SetConfig, raw []byte, dst net.IP, fakes bool) func() {
	if !hasPlainIPv6Header(raw, ipProtoTCP) {
		log.Tracef("TCP v6: passing %s through untouched, the TCP header is not at the fixed IPv6 offset", dst.String())
		_ = w.sock.SendIPv6(raw, dst)
		return nil
	}

	if len(raw) < 60 { // IPv6 header (40) + TCP header (20 min)
		_ = w.sock.SendIPv6(raw, dst)
		return nil
	}

	ipv6HdrLen := 40
	tcpHdrLen := int((raw[ipv6HdrLen+12] >> 4) * 4)
	payloadStart := ipv6HdrLen + tcpHdrLen
	payloadLen := len(raw) - payloadStart

	if payloadLen <= 0 {
		_ = w.sock.SendIPv6(raw, dst)
		return nil
	}

	raw = w.applyHTTPMethodEOL(cfg, raw)

	if cfg.Faking.SNIMutation.Mode != config.ConfigOff {
		raw = w.MutateClientHelloV6(cfg, raw, dst)
	}

	if cfg.TCP.Desync.Mode != config.ConfigOff {
		w.ExecuteDesyncIPv6(cfg, raw, dst)
		w.sleep(time.Duration(config.ResolveSeg2Delay(cfg.TCP.Seg2Delay, cfg.TCP.Seg2DelayMax)) * time.Millisecond)
	}

	if cfg.TCP.Win.Mode != config.ConfigOff {
		w.ManipulateWindowIPv6(cfg, raw, dst)
	}

	if fakes && cfg.Faking.SNI && cfg.Faking.SNISeqLength > 0 {
		w.sendFakeSNISequencev6(cfg, raw, dst)
	}

	strategy := config.ResolveStrategyPool(cfg.Fragmentation.StrategyPool, cfg.Fragmentation.Strategy)

	switch strategy {
	case "tcp":
		w.sendTCPSegmentsv6(cfg, raw, dst)
	case "ip":
		w.sendIPFragmentsv6(cfg, raw, dst)
	case "oob":
		w.sendOOBFragmentsV6(cfg, raw, dst)
	case "tls":
		w.sendTLSFragmentsV6(cfg, raw, dst)
	case "disorder":
		w.sendDisorderFragmentsV6(cfg, raw, dst)
	case "extsplit":
		w.sendExtSplitFragmentsV6(cfg, raw, dst)
	case "firstbyte":
		w.sendFirstByteDesyncV6(cfg, raw, dst)
	case "combo":
		w.sendComboFragmentsV6(cfg, raw, dst, fakes)
	case "hybrid":
		w.sendHybridFragmentsV6(cfg, raw, dst, fakes)
	case "none":
		_ = w.sock.SendIPv6(raw, dst)
	default:
		w.sendComboFragmentsV6(cfg, raw, dst, fakes)
	}

	if cfg.TCP.Desync.PostDesync {
		return w.postDesyncLater(func() { w.sendPostDesyncRSTv6(cfg, raw, dst) })
	}
	return nil
}

func (w *Worker) sendTCPSegmentsv6(cfg *config.SetConfig, packet []byte, dst net.IP) {
	ipv6HdrLen := 40
	tcpHdrLen := int((packet[ipv6HdrLen+12] >> 4) * 4)
	seg2d := config.ResolveSeg2Delay(cfg.TCP.Seg2Delay, cfg.TCP.Seg2DelayMax)

	totalLen := len(packet)
	payloadStart := ipv6HdrLen + tcpHdrLen
	payloadLen := totalLen - payloadStart

	if payloadLen <= 0 {
		_ = w.sock.SendIPv6(packet, dst)
		return
	}

	payload := packet[payloadStart:]
	p1 := config.ResolveRange(cfg.Fragmentation.SNIPosition, cfg.Fragmentation.SNIPositionMax)
	validP1 := p1 > 0 && p1 < payloadLen

	p2 := -1
	if cfg.Fragmentation.MiddleSNI {
		if s, e, ok := locateSNI(payload); ok && e-s >= 4 {
			sniLen := e - s
			if sniLen > 30 {
				p2 = e - 12
			} else {
				p2 = s + sniLen/2
			}
		}
	}

	// Ensure p2 is within bounds
	if p2 >= payloadLen {
		p2 = payloadLen - 1
	}

	validP2 := p2 > 0 && p2 < payloadLen && (!validP1 || p2 != p1)

	if !validP1 && !validP2 {
		p1 = 1
		validP1 = p1 < payloadLen
	}

	if validP1 && validP2 && p2 < p1 {
		p1, p2 = p2, p1
	}

	// Three-segment case when both positions are valid
	if validP1 && validP2 {
		seg1Len := payloadStart + p1
		seg2Len := payloadStart + (p2 - p1)
		seg3Len := payloadStart + (payloadLen - p2)

		seg1 := make([]byte, seg1Len)
		copy(seg1, packet[:seg1Len])

		seg2 := make([]byte, seg2Len)
		copy(seg2[:payloadStart], packet[:payloadStart])
		copy(seg2[payloadStart:], payload[p1:p2])

		seg3 := make([]byte, seg3Len)
		copy(seg3[:payloadStart], packet[:payloadStart])
		copy(seg3[payloadStart:], payload[p2:])

		// Update IPv6 payload length for seg1
		binary.BigEndian.PutUint16(seg1[4:6], uint16(seg1Len-ipv6HdrLen))
		sock.FixTCPChecksumV6(seg1)

		// Update seg2 TCP sequence and IPv6 payload length
		seq0 := binary.BigEndian.Uint32(packet[ipv6HdrLen+4 : ipv6HdrLen+8])
		binary.BigEndian.PutUint32(seg2[ipv6HdrLen+4:ipv6HdrLen+8], seq0+uint32(p1))
		binary.BigEndian.PutUint16(seg2[4:6], uint16(seg2Len-ipv6HdrLen))
		sock.FixTCPChecksumV6(seg2)

		// Update seg3 TCP sequence and IPv6 payload length
		binary.BigEndian.PutUint32(seg3[ipv6HdrLen+4:ipv6HdrLen+8], seq0+uint32(p2))
		binary.BigEndian.PutUint16(seg3[4:6], uint16(seg3Len-ipv6HdrLen))
		sock.FixTCPChecksumV6(seg3)

		if cfg.Fragmentation.ReverseOrder {
			_ = w.sock.SendIPv6(seg2, dst)
			if seg2d > 0 {
				w.sleep(time.Duration(seg2d) * time.Millisecond)
			}
			_ = w.sock.SendIPv6(seg1, dst)
			if seg2d > 0 {
				w.sleep(time.Duration(seg2d) * time.Millisecond)
			}
			_ = w.sock.SendIPv6(seg3, dst)
		} else {
			_ = w.sock.SendIPv6(seg1, dst)
			if seg2d > 0 {
				w.sleep(time.Duration(seg2d) * time.Millisecond)
			}
			_ = w.sock.SendIPv6(seg2, dst)
			if seg2d > 0 {
				w.sleep(time.Duration(seg2d) * time.Millisecond)
			}
			_ = w.sock.SendIPv6(seg3, dst)
		}
		return
	}

	// Two-segment case (fallback)
	splitPos := p1
	if !validP1 {
		splitPos = p2
	}

	seg1Len := payloadStart + splitPos
	seg1 := make([]byte, seg1Len)
	copy(seg1, packet[:seg1Len])

	seg2Len := payloadStart + (payloadLen - splitPos)
	seg2 := make([]byte, seg2Len)
	copy(seg2[:payloadStart], packet[:payloadStart])
	copy(seg2[payloadStart:], packet[payloadStart+splitPos:])

	// Update IPv6 payload length for seg1
	binary.BigEndian.PutUint16(seg1[4:6], uint16(seg1Len-ipv6HdrLen))
	sock.FixTCPChecksumV6(seg1)

	// Update seg2 TCP sequence and IPv6 payload length
	seq := binary.BigEndian.Uint32(seg2[ipv6HdrLen+4 : ipv6HdrLen+8])
	binary.BigEndian.PutUint32(seg2[ipv6HdrLen+4:ipv6HdrLen+8], seq+uint32(splitPos))
	binary.BigEndian.PutUint16(seg2[4:6], uint16(seg2Len-ipv6HdrLen))
	sock.FixTCPChecksumV6(seg2)
	w.SendTwoSegmentsV6(seg1, seg2, dst, seg2d, cfg.Fragmentation.ReverseOrder)
}

func (w *Worker) sendIPFragmentsv6(cfg *config.SetConfig, packet []byte, dst net.IP) {
	seg2d := config.ResolveSeg2Delay(cfg.TCP.Seg2Delay, cfg.TCP.Seg2DelayMax)
	ipv6HdrLen := 40

	if len(packet) < ipv6HdrLen+20 {
		_ = w.sock.SendIPv6(packet, dst)
		return
	}

	tcpHdrLen := int((packet[ipv6HdrLen+12] >> 4) * 4)
	payloadStart := ipv6HdrLen + tcpHdrLen
	payloadLen := len(packet) - payloadStart

	if payloadLen <= 0 {
		_ = w.sock.SendIPv6(packet, dst)
		return
	}

	payload := packet[payloadStart:]

	splitPos := config.ResolveRange(cfg.Fragmentation.SNIPosition, cfg.Fragmentation.SNIPositionMax)

	if cfg.Fragmentation.MiddleSNI {
		if s, e, ok := locateSNI(payload); ok && e-s >= 4 {
			sniLen := e - s
			if sniLen > 30 {
				splitPos = e - 12
			} else {
				splitPos = s + sniLen/2
			}
		}
	}

	if splitPos <= 0 || splitPos >= payloadLen {
		_ = w.sock.SendIPv6(packet, dst)
		return
	}

	// Adjust splitPos to be relative to IP payload (not TCP payload)
	adjustedSplit := tcpHdrLen + splitPos

	// Align to 8 bytes (IPv6 fragmentation requirement)
	adjustedSplit = (adjustedSplit + 7) &^ 7
	if adjustedSplit < tcpHdrLen {
		adjustedSplit = (tcpHdrLen + 7) &^ 7
	}

	ipPayloadLen := len(packet) - ipv6HdrLen
	if adjustedSplit >= ipPayloadLen {
		adjustedSplit = ipPayloadLen - 8
		adjustedSplit = adjustedSplit &^ 7
		if adjustedSplit < 8 {
			_ = w.sock.SendIPv6(packet, dst)
			return
		}
	}

	fragments, ok := sock.IPv6FragmentPacket(packet, adjustedSplit)
	if !ok {
		_ = w.sock.SendIPv6(packet, dst)
		return
	}

	w.SendTwoSegmentsV6(fragments[0], fragments[1], dst, seg2d, cfg.Fragmentation.ReverseOrder)
}

// sendFakeSNISequencev6 sends a sequence of fake SNI packets for IPv6
func (w *Worker) sendFakeSNISequencev6(cfg *config.SetConfig, original []byte, dst net.IP) {
	faking := cfg.Faking
	if !faking.SNI || faking.SNISeqLength <= 0 {
		return
	}

	if !hasPlainIPv6Header(original, ipProtoTCP) {
		log.Tracef("Fake SNI v6: skipping %s, the TCP header is not at the fixed IPv6 offset", dst.String())
		return
	}

	w.traceFakePayload(&faking)
	fake := sock.BuildFakeSNIPacketV6(original, cfg)
	if fake == nil {
		return
	}
	badsum := !sock.TCPChecksumValidV6(fake)
	if badsum && faking.Strategy == "timestamp" {
		w.warnTimestampFallback(cfg, original, 40, net.IP(original[8:24]), dst)
	}
	md5 := faking.MD5OnFake || faking.Strategy == "md5sum"
	if md5 {
		fakePayloadStart := IPv6HeaderLen + int(fake[IPv6HeaderLen+12]>>4)*4
		if over := md5OptionOverrun(fake, original, fakePayloadStart); over > 0 {
			if faking.Strategy == "md5sum" {
				fake = trimFakePayload(fake, fakePayloadStart, over)
			} else {
				log.Tracef("Fake SNI v6 to %s: the TCP MD5 option would make the fake longer than the full real segment, sending it without", dst.String())
				md5 = false
			}
		}
	}
	if md5 {
		withMD5, ok := sock.AddTCPMD5Option(fake, true)
		if !ok && faking.Strategy == "md5sum" {
			log.Tracef("Fake SNI v6 to %s: no room for the TCP MD5 option, MD5 Sum fake not sent", dst.String())
			return
		}
		if !ok {
			log.Tracef("Fake SNI v6 to %s: no room for the TCP MD5 option, sending it without", dst.String())
		}
		fake = withMD5
		if badsum {
			sock.FixTCPChecksumV6(fake)
			sock.CorruptTCPChecksumV6(fake)
		}
	}

	ipv6HdrLen := 40

	for i := 0; i < faking.SNISeqLength; i++ {
		if err := w.sock.SendIPv6(fake, dst); err != nil {
			w.warnFakeSend(cfg, len(fake), dst, err)
		}

		// Update for next iteration
		if i+1 < faking.SNISeqLength {
			// Adjust sequence number for non-past/rand strategies
			if faking.Strategy != "pastseq" && faking.Strategy != "randseq" {
				tcpHdrLen := int((fake[ipv6HdrLen+12] >> 4) * 4)
				payloadLen := len(fake) - (ipv6HdrLen + tcpHdrLen)
				seq := binary.BigEndian.Uint32(fake[ipv6HdrLen+4 : ipv6HdrLen+8])
				binary.BigEndian.PutUint32(fake[ipv6HdrLen+4:ipv6HdrLen+8], seq+uint32(payloadLen))
				sock.FixTCPChecksumV6(fake)
				if badsum {
					sock.CorruptTCPChecksumV6(fake)
				}
			}
		}
	}
}
