package mtproto

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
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

func dialServerFirst(t *testing.T, serverFirst bool) (client net.Conn, accept func() net.Conn) {
	t.Helper()
	ln, err := listenProxy("127.0.0.1:0", serverFirst)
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
	for _, held := range []bool{false, true} {
		t.Run(fmt.Sprintf("server first %v", held), func(t *testing.T) {
			client, accept := dialServerFirst(t, held)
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

func socketOption(t *testing.T, conn net.Conn, level, option int) int {
	t.Helper()
	rc, err := conn.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	var serr error
	if err := rc.Control(func(fd uintptr) { n, serr = unix.GetsockoptInt(int(fd), level, option) }); err != nil {
		t.Fatal(err)
	}
	if serr != nil {
		t.Fatal(serr)
	}
	return n
}

func receiveBuffer(t *testing.T, conn net.Conn) int {
	t.Helper()
	return socketOption(t, conn, unix.SOL_SOCKET, unix.SO_RCVBUF)
}

func TestTheWindowClampIsRaisedOnlyWithTheReply(t *testing.T) {
	_, accept := dialServerFirst(t, true)
	raw := accept()
	buffer, small := receiveBuffer(t, raw), socketOption(t, raw, unix.IPPROTO_TCP, unix.TCP_WINDOW_CLAMP)
	conn, err := speakFirst(raw)
	if err != nil {
		t.Fatal(err)
	}
	if n := receiveBuffer(t, raw); n <= buffer {
		t.Fatalf("the receive buffer is still %d after the server has spoken", n)
	}
	if n := socketOption(t, raw, unix.IPPROTO_TCP, unix.TCP_WINDOW_CLAMP); n != small {
		t.Fatalf("the clamp went from %d to %d before the hello was read, kernel 5.15 then keeps the window at zero", small, n)
	}
	if _, err := conn.Write(append(bytes.Clone(serverFirstHead), 0, 1)); err != nil {
		t.Fatal(err)
	}
	if n := socketOption(t, raw, unix.IPPROTO_TCP, unix.TCP_WINDOW_CLAMP); n != serverFirstWindow {
		t.Fatalf("the clamp is %d after the reply, want %d", n, serverFirstWindow)
	}
}

func TestTheWindowStaysSmallUntilTheServerHasSpoken(t *testing.T) {
	_, accept := dialServerFirst(t, true)
	mute := accept()
	small := receiveBuffer(t, mute)
	if err := mute.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if _, err := speakFirst(mute); err == nil {
		t.Fatal("speaking on a closed direction succeeded")
	}
	if n := receiveBuffer(t, mute); n != small {
		t.Fatalf("the receive buffer grew from %d to %d although the server has not spoken", small, n)
	}
}

func TestTheBytesSentFirstAreNotSentTwice(t *testing.T) {
	client, accept := dialServerFirst(t, true)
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

func TestAReplySplitInsideTheBytesSentFirstArrivesWhole(t *testing.T) {
	reply := append(bytes.Clone(serverFirstHead), 0, 2, 7, 9)
	for _, size := range []int{1, 2, 3} {
		client, accept := dialServerFirst(t, true)
		conn, err := speakFirst(accept())
		if err != nil {
			t.Fatal(err)
		}
		for piece := range slices.Chunk(reply, size) {
			if n, err := conn.Write(piece); err != nil || n != len(piece) {
				t.Fatalf("pieces of %d: wrote %d of % x: %v", size, n, piece, err)
			}
		}
		_ = conn.Close()
		if got, err := io.ReadAll(client); err != nil || !bytes.Equal(got, reply) {
			t.Fatalf("pieces of %d: the client got % x, want % x: %v", size, got, reply, err)
		}
	}
}

func TestAReplyThatDiffersInItsSecondPieceIsNotSent(t *testing.T) {
	_, accept := dialServerFirst(t, true)
	conn, err := speakFirst(accept())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte{tlsRecordHandshake}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte{0x03, 0x01, 0, 2}); !errors.Is(err, errServerFirstHead) {
		t.Fatalf("a reply with another version returned %v", err)
	}
}

func TestAReplyThatStartsDifferentlyIsNotSent(t *testing.T) {
	client, accept := dialServerFirst(t, true)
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

func TestTheSettingReachesTheRunningProxy(t *testing.T) {
	port := freeTCPPort(t)
	settings := func(serverFirst bool) *config.Config {
		cfg := originTestConfig(t, "localhost")
		cfg.System.MTProto.FakeSNI = ""
		cfg.System.MTProto.Port = port
		cfg.System.MTProto.ServerFirst = serverFirst
		return cfg
	}
	s := NewServer(settings(false))
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	for _, on := range []bool{false, true, false} {
		s.UpdateConfig(settings(on))
		client, err := net.Dial("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			t.Fatal(err)
		}
		_ = client.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		got := make([]byte, len(serverFirstHead))
		_, err = io.ReadFull(client, got)
		_ = client.Close()
		if on && !bytes.Equal(got, serverFirstHead) {
			t.Fatalf("with the setting on a silent client got % x, %v", got, err)
		}
		if !on && !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("with the setting off a silent client got % x, %v", got, err)
		}
	}
}

func TestAProbeHeldByTheCoverSiteKeepsItsTimeout(t *testing.T) {
	cfg := originTestConfig(t, "localhost")
	cfg.System.MTProto.TCPUserTimeoutSec = -1
	cfg.System.MTProto.FakeSNI = "255.255.255.255"
	secrets, err := buildSecrets(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(cfg)
	s.secrets.Store(&secrets)
	hello := hybridTelegramHello(t, newFakeSecret(t))
	for _, serverFirst := range []bool{false, true} {
		client, accept := dialServerFirst(t, serverFirst)
		raw := accept()
		go func() {
			_, _ = client.Write(hello)
			_ = client.(*net.TCPConn).CloseWrite()
		}()
		s.handleConn(raw, serverFirst)
		if got := socketOption(t, raw, unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT); got != int(defaultUserTimeout.Milliseconds()) {
			t.Fatalf("server first %v: the user timeout is %d ms, want %v", serverFirst, got, defaultUserTimeout)
		}
	}
}
