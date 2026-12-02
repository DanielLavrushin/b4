package ctnl

import (
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/mdlayher/netlink"
	"github.com/mdlayher/netlink/nltest"
	"golang.org/x/sys/unix"
)

func encodeEntry(t *testing.T, tuples ...Tuple) []byte {
	t.Helper()
	ae := netlink.NewAttributeEncoder()
	for i, tuple := range tuples {
		encodeTuple(ae, uint16(attrTupleOrig+i), tuple)
	}
	ae.Uint32(attrID, 7)
	b, err := ae.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func entryReply(t *testing.T, m netlink.Message, tuples ...Tuple) []netlink.Message {
	return []netlink.Message{{
		Header: netlink.Header{Type: netlink.HeaderType(unix.NFNL_SUBSYS_CTNETLINK << 8), Sequence: m.Header.Sequence, PID: m.Header.PID},
		Data:   append([]byte{unix.AF_INET, unix.NFNETLINK_V0, 0, 0}, encodeEntry(t, tuples...)...),
	}}
}

func snatPair(t *testing.T) (orig, reply Tuple) {
	return mustTuple(t, unix.IPPROTO_UDP, netip.MustParseAddrPort("192.168.1.50:49874"), netip.MustParseAddrPort("1.2.3.4:443")),
		mustTuple(t, unix.IPPROTO_UDP, netip.MustParseAddrPort("1.2.3.4:443"), netip.MustParseAddrPort("198.51.100.1:44092"))
}

func TestParseEntryReadsBothTuples(t *testing.T) {
	for name, pair := range map[string][2]Tuple{
		"IPv4": func() [2]Tuple { o, r := snatPair(t); return [2]Tuple{o, r} }(),
		"IPv6": {
			mustTuple(t, unix.IPPROTO_TCP, netip.MustParseAddrPort("[fd00::50]:49874"), netip.MustParseAddrPort("[2001:db8::4]:443")),
			mustTuple(t, unix.IPPROTO_TCP, netip.MustParseAddrPort("[2001:db8::4]:443"), netip.MustParseAddrPort("[2001:db8::1]:44092")),
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseEntry(encodeEntry(t, pair[0], pair[1]))
			if err != nil {
				t.Fatal(err)
			}
			if want := (Entry{Original: pair[0], Reply: pair[1]}); got != want {
				t.Fatalf("parseEntry = %v / %v, want %v / %v", got.Original, got.Reply, want.Original, want.Reply)
			}
			if got.Original.Source() != pair[0].src || got.Reply.Destination() != pair[1].dst {
				t.Fatal("the accessors must return the tuple's own addresses")
			}
		})
	}
}

func TestParseEntryNeedsBothTuples(t *testing.T) {
	orig, _ := snatPair(t)
	if _, err := parseEntry(encodeEntry(t, orig)); err == nil {
		t.Fatal("an entry without its reply tuple cannot name the flow behind a NAT")
	}
}

func TestFinderReturnsTheEntryAndReusesItsSocket(t *testing.T) {
	orig, reply := snatPair(t)
	missing, fail := false, false
	k := useLookupKernel(t, func(m netlink.Message) ([]netlink.Message, error) {
		switch {
		case fail:
			return nltest.Error(int(unix.EPERM), []netlink.Message{m})
		case missing:
			return nltest.Error(int(unix.ENOENT), []netlink.Message{m})
		}
		return entryReply(t, m, orig, reply), nil
	})
	f := NewFinder(2, time.Second)
	t.Cleanup(f.Close)

	got, found, err := f.Find(reply, Reply)
	if err != nil || !found || got.Original != orig || got.Reply != reply {
		t.Fatalf("Find = %v / %v, %v, %v", got.Original, got.Reply, found, err)
	}
	missing = true
	if _, found, err := f.Find(reply, Reply); err != nil || found {
		t.Fatalf("a missing entry: found %v, err %v; want false, nil", found, err)
	}
	if n := k.dialCount(); n != 1 {
		t.Fatalf("a hit and a miss keep the socket, dialled %d times", n)
	}
	fail = true
	if _, _, err := f.Find(reply, Reply); err == nil {
		t.Fatal("a refused lookup must report its error")
	}
	fail = false
	if _, _, err := f.Find(reply, Reply); err != nil {
		t.Fatal(err)
	}
	if n := k.dialCount(); n != 2 {
		t.Fatalf("a socket that failed is replaced, dialled %d times, want 2", n)
	}
	if _, _, err := f.Find(reply, Direction(9)); !errors.Is(err, errTupleDirection) {
		t.Fatalf("an unknown direction is refused, got %v", err)
	}
}

func TestFinderLooksUpWhileTheDeletePathHasDisabledConntrack(t *testing.T) {
	orig, reply := snatPair(t)
	useLookupKernel(t, func(m netlink.Message) ([]netlink.Message, error) {
		return entryReply(t, m, orig, reply), nil
	})
	disable("the kernel rejected a conntrack delete: invalid argument")
	f := NewFinder(1, time.Second)
	t.Cleanup(f.Close)
	if e, found, err := f.Find(reply, Reply); err != nil || !found || e.Original != orig {
		t.Fatalf("a refused delete must not stop lookups: %v, found %v, err %v", e.Original, found, err)
	}
}

func TestFinderLooksUpInParallel(t *testing.T) {
	const readers = 4
	orig, reply := snatPair(t)
	var mu sync.Mutex
	arrived := 0
	all := make(chan struct{})
	useLookupKernel(t, func(m netlink.Message) ([]netlink.Message, error) {
		mu.Lock()
		arrived++
		if arrived == readers {
			close(all)
		}
		mu.Unlock()
		select {
		case <-all:
			return entryReply(t, m, orig, reply), nil
		case <-time.After(2 * time.Second):
			return nltest.Error(int(unix.ETIMEDOUT), []netlink.Message{m})
		}
	})
	f := NewFinder(readers, 5*time.Second)
	t.Cleanup(f.Close)

	var wg sync.WaitGroup
	errs := make(chan error, readers)
	for range readers {
		wg.Go(func() {
			if _, _, err := f.Find(reply, Reply); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("lookups from several readers must not wait for each other: %v", err)
	}
}

func TestFinderClosesSocketsReturnedAfterClose(t *testing.T) {
	_, reply := snatPair(t)
	k := useLookupKernel(t, func(m netlink.Message) ([]netlink.Message, error) {
		return nltest.Error(int(unix.ENOENT), []netlink.Message{m})
	})
	f := NewFinder(2, time.Second)
	if _, _, err := f.Find(reply, Reply); err != nil {
		t.Fatal(err)
	}
	f.Close()
	for range 2 {
		if _, _, err := f.Find(reply, Reply); err != nil {
			t.Fatal(err)
		}
	}
	if n := k.dialCount(); n != 3 {
		t.Fatalf("a closed finder keeps no socket, dialled %d times, want 3", n)
	}
}
