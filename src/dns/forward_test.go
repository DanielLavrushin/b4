package dns

import (
	"bytes"
	"encoding/binary"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/sock"
)

func TestResolveUpstreamNonFragment(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer pc.Close()

	query := []byte{0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
	want := []byte{0x12, 0x34, 0x81, 0x80, 0x00, 0x01, 0x00, 0x01, 0xde, 0xad, 0xbe, 0xef}

	go func() {
		buf := make([]byte, 2048)
		n, addr, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		if !bytes.Equal(buf[:n], query) {
			return
		}
		_, _ = pc.WriteTo(want, addr)
	}()

	la := pc.LocalAddr().(*net.UDPAddr)
	resp, err := ResolveUpstream(query, net.IPv4(127, 0, 0, 1), ForwardOptions{
		Port:    la.Port,
		Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("ResolveUpstream: %v", err)
	}
	if !bytes.Equal(resp, want) {
		t.Fatalf("response mismatch: got %x want %x", resp, want)
	}
}

func TestResolveUpstreamTimeout(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer pc.Close()

	la := pc.LocalAddr().(*net.UDPAddr)
	_, err = ResolveUpstream([]byte{0, 0}, net.IPv4(127, 0, 0, 1), ForwardOptions{
		Port:    la.Port,
		Timeout: 150 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
}

func TestFragmentedQuerySendsTheHeadFirstOnlyWhenAskedTo(t *testing.T) {
	pair := func() [2]int {
		fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, 0)
		if err != nil {
			t.Fatalf("socketpair: %v", err)
		}
		t.Cleanup(func() { _ = syscall.Close(fds[0]); _ = syscall.Close(fds[1]) })
		return [2]int{fds[0], fds[1]}
	}
	offset := func(p []byte) int {
		if p[0]>>4 == 4 {
			return int(binary.BigEndian.Uint16(p[6:8])&0x1fff) * 8
		}
		return int(binary.BigEndian.Uint16(p[42:44]) &^ 7)
	}
	for _, c := range []struct {
		network string
		local   net.IP
		target  net.IP
	}{
		{"udp4", net.IPv4(127, 0, 0, 1), net.IPv4(192, 0, 2, 53)},
		{"udp6", net.IPv6loopback, net.ParseIP("2001:db8::53")},
	} {
		for _, headFirst := range []bool{true, false} {
			conn, err := net.ListenUDP(c.network, &net.UDPAddr{IP: c.local})
			if err != nil {
				t.Skipf("%s: %v", c.network, err)
			}
			v4, v6 := pair(), pair()
			ok := sendFragmentedQuery(conn, BuildQuery("www.example.com", 0x1234, 1), c.target, 53,
				ForwardOptions{Sender: sock.NewSenderWithFDs(v4[0], v6[0]), Fragment: true, HeadFirst: headFirst})
			_ = conn.Close()
			if !ok {
				t.Fatalf("%s headFirst=%v: the query was not fragmented", c.network, headFirst)
			}
			peer := v4[1]
			if c.network == "udp6" {
				peer = v6[1]
			}
			var offsets []int
			buf := make([]byte, 65536)
			for {
				n, _, err := syscall.Recvfrom(peer, buf, syscall.MSG_DONTWAIT)
				if err != nil {
					break
				}
				offsets = append(offsets, offset(buf[:n]))
			}
			if len(offsets) != 2 || (offsets[0] == 0) != headFirst || offsets[0]+offsets[1] == 0 {
				t.Errorf("%s headFirst=%v: fragment offsets %v in send order, want the offset-0 head first only when asked for it", c.network, headFirst, offsets)
			}
		}
	}
}
