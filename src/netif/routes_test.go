package netif

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/log"
	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
)

func fakeMainRoutes(t *testing.T, err error, prefixes ...string) *int {
	t.Helper()
	calls := new(int)
	var list []netip.Prefix
	for _, p := range prefixes {
		list = append(list, netip.MustParsePrefix(p))
	}
	prev := MainRoutes
	MainRoutes = func(v6 bool) ([]netip.Prefix, error) {
		*calls++
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(slices.Clone(list), func(p netip.Prefix) bool { return p.Addr().Is6() != v6 }), nil
	}
	Forget()
	t.Cleanup(func() {
		MainRoutes = prev
		Forget()
	})
	return calls
}

func TestHasSpecificRouteServesOnlyWhatTheMainTableReachesBeyondTheDefault(t *testing.T) {
	fakeMainRoutes(t, nil,
		"0.0.0.0/0", "192.168.1.0/24", "10.20.0.0/16", "203.0.113.0/30",
		"::/0", "2001:db8:1::/64", "fe80::/64")

	for _, c := range []struct {
		ip   string
		want bool
		why  string
	}{
		{"192.168.1.50", true, "a host on a connected LAN subnet"},
		{"10.20.3.4", true, "a host behind a more specific route, such as one bird learnt over the WAN interface"},
		{"203.0.113.2", true, "a neighbour on the provider's own subnet: the accepted gap until LAN interfaces are selected"},
		{"8.8.8.8", false, "a host on the internet, reached only through the default route"},
		{"::ffff:192.168.1.50", true, "an IPv4-mapped address is read as the IPv4 address it carries"},
		{"::ffff:8.8.8.8", false, "an IPv4-mapped internet host is still reached only through the default route"},
		{"2001:db8:1::42", true, "an IPv6 host on a connected prefix"},
		{"fe80::1", true, "a link-local neighbour"},
		{"2001:4860:4860::8888", false, "an IPv6 internet host, reached only through the default route"},
	} {
		if got := HasSpecificRoute(net.ParseIP(c.ip)); got != c.want {
			t.Errorf("HasSpecificRoute(%s) = %v: %s", c.ip, got, c.why)
		}
	}
	if HasSpecificRoute(nil) {
		t.Error("a missing address cannot be shown to be local")
	}
}

func TestARouteCoveringAHugePartOfTheAddressSpaceCountsAsADefaultRoute(t *testing.T) {
	fakeMainRoutes(t, nil,
		"0.0.0.0/0", "0.0.0.0/1", "128.0.0.0/1", "192.168.1.0/24", "10.0.0.0/8", "100.0.0.0/7",
		"::/0", "2000::/4", "3000::/4", "fd00:1::/64", "2a00::/16", "2a02::/15")

	for _, c := range []struct {
		ip   string
		want bool
		why  string
	}{
		{"8.8.8.8", false, "an internet host behind a VPN's 0.0.0.0/1 and 128.0.0.0/1 halves of the default route"},
		{"192.168.1.50", true, "a LAN host on its connected subnet"},
		{"10.9.8.7", true, "a /8 route still counts as specific"},
		{"100.1.2.3", false, "a /7 route covers too much of the address space to count as specific"},
		{"2001:4860:4860::8888", false, "an IPv6 internet host behind a VPN's 2000::/4 and 3000::/4 routes"},
		{"fd00:1::42", true, "an IPv6 LAN host on its connected prefix"},
		{"2a00:1::1", true, "a /16 IPv6 route still counts as specific"},
		{"2a02:1::1", false, "a /15 IPv6 route covers too much of the address space to count as specific"},
	} {
		if got := HasSpecificRoute(net.ParseIP(c.ip)); got != c.want {
			t.Errorf("HasSpecificRoute(%s) = %v: %s", c.ip, got, c.why)
		}
	}
}

func TestATableOfOnlyHugeRoutesRefusesRatherThanServingEveryone(t *testing.T) {
	fakeMainRoutes(t, nil, "0.0.0.0/1", "128.0.0.0/1", "2000::/4")
	if HasSpecificRoute(net.ParseIP("8.8.8.8")) || HasSpecificRoute(net.ParseIP("2001:4860:4860::8888")) {
		t.Error("a table holding only routes shorter than /8 or /16 still holds routes, so it must refuse an internet host")
	}
}

func TestHasSpecificRouteWithoutAnyMatch(t *testing.T) {
	fakeMainRoutes(t, nil, "192.168.1.0/24")
	if HasSpecificRoute(net.ParseIP("8.8.8.8")) {
		t.Error("an address no route reaches is not a local client")
	}
}

func TestHasSpecificRouteServesWhenTheTableCannotTell(t *testing.T) {
	fakeMainRoutes(t, errors.New("netlink refused"))
	if !HasSpecificRoute(net.ParseIP("8.8.8.8")) || !HasSpecificRoute(net.ParseIP("2001:4860:4860::8888")) {
		t.Error("an unreadable route table must keep the old behaviour and serve the client")
	}

	fakeMainRoutes(t, nil, "0.0.0.0/0", "192.168.1.0/24")
	if !HasSpecificRoute(net.ParseIP("2001:4860:4860::8888")) {
		t.Error("a table with no IPv6 routes cannot tell an IPv6 client apart, so the client is served")
	}
	if HasSpecificRoute(net.ParseIP("8.8.8.8")) {
		t.Error("the IPv4 routes still decide for IPv4 clients")
	}
}

func TestAnUnreadableRouteTableIsLoggedOncePerStreak(t *testing.T) {
	buf := &bytes.Buffer{}
	previous := log.Level(log.CurLevel.Load())
	log.Init(io.Discard, log.LevelInfo, true)
	log.StartCapture(buf)
	t.Cleanup(func() {
		log.StopCapture(buf)
		log.Init(os.Stderr, previous, true)
	})
	fail := true
	prev := MainRoutes
	MainRoutes = func(bool) ([]netip.Prefix, error) {
		if fail {
			return nil, errors.New("dump deadline exceeded")
		}
		return []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}, nil
	}
	Forget()
	t.Cleanup(func() {
		MainRoutes = prev
		Forget()
	})
	read := func(failing bool) {
		fail = failing
		specificMu.Lock()
		specificAt[0] = time.Time{}
		specificMu.Unlock()
		HasSpecificRoute(net.ParseIP("8.8.8.8"))
	}
	warnings := func() int { return strings.Count(buf.String(), "[WARN]") }

	read(true)
	read(true)
	if warnings() != 1 || !strings.Contains(buf.String(), "deadline") {
		t.Fatalf("two failed reads in a row must log one warning with the error, got:\n%s", buf.String())
	}
	read(false)
	read(true)
	if warnings() != 2 {
		t.Fatalf("a failure after a good read must be logged again, got:\n%s", buf.String())
	}
}

func TestHasSpecificRouteCachesTheTableUntilForget(t *testing.T) {
	calls := fakeMainRoutes(t, nil, "0.0.0.0/0", "192.168.1.0/24")
	for range 5 {
		HasSpecificRoute(net.ParseIP("192.168.1.9"))
	}
	if *calls != 1 {
		t.Fatalf("the IPv4 table was read %d times within its TTL, want once", *calls)
	}
	Forget()
	HasSpecificRoute(net.ParseIP("192.168.1.9"))
	if *calls != 2 {
		t.Fatalf("after Forget the table was read %d times, want a fresh read", *calls)
	}
}

func routeMessage(family, dstLen, table, typ byte, flags uint32, dst string, tableAttr uint32) netlink.Message {
	d := make([]byte, unix.SizeofRtMsg)
	d[0], d[1], d[4], d[7] = family, dstLen, table, typ
	binary.NativeEndian.PutUint32(d[8:12], flags)
	ae := netlink.NewAttributeEncoder()
	if tableAttr != 0 {
		ae.Uint32(unix.RTA_TABLE, tableAttr)
	}
	if dst != "" {
		ae.Bytes(unix.RTA_DST, netip.MustParseAddr(dst).AsSlice())
	}
	attrs, _ := ae.Encode()
	return netlink.Message{Header: netlink.Header{Type: unix.RTM_NEWROUTE}, Data: append(d, attrs...)}
}

func TestParseMainRoutesKeepsOnlyUnicastRoutesOfTheMainTable(t *testing.T) {
	const v4, v6 = unix.AF_INET, unix.AF_INET6
	main := byte(unix.RT_TABLE_MAIN)
	msgs := []netlink.Message{
		routeMessage(v4, 24, main, unix.RTN_UNICAST, 0, "192.168.1.0", unix.RT_TABLE_MAIN),
		routeMessage(v4, 0, main, unix.RTN_UNICAST, 0, "", unix.RT_TABLE_MAIN),
		routeMessage(v4, 0, main, unix.RTN_UNREACHABLE, 0, "", unix.RT_TABLE_MAIN),
		routeMessage(v4, 8, main, unix.RTN_BLACKHOLE, 0, "10.0.0.0", unix.RT_TABLE_MAIN),
		routeMessage(v4, 16, main, unix.RTN_PROHIBIT, 0, "172.16.0.0", unix.RT_TABLE_MAIN),
		routeMessage(v4, 32, unix.RT_TABLE_LOCAL, unix.RTN_UNICAST, 0, "198.51.100.1", unix.RT_TABLE_LOCAL),
		routeMessage(v4, 24, unix.RT_TABLE_COMPAT, unix.RTN_UNICAST, 0, "100.64.1.0", unix.RT_TABLE_MAIN),
		routeMessage(v4, 24, main, unix.RTN_UNICAST, 0, "100.64.2.0", 1000),
		routeMessage(v4, 32, main, unix.RTN_UNICAST, unix.RTM_F_CLONED, "8.8.8.8", unix.RT_TABLE_MAIN),
		routeMessage(v6, 64, main, unix.RTN_UNICAST, 0, "2001:db8::", unix.RT_TABLE_MAIN),
		{Header: netlink.Header{Type: unix.RTM_DELROUTE}, Data: routeMessage(v4, 24, main, unix.RTN_UNICAST, 0, "192.0.2.0", unix.RT_TABLE_MAIN).Data},
	}
	var got []string
	for _, p := range parseMainRoutes(msgs, false) {
		got = append(got, p.String())
	}
	want := []string{"192.168.1.0/24", "0.0.0.0/0", "100.64.1.0/24"}
	if !slices.Equal(got, want) {
		t.Fatalf("IPv4 main unicast routes = %v, want %v: unreachable, blackhole and prohibit routes, other tables and cached clones do not count", got, want)
	}
	if got := parseMainRoutes(msgs, true); len(got) != 1 || got[0].String() != "2001:db8::/64" {
		t.Fatalf("IPv6 main unicast routes = %v, want only 2001:db8::/64", got)
	}
}

func TestTheRealRouteDumpCarriesEveryRouteOfProcNetRoute(t *testing.T) {
	raw, err := os.ReadFile("/proc/net/route")
	if err != nil {
		t.Skipf("no /proc/net/route here: %v", err)
	}
	list, err := dumpMainRoutes(false)
	if err != nil {
		t.Skipf("no netlink route dump here: %v", err)
	}
	for _, line := range strings.Split(string(raw), "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 8 || f[0] == "*" {
			continue
		}
		flags, _ := strconv.ParseUint(f[3], 16, 32)
		dst, err1 := strconv.ParseUint(f[1], 16, 32)
		mask, err2 := strconv.ParseUint(f[7], 16, 32)
		if flags&routeFlagReject != 0 || err1 != nil || err2 != nil {
			continue
		}
		var a [4]byte
		binary.NativeEndian.PutUint32(a[:], uint32(dst))
		var m [4]byte
		binary.NativeEndian.PutUint32(m[:], uint32(mask))
		bits, _ := net.IPMask(m[:]).Size()
		want := netip.PrefixFrom(netip.AddrFrom4(a), bits)
		if !slices.Contains(list, want) {
			t.Errorf("the netlink dump %v misses %s from /proc/net/route, so the route rule would read the wrong table", list, want)
		}
	}
}

func fakeLocalAddrs(t *testing.T, tables ...map[string]string) *int {
	t.Helper()
	calls := new(int)
	prev := LocalAddrs
	LocalAddrs = func() map[netip.Addr]string {
		table := tables[min(*calls, len(tables)-1)]
		*calls++
		out := map[netip.Addr]string{}
		for ip, name := range table {
			out[netip.MustParseAddr(ip)] = name
		}
		return out
	}
	Forget()
	t.Cleanup(func() {
		LocalAddrs = prev
		Forget()
	})
	return calls
}

func TestAddrOwnerNamesTheInterfaceOfALocalAddress(t *testing.T) {
	calls := fakeLocalAddrs(t,
		map[string]string{"192.168.1.1": "br0", "2001:db8::1": "br0", "203.0.113.200": "eth9"},
		map[string]string{"192.168.1.1": "br0", "203.0.113.200": "eth9", "192.168.2.1": "br-guest"})

	if got := AddrOwner(net.ParseIP("192.168.1.1")); got != "br0" {
		t.Errorf("AddrOwner(192.168.1.1) = %q, want br0", got)
	}
	if got := AddrOwner(net.ParseIP("::ffff:203.0.113.200")); got != "eth9" {
		t.Errorf("an IPv4-mapped local address names %q, want eth9", got)
	}
	if *calls != 1 {
		t.Fatalf("hits read the addresses %d times, want once", *calls)
	}
	if got := AddrOwner(net.ParseIP("192.168.2.1")); got != "br-guest" {
		t.Errorf("an address that appeared after the last read names %q, want br-guest after one forced refresh", got)
	}
	if got := AddrOwner(net.ParseIP("198.51.100.7")); got != "" {
		t.Errorf("an address no interface owns names %q", got)
	}
	if *calls != 2 {
		t.Errorf("misses read the addresses %d times, want one forced refresh at most once a second", *calls)
	}
	ownerMu.Lock()
	ownerRetried = time.Now().Add(-2 * ownerRetry)
	ownerMu.Unlock()
	AddrOwner(net.ParseIP("198.51.100.7"))
	if *calls != 3 {
		t.Errorf("a miss a second later read the addresses %d times in all, want 3", *calls)
	}
}

func TestLocalAddrsLeaveLoopbackOut(t *testing.T) {
	if name, ok := readLocalAddrs()[netip.MustParseAddr("127.0.0.1")]; ok {
		t.Errorf("127.0.0.1 is owned by %q: an address on the loopback device would read as ingress lo, which b4 always serves", name)
	}
}
