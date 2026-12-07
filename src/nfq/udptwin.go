package nfq

import (
	"encoding/binary"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/quic"
	"github.com/daniellavrushin/b4/sock"
	"github.com/daniellavrushin/b4/tables"
)

const (
	maxUDPTwinEntries  = 10000
	udpTwinFlowTTL     = 30 * time.Second
	udpTwinClashWindow = 250 * time.Millisecond
)

var (
	udpTwinKernelDrops = tables.KernelDropsHeldTwin
	udpTwinNow         = time.Now
)

type udpTwinFlow struct {
	confirmedAt time.Time
	lastSeen    time.Time
}

type udpTwinCache struct {
	mu    sync.RWMutex
	flows map[string]*udpTwinFlow
}

func newUDPTwinCache() *udpTwinCache {
	return &udpTwinCache{flows: make(map[string]*udpTwinFlow)}
}

func (c *udpTwinCache) InClashWindow(connKey string, now time.Time) bool {
	if c == nil || connKey == "" {
		return false
	}
	c.mu.RLock()
	flow := c.flows[connKey]
	if flow == nil {
		c.mu.RUnlock()
		return false
	}
	expired := now.Sub(flow.lastSeen) > udpTwinFlowTTL
	age := now.Sub(flow.confirmedAt)
	inWindow := !expired && age >= 0 && age < udpTwinClashWindow
	c.mu.RUnlock()
	if inWindow {
		c.mu.Lock()
		if current := c.flows[connKey]; current == flow && now.After(current.lastSeen) {
			current.lastSeen = now
		}
		c.mu.Unlock()
	}
	return inWindow
}

func (c *udpTwinCache) NoteConfirmed(connKey string, now time.Time) {
	if c == nil || connKey == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, ok := c.flows[connKey]; ok && now.Sub(existing.lastSeen) <= udpTwinFlowTTL {
		if now.After(existing.lastSeen) {
			existing.lastSeen = now
		}
		return
	}
	if _, ok := c.flows[connKey]; !ok && len(c.flows) >= maxUDPTwinEntries {
		c.evictLocked(now)
	}
	c.flows[connKey] = &udpTwinFlow{confirmedAt: now, lastSeen: now}
}

func (c *udpTwinCache) Forget(connKey string) {
	if c == nil || connKey == "" {
		return
	}
	c.mu.RLock()
	_, exists := c.flows[connKey]
	c.mu.RUnlock()
	if !exists {
		return
	}
	c.mu.Lock()
	delete(c.flows, connKey)
	c.mu.Unlock()
}

func (c *udpTwinCache) Cleanup(now time.Time) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.flows {
		if now.Sub(v.lastSeen) > udpTwinFlowTTL {
			delete(c.flows, k)
		}
	}
}

func (c *udpTwinCache) evictLocked(now time.Time) {
	var oldestKey string
	var oldestAt time.Time
	for k, v := range c.flows {
		if now.Sub(v.lastSeen) > udpTwinFlowTTL {
			delete(c.flows, k)
		} else if oldestKey == "" || v.lastSeen.Before(oldestAt) {
			oldestKey = k
			oldestAt = v.lastSeen
		}
	}
	if len(c.flows) >= maxUDPTwinEntries && oldestKey != "" {
		delete(c.flows, oldestKey)
	}
}

func (w *Worker) udpTwinLeavesElsewhere(vc *verdictCtx, pkt *pktInfo, cfg *config.Config) bool {
	if vc.tunnel != "" || vc.outDev == 0 {
		return true
	}
	oif, ok := injectRouteOIF(pkt.dst, uint32(injectorMark(cfg)), vc.outDev)
	return !ok || oif != vc.outDev
}

func (w *Worker) tracksUDPTwins(vc *verdictCtx, pkt *pktInfo, cfg *config.Config) bool {
	if !udpTwinKernelDrops() {
		return false
	}
	if vc == nil || vc.tunEntry || vc.q == nil || vc.selfDialed || vc.selfDial {
		return false
	}
	if !vc.hooked || (vc.hook != nfHookPostRouting && vc.hook != nfHookLocalOut) {
		return false
	}
	if w.udpTwins == nil || w.sock == nil || cfg == nil || cfg.Queue.Mark == 0 {
		return false
	}
	if pkt == nil || (pkt.ver != IPv4 && pkt.ver != IPv6) {
		return false
	}
	return pkt.ver != IPv6 || w.sock.IPv6Ready()
}

func udpDatagramPayload(pkt *pktInfo) []byte {
	if pkt.ihl < 0 || len(pkt.raw) < pkt.ihl+UDPHeaderLen {
		return nil
	}
	udp := pkt.raw[pkt.ihl:]
	udpLen := int(binary.BigEndian.Uint16(udp[4:6]))
	if udpLen < UDPHeaderLen || udpLen > len(udp) {
		return nil
	}
	return udp[UDPHeaderLen:udpLen]
}

func (w *Worker) acceptUDP(vc *verdictCtx, pkt *pktInfo, cfg *config.Config, connKey string) int {
	payload := udpDatagramPayload(pkt)
	if !quic.LooksLikeVersionedLongHeader(payload) || !w.tracksUDPTwins(vc, pkt, cfg) {
		return vc.accept()
	}
	now := udpTwinNow()
	if !w.udpTwins.InClashWindow(connKey, now) {
		ret := vc.accept()
		w.udpTwins.NoteConfirmed(connKey, now)
		return ret
	}
	rebuilt := sock.ReplaceUDPPayload(pkt.raw, pkt.ihl, payload)
	if rebuilt == nil || w.udpTwinLeavesElsewhere(vc, pkt, cfg) {
		return vc.accept()
	}
	var err error
	if pkt.ver == IPv4 {
		err = w.sock.SendIPv4(rebuilt, pkt.dst)
	} else {
		err = w.sock.SendIPv6(rebuilt, pkt.dst)
	}
	if err != nil {
		return vc.accept()
	}
	vc.drop()
	return 0
}
