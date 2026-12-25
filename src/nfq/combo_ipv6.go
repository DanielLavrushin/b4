package nfq

import (
	"encoding/binary"
	"net"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/sock"
)

func (w *Worker) sendDecoyPacketV6(cfg *config.SetConfig, packet []byte, pi PacketInfo, dst net.IP) {
	log.Tracef("sendDecoyPacketV6: Sending decoy fragment packet to %s, set: %s", dst.String(), cfg.Name)
	fakeBlob := sock.GetPayload(&cfg.Faking)

	if len(fakeBlob) < 3 {
		log.Warnf("Not enough fake payload for fragmentation, need at least 3 bytes")
		return
	}

	fakeBlob = decoyBlob(&cfg.Faking, fakeBlob, pi.Payload)

	// Build fake packet with this blob as payload
	fakePacket := make([]byte, pi.PayloadStart+len(fakeBlob))
	copy(fakePacket[:pi.PayloadStart], packet[:pi.PayloadStart])
	copy(fakePacket[pi.PayloadStart:], fakeBlob)

	// Update IPv6 payload length
	binary.BigEndian.PutUint16(fakePacket[4:6], uint16(len(fakePacket)-40))

	// Set dynamic hop limit so it looks plausible to DPI but won't reach server
	fakePacket[7] = dynamicTTL(packet, true, cfg.Faking.TTL)

	sock.FixTCPChecksumV6(fakePacket)

	splitPos := 2

	// Segment 1: first 2 bytes
	seg1 := BuildSegmentV6(fakePacket, pi, fakeBlob[:splitPos], 0)
	ClearPSH(seg1, pi.IPHdrLen)
	sock.FixTCPChecksumV6(seg1)

	// Segment 2: rest of fake blob
	seg2 := BuildSegmentV6(fakePacket, pi, fakeBlob[splitPos:], uint32(splitPos))

	_ = w.sock.SendIPv6(seg1, dst)
	w.sleep(50 * time.Microsecond)
	_ = w.sock.SendIPv6(seg2, dst)

	if seg2d := config.ResolveSeg2Delay(cfg.TCP.Seg2Delay, cfg.TCP.Seg2DelayMax); seg2d > 0 {
		w.sleep(time.Duration(seg2d) * time.Millisecond)
	}
}
