package utils

import (
	"errors"
	"net"
	"testing"
)

type halfClosingConn struct {
	net.Conn
	err    error
	closed int
}

func (c *halfClosingConn) CloseWrite() error {
	c.closed++
	return c.err
}

func TestCloseWriteReachesAConnectionThatCanHalfClose(t *testing.T) {
	want := errors.New("already closed")
	c := &halfClosingConn{err: want}
	if err := CloseWrite(c); err != want || c.closed != 1 {
		t.Fatalf("CloseWrite = %v after %d calls, want %v after 1", err, c.closed, want)
	}
}

func TestCloseWriteLeavesOtherConnectionsAlone(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if err := CloseWrite(a); err != nil {
		t.Fatalf("CloseWrite on a pipe = %v, want nil", err)
	}
	go b.Write([]byte("x"))
	if n, err := a.Read(make([]byte, 1)); n != 1 || err != nil {
		t.Fatalf("the pipe no longer carries data: %d bytes, %v", n, err)
	}
}
