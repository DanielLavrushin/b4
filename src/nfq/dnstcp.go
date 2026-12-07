package nfq

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/socks5"
	"golang.org/x/sys/unix"
)

const (
	dnsTCPMaxMessage    = 65535
	dnsTCPMinQueryLen   = 12
	dnsTCPRelayParallel = 16
)

var errDNSTCPOtherAnswer = errors.New("answer to another query")

type dnsTCPServer struct {
	port     int
	worker   *Worker
	ctx      context.Context
	cancel   context.CancelFunc
	lnV4     net.Listener
	lnV6     net.Listener
	wantV4   bool
	wantV6   bool
	wgAccept sync.WaitGroup
	wg       sync.WaitGroup
}

func newDNSTCPServer(w *Worker, port int) *dnsTCPServer {
	ctx, cancel := context.WithCancel(context.Background())
	return &dnsTCPServer{port: port, worker: w, ctx: ctx, cancel: cancel}
}

func (s *dnsTCPServer) Start() error {
	if s.port < 1 || s.port > 65535 {
		return fmt.Errorf("invalid dns tcp port: %d", s.port)
	}
	cfg := s.worker.getConfig()
	if !cfg.Queue.IPv4Enabled && !cfg.Queue.IPv6Enabled {
		s.cancel()
		return errors.New("dns tcp listen: both IPv4 and IPv6 are disabled")
	}

	lc := net.ListenConfig{}
	var err4, err6 error
	s.wantV4, s.wantV6 = cfg.QueuesIPFamily(false), cfg.QueuesIPFamily(true)

	if s.wantV4 {
		var lnV4 net.Listener
		if lnV4, err4 = lc.Listen(s.ctx, "tcp4", net.JoinHostPort("0.0.0.0", fmt.Sprintf("%d", s.port))); err4 == nil {
			s.lnV4 = lnV4
			s.wgAccept.Add(1)
			go s.acceptLoop(lnV4, "v4")
			log.Infof("DNS: TCP listener on 0.0.0.0:%d (matched queries resolved through the set's DNS, others forwarded)", s.port)
		} else {
			log.Tracef("DNS TCP: v4 listener unavailable: %v", err4)
		}
	}

	if s.wantV6 {
		var lnV6 net.Listener
		if lnV6, err6 = lc.Listen(s.ctx, "tcp6", net.JoinHostPort("::", fmt.Sprintf("%d", s.port))); err6 == nil {
			s.lnV6 = lnV6
			s.wgAccept.Add(1)
			go s.acceptLoop(lnV6, "v6")
			log.Infof("DNS: TCP listener on [::]:%d", s.port)
		} else {
			log.Tracef("DNS TCP: v6 listener unavailable: %v", err6)
		}
	}

	if s.lnV4 == nil && s.lnV6 == nil {
		s.cancel()
		return fmt.Errorf("dns tcp listen: v4: %v, v6: %v", err4, err6)
	}
	return nil
}

func (s *dnsTCPServer) ReadyV4() bool { return s.lnV4 != nil }

func (s *dnsTCPServer) ReadyV6() bool { return s.lnV6 != nil }

func (s *dnsTCPServer) Stop() {
	s.cancel()
	if s.lnV4 != nil {
		_ = s.lnV4.Close()
	}
	if s.lnV6 != nil {
		_ = s.lnV6.Close()
	}
	s.wgAccept.Wait()
	s.wg.Wait()
}

func (s *dnsTCPServer) acceptLoop(ln net.Listener, family string) {
	defer s.wgAccept.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			log.Tracef("DNS TCP: accept error (%s): %v", family, err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			s.handle(c)
		}(conn)
	}
}

func originalDst(c net.Conn) (net.IP, int, error) {
	tc, ok := c.(*net.TCPConn)
	if !ok {
		return nil, 0, errors.New("not a tcp connection")
	}
	la, ok := tc.LocalAddr().(*net.TCPAddr)
	if !ok {
		return nil, 0, errors.New("no tcp local address")
	}
	raw, err := tc.SyscallConn()
	if err != nil {
		return nil, 0, err
	}

	if la.IP.To4() != nil {
		var mreq *unix.IPv6Mreq
		var inner error
		if err := raw.Control(func(fd uintptr) {
			mreq, inner = unix.GetsockoptIPv6Mreq(int(fd), unix.IPPROTO_IP, unix.SO_ORIGINAL_DST)
		}); err != nil {
			return nil, 0, err
		}
		if inner != nil {
			return nil, 0, inner
		}
		ip := net.IPv4(mreq.Multiaddr[4], mreq.Multiaddr[5], mreq.Multiaddr[6], mreq.Multiaddr[7])
		port := int(mreq.Multiaddr[2])<<8 | int(mreq.Multiaddr[3])
		return ip, port, nil
	}

	var info *unix.IPv6MTUInfo
	var inner error
	if err := raw.Control(func(fd uintptr) {
		info, inner = unix.GetsockoptIPv6MTUInfo(int(fd), unix.IPPROTO_IPV6, unix.SO_ORIGINAL_DST)
	}); err != nil {
		return nil, 0, err
	}
	if inner != nil {
		return nil, 0, inner
	}
	p := (*[2]byte)(unsafe.Pointer(&info.Addr.Port))
	port := int(p[0])<<8 | int(p[1])
	ip := make(net.IP, net.IPv6len)
	copy(ip, info.Addr.Addr[:])
	return ip, port, nil
}

func readDNSTCPMessage(r io.Reader) ([]byte, error) {
	var hdr [2]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(hdr[:]))
	if n == 0 || n > dnsTCPMaxMessage {
		return nil, fmt.Errorf("bad dns tcp length %d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func writeDNSTCPMessage(w net.Conn, msg []byte, timeout time.Duration) error {
	if len(msg) == 0 || len(msg) > dnsTCPMaxMessage {
		return fmt.Errorf("bad dns tcp response length %d", len(msg))
	}
	out := make([]byte, 2+len(msg))
	binary.BigEndian.PutUint16(out[0:2], uint16(len(msg)))
	copy(out[2:], msg)
	if timeout > 0 {
		_ = w.SetWriteDeadline(time.Now().Add(timeout))
	}
	_, err := w.Write(out)
	return err
}

func (s *dnsTCPServer) handle(client net.Conn) {
	defer client.Close()

	stopOnShutdown := context.AfterFunc(s.ctx, func() { _ = client.Close() })
	defer stopOnShutdown()

	clientIP := net.IP(nil)
	clientPort := 0
	if ta, ok := client.RemoteAddr().(*net.TCPAddr); ok {
		clientIP = ta.IP
		clientPort = ta.Port
	}
	origIP, origPort, origErr := dnsTCPOriginalDst(client)
	redirected := origErr == nil && origPort != s.port
	ingress := dnsTCPIngress(client, redirected)
	served := func() bool {
		cfg := s.worker.getConfig()
		if (redirected || len(cfg.DNSTrustedInterfaces()) == 0 || (clientIP != nil && hostAddress(clientIP))) && servesDNSClient(cfg, clientIP, ingress, false) {
			return true
		}
		log.Tracef("DNS TCP: closing the connection from %s on %q: b4 does not serve this client", clientIP, ingress)
		return false
	}
	if !served() {
		return
	}
	if origErr != nil {
		log.Tracef("DNS TCP: original destination unavailable for %s: %v", client.RemoteAddr(), origErr)
	}

	srcMac := ""
	if clientIP != nil {
		srcMac = s.worker.getMacByIp(clientIP.String())
	}
	v6 := clientIP != nil && clientIP.To4() == nil

	upstream := &dnsTCPUpstream{server: s, ip: origIP, port: origPort, err: origErr}
	defer upstream.close()

	var inflight sync.WaitGroup
	defer inflight.Wait()
	slots := make(chan struct{}, dnsTCPRelayParallel)
	var writeMu sync.Mutex
	answer := func(resp []byte, timeout time.Duration) bool {
		dns.Seen.Record(replyDomain(resp), dns.ParseResponseIPs(resp))
		writeMu.Lock()
		defer writeMu.Unlock()
		return writeDNSTCPMessage(client, resp, timeout) == nil
	}

	relayed := func(cfg *config.Config, set *config.SetConfig, domain string, resp []byte, scope *ingressScope) []byte {
		matcher := s.worker.matcherIn(scope)
		if set != nil && cfg.IPFamilyEnabled(v6) {
			s.worker.learnAnswerAddresses(cfg, set, matcher, clientIP, domain, dns.ParseResponseIPs(resp), scope.learns(domain), s.ctx.Done())
			if filtered, action, actor := s.worker.filterDNSAnswer(cfg, set, domain, srcMac, resp, true, scope); filtered != nil {
				s.logEvent(actor, domain, clientIP, origIP, clientPort, srcMac, action)
				s.worker.learnAnswerAddresses(cfg, set, matcher, clientIP, domain, addedAnswerIPs(resp, filtered), scope.learns(domain), s.ctx.Done())
				return filtered
			}
			return resp
		}
		if set == nil && cfg.IPFamilyEnabled(v6) {
			observeDNSNames(clientIP, domain, dns.ParseResponseIPs(resp))
		}
		if echless, actor := s.worker.stripECHKeys(cfg, set, domain, srcMac, resp, true, srcMac == "" && !cfg.IPFamilyEnabled(v6), scope); echless != nil {
			s.logEvent(actor, domain, clientIP, origIP, clientPort, srcMac, dnsActionECHStripped)
			resp = echless
		}
		if s.worker.bans.any() && set != nil {
			if healed := s.worker.healDeadAddresses(cfg, set, domain, resp, true); healed != nil {
				s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, dnsActionHeal)
				s.worker.learnAnswerAddresses(cfg, set, matcher, clientIP, domain, addedAnswerIPs(resp, healed), scope.learns(domain), s.ctx.Done())
				resp = healed
			}
		}
		return resp
	}
	relayOne := func(cfg *config.Config, set *config.SetConfig, domain string, query []byte, scope *ingressScope) {
		slots <- struct{}{}
		inflight.Add(1)
		go func() {
			defer func() {
				<-slots
				inflight.Done()
			}()
			resp := upstream.exchange(cfg, query)
			if s.ctx.Err() != nil {
				return
			}
			if resp == nil {
				log.Tracef("DNS TCP: %s got no answer from %s, the client gets SERVFAIL", dns.SafeName(domain), origIP)
				resp = dns.BuildServfailResponse(query)
			} else {
				resp = relayed(cfg, set, domain, resp, scope)
			}
			if len(resp) == 0 || !answer(resp, cfg.DNSTCPIOTimeout()) {
				_ = client.Close()
			}
		}()
	}
	relay := func(cfg *config.Config, set *config.SetConfig, domain string, query []byte, scope *ingressScope) bool {
		if qtype, _ := dns.QuestionType(query); cfg.Queue.IsDiscovery || !standardQuery(query) || qtype == dnsTypeAXFR || qtype == dnsTypeIXFR {
			inflight.Wait()
			upstream.close()
			s.passthrough(client, origIP, origPort, origErr, query)
			return false
		}
		relayOne(cfg, set, domain, query, scope)
		return true
	}

	for {
		_ = client.SetReadDeadline(time.Now().Add(s.worker.getConfig().DNSTCPIdleTimeout()))
		query, err := readDNSTCPMessage(client)
		if err != nil {
			return
		}
		if len(query) < dnsTCPMinQueryLen || !served() {
			return
		}

		cfg := s.worker.getConfig()
		ioTimeout := cfg.DNSTCPIOTimeout()
		matcher := s.worker.getMatcher()
		scope := clientScopeIn(matcher, clientIP, srcMac).orSnapshot(matcher)
		keep := scope.filter()

		domain, ok := dns.ParseQueryDomain(query)
		if !ok {
			if relay(cfg, nil, "", query, scope) {
				continue
			}
			return
		}
		domain = strings.ToLower(domain)

		if !cfg.IPFamilyEnabled(v6) {
			if relay(cfg, s.worker.echMatchSet(domain, srcMac, srcMac == "", scope), domain, query, scope) {
				continue
			}
			return
		}
		matched, set := matcher.MatchSNIWithSource(domain, srcMac, keep)
		if !matched {
			log.Tracef("DNS TCP: %s matched no set (src %s), forwarding unchanged", dns.SafeName(domain), srcMac)
			if relay(cfg, nil, domain, query, scope) {
				continue
			}
			return
		}

		if escSet := s.worker.escalatedSetFor(cfg, set, domain, srcMac, keep); escSet != nil && escSet != set {
			log.Tracef("DNS TCP escalation hit for %s: %s -> %s", dns.SafeName(domain), set.Name, escSet.Name)
			set = escSet
		}

		if set.Routing.Enabled && config.RoutingIsBlock(set.Routing.Mode) && !cfg.Queue.IsDiscovery {
			if resp := dns.BuildBlockResponse(query); resp != nil {
				s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, dnsActionSinkhole)
				recordBlockedDNS(cfg, set, domain, srcMac)
				if !answer(resp, ioTimeout) {
					return
				}
				continue
			}
			s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, dnsActionBlock)
			return
		}

		if pinned := s.worker.pinnedAnswer(set, query, domain); pinned != nil {
			action, routeWaits := s.worker.applyPinnedAnswerAwait(cfg, set, clientIP, domain, pinned, scope.learns(domain))
			s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, action)
			s.worker.waitRoutesInline(routeWaits, s.ctx.Done())
			if !answer(pinned, ioTimeout) {
				return
			}
			continue
		}

		servers := redirectServers(cfg, set)
		if len(servers) == 0 {
			if dnsBadTarget(set) {
				s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, dnsActionBadTarget)
			} else {
				s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, dnsActionPassthrough)
			}
			if relay(cfg, set, domain, query, scope) {
				continue
			}
			return
		}

		if queryFromTarget(servers, clientIP) {
			log.Tracef("DNS TCP: %s comes from %s, the set's own resolver passing a lookup upstream, forwarding it unchanged (set %s)", dns.SafeName(domain), clientIP, set.Name)
			s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, dnsActionFromTarget)
			if relay(cfg, set, domain, query, scope) {
				continue
			}
			return
		}

		if s.worker.resolversNeed(cfg, set, domain, query, srcMac, keep) {
			log.Tracef("DNS TCP: the resolvers of set %s are reached through %s, forwarding its lookup unchanged", set.Name, dns.SafeName(domain))
			s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, dnsActionDoHHost)
			relayOne(cfg, set, domain, query, scope)
			continue
		}

		named := namedServer(servers)
		s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, dnsRedirectAction(named))

		resp, source, rerr := s.resolve(set, query, servers)
		if s.ctx.Err() != nil {
			return
		}

		servedFallback := false

		switch {
		case rerr == nil:
			if source != named.Source {
				s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, dnsRedirectAction(serverNamed(servers, source)))
			}
		case set.DNS.Strict:
			s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, dnsActionServfail)
			resp = dns.BuildServfailResponse(query)
			if len(resp) == 0 {
				return
			}
		default:
			if cached := recallDNSAnswer(domain, query); cached != nil {
				log.Warnf("DNS TCP: the redirect could not answer %s (%v), replaying the last good answer (set: %s)",
					dns.SafeName(domain), rerr, set.Name)
				s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, dnsActionFallbackCache)
				resp = cached
				servedFallback = true
				break
			}

			forwarded := s.forwardOneQuery(origIP, origPort, origErr, query)
			if s.ctx.Err() != nil {
				return
			}
			if forwarded == nil {
				log.Warnf("DNS TCP: the redirect could not answer %s (%v) and neither could %s, the client gets SERVFAIL (set: %s)",
					dns.SafeName(domain), rerr, origIP, set.Name)
				s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, dnsActionServfail)
				resp = dns.BuildServfailResponse(query)
				if len(resp) == 0 {
					return
				}
				break
			}
			log.Warnf("DNS TCP: the redirect could not answer %s (%v), asking %s for this query (set: %s)",
				dns.SafeName(domain), rerr, origIP, set.Name)
			s.logEvent(set, domain, clientIP, origIP, clientPort, srcMac, dnsActionFallbackUpstream)
			resp = forwarded
			servedFallback = true
		}

		qtype, _ := dns.QuestionType(query)
		if next := s.escalationTarget(cfg, set, domain, srcMac, qtype, resp, servedFallback, scope); next != nil {
			if alt, aerr := s.answerVia(next, cfg, query, domain, clientIP, scope); aerr == nil && len(alt) > 0 {
				s.logEvent(next, domain, clientIP, origIP, clientPort, srcMac, dnsActionEscalatePrefix+next.Name)
				s.worker.learnAnswerAddresses(cfg, next, matcher, clientIP, domain, dns.ParseResponseIPs(alt), scope.learns(domain), s.ctx.Done())
				if !answer(alt, ioTimeout) {
					return
				}
				continue
			}
		}

		s.worker.learnAnswerAddresses(cfg, set, matcher, clientIP, domain, dns.ParseResponseIPs(resp), scope.learns(domain), s.ctx.Done())

		if filtered, action, actor := s.worker.filterDNSAnswer(cfg, set, domain, srcMac, resp, true, scope); filtered != nil {
			s.logEvent(actor, domain, clientIP, origIP, clientPort, srcMac, action)
			s.worker.learnAnswerAddresses(cfg, set, matcher, clientIP, domain, addedAnswerIPs(resp, filtered), scope.learns(domain), s.ctx.Done())
			resp = filtered
		}

		if rerr == nil && classifyDNSAnswer(resp) == dnsVerdictGood {
			rememberDNSAnswer(domain, query, resp)
		}

		if !answer(resp, ioTimeout) {
			return
		}
	}
}

func (s *dnsTCPServer) escalationTarget(cfg *config.Config, set *config.SetConfig, domain, srcMac string, qtype uint16, resp []byte, servedFallback bool, from ...*ingressScope) *config.SetConfig {
	if servedFallback {
		return nil
	}
	return s.worker.noteDNSOutcome(cfg, set, domain, srcMac, qtype, resp, from...)
}

func (s *dnsTCPServer) resolve(set *config.SetConfig, query []byte, servers []dns.Server) ([]byte, string, error) {
	defer beginDNSRedirect(query)()
	delay := config.ResolveSeg2Delay(set.UDP.Seg2Delay, set.UDP.Seg2DelayMax)
	return s.worker.askRedirectServers(s.ctx, s.ctx, set, servers, query, delay, &s.wg)
}

func (s *dnsTCPServer) answerVia(set *config.SetConfig, cfg *config.Config, query []byte, domain string, clientIP net.IP, from ...*ingressScope) ([]byte, error) {
	if pinned := s.worker.pinnedAnswer(set, query, domain); pinned != nil {
		_, routeWaits := s.worker.applyPinnedAnswerAwait(cfg, set, clientIP, domain, pinned, scopeFrom(from).learns(domain))
		s.worker.waitRoutesInline(routeWaits, s.ctx.Done())
		return pinned, nil
	}

	servers := redirectServers(cfg, set)
	if len(servers) == 0 {
		return nil, errNoDNSTarget
	}
	if queryFromTarget(servers, clientIP) {
		return nil, errQueryFromTarget
	}
	if s.worker.resolversNeed(cfg, set, domain, query, s.worker.getMacByIp(clientIP.String()), scopeFrom(from).filter()) {
		return nil, errDoHHost
	}

	resp, _, err := s.resolve(set, query, servers)
	if err != nil || len(resp) == 0 {
		return resp, err
	}
	if filtered, _, _ := s.worker.filterDNSAnswer(cfg, set, domain, s.worker.getMacByIp(clientIP.String()), resp, true, from...); filtered != nil {
		resp = filtered
	}
	return resp, nil
}

func (s *dnsTCPServer) logEvent(set *config.SetConfig, domain string, clientIP, serverIP net.IP, clientPort int, srcMac, action string) {
	logDNSEvent("TCP", set, domain, clientIP, serverIP, uint16(clientPort), srcMac, action)
}

var dnsTCPOriginalDst = originalDst

var dialDNSTCPUpstream = func(ctx context.Context, cfg *config.Config, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: cfg.DNSTCPDialTimeout()}
	socks5.ApplyBypassMark(&d, uint32(cfg.MainInjectedMark()))
	return d.DialContext(ctx, "tcp", addr)
}

func (s *dnsTCPServer) forwardOneQuery(origIP net.IP, origPort int, origErr error, query []byte) []byte {
	if origErr != nil || origIP == nil || origPort == 0 || origPort == s.port {
		return nil
	}
	cfg := s.worker.getConfig()
	upstream, err := dialDNSTCPUpstream(s.ctx, cfg, net.JoinHostPort(origIP.String(), fmt.Sprintf("%d", origPort)))
	if err != nil {
		log.Tracef("DNS TCP: fallback dial %s:%d failed: %v", origIP, origPort, err)
		return nil
	}
	defer upstream.Close()

	ioTimeout := cfg.DNSTCPIOTimeout()
	if writeDNSTCPMessage(upstream, query, ioTimeout) != nil {
		return nil
	}
	if err := upstream.SetReadDeadline(time.Now().Add(ioTimeout)); err != nil {
		return nil
	}
	stop := context.AfterFunc(s.ctx, func() { _ = upstream.SetReadDeadline(time.Unix(1, 0)) })
	defer stop()
	resp, err := readDNSTCPMessage(upstream)
	if err != nil {
		log.Tracef("DNS TCP: fallback read from %s:%d failed: %v", origIP, origPort, err)
		return nil
	}
	return resp
}

func standardQuery(msg []byte) bool {
	return len(msg) >= 3 && (msg[2]>>3)&0x0f == 0
}

type dnsTCPUpstream struct {
	server *dnsTCPServer
	ip     net.IP
	port   int
	err    error
	mu     sync.Mutex
	idle   []net.Conn
}

func (u *dnsTCPUpstream) exchange(cfg *config.Config, query []byte) []byte {
	if u.err != nil || u.ip == nil || u.port == 0 || u.port == u.server.port {
		return nil
	}
	for {
		conn := u.take()
		fresh := conn == nil
		if fresh {
			dialed, err := dialDNSTCPUpstream(u.server.ctx, cfg, net.JoinHostPort(u.ip.String(), fmt.Sprintf("%d", u.port)))
			if err != nil {
				log.Tracef("DNS TCP: relay dial %s:%d failed: %v", u.ip, u.port, err)
				return nil
			}
			conn = dialed
		}
		resp, err := u.roundTrip(cfg, conn, query)
		if err == nil {
			u.put(conn)
			return resp
		}
		_ = conn.Close()
		if fresh || errors.Is(err, os.ErrDeadlineExceeded) {
			return nil
		}
	}
}

func (u *dnsTCPUpstream) roundTrip(cfg *config.Config, conn net.Conn, query []byte) ([]byte, error) {
	ioTimeout := cfg.DNSTCPIOTimeout()
	if err := writeDNSTCPMessage(conn, query, ioTimeout); err != nil {
		return nil, err
	}
	if err := conn.SetReadDeadline(time.Now().Add(ioTimeout)); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(u.server.ctx, func() { _ = conn.SetReadDeadline(time.Unix(1, 0)) })
	defer stop()
	resp, err := readDNSTCPMessage(conn)
	if err != nil {
		log.Tracef("DNS TCP: relay read from %s:%d failed: %v", u.ip, u.port, err)
		return nil, err
	}
	if len(resp) < 2 || resp[0] != query[0] || resp[1] != query[1] {
		return nil, errDNSTCPOtherAnswer
	}
	return resp, nil
}

func (u *dnsTCPUpstream) take() net.Conn {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := len(u.idle)
	if n == 0 {
		return nil
	}
	conn := u.idle[n-1]
	u.idle = u.idle[:n-1]
	return conn
}

func (u *dnsTCPUpstream) put(conn net.Conn) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.idle = append(u.idle, conn)
}

func (u *dnsTCPUpstream) close() {
	u.mu.Lock()
	idle := u.idle
	u.idle = nil
	u.mu.Unlock()
	for _, conn := range idle {
		_ = conn.Close()
	}
}

func (s *dnsTCPServer) passthrough(client net.Conn, origIP net.IP, origPort int, origErr error, firstQuery []byte) {
	if origErr != nil || origIP == nil || origPort == 0 || origPort == s.port {
		return
	}
	cfg := s.worker.getConfig()
	upstream, err := dialDNSTCPUpstream(s.ctx, cfg, net.JoinHostPort(origIP.String(), fmt.Sprintf("%d", origPort)))
	if err != nil {
		log.Tracef("DNS TCP: passthrough dial %s:%d failed: %v", origIP, origPort, err)
		return
	}
	defer upstream.Close()

	if writeDNSTCPMessage(upstream, firstQuery, cfg.DNSTCPIOTimeout()) != nil {
		return
	}

	done := make(chan struct{}, 2)
	go func() {
		_ = client.SetReadDeadline(time.Time{})
		_, _ = io.Copy(upstream, client)
		if tc, ok := upstream.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		_ = upstream.SetReadDeadline(time.Time{})
		_, _ = io.Copy(client, upstream)
		if tc, ok := client.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}()

	select {
	case <-done:
	case <-s.ctx.Done():
	}
}
