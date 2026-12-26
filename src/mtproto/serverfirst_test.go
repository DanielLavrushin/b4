package mtproto

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func unsentBytes(t *testing.T, conn net.Conn) int {
	t.Helper()
	rc, err := conn.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	var serr error
	if err := rc.Control(func(fd uintptr) { n, serr = unix.IoctlGetInt(int(fd), unix.SIOCOUTQNSD) }); err != nil {
		t.Fatal(err)
	}
	if serr != nil {
		t.Fatal(serr)
	}
	return n
}

func dialServerFirst(t *testing.T, mode string) (client net.Conn, accept func() net.Conn) {
	t.Helper()
	t.Setenv(serverFirstEnv, mode)
	ln, err := listenProxy("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	client, err = net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	return client, func() net.Conn {
		conn, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		return conn
	}
}

func TestTheClientCannotFinishItsHelloBeforeTheServerSpeaks(t *testing.T) {
	sec := newFakeSecret(t)
	hello := hybridTelegramHello(t, sec)
	for mode, held := range map[string]bool{"": false, "1": true} {
		t.Run("mode "+mode, func(t *testing.T) {
			client, accept := dialServerFirst(t, mode)
			if _, err := client.Write(hello); err != nil {
				t.Fatal(err)
			}
			time.Sleep(50 * time.Millisecond)
			if n := unsentBytes(t, client); (n > 0) != held {
				t.Fatalf("%d of %d bytes of the hello wait at the client, want held = %v", n, len(hello), held)
			}
			conn := accept()
			if held {
				first, err := speakFirst(conn)
				if err != nil {
					t.Fatal(err)
				}
				conn = first
			}
			if _, _, err := AcceptFakeTLSMulti(conn, []*Secret{sec}, nil); err != nil {
				t.Fatal(err)
			}
			var flight []byte
			for {
				head := make([]byte, 5)
				if _, err := io.ReadFull(client, head); err != nil {
					t.Fatal(err)
				}
				body := make([]byte, binary.BigEndian.Uint16(head[3:]))
				if _, err := io.ReadFull(client, body); err != nil {
					t.Fatal(err)
				}
				flight = append(append(flight, head...), body...)
				if head[0] == tlsRecordAppData {
					break
				}
			}
			checkTelegramFlight(t, sec, hello, flight)
		})
	}
}

func TestTheBytesSentFirstAreNotSentTwice(t *testing.T) {
	client, accept := dialServerFirst(t, "1")
	conn, err := speakFirst(accept())
	if err != nil {
		t.Fatal(err)
	}
	cover := append([]byte{tlsRecordHandshake, 0x03, 0x03}, randomBytes(4000)...)
	if n, err := io.Copy(conn, bytes.NewReader(cover)); err != nil || n != int64(len(cover)) {
		t.Fatalf("copied %d of %d bytes: %v", n, len(cover), err)
	}
	_ = conn.Close()
	got, err := io.ReadAll(client)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, cover) {
		t.Fatalf("the client got %d bytes starting % x, want %d starting % x", len(got), got[:min(8, len(got))], len(cover), cover[:8])
	}
}

func TestAReplyThatStartsDifferentlyIsNotSent(t *testing.T) {
	client, accept := dialServerFirst(t, "1")
	conn, err := speakFirst(accept())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte{0x15, 0x03, 0x03, 0, 2, 2, 40}); !errors.Is(err, errServerFirstHead) {
		t.Fatalf("a TLS alert after a handshake header returned %v", err)
	}
	_ = conn.Close()
	if got, err := io.ReadAll(client); !bytes.Equal(got, serverFirstHead) || (err != nil && !errors.Is(err, syscall.ECONNRESET)) {
		t.Fatalf("the client got % x, %v", got, err)
	}
}
