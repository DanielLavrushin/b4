package nfq

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/engine"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/quic"
	"github.com/daniellavrushin/b4/sock"
	"github.com/florianl/go-nfqueue"
	"github.com/mdlayher/netlink"
)

const workerStopGrace = 2 * time.Second

// Support kernels < 3.8 by performing NFQUEUE PF_UNBIND/PF_BIND for the given family.
func pfBind(con *netlink.Conn, family uint8) error {
	const (
		nfnlSubSysQueue      = 0x03
		nfQnlMsgConfig       = 2
		nfQaCfgCmd           = 1
		nfUlnlCfgCmdPfUnbind = 4
		nfUlnlCfgCmdPfBind   = 3
		nfnetlinkV0          = 0
	)

	for _, cmd := range []byte{nfUlnlCfgCmdPfUnbind, nfUlnlCfgCmdPfBind} {
		attrs, err := netlink.MarshalAttributes([]netlink.Attribute{
			{Type: nfQaCfgCmd, Data: []byte{cmd, 0x0, 0x0, family}},
		})
		if err != nil {
			return err
		}
		hdr := make([]byte, 2)
		binary.BigEndian.PutUint16(hdr, 0)
		data := append([]byte{syscall.AF_UNSPEC, nfnetlinkV0}, hdr...)
		data = append(data, attrs...)

		req := netlink.Message{
			Header: netlink.Header{
				Type:  netlink.HeaderType((nfnlSubSysQueue << 8) | nfQnlMsgConfig),
				Flags: netlink.Request | netlink.Acknowledge,
			},
			Data: data,
		}
		reply, err := con.Execute(req)
		if err != nil {
			return err
		}
		if err := netlink.Validate(req, reply); err != nil {
			return err
		}
	}
	return nil
}

func injectorMark(cfg *config.Config) uint {
	if cfg.Queue.IsDiscovery || cfg.Queue.Mark == 0 {
		return cfg.Queue.Mark
	}
	return cfg.Queue.Mark | engine.InjectedMarkBit
}

func selfInjectedBits(queueMark uint32) uint32 {
	return queueMark | config.PerSetRouteMarkBits | engine.InjectedMarkBit | config.TelegramSetDialMark
}

func (w *Worker) Start() error {
	cfg := w.getConfig()
	mark := cfg.Queue.Mark
	inject := injectorMark(cfg)
	s, err := sock.NewSenderWithMark(int(inject))
	if err != nil {
		return err
	}
	w.sock = s
	if inject != mark {
		ls, err := sock.NewSenderWithMark(int(mark))
		if err != nil {
			s.Close()
			return err
		}
		w.lookupSock = ls
	}
	cs, err := sock.NewSenderWithMark(int(mark) | engine.ClientMark)
	if err != nil {
		s.Close()
		if w.lookupSock != nil {
			w.lookupSock.Close()
		}
		return err
	}
	w.clientSock = cs
	w.openTelegramInjector(cfg)

	q, err := w.bindQueue(mark)
	if err != nil {
		return err
	}
	w.q = q

	w.wg.Add(1)
	go w.gc()

	log.Tracef("NFQ bound pid=%d queue=%d", os.Getpid(), w.qnum)
	return nil
}

var (
	queueOpen      = (*Worker).openQueue
	queueRegister  = (*Worker).registerQueue
	queueClose     = (*nfqueue.Nfqueue).Close
	queueBindPause = 5 * time.Millisecond
)

const queueBindAttempts = 100

func (w *Worker) bindQueue(mark uint) (*nfqueue.Nfqueue, error) {
	flags := uint32(nfqueue.NfQaCfgFlagUIDGid)
	var failure error
	for attempt := 1; attempt <= queueBindAttempts; attempt++ {
		q, err := queueOpen(w, flags)
		if err != nil {
			return nil, err
		}
		err = queueRegister(w, q, mark)
		if err == nil {
			return q, nil
		}
		_ = queueClose(q)
		failure = err
		if flags != 0 && errors.Is(err, syscall.EOPNOTSUPP) {
			log.Warnf("nfqueue %d: this kernel does not report the socket owner of a packet, so in POSTROUTING b4 cannot tell the router's own packets apart", w.qnum)
			flags = 0
			continue
		}
		log.Tracef("nfqueue %d: bind attempt %d of %d failed: %v", w.qnum, attempt, queueBindAttempts, err)
		select {
		case <-w.ctx.Done():
			return nil, fmt.Errorf("nfqueue %d: bind stopped: %w", w.qnum, failure)
		case <-time.After(queueBindPause):
		}
	}
	return nil, fmt.Errorf("nfqueue %d: bind failed after %d attempts: %w", w.qnum, queueBindAttempts, failure)
}

func (w *Worker) openQueue(extraFlags uint32) (*nfqueue.Nfqueue, error) {
	c := nfqueue.Config{
		NfQueue:      w.qnum,
		MaxPacketLen: 0xffff,
		MaxQueueLen:  4096,
		Copymode:     nfqueue.NfQnlCopyPacket,
		Flags:        nfqueue.NfQaCfgFlagFailOpen | extraFlags,
	}
	q, err := nfqueue.Open(&c)
	if err != nil {
		c.Flags = 0
		q, err = nfqueue.Open(&c)
		if err != nil {
			return nil, err
		}
		log.Warnf("nfqueue %d: this kernel does not take the fail-open flag, so a backlog of more than %d packets is dropped rather than let through while b4 catches up", w.qnum, c.MaxQueueLen)
	}

	if err := q.Con.SetReadBuffer(nfqReadBufferBytes); err != nil {
		log.Tracef("nfqueue %d: could not raise the netlink read buffer to %d bytes: %v", w.qnum, nfqReadBufferBytes, err)
	}

	if err := pfBind(q.Con, syscall.AF_INET); err != nil {
		log.Warnf("nfqueue PF_BIND AF_INET: %v", err)
	}
	if err := pfBind(q.Con, syscall.AF_INET6); err != nil {
		log.Warnf("nfqueue PF_BIND AF_INET6: %v", err)
	}
	return q, nil
}

func (w *Worker) registerQueue(q *nfqueue.Nfqueue, mark uint) error {
	return q.RegisterWithErrorFunc(w.ctx,
		func(a nfqueue.Attribute) int {
			return w.handlePacket(q, a, mark)
		},
		func(e error) int {
			return w.handleNfqError(e)
		},
	)
}

func (w *Worker) dropAndInjectQUIC(cfg *config.SetConfig, raw []byte, dst net.IP) {
	udpCfg := &cfg.UDP
	seg2d := config.ResolveSeg2Delay(udpCfg.Seg2Delay, udpCfg.Seg2DelayMax)
	if udpCfg.Mode != "fake" {
		return
	}

	ipHdrLen := int((raw[0] & 0x0F) * 4)
	var realPayload []byte
	if len(raw) >= ipHdrLen+8 {
		realPayload = raw[ipHdrLen+8:]
	}

	if udpCfg.FakeSeqLength > 0 {
		for i := 0; i < udpCfg.FakeSeqLength; i++ {
			payload, fakeLen := udpFakePayload(udpCfg, min(udpCfg.FakeLen, config.MaxUDPFakeLen), realPayload)
			fake, ok := sock.BuildFakeUDPFromOriginalV4(raw, fakeLen, cfg.Faking.TTL, payload)
			if ok {
				if udpCfg.FakingStrategy == "checksum" {
					corruptUDPChecksum(fake, int((fake[0]&0x0F)*4))
				}
				w.tracef("Sending fake UDP packet %d/%d to %s", i+1, udpCfg.FakeSeqLength, dst.String())
				if err := w.sock.SendIPv4(fake, dst); err != nil {
					w.warnUDPFakeSend(cfg, len(fake), dst, err)
				}
				if seg2d > 0 {
					w.sleep(time.Duration(seg2d) * time.Millisecond)
				}
			}
		}
	}

	if !quic.LooksLikeQUIC(realPayload) {
		w.tracef("Packet does not look like QUIC for %s, sending whole packet", dst.String())
		_ = w.sock.SendIPv4(raw, dst)
		return
	}

	splitPos := 24
	if sniOff, sniLen := quic.LocateSNIOffset(realPayload); sniOff > 0 && sniLen > 0 {
		splitPos = sniOff + sniLen/2
	}

	frags, ok := sock.IPv4FragmentUDP(raw, splitPos)
	if !ok {
		w.warnf("Failed to fragment QUIC packet for %s, sending whole packet", dst.String())
		_ = w.sock.SendIPv4(raw, dst)
		return
	}

	first, second := sock.UDPFragmentsInOrder(frags, cfg.QUICFragmentsHeadFirst())
	w.SendTwoSegmentsV4(first, second, dst, seg2d, false)
}

func (w *Worker) dropAndInjectTCP(cfg *config.SetConfig, raw []byte, dst net.IP, fakes bool) {
	if burst := w.injectTCP(cfg, raw, dst, fakes); burst != nil {
		burst()
	}
}

func (w *Worker) injectTCP(cfg *config.SetConfig, raw []byte, dst net.IP, fakes bool) func() {
	if len(raw) < 40 {
		_ = w.sock.SendIPv4(raw, dst)
		return nil
	}

	ipHdrLen := int((raw[0] & 0x0F) * 4)
	tcpHdrLen := int((raw[ipHdrLen+12] >> 4) * 4)
	payloadStart := ipHdrLen + tcpHdrLen
	payloadLen := len(raw) - payloadStart

	if payloadLen <= 0 {
		_ = w.sock.SendIPv4(raw, dst)
		return nil
	}

	raw = w.applyHTTPMethodEOL(cfg, raw)

	if cfg.Faking.SNIMutation.Mode != config.ConfigOff {
		raw = w.MutateClientHello(cfg, raw, dst)
	}
	w.step(stepPayload, raw)

	if cfg.TCP.Desync.Mode != config.ConfigOff {
		w.step(stepDesync, nil)
		w.ExecuteDesyncIPv4(cfg, raw, dst)
		w.sleep(time.Duration(config.ResolveSeg2Delay(cfg.TCP.Seg2Delay, cfg.TCP.Seg2DelayMax)) * time.Millisecond)
	}

	if cfg.TCP.Win.Mode != config.ConfigOff {
		w.step(stepWindow, nil)
		w.ManipulateWindowIPv4(cfg, raw, dst)
	}

	if fakes && cfg.Faking.SNI && cfg.Faking.SNISeqLength > 0 {
		w.step(stepFakeHello, nil)
		w.sendFakeSNISequence(cfg, raw, dst)
	}

	strategy := config.ResolveStrategyPool(cfg.Fragmentation.StrategyPool, cfg.Fragmentation.Strategy)
	if w.onStep != nil {
		w.step(stepSplit+strategy, nil)
	}

	w.tracef("Sending TCP packet with fragmentation strategy: %s", strategy)
	switch strategy {
	case "tcp":
		w.sendTCPFragments(cfg, raw, dst)
	case "ip":
		w.sendIPFragments(cfg, raw, dst)
	case "oob":
		w.sendOOBFragments(cfg, raw, dst)
	case "tls":
		w.sendTLSFragments(cfg, raw, dst)
	case "disorder":
		w.sendDisorderFragments(cfg, raw, dst)
	case "extsplit":
		w.sendExtSplitFragments(cfg, raw, dst)
	case "firstbyte":
		w.sendFirstByteDesync(cfg, raw, dst)
	case "combo":
		w.sendComboFragments(cfg, raw, dst, fakes)
	case "hybrid":
		w.sendHybridFragments(cfg, raw, dst, fakes)
	case config.ConfigNone:
		_ = w.sock.SendIPv4(raw, dst)
	default:
		w.sendComboFragments(cfg, raw, dst, fakes)
	}

	if cfg.TCP.Desync.PostDesync {
		return w.postDesyncLater(func() {
			w.step(stepPostDesync, nil)
			w.sendPostDesyncRST(cfg, raw, ipHdrLen, dst)
		})
	}
	return nil
}

func (w *Worker) sendTCPFragments(cfg *config.SetConfig, packet []byte, dst net.IP) {

	seg2d := config.ResolveSeg2Delay(cfg.TCP.Seg2Delay, cfg.TCP.Seg2DelayMax)
	ipHdrLen := int((packet[0] & 0x0F) * 4)
	tcpHdrLen := int((packet[ipHdrLen+12] >> 4) * 4)
	totalLen := len(packet)
	payloadStart := ipHdrLen + tcpHdrLen
	payloadLen := totalLen - payloadStart
	if payloadLen <= 0 {
		_ = w.sock.SendIPv4(packet, dst)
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

		binary.BigEndian.PutUint16(seg1[2:4], uint16(seg1Len))
		sock.FixIPv4Checksum(seg1[:ipHdrLen])
		sock.FixTCPChecksum(seg1)

		seq0 := binary.BigEndian.Uint32(packet[ipHdrLen+4 : ipHdrLen+8])
		id0 := binary.BigEndian.Uint16(packet[4:6])

		binary.BigEndian.PutUint32(seg2[ipHdrLen+4:ipHdrLen+8], seq0+uint32(p1))
		binary.BigEndian.PutUint16(seg2[4:6], id0+1)
		binary.BigEndian.PutUint16(seg2[2:4], uint16(seg2Len))
		sock.FixIPv4Checksum(seg2[:ipHdrLen])
		sock.FixTCPChecksum(seg2)

		binary.BigEndian.PutUint32(seg3[ipHdrLen+4:ipHdrLen+8], seq0+uint32(p2))
		binary.BigEndian.PutUint16(seg3[4:6], id0+2)
		binary.BigEndian.PutUint16(seg3[2:4], uint16(seg3Len))
		sock.FixIPv4Checksum(seg3[:ipHdrLen])
		sock.FixTCPChecksum(seg3)

		if cfg.Fragmentation.ReverseOrder {
			w.tracef("Sending TCP fragments in reverse order to %s: seg3=%d, seg2=%d, seg1=%d", dst.String(), seg3Len, seg2Len, seg1Len)
			_ = w.sock.SendIPv4(seg2, dst)
			if seg2d > 0 {
				w.sleep(time.Duration(seg2d) * time.Millisecond)
			}
			_ = w.sock.SendIPv4(seg1, dst)
			if seg2d > 0 {
				w.sleep(time.Duration(seg2d) * time.Millisecond)
			}
			_ = w.sock.SendIPv4(seg3, dst)
		} else {
			w.tracef("Sending TCP fragments to %s: seg1=%d, seg2=%d, seg3=%d", dst.String(), seg1Len, seg2Len, seg3Len)
			_ = w.sock.SendIPv4(seg1, dst)
			if seg2d > 0 {
				w.sleep(time.Duration(seg2d) * time.Millisecond)
			}
			_ = w.sock.SendIPv4(seg2, dst)
			if seg2d > 0 {
				w.sleep(time.Duration(seg2d) * time.Millisecond)
			}
			_ = w.sock.SendIPv4(seg3, dst)
		}
		return
	}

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

	binary.BigEndian.PutUint16(seg1[2:4], uint16(seg1Len))
	sock.FixIPv4Checksum(seg1[:ipHdrLen])
	sock.FixTCPChecksum(seg1)

	seq := binary.BigEndian.Uint32(seg2[ipHdrLen+4 : ipHdrLen+8])
	binary.BigEndian.PutUint32(seg2[ipHdrLen+4:ipHdrLen+8], seq+uint32(splitPos))
	id := binary.BigEndian.Uint16(seg1[4:6])
	binary.BigEndian.PutUint16(seg2[4:6], id+1)
	binary.BigEndian.PutUint16(seg2[2:4], uint16(seg2Len))
	sock.FixIPv4Checksum(seg2[:ipHdrLen])
	sock.FixTCPChecksum(seg2)

	w.SendTwoSegmentsV4(seg1, seg2, dst, seg2d, cfg.Fragmentation.ReverseOrder)
}

func (w *Worker) sendIPFragments(cfg *config.SetConfig, packet []byte, dst net.IP) {
	seg2d := config.ResolveSeg2Delay(cfg.TCP.Seg2Delay, cfg.TCP.Seg2DelayMax)
	ipHdrLen := int((packet[0] & 0x0F) * 4)
	tcpHdrLen := int((packet[ipHdrLen+12] >> 4) * 4)
	payloadStart := ipHdrLen + tcpHdrLen
	payloadLen := len(packet) - payloadStart

	if payloadLen <= 0 {
		w.tracef("No payload to fragment for %s, sending whole packet", dst.String())
		_ = w.sock.SendIPv4(packet, dst)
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
		w.warnf("Invalid split position for %s: %d", dst.String(), splitPos)
		_ = w.sock.SendIPv4(packet, dst)
		return
	}

	// Adjust splitPos to be relative to IP payload (not TCP payload)
	adjustedSplit := tcpHdrLen + splitPos

	fragments, ok := sock.IPv4FragmentPacket(packet, adjustedSplit)
	if !ok {
		w.warnf("Failed to fragment packet for %s, sending whole packet", dst.String())
		_ = w.sock.SendIPv4(packet, dst)
		return
	}

	w.SendTwoSegmentsV4(fragments[0], fragments[1], dst, seg2d, cfg.Fragmentation.ReverseOrder)
}

func (w *Worker) traceFakePayload(fk *config.FakingConfig) {
	if n := len(fk.PayloadData); n > 0 {
		w.tracef("Using fake SNI payload of %d bytes", n)
	}
}

func (w *Worker) sendFakeSNISequence(cfg *config.SetConfig, original []byte, dst net.IP) {
	fk := &cfg.Faking
	if !fk.SNI || fk.SNISeqLength <= 0 {
		return
	}

	w.traceFakePayload(fk)
	fake := sock.BuildFakeSNIPacketV4(original, cfg)
	if fake == nil {
		return
	}
	badsum := !sock.TCPChecksumValid(fake)
	if badsum && fk.Strategy == "timestamp" {
		w.warnTimestampFallback(cfg, original, int(original[0]&0x0F)*4, net.IP(original[12:16]), dst)
	}
	md5 := fk.MD5OnFake || fk.Strategy == "md5sum"
	if md5 {
		fakeIPHdrLen := int(fake[0]&0x0F) * 4
		fakePayloadStart := fakeIPHdrLen + int(fake[fakeIPHdrLen+12]>>4)*4
		if over := md5OptionOverrun(fake, original, fakePayloadStart); over > 0 {
			if fk.Strategy == "md5sum" {
				fake = trimFakePayload(fake, fakePayloadStart, over)
			} else {
				w.tracef("Fake SNI to %s: the TCP MD5 option would make the fake longer than the full real segment, sending it without", dst.String())
				md5 = false
			}
		}
	}
	if md5 {
		withMD5, ok := sock.AddTCPMD5Option(fake, false)
		if !ok && fk.Strategy == "md5sum" {
			w.tracef("Fake SNI to %s: no room for the TCP MD5 option, MD5 Sum fake not sent", dst.String())
			return
		}
		if !ok {
			w.tracef("Fake SNI to %s: no room for the TCP MD5 option, sending it without", dst.String())
		}
		fake = withMD5
		if badsum {
			sock.FixTCPChecksum(fake)
			sock.CorruptTCPChecksum(fake)
		}
	}
	ipHdrLen := int((fake[0] & 0x0F) * 4)
	tcpHdrLen := int((fake[ipHdrLen+12] >> 4) * 4)

	for i := 0; i < fk.SNISeqLength; i++ {
		w.tracef("Sending fake SNI packet %d/%d to %s", i+1, fk.SNISeqLength, dst.String())
		if err := w.sock.SendIPv4(fake, dst); err != nil {
			w.warnFakeSend(cfg, len(fake), dst, err)
		}

		if i+1 < fk.SNISeqLength {
			id := binary.BigEndian.Uint16(fake[4:6])
			binary.BigEndian.PutUint16(fake[4:6], id+1)

			if fk.Strategy != "pastseq" && fk.Strategy != "randseq" {
				payloadLen := len(fake) - (ipHdrLen + tcpHdrLen)
				seq := binary.BigEndian.Uint32(fake[ipHdrLen+4 : ipHdrLen+8])
				binary.BigEndian.PutUint32(fake[ipHdrLen+4:ipHdrLen+8], seq+uint32(payloadLen))
				sock.FixIPv4Checksum(fake[:ipHdrLen])
				sock.FixTCPChecksum(fake)
				if badsum {
					sock.CorruptTCPChecksum(fake)
				}
			}
		}
	}
}

const tcpMD5OptionLen = 20

func tlsRecordContinuesPast(payload []byte) bool {
	payload = bytes.TrimPrefix(payload, changeCipherSpecRecord)
	return len(payload) >= 5 && payload[0] == TLSHandshakeType && 5+int(binary.BigEndian.Uint16(payload[3:5])) > len(payload)
}

func md5OptionOverrun(fake, original []byte, payloadStart int) int {
	over := len(fake) + tcpMD5OptionLen - len(original)
	if over <= 0 || len(fake) > len(original) || payloadStart >= len(original) || !tlsRecordContinuesPast(original[payloadStart:]) {
		return 0
	}
	return over
}

func trimFakePayload(fake []byte, payloadStart, n int) []byte {
	if len(fake)-payloadStart <= n {
		return fake
	}
	out := fake[:len(fake)-n]
	sock.FixTLSRecordLength(out[payloadStart:])
	if out[0]>>4 == IPv6 {
		binary.BigEndian.PutUint16(out[4:6], uint16(len(out)-IPv6HeaderLen))
	} else {
		binary.BigEndian.PutUint16(out[2:4], uint16(len(out)))
	}
	return out
}

func fakeSendLogDue(lastLog *int64) bool {
	now := time.Now().Unix()
	last := atomic.LoadInt64(lastLog)
	if now-last < 30 {
		return false
	}
	return atomic.CompareAndSwapInt64(lastLog, last, now)
}

func (w *Worker) warnFakeSend(cfg *config.SetConfig, size int, dst net.IP, err error) {
	if !fakeSendLogDue(&w.lastFakeSendLog) {
		return
	}
	hint := ""
	if errors.Is(err, syscall.EMSGSIZE) {
		hint = "; the fake is larger than the interface MTU, pick a smaller payload or enable fake_len_mode match"
		if cfg.Faking.FakeLenMode == "match" || cfg.Faking.SNIType == config.FakePayloadInverted {
			hint = "; the fake is larger than the interface MTU, although it is sized to the real segment"
		}
	}
	w.warnf("Fake ClientHello for set %q not sent (%d bytes to %s): %v%s", cfg.Name, size, dst.String(), err, hint)
}

func (w *Worker) warnOverlapSend(cfg *config.SetConfig, size int, dst net.IP, err error) {
	if !fakeSendLogDue(&w.lastOverlapLog) {
		return
	}
	w.warnf("Overlapped segment for set %q not sent (%d bytes to %s): %v; it goes out without the overlap, pick an overlap length shorter than %d", cfg.Name, size, dst.String(), err, cfg.Fragmentation.SeqOverlapLength)
}

func (w *Worker) warnUDPFakeSend(cfg *config.SetConfig, size int, dst net.IP, err error) {
	if !fakeSendLogDue(&w.lastUDPFakeLog) {
		return
	}
	hint := ""
	if errors.Is(err, syscall.EMSGSIZE) {
		hint = "; the fake is larger than the interface MTU, pick a smaller udp.fake_len"
	}
	w.warnf("Fake UDP packet for set %q not sent (%d bytes to %s): %v%s", cfg.Name, size, dst.String(), err, hint)
}

func (w *Worker) getMacByIp(ip string) string {

	if ipToMac := w.ipToMac.Load(); ipToMac != nil {
		return ipToMac.(map[string]string)[ip]
	}
	return ""
}

func (w *Worker) Stop() {
	w.releaseHolds()
	w.pendingHello.ReleaseHolds()
	if w.cancel != nil {
		w.cancel()
	}
	if w.q != nil {
		_ = w.q.Close()
	}
	done := make(chan struct{})
	go func() { w.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(workerStopGrace):
		log.Errorf("NFQ queue %d did not finish in %s with %d injection(s) still in flight, leaving its raw sockets open so their descriptors are not handed to another socket", w.qnum, workerStopGrace, InjectInflight())
		return
	}
	if w.clientSock != nil && w.clientSock != w.sock {
		w.clientSock.Close()
	}
	if w.lookupSock != nil {
		w.lookupSock.Close()
	}
	if w.telegramSock != nil {
		w.telegramSock.Close()
	}
	if w.sock != nil {
		w.sock.Close()
	}
}

func (w *Worker) gc() {
	defer w.wg.Done()
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-t.C:
			if w.connTracker != nil {
				w.connTracker.Cleanup()
			}
			_ = cleanupDNSPendingRoutes(time.Now())
			w.telegramFlows.sweep(time.Now())
			if l := w.dnsCopy; l != nil && l.w == w {
				l.sweep(time.Now())
			}
		}
	}
}

func (w *Worker) GetStats() uint64 {
	return atomic.LoadUint64(&w.packetsProcessed)
}
