package log

import (
	"slices"
	"strconv"
	"testing"
)

type feedHub interface {
	Subscribe() (chan string, []string)
	Unsubscribe(ch chan string)
	Snapshot() []string
	Broadcast(msg string)
}

func broadcastNumbers(hub feedHub, n int) []string {
	sent := make([]string, n)
	for i := range sent {
		sent[i] = strconv.Itoa(i)
		hub.Broadcast(sent[i])
	}
	return sent
}

func assertBuffered(t *testing.T, hub feedHub, want []string) {
	t.Helper()
	ch, onSubscribe := hub.Subscribe()
	defer hub.Unsubscribe(ch)
	for name, got := range map[string][]string{"Snapshot": hub.Snapshot(), "Subscribe": onSubscribe} {
		if got == nil || !slices.Equal(got, want) {
			t.Errorf("%s returned %d lines (nil: %t), want the last %d in order", name, len(got), got == nil, len(want))
		}
	}
}

func TestTheDiscoveryHubKeepsTheNewestLinesInOrder(t *testing.T) {
	hub := GetDiscoveryHub()
	t.Cleanup(hub.Reset)
	for _, n := range []int{0, 1, discoveryRingSize - 1, discoveryRingSize, discoveryRingSize + 1, 2*discoveryRingSize + 3, 2} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			hub.Reset()
			sent := broadcastNumbers(hub, n)
			assertBuffered(t, hub, sent[max(0, n-discoveryRingSize):])
		})
	}
}

func TestTheConnectionHubKeepsTheNewestLinesInOrder(t *testing.T) {
	hub := GetConnectionHub()
	for _, n := range []int{connectionRingSize, connectionRingSize + 1, 2*connectionRingSize + 3} {
		sent := broadcastNumbers(hub, n)
		assertBuffered(t, hub, sent[n-connectionRingSize:])
	}
}

func TestAFullListenerMissesLinesAndDoesNotBlockTheHub(t *testing.T) {
	for name, hub := range map[string]feedHub{"connections": GetConnectionHub(), "discovery": GetDiscoveryHub()} {
		t.Run(name, func(t *testing.T) {
			slow, _ := hub.Subscribe()
			gone, _ := hub.Subscribe()
			hub.Unsubscribe(gone)
			defer hub.Unsubscribe(slow)

			sent := broadcastNumbers(hub, cap(slow)+10)

			if len(slow) != 256 || len(gone) != 0 {
				t.Fatalf("the listener holds %d lines and the unsubscribed one %d, want 256 and 0", len(slow), len(gone))
			}
			for _, want := range sent[:256] {
				if got := <-slow; got != want {
					t.Fatalf("the listener received %q, want %q", got, want)
				}
			}
		})
	}
}
