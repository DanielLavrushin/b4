package nfq

import (
	"net"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sock"
)

type tcpFamily struct {
	parse       func(packet []byte) (PacketInfo, bool)
	segment     func(packet []byte, pi PacketInfo, payload []byte, seqOffset uint32, idOffset uint16) []byte
	seqOverlap  func(packet []byte, pi PacketInfo, payload []byte, startOffset, overlap int, pattern []byte, idOffset uint16) []byte
	fakeOverlap func(packet []byte, pi PacketInfo, payloadLen int, seqOffset uint32, pattern []byte, ttl uint8) []byte
	fixChecksum func(packet []byte)
	decoy       func(w *Worker, cfg *config.SetConfig, packet []byte, pi PacketInfo, dst net.IP)
	send        func(w *Worker, packet []byte, dst net.IP) error
}

var tcpOverIPv4 = tcpFamily{
	parse:       ExtractPacketInfoV4,
	segment:     BuildSegmentV4,
	seqOverlap:  BuildSeqOverlapSegmentV4,
	fakeOverlap: BuildFakeOverlapSegmentV4,
	fixChecksum: sock.FixTCPChecksum,
	decoy:       (*Worker).sendDecoyPacket,
	send:        func(w *Worker, packet []byte, dst net.IP) error { return w.sock.SendIPv4(packet, dst) },
}

var tcpOverIPv6 = tcpFamily{
	parse: ExtractPacketInfoV6,
	segment: func(packet []byte, pi PacketInfo, payload []byte, seqOffset uint32, _ uint16) []byte {
		return BuildSegmentV6(packet, pi, payload, seqOffset)
	},
	seqOverlap: func(packet []byte, pi PacketInfo, payload []byte, startOffset, overlap int, pattern []byte, _ uint16) []byte {
		return BuildSeqOverlapSegmentV6(packet, pi, payload, startOffset, overlap, pattern)
	},
	fakeOverlap: BuildFakeOverlapSegmentV6,
	fixChecksum: sock.FixTCPChecksumV6,
	decoy:       (*Worker).sendDecoyPacketV6,
	send:        func(w *Worker, packet []byte, dst net.IP) error { return w.sock.SendIPv6(packet, dst) },
}
