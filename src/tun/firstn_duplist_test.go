package tun

import (
	"testing"
	"time"
)

func TestFirstNFollowsTheDuplicationListDuringAFlow(t *testing.T) {
	const client, server = "192.168.0.10", "198.51.100.70"
	syn := flowPacket(client, server, 40000, 443, tcpSYN, 1000)
	nextSYN := flowPacket(client, server, 40000, 443, tcpSYN, 2000)
	data := flowPacket(client, server, 40000, 443, tcpACK, 1001)
	udp := testPacket(17, client, server, 40000, 443, 0)
	listed, unlisted := []string{"198.51.100.64/26"}, []string{"203.0.113.9"}

	l := newFirstNLimiter(captureParams{tcpLimit: 1, udpLimit: 1})
	now := time.Now()
	for _, step := range []struct {
		name string
		list []string
		raw  []byte
		hold bool
		want bool
	}{
		{name: "the first packet", raw: syn, want: true},
		{name: "a packet past the limit", raw: data, want: false},
		{name: "the address joins the list", list: listed, raw: data, want: true},
		{name: "the next packet under the same list", raw: data, want: true},
		{name: "a retransmitted SYN", raw: syn, want: true},
		{name: "a new connection on the same ports", raw: nextSYN, want: true},
		{name: "its next packet", raw: data, want: true},
		{name: "the first UDP packet to the same address", raw: udp, want: true},
		{name: "UDP is never duplicated", raw: udp, want: false},
		{name: "the address leaves the list", list: unlisted, raw: data, want: false},
		{name: "a retransmitted SYN past the limit", raw: nextSYN, want: false},
		{name: "a new connection to an address off the list", raw: syn, want: true},
		{name: "past its limit, and then held", raw: data, hold: true, want: false},
		{name: "a held flow", raw: data, want: true},
		{name: "a list change ends the hold and restarts the count", list: unlisted, raw: data, want: true},
		{name: "past the restarted count", raw: data, want: false},
		{name: "the address joins the list again", list: listed, raw: data, want: true},
	} {
		if step.list != nil {
			l.setParams(captureParams{tcpLimit: 1, udpLimit: 1, dupIPs: step.list})
		}
		if got := passes(l, step.raw, now); got != step.want {
			t.Errorf("%s: processed = %v, want %v", step.name, got, step.want)
		}
		if step.hold {
			l.hold(step.raw)
		}
	}
}
