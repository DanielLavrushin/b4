package mtproto

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/daniellavrushin/b4/sock"
	"golang.org/x/sys/unix"
)

func earlyTestSynAck(options []byte) []byte {
	ip := make([]byte, 40+len(options))
	ip[0], ip[8], ip[9] = 0x45, 64, 6
	binary.BigEndian.PutUint16(ip[2:], uint16(len(ip)))
	copy(ip[12:], []byte{198, 51, 100, 1, 192, 0, 2, 1})
	tcp := ip[20:]
	binary.BigEndian.PutUint16(tcp, 8443)
	binary.BigEndian.PutUint16(tcp[2:], 40001)
	binary.BigEndian.PutUint32(tcp[4:], 0xfffffffe)
	binary.BigEndian.PutUint32(tcp[8:], 7001)
	tcp[12] = byte((20+len(options))/4) << 4
	tcp[13] = tcpFlagSYN | tcpFlagACK
	binary.BigEndian.PutUint16(tcp[14:], 28960)
	copy(tcp[20:], options)
	sock.FixIPv4Checksum(ip[:20])
	sock.FixTCPChecksum(ip)
	return ip
}

func TestTheEarlyPacketFollowsTheSynAckItWasBuiltFrom(t *testing.T) {
	timestamps := []byte{8, 10, 1, 2, 3, 4, 5, 6, 7, 8}
	options := append(append([]byte{2, 4, 5, 180, 4, 2}, timestamps...), 1, 3, 3, 6)
	for _, c := range []struct {
		mode    string
		seq     uint32
		flags   byte
		options []byte
		payload []byte
	}{
		{earlyModeByte, 0xfffffffe, tcpFlagACK, append([]byte{1, 1}, timestamps...), []byte{0}},
		{earlyModeRecord, 0xffffffff, tcpFlagACK | tcpFlagPSH, []byte{1, 1, 8, 10, 0, 0xf8, 0xdb, 0x44, 5, 6, 7, 8, 1, 3, 3, 6}, []byte{0x16, 3, 3}},
	} {
		t.Run(c.mode, func(t *testing.T) {
			synAck := earlyTestSynAck(options)
			p := buildEarlyPacket(synAck, c.mode)
			if p == nil {
				t.Fatal("no packet")
			}
			tcp := p[20:]
			if got := int(binary.BigEndian.Uint16(p[2:])); got != len(p) {
				t.Fatalf("IP length %d, packet %d", got, len(p))
			}
			if !bytes.Equal(p[12:24], synAck[12:24]) {
				t.Fatal("addresses or ports differ from the SYN+ACK")
			}
			if got := binary.BigEndian.Uint32(tcp[4:]); got != c.seq {
				t.Fatalf("sequence %#x, want %#x", got, c.seq)
			}
			if got := binary.BigEndian.Uint32(tcp[8:]); got != 7001 {
				t.Fatalf("acknowledgement %d, want 7001", got)
			}
			if tcp[13] != c.flags {
				t.Fatalf("flags %#x, want %#x", tcp[13], c.flags)
			}
			if got := binary.BigEndian.Uint16(tcp[14:]); got != 28960>>6 {
				t.Fatalf("window %d, want it scaled to %d", got, 28960>>6)
			}
			hdr := int(tcp[12]>>4) * 4
			if !bytes.Equal(tcp[20:hdr], c.options) {
				t.Fatalf("options % x, want % x", tcp[20:hdr], c.options)
			}
			if !bytes.Equal(tcp[hdr:], c.payload) {
				t.Fatalf("payload % x, want % x", tcp[hdr:], c.payload)
			}
			if !sock.TCPChecksumValid(p) {
				t.Fatal("bad TCP checksum")
			}
		})
	}
}

func TestTheEarlyPacketIsBuiltOnlyFromAWholeSynAck(t *testing.T) {
	if p := buildEarlyPacket(earlyTestSynAck(nil), earlyModeByte); len(p) != 41 {
		t.Fatalf("a SYN+ACK without options gave %d bytes, want 41", len(p))
	}
	ack := earlyTestSynAck(nil)
	ack[33] = tcpFlagACK
	rst := earlyTestSynAck(nil)
	rst[33] |= 0x04
	cut := earlyTestSynAck([]byte{8, 10, 1, 2, 3, 4, 5, 6, 7, 8, 1, 1})
	overlong := earlyTestSynAck([]byte{8, 40, 1, 2})
	for name, b := range map[string][]byte{"ACK": ack, "RST": rst, "cut header": cut[:44], "empty": nil} {
		if p := buildEarlyPacket(b, earlyModeByte); p != nil {
			t.Errorf("%s: got a packet of %d bytes", name, len(p))
		}
	}
	if p := buildEarlyPacket(overlong, earlyModeByte); len(p) != 41 {
		t.Errorf("an option longer than the header gave %d bytes, want 41", len(p))
	}
	if p := buildEarlyPacket(earlyTestSynAck([]byte{1, 3, 3, 6}), earlyModeRecord); p != nil {
		t.Errorf("without timestamps the client would accept the record, got a packet of %d bytes", len(p))
	}
}

func TestTheEarlyPacketSwitchTakesAModeAndAnInterface(t *testing.T) {
	for value, want := range map[string][2]string{"byte@eth3": {"byte", "eth3"}, " record@eth2.2 ": {"record", "eth2.2"}} {
		mode, iface, err := parseEarlyPacket(value)
		if err != nil || mode != want[0] || iface != want[1] {
			t.Errorf("%q: %q %q %v", value, mode, iface, err)
		}
	}
	for _, value := range []string{"byte", "byte@", "other@eth3", "@eth3", "1"} {
		if _, _, err := parseEarlyPacket(value); err == nil {
			t.Errorf("%q was accepted", value)
		}
	}
}

func TestTheEarlyPacketFilterReadsHeadersOneByteAtATime(t *testing.T) {
	for i, ins := range earlyPacketFilter {
		load := ins.Code&0x07 == unix.BPF_LD && ins.Code&0xe0 == unix.BPF_ABS
		if load && ins.K < bpfProtocol && ins.Code&0x18 != unix.BPF_B {
			t.Errorf("instruction %d: the BPF compiler of little-endian MIPS kernels returns a wider load at a network offset byte-swapped", i)
		}
	}
}
