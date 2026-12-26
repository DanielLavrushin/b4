package mtproto

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/sock"
	"golang.org/x/sys/unix"
)

const (
	earlyPacketEnv   = "B4_MTPROTO_EARLY"
	earlyPacketDelay = time.Millisecond
	earlyRecordAge   = 600000

	earlyModeByte   = "byte"
	earlyModeRecord = "record"

	tcpFlagSYN = 0x02
	tcpFlagPSH = 0x08
	tcpFlagACK = 0x10
)

var earlyRecordHead = []byte{tlsRecordHandshake, 0x03, 0x03}

type earlyPacketSender struct {
	mode    string
	iface   string
	ports   []uint16
	ifindex int
	linkLen int
	proto   uint16
	file    *os.File
	raw     syscall.RawConn
	sent    atomic.Int64
	done    chan struct{}
}

func parseEarlyPacket(value string) (mode, iface string, err error) {
	mode, iface, ok := strings.Cut(strings.TrimSpace(value), "@")
	if !ok || iface == "" || (mode != earlyModeByte && mode != earlyModeRecord) {
		return "", "", fmt.Errorf("%s=%q: want %s@<interface> or %s@<interface>", earlyPacketEnv, value, earlyModeByte, earlyModeRecord)
	}
	return mode, iface, nil
}

func earlyPacketPorts(cfg *config.MTProtoConfig) []uint16 {
	ports := []uint16{uint16(cfg.Port)}
	if p := cfg.PublicPort; p > 0 && p != cfg.Port {
		ports = append(ports, uint16(p))
	}
	return ports
}

func startEarlyPacketSender(mode, iface string, ports []uint16) (*earlyPacketSender, error) {
	link, err := net.InterfaceByName(iface)
	if err != nil {
		return nil, fmt.Errorf("interface %s: %w", iface, err)
	}
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("packet socket: %w", err)
	}
	file := os.NewFile(uintptr(fd), "mtproto-early")
	if err := unix.SetsockoptSockFprog(fd, unix.SOL_SOCKET, unix.SO_ATTACH_FILTER, &unix.SockFprog{Len: uint16(len(earlyPacketFilter)), Filter: &earlyPacketFilter[0]}); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("packet filter: %w", err)
	}
	if err := unix.Bind(fd, &unix.SockaddrLinklayer{Protocol: networkOrder(unix.ETH_P_ALL), Ifindex: link.Index}); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("bind to %s: %w", iface, err)
	}
	local, err := unix.Getsockname(fd)
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("read the link type of %s: %w", iface, err)
	}
	raw, err := file.SyscallConn()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	e := &earlyPacketSender{
		mode:    mode,
		iface:   iface,
		ports:   ports,
		ifindex: link.Index,
		proto:   networkOrder(unix.ETH_P_IP),
		file:    file,
		raw:     raw,
		done:    make(chan struct{}),
	}
	if ll, ok := local.(*unix.SockaddrLinklayer); ok && (ll.Hatype == unix.ARPHRD_ETHER || ll.Hatype == unix.ARPHRD_LOOPBACK) {
		e.linkLen = 14
	}
	go e.loop()
	return e, nil
}

func networkOrder(v uint16) uint16 {
	return binary.NativeEndian.Uint16(binary.BigEndian.AppendUint16(nil, v))
}

const (
	bpfProtocol = 0xfffff000
	bpfPktType  = 0xfffff004
	bpfNetwork  = 0xfff00000
)

var earlyPacketFilter = []unix.SockFilter{
	{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: bpfPktType},
	{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 10, K: unix.PACKET_OUTGOING},
	{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: bpfProtocol},
	{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 8, K: unix.ETH_P_IP},
	{Code: unix.BPF_LD | unix.BPF_B | unix.BPF_ABS, K: bpfNetwork},
	{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 6, K: 0x45},
	{Code: unix.BPF_LD | unix.BPF_B | unix.BPF_ABS, K: bpfNetwork + 9},
	{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 4, K: unix.IPPROTO_TCP},
	{Code: unix.BPF_LD | unix.BPF_B | unix.BPF_ABS, K: bpfNetwork + 33},
	{Code: unix.BPF_ALU | unix.BPF_AND | unix.BPF_K, K: 0x17},
	{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 1, K: tcpFlagSYN | tcpFlagACK},
	{Code: unix.BPF_RET | unix.BPF_K, K: 0xffff},
	{Code: unix.BPF_RET | unix.BPF_K, K: 0},
}

func (e *earlyPacketSender) loop() {
	defer close(e.done)
	buf := make([]byte, 2048)
	for {
		var n int
		var rerr error
		err := e.raw.Read(func(fd uintptr) bool {
			n, _, rerr = unix.Recvfrom(int(fd), buf, 0)
			return rerr != unix.EAGAIN
		})
		if err != nil {
			return
		}
		if rerr != nil {
			if rerr != unix.EINTR {
				log.Warnf("MTProto early packet: read on %s: %v", e.iface, rerr)
				time.Sleep(time.Second)
			}
			continue
		}
		if n < e.linkLen+40 {
			log.Debugf("MTProto early packet: skipped a SYN+ACK of %d bytes on %s", n, e.iface)
			continue
		}
		synAck := buf[e.linkLen:n]
		if port := binary.BigEndian.Uint16(synAck[20:]); !slices.Contains(e.ports, port) {
			log.Debugf("MTProto early packet: skipped a SYN+ACK from port %d on %s, the proxy uses %v", port, e.iface, e.ports)
			continue
		}
		packet := buildEarlyPacket(synAck, e.mode)
		if packet == nil {
			log.Debugf("MTProto early packet: skipped a SYN+ACK on %s, no TCP timestamps or an unexpected header", e.iface)
			continue
		}
		frame := append(append([]byte(nil), buf[:e.linkLen]...), packet...)
		time.AfterFunc(earlyPacketDelay, func() { e.send(frame) })
	}
}

func (e *earlyPacketSender) send(frame []byte) {
	var serr error
	err := e.raw.Write(func(fd uintptr) bool {
		serr = unix.Sendto(int(fd), frame, 0, &unix.SockaddrLinklayer{Protocol: e.proto, Ifindex: e.ifindex})
		return true
	})
	if err != nil {
		return
	}
	ip := frame[e.linkLen:]
	client := net.JoinHostPort(net.IP(ip[16:20]).String(), fmt.Sprint(binary.BigEndian.Uint16(ip[22:])))
	if serr != nil {
		log.Warnf("MTProto early packet to %s on %s failed: %v", client, e.iface, serr)
		return
	}
	log.Infof("MTProto early packet (%s) #%d sent to %s on %s", e.mode, e.sent.Add(1), client, e.iface)
}

func (e *earlyPacketSender) stop() {
	if e == nil {
		return
	}
	_ = e.file.Close()
	<-e.done
}

func buildEarlyPacket(synAck []byte, mode string) []byte {
	if len(synAck) < 40 || synAck[0] != 0x45 || synAck[9] != unix.IPPROTO_TCP {
		return nil
	}
	tcp := synAck[20:]
	hdrLen := int(tcp[12]>>4) * 4
	if hdrLen < 20 || len(tcp) < hdrLen || tcp[13]&0x17 != tcpFlagSYN|tcpFlagACK {
		return nil
	}
	var timestamps, scale []byte
	shift := 0
	for opts := tcp[20:hdrLen]; len(opts) > 0 && opts[0] != 0; {
		if opts[0] == 1 {
			opts = opts[1:]
			continue
		}
		if len(opts) < 2 || opts[1] < 2 || int(opts[1]) > len(opts) {
			break
		}
		size := int(opts[1])
		switch {
		case opts[0] == 3 && size == 3:
			shift = min(int(opts[2]), 14)
			scale = append([]byte{1}, opts[:size]...)
		case opts[0] == 8 && size == 10:
			timestamps = append([]byte{1, 1}, opts[:size]...)
		}
		opts = opts[size:]
	}

	seq := binary.BigEndian.Uint32(tcp[4:])
	flags := byte(tcpFlagACK)
	payload := []byte{0}
	options := timestamps
	if mode == earlyModeRecord {
		if timestamps == nil {
			return nil
		}
		seq++
		flags |= tcpFlagPSH
		payload = earlyRecordHead
		binary.BigEndian.PutUint32(timestamps[4:], binary.BigEndian.Uint32(timestamps[4:])-earlyRecordAge)
		options = append(timestamps, scale...)
	}

	newHdrLen := 20 + len(options)
	out := make([]byte, 20+newHdrLen+len(payload))
	copy(out, synAck[:20])
	binary.BigEndian.PutUint16(out[2:], uint16(len(out)))
	t := out[20:]
	copy(t, tcp[:12])
	binary.BigEndian.PutUint32(t[4:], seq)
	t[12] = byte(newHdrLen/4) << 4
	t[13] = flags
	binary.BigEndian.PutUint16(t[14:], max(1, binary.BigEndian.Uint16(tcp[14:])>>shift))
	copy(t[20:], options)
	copy(t[newHdrLen:], payload)
	sock.FixIPv4Checksum(out[:20])
	sock.FixTCPChecksum(out)
	return out
}

func (s *Server) startEarlyPacketsLocked(cfg *config.MTProtoConfig) {
	value := os.Getenv(earlyPacketEnv)
	if value == "" {
		return
	}
	mode, iface, err := parseEarlyPacket(value)
	if err == nil {
		s.early, err = startEarlyPacketSender(mode, iface, earlyPacketPorts(cfg))
	}
	if err != nil {
		log.Errorf("MTProto early packet is off: %v", err)
		return
	}
	log.Infof("MTProto early packet is on: mode %s, interface %s, ports %v", mode, iface, earlyPacketPorts(cfg))
}

func (s *Server) stopEarlyPacketsLocked() {
	s.early.stop()
	s.early = nil
}
