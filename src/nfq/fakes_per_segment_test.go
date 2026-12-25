package nfq

import (
	"net"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sock"
)

func TestOneToElevenFakesGoBeforeTheFirstSegment(t *testing.T) {
	dst4, dst6 := net.IPv4(1, 2, 3, 4), net.ParseIP(v6TestDst)
	senders := map[string]func(w *Worker, set *config.SetConfig, hello []byte){
		"disorder over IPv4": func(w *Worker, set *config.SetConfig, hello []byte) {
			w.sendDisorderFragments(set, makeV4TCPPacket(hello, 1000), dst4)
		},
		"disorder over IPv6": func(w *Worker, set *config.SetConfig, hello []byte) {
			w.sendDisorderFragmentsV6(set, makeV6TCPPacket(hello, 1000), dst6)
		},
		"combo over IPv4": func(w *Worker, set *config.SetConfig, hello []byte) {
			w.sendComboFragments(set, makeV4TCPPacket(hello, 1000), dst4, true)
		},
		"combo over IPv6": func(w *Worker, set *config.SetConfig, hello []byte) {
			w.sendComboFragmentsV6(set, makeV6TCPPacket(hello, 1000), dst6, true)
		},
	}
	cfg := config.NewConfig()
	w := newTestWorker(t, &cfg)
	w.clock = func(time.Duration) {}
	for name, send := range senders {
		packets := func(count int, pattern []byte) (sent int) {
			set := config.NewSetConfig()
			set.Fragmentation.SeqOverlapBytes = pattern
			set.Fragmentation.Combo.FakePerSegCount, set.Fragmentation.Combo.FakePerSegCountMax = count, 0
			set.Fragmentation.Disorder.FakePerSegCount, set.Fragmentation.Disorder.FakePerSegCountMax = count, 0
			w.sock = sock.NewRecordingSender(func([]byte) { sent++ })
			send(w, &set, buildClientHello("example.org", 0, 0))
			return sent
		}
		segments := packets(5, nil)
		if segments < 2 {
			t.Fatalf("%s: %d packets without fakes, want a split hello", name, segments)
		}
		for count, want := range map[int]int{-3: 1, 0: 1, 1: 1, 4: 4, 11: 11, 12: 11, 400: 11} {
			if got := packets(count, []byte{0x16}) - segments; got != want {
				t.Errorf("%s with %d fakes per segment: %d fakes sent, want %d", name, count, got, want)
			}
		}
	}
}
