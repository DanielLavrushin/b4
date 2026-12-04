package tproxy

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/metrics"
	"github.com/daniellavrushin/b4/sni"
	"github.com/daniellavrushin/b4/socks5"
	"golang.org/x/sys/unix"
)

func markedDialer(timeout time.Duration, bypassMark uint32) net.Dialer {
	d := net.Dialer{Timeout: timeout}
	socks5.ApplyBypassMark(&d, bypassMark)
	return d
}

const failOpenUserTimeout = 120 * time.Second

const namedDialBudget = 20 * time.Second

const failOpenDirectReserve = time.Second

var setLookup dns.LookupFunc = dns.LookupIPs

func setTCPUserTimeout(c net.Conn, d time.Duration) {
	for {
		inner, ok := c.(interface{ NetConn() net.Conn })
		if !ok {
			break
		}
		c = inner.NetConn()
	}
	tc, ok := c.(*net.TCPConn)
	if !ok || d <= 0 {
		return
	}
	ms := int(d.Milliseconds())
	if ms <= 0 {
		return
	}
	raw, err := tc.SyscallConn()
	if err != nil {
		return
	}
	_ = raw.Control(func(fd uintptr) {
		_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, ms)
	})
}

type MTProtoBridge interface {
	Handle(client net.Conn, origIP net.IP, origPort int) (bool, net.Conn)
	FailOpenViaWorker(client net.Conn, origIP net.IP, origPort int) bool
	FailOpenOrder(origIP net.IP, origPort int) (directFirst, workerFallback bool)
	NoteFailOpenDirect(origIP net.IP, dialed bool, received int64)
	Track(client net.Conn) func()
}

const (
	failOpenDirectTimeout      = 10 * time.Second
	failOpenDirectFirstTimeout = 5 * time.Second
)

type Listener struct {
	WSReuse   bool
	Warm      WSReuseDialer
	SetID     string
	SetName   string
	BindAddr  string
	BindAddr6 string
	Port      int
	Upstream  socks5.ClientConfig
	UseDomain bool
	FailOpen  bool
	Names     NameSource
	MTProtoWS bool
	UDP       bool
	Bridge    MTProtoBridge

	peers      func() []*Listener
	set        atomic.Pointer[config.SetConfig]
	dnsMark    atomic.Int64
	dnsTimeout atomic.Int64
	dnsV6      atomic.Bool
	guard      *loopGuard
	loopWarn   sync.Once
	ownDials   atomic.Bool
	seq        uint64
	ownWarn    sync.Once
	relayMu    sync.Mutex
	relays     map[string]int
	flights    map[[sha256.Size]byte][]*heldFlight
	nameHints  hostThrottle

	ctx    context.Context
	cancel context.CancelFunc
	lnV4   net.Listener
	lnV6   net.Listener
	v6Err  string

	udpV4        *net.UDPConn
	udpV6        *net.UDPConn
	udpMu        sync.Mutex
	udpSessions  map[string]*udpSession
	udpSetups    int
	udpFailWarn  sync.Once
	udpDownUntil atomic.Int64
	udpRefused   atomic.Int64
	udpRefusedAt atomic.Int64

	activeConns atomic.Int64

	warmSlotsFull   warnLimiter
	warmPortsLeased warnLimiter
	fallbacksFull   warnLimiter
	dialFailed      warnLimiter
	silentPasses    warnLimiter

	upstreamFails    atomic.Int64
	upstreamLastWarn atomic.Int64
	upstreamLastFail atomic.Pointer[time.Time]
	upstreamLastOK   atomic.Int64
	upstreamLastErr  atomic.Pointer[string]
}

const upstreamWarnInterval = 60 * time.Second

type UpstreamHealth struct {
	SetID               string    `json:"set_id"`
	SetName             string    `json:"set_name"`
	Upstream            string    `json:"upstream"`
	FailOpen            bool      `json:"fail_open"`
	ConsecutiveFailures int64     `json:"consecutive_failures"`
	LastError           string    `json:"last_error,omitempty"`
	LastFailure         time.Time `json:"last_failure,omitempty"`
	LastSuccess         time.Time `json:"last_success,omitempty"`
}

func (l *Listener) upstreamAddr() string {
	return net.JoinHostPort(l.Upstream.Host, fmt.Sprintf("%d", l.Upstream.Port))
}

func (l *Listener) noteUpstreamFailure(target string, port int, err error) {
	msg := err.Error()
	l.upstreamLastErr.Store(&msg)
	now := time.Now()
	l.upstreamLastFail.Store(&now)
	fails := l.upstreamFails.Add(1)

	last := l.upstreamLastWarn.Load()
	quiet := fails > 1 && now.UnixNano()-last < int64(upstreamWarnInterval)
	if quiet || !l.upstreamLastWarn.CompareAndSwap(last, now.UnixNano()) {
		log.Tracef("tproxy: upstream dial failed for %s:%d on set %q: %v", target, port, l.SetName, err)
		return
	}
	log.Warnf("tproxy: set %q cannot reach its upstream %s (%d consecutive failures), traffic matched by this set is not getting through: %v",
		l.SetName, l.upstreamAddr(), fails, err)
}

func (l *Listener) noteUpstreamSuccess() {
	l.upstreamLastOK.Store(time.Now().UnixNano())
	if fails := l.upstreamFails.Swap(0); fails > 0 {
		log.Infof("tproxy: set %q reached its upstream %s again after %d failed attempts", l.SetName, l.upstreamAddr(), fails)
	}
}

func (l *Listener) Health() UpstreamHealth {
	h := UpstreamHealth{
		SetID:               l.SetID,
		SetName:             l.SetName,
		Upstream:            l.upstreamAddr(),
		FailOpen:            l.FailOpen,
		ConsecutiveFailures: l.upstreamFails.Load(),
	}
	if msg := l.upstreamLastErr.Load(); msg != nil {
		h.LastError = *msg
	}
	if t := l.upstreamLastFail.Load(); t != nil {
		h.LastFailure = *t
	}
	if ns := l.upstreamLastOK.Load(); ns > 0 {
		h.LastSuccess = time.Unix(0, ns)
	}
	return h
}

func (l *Listener) Start(parent context.Context) error {
	if l.Port < 1 || l.Port > 65535 {
		return fmt.Errorf("invalid tproxy port: %d", l.Port)
	}
	bind4 := l.BindAddr
	if bind4 == "" {
		bind4 = "0.0.0.0"
	}
	bind6 := l.BindAddr6
	if bind6 == "" {
		bind6 = "::"
	}
	addr4 := net.JoinHostPort(bind4, fmt.Sprintf("%d", l.Port))
	addr6 := net.JoinHostPort(bind6, fmt.Sprintf("%d", l.Port))

	l.ctx, l.cancel = context.WithCancel(parent)

	lnV4, err := listenTransparent(l.ctx, "tcp4", addr4, false, l.Upstream.BypassMark)
	if err != nil {
		l.cancel()
		return fmt.Errorf("tproxy v4 listen %s: %w", addr4, err)
	}
	l.lnV4 = lnV4
	go l.acceptLoop(lnV4, "v4")
	log.Infof("tproxy: listening on %s (v4) for set %q -> %s:%d", addr4, l.SetName, l.Upstream.Host, l.Upstream.Port)

	if l.UDP && !l.MTProtoWS {
		l.startUDP(addr4, addr6)
	}

	lnV6, err := listenTransparent(l.ctx, "tcp6", addr6, true, l.Upstream.BypassMark)
	if err != nil {
		l.v6Err = fmt.Sprintf("tproxy v6 listen %s: %v", addr6, err)
		log.Tracef("tproxy: v6 listener disabled for set %q: %v", l.SetName, err)
		return nil
	}
	l.lnV6 = lnV6
	go l.acceptLoop(lnV6, "v6")
	log.Infof("tproxy: listening on %s (v6) for set %q -> %s:%d", addr6, l.SetName, l.Upstream.Host, l.Upstream.Port)

	return nil
}

func setSocketMark(fd int, mark uint32) {
	if mark == 0 {
		return
	}
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_MARK, int(mark)); err != nil {
		log.Tracef("tproxy: SO_MARK 0x%x not set on a listener socket: %v", mark, err)
	}
}

func listenTransparent(ctx context.Context, network, addr string, v6 bool, mark uint32) (net.Listener, error) {
	lc := net.ListenConfig{
		Control: func(network, address string, c syscall.RawConn) error {
			var ctlErr error
			err := c.Control(func(fd uintptr) {
				if e := unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEADDR, 1); e != nil {
					ctlErr = fmt.Errorf("set SO_REUSEADDR: %w", e)
					return
				}
				setSocketMark(int(fd), mark)
				if v6 {
					if e := unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_V6ONLY, 1); e != nil {
						ctlErr = fmt.Errorf("set IPV6_V6ONLY: %w", e)
						return
					}
					if e := unix.SetsockoptInt(int(fd), unix.SOL_IPV6, unix.IPV6_TRANSPARENT, 1); e != nil {
						ctlErr = fmt.Errorf("set IPV6_TRANSPARENT: %w", e)
						return
					}
				} else {
					if e := unix.SetsockoptInt(int(fd), unix.SOL_IP, unix.IP_TRANSPARENT, 1); e != nil {
						ctlErr = fmt.Errorf("set IP_TRANSPARENT: %w", e)
						return
					}
				}
			})
			if err != nil {
				return err
			}
			return ctlErr
		},
	}
	return lc.Listen(ctx, network, addr)
}

func (l *Listener) Stop() error {
	if l.cancel != nil {
		l.cancel()
	}
	l.stopUDP()
	var firstErr error
	if l.lnV4 != nil {
		if err := l.lnV4.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if l.lnV6 != nil {
		if err := l.lnV6.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (l *Listener) Active() int64 {
	return l.activeConns.Load()
}

func (l *Listener) countConnection(from metrics.Device) {
	if l.SetID == config.TelegramBridgeSetID {
		return
	}
	metrics.GetMetricsCollector().CountConnection(l.SetID, from)
}

func (l *Listener) countTarget(from metrics.Device, host string, ip net.IP) {
	if l.SetID == config.TelegramBridgeSetID {
		return
	}
	mc := metrics.GetMetricsCollector()
	if host != "" {
		mc.RecordDomain(host, l.SetID, from)
		return
	}
	if addr, ok := netip.AddrFromSlice(ip); ok {
		mc.RecordAddress(addr, l.SetID)
	}
}

func (l *Listener) acceptLoop(ln net.Listener, family string) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if l.ctx.Err() != nil {
				return
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			log.Tracef("tproxy: accept error on set %q (%s): %v", l.SetName, family, err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go l.handle(conn)
	}
}

func (l *Listener) handle(client net.Conn) {
	l.serve(client, nil)
}

func (l *Listener) serve(client net.Conn, given *sniffResult) {
	accepted := time.Now()
	l.activeConns.Add(1)
	defer l.activeConns.Add(-1)
	defer client.Close()
	from := metrics.DeviceOf(client.RemoteAddr())
	l.countConnection(from)

	tcpAddr, ok := client.LocalAddr().(*net.TCPAddr)
	if !ok || tcpAddr == nil || tcpAddr.IP == nil {
		log.Tracef("tproxy: missing original dst on set %q", l.SetName)
		return
	}
	origIP := tcpAddr.IP
	origPort := tcpAddr.Port
	if l.WSReuse {
		l.serveWSReuse(client, origIP, origPort, given)
		return
	}

	if l.MTProtoWS {
		src := ""
		if r := client.RemoteAddr(); r != nil {
			src = r.String()
		}
		dest := net.JoinHostPort(origIP.String(), strconv.Itoa(origPort))
		if peer := l.ownDialUpstream(client, tcpAddr); peer != nil {
			log.LogConnectionStr("TCP", "", "", src, l.SetName, dest, from.MAC, "", "direct")
			peer.relayDirect(client, dest, nil)
			return
		}
		log.LogConnectionStr("TCP", "", "", src, l.SetName, dest, from.MAC, "", "mtproto-ws")
		if l.Bridge == nil {
			l.failOpenDirect(client, origIP, origPort)
			return
		}
		if handled, failover := l.Bridge.Handle(client, origIP, origPort); handled {
			return
		} else if failover != nil {
			client = failover
		}
		rest, passed := l.passOnToSet(client, origIP, origPort, from)
		if passed {
			return
		}
		client = rest
		untrack := l.Bridge.Track(client)
		defer untrack()
		directFirst, workerFallback := l.Bridge.FailOpenOrder(origIP, origPort)
		if directFirst {
			timeout := failOpenDirectTimeout
			if workerFallback {
				timeout = failOpenDirectFirstTimeout
			}
			dialed, received := l.relayDirectCounted(client, dest, nil, timeout)
			l.Bridge.NoteFailOpenDirect(origIP, dialed, received)
			if !dialed && workerFallback {
				l.Bridge.FailOpenViaWorker(client, origIP, origPort)
			}
			return
		}
		if l.Bridge.FailOpenViaWorker(client, origIP, origPort) {
			return
		}
		dialed, received := l.relayDirectCounted(client, dest, nil, failOpenDirectTimeout)
		l.Bridge.NoteFailOpenDirect(origIP, dialed, received)
		return
	}

	src := ""
	if r := client.RemoteAddr(); r != nil {
		src = r.String()
	}
	dest := net.JoinHostPort(origIP.String(), fmt.Sprintf("%d", origPort))
	clientAddr, _ := client.RemoteAddr().(*net.TCPAddr)

	if owner, loops := l.upstreamLoop(clientAddr, tcpAddr); loops {
		var head []byte
		if given != nil {
			head = given.prefix
		}
		log.LogConnectionStr("TCP", "", "", src, l.SetName, dest, from.MAC, "", "direct")
		log.Tracef("tproxy: %s -> %s on set %q is the upstream's own connection (%s), sent direct", src, dest, l.SetName, owner)
		l.relayDirect(client, dest, head)
		return
	}

	target := l.pickTarget(client, clientAddr, origIP, given)
	releaseFlight := l.holdFlight(target.sniffed.prefix)
	defer releaseFlight()
	targetHost := origIP.String()
	if target.name != "" {
		targetHost = target.name
	}
	keys := relayKeys("tcp", origPort, origIP.String(), target.name)

	if clientAddr != nil && l.relayedForUpstreamHost(clientAddr.IP, keys) {
		owner := "host " + clientAddr.IP.String()
		l.warnUpstreamLoop(owner)
		sniSet, ipSet := l.logSlots(l.SetID, l.SetName, target.logDomain())
		log.LogConnectionStr("TCP", sniSet, target.logDomain(), src, ipSet, dest, from.MAC, "", "direct")
		log.Tracef("tproxy: %s -> %s on set %q is the upstream's own connection (%s), sent direct", src, dest, l.SetName, owner)
		l.relayDirect(client, dest, target.sniffed.prefix)
		return
	}

	var namer *proxyNamer
	var clientIP net.IP
	if clientAddr != nil {
		clientIP = clientAddr.IP
	}
	if domain := target.logDomain(); domain != "" || len(target.sniffed.prefix) > 0 {
		sniSet, ipSet := l.logSlots(l.SetID, l.SetName, domain)
		log.LogConnectionStr("TCP", sniSet, domain, src, ipSet, dest,
			from.MAC, config.TLSVersionString(target.sniffed.tlsVersion), "proxy")
		l.noteNameAbove(cmp.Or(target.sniffed.host, domain), from.MAC, target.sniffed.tlsVersion, clientIP, origIP, origPort)
		l.countTarget(from, domain, origIP)
	} else {
		namer = &proxyNamer{log: func(host string, tlsVersion uint16) {
			sniSet, ipSet := l.logSlots(l.SetID, l.SetName, host)
			log.LogConnectionStr("TCP", sniSet, host, src, ipSet, dest,
				from.MAC, config.TLSVersionString(tlsVersion), "proxy")
			l.noteNameAbove(host, from.MAC, tlsVersion, clientIP, origIP, origPort)
			l.countTarget(from, host, origIP)
		}}
		first := time.AfterFunc(max(0, sniffFirstWait-time.Since(accepted)), func() { namer.deadline(client) })
		defer first.Stop()
		total := time.AfterFunc(max(0, sniffTotalWait-time.Since(accepted)), func() { namer.expire(client) })
		defer total.Stop()
		defer namer.expire(client)
	}

	defer l.holdRelay(keys)()
	upstream, err := l.dialUpstream(targetHost, origPort)
	if err != nil && targetHost != origIP.String() && socks5.IsConnectRejected(err) {
		log.Tracef("tproxy: upstream refused %s:%d on set %q (%v), retrying with %s", targetHost, origPort, l.SetName, err, dest)
		targetHost = origIP.String()
		upstream, err = l.dialUpstream(targetHost, origPort)
	}
	if err == nil {
		l.noteUpstreamSuccess()
	} else {
		l.noteUpstreamFailure(targetHost, origPort, err)
		if !l.FailOpen {
			return
		}
		// Fail-open direct dial must also carry the bypass mark, otherwise
		// the OUTPUT mark rule will catch it (daddr is in our set) and
		// re-redirect it to ourselves — infinite loop.
		failoverDialer := markedDialer(10*time.Second, l.Upstream.BypassMark)
		failoverCtx, failoverCancel := context.WithTimeout(l.ctx, 10*time.Second)
		direct, derr := failoverDialer.DialContext(failoverCtx, "tcp", dest)
		failoverCancel()
		if derr != nil {
			log.Tracef("tproxy: fail-open direct dial failed: %v", derr)
			return
		}
		upstream = direct
	}
	defer upstream.Close()

	if err := writePrefix(upstream, target.sniffed.prefix); err != nil {
		log.Tracef("tproxy: replaying %d sniffed bytes to %s on set %q failed: %v", len(target.sniffed.prefix), dest, l.SetName, err)
		return
	}

	setTCPUserTimeout(client, failOpenUserTimeout)
	setTCPUserTimeout(upstream, failOpenUserTimeout)

	replies := &answeredConn{Conn: upstream, answered: releaseFlight}
	if namer != nil {
		pipe(namer.wrap(client), replies)
		return
	}
	pipe(client, replies)
}

type answeredConn struct {
	net.Conn
	answered func()
}

func (c *answeredConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.answered()
	}
	return n, err
}

func (c *answeredConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

type chosenTarget struct {
	name    string
	source  string
	sniffed sniffResult
	learned string
}

func (t chosenTarget) logDomain() string {
	switch {
	case t.name != "":
		return t.name
	case t.sniffed.host != "":
		return t.sniffed.host
	}
	return t.learned
}

func (l *Listener) pickTarget(client net.Conn, clientAddr *net.TCPAddr, origIP net.IP, given *sniffResult) chosenTarget {
	var sniffed sniffResult
	if given != nil {
		sniffed = *given
	}
	if l.Names == nil {
		return chosenTarget{sniffed: sniffed}
	}
	learned := l.Names.LearnedName(origIP, l.SetID)
	if !l.UseDomain {
		return chosenTarget{learned: learned, sniffed: sniffed}
	}
	var clientIP net.IP
	if clientAddr != nil {
		clientIP = clientAddr.IP
	}
	names := l.Names.ObservedNames(clientIP, origIP)
	if given == nil && needsSniff(names, learned != "" || l.setListsDomains()) {
		sniffed = sniffClient(client, sniffFirstWait, sniffTotalWait, sniffMaxBytes)
	}
	name, source := chooseTarget(targetInputs{
		sniffed: sniffed.host,
		names:   names,
		learned: learned,
		inSet:   func(host string) bool { return l.Names.SetHasDomain(l.SetID, host) },
		pinned:  l.pinnedName,
	})
	if name != "" {
		log.Tracef("tproxy: set %q names %s as %s (from %s)", l.SetName, origIP, name, source)
	}
	return chosenTarget{name: name, source: source, sniffed: sniffed, learned: learned}
}

func (l *Listener) setListsDomains() bool {
	set := l.set.Load()
	return set != nil && len(set.Targets.DomainsToMatch) > 0
}

func (l *Listener) coversEverything() bool {
	set := l.set.Load()
	if set == nil {
		return false
	}
	for _, entry := range set.Targets.IPs {
		if _, n, err := net.ParseCIDR(strings.TrimSpace(entry)); err == nil {
			if ones, _ := n.Mask.Size(); ones == 0 {
				return true
			}
		}
	}
	return false
}

func relayKeys(proto string, port int, hosts ...string) []string {
	keys := make([]string, 0, len(hosts))
	for _, h := range hosts {
		if h != "" {
			keys = append(keys, proto+"|"+net.JoinHostPort(h, strconv.Itoa(port)))
		}
	}
	return keys
}

func (l *Listener) holdRelay(keys []string) func() {
	l.relayMu.Lock()
	if l.relays == nil {
		l.relays = make(map[string]int)
	}
	for _, k := range keys {
		l.relays[k]++
	}
	l.relayMu.Unlock()
	return func() {
		l.relayMu.Lock()
		for _, k := range keys {
			if l.relays[k]--; l.relays[k] <= 0 {
				delete(l.relays, k)
			}
		}
		l.relayMu.Unlock()
	}
}

func (l *Listener) relaying(keys []string) bool {
	l.relayMu.Lock()
	defer l.relayMu.Unlock()
	for _, k := range keys {
		if l.relays[k] > 0 {
			return true
		}
	}
	return false
}

const (
	flightMinBytes = 32
	flightBytes    = 256
)

type heldFlight struct {
	tail []byte
}

func flightKey(first []byte) ([sha256.Size]byte, []byte, bool) {
	opening := flightOpening(first)
	if len(opening) < flightMinBytes {
		return [sha256.Size]byte{}, nil, false
	}
	tail := first[len(opening):]
	return sha256.Sum256(opening[:min(len(opening), flightBytes)]), tail[:min(len(tail), flightBytes)], true
}

func flightOpening(first []byte) []byte {
	switch {
	case isClientHelloRecord(first):
		if end := tlsRecordHeader + (int(first[3])<<8 | int(first[4])); end <= len(first) {
			return first[:end]
		}
	case sni.LooksLikeHTTPRequest(first):
		if end := sni.HTTPHeadersLen(first); end > 0 {
			return first[:end]
		}
	}
	return first
}

func (l *Listener) holdFlight(first []byte) func() {
	key, tail, ok := flightKey(first)
	if !ok {
		return func() {}
	}
	held := &heldFlight{tail: bytes.Clone(tail)}
	l.relayMu.Lock()
	if l.flights == nil {
		l.flights = make(map[[sha256.Size]byte][]*heldFlight)
	}
	l.flights[key] = append(l.flights[key], held)
	l.relayMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.relayMu.Lock()
			rest := slices.DeleteFunc(l.flights[key], func(h *heldFlight) bool { return h == held })
			if len(rest) == 0 {
				delete(l.flights, key)
			} else {
				l.flights[key] = rest
			}
			l.relayMu.Unlock()
		})
	}
}

func (l *Listener) carriesFlight(first []byte) bool {
	key, tail, ok := flightKey(first)
	if !ok {
		return false
	}
	l.relayMu.Lock()
	defer l.relayMu.Unlock()
	return slices.ContainsFunc(l.flights[key], func(h *heldFlight) bool {
		n := min(len(h.tail), len(tail))
		return bytes.Equal(h.tail[:n], tail[:n])
	})
}

func (l *Listener) relayedForUpstreamHost(client net.IP, keys []string) bool {
	return l.guard.fromUpstreamHost(client) && l.relaying(keys)
}

func (l *Listener) pinnedName(host string) bool {
	set := l.set.Load()
	return set != nil && len(set.DNS.PinnedAddresses(host)) > 0
}

func (l *Listener) SetDNSOptions(mark int, timeout time.Duration, v6 bool) {
	l.dnsMark.Store(int64(mark))
	l.dnsTimeout.Store(int64(timeout))
	l.dnsV6.Store(v6)
}

func (l *Listener) dnsServers() ([]dns.Server, *config.SetConfig, bool) {
	set := l.set.Load()
	if set == nil {
		return nil, nil, false
	}
	servers, ok := dns.SetServers(set.DNS.Enabled, set.DNS.TargetDNS, set.DNS.DoHURL, set.DNS.Upstreams)
	for i := range servers {
		servers[i].Mark, servers[i].Timeout = int(l.dnsMark.Load()), time.Duration(l.dnsTimeout.Load())
	}
	return servers, set, ok
}

func (l *Listener) DialNamed(host string, port int) (net.Conn, error) {
	return l.DialNamedBy(host, port, time.Time{})
}

func (l *Listener) DialNamedBy(host string, port int, by time.Time) (net.Conn, error) {
	servers, _, _ := l.dnsServers()
	ctx, cancel := context.WithTimeout(l.ctx, namedDialBudget+2*dns.ServersBudget(servers, time.Duration(l.dnsTimeout.Load())))
	defer cancel()
	onion := isOnionName(host)
	upCtx := ctx
	if !by.IsZero() {
		ctx, cancel = context.WithDeadline(ctx, by)
		defer cancel()
		upCtx = ctx
		if l.FailOpen && !onion {
			upCtx, cancel = context.WithDeadline(ctx, by.Add(-min(failOpenDirectReserve, time.Until(by)/3)))
			defer cancel()
		}
	}
	target, err := l.namedTarget(ctx, host)
	if err != nil {
		return nil, err
	}
	release := l.holdRelay(relayKeys("tcp", port, host, target))
	upstream, err := l.dialUpstreamWithin(upCtx, target, port)
	if err != nil && target == host && !onion && net.ParseIP(host) == nil && socks5.IsConnectRejected(err) {
		if addrs, rerr := l.resolveHost(ctx, host); rerr == nil {
			log.Tracef("tproxy: upstream refused %s:%d on set %q (%v), retrying with %s", host, port, l.SetName, err, addrs[0])
			target = addrs[0]
			nameRelease, addrRelease := release, l.holdRelay(relayKeys("tcp", port, target))
			release = func() {
				addrRelease()
				nameRelease()
			}
			upstream, err = l.dialUpstreamWithin(upCtx, target, port)
		}
	}
	switch {
	case err == nil:
		l.noteUpstreamSuccess()
		setTCPUserTimeout(upstream, failOpenUserTimeout)
		return &heldConn{Conn: upstream, release: release}, nil
	case socks5.IsConnectRejected(err):
		l.noteUpstreamSuccess()
		release()
		log.Tracef("tproxy: upstream of set %q refused %s:%d: %v", l.SetName, target, port, err)
		return nil, err
	}
	release()
	l.noteUpstreamFailure(target, port, err)
	if !l.FailOpen || onion {
		return nil, err
	}
	return l.dialDirect(ctx, host, target, port)
}

func (l *Listener) dialDirect(ctx context.Context, host, target string, port int) (net.Conn, error) {
	addrs := []string{target}
	if net.ParseIP(target) == nil {
		var err error
		if addrs, err = l.namedAddresses(ctx, host); err != nil {
			return nil, err
		}
	}
	dialer := markedDialer(failOpenDirectTimeout, l.Upstream.BypassMark)
	var lastErr error
	for _, addr := range addrs {
		direct, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(addr, strconv.Itoa(port)))
		if err == nil {
			setTCPUserTimeout(direct, failOpenUserTimeout)
			return direct, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}

func isOnionName(host string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSuffix(host, ".")), ".onion")
}

func (l *Listener) namedTarget(ctx context.Context, host string) (string, error) {
	if net.ParseIP(host) != nil || isOnionName(host) || (l.UseDomain && len(l.pinnedAddresses(host)) == 0) {
		return host, nil
	}
	addrs, err := l.namedAddresses(ctx, host)
	if err != nil {
		return "", err
	}
	return addrs[0], nil
}

func (l *Listener) namedAddresses(ctx context.Context, host string) ([]string, error) {
	if pins := l.pinnedAddresses(host); len(pins) > 0 {
		return pins, nil
	}
	return l.resolveHost(ctx, host)
}

func (l *Listener) pinnedAddresses(host string) []string {
	set := l.set.Load()
	if set == nil {
		return nil
	}
	return set.DNS.PinnedAddresses(host)
}

func (l *Listener) resolveHost(ctx context.Context, host string) ([]string, error) {
	servers, set, useSet := l.dnsServers()
	ctx, cancel := context.WithTimeout(ctx, dns.ServersBudget(servers, time.Duration(l.dnsTimeout.Load()))+time.Second)
	defer cancel()
	strict := set != nil && set.DNS.Strict
	ips, err := dns.LookupWithFallback(ctx, setLookup, servers, dns.Options{Life: l.ctx, Strict: strict}, useSet, host, true, l.dnsV6.Load())
	if err != nil {
		return nil, err
	}
	addrs := make([]string, 0, len(ips))
	for _, ip := range ips {
		if ip.To4() != nil {
			addrs = append(addrs, ip.String())
		}
	}
	for _, ip := range ips {
		if ip.To4() == nil {
			addrs = append(addrs, ip.String())
		}
	}
	return addrs, nil
}

var isRouterClient = routerAddrs.has

func (l *Listener) passOnToSet(client net.Conn, origIP net.IP, origPort int, from metrics.Device) (net.Conn, bool) {
	matcher, ok := l.Names.(SetMatcher)
	if !ok || l.peers == nil || l.SetID != config.TelegramBridgeSetID {
		return client, false
	}
	peers := l.peers()
	if !slices.ContainsFunc(peers, l.takesPassOn) {
		return client, false
	}
	sniffed := sniffClient(client, sniffFirstWait, sniffTotalWait, sniffMaxBytes)
	rest := &replayConn{Conn: client, pending: sniffed.prefix}
	clientAddr, _ := client.RemoteAddr().(*net.TCPAddr)
	if clientAddr == nil {
		return rest, false
	}
	routerLocal := isRouterClient(clientAddr.IP)
	name := sni.NormalizeDomain(sniffed.host)
	peer, via := l.passOnPeer(matcher, peers, name, origIP, uint16(origPort), from.MAC, routerLocal, clientAddr.IP)
	if peer == nil {
		return rest, false
	}
	if peer.carriesFlight(sniffed.prefix) {
		log.Debugf("tproxy: set %q keeps %s:%d from %s: it opens with the bytes of a connection set %q is relaying right now, so it is that set's upstream coming back", l.SetName, origIP, origPort, clientAddr.IP, peer.SetName)
		return rest, false
	}
	log.Debugf("tproxy: set %q passes %s:%d on to set %q, which lists its %s", l.SetName, origIP, origPort, peer.SetName, via)
	peer.serve(client, &sniffed)
	return nil, true
}

func (l *Listener) passOnPeer(matcher SetMatcher, peers []*Listener, name string, dst net.IP, dport uint16, srcMAC string, routerLocal bool, sources ...net.IP) (*Listener, string) {
	var clientIP net.IP
	if len(sources) > 0 {
		clientIP = sources[0]
	}
	applies := func(set *config.SetConfig) bool {
		return set.MatchesSourceIP(clientIP) && passOnApplies(set, srcMAC, routerLocal)
	}
	var peer *Listener
	_, viaName := matcher.PassOnSet(name, dst, dport, srcMAC, applies, func(set *config.SetConfig, byName bool) bool {
		peer = l.passOnListener(peers, set, byName)
		return peer != nil
	})
	switch {
	case peer == nil:
		return nil, ""
	case viaName:
		return peer, "name " + name
	default:
		return peer, "address " + dst.String()
	}
}

func (l *Listener) passOnListener(peers []*Listener, set *config.SetConfig, byName bool) *Listener {
	if !passOnEligible(set, byName) {
		return nil
	}
	for _, peer := range peers {
		if peer.SetID == set.Id && l.takesPassOn(peer) {
			return peer
		}
	}
	return nil
}

func (l *Listener) takesPassOn(peer *Listener) bool {
	return peer != nil && peer != l && !peer.MTProtoWS && peer.ctx != nil && peer.ctx.Err() == nil
}

func passOnApplies(set *config.SetConfig, srcMAC string, routerLocal bool) bool {
	if set == nil || !set.Routing.Enabled {
		return true
	}
	if routerLocal {
		return !set.RoutingSourceScoped()
	}
	if anyNonBlank(set.Routing.SourceInterfaces) {
		return false
	}
	return srcMAC != "" || !anyNonBlank(set.Targets.SourceDevices)
}

func anyNonBlank(list []string) bool {
	for _, s := range list {
		if strings.TrimSpace(s) != "" {
			return true
		}
	}
	return false
}

func passOnEligible(set *config.SetConfig, byName bool) bool {
	if set == nil || !set.Enabled || !set.Routing.Enabled || set.Routing.Mode != config.RoutingModeProxy {
		return false
	}
	if config.IsTelegramBridgeSet(set) {
		return false
	}
	return !byName || !set.Targets.DomainOnly
}

type replayConn struct {
	net.Conn
	pending []byte
}

func (c *replayConn) Read(p []byte) (int, error) {
	if len(c.pending) > 0 {
		n := copy(p, c.pending)
		c.pending = c.pending[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}

func (c *replayConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

func (c *replayConn) NetConn() net.Conn {
	return c.Conn
}

type heldConn struct {
	net.Conn
	release func()
	once    sync.Once
}

func (c *heldConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}

func (c *heldConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

func (l *Listener) dialUpstream(host string, port int) (net.Conn, error) {
	return l.dialUpstreamWithin(l.ctx, host, port)
}

func (l *Listener) dialUpstreamWithin(parent context.Context, host string, port int) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	return socks5.DialUpstream(ctx, l.Upstream, host, port)
}

func (l *Listener) upstreamLoop(client, dst *net.TCPAddr) (string, bool) {
	if l.guard == nil || client == nil {
		return "", false
	}
	if l.guard.fromUpstreamHost(client.IP) && l.coversEverything() {
		owner := "host " + client.IP.String()
		l.warnUpstreamLoop(owner)
		return owner, true
	}
	name, pid, ok := l.guard.fromUpstreamProcess(client, dst)
	if !ok {
		return "", false
	}
	owner := fmt.Sprintf("%s, pid %d", name, pid)
	l.warnUpstreamLoop(owner)
	return owner, true
}

func (l *Listener) ownDialUpstream(client net.Conn, dst *net.TCPAddr) *Listener {
	clientAddr, _ := client.RemoteAddr().(*net.TCPAddr)
	if clientAddr == nil || dst == nil || l.peers == nil {
		return nil
	}
	for _, peer := range l.peers() {
		if peer == l || peer.MTProtoWS || !peer.ownDials.Load() || peer.guard == nil {
			continue
		}
		name, pid, ok := peer.guard.fromUpstreamProcess(clientAddr, dst)
		if !ok {
			continue
		}
		owner := fmt.Sprintf("%s, pid %d", name, pid)
		l.ownWarn.Do(func() {
			log.Warnf("tproxy: Telegram over WebSocket catches the connections to Telegram of %s (%s), the upstream of the Telegram set %q; b4 sends them direct, otherwise they would loop back into that upstream. To avoid the extra hop, have the upstream mark its outbound traffic with bits under 0x27fff (in Xray, sockopt.mark 255), or choose a Telegram set routed through an interface",
				peer.upstreamAddr(), owner, peer.SetName)
		})
		log.Tracef("tproxy: %s -> %s on set %q is the connection of %s, the upstream of the Telegram set %q, sent direct", clientAddr, dst, l.SetName, owner, peer.SetName)
		return peer
	}
	return nil
}

func (l *Listener) warnUpstreamLoop(owner string) {
	l.loopWarn.Do(func() {
		log.Warnf("tproxy: set %q catches the connections of its own upstream %s (%s); b4 sends them direct, otherwise they would loop back into the upstream. Narrow the set's targets or mark the upstream's outbound traffic to avoid the extra hop",
			l.SetName, l.upstreamAddr(), owner)
	})
}

func writePrefix(c net.Conn, prefix []byte) error {
	if len(prefix) == 0 {
		return nil
	}
	_ = c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := c.Write(prefix)
	_ = c.SetWriteDeadline(time.Time{})
	return err
}

func (l *Listener) failOpenDirect(client net.Conn, origIP net.IP, origPort int) {
	l.relayDirect(client, net.JoinHostPort(origIP.String(), strconv.Itoa(origPort)), nil)
}

func (l *Listener) relayDirect(client net.Conn, dest string, prefix []byte) {
	l.relayDirectCounted(client, dest, prefix, 10*time.Second)
}

type TelegramDial func(ctx context.Context, dest string) (net.Conn, bool, error)

var telegramDial atomic.Pointer[TelegramDial]

func SetTelegramDial(dial TelegramDial) {
	if dial == nil {
		telegramDial.Store(nil)
		return
	}
	telegramDial.Store(&dial)
}

func (l *Listener) dialDirectRelay(ctx context.Context, dest string, timeout time.Duration) (net.Conn, error) {
	if l.MTProtoWS {
		if dial := telegramDial.Load(); dial != nil {
			if conn, handled, err := (*dial)(ctx, dest); handled {
				return conn, err
			}
		}
	}
	dialer := markedDialer(timeout, l.Upstream.BypassMark)
	return dialer.DialContext(ctx, "tcp", dest)
}

func (l *Listener) relayDirectCounted(client net.Conn, dest string, prefix []byte, timeout time.Duration) (bool, int64) {
	ctx, cancel := context.WithTimeout(l.ctx, timeout)
	direct, err := l.dialDirectRelay(ctx, dest, timeout)
	cancel()
	if err != nil {
		log.Tracef("tproxy: direct dial to %s on set %q failed: %v", dest, l.SetName, err)
		return false, 0
	}
	defer direct.Close()
	if err := writePrefix(direct, prefix); err != nil {
		log.Tracef("tproxy: replaying %d sniffed bytes to %s on set %q failed: %v", len(prefix), dest, l.SetName, err)
		return true, 0
	}
	setTCPUserTimeout(client, failOpenUserTimeout)
	setTCPUserTimeout(direct, failOpenUserTimeout)
	counted := &countingConn{Conn: direct}
	pipe(client, counted)
	return true, counted.received.Load()
}

func pipe(a, b net.Conn) {
	_ = socks5.Relay(a, b)
}

type countingConn struct {
	net.Conn
	received atomic.Int64
}

func (c *countingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.received.Add(int64(n))
	}
	return n, err
}

func (c *countingConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}
