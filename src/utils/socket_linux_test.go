package utils

import (
	"errors"
	"net"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func socketOption(t *testing.T, c syscall.Conn, level, option int) int {
	t.Helper()
	raw, err := c.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var value int
	var optErr error
	if err := raw.Control(func(fd uintptr) {
		value, optErr = unix.GetsockoptInt(int(fd), level, option)
	}); err != nil {
		t.Fatal(err)
	}
	if optErr != nil {
		t.Fatal(optErr)
	}
	return value
}

func TestSetSocketMarkReturnsTheErrorOfTheKernelUnwrapped(t *testing.T) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := c.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	switch err := SetSocketMark(raw, 0x40000); {
	case err == nil:
		if got := socketOption(t, c, unix.SOL_SOCKET, unix.SO_MARK); got != 0x40000 {
			t.Fatalf("SO_MARK = %#x, want 0x40000", got)
		}
	case err != syscall.EPERM:
		t.Fatalf("SetSocketMark = %#v, want a bare EPERM", err)
	}
	c.Close()
	if err := SetSocketMark(raw, 1); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("SetSocketMark on a closed socket = %v, want net.ErrClosed", err)
	}
}

func TestSetTCPUserTimeoutSkipsWhatItCannotSet(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	tc := c.(*net.TCPConn)
	SetTCPUserTimeout(c, 0)
	SetTCPUserTimeout(c, time.Microsecond)
	if got := socketOption(t, tc, unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT); got != 0 {
		t.Fatalf("TCP_USER_TIMEOUT = %d after two values that round to nothing, want 0", got)
	}
	SetTCPUserTimeout(c, 1500*time.Millisecond)
	if got := socketOption(t, tc, unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT); got != 1500 {
		t.Fatalf("TCP_USER_TIMEOUT = %d, want 1500", got)
	}
	p, q := net.Pipe()
	defer p.Close()
	defer q.Close()
	SetTCPUserTimeout(p, time.Second)
}
