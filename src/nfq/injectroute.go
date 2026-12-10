package nfq

import (
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
)

const (
	injectRouteTTL      = 5 * time.Second
	injectRouteRecheck  = time.Second
	injectRouteCacheMax = 4096
	injectRouteSlotsMax = 4
	injectRouteTimeout  = 250 * time.Millisecond
	sourceRouteTTL      = 30 * time.Second
)

type injectRouteKey struct {
	dst  [16]byte
	mark uint32
}

type injectRouteEntry struct {
	oif     uint32
	ok      bool
	at      time.Time
	against uint32
}

type injectRouteFlight struct {
	done  chan struct{}
	until time.Time
	oif   uint32
	ok    bool
}

var (
	rerouteCheckAll atomic.Bool

	injectRouteMu       sync.Mutex
	injectRouteCache    = make(map[injectRouteKey]injectRouteEntry)
	injectRouteInflight = make(map[injectRouteKey]*injectRouteFlight)
	injectRouteSlots    = make(chan struct{}, injectRouteSlotsMax)
	injectRouteLookup   = netlinkRouteOIF
	injectRouteWait     = injectRouteTimeout

	sourceRouteCache    = make(map[[16]byte]injectRouteEntry)
	sourceRouteInflight = make(map[[16]byte]*injectRouteFlight)

	injectRouteConnMu sync.Mutex
	injectRouteConn   *netlink.Conn

	RouteMarksFunc func(iface string) []uint32
)

func SetRerouteCheckAll(on bool) {
	rerouteCheckAll.Store(on)
}

func (e injectRouteEntry) servesFor(outDev uint32, now time.Time) bool {
	age := now.Sub(e.at)
	if age >= injectRouteTTL {
		return false
	}
	return !e.ok || e.oif == outDev || (e.against == outDev && age < injectRouteRecheck)
}

func injectRouteOIF(dst net.IP, mark, outDev uint32) (uint32, bool) {
	var key injectRouteKey
	copy(key.dst[:], dst.To16())
	key.mark = mark

	injectRouteMu.Lock()
	if e, had := injectRouteCache[key]; had && e.servesFor(outDev, time.Now()) {
		injectRouteMu.Unlock()
		return e.oif, e.ok
	}
	f, running := injectRouteInflight[key]
	if !running {
		select {
		case injectRouteSlots <- struct{}{}:
		default:
			injectRouteMu.Unlock()
			return 0, false
		}
		f = &injectRouteFlight{done: make(chan struct{}), until: time.Now().Add(injectRouteWait)}
		injectRouteInflight[key] = f
		go injectRouteResolve(key, f, append(net.IP(nil), dst...), mark, outDev)
	}
	injectRouteMu.Unlock()
	return f.wait()
}

func (f *injectRouteFlight) wait() (uint32, bool) {
	left := time.Until(f.until)
	if left <= 0 {
		select {
		case <-f.done:
			return f.oif, f.ok
		default:
			return 0, false
		}
	}
	t := time.NewTimer(left)
	defer t.Stop()
	select {
	case <-f.done:
		return f.oif, f.ok
	case <-t.C:
		return 0, false
	}
}

func (e injectRouteEntry) servesSource(now time.Time) bool {
	age := now.Sub(e.at)
	if e.ok && e.oif != 0 {
		return age < sourceRouteTTL
	}
	return age < injectRouteRecheck
}

func sourceRouteOIF(src net.IP) (uint32, bool) {
	var key [16]byte
	copy(key[:], src.To16())

	injectRouteMu.Lock()
	if e, had := sourceRouteCache[key]; had && e.servesSource(time.Now()) {
		injectRouteMu.Unlock()
		return e.oif, e.ok
	}
	f, running := sourceRouteInflight[key]
	if !running {
		select {
		case injectRouteSlots <- struct{}{}:
		default:
			injectRouteMu.Unlock()
			return 0, false
		}
		f = &injectRouteFlight{done: make(chan struct{}), until: time.Now().Add(injectRouteWait)}
		sourceRouteInflight[key] = f
		go sourceRouteResolve(key, f, append(net.IP(nil), src...))
	}
	injectRouteMu.Unlock()
	return f.wait()
}

func sourceRouteResolve(key [16]byte, f *injectRouteFlight, src net.IP) {
	defer func() { <-injectRouteSlots }()
	oif, ok := injectRouteLookup(src, 0)
	injectRouteMu.Lock()
	if len(sourceRouteCache) >= injectRouteCacheMax {
		sourceRouteCache = make(map[[16]byte]injectRouteEntry)
	}
	sourceRouteCache[key] = injectRouteEntry{oif: oif, ok: ok, at: time.Now()}
	delete(sourceRouteInflight, key)
	injectRouteMu.Unlock()
	f.oif, f.ok = oif, ok
	close(f.done)
}

func injectRouteResolve(key injectRouteKey, f *injectRouteFlight, dst net.IP, mark, outDev uint32) {
	defer func() { <-injectRouteSlots }()
	oif, ok := injectRouteLookup(dst, mark)
	injectRouteMu.Lock()
	if len(injectRouteCache) >= injectRouteCacheMax {
		injectRouteCache = make(map[injectRouteKey]injectRouteEntry)
	}
	injectRouteCache[key] = injectRouteEntry{oif: oif, ok: ok, at: time.Now(), against: outDev}
	delete(injectRouteInflight, key)
	injectRouteMu.Unlock()
	f.oif, f.ok = oif, ok
	close(f.done)
}

func injectRouteRequest(dst net.IP, mark uint32) ([]byte, bool) {
	family, addr, bits := uint8(unix.AF_INET), dst.To4(), uint8(32)
	if addr == nil {
		family, addr, bits = uint8(unix.AF_INET6), dst.To16(), uint8(128)
	}
	if addr == nil {
		return nil, false
	}

	ae := netlink.NewAttributeEncoder()
	ae.Bytes(unix.RTA_DST, addr)
	ae.Uint32(unix.RTA_MARK, mark)
	attrs, err := ae.Encode()
	if err != nil {
		return nil, false
	}

	req := make([]byte, unix.SizeofRtMsg, unix.SizeofRtMsg+len(attrs))
	req[0] = family
	req[1] = bits
	return append(req, attrs...), true
}

func routeReplyOIF(msgs []netlink.Message) (uint32, bool) {
	for _, m := range msgs {
		if len(m.Data) < unix.SizeofRtMsg {
			continue
		}
		ad, err := netlink.NewAttributeDecoder(m.Data[unix.SizeofRtMsg:])
		if err != nil {
			continue
		}
		var oif uint32
		for ad.Next() {
			if ad.Type() == unix.RTA_OIF {
				oif = ad.Uint32()
			}
		}
		if ad.Err() == nil && oif != 0 {
			return oif, true
		}
	}
	return 0, false
}

func routeRefused(errno unix.Errno) bool {
	return errno == unix.ENETUNREACH || errno == unix.EHOSTUNREACH || errno == unix.EACCES || errno == unix.EINVAL
}

func netlinkRouteOIF(dst net.IP, mark uint32) (uint32, bool) {
	req, ok := injectRouteRequest(dst, mark)
	if !ok {
		return 0, false
	}

	injectRouteConnMu.Lock()
	defer injectRouteConnMu.Unlock()
	if injectRouteConn == nil {
		c, err := netlink.Dial(unix.NETLINK_ROUTE, nil)
		if err != nil {
			return 0, false
		}
		injectRouteConn = c
	}
	c := injectRouteConn
	if err := c.SetDeadline(time.Now().Add(injectRouteTimeout)); err != nil {
		_ = c.Close()
		injectRouteConn = nil
		return 0, false
	}
	msgs, err := c.Execute(netlink.Message{
		Header: netlink.Header{Type: unix.RTM_GETROUTE, Flags: netlink.Request},
		Data:   req,
	})
	if err != nil {
		var errno unix.Errno
		if !errors.As(err, &errno) {
			_ = c.Close()
			injectRouteConn = nil
			return 0, false
		}
		return 0, dst.To4() != nil && routeRefused(errno)
	}
	return routeReplyOIF(msgs)
}

func setRoutesWith(iface string, bits uint32) bool {
	if RouteMarksFunc == nil || bits == 0 {
		return false
	}
	for _, m := range RouteMarksFunc(iface) {
		if m&config.PerSetRouteMarkBits == bits {
			return true
		}
	}
	return false
}

func (w *Worker) reroutedEgress(vc *verdictCtx, pkt *pktInfo, cfg *config.Config) string {
	if vc.rerouteChecked {
		return vc.rerouted
	}
	vc.rerouteChecked = true
	if vc.foreignMark == 0 || vc.outDev == 0 || cfg.Queue.IsDiscovery {
		return ""
	}
	mark := uint32(cfg.MainInjectedMark())
	if (!rerouteCheckAll.Load() || cfg.System.Tables.SkipSetup) && vc.foreignMark&mark != mark {
		return ""
	}
	if vc.foreignMark == uint32(cfg.DiscoveryFlowMark()) || vc.foreignMark == uint32(cfg.DiscoveryInjectedMark()) {
		return ""
	}
	name := getIfaceName(vc.outDev)
	if name == "" {
		return ""
	}
	lookup := uint32(injectorMark(cfg))
	if bits := vc.foreignMark & config.PerSetRouteMarkBits; setRoutesWith(name, bits) {
		lookup = lookup&^config.PerSetRouteMarkBits | bits
	}
	oif, ok := injectRouteOIF(pkt.dst, lookup, vc.outDev)
	if !ok || oif == vc.outDev {
		return ""
	}
	if oif == 0 {
		log.Tracef("NFQ: %s with mark 0x%x leaves by %s, b4's own packets have no route there: handing the connection off", pkt.dstStr, vc.foreignMark, name)
	} else {
		log.Tracef("NFQ: %s with mark 0x%x leaves by %s, b4's own packets would leave by %s: handing the connection off", pkt.dstStr, vc.foreignMark, name, getIfaceName(oif))
	}
	vc.rerouted = name
	return name
}

func foreignQueueMark(vc *verdictCtx, cfg *config.Config) bool {
	if vc.foreignMark == 0 || vc.outDev == 0 || cfg.Queue.IsDiscovery {
		return false
	}
	mark := uint32(cfg.MainInjectedMark())
	return vc.foreignMark&mark == mark &&
		vc.foreignMark != uint32(cfg.DiscoveryFlowMark()) && vc.foreignMark != uint32(cfg.DiscoveryInjectedMark())
}

func (w *Worker) interfaceSetRoutesElsewhere(vc *verdictCtx, pkt *pktInfo, cfg *config.Config, matched *config.SetConfig) string {
	name := getIfaceName(vc.outDev)
	if name == "" {
		return ""
	}
	for _, s := range cfg.Sets {
		if s == nil || !s.Enabled || !s.RoutesAddressesToInterface() || (s.RoutesEscalations() && (matched == nil || s.Id != matched.Id)) || s.Routing.EgressInterface == name {
			continue
		}
		log.Tracef("NFQ: %s with mark 0x%x leaves by %s, while set %s sends the packets b4 injects to its addresses through %s: handing the connection off", pkt.dstStr, vc.foreignMark, name, s.Name, s.Routing.EgressInterface)
		vc.rerouted = name
		return name
	}
	return ""
}

func (w *Worker) handsOffEgress(vc *verdictCtx, pkt *pktInfo, cfg *config.Config, set *config.SetConfig) bool {
	if set.Routing.Enabled && !set.RoutesToInterface() {
		return false
	}
	if foreignQueueMark(vc, cfg) {
		if w.interfaceSetRoutesElsewhere(vc, pkt, cfg, set) != "" {
			return true
		}
	} else if set.RoutesAddressesToInterface() {
		return false
	}
	return vc.tunnel != "" || w.reroutedEgress(vc, pkt, cfg) != ""
}

func (w *Worker) leavesByAnotherRoute(vc *verdictCtx, pkt *pktInfo, cfg *config.Config) bool {
	if foreignQueueMark(vc, cfg) && w.interfaceSetRoutesElsewhere(vc, pkt, cfg, nil) != "" {
		return true
	}
	return vc.tunnel != "" || w.reroutedEgress(vc, pkt, cfg) != ""
}

func (vc *verdictCtx) handOffReason() string {
	if vc.tunnel != "" {
		return "tunnel->" + vc.tunnel
	}
	if vc.rerouted != "" {
		return "reroute->" + vc.rerouted
	}
	return ""
}

func (vc *verdictCtx) handOffIface() string {
	if vc.tunnel != "" {
		return vc.tunnel
	}
	return vc.rerouted
}

func (vc *verdictCtx) carriedBy(set *config.SetConfig) bool {
	return set != nil && set.RoutesAddressesToInterface() && set.Routing.EgressInterface == vc.handOffIface()
}

func (vc *verdictCtx) carrier(set, listed, early *config.SetConfig) *config.SetConfig {
	switch {
	case vc.carriedBy(set):
		return set
	case vc.carriedBy(listed):
		return listed
	case vc.carriedBy(early):
		return early
	}
	return set
}

func handOffLabel(vc *verdictCtx, set *config.SetConfig, routed, foreign bool) string {
	if foreign {
		if iface := vc.handOffIface(); iface != "" && (!routed || iface != set.Routing.EgressInterface) {
			return vc.handOffReason()
		}
	}
	if routed {
		return "routed->" + set.Routing.EgressInterface
	}
	return ""
}
