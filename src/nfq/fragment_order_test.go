package nfq

import (
	"context"
	"encoding/binary"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/sock"
)

var fragmentOrderCases = []struct {
	name      string
	order     string
	reverse   bool
	headFirst bool
}{
	{"start_first with reverse order off", config.FragmentOrderStartFirst, false, true},
	{"start_first with reverse order on", config.FragmentOrderStartFirst, true, true},
	{"end_first with reverse order on", config.FragmentOrderEndFirst, true, false},
	{"end_first with reverse order off", config.FragmentOrderEndFirst, false, false},
	{"no order with reverse order off", "", false, false},
	{"no order with reverse order on", "", true, true},
}

func udpFragmentOffset(p []byte) int {
	if p[0]>>4 == 4 {
		return int(binary.BigEndian.Uint16(p[6:8])&0x1fff) * 8
	}
	return int(binary.BigEndian.Uint16(p[42:44]) &^ 7)
}

func fragmentOffsetsTo(sent [][]byte, v4 bool) []int {
	var offsets []int
	for _, p := range sent {
		if (p[0]>>4 == 4) == v4 {
			offsets = append(offsets, udpFragmentOffset(p))
		}
	}
	return offsets
}

func checkFragmentOrder(t *testing.T, what string, offsets []int, headFirst bool) {
	t.Helper()
	if len(offsets) != 2 || (offsets[0] == 0) != headFirst || offsets[0]+offsets[1] == 0 {
		t.Errorf("%s: fragment offsets %v in send order, want the offset-0 fragment first: %v", what, offsets, headFirst)
	}
}

func TestQUICFragmentsLeaveInTheOrderOfTheSet(t *testing.T) {
	initial, _ := previewQUICInitial(previewHello(t))
	dst6 := net.ParseIP("2001:db8::10")
	for _, c := range fragmentOrderCases {
		for _, v4 := range []bool{true, false} {
			set := config.NewSetConfig()
			set.UDP.Mode, set.UDP.FakeSeqLength, set.UDP.Seg2Delay, set.UDP.Seg2DelayMax = config.UDPModeFake, 0, 0, 0
			set.Fragmentation.ReverseOrder = c.reverse
			set.UDP.FragmentOrder = c.order
			cfg := config.NewConfig()
			w := newTestWorker(t, &cfg)
			sent := captureInjected(t, w)
			if v4 {
				w.dropAndInjectQUIC(&set, sock.BuildUDPPacketV4(previewSrc, previewDst, 51234, 443, initial), previewDst)
			} else {
				w.dropAndInjectQUICV6(&set, sock.BuildUDPPacketV6(net.ParseIP("2001:db8::20"), dst6, 51234, 443, initial), dst6)
			}
			checkFragmentOrder(t, c.name+map[bool]string{true: ", IPv4", false: ", IPv6"}[v4], fragmentOffsetsTo(sent(), v4), c.headFirst)
		}
	}
}

func TestDNSRedirectSendsTheQueryFragmentsInTheOrderOfTheSet(t *testing.T) {
	t.Cleanup(resetDNSAnswerCache)
	for _, family := range []struct {
		network string
		addr    string
	}{
		{"udp4", "127.0.0.1"},
		{"udp6", "::1"},
	} {
		resolver, err := net.ListenPacket(family.network, net.JoinHostPort(family.addr, "0"))
		if err != nil {
			t.Logf("%s: %v", family.network, err)
			continue
		}
		t.Cleanup(func() { _ = resolver.Close() })
		port := resolver.LocalAddr().(*net.UDPAddr).Port
		for _, c := range fragmentOrderCases {
			resetDNSAnswerCache()
			set := config.NewSetConfig()
			set.DNS.Enabled, set.DNS.FragmentQuery = true, true
			set.Fragmentation.ReverseOrder = c.reverse
			set.DNS.FragmentOrder = c.order
			cfg := config.NewConfig()
			w := newTestWorker(t, &cfg)
			sent := captureInjected(t, w)
			servers := []dns.Server{{Source: family.addr, UDP: net.ParseIP(family.addr), Port: port, Timeout: 50 * time.Millisecond}}
			var wg sync.WaitGroup
			_, _, _ = w.askRedirectServers(context.Background(), context.Background(), &set, servers, dns.BuildQuery("www.example.com", 0x1234, 1), 0, &wg)
			wg.Wait()
			checkFragmentOrder(t, c.name+", "+family.network, fragmentOffsetsTo(sent(), family.network == "udp4"), c.headFirst)
		}
	}
}

func TestDNSFallbackAsksForTheQueryFragmentOrderOfTheSet(t *testing.T) {
	t.Cleanup(resetDNSAnswerCache)
	prev := askOriginalResolver
	t.Cleanup(func() { askOriginalResolver = prev })
	for _, c := range fragmentOrderCases {
		resetDNSAnswerCache()
		set := redirectSet("192.0.2.6", "")
		set.DNS.FragmentQuery = true
		set.Fragmentation.ReverseOrder = c.reverse
		set.DNS.FragmentOrder = c.order
		w := redirectWorker(t, false, set)
		cfg := w.getConfig()
		var asked []dns.ForwardOptions
		askOriginalResolver = func(_ context.Context, query []byte, _ net.IP, opts dns.ForwardOptions) ([]byte, error) {
			asked = append(asked, opts)
			return dns.BuildAnswerFromIPs(query, 60, []net.IP{net.ParseIP("203.0.113.36")}), nil
		}
		query := dns.BuildAQuery("example.com", 7)
		if resp, _ := w.dnsRedirectFallback(cfg, set, redirectServers(cfg, set), "example.com", query, net.ParseIP("192.0.2.9"), 0); resp == nil {
			t.Fatalf("%s: the fallback did not ask the device's resolver", c.name)
		}
		if len(asked) != 1 || !asked[0].Fragment || asked[0].HeadFirst != c.headFirst {
			t.Errorf("%s: the fallback asked with %+v, want a fragmented query with HeadFirst %v", c.name, asked, c.headFirst)
		}
	}
}
