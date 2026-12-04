package nfq

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/ctnl"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/engine"
)

type fakeFinder struct {
	mu      sync.Mutex
	entries map[ctnl.Tuple]ctnl.Entry
	err     error
	asked   []ctnl.Tuple
	closed  bool
}

func (f *fakeFinder) Find(t ctnl.Tuple, dir ctnl.Direction) (ctnl.Entry, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, t)
	if dir != ctnl.Reply {
		return ctnl.Entry{}, false, errors.New("the lookup must go by the reply tuple")
	}
	if f.err != nil {
		return ctnl.Entry{}, false, f.err
	}
	e, ok := f.entries[t]
	return e, ok, nil
}

func (f *fakeFinder) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
}

func (f *fakeFinder) lookups() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.asked)
}

func ctTuple(t *testing.T, proto uint8, src, dst string) ctnl.Tuple {
	t.Helper()
	tuple, err := ctnl.NewTuple(proto, netip.MustParseAddrPort(src), netip.MustParseAddrPort(dst))
	if err != nil {
		t.Fatal(err)
	}
	return tuple
}

func ctEntry(t *testing.T, proto uint8, origSrc, origDst, replySrc, replyDst string) ctnl.Entry {
	t.Helper()
	return ctnl.Entry{Original: ctTuple(t, proto, origSrc, origDst), Reply: ctTuple(t, proto, replySrc, replyDst)}
}

func newNetlinkResolver(entries ...ctnl.Entry) (*tunSrcResolver, *fakeFinder) {
	f := &fakeFinder{entries: map[ctnl.Tuple]ctnl.Entry{}}
	for _, e := range entries {
		f.entries[e.Reply] = e
	}
	r := newTunSrcResolver(tunTestWAN)
	r.path = ""
	r.finder = f
	return r, f
}

func newSourcelessResolver() *tunSrcResolver {
	r := newTunSrcResolver(tunTestWAN)
	r.path = ""
	return r
}

func forbidConntrackFile(t *testing.T) {
	t.Helper()
	prev := openConntrack
	openConntrack = func(path string) (io.ReadCloser, error) {
		t.Errorf("%s was opened, although the resolver has no file to read", path)
		return nil, errors.New("forbidden")
	}
	t.Cleanup(func() { openConntrack = prev })
}

func TestTunSrcNetlinkAttribution(t *testing.T) {
	wan := func(port int) string { return fmt.Sprintf("%s:%d", tunTestWAN, port) }
	cases := map[string]struct {
		entry  ctnl.Entry
		ip     string
		port   uint16
		origin tunSrcOrigin
	}{
		"a device whose port SNAT kept": {
			entry: ctEntry(t, 6, "192.168.1.50:44092", "1.2.3.4:443", "1.2.3.4:443", wan(44092)),
			ip:    "192.168.1.50", port: 44092, origin: tunSrcLAN,
		},
		"a device whose port SNAT remapped": {
			entry: ctEntry(t, 6, "192.168.1.50:49874", "1.2.3.4:443", "1.2.3.4:443", wan(44092)),
			ip:    "192.168.1.50", port: 49874, origin: tunSrcLAN,
		},
		"the router's own connection": {
			entry:  ctEntry(t, 6, wan(44092), "1.2.3.4:443", "1.2.3.4:443", wan(44092)),
			port:   44092,
			origin: tunSrcRouter,
		},
		"a connection the server opened, matched by its original tuple": {
			entry:  ctEntry(t, 6, "1.2.3.4:443", wan(44092), "192.168.1.9:44092", "1.2.3.4:443"),
			origin: tunSrcUnknown,
		},
		"a connection DNAT sent elsewhere": {
			entry:  ctEntry(t, 6, "192.168.1.50:49874", "9.9.9.9:443", "1.2.3.4:443", wan(44092)),
			origin: tunSrcUnknown,
		},
		"no entry": {origin: tunSrcUnknown},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			thisHost(t)
			forbidConntrackFile(t)
			r, f := newNetlinkResolver()
			if c.entry.Reply != (ctnl.Tuple{}) {
				f.entries[ctTuple(t, 6, "1.2.3.4:443", wan(44092))] = c.entry
			}

			ip, port, origin := r.attributePacket(tunSrcPacket{}, 6, net.ParseIP(tunTestWAN), 44092, net.ParseIP("1.2.3.4"), 443)
			got := fmt.Sprintf("%v %d %d", ip, port, origin)
			want := fmt.Sprintf("%v %d %d", net.ParseIP(c.ip), c.port, c.origin)
			if c.ip == "" {
				want = fmt.Sprintf("<nil> %d %d", c.port, c.origin)
			}
			if got != want {
				t.Fatalf("got address, port and origin %q, want %q", got, want)
			}
			if f.lookups() != 1 {
				t.Fatalf("want one netlink lookup by the reply tuple, got %d", f.lookups())
			}
		})
	}
}

func TestTunSrcNetlinkFailureLeavesTheSourceUnknown(t *testing.T) {
	thisHost(t)
	forbidConntrackFile(t)
	r, f := newNetlinkResolver(ctEntry(t, 17, "192.168.1.50:5353", "8.8.8.8:53", "8.8.8.8:53", tunTestWAN+":5353"))
	f.err = errors.New("i/o timeout")

	if ip, _, origin := r.attributePacket(tunSrcPacket{}, 17, net.ParseIP(tunTestWAN), 5353, net.ParseIP("8.8.8.8"), 53); ip != nil || origin != tunSrcUnknown {
		t.Fatalf("a failed lookup names no device, got %v origin %d", ip, origin)
	}
	if r.addressable(17, net.ParseIP(tunTestWAN), 5353, net.ParseIP("8.8.8.8"), 53) {
		t.Fatal("a flow whose lookup failed must not count as addressable")
	}
}

func TestTunSrcWithoutConntrackKeepsTheRoutersOwnFlows(t *testing.T) {
	thisHost(t)
	forbidConntrackFile(t)
	r := newSourcelessResolver()
	r.own = localSockets{
		udp: writeProcTable(t, "udp", procSocketLine(t, "0.0.0.0", 45002, "0.0.0.0", 0, "07")),
		tcp: writeProcTable(t, "tcp", procSocketLine(t, tunTestWAN, 44092, "1.2.3.4", 443, "01")),
		ttl: 64,
	}

	if _, _, origin := r.attributePacket(tunSrcPacket{ttl: 64}, 6, net.ParseIP(tunTestWAN), 44092, net.ParseIP("1.2.3.4"), 443); origin != tunSrcRouter {
		t.Fatalf("a connection of the router's own socket at the host TTL is the router's, got origin %d", origin)
	}
	if _, _, origin := r.attributePacket(tunSrcPacket{ttl: 63}, 6, net.ParseIP(tunTestWAN), 44093, net.ParseIP("1.2.3.4"), 443); origin != tunSrcUnknown {
		t.Fatalf("a forwarded connection reads no socket table and stays unknown, got origin %d", origin)
	}

	if _, _, origin := r.attributePacket(tunSrcPacket{ttl: 64}, 17, net.ParseIP(tunTestWAN), 45002, net.ParseIP("8.8.8.8"), 53); origin != tunSrcRouter {
		t.Fatalf("a DNS query from the router's own socket is the router's, got origin %d", origin)
	}
	if !r.addressable(17, net.ParseIP(tunTestWAN), 45002, net.ParseIP("8.8.8.8"), 53) {
		t.Fatal("the router's own query must stay addressable")
	}
	if _, _, origin := r.attributePacket(tunSrcPacket{ttl: 65}, 17, net.ParseIP(tunTestWAN), 45002, net.ParseIP("9.9.9.9"), 53); origin != tunSrcRouter {
		t.Fatalf("a DNS query from the router's own unconnected socket is the router's whatever its TTL, got origin %d", origin)
	}
	if _, _, origin := r.attributePacket(tunSrcPacket{ttl: 63}, 17, net.ParseIP(tunTestWAN), 45003, net.ParseIP("8.8.8.8"), 53); origin != tunSrcUnknown {
		t.Fatalf("a forwarded query is unknown without a conntrack source, got origin %d", origin)
	}
}

func TestTunSrcUnknownIsCachedForTheFlowOnlyWithoutAConntrackSource(t *testing.T) {
	thisHost(t)
	forbidConntrackFile(t)
	netlink, _ := newNetlinkResolver()
	cases := map[string]struct {
		r    *tunSrcResolver
		long bool
	}{
		"no conntrack source": {r: newSourcelessResolver(), long: true},
		"conntrack netlink":   {r: netlink},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, origin := c.r.attributePacket(tunSrcPacket{}, 6, net.ParseIP(tunTestWAN), 44092, net.ParseIP("1.2.3.4"), 443); origin != tunSrcUnknown {
				t.Fatalf("got origin %d, want unknown", origin)
			}
			e := c.r.cache[cacheKey(6, tunTestWAN, 44092, 443, "1.2.3.4")]
			if long := time.Until(e.expires) > tunSrcNegativeTTL; long != c.long {
				t.Fatalf("unknown kept until %v: with no source nothing can name the device later, so it is kept for the flow; with a source it is asked again soon", time.Until(e.expires))
			}
		})
	}
}

func TestATunRouterDNSQueryWithoutConntrackIsAnswered(t *testing.T) {
	thisHost(t)
	forbidConntrackFile(t)
	set := newTunDNSSet()
	set.DNS.Pins = map[string][]string{"i.ytimg.com": {"1.2.3.4"}}
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{&set}
	t.Cleanup(stopDNSRouteCleanup)
	w := newTestWorker(t, &cfg)
	r := newSourcelessResolver()
	r.own = localSockets{udp: writeProcTable(t, "udp", procSocketLine(t, "0.0.0.0", tunDNSWirePort, "0.0.0.0", 0, "07")), ttl: 65}
	w.srcResolver = r
	sent := captureSends(t)

	w.ProcessPacket(tunDNSQuery(0x6161))
	w.wg.Wait()

	answer := sent.one(t)
	if to := net.IP(answer[16:20]).String(); to != tunTestWAN {
		t.Fatalf("the pinned answer for the router's own query goes to the router, got it sent to %s", to)
	}
}

func TestPickConntrackSource(t *testing.T) {
	cases := map[string]struct {
		file, netlink   bool
		path, finder    bool
		probed, failure bool
	}{
		"the proc file is readable":                   {file: true, netlink: true, path: true},
		"only conntrack netlink":                      {netlink: true, finder: true, probed: true, failure: true},
		"neither the proc file nor conntrack netlink": {probed: true, failure: true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			prevOpen, prevAvail, prevNew := openConntrack, conntrackNetlinkAvailable, newConntrackFinder
			t.Cleanup(func() { openConntrack, conntrackNetlinkAvailable, newConntrackFinder = prevOpen, prevAvail, prevNew })
			openConntrack = func(string) (io.ReadCloser, error) {
				if !c.file {
					return nil, errors.New("no such file or directory")
				}
				return io.NopCloser(nil), nil
			}
			probed := false
			conntrackNetlinkAvailable = func() bool { probed = true; return c.netlink }
			sockets := 0
			newConntrackFinder = func(n int) conntrackFinder { sockets = n; return &fakeFinder{} }

			r := newTunSrcResolver(tunTestWAN)
			err := r.pickConntrackSource(4)

			if (r.path != "") != c.path || (r.finder != nil) != c.finder || probed != c.probed || (err != nil) != c.failure {
				t.Fatalf("path %q finder %v probed %v err %v", r.path, r.finder != nil, probed, err)
			}
			if c.finder && sockets != 4 {
				t.Fatalf("want a socket for each of the 4 workers, got %d", sockets)
			}
		})
	}
}

func TestEnableTUNSourceResolverWithoutConntrackStillGivesWorkersAResolver(t *testing.T) {
	prevOpen, prevAvail := openConntrack, conntrackNetlinkAvailable
	t.Cleanup(func() { openConntrack, conntrackNetlinkAvailable = prevOpen, prevAvail })
	openConntrack = func(string) (io.ReadCloser, error) { return nil, errors.New("no such file or directory") }
	conntrackNetlinkAvailable = func() bool { return false }

	cfg := config.NewConfig()
	p := &Pool{Workers: []*Worker{{}, {}}}
	for _, w := range p.Workers {
		w.cfg.Store(&cfg)
	}
	p.EnableTUNSourceResolver(tunTestWAN)

	for i, w := range p.Workers {
		if w.srcResolver == nil {
			t.Fatalf("worker %d has no source resolver, so it cannot tell an unknown device from the router", i)
		}
	}
}

func TestATunPoolWithoutAConntrackSourceKeepsWarningAboutSourceLimitedSets(t *testing.T) {
	for name, netlink := range map[string]bool{"no source": false, "netlink": true} {
		t.Run(name, func(t *testing.T) {
			logs := captureLog(t)
			prevOpen, prevAvail, prevNew := openConntrack, conntrackNetlinkAvailable, newConntrackFinder
			t.Cleanup(func() { openConntrack, conntrackNetlinkAvailable, newConntrackFinder = prevOpen, prevAvail, prevNew })
			openConntrack = func(string) (io.ReadCloser, error) { return nil, errors.New("no such file or directory") }
			conntrackNetlinkAvailable = func() bool { return netlink }
			newConntrackFinder = func(int) conntrackFinder { return &fakeFinder{} }

			subnet := config.NewSetConfig()
			subnet.Id, subnet.Name, subnet.Enabled = "subnet", "Subnet", true
			subnet.Targets.SourceIPs = []string{"192.0.2.0/24"}
			cfg := config.NewConfig()
			cfg.Queue.Mode = "tun"
			cfg.Sets = []*config.SetConfig{&subnet}
			w := &Worker{}
			w.cfg.Store(&cfg)
			w.matcher.Store(buildMatcher(&cfg))
			p := &Pool{Workers: []*Worker{w}, state: &runtimeState{}}

			p.EnableTUNSourceResolver(tunTestWAN)
			p.EnableTUNSourceResolver(tunTestWAN)
			changed := cfg.Clone()
			changed.Sets[0].Name = "Renamed"
			p.UpdateConfig(changed)

			got := logs.String()
			warned := strings.Count(got, "without source attribution")
			if netlink && (warned != 0 || p.tunSrcMissing.Load()) {
				t.Fatalf("with netlink attribution nothing is missing, got flag %v and %d warnings:\n%s", p.tunSrcMissing.Load(), warned, got)
			}
			if !netlink && (warned != 2 || !p.tunSrcMissing.Load() || !strings.Contains(got, "Renamed")) {
				t.Fatalf("without a source the flag must survive a second call and warn again on a settings change, got flag %v and %d warnings:\n%s", p.tunSrcMissing.Load(), warned, got)
			}
		})
	}
}

func TestPoolStopClosesTheNetlinkSockets(t *testing.T) {
	r, f := newNetlinkResolver()
	p := &Pool{stopCleanup: make(chan struct{}), tunSrc: r}
	p.Stop()
	if !f.closed {
		t.Fatal("the netlink sockets must be closed when the pool stops")
	}
}

func intoTunOverNetlink(t *testing.T, w *Worker, devicePort uint16) {
	t.Helper()
	w.getConfig().Queue.Mode = "tun"
	r, _ := newNetlinkResolver(ctEntry(t, 6, fmt.Sprintf("%s:%d", tunDevice, devicePort), "1.2.3.4:443", "1.2.3.4:443", fmt.Sprintf("%s:%d", tunTestWAN, tunWirePort)))
	w.srcResolver = r
}

func intoTunWithoutConntrack(t *testing.T, w *Worker, _ uint16) {
	t.Helper()
	w.getConfig().Queue.Mode = "tun"
	w.srcResolver = newSourcelessResolver()
}

func TestATunResetOverNetlinkGoesToTheDevicesOwnPort(t *testing.T) {
	for site, send := range tunResetSites(intoTunOverNetlink) {
		for snat, devicePort := range tunSNATPorts {
			t.Run(site+"/"+snat, func(t *testing.T) {
				thisHost(t)
				forbidConntrackFile(t)
				want := []string{fmt.Sprintf("%s:%d", tunDevice, devicePort)}
				if got := serverResets(send(t, devicePort)); !slices.Equal(got, want) {
					t.Fatalf("the reset must reach the device's own socket, got resets to %v, want %v", got, want)
				}
			})
		}
	}
}

func TestATunResetForAnUnknownDeviceIsNotSent(t *testing.T) {
	for site, send := range tunResetSites(intoTunWithoutConntrack) {
		t.Run(site, func(t *testing.T) {
			thisHost(t)
			forbidConntrackFile(t)
			if got := serverResets(send(t, tunWirePort)); len(got) != 0 {
				t.Fatalf("without a device to address, no reset may go out, it reaches only the router; got resets to %v", got)
			}
		})
	}
}

func TestATunRejectOverNetlinkQuotesTheDevice(t *testing.T) {
	for name, c := range tunRejectCases() {
		for snat, devicePort := range map[string]int{"port kept by SNAT": 44100, "port remapped by SNAT": 49874} {
			t.Run(name+"/"+snat, func(t *testing.T) {
				thisHost(t)
				forbidConntrackFile(t)
				got := tunRejectSent(t, c, func(w *Worker) {
					w.srcResolver, _ = newNetlinkResolver(ctEntry(t, 17, fmt.Sprintf("192.168.1.50:%d", devicePort), "1.2.3.4:443", "1.2.3.4:443", tunTestWAN+":44100"))
				})
				if to := portUnreachablesTo(got); !slices.Equal(to, []string{"192.168.1.50"}) {
					t.Fatalf("the reject goes to the device behind the router, got port unreachables to %v", to)
				}
				if from, want := quotedSources(got), fmt.Sprintf("192.168.1.50:%d", devicePort); !slices.Equal(from, []string{want}) {
					t.Fatalf("the reject must quote the device's own port, got a quote from %v, want %s", from, want)
				}
			})
		}
	}
}

func TestATunRejectForAnUnknownDeviceIsNotSent(t *testing.T) {
	for name, c := range tunRejectCases() {
		t.Run(name, func(t *testing.T) {
			thisHost(t)
			forbidConntrackFile(t)
			got := tunRejectSent(t, c, func(w *Worker) { w.srcResolver = newSourcelessResolver() })
			if to := portUnreachablesTo(got); len(to) != 0 {
				t.Fatalf("without a device to address, no port unreachable may go out, it reaches only the router; got them to %v", to)
			}
		})
	}
}

func TestATunDNSQueryOfAnUnknownDevice(t *testing.T) {
	cases := map[string]struct {
		set     func() config.SetConfig
		verdict engine.PacketVerdict
	}{
		"a block set that rejects": {
			set: func() config.SetConfig {
				set := newTunDNSSet()
				set.Routing.Enabled = true
				set.Routing.Mode = config.RoutingModeBlock
				set.Routing.BlockAction = config.BlockActionReject
				return set
			},
			verdict: engine.VerdictDrop,
		},
		"a set that fails closed": {
			set: func() config.SetConfig {
				set := newTunDNSSet()
				set.DNS.Enabled = true
				set.DNS.TargetDNS = "127.0.0.1"
				set.DNS.Strict = true
				return set
			},
			verdict: engine.VerdictDrop,
		},
		"a set with a resolver": {
			set: func() config.SetConfig {
				set := newTunDNSSet()
				set.DNS.Enabled = true
				set.DNS.TargetDNS = "127.0.0.1"
				return set
			},
			verdict: engine.VerdictAccept,
		},
		"a block set that drops": {
			set: func() config.SetConfig {
				set := newTunDNSSet()
				set.Routing.Enabled = true
				set.Routing.Mode = config.RoutingModeBlock
				set.Routing.BlockAction = config.BlockActionDrop
				return set
			},
			verdict: engine.VerdictDrop,
		},
		"a set that fails closed with its redirect off": {
			set: func() config.SetConfig {
				set := newTunDNSSet()
				set.DNS.TargetDNS = "127.0.0.1"
				set.DNS.Strict = true
				return set
			},
			verdict: engine.VerdictAccept,
		},
		"a set that fails closed with a target that does not parse": {
			set: func() config.SetConfig {
				set := newTunDNSSet()
				set.DNS.Enabled = true
				set.DNS.TargetDNS = "not an address"
				set.DNS.Strict = true
				return set
			},
			verdict: engine.VerdictAccept,
		},
		"a set that fails closed with pinned answers only": {
			set: func() config.SetConfig {
				set := newTunDNSSet()
				set.DNS.Pins = map[string][]string{"i.ytimg.com": {"1.2.3.4"}}
				set.DNS.Strict = true
				return set
			},
			verdict: engine.VerdictAccept,
		},
		"a set with pinned answers": {
			set: func() config.SetConfig {
				set := newTunDNSSet()
				set.DNS.Pins = map[string][]string{"i.ytimg.com": {"1.2.3.4"}}
				return set
			},
			verdict: engine.VerdictAccept,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			thisHost(t)
			forbidConntrackFile(t)
			set := c.set()
			cfg := config.NewConfig()
			cfg.Sets = []*config.SetConfig{&set}
			cfg.System.DNS.QueryTimeoutSec = 1
			t.Cleanup(stopDNSRouteCleanup)
			w := newTestWorker(t, &cfg)
			w.srcResolver = newSourcelessResolver()
			sent := captureSends(t)

			if v := w.ProcessPacket(tunDNSQuery(0x5151)); v != c.verdict {
				t.Fatalf("got verdict %v, want %v", v, c.verdict)
			}
			w.wg.Wait()
			sent.none(t, 50*time.Millisecond, "b4 answered a device it cannot address, and the answer reaches only the router")
		})
	}
}

func TestATunDNSQueryBehindTheUsersOwnMasqueradeIntoTheTUNDevice(t *testing.T) {
	const tunAddr = "10.255.0.1"
	pins := func() config.SetConfig {
		set := newTunDNSSet()
		set.DNS.Pins = map[string][]string{"i.ytimg.com": {"1.2.3.4"}}
		return set
	}
	for name, c := range map[string]struct {
		known bool
		to    string
	}{
		"a device conntrack names": {known: true, to: tunDevice},
		"a device b4 cannot name":  {},
	} {
		t.Run(name, func(t *testing.T) {
			thisHost(t, tunAddr)
			forbidConntrackFile(t)
			set := pins()
			cfg := config.NewConfig()
			cfg.Sets = []*config.SetConfig{&set}
			t.Cleanup(stopDNSRouteCleanup)
			w := newTestWorker(t, &cfg)
			w.srcResolver = newSourcelessResolver()
			if c.known {
				w.srcResolver, _ = newNetlinkResolver(ctEntry(t, 17, tunDevice+":40100", "8.8.8.8:53", "8.8.8.8:53", tunAddr+":45001"))
			}
			sent := captureSends(t)

			w.ProcessPacket(makeV4UDPPacket(dns.BuildQuery("i.ytimg.com", 0x8181, 1), net.ParseIP(tunAddr), net.ParseIP("8.8.8.8"), 45001, 53))
			w.wg.Wait()

			if !c.known {
				sent.none(t, 50*time.Millisecond, "b4 answered a device it cannot name, and the answer reaches only the TUN device's own address")
				return
			}
			if to := net.IP(sent.one(t)[16:20]).String(); to != c.to {
				t.Fatalf("the pinned answer went to %s, want the device %s", to, c.to)
			}
		})
	}
}

func TestATunQueryOfAnUnknownDeviceForAStrictSetsDoHHostPassesOn(t *testing.T) {
	thisHost(t)
	forbidConntrackFile(t)
	prevServers, prevNetworks := systemNameservers, ownNetworks
	t.Cleanup(func() { systemNameservers, ownNetworks = prevServers, prevNetworks })
	systemNameservers = func() []string { return []string{"127.0.0.53"} }
	ownNetworks = func() ([]net.Addr, error) {
		return []net.Addr{
			&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)},
			&net.IPNet{IP: net.ParseIP(tunTestWAN), Mask: net.CIDRMask(24, 32)},
		}, nil
	}
	set := strictSet(listed(dohByName("all", "", "dns.example"), "https://dns.example/dns-query", "1.1.1.1"))
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{set}
	cfg.System.DNS.QueryTimeoutSec = 1
	t.Cleanup(stopDNSRouteCleanup)
	w := newTestWorker(t, &cfg)
	w.srcResolver = newSourcelessResolver()

	query := makeV4UDPPacket(dns.BuildQuery("dns.example", 0x7171, 1), net.ParseIP(tunTestWAN), net.ParseIP("8.8.8.8"), tunDNSWirePort, 53)
	if v := w.ProcessPacket(query); v != engine.VerdictAccept {
		t.Fatalf("got verdict %v: a strict set lets its own DoH host leave in plain DNS, so the query of a device b4 cannot answer passes on", v)
	}
}

func TestAWatchedHelloOfAnUnknownDeviceGetsNoReset(t *testing.T) {
	resets := map[string]func(w *Worker, h helloWatch){
		"a silent server":     (*Worker).resetSilentHello,
		"a collected address": (*Worker).resetCollectedClient,
	}
	for name, reset := range resets {
		for _, unattributed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/unattributed=%v", name, unattributed), func(t *testing.T) {
				set := silenceSet()
				w := newInjectingWorker(t, &set)
				sent := captureInjected(t, w)
				raw := makeV4TCPPacketFlags(nil, 1000, 0x18)
				reset(w, helloWatch{
					ver: IPv4, ihl: 20, hdr: raw[:40],
					client: net.ParseIP(tunDevice), cport: tunWirePort, ownPort: 49874,
					dst: net.ParseIP("1.2.3.4"), port: 443,
					unattributed: unattributed,
				})
				got := serverResets(sent())
				if unattributed && len(got) != 0 {
					t.Fatalf("a watch of an unknown device must send no reset, it reaches only the router; got resets to %v", got)
				}
				if want := []string{fmt.Sprintf("%s:%d", tunDevice, 49874)}; !unattributed && !slices.Equal(got, want) {
					t.Fatalf("got resets to %v, want %v", got, want)
				}
			})
		}
	}
}
