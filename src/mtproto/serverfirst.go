package mtproto

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	serverFirstEnv    = "B4_MTPROTO_SERVER_FIRST"
	serverFirstBuffer = 256 * 1024
	serverFirstWindow = 65535
)

var (
	serverFirstHead    = []byte{tlsRecordHandshake, 0x03, 0x03}
	errServerFirstHead = errors.New("the reply does not start with the bytes already sent")
)

func serverFirst() bool {
	return os.Getenv(serverFirstEnv) == "1"
}

func setSocketOption(rc syscall.RawConn, level, option, value int) error {
	var serr error
	if err := rc.Control(func(fd uintptr) {
		serr = unix.SetsockoptInt(int(fd), level, option, value)
	}); err != nil {
		return err
	}
	return serr
}

func listenProxy(addr string) (net.Listener, error) {
	var lc net.ListenConfig
	if serverFirst() {
		lc.SetMultipathTCP(false)
		lc.Control = func(_, _ string, rc syscall.RawConn) error {
			return setSocketOption(rc, unix.SOL_SOCKET, unix.SO_RCVBUF, 1)
		}
	}
	return lc.Listen(context.Background(), "tcp", addr)
}

type serverFirstConn struct {
	net.Conn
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
	if err := tc.SetReadBuffer(serverFirstBuffer); err != nil {
		return nil, fmt.Errorf("raise the receive buffer: %w", err)
	}
	if err := setSocketOption(rc, unix.IPPROTO_TCP, unix.TCP_WINDOW_CLAMP, serverFirstWindow); err != nil {
		return nil, fmt.Errorf("open the window: %w", err)
	}
	if _, err := tc.Write(serverFirstHead); err != nil {
		return nil, err
	}
	return &serverFirstConn{Conn: tc, sent: serverFirstHead}, nil
}

func (c *serverFirstConn) Write(p []byte) (int, error) {
	if c.sent == nil {
		return c.Conn.Write(p)
	}
	if !bytes.HasPrefix(p, c.sent) {
		return 0, errServerFirstHead
	}
	skipped := len(c.sent)
	c.sent = nil
	n, err := c.Conn.Write(p[skipped:])
	return skipped + n, err
}
