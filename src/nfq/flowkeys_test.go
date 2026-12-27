package nfq

import (
	"fmt"
	"net/netip"
	"testing"
)

func TestTheConnectionKeyKeepsItsFormat(t *testing.T) {
	for _, tc := range []struct {
		clientIP   string
		clientPort uint16
		serverIP   string
		serverPort uint16
		want       string
	}{
		{"192.0.2.1", 44092, "198.51.100.7", 443, "192.0.2.1:44092->198.51.100.7:443"},
		{"2001:db8::1", 0, "2001:db8:ffff:ffff:ffff:ffff:ffff:ffff", 65535, "2001:db8::1:0->2001:db8:ffff:ffff:ffff:ffff:ffff:ffff:65535"},
		{"", 65535, "<nil>", 0, ":65535-><nil>:0"},
	} {
		if format := fmt.Sprintf(connKeyFormat, tc.clientIP, tc.clientPort, tc.serverIP, tc.serverPort); format != tc.want {
			t.Errorf("connKeyFormat gives %q, want %q", format, tc.want)
		}
		if got := connKeyOf(tc.clientIP, tc.clientPort, tc.serverIP, tc.serverPort); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestTheTunSourceCacheKeyHoldsEveryPartOfTheFlow(t *testing.T) {
	for _, tc := range []struct {
		proto        uint8
		src          string
		sport, dport uint16
		dst          string
		want         string
	}{
		{17, "192.0.2.1", 44092, 443, "198.51.100.7", "\x11192.0.2.1#44092:443@198.51.100.7"},
		{6, "2001:db8::1", 0, 65535, "2001:db8:ffff:ffff:ffff:ffff:ffff:ffff", "\x062001:db8::1#0:65535@2001:db8:ffff:ffff:ffff:ffff:ffff:ffff"},
		{255, "", 65535, 0, "<nil>", "\xff#65535:0@<nil>"},
	} {
		if got := cacheKey(tc.proto, tc.src, tc.sport, tc.dport, tc.dst); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestACollectedHelloIsFoundByTheAddressTheServerAnswers(t *testing.T) {
	for _, tc := range []struct {
		name       string
		translated netip.AddrPort
		want       string
	}{
		{"no NAT", netip.AddrPort{}, "10.0.0.1:42000->1.2.3.4:443"},
		{"behind NAT", netip.MustParseAddrPort("203.0.113.5:61000"), "203.0.113.5:61000->1.2.3.4:443"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCollectCountRig(t)
			r.flow(t, 42000).ReplyDestination = tc.translated
			r.hello(t, 42000)
			tracker := r.w.destState
			tracker.watchMu.RLock()
			defer tracker.watchMu.RUnlock()
			if len(tracker.replyWatches) != 1 || tracker.replyWatches[tc.want] == nil {
				t.Fatalf("want the answers watched under %q, got %v", tc.want, tracker.replyWatches)
			}
		})
	}
}
