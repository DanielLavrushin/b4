package nfq

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/engine"
	"github.com/daniellavrushin/b4/sock"
	"github.com/florianl/go-nfqueue"
)

func stubUDPTwinKernel(t *testing.T, drops bool) {
	t.Helper()
	prev := udpTwinKernelDrops
	udpTwinKernelDrops = func() bool { return drops }
	t.Cleanup(func() { udpTwinKernelDrops = prev })
}

func stubUDPTwinClock(t *testing.T, start time.Time) *time.Time {
	t.Helper()
	now := start
	prev := udpTwinNow
	udpTwinNow = func() time.Time { return now }
	t.Cleanup(func() { udpTwinNow = prev })
	return &now
}

const udpTwinOutDev = 7

func newUDPTwinWorker(t *testing.T, sets ...*config.SetConfig) (*Worker, func() [][]byte) {
	t.Helper()
	cfg := newUDPGateConfig(t, sets...)
	cfg.Queue.IPv6Enabled = true
	w := newTestWorker(t, &cfg)
	sent := captureInjected(t, w)
	t.Cleanup(w.pendingHello.ReleaseHolds)
	stubInjectRoute(t, udpTwinOutDev, true)
	return w, sent
}

func queueTwin(w *Worker, q verdictSetter, id uint32, raw []byte) {
	w.dispatch(&verdictCtx{id: id, q: q, outDev: udpTwinOutDev, hooked: true, hook: nfHookPostRouting}, raw)
}

func zeroRTTDatagram(dcid []byte) []byte {
	return append(append([]byte{0xd1, 0, 0, 0, 1, byte(len(dcid))}, dcid...), make([]byte, 41)...)
}

func udpTwinOnesSum(data []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(data); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(data[i : i+2]))
	}
	if len(data)%2 == 1 {
		sum += uint32(data[len(data)-1]) << 8
	}
	for sum > 0xffff {
		sum = (sum >> 16) + (sum & 0xffff)
	}
	return uint16(sum)
}

func validIPv4UDPChecksums(pkt []byte) bool {
	if len(pkt) < 28 || pkt[0]>>4 != 4 {
		return false
	}
	ihl := int(pkt[0]&0x0f) * 4
	if ihl < 20 || len(pkt) < ihl+8 || udpTwinOnesSum(pkt[:ihl]) != 0xffff {
		return false
	}
	pseudo := make([]byte, 12)
	copy(pseudo[0:8], pkt[12:20])
	pseudo[9] = 17
	binary.BigEndian.PutUint16(pseudo[10:12], uint16(len(pkt)-ihl))
	return udpTwinOnesSum(append(pseudo, pkt[ihl:]...)) == 0xffff
}

func validIPv6UDPChecksum(pkt []byte) bool {
	if len(pkt) < 48 || pkt[0]>>4 != 6 {
		return false
	}
	pseudo := make([]byte, 40)
	copy(pseudo[0:32], pkt[8:40])
	binary.BigEndian.PutUint32(pseudo[32:36], uint32(len(pkt)-40))
	pseudo[39] = 17
	return udpTwinOnesSum(append(pseudo, pkt[40:]...)) == 0xffff
}

func makeUDPTwinV4Packet(payload []byte, sport, dport uint16) []byte {
	pkt := makeV4UDPPacket(payload, net.ParseIP("10.10.15.43"), net.ParseIP("18.193.151.235"), sport, dport)
	pkt[1] = 0xb8
	binary.BigEndian.PutUint16(pkt[4:6], 0x4321)
	pkt[6] = 0x40
	pkt[8] = 63
	pkt[10], pkt[11] = 0, 0
	pkt[26], pkt[27] = 0x12, 0x34
	return pkt
}

func makeUDPTwinV6Packet(payload []byte, sport, dport uint16) []byte {
	pkt := makeV6UDPPacketWithExt(payload, sport, dport, 0, nil)
	pkt[0], pkt[1], pkt[2], pkt[3] = 0x6b, 0x81, 0x23, 0x45
	pkt[7] = 61
	pkt[46], pkt[47] = 0, 0
	return pkt
}

func TestUDPTwinReinjectsBackToBackQUICInitialOnPre418Kernel(t *testing.T) {
	stubUDPTwinKernel(t, true)
	now := stubUDPTwinClock(t, time.Unix(1700000000, 0))

	w, sent := newUDPTwinWorker(t)
	q := &verdictLog{}
	flow := newSplitQUICHello(t, []byte{0x11, 1, 2, 3, 4, 5, 6, 7}, []byte{0x12, 1, 2, 3, 4, 5, 6, 7}, "quic.nginx.org")

	p1 := makeUDPTwinV4Packet(flow.first, 50149, 443)
	p2 := makeUDPTwinV4Packet(flow.completing, 50149, 443)
	p2Padded := append(append([]byte(nil), p2...), 0xde, 0xad, 0xbe, 0xef)

	queueTwin(w, q, 1, p1)
	*now = now.Add(1250 * time.Microsecond)
	queueTwin(w, q, 2, p2Padded)

	wantVerdicts(t, q.list(), acceptOf(1), dropOf(2))

	got := sent()
	if len(got) != 1 {
		t.Fatalf("re-injected packets = %d, want 1", len(got))
	}
	out := got[0]
	if len(out) != 28+len(flow.completing) {
		t.Fatalf("re-injected length = %d, want %d (trailing padding must be stripped)", len(out), 28+len(flow.completing))
	}
	if !bytes.Equal(out[28:], flow.completing) {
		t.Fatal("re-injected UDP payload differs from datagram 2")
	}
	if out[1] != p2[1] || !bytes.Equal(out[4:6], p2[4:6]) || out[6] != p2[6] || out[8] != p2[8] {
		t.Fatalf("IP header fields changed: tos=%#x id=%x flags=%#x ttl=%d, want %#x %x %#x %d",
			out[1], out[4:6], out[6], out[8], p2[1], p2[4:6], p2[6], p2[8])
	}
	if !bytes.Equal(out[12:24], p2[12:24]) {
		t.Fatal("addresses or ports changed on re-injected packet")
	}
	if !validIPv4UDPChecksums(out) {
		t.Fatal("re-injected IPv4 packet has invalid IP or UDP checksum")
	}
}

func TestUDPTwinDisabledOnModernKernel(t *testing.T) {
	stubUDPTwinKernel(t, false)
	now := stubUDPTwinClock(t, time.Unix(1700000000, 0))

	w, sent := newUDPTwinWorker(t)
	q := &verdictLog{}
	flow := newSplitQUICHello(t, []byte{0x21, 1, 2, 3, 4, 5, 6, 7}, []byte{0x22, 1, 2, 3, 4, 5, 6, 7}, "quic.nginx.org")

	queueTwin(w, q, 1, makeUDPTwinV4Packet(flow.first, 50150, 443))
	*now = now.Add(time.Millisecond)
	queueTwin(w, q, 2, makeUDPTwinV4Packet(flow.completing, 50150, 443))

	wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2))
	if got := sent(); len(got) != 0 {
		t.Fatalf("modern kernel must not re-inject datagrams, got %d", len(got))
	}
}

func TestUDPTwinClashWindowDoesNotResetUntilFlowTTLExpires(t *testing.T) {
	stubUDPTwinKernel(t, true)
	now := stubUDPTwinClock(t, time.Unix(1700000000, 0))

	w, sent := newUDPTwinWorker(t)
	q := &verdictLog{}
	flow := newSplitQUICHello(t, []byte{0x31, 1, 2, 3, 4, 5, 6, 7}, []byte{0x32, 1, 2, 3, 4, 5, 6, 7}, "quic.nginx.org")

	queueTwin(w, q, 1, makeUDPTwinV4Packet(flow.first, 50151, 443))

	*now = now.Add(300 * time.Millisecond)
	queueTwin(w, q, 2, makeUDPTwinV4Packet(flow.completing, 50151, 443))

	*now = now.Add(time.Millisecond)
	queueTwin(w, q, 3, makeUDPTwinV4Packet(flow.oneRTT, 50151, 443))

	wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2), acceptOf(3))
	if got := sent(); len(got) != 0 {
		t.Fatalf("datagrams past the clash window must not be re-injected, got %d", len(got))
	}

	*now = now.Add(udpTwinFlowTTL + time.Second)
	queueTwin(w, q, 4, makeUDPTwinV4Packet(flow.first, 50151, 443))
	*now = now.Add(time.Millisecond)
	queueTwin(w, q, 5, makeUDPTwinV4Packet(flow.completing, 50151, 443))

	wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2), acceptOf(3), acceptOf(4), dropOf(5))
	if got := sent(); len(got) != 1 {
		t.Fatalf("after flow TTL expiry, a fresh back-to-back pair must re-inject datagram 2, got %d", len(got))
	}
}

func TestUDPTwinMatchedStopForgetsFlowWithoutReinjection(t *testing.T) {
	block := newDomainOnlyQUICSet(config.ConfigOff)
	block.Routing.Enabled = true
	block.Routing.Mode = config.RoutingModeBlock
	block.Routing.BlockAction = config.BlockActionDrop

	cases := map[string]config.SetConfig{
		"drop":   newDomainOnlyQUICSet(config.UDPModeDrop),
		"reject": newDomainOnlyQUICSet(config.UDPModeReject),
		"block":  block,
	}

	for name, set := range cases {
		t.Run(name, func(t *testing.T) {
			stubUDPTwinKernel(t, true)
			now := stubUDPTwinClock(t, time.Unix(1700000000, 0))

			s := set
			w, sent := newUDPTwinWorker(t, &s)
			w.clientSock = sock.NewSenderWithFDs(-1, -1)
			q := &verdictLog{}
			flow := newSplitQUICHello(t, []byte{0x41, 1, 2, 3, 4, 5, 6, 7}, []byte{0x42, 1, 2, 3, 4, 5, 6, 7}, "www.blocked.example")

			queueTwin(w, q, 1, makeUDPTwinV4Packet(flow.first, 50152, 443))
			*now = now.Add(time.Millisecond)
			queueTwin(w, q, 2, makeUDPTwinV4Packet(flow.completing, 50152, 443))

			wantVerdicts(t, q.list(), acceptOf(1), dropOf(2))
			if got := sent(); len(got) != 0 {
				t.Fatalf("matched %s must not re-inject datagram 2, got %d", name, len(got))
			}

			connKey := "10.10.15.43:50152->18.193.151.235:443"
			if w.udpTwins.InClashWindow(connKey, *now) {
				t.Fatalf("matched %s must forget the flow from udpTwins", name)
			}
		})
	}
}

func TestUDPTwinGuardRails(t *testing.T) {
	flow := newSplitQUICHello(t, []byte{0x51, 1, 2, 3, 4, 5, 6, 7}, []byte{0x52, 1, 2, 3, 4, 5, 6, 7}, "quic.nginx.org")

	t.Run("TUN mode", func(t *testing.T) {
		stubUDPTwinKernel(t, true)
		now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
		w, sent := newUDPTwinWorker(t)

		if v := w.ProcessPacket(makeUDPTwinV4Packet(flow.first, 50160, 443)); v != engine.VerdictAccept {
			t.Fatalf("datagram 1 verdict = %v, want accept", v)
		}
		*now = now.Add(time.Millisecond)
		if v := w.ProcessPacket(makeUDPTwinV4Packet(flow.completing, 50160, 443)); v != engine.VerdictAccept {
			t.Fatalf("datagram 2 verdict = %v, want accept", v)
		}
		if got := sent(); len(got) != 0 {
			t.Fatalf("TUN mode must not re-inject, got %d", len(got))
		}
	})

	t.Run("zero queue mark", func(t *testing.T) {
		stubUDPTwinKernel(t, true)
		now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
		w, sent := newUDPTwinWorker(t)
		cfg := *w.getConfig()
		cfg.Queue.Mark = 0
		w.cfg.Store(&cfg)
		q := &verdictLog{}

		queueTwin(w, q, 1, makeUDPTwinV4Packet(flow.first, 50161, 443))
		*now = now.Add(time.Millisecond)
		queueTwin(w, q, 2, makeUDPTwinV4Packet(flow.completing, 50161, 443))

		wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2))
		if got := sent(); len(got) != 0 {
			t.Fatalf("zero queue mark must not re-inject, got %d", len(got))
		}
	})

	t.Run("foreign tunnel egress", func(t *testing.T) {
		stubUDPTwinKernel(t, true)
		now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
		w, sent := newUDPTwinWorker(t)
		q := &verdictLog{}

		w.dispatch(&verdictCtx{id: 1, q: q, hooked: true, hook: nfHookPostRouting, tunnel: "wg0"}, makeUDPTwinV4Packet(flow.first, 50162, 443))
		*now = now.Add(time.Millisecond)
		w.dispatch(&verdictCtx{id: 2, q: q, hooked: true, hook: nfHookPostRouting, tunnel: "wg0"}, makeUDPTwinV4Packet(flow.completing, 50162, 443))

		wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2))
		if got := sent(); len(got) != 0 {
			t.Fatalf("foreign tunnel egress must not re-inject, got %d", len(got))
		}
	})

	t.Run("foreign mark routed to another OIF", func(t *testing.T) {
		stubUDPTwinKernel(t, true)
		now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
		w, sent := newUDPTwinWorker(t)
		stubInjectRoute(t, 2, true)
		q := &verdictLog{}

		w.dispatch(&verdictCtx{id: 1, q: q, hooked: true, hook: nfHookPostRouting, foreignMark: 0x100, outDev: 7}, makeUDPTwinV4Packet(flow.first, 50163, 443))
		*now = now.Add(time.Millisecond)
		w.dispatch(&verdictCtx{id: 2, q: q, hooked: true, hook: nfHookPostRouting, foreignMark: 0x100, outDev: 7}, makeUDPTwinV4Packet(flow.completing, 50163, 443))

		wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2))
		if got := sent(); len(got) != 0 {
			t.Fatalf("foreign mark routed elsewhere must not re-inject, got %d", len(got))
		}
	})

	t.Run("foreign mark routed to same OIF still re-injects", func(t *testing.T) {
		stubUDPTwinKernel(t, true)
		now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
		w, sent := newUDPTwinWorker(t)
		q := &verdictLog{}

		w.dispatch(&verdictCtx{id: 1, q: q, hooked: true, hook: nfHookPostRouting, foreignMark: 0x100, outDev: 7}, makeUDPTwinV4Packet(flow.first, 50164, 443))
		*now = now.Add(time.Millisecond)
		w.dispatch(&verdictCtx{id: 2, q: q, hooked: true, hook: nfHookPostRouting, foreignMark: 0x100, outDev: 7}, makeUDPTwinV4Packet(flow.completing, 50164, 443))

		wantVerdicts(t, q.list(), acceptOf(1), dropOf(2))
		if got := sent(); len(got) != 1 {
			t.Fatalf("foreign mark leaving by the same OIF must re-inject datagram 2, got %d", len(got))
		}
	})

	t.Run("unmarked packet a source rule sends out another interface", func(t *testing.T) {
		stubUDPTwinKernel(t, true)
		now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
		w, sent := newUDPTwinWorker(t)
		stubInjectRoute(t, 2, true)
		q := &verdictLog{}

		queueTwin(w, q, 1, makeUDPTwinV4Packet(flow.first, 50167, 443))
		*now = now.Add(time.Millisecond)
		queueTwin(w, q, 2, makeUDPTwinV4Packet(flow.completing, 50167, 443))

		wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2))
		if got := sent(); len(got) != 0 {
			t.Fatalf("a datagram b4's own packets would send out another interface must not be re-sent, got %d", len(got))
		}
	})

	t.Run("route lookup fails", func(t *testing.T) {
		stubUDPTwinKernel(t, true)
		now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
		w, sent := newUDPTwinWorker(t)
		stubInjectRoute(t, 0, false)
		q := &verdictLog{}

		w.dispatch(&verdictCtx{id: 1, q: q, hooked: true, hook: nfHookPostRouting, foreignMark: 0x100, outDev: 7}, makeUDPTwinV4Packet(flow.first, 50168, 443))
		*now = now.Add(time.Millisecond)
		w.dispatch(&verdictCtx{id: 2, q: q, hooked: true, hook: nfHookPostRouting, foreignMark: 0x100, outDev: 7}, makeUDPTwinV4Packet(flow.completing, 50168, 443))

		wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2))
		if got := sent(); len(got) != 0 {
			t.Fatalf("an unknown route must not re-send, got %d", len(got))
		}
	})

	t.Run("unknown output interface", func(t *testing.T) {
		stubUDPTwinKernel(t, true)
		now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
		w, sent := newUDPTwinWorker(t)
		q := &verdictLog{}

		w.dispatch(&verdictCtx{id: 1, q: q, hooked: true, hook: nfHookPostRouting}, makeUDPTwinV4Packet(flow.first, 50169, 443))
		*now = now.Add(time.Millisecond)
		w.dispatch(&verdictCtx{id: 2, q: q, hooked: true, hook: nfHookPostRouting}, makeUDPTwinV4Packet(flow.completing, 50169, 443))

		wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2))
		if got := sent(); len(got) != 0 {
			t.Fatalf("a datagram with no output interface must not be re-sent, got %d", len(got))
		}
	})

	for _, c := range []struct {
		name   string
		hooked bool
		hook   uint8
		sport  uint16
		resend bool
	}{
		{"queued in FORWARD before the filter table", true, nfHookForward, 50172, false},
		{"no hook reported", false, 0, 50173, false},
		{"the router's own packet at OUTPUT", true, nfHookLocalOut, 50174, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			stubUDPTwinKernel(t, true)
			now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
			w, sent := newUDPTwinWorker(t)
			q := &verdictLog{}

			w.dispatch(&verdictCtx{id: 1, q: q, hooked: c.hooked, hook: c.hook, outDev: udpTwinOutDev}, makeUDPTwinV4Packet(flow.first, c.sport, 443))
			*now = now.Add(time.Millisecond)
			w.dispatch(&verdictCtx{id: 2, q: q, hooked: c.hooked, hook: c.hook, outDev: udpTwinOutDev}, makeUDPTwinV4Packet(flow.completing, c.sport, 443))

			if c.resend {
				wantVerdicts(t, q.list(), acceptOf(1), dropOf(2))
				if got := sent(); len(got) != 1 {
					t.Fatalf("re-sent packets = %d, want 1", len(got))
				}
				return
			}
			wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2))
			if got := sent(); len(got) != 0 {
				t.Fatalf("a datagram that still has firewall rules ahead of it must not be re-sent past them, got %d", len(got))
			}
		})
	}

	t.Run("self-dialed", func(t *testing.T) {
		stubUDPTwinKernel(t, true)
		now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
		w, sent := newUDPTwinWorker(t)
		q := &verdictLog{}

		w.dispatch(&verdictCtx{id: 1, q: q, hooked: true, hook: nfHookPostRouting, outDev: udpTwinOutDev, selfDialed: true}, makeUDPTwinV4Packet(flow.first, 50171, 443))
		*now = now.Add(time.Millisecond)
		w.dispatch(&verdictCtx{id: 2, q: q, hooked: true, hook: nfHookPostRouting, outDev: udpTwinOutDev, selfDialed: true}, makeUDPTwinV4Packet(flow.completing, 50171, 443))

		wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2))
		if got := sent(); len(got) != 0 {
			t.Fatalf("b4's own dial must not be re-sent, got %d", len(got))
		}
	})

	t.Run("IPv6 without IPv6Ready", func(t *testing.T) {
		stubUDPTwinKernel(t, true)
		now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
		cfg := config.NewConfig()
		cfg.Queue.IPv6Enabled = true
		w := newTestWorker(t, &cfg)
		fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_SEQPACKET|syscall.SOCK_CLOEXEC, 0)
		if err != nil {
			t.Fatalf("socketpair: %v", err)
		}
		t.Cleanup(func() {
			_ = syscall.Close(fds[0])
			_ = syscall.Close(fds[1])
		})
		w.sock = sock.NewSenderWithFDs(fds[0], -1)
		q := &verdictLog{}

		queueTwin(w, q, 1, makeUDPTwinV6Packet(flow.first, 50165, 443))
		*now = now.Add(time.Millisecond)
		queueTwin(w, q, 2, makeUDPTwinV6Packet(flow.completing, 50165, 443))

		wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2))
		buf := make([]byte, 2048)
		if n, _, err := syscall.Recvfrom(fds[1], buf, syscall.MSG_DONTWAIT); err == nil && n > 0 {
			t.Fatalf("IPv6 without IPv6Ready must not send on IPv4 socket, got %d bytes", n)
		}
	})

	t.Run("IPv6 with extension header falls back to accept", func(t *testing.T) {
		stubUDPTwinKernel(t, true)
		now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
		w, sent := newUDPTwinWorker(t)
		q := &verdictLog{}
		ext := []byte{17, 0, 0, 0, 0, 0, 0, 0}

		queueTwin(w, q, 1, makeV6UDPPacketWithExt(flow.first, 50166, 443, 0, ext))
		*now = now.Add(time.Millisecond)
		queueTwin(w, q, 2, makeV6UDPPacketWithExt(flow.completing, 50166, 443, 0, ext))

		wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2))
		if got := sent(); len(got) != 0 {
			t.Fatalf("IPv6 packet with extension header must fall back to accept, got %d", len(got))
		}
	})
}

func TestUDPTwinReinjectsIPv6SplitQUICInitial(t *testing.T) {
	stubUDPTwinKernel(t, true)
	now := stubUDPTwinClock(t, time.Unix(1700000000, 0))

	w, sent := newUDPTwinWorker(t)
	q := &verdictLog{}
	flow := newSplitQUICHello(t, []byte{0x61, 1, 2, 3, 4, 5, 6, 7}, []byte{0x62, 1, 2, 3, 4, 5, 6, 7}, "quic.nginx.org")

	p1 := makeUDPTwinV6Packet(flow.first, 50170, 443)
	p2 := makeUDPTwinV6Packet(flow.completing, 50170, 443)

	queueTwin(w, q, 1, p1)
	*now = now.Add(time.Millisecond)
	queueTwin(w, q, 2, p2)

	wantVerdicts(t, q.list(), acceptOf(1), dropOf(2))

	got := sent()
	if len(got) != 1 {
		t.Fatalf("re-injected IPv6 packets = %d, want 1", len(got))
	}
	out := got[0]
	if len(out) != 48+len(flow.completing) {
		t.Fatalf("re-injected IPv6 length = %d, want %d", len(out), 48+len(flow.completing))
	}
	if !bytes.Equal(out[48:], flow.completing) {
		t.Fatal("re-injected IPv6 UDP payload differs from datagram 2")
	}
	if !bytes.Equal(out[0:4], p2[0:4]) || out[7] != p2[7] || !bytes.Equal(out[8:44], p2[8:44]) {
		t.Fatal("IPv6 traffic class, flow label, hop limit, addresses or ports changed")
	}
	if !validIPv6UDPChecksum(out) {
		t.Fatal("re-injected IPv6 packet has invalid UDP checksum")
	}
}

func TestUDPTwinCoalesceFirstDatagramProtectsFollowUp(t *testing.T) {
	for _, domainOnly := range []bool{true, false} {
		t.Run(fmt.Sprintf("domainOnly=%v", domainOnly), func(t *testing.T) {
			stubUDPTwinKernel(t, true)
			now := stubUDPTwinClock(t, time.Unix(1700000000, 0))

			set := newDomainOnlyQUICSet(config.UDPModeCoalesce)
			set.Targets.SNIDomains = []string{"quic.nginx.org"}
			set.Targets.DomainOnly = domainOnly
			w, sent := newUDPTwinWorker(t, &set)
			q := &verdictLog{}

			odcid := []byte{0x71, 1, 2, 3, 4, 5, 6, 7}
			hello := buildQUICInitialWithSNI(t, odcid, "quic.nginx.org")
			followUp := zeroRTTDatagram(odcid)

			queueTwin(w, q, 1, makeUDPTwinV4Packet(hello, 50180, 443))
			*now = now.Add(time.Millisecond)
			queueTwin(w, q, 2, makeUDPTwinV4Packet(followUp, 50180, 443))

			wantVerdicts(t, q.list(), dropOf(1), dropOf(2))

			got := sent()
			if len(got) != coalesceDecoys+2 {
				t.Fatalf("sent packets = %d, want the decoys, coalesced datagram 1 and re-injected datagram 2", len(got))
			}
			got = got[coalesceDecoys:]
			if len(got[0]) <= 28+len(hello) {
				t.Fatalf("first sent packet len = %d, want coalesced (> %d)", len(got[0]), 28+len(hello))
			}
			if !bytes.Equal(got[1][28:], followUp) {
				t.Fatal("second sent packet payload differs from follow-up datagram")
			}
			if !validIPv4UDPChecksums(got[1]) {
				t.Fatal("re-injected follow-up packet has invalid checksum")
			}
		})
	}
}

func TestUDPTwinReinjectsAnUnmarkedForwardedDatagram(t *testing.T) {
	stubUDPTwinKernel(t, true)
	now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
	w, sent := newUDPTwinWorker(t)
	q := &verdictLog{}
	flow := newSplitQUICHello(t, []byte{0x98, 1, 2, 3, 4, 5, 6, 7}, []byte{0x99, 1, 2, 3, 4, 5, 6, 7}, "quic.nginx.org")

	out := uint32(udpTwinOutDev)
	for i, payload := range [][]byte{flow.first, flow.completing} {
		id := uint32(i + 1)
		raw := makeUDPTwinV4Packet(payload, 50192, 443)
		w.handleQueued(&verdictCtx{id: id, q: q}, nfqueue.Attribute{PacketID: &id, Payload: &raw, OutDev: &out, Hook: hookAt(nfHookPostRouting)}, uint(w.getConfig().Queue.Mark))
		*now = now.Add(time.Millisecond)
	}

	wantVerdicts(t, q.list(), acceptOf(1), dropOf(2))
	if got := sent(); len(got) != 1 {
		t.Fatalf("an unmarked datagram leaving by the raw socket's route must be re-sent, got %d", len(got))
	}
}

func TestUDPTwinKeepsTheDatagramWhenTheResendFails(t *testing.T) {
	stubUDPTwinKernel(t, true)
	now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
	w, _ := newUDPTwinWorker(t)
	w.sock = sock.NewSenderWithFDs(-1, -1)
	q := &verdictLog{}
	flow := newSplitQUICHello(t, []byte{0xa3, 1, 2, 3, 4, 5, 6, 7}, []byte{0xa4, 1, 2, 3, 4, 5, 6, 7}, "quic.nginx.org")

	queueTwin(w, q, 1, makeUDPTwinV4Packet(flow.first, 50202, 443))
	*now = now.Add(time.Millisecond)
	queueTwin(w, q, 2, makeUDPTwinV4Packet(flow.completing, 50202, 443))

	wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2))
}

func TestUDPTwinLeavesNonQUICDatagramsAlone(t *testing.T) {
	stubUDPTwinKernel(t, true)
	now := stubUDPTwinClock(t, time.Unix(1700000000, 0))
	w, sent := newUDPTwinWorker(t)
	q := &verdictLog{}

	payload := bytes.Repeat([]byte{0x5a}, 1200)
	queueTwin(w, q, 1, makeUDPTwinV4Packet(payload, 50190, 443))
	*now = now.Add(time.Millisecond)
	queueTwin(w, q, 2, makeUDPTwinV4Packet(payload, 50190, 443))

	wantVerdicts(t, q.list(), acceptOf(1), acceptOf(2))
	if got := sent(); len(got) != 0 {
		t.Fatalf("a datagram that is not a QUIC long header must not be re-sent, got %d", len(got))
	}
}

func TestUDPTwinFakeModeDoesNotOvertakeTheHeldHello(t *testing.T) {
	stubUDPTwinKernel(t, true)
	now := stubUDPTwinClock(t, time.Unix(1700000000, 0))

	set := newDomainOnlyQUICSet(config.UDPModeFake)
	set.Targets.SNIDomains = []string{"quic.nginx.org"}
	set.UDP.FakeSeqLength = 1
	set.UDP.Seg2Delay = 50
	w, sent := newUDPTwinWorker(t, &set)
	q := &verdictLog{}

	added := 0
	for len(injectInflight) < cap(injectInflight)-1 {
		injectInflight <- struct{}{}
		added++
	}
	t.Cleanup(func() {
		for i := 0; i < added; i++ {
			<-injectInflight
		}
	})

	odcid := []byte{0x97, 1, 2, 3, 4, 5, 6, 7}
	hello := buildQUICInitialWithSNI(t, odcid, "quic.nginx.org")
	followUp := zeroRTTDatagram(odcid)

	queueTwin(w, q, 1, makeUDPTwinV4Packet(hello, 50191, 443))
	*now = now.Add(time.Millisecond)
	queueTwin(w, q, 2, makeUDPTwinV4Packet(followUp, 50191, 443))
	w.wg.Wait()

	wantVerdicts(t, q.list(), dropOf(1), acceptOf(2))
	for _, p := range sent() {
		if len(p) >= 28 && bytes.Equal(p[28:], followUp) {
			t.Fatal("datagram 2 was re-sent ahead of the hello the fake path still holds")
		}
	}
}

func TestUDPTwinCacheCleanup(t *testing.T) {
	c := newUDPTwinCache()
	t0 := time.Unix(1700000000, 0)
	c.NoteConfirmed("a", t0)
	c.NoteConfirmed("b", t0.Add(20*time.Second))

	c.Cleanup(t0.Add(udpTwinFlowTTL + time.Second))
	if c.InClashWindow("a", t0.Add(udpTwinFlowTTL+time.Second)) {
		t.Fatal("expired flow must be evicted by Cleanup")
	}
	if _, ok := c.flows["a"]; ok {
		t.Fatal("expired flow remained in map after Cleanup")
	}
	if _, ok := c.flows["b"]; !ok {
		t.Fatal("active flow was evicted prematurely by Cleanup")
	}
}
