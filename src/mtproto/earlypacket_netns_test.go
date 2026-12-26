package mtproto

import (
	"bytes"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

func netnsTCPExt(t *testing.T, name string) int {
	t.Helper()
	data, err := os.ReadFile("/proc/net/netstat")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "TcpExt:" {
			continue
		}
		if names == nil {
			names = fields
			continue
		}
		for i, n := range names {
			if n == name {
				v, _ := strconv.Atoi(fields[i])
				return v
			}
		}
	}
	t.Fatalf("no counter %s", name)
	return 0
}

func TestNetnsTheEarlyPacketComesBeforeAccept(t *testing.T) {
	telegramNetnsRequire(t)
	for _, key := range []string{"lo/route_localnet", "lo/accept_local"} {
		if err := os.WriteFile("/proc/sys/net/ipv4/conf/"+key, []byte("1"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for mode, counter := range map[string]string{earlyModeByte: "TCPDSACKOldSent", earlyModeRecord: "PAWSEstab"} {
		t.Run(mode, func(t *testing.T) {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			port := uint16(ln.Addr().(*net.TCPAddr).Port)
			e, err := startEarlyPacketSender(mode, "lo", []uint16{1, port, 2})
			if err != nil {
				t.Fatal(err)
			}
			defer e.stop()

			before := netnsTCPExt(t, counter)
			conn, err := net.Dial("tcp4", ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

			for i := 0; netnsTCPExt(t, counter) == before; i++ {
				if i == 200 {
					t.Fatalf("the client never discarded an early packet, %s stayed at %d", counter, before)
				}
				time.Sleep(10 * time.Millisecond)
			}
			hello := bytes.Repeat([]byte{0xa5}, 1834)
			if _, err := conn.Write(hello); err != nil {
				t.Fatal(err)
			}

			server, err := ln.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			_ = server.SetDeadline(time.Now().Add(5 * time.Second))
			got := make([]byte, len(hello))
			if _, err := io.ReadFull(server, got); err != nil || !bytes.Equal(got, hello) {
				t.Fatalf("the server did not get the whole hello: %v", err)
			}
			answer := append([]byte{0x16, 3, 3}, bytes.Repeat([]byte{0x5a}, 5000)...)
			if _, err := server.Write(answer); err != nil {
				t.Fatal(err)
			}
			got = make([]byte, len(answer))
			if _, err := io.ReadFull(conn, got); err != nil || !bytes.Equal(got, answer) {
				t.Fatalf("the client did not get the reply as sent: %v", err)
			}
			for i := 0; e.sent.Load() == 0 && i < 200; i++ {
				time.Sleep(10 * time.Millisecond)
			}
			if n := e.sent.Load(); n != 1 {
				t.Fatalf("%d early packets for one connection", n)
			}
		})
	}
}

func TestNetnsTheEarlyPacketFollowsAChangedPublicPort(t *testing.T) {
	telegramNetnsRequire(t)
	other, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	withPublicPort := func(port int) *config.Config {
		cfg := config.NewConfig()
		cfg.System.MTProto.Enabled = true
		cfg.System.MTProto.Port = 18443
		cfg.System.MTProto.PublicPort = port
		cfg.System.MTProto.FakeSNI = "example.com"
		cfg.System.MTProto.UpstreamMode = "tcp"
		return &cfg
	}
	t.Setenv(earlyPacketEnv, "byte@lo")
	s := NewServer(withPublicPort(18444))
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	listener := s.listener
	s.UpdateConfig(withPublicPort(other.Addr().(*net.TCPAddr).Port))
	if s.listener != listener {
		t.Fatal("the proxy was restarted")
	}
	conn, err := net.Dial("tcp4", other.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for i := 0; s.early.sent.Load() == 0; i++ {
		if i == 200 {
			t.Fatal("no early packet on the new public port")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
