package ctnl

import (
	"net/netip"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestNetnsFinderNamesTheSourceBehindASNAT(t *testing.T) {
	netnsRequire(t)
	resetState()
	t.Cleanup(resetState)
	tuple := func(proto uint8, src, dst string) Tuple {
		return mustTuple(t, proto, netip.MustParseAddrPort(src), netip.MustParseAddrPort(dst))
	}
	f := NewFinder(2, 200*time.Millisecond)
	t.Cleanup(f.Close)

	udpOrig := tuple(unix.IPPROTO_UDP, "10.9.3.2:40100", "203.0.113.30:443")
	udpReply := tuple(unix.IPPROTO_UDP, "203.0.113.30:443", "198.51.100.1:10194")
	netnsCreate(t, udpOrig, udpReply)
	tcpOrig := tuple(unix.IPPROTO_TCP, "10.9.3.2:40101", "203.0.113.30:443")
	tcpReply := tuple(unix.IPPROTO_TCP, "203.0.113.30:443", "198.51.100.1:40101")
	netnsCreateTCP(t, tcpOrig, tcpReply, TCPEstablished)

	for name, c := range map[string][2]Tuple{"UDP with a remapped port": {udpOrig, udpReply}, "TCP with its port kept": {tcpOrig, tcpReply}} {
		e, found, err := f.Find(c[1], Reply)
		if err != nil || !found || e.Original != c[0] || e.Reply != c[1] {
			t.Errorf("%s: Find by the wire tuple = %v / %v, found %v, err %v; want %v / %v", name, e.Original, e.Reply, found, err, c[0], c[1])
		}
	}

	if e, found, err := f.Find(udpOrig, Reply); err == nil && found && e.Reply == udpOrig {
		t.Errorf("the kernel reports which tuple is the reply one, got the queried tuple back as the reply: %v", e.Reply)
	}

	if _, found, err := f.Find(tuple(unix.IPPROTO_UDP, "203.0.113.30:443", "198.51.100.1:10195"), Reply); err != nil || found {
		t.Fatalf("a tuple the table does not hold: found %v, err %v; want false, nil", found, err)
	}
	if _, found, err := f.Find(udpReply, Reply); err != nil || !found {
		t.Fatalf("the socket keeps working after a miss: found %v, err %v", found, err)
	}
}
