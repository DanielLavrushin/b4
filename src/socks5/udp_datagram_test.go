package socks5

import (
	"bytes"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

type datagramConn struct {
	net.Conn
	datagram []byte
}

func (c datagramConn) Read(p []byte) (int, error) { return copy(p, c.datagram), nil }

func TestUDPDatagramAddressAndPayload(t *testing.T) {
	v4 := []byte{0, 0, 0, atypIPv4, 203, 0, 113, 7, 0x1f, 0x90}
	v6 := append([]byte{0, 0, 0, atypIPv6}, append(net.ParseIP("2001:db8::7"), 0x01, 0xbb)...)
	name := append([]byte{0, 0, 0, atypDomain, 11}, "example.org\x00\x35"...)
	for what, c := range map[string]struct {
		header []byte
		addr   string
		err    string
		short  string
	}{
		"IPv4":            {v4, "203.0.113.7:8080", "", "packet too short for IPv4"},
		"IPv6":            {v6, "[2001:db8::7]:443", "", "packet too short for IPv6"},
		"IPv4 in IPv6":    {append([]byte{0, 0, 0, atypIPv6}, append(net.ParseIP("192.0.2.9"), 0, 53)...), "192.0.2.9:53", "", "packet too short for IPv6"},
		"name":            {name, "example.org:53", "", "packet too short for domain"},
		"empty name":      {[]byte{0, 0, 0, atypDomain, 0, 0, 80}, ":80", "", "packet too short for domain"},
		"unknown address": {[]byte{0, 0, 0, 9, 1, 2, 3}, "", "unsupported address type 9", "unsupported address type 9"},
	} {
		t.Run(what, func(t *testing.T) {
			pkt := append(append([]byte{}, c.header...), "payload"...)
			wantOffset, wantRead := len(c.header), "payload"
			if c.err != "" {
				wantOffset, wantRead = 0, ""
			}
			addr, offset, err := parseUDPAddress(pkt)
			if addr != c.addr || offset != wantOffset || errorText(err) != c.err {
				t.Errorf("parsed %q, %d, %v; want %q, %d, %q", addr, offset, err, c.addr, wantOffset, c.err)
			}
			buf := make([]byte, 64)
			n, err := (&UDPUpstream{relay: datagramConn{datagram: pkt}}).Read(buf)
			if string(buf[:n]) != wantRead || errorText(err) != c.err {
				t.Errorf("upstream read %q, %v; want %q, %q", buf[:n], err, wantRead, c.err)
			}

			cut := c.header[:len(c.header)-1]
			addr, offset, err = parseUDPAddress(cut)
			if addr != "" || offset != 0 || errorText(err) != c.short {
				t.Errorf("a cut header parsed as %q, %d, %v; want %q", addr, offset, err, c.short)
			}
			if n, err := (&UDPUpstream{relay: datagramConn{datagram: cut}}).Read(buf); n != 0 || errorText(err) != c.short {
				t.Errorf("a cut header read %d bytes, %v; want %q", n, err, c.short)
			}
		})
	}

	for pkt, want := range map[string]string{
		"\x00\x00\x00":                "packet too short",
		"\x00\x00\x00\x03":            "packet too short for domain length",
		"\x00\x00\x00\x03\xffexample": "packet too short for domain",
	} {
		if addr, offset, err := parseUDPAddress([]byte(pkt)); addr != "" || offset != 0 || errorText(err) != want {
			t.Errorf("% x parsed as %q, %d, %v; want %q", pkt, addr, offset, err, want)
		}
	}
}

type brokenConn struct {
	net.Conn
	closed bool
}

func (c *brokenConn) Write([]byte) (int, error) { return 0, errors.New("broken") }
func (c *brokenConn) Close() error              { c.closed = true; return nil }

func TestAFailedUDPWriteClosesAndForgetsTheConnection(t *testing.T) {
	client := &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 5000}
	target := &brokenConn{}
	var conns sync.Map
	conns.Store(client.String()+"--203.0.113.7:53", target)

	(&Server{}).handleUDPPacket(nil, client, "203.0.113.7:53", []byte("query"), &conns)

	if !target.closed {
		t.Error("the broken connection was left open")
	}
	conns.Range(func(key, _ any) bool {
		t.Errorf("the broken connection is still offered for %v", key)
		return true
	})
}

func TestEveryUDPReplyStartsWithTheAddressOfItsTarget(t *testing.T) {
	echoPort := startUDPEcho(t)
	_, addr := startTestServer(t, config.Socks5Config{UDPReadTimeout: 5})
	c, relay := associate(t, addr, [4]byte{}, 0)
	defer c.Close()
	u, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()

	buf := make([]byte, 2048)
	for _, payload := range []string{"a longer first question", "second", "third one"} {
		sent := udpDatagram(echoPort, []byte(payload))
		if _, err := u.WriteToUDP(sent, relay); err != nil {
			t.Fatalf("send through relay: %v", err)
		}
		_ = u.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, _, err := u.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("echo through relay: %v", err)
		}
		if !bytes.Equal(buf[:n], sent) {
			t.Fatalf("reply = % x, want the echo of % x", buf[:n], sent)
		}
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
