package nfq

import (
	"bufio"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daniellavrushin/b4/ctnl"
	"github.com/daniellavrushin/b4/log"
)

const (
	conntrackPath     = "/proc/net/nf_conntrack"
	tunSrcCacheTTL    = 5 * time.Minute
	tunSrcUDPCacheTTL = 30 * time.Second
	tunSrcNegativeTTL = 2 * time.Second
	tunSrcCacheMax    = 4096
	tunSrcFindTimeout = 200 * time.Millisecond
)

var openConntrack = func(path string) (io.ReadCloser, error) {
	return os.Open(path)
}

type tunSrcEntry struct {
	ip      string
	addr    net.IP
	port    uint16
	origin  tunSrcOrigin
	expires time.Time
	syn     bool
	isn     uint32
}

type conntrackFinder interface {
	Find(t ctnl.Tuple, dir ctnl.Direction) (ctnl.Entry, bool, error)
	Close()
}

var (
	conntrackNetlinkAvailable = ctnl.Available
	newConntrackFinder        = func(sockets int) conntrackFinder {
		return ctnl.NewFinder(sockets, tunSrcFindTimeout)
	}
)

type tunSrcResolver struct {
	wanIP  atomic.Value
	path   string
	finder conntrackFinder
	own    localSockets

	mu    sync.Mutex
	cache map[string]tunSrcEntry

	scanMu     sync.Mutex
	scanQueued *conntrackScan
	scanActive *conntrackScan
}

type tunSrcPacket struct {
	ttl    uint8
	answer bool
	syn    bool
	seq    uint32
}

type conntrackKey struct {
	proto string
	wan   string
	sport string
	dst   string
	dport string
}

type conntrackScan struct {
	want map[conntrackKey]conntrackSource
	done chan struct{}
}

type conntrackSource struct {
	addr string
	port uint16
}

type conntrackRow struct {
	proto      string
	origSrc    string
	origSport  string
	origDst    string
	origDport  string
	replyDst   string
	replyDport string
}

func (p tunSrcPacket) opensAnother(e tunSrcEntry) bool {
	return p.syn && !(e.syn && e.isn == p.seq)
}

func dnsAnswerDatagram(udp []byte) bool {
	return len(udp) >= 20 && udp[10]&0x80 != 0
}

func newTunSrcResolver(wanIP string) *tunSrcResolver {
	r := &tunSrcResolver{
		path:  conntrackPath,
		cache: make(map[string]tunSrcEntry),
	}
	r.wanIP.Store(wanIP)
	return r
}

func (r *tunSrcResolver) pickConntrackSource(sockets int) error {
	f, err := openConntrack(r.path)
	if err == nil {
		f.Close()
		return nil
	}
	r.path = ""
	if conntrackNetlinkAvailable() {
		r.finder = newConntrackFinder(sockets)
	}
	return err
}

func (r *tunSrcResolver) close() {
	if r.finder != nil {
		r.finder.Close()
	}
}

func (r *tunSrcResolver) setWAN(wanIP string) {
	if cur, _ := r.wanIP.Load().(string); cur == wanIP {
		return
	}
	r.wanIP.Store(wanIP)
	r.mu.Lock()
	r.cache = make(map[string]tunSrcEntry)
	r.mu.Unlock()
}

func cacheKey(proto uint8, src string, sport, dport uint16, dst string) string {
	var buf [96]byte
	key := append(buf[:0], proto)
	key = append(key, src...)
	key = append(key, '#')
	key = strconv.AppendUint(key, uint64(sport), 10)
	key = append(key, ':')
	key = strconv.AppendUint(key, uint64(dport), 10)
	key = append(key, '@')
	key = append(key, dst...)
	return string(key)
}

type tunSrcOrigin uint8

const (
	tunSrcWire tunSrcOrigin = iota
	tunSrcLAN
	tunSrcRouter
	tunSrcUnknown
)

func (r *tunSrcResolver) resolve(proto uint8, src net.IP, sport uint16, dst net.IP, dport uint16) (net.IP, bool) {
	ip, origin := r.attribute(proto, src, sport, dst, dport)
	return ip, origin == tunSrcLAN
}

func originOf(lan, self string) (net.IP, tunSrcOrigin) {
	switch lan {
	case "":
		return nil, tunSrcUnknown
	case self:
		return nil, tunSrcRouter
	}
	ip := net.ParseIP(lan)
	switch {
	case ip == nil:
		return nil, tunSrcUnknown
	case hostAddress(ip):
		return ip, tunSrcRouter
	}
	return ip, tunSrcLAN
}

func (r *tunSrcResolver) attribute(proto uint8, src net.IP, sport uint16, dst net.IP, dport uint16) (net.IP, tunSrcOrigin) {
	ip, _, origin := r.attributePacket(tunSrcPacket{}, proto, src, sport, dst, dport)
	return ip, origin
}

func (r *tunSrcResolver) attributePacket(seen tunSrcPacket, proto uint8, src net.IP, sport uint16, dst net.IP, dport uint16) (net.IP, uint16, tunSrcOrigin) {
	wan, _ := r.wanIP.Load().(string)
	self := src.String()
	if self != wan && !hostAddress(src) {
		return nil, 0, tunSrcWire
	}
	if seen.answer {
		return nil, 0, tunSrcUnknown
	}

	key := cacheKey(proto, self, sport, dport, dst.String())
	now := time.Now()

	r.mu.Lock()
	if e, ok := r.cache[key]; ok && now.Before(e.expires) && !seen.opensAnother(e) {
		r.mu.Unlock()
		return e.addr, e.port, e.origin
	}
	r.mu.Unlock()

	dstStr := dst.String()
	from := conntrackSource{addr: self, port: sport}
	if !r.own.holds(seen.ttl, proto, src, sport, dst, dport) {
		from = r.lookupConntrack(proto, src, sport, dst, dport)
	}
	if from.addr == dstStr {
		log.Tracef("TUN source: conntrack named the destination %s as the source of %s:%d, ignoring it", dstStr, dstStr, dport)
		from = conntrackSource{}
	}

	ip, origin := originOf(from.addr, self)
	ttl := tunSrcCacheTTL
	switch {
	case origin != tunSrcLAN && (r.path != "" || r.finder != nil):
		ttl = tunSrcNegativeTTL
	case proto == 17:
		ttl = tunSrcUDPCacheTTL
	}
	r.mu.Lock()
	r.pruneLocked(now)
	r.cache[key] = tunSrcEntry{ip: from.addr, addr: ip, port: from.port, origin: origin, expires: now.Add(ttl), syn: seen.syn, isn: seen.seq}
	r.mu.Unlock()

	return ip, from.port, origin
}

func (r *tunSrcResolver) pruneLocked(now time.Time) {
	if len(r.cache) < tunSrcCacheMax {
		return
	}
	for k, e := range r.cache {
		if !now.Before(e.expires) {
			delete(r.cache, k)
		}
	}
	keep := tunSrcCacheMax * 3 / 4
	for k := range r.cache {
		if len(r.cache) <= keep {
			return
		}
		delete(r.cache, k)
	}
}

func (r *tunSrcResolver) addressable(proto uint8, src net.IP, sport uint16, dst net.IP, dport uint16) bool {
	wan, _ := r.wanIP.Load().(string)
	if wan == "" || src.String() != wan {
		return true
	}

	key := cacheKey(proto, wan, sport, dport, dst.String())

	r.mu.Lock()
	e, ok := r.cache[key]
	r.mu.Unlock()

	return ok && time.Now().Before(e.expires) && e.ip != ""
}

func protoName(proto uint8) string {
	switch proto {
	case 6:
		return "tcp"
	case 17:
		return "udp"
	default:
		return ""
	}
}

func (r *tunSrcResolver) lookupConntrack(proto uint8, src net.IP, sport uint16, dst net.IP, dport uint16) conntrackSource {
	switch {
	case r.path != "":
		return r.scanConntrack(proto, src.String(), sport, dst.String(), dport)
	case r.finder != nil:
		return r.findConntrack(proto, src, sport, dst, dport)
	case proto == 17 && dport == 53 && r.own.holdsAnyTTL(proto, src, sport, dst, dport):
		return conntrackSource{addr: src.String(), port: sport}
	}
	return conntrackSource{}
}

func (r *tunSrcResolver) findConntrack(proto uint8, src net.IP, sport uint16, dst net.IP, dport uint16) conntrackSource {
	uplink, ok1 := netip.AddrFromSlice(src.To4())
	server, ok2 := netip.AddrFromSlice(dst.To4())
	if !ok1 || !ok2 {
		return conntrackSource{}
	}
	reply, err := ctnl.NewTuple(proto, netip.AddrPortFrom(server, dport), netip.AddrPortFrom(uplink, sport))
	if err != nil {
		return conntrackSource{}
	}
	e, found, err := r.finder.Find(reply, ctnl.Reply)
	if err != nil {
		log.Tracef("TUN source: conntrack netlink lookup of %s failed: %v", reply, err)
		return conntrackSource{}
	}
	if !found || e.Original.Destination() != reply.Source() {
		return conntrackSource{}
	}
	orig := e.Original.Source()
	return conntrackSource{addr: orig.Addr().String(), port: orig.Port()}
}

func (r *tunSrcResolver) scanConntrack(proto uint8, wan string, sport uint16, dst string, dport uint16) conntrackSource {
	pname := protoName(proto)
	if pname == "" {
		return conntrackSource{}
	}
	key := conntrackKey{proto: pname, wan: wan, sport: strconv.Itoa(int(sport)), dst: dst, dport: strconv.Itoa(int(dport))}

	r.scanMu.Lock()
	scan := r.scanQueued
	if scan == nil {
		scan = &conntrackScan{want: map[conntrackKey]conntrackSource{}, done: make(chan struct{})}
		r.scanQueued = scan
	}
	scan.want[key] = conntrackSource{}
	for {
		select {
		case <-scan.done:
			from := scan.want[key]
			r.scanMu.Unlock()
			return from
		default:
		}
		if r.scanActive == nil {
			r.scanQueued, r.scanActive = nil, scan
			r.scanMu.Unlock()
			r.runScan(scan)
			r.scanMu.Lock()
			continue
		}
		active := r.scanActive.done
		r.scanMu.Unlock()
		<-active
		r.scanMu.Lock()
	}
}

func (r *tunSrcResolver) runScan(scan *conntrackScan) {
	defer func() {
		r.scanMu.Lock()
		r.scanActive = nil
		close(scan.done)
		r.scanMu.Unlock()
	}()
	r.readConntrack(scan.want)
}

func (r *tunSrcResolver) readConntrack(want map[conntrackKey]conntrackSource) {
	f, err := openConntrack(r.path)
	if err != nil {
		return
	}
	defer f.Close()

	needles := make([]string, 0, 1)
	for k := range want {
		if needle := "dst=" + k.wan; !slices.Contains(needles, needle) {
			needles = append(needles, needle)
		}
	}
	left := len(want)

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for left > 0 && sc.Scan() {
		line := sc.Text()
		if !containsAny(line, needles) {
			continue
		}
		row, ok := parseConntrackRow(line)
		if !ok {
			continue
		}
		k := conntrackKey{proto: row.proto, wan: row.replyDst, sport: row.replyDport, dst: row.origDst, dport: row.origDport}
		if from, wanted := want[k]; wanted && from.addr == "" {
			port, _ := strconv.ParseUint(row.origSport, 10, 16)
			want[k] = conntrackSource{addr: row.origSrc, port: uint16(port)}
			left--
		}
	}
}

func containsAny(line string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(line, n) {
			return true
		}
	}
	return false
}

func parseConntrackRow(line string) (conntrackRow, bool) {
	var row conntrackRow
	dstN, sportN, dportN := 0, 0, 0

	for _, tok := range strings.Fields(line) {
		switch {
		case tok == "tcp" || tok == "udp":
			if row.proto == "" && row.origSrc == "" {
				row.proto = tok
			}
		case strings.HasPrefix(tok, "src="):
			if row.origSrc == "" {
				row.origSrc = tok[4:]
			}
		case strings.HasPrefix(tok, "sport="):
			if sportN == 0 {
				row.origSport = tok[6:]
			}
			sportN++
		case strings.HasPrefix(tok, "dst="):
			switch dstN {
			case 0:
				row.origDst = tok[4:]
			case 1:
				row.replyDst = tok[4:]
			}
			dstN++
		case strings.HasPrefix(tok, "dport="):
			switch dportN {
			case 0:
				row.origDport = tok[6:]
			case 1:
				row.replyDport = tok[6:]
			}
			dportN++
		}
	}
	return row, row.proto != "" && row.origSrc != "" && dstN >= 2 && dportN >= 2
}
