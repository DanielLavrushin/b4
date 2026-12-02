package nfq

import (
	"fmt"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/netif"
	"github.com/florianl/go-nfqueue"
)

const (
	trustInternet = "198.51.100.7"
	trustGuest    = "192.168.2.50"
	trustGuestGW  = "192.168.2.1"
)

func trustRoutes(t *testing.T, prefixes ...string) {
	t.Helper()
	var list []netip.Prefix
	for _, p := range prefixes {
		list = append(list, netip.MustParsePrefix(p))
	}
	prev := netif.MainRoutes
	netif.MainRoutes = func(v6 bool) ([]netip.Prefix, error) {
		var out []netip.Prefix
		for _, p := range list {
			if p.Addr().Is6() == v6 {
				out = append(out, p)
			}
		}
		return out, nil
	}
	netif.Forget()
	t.Cleanup(func() {
		netif.MainRoutes = prev
		netif.Forget()
	})
}

func trustOwners(t *testing.T, owners map[string]string) {
	t.Helper()
	prev := netif.LocalAddrs
	netif.LocalAddrs = func() map[netip.Addr]string {
		out := map[netip.Addr]string{}
		for ip, name := range owners {
			out[netip.MustParseAddr(ip)] = name
		}
		return out
	}
	netif.Forget()
	t.Cleanup(func() {
		netif.LocalAddrs = prev
		netif.Forget()
	})
}

func trustLAN(t *testing.T) {
	t.Helper()
	trustRoutes(t, "0.0.0.0/0", "192.168.1.0/24", "192.168.2.0/24")
}

func trustRig(t *testing.T, trusted ...string) (*copyRig, sentPackets, map[string]uint32) {
	t.Helper()
	idx := scopeIfaces(t)
	trustLAN(t)
	r := newCopyRig(t, func(c *config.Config) { c.System.DNS.TrustedInterfaces = trusted }, copyBlockSet(config.BlockActionReject))
	return r, captureSends(t), idx
}

func (r *copyRig) queryFrom(src string, vc *verdictCtx) (answered bool) {
	r.t.Helper()
	query := dns.BuildQuery("www.ads.example", 0x4d4d, dnsTypeA)
	pkt, ok := r.w.parseIPHeaders(makeV4UDPPacket(query, net.ParseIP(src), net.ParseIP(rigRouter), 40000, 53))
	if !ok {
		r.t.Fatal("the query did not parse")
	}
	q := newFakeModQueue()
	r.nextID++
	vc.id, vc.q = r.nextID, q
	r.w.processDnsPacket(vc, pkt, 40000, 53, pkt.raw[pkt.ihl+UDPHeaderLen:])
	v := q.now(r.t)
	switch {
	case v.verdict == nfqueue.NfDrop:
		return true
	case v.verdict == nfqueue.NfAccept && v.packet == nil:
		return false
	}
	r.t.Fatalf("verdict %d carrying %d bytes, want the query answered or passed on unchanged", v.verdict, len(v.packet))
	return false
}

func expectAnswer(t *testing.T, sent sentPackets, answered bool, want bool, why string) {
	t.Helper()
	if answered != want {
		t.Fatalf("answered = %v, want %v: %s", answered, want, why)
	}
	if !want {
		sent.none(t, 50*time.Millisecond, "b4 answered a query it passed on: "+why)
		return
	}
	if rcode, _ := dns.ResponseRcode(sent.one(t)[28:]); rcode != dns.RcodeNXDomain {
		t.Fatalf("the answer carries rcode %d, want the block set's NXDOMAIN", rcode)
	}
}

func TestADNSQueryFromBeyondTheDefaultRouteGoesOnUnchanged(t *testing.T) {
	r, sent, idx := trustRig(t)
	expectAnswer(t, sent, r.queryFrom(trustInternet, &verdictCtx{inDev: idx["eth9"], hooked: true}), false,
		"a host on the internet that reached the router's WAN port 53 must get the router's own answer, never b4's")
	expectAnswer(t, sent, r.queryFrom(rigDevice, &verdictCtx{inDev: idx["br0"], hooked: true}), true,
		"a client on a connected LAN subnet is served while no interface is selected")
	expectAnswer(t, sent, r.queryFrom(trustInternet, &verdictCtx{inDev: idx["lo"], hooked: true}), true,
		"a query arriving on the loopback device comes from the router itself")
}

func TestTrustedDNSInterfacesReplaceTheRouteRule(t *testing.T) {
	r, sent, idx := trustRig(t, "br0")
	expectAnswer(t, sent, r.queryFrom(trustGuest, &verdictCtx{inDev: idx["br-guest"], hooked: true}), false,
		"a client on an interface left out of the list is not served, even on a connected subnet")
	expectAnswer(t, sent, r.queryFrom(rigDevice, &verdictCtx{inDev: idx["br0"], hooked: true}), true,
		"a client on a listed interface is served")
	expectAnswer(t, sent, r.queryFrom(trustInternet, &verdictCtx{inDev: idx["eth9"], hook: nfHookLocalOut, hooked: true}), true,
		"the router's own queries are always handled")
	expectAnswer(t, sent, r.queryFrom(rigWAN, &verdictCtx{inDev: idx["eth9"], hooked: true}), true,
		"a query from one of the router's own addresses is the router's")
}

func TestATUNEntryQueryWithoutAnIngressFallsBackToTheRouteRule(t *testing.T) {
	r, sent, _ := trustRig(t, "br0")
	expectAnswer(t, sent, r.queryFrom(rigDevice, &verdictCtx{tunEntry: true}), true,
		"the TUN engine names no ingress interface, so a LAN client is served through the route rule")
	expectAnswer(t, sent, r.queryFrom(trustInternet, &verdictCtx{tunEntry: true}), false,
		"without an ingress interface an internet client is still refused by the route rule")
}

func TestARefusedDNSQueryCopyLeavesNoClaim(t *testing.T) {
	injectAfter(t, time.Minute)
	r, sent, idx := trustRig(t)
	refused := copyOf(nfHookForward, trustInternet, rigOutside, 40000, dns.BuildQuery("www.ads.example", 0x0601, dnsTypeA))
	refused.InDev = idx["eth9"]
	r.read(refused)
	if live, answers := r.l.claims.live.Load(), r.l.stats.claimsAnswer.Load(); live != 0 || answers != 0 {
		t.Fatalf("%d live claims and %d answer claims for a copy from a client b4 does not serve, want none: a claim would swallow the real resolver's answer", live, answers)
	}
	sent.none(t, 50*time.Millisecond, "b4 answered a copied query from a client it does not serve")

	served := copyOf(nfHookForward, rigDevice, rigOutside, 40001, dns.BuildQuery("www.ads.example", 0x0602, dnsTypeA))
	served.InDev = idx["br0"]
	r.read(served)
	if r.l.claims.live.Load() == 0 {
		t.Fatal("the copy of a LAN client's query left no claim, so the control case does not reach the answer path")
	}
}

type dnsTCPAddrConn struct {
	net.Conn
	local, remote net.Addr
}

func (c dnsTCPAddrConn) LocalAddr() net.Addr  { return c.local }
func (c dnsTCPAddrConn) RemoteAddr() net.Addr { return c.remote }

func dnsTCPSession(t *testing.T, srv *dnsTCPServer, remote, local string) net.Conn {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	server, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.handle(dnsTCPAddrConn{Conn: server, local: &net.TCPAddr{IP: net.ParseIP(local), Port: 53}, remote: &net.TCPAddr{IP: net.ParseIP(remote), Port: 40000}})
	}()
	t.Cleanup(func() {
		_ = client.Close()
		<-done
	})
	return client
}

func askOverTCP(t *testing.T, conn net.Conn, txid uint16) ([]byte, error) {
	t.Helper()
	if err := writeDNSTCPMessage(conn, buildDNSQuery("blocked.test", txid), time.Second); err != nil {
		return nil, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	resp, err := readDNSTCPMessage(conn)
	if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("the connection stayed open without an answer")
	}
	return resp, err
}

func trustTCPServer(t *testing.T, trusted ...string) *dnsTCPServer {
	t.Helper()
	thisHost(t, rigRouter, rigWAN, trustGuestGW)
	trustLAN(t)
	trustOwners(t, map[string]string{rigRouter: "br0", rigWAN: "eth9", trustGuestGW: "br-guest"})
	srv := newBlockingDNSTCPServer(t)
	cfg := srv.worker.getConfig().Clone()
	cfg.System.DNS.TrustedInterfaces = trusted
	srv.worker.cfg.Store(cfg)
	return srv
}

func TestADNSOverTCPConnectionFromBeyondTheDefaultRouteIsClosed(t *testing.T) {
	srv := trustTCPServer(t)
	if resp, err := askOverTCP(t, dnsTCPSession(t, srv, trustInternet, rigWAN), 0x1234); err == nil {
		t.Fatalf("an internet host that reached the redirect got an answer of %d bytes: the relay would ask the router's resolver for it", len(resp))
	}
	resp, err := askOverTCP(t, dnsTCPSession(t, srv, rigDevice, rigRouter), 0x1234)
	if err != nil {
		t.Fatalf("a LAN client was refused: %v", err)
	}
	assertNXDomain(t, resp, rigDevice)
}

func dnsTCPOriginalPort(t *testing.T, port func(remote string) int) {
	t.Helper()
	prev := dnsTCPOriginalDst
	dnsTCPOriginalDst = func(c net.Conn) (net.IP, int, error) {
		return c.LocalAddr().(*net.TCPAddr).IP, port(c.RemoteAddr().(*net.TCPAddr).IP.String()), nil
	}
	t.Cleanup(func() { dnsTCPOriginalDst = prev })
}

func TestWithATrustedListADirectConnectionToTheListenerIsClosed(t *testing.T) {
	srv := trustTCPServer(t, "br0")
	trustRoutes(t, "0.0.0.0/0", "192.168.1.0/24", "192.168.2.0/24", "203.0.113.0/24")
	dnsTCPOriginalPort(t, func(remote string) int {
		if remote == rigDevice {
			return 53
		}
		return srv.port
	})
	for _, c := range []struct{ remote, local, why string }{
		{trustInternet, rigRouter, "a host on the internet that dialled the listed bridge's address on the listener's port"},
		{trustGuest, rigRouter, "a client of an unlisted interface that dialled the listed bridge's address"},
		{"203.0.113.254", rigWAN, "a neighbour on the WAN subnet that dialled the router's WAN address"},
	} {
		if resp, err := askOverTCP(t, dnsTCPSession(t, srv, c.remote, c.local), 0x1234); err == nil {
			t.Fatalf("%s got an answer of %d bytes: only a connection b4 redirected can name its interface", c.why, len(resp))
		}
	}
	for _, remote := range []string{rigDevice, rigWAN} {
		resp, err := askOverTCP(t, dnsTCPSession(t, srv, remote, rigRouter), 0x1234)
		if err != nil {
			t.Fatalf("%s was refused: %v", remote, err)
		}
		assertNXDomain(t, resp, remote)
	}
}

func TestTheRoutersOwnRedirectedDNSOverTCPQueryIsServedFromAnyAddress(t *testing.T) {
	for _, trusted := range [][]string{nil, {"br0"}} {
		t.Run(fmt.Sprintf("trusted %q", trusted), func(t *testing.T) {
			srv := trustTCPServer(t, trusted...)
			dnsTCPOriginalPort(t, func(string) int { return 53 })
			resp, err := askOverTCP(t, dnsTCPSession(t, srv, "10.99.0.9", "127.0.0.1"), 0x1234)
			if err != nil {
				t.Fatalf("the router's own query from an address it has not cached yet was refused: %v", err)
			}
			assertNXDomain(t, resp, "10.99.0.9")
		})
	}
	t.Run("direct", func(t *testing.T) {
		srv := trustTCPServer(t, "br0")
		dnsTCPOriginalPort(t, func(string) int { return srv.port })
		if resp, err := askOverTCP(t, dnsTCPSession(t, srv, "10.99.0.9", "127.0.0.1"), 0x1234); err == nil {
			t.Fatalf("a direct connection to the loopback listener got an answer of %d bytes, want only redirected ones treated as the router's", len(resp))
		}
	})
}

func TestADNSOverTCPSessionIsClosedAtItsNextQueryOnceItsInterfaceLeavesTheList(t *testing.T) {
	srv := trustTCPServer(t, "br0", "br-guest")
	dnsTCPOriginalPort(t, func(string) int { return 53 })
	conn := dnsTCPSession(t, srv, trustGuest, trustGuestGW)
	resp, err := askOverTCP(t, conn, 0x1234)
	if err != nil {
		t.Fatalf("a client on a listed interface was refused: %v", err)
	}
	assertNXDomain(t, resp, trustGuest)

	next := srv.worker.getConfig().Clone()
	next.System.DNS.TrustedInterfaces = []string{"br0"}
	srv.worker.cfg.Store(next)
	if resp, err := askOverTCP(t, conn, 0x1235); err == nil {
		t.Fatalf("the open session of an interface taken off the list got an answer of %d bytes", len(resp))
	}
}

func TestDNSOverTCPIngressComesFromTheLocalAddress(t *testing.T) {
	trustOwners(t, map[string]string{trustGuestGW: "br-guest"})
	for _, c := range []struct {
		local      *net.TCPAddr
		redirected bool
		want       string
	}{
		{&net.TCPAddr{IP: net.ParseIP("fe80::1"), Zone: "br0"}, true, "br0"},
		{&net.TCPAddr{IP: net.ParseIP(trustGuestGW)}, true, "br-guest"},
		{&net.TCPAddr{IP: net.ParseIP("192.0.2.9")}, true, ""},
		{&net.TCPAddr{IP: net.ParseIP("127.0.0.1")}, true, loopbackIface},
		{&net.TCPAddr{IP: net.ParseIP("::1")}, true, loopbackIface},
		{&net.TCPAddr{IP: net.ParseIP("127.0.0.1")}, false, ""},
	} {
		if got := dnsTCPIngress(dnsTCPAddrConn{local: c.local}, c.redirected); got != c.want {
			t.Errorf("ingress for local address %s, redirected %v = %q, want %q", c.local, c.redirected, got, c.want)
		}
	}
}

func trustAnswerRig(t *testing.T, trusted ...string) (*Worker, sentPackets, map[string]uint32) {
	t.Helper()
	idx := scopeIfaces(t)
	trustRoutes(t, "0.0.0.0/0", "192.168.1.0/24", "192.168.2.0/24")
	thisHost(t, rigWAN, rigRouter, trustGuestGW)
	routeByClient(t, map[string]uint32{trustGuest: idx["br-guest"], rigDevice: idx["br0"]})
	sent := captureSends(t)

	primary := config.NewSetConfig()
	primary.Id, primary.Name, primary.Enabled = "primary", "primary", true
	primary.Targets.DomainsToMatch = []string{"youtube.com"}
	primary.Escalate.To = "backup"
	backup := config.NewSetConfig()
	backup.Id, backup.Name, backup.Enabled = "backup", "backup", true
	backup.Targets.DomainsToMatch = []string{"youtube.com"}
	backup.DNS.Pins = map[string][]string{"youtube.com": {"142.250.74.14"}}

	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{&primary, &backup}
	cfg.System.DNS.TrustedInterfaces = trusted
	return newTestWorker(t, &cfg), sent, idx
}

func failedAnswerVerdicts(t *testing.T, w *Worker, in uint32, client, resolver string) []int {
	t.Helper()
	pre, out := uint8(nfHookPreRouting), uint8(nfHookLocalOut)
	var verdicts []int
	for _, txid := range []uint16{0x5151, 0x5152} {
		query := dns.BuildQuery("youtube.com", txid, dnsTypeA)
		queuedFrom(t, w, makeV4UDPPacket(query, net.ParseIP(client).To4(), net.ParseIP(resolver).To4(), 40000, 53), in, &pre, nil)
		answer := dns.BuildServfailResponse(query)
		verdicts = append(verdicts, queuedFrom(t, w, makeV4UDPPacket(answer, net.ParseIP(resolver).To4(), net.ParseIP(client).To4(), 53, 40000), 0, &out, nil))
	}
	return verdicts
}

func expectAnswersUntouched(t *testing.T, w *Worker, sent sentPackets, verdicts []int, why string) {
	t.Helper()
	for i, v := range verdicts {
		if v != nfqueue.NfAccept {
			t.Fatalf("failed answer %d got verdict %d, want it passed on unchanged: %s", i+1, v, why)
		}
	}
	sent.none(t, 100*time.Millisecond, "b4 replaced the resolver's answer: "+why)
	if id, _, ok := w.destState.GetEscalation("youtube.com"); ok {
		t.Fatalf("youtube.com was escalated to %q for every client: %s", id, why)
	}
}

func expectAnswerEscalated(t *testing.T, w *Worker, sent sentPackets, verdicts []int) {
	t.Helper()
	if verdicts[1] != nfqueue.NfDrop {
		t.Fatalf("the second failed answer to a served client got verdict %d, want it replaced by the escalation set's answer", verdicts[1])
	}
	if ips := dns.ParseResponseIPs(sent.one(t)[28:]); len(ips) != 1 || ips[0].String() != "142.250.74.14" {
		t.Fatalf("the served client got %v, want the escalation set's pinned address", ips)
	}
	if id, _, ok := w.destState.GetEscalation("youtube.com"); !ok || id != "backup" {
		t.Fatalf("escalation = %q %v, want backup", id, ok)
	}
}

func TestAFailedDNSAnswerToAClientBeyondTheDefaultRouteGoesOnUnchanged(t *testing.T) {
	w, sent, idx := trustAnswerRig(t)
	expectAnswersUntouched(t, w, sent, failedAnswerVerdicts(t, w, idx["eth9"], trustInternet, rigWAN),
		"a host on the internet must get the router's own answer, and must not switch a set for the LAN")

	w, sent, idx = trustAnswerRig(t)
	expectAnswerEscalated(t, w, sent, failedAnswerVerdicts(t, w, idx["br0"], rigDevice, rigRouter))
}

func masqueradedAnswerVerdicts(t *testing.T, w *Worker, in, wan uint32, client string) []int {
	t.Helper()
	pre := uint8(nfHookPreRouting)
	var verdicts []int
	for _, txid := range []uint16{0x5151, 0x5152} {
		query := dns.BuildQuery("youtube.com", txid, dnsTypeA)
		queuedFrom(t, w, makeV4UDPPacket(query, net.ParseIP(client).To4(), net.ParseIP(rigOutside).To4(), 40000, 53), in, &pre, nil)
		answer := dns.BuildServfailResponse(query)
		verdicts = append(verdicts, queuedFrom(t, w, makeV4UDPPacket(answer, net.ParseIP(rigOutside).To4(), net.ParseIP(rigWAN).To4(), 53, 40000), wan, &pre, nil))
	}
	return verdicts
}

func TestWithATrustedListAMasqueradedAnswerToAnUnlistedInterfaceGoesOnUnchanged(t *testing.T) {
	clearDNSPinNotes(t)
	w, sent, idx := trustAnswerRig(t, "br0")
	expectAnswersUntouched(t, w, sent, masqueradedAnswerVerdicts(t, w, idx["br-guest"], idx["eth9"], trustGuest),
		"the answer to an unlisted interface's query comes back addressed to the router's WAN address before the NAT is undone, and must not be taken for the router's own")
	w, sent, idx = trustAnswerRig(t, "br0")
	expectAnswerEscalated(t, w, sent, masqueradedAnswerVerdicts(t, w, idx["br0"], idx["eth9"], rigDevice))
}

func TestWithATrustedListAFailedDNSAnswerToAnUnlistedInterfaceGoesOnUnchanged(t *testing.T) {
	w, sent, idx := trustAnswerRig(t, "br0")
	expectAnswersUntouched(t, w, sent, failedAnswerVerdicts(t, w, idx["br-guest"], trustGuest, trustGuestGW),
		"a client the router reaches through an interface left out of the list is not served")
	expectAnswerEscalated(t, w, sent, failedAnswerVerdicts(t, w, idx["br0"], rigDevice, rigRouter))
}
