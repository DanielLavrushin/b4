package mtproto

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	serverFirstBuffer = 256 * 1024
	serverFirstWindow = 65535
)

var (
	serverFirstHead    = []byte{tlsRecordHandshake, 0x03, 0x03}
	errServerFirstHead = errors.New("the reply does not start with the bytes already sent")
)

func setSocketOption(rc syscall.RawConn, level, option, value int) error {
	var serr error
	if err := rc.Control(func(fd uintptr) {
		serr = unix.SetsockoptInt(int(fd), level, option, value)
	}); err != nil {
		return err
	}
	return serr
}

func listenProxy(addr string, serverFirst bool) (net.Listener, error) {
	var lc net.ListenConfig
	if serverFirst {
		lc.SetMultipathTCP(false)
		lc.Control = func(_, _ string, rc syscall.RawConn) error {
			return setSocketOption(rc, unix.SOL_SOCKET, unix.SO_RCVBUF, 1)
		}
	}
	return lc.Listen(context.Background(), "tcp", addr)
}

type serverFirstConn struct {
	net.Conn
	raw  syscall.RawConn
	sent []byte
}

func speakFirst(conn net.Conn) (net.Conn, error) {
	tc, ok := conn.(*net.TCPConn)
	if !ok {
		return nil, fmt.Errorf("not a TCP connection: %T", conn)
	}
	rc, err := tc.SyscallConn()
	if err != nil {
		return nil, err
	}
	if _, err := tc.Write(serverFirstHead); err != nil {
		return nil, err
	}
	if err := tc.SetReadBuffer(serverFirstBuffer); err != nil {
		return nil, fmt.Errorf("raise the receive buffer: %w", err)
	}
	return &serverFirstConn{Conn: tc, raw: rc, sent: serverFirstHead}, nil
}

func (c *serverFirstConn) Write(p []byte) (int, error) {
	if len(c.sent) == 0 {
		return c.Conn.Write(p)
	}
	skipped := min(len(p), len(c.sent))
	if !bytes.Equal(p[:skipped], c.sent[:skipped]) {
		return 0, errServerFirstHead
	}
	if err := setSocketOption(c.raw, unix.IPPROTO_TCP, unix.TCP_WINDOW_CLAMP, serverFirstWindow); err != nil {
		return 0, fmt.Errorf("open the window: %w", err)
	}
	c.sent = c.sent[skipped:]
	n, err := c.Conn.Write(p[skipped:])
	return skipped + n, err
}
