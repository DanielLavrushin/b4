package nfq

import (
	"fmt"
	"math/rand"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/iphealth"
	"github.com/daniellavrushin/b4/sni"
)

type connInfo struct {
	bytesIn       uint64
	threshold     uint64
	set           *config.SetConfig
	lastSeen      time.Time
	serverTTL     uint8
	ttlRecorded   bool
	responseSeen  bool
	rstCount      int
	serverHasOpts bool
	established   bool
	telegram      bool
}

type tlsInfo struct {
	collectedPinned bool
	host            string
	tlsVersion      uint16
	helloSeq        uint32
	gateSeq         uint32
	helloLen        uint32
	helloID         uint64
	namedAt         time.Time
	gen             uint64
	lastSeen        time.Time
	decidedBy       *sni.SuffixSet
	decidedMac      string
	set             *config.SetConfig
	priorSet        string
	heldBy          string
	refused         string
	laned           bool
}

type tlsInfoCache struct {
	mu      sync.RWMutex
	conns   map[string]*tlsInfo
	current *sni.SuffixSet
	gen     uint64
	pinned  atomic.Bool
}

const maxTLSCacheEntries = 20000

func (c *tlsInfoCache) Store(connKey string, host string, tlsVersion uint16, helloSeq uint32, helloID uint64, helloLen uint32) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.conns) >= maxTLSCacheEntries {
		now := time.Now()
		var oldestKey string
		var oldestTime time.Time
		for k, v := range c.conns {
			if now.Sub(v.lastSeen) > 120*time.Second {
				delete(c.conns, k)
			} else if oldestTime.IsZero() || v.lastSeen.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.lastSeen
			}
		}
		if len(c.conns) >= maxTLSCacheEntries && oldestKey != "" {
			delete(c.conns, oldestKey)
		}
	}

	now := time.Now()
	namedAt, refused := now, ""
	if prev, exists := c.conns[connKey]; exists {
		sameHello := prev.helloSeq == helloSeq && prev.helloID == helloID
		if sameHello {
			namedAt = prev.namedAt
		}
		if sameHello || prev.tlsVersion == tlsVersion {
			refused = prev.refused
		}
	}

	c.gen++
	c.conns[connKey] = &tlsInfo{
		host:       host,
		tlsVersion: tlsVersion,
		helloSeq:   helloSeq,
		gateSeq:    helloSeq,
		helloLen:   helloLen,
		helloID:    helloID,
		namedAt:    namedAt,
		gen:        c.gen,
		refused:    refused,
		lastSeen:   now,
	}
	return c.gen
}

func (c *tlsInfoCache) Lookup(connKey string) (string, uint16, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	info, exists := c.conns[connKey]
	if !exists {
		return "", 0, false
	}
	return info.host, info.tlsVersion, true
}

func (c *tlsInfoCache) MoveHello(connKey string, seq, helloLen uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()

	info, exists := c.conns[connKey]
	if !exists || info.helloLen == 0 || seq-info.gateSeq < info.helloLen {
		return
	}
	info.gateSeq, info.helloLen, info.laned = seq, helloLen, false
}

func (c *tlsInfoCache) PastHello(connKey string, seq uint32) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	info, exists := c.conns[connKey]
	return exists && info.helloLen > 0 && seq-info.gateSeq >= info.helloLen
}

func (c *tlsInfoCache) InsideHello(connKey string, seq uint32) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	info, exists := c.conns[connKey]
	return exists && insideHello(info, seq)
}

func insideHello(info *tlsInfo, seq uint32) bool {
	return info.helloLen > 0 && seq-info.gateSeq < info.helloLen
}

func continuesHello(info *tlsInfo, seq uint32) bool {
	return seq != info.gateSeq && insideHello(info, seq)
}

func (c *tlsInfoCache) ContinuesHello(connKey string, seq uint32) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	info, exists := c.conns[connKey]
	return exists && continuesHello(info, seq)
}

func (c *tlsInfoCache) MarkLaned(connKey string, seq uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if info, exists := c.conns[connKey]; exists && insideHello(info, seq) {
		info.laned = true
	}
}

func (c *tlsInfoCache) LanedContinuation(connKey string, seq uint32) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	info, exists := c.conns[connKey]
	return exists && info.laned && continuesHello(info, seq)
}

func (c *tlsInfoCache) HelloAt(connKey string, seq uint32, helloID uint64) (tlsInfo, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	info, exists := c.conns[connKey]
	if !exists || helloID == 0 || info.helloSeq != seq || info.helloID != helloID {
		return tlsInfo{}, false
	}
	return *info, true
}

func (c *tlsInfoCache) Decision(connKey string) (tlsInfo, bool) {
	c.mu.RLock()
	info, exists := c.conns[connKey]
	if !exists {
		c.mu.RUnlock()
		return tlsInfo{}, false
	}
	decision := *info
	now := time.Now()
	stale := now.Sub(info.lastSeen) > time.Second
	c.mu.RUnlock()

	if stale {
		c.mu.Lock()
		if info, exists := c.conns[connKey]; exists {
			info.lastSeen = now
		}
		c.mu.Unlock()
	}
	return decision, true
}

func (c *tlsInfoCache) Decide(connKey string, gen uint64, matcher *sni.SuffixSet, srcMac string, set *config.SetConfig) {
	c.DecideHeld(connKey, gen, matcher, srcMac, set, false, nil)
}

func (c *tlsInfoCache) DecideHeld(connKey string, gen uint64, matcher *sni.SuffixSet, srcMac string, set *config.SetConfig, held bool, prior *config.SetConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.current != nil && !c.current.SameConnectionPolicy(matcher) {
		return
	}
	if info, exists := c.conns[connKey]; exists && info.gen == gen {
		info.decidedBy = matcher
		info.decidedMac = srcMac
		info.set = set
		info.priorSet = ""
		if set == nil && prior != nil {
			info.priorSet = prior.Id
		}
		info.heldBy = ""
		if held && set != nil {
			info.heldBy = set.Id
		}
	}
}

func (c *tlsInfoCache) RecordPrior(connKey string, gen uint64, matcher *sni.SuffixSet, prior *config.SetConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if info, exists := c.conns[connKey]; exists && info.gen == gen && matcher.SameConnectionPolicy(info.decidedBy) && info.set == nil {
		info.priorSet = ""
		if prior != nil {
			info.priorSet = prior.Id
		}
	}
}

func (c *tlsInfoCache) Refuse(connKey string, gen uint64, setID string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if info, exists := c.conns[connKey]; exists && info.gen == gen {
		info.refused = setID
	}
}

func (c *tlsInfoCache) Refuses(connKey, setID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()

	info, exists := c.conns[connKey]
	return exists && info.refused != "" && info.refused == setID
}

func (c *tlsInfoCache) ForgetDecisions(current *sni.SuffixSet) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.current = current
	c.pinned.Store(false)
	for _, info := range c.conns {
		info.decidedBy = nil
		info.collectedPinned = false
		info.set = nil
		info.priorSet = ""
		info.refused = ""
	}
}

func (c *tlsInfoCache) DropOtherConnection(connKey string, firstSeq uint32) bool {
	sameConnection := func(info *tlsInfo) bool {
		return info.helloSeq-firstSeq <= maxPendingHelloRecord
	}

	c.mu.RLock()
	info, exists := c.conns[connKey]
	keep := !exists || sameConnection(info)
	c.mu.RUnlock()
	if keep {
		return false
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if info, exists := c.conns[connKey]; exists && !sameConnection(info) {
		delete(c.conns, connKey)
		return true
	}
	return false
}

func (c *tlsInfoCache) Cleanup() {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for k, v := range c.conns {
		if now.Sub(v.lastSeen) > 120*time.Second {
			delete(c.conns, k)
		}
	}
}

type connStateTracker struct {
	mu      sync.RWMutex
	conns   map[string]*connInfo
	synAcks map[string]earlySynAck
}

type earlySynAck struct {
	ttl     uint8
	hasOpts bool
	at      time.Time
}

const (
	maxConnStateEntries = 10000
	maxEarlySynAcks     = 4096
	earlySynAckTTL      = 5 * time.Second
)

type ipBlockEntry struct {
	firstSeen   time.Time
	retransmits int
	rstSent     bool
	host        string
	ack         uint32
}

type IPBlockCache interface {
	IsBlocked(dstIPPort string) bool
	AddBlocked(dstIPPort string)
}

type destStateTracker struct {
	mu               sync.RWMutex
	conns            map[string]*ipBlockEntry
	blocked          map[string]time.Time
	escalations      map[string]*escalationEntry
	rstKills         map[string]*failEntry
	dnsFails         map[string]*failEntry
	watchMu          sync.RWMutex
	watches          map[string]*helloWatch
	replyWatches     map[string]*helloWatch
	watchGen         uint64
	collectHistory   collectedHistory
	collectDeadlines collectedDeadlineHeap
	collectRuns      map[string]collectRun
	collectPooled    map[string]bool
	collectAnswered  map[string]bool
	historyFullNoted bool
	runsFullNoted    bool
	collectWake      chan struct{}
	watching         atomic.Int32
	collectWatching  atomic.Int32
	collectRecorded  atomic.Int32

	closingFakesNoted map[string]string
}

type escalationEntry struct {
	setId    string
	setAt    time.Time
	hops     int
	ttl      time.Duration
	reason   string
	routedAt time.Time
	dscpAt   time.Time
	capLogAt time.Time
	routed   []net.IP
	routedOn time.Time
}

const (
	maxRoutedPerEscalation = 32
	routedRetryInterval    = 30 * time.Second
)

type failEntry struct {
	count   int
	firstAt time.Time
	window  time.Duration
}

const maxIPBlockEntries = 10000
const maxIPBlockCacheEntries = 5000
const maxEscalationCacheEntries = 5000
const maxRSTKillEntries = 5000

const RSTKillThreshold = config.DefaultEscalateRstThreshold
const RSTKillWindow = config.DefaultEscalateRstWindowSec * time.Second

const DNSFailThreshold = config.DefaultEscalateDNSThreshold
const DNSFailWindow = 120 * time.Second

const EscalationTTL = config.DefaultEscalateTTLSec * time.Second

const MaxEscalationHops = 8

const escalationCapLogInterval = time.Minute

func (t *destStateTracker) RecordClientHello(connKey, host string, ack uint32) (int, time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if len(t.conns) >= maxIPBlockEntries {
		now := time.Now()
		for k, v := range t.conns {
			if now.Sub(v.firstSeen) > 120*time.Second {
				delete(t.conns, k)
			}
		}
	}

	entry, exists := t.conns[connKey]
	if !exists || entry.ack != ack {
		entry = &ipBlockEntry{
			firstSeen: time.Now(),
			host:      host,
			ack:       ack,
		}
		t.conns[connKey] = entry
	}
	entry.retransmits++
	return entry.retransmits, entry.firstSeen
}

func (t *destStateTracker) ClearClientHellos(connKey string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.conns, connKey)
}

func (t *destStateTracker) HasRSTSent(connKey string) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if entry, ok := t.conns[connKey]; ok {
		return entry.rstSent
	}
	return false
}

func (t *destStateTracker) MarkRSTSent(connKey string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if entry, ok := t.conns[connKey]; ok {
		entry.rstSent = true
	}
}

func (t *destStateTracker) ForgetConnection(connKey string) {
	if t == nil {
		return
	}
	t.Unwatch(connKey)
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.conns, connKey)
}

func (t *destStateTracker) IsBlocked(dstIPPort string) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	_, ok := t.blocked[dstIPPort]
	return ok
}

func (t *destStateTracker) AddBlocked(dstIPPort string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.blocked) >= maxIPBlockCacheEntries {
		now := time.Now()
		for k, v := range t.blocked {
			if now.Sub(v) > 300*time.Second {
				delete(t.blocked, k)
			}
		}
	}
	t.blocked[dstIPPort] = time.Now()
}

func (t *destStateTracker) Unblock(dstIPPort string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.blocked, dstIPPort)
}

func (t *destStateTracker) ResetBlocked() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(t.blocked)
	clear(t.blocked)
	return n
}

func (t *destStateTracker) Cleanup(cacheTTL time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	for k, v := range t.conns {
		if now.Sub(v.firstSeen) > 120*time.Second {
			delete(t.conns, k)
		}
	}
	if cacheTTL > 0 {
		for k, v := range t.blocked {
			if now.Sub(v) > cacheTTL {
				delete(t.blocked, k)
			}
		}
	}
	for k, v := range t.escalations {
		if now.Sub(v.setAt) > v.ttl {
			delete(t.escalations, k)
		}
	}
	for k, v := range t.rstKills {
		if now.Sub(v.firstAt) > v.window {
			delete(t.rstKills, k)
		}
	}
	for k, v := range t.dnsFails {
		if now.Sub(v.firstAt) > v.window {
			delete(t.dnsFails, k)
		}
	}
}

func (t *destStateTracker) GetEscalation(host string) (setId string, hops int, ok bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	e, exists := t.escalations[host]
	if !exists {
		return "", 0, false
	}
	if time.Since(e.setAt) > e.ttl {
		return "", 0, false
	}
	return e.setId, e.hops, true
}

func (t *destStateTracker) GetEscalationReason(host string) string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	e, exists := t.escalations[host]
	if !exists || time.Since(e.setAt) > e.ttl {
		return ""
	}
	return e.reason
}

func (t *destStateTracker) SetEscalation(host, setId, reason string, ttl time.Duration) bool {
	if ttl <= 0 {
		ttl = EscalationTTL
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.escalations) >= maxEscalationCacheEntries {
		now := time.Now()
		var oldestKey string
		var oldestTime time.Time
		for k, v := range t.escalations {
			if now.Sub(v.setAt) > v.ttl {
				delete(t.escalations, k)
			} else if oldestTime.IsZero() || v.setAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.setAt
			}
		}
		if len(t.escalations) >= maxEscalationCacheEntries && oldestKey != "" {
			delete(t.escalations, oldestKey)
		}
	}
	prev := t.escalations[host]
	if prev != nil && time.Since(prev.setAt) > prev.ttl {
		delete(t.escalations, host)
		prev = nil
	}
	hops := 1
	if prev != nil {
		hops = prev.hops + 1
	}
	if hops > MaxEscalationHops {
		return false
	}
	capLogAt := time.Time{}
	if prev != nil {
		capLogAt = prev.capLogAt
	}
	t.escalations[host] = &escalationEntry{
		setId:    setId,
		setAt:    time.Now(),
		hops:     hops,
		ttl:      ttl,
		reason:   reason,
		capLogAt: capLogAt,
	}
	return true
}

func (t *destStateTracker) ShouldLogHopCap(host string) bool {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.escalations[host]
	if e == nil {
		return true
	}
	if !e.capLogAt.IsZero() && now.Sub(e.capLogAt) < escalationCapLogInterval {
		return false
	}
	e.capLogAt = now
	return true
}

func (t *destStateTracker) ShouldRefreshRoute(host string, interval time.Duration) bool {
	return t.shouldRefresh(host, interval, false)
}

func (t *destStateTracker) ShouldRefreshDSCP(host string, interval time.Duration) bool {
	return t.shouldRefresh(host, interval, true)
}

func (t *destStateTracker) shouldRefresh(host string, interval time.Duration, dscp bool) bool {
	if interval <= 0 {
		return false
	}
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.escalations[host]
	if e == nil || now.Sub(e.setAt) > e.ttl {
		return false
	}
	last := &e.routedAt
	if dscp {
		last = &e.dscpAt
	}
	if !last.IsZero() && now.Sub(*last) < interval {
		return false
	}
	*last = now
	if !dscp {
		e.routed, e.routedOn = e.routed[:0], now
	}
	return true
}

func (t *destStateTracker) ShouldRouteAddress(host string, ip net.IP) bool {
	if ip == nil {
		return false
	}
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.escalations[host]
	if e == nil || now.Sub(e.setAt) > e.ttl {
		return false
	}
	if now.Sub(e.routedOn) >= routedRetryInterval {
		e.routed, e.routedOn = e.routed[:0], now
	}
	if containsIP(e.routed, ip) {
		return false
	}
	if len(e.routed) >= maxRoutedPerEscalation {
		e.routed = append(e.routed[:0], e.routed[1:]...)
	}
	e.routed = append(e.routed, append(net.IP(nil), ip...))
	return true
}

func (t *destStateTracker) NoteRoutedAddresses(host string, ips []net.IP) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.escalations[host]
	if e == nil {
		return
	}
	for _, ip := range ips {
		if ip != nil && len(e.routed) < maxRoutedPerEscalation && !containsIP(e.routed, ip) {
			e.routed = append(e.routed, append(net.IP(nil), ip...))
		}
	}
}

func (t *destStateTracker) PruneEscalations(valid func(setId, reason string) bool) {
	if valid == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for host, e := range t.escalations {
		if !valid(e.setId, e.reason) {
			delete(t.escalations, host)
		}
	}
}

func (t *destStateTracker) ForgetRouteRefreshes() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, e := range t.escalations {
		e.routedAt, e.dscpAt, e.routed = time.Time{}, time.Time{}, nil
	}
}

type EscalationSnapshot struct {
	Host      string
	SetId     string
	Hops      int
	SetAt     time.Time
	ExpiresAt time.Time
}

func (t *destStateTracker) ListEscalations() []EscalationSnapshot {
	t.mu.RLock()
	defer t.mu.RUnlock()
	now := time.Now()
	out := make([]EscalationSnapshot, 0, len(t.escalations))
	for host, e := range t.escalations {
		if now.Sub(e.setAt) > e.ttl {
			continue
		}
		out = append(out, EscalationSnapshot{
			Host:      host,
			SetId:     e.setId,
			Hops:      e.hops,
			SetAt:     e.setAt,
			ExpiresAt: e.setAt.Add(e.ttl),
		})
	}
	return out
}

func (t *destStateTracker) ClearEscalation(host string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.escalations, host)
}

func (t *destStateTracker) ResetEscalations() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.escalations = make(map[string]*escalationEntry)
	t.rstKills = make(map[string]*failEntry)
	t.dnsFails = make(map[string]*failEntry)
}

func (t *destStateTracker) RecordRSTKill(host string, threshold int, window time.Duration) bool {
	if threshold <= 0 {
		threshold = RSTKillThreshold
	}
	if window <= 0 {
		window = RSTKillWindow
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.rstKills == nil {
		t.rstKills = make(map[string]*failEntry)
	}
	return recordFailureLocked(t.rstKills, host, threshold, window)
}

func (t *destStateTracker) RecordDNSFailure(host string, threshold int, window time.Duration) bool {
	if threshold <= 0 {
		threshold = DNSFailThreshold
	}
	if window <= 0 {
		window = DNSFailWindow
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.dnsFails == nil {
		t.dnsFails = make(map[string]*failEntry)
	}
	return recordFailureLocked(t.dnsFails, host, threshold, window)
}

func (t *destStateTracker) ClearDNSFailures(host string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.dnsFails, host)
}

func recordFailureLocked(entries map[string]*failEntry, host string, threshold int, window time.Duration) bool {
	now := time.Now()

	if len(entries) >= maxRSTKillEntries {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range entries {
			if now.Sub(v.firstAt) > v.window {
				delete(entries, k)
			} else if oldestTime.IsZero() || v.firstAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.firstAt
			}
		}
		if len(entries) >= maxRSTKillEntries && oldestKey != "" {
			delete(entries, oldestKey)
		}
	}

	entry, exists := entries[host]
	if !exists || now.Sub(entry.firstAt) > entry.window {
		entries[host] = &failEntry{count: 1, firstAt: now, window: window}
		return threshold <= 1
	}
	entry.count++
	if entry.count >= threshold {
		delete(entries, host)
		return true
	}
	return false
}

type runtimeState struct {
	tlsCache     *tlsInfoCache
	wssize       *wsSizeCache
	streams      *streamStartCache
	connState    *connStateTracker
	destState    *destStateTracker
	pendingHello *pendingHelloCache
	hostHints    *hostHintCache
	quicFlows    *quicFlowCache
	voiceFlows   *voiceFlowCache
	udpTwins     *udpTwinCache
	direction    *queueDirectionState
	flowDrops    *flowDropPersistence
	ipHealth     *iphealth.Tracker
	pinHealth    *pinHealth
	pinAliases   *pinAliases
	goodIPs      *iphealth.KnownGood
	bans         *ipBans
	telegram     *telegramFlows
	injector     *flowInjector
}

func newRuntimeState() *runtimeState {
	return &runtimeState{
		injector:     newFlowInjector(),
		telegram:     newTelegramFlows(),
		pendingHello: newPendingHelloCache(),
		wssize:       newWSSizeCache(),
		streams:      newStreamStartCache(),
		hostHints:    newHostHintCache(),
		quicFlows:    newQUICFlowCache(),
		voiceFlows:   newVoiceFlowCache(),
		udpTwins:     newUDPTwinCache(),
		direction:    newQueueDirectionState(time.Now()),
		flowDrops:    newFlowDropPersistence(),
		ipHealth:     iphealth.NewTracker(nil),
		pinHealth:    newPinHealth(nil),
		pinAliases:   newPinAliases(nil),
		goodIPs:      iphealth.NewKnownGood(),
		tlsCache: &tlsInfoCache{
			conns: make(map[string]*tlsInfo),
		},
		connState: &connStateTracker{
			conns: make(map[string]*connInfo),
		},
		destState: &destStateTracker{
			conns:       make(map[string]*ipBlockEntry),
			blocked:     make(map[string]time.Time),
			escalations: make(map[string]*escalationEntry),
			rstKills:    make(map[string]*failEntry),
			dnsFails:    make(map[string]*failEntry),
		},
	}
}

func (t *connStateTracker) RegisterOutgoing(connKey string, set *config.SetConfig, telegram bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if len(t.conns) >= maxConnStateEntries {
		now := time.Now()
		var oldestKey string
		var oldestTime time.Time
		for k, v := range t.conns {
			if now.Sub(v.lastSeen) > 120*time.Second {
				delete(t.conns, k)
			} else if oldestTime.IsZero() || v.lastSeen.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.lastSeen
			}
		}
		if len(t.conns) >= maxConnStateEntries && oldestKey != "" {
			delete(t.conns, oldestKey)
		}
	}

	if existing, ok := t.conns[connKey]; ok {
		existing.set = set
		existing.telegram = existing.telegram || telegram
		existing.lastSeen = time.Now()
	} else {
		info := &connInfo{
			set:      set,
			telegram: telegram,
			lastSeen: time.Now(),
		}
		if seen, ok := t.synAcks[connKey]; ok {
			delete(t.synAcks, connKey)
			if info.lastSeen.Sub(seen.at) < earlySynAckTTL {
				info.responseSeen = true
				info.serverTTL = seen.ttl
				info.ttlRecorded = true
				info.serverHasOpts = seen.hasOpts
			}
		}
		t.conns[connKey] = info
	}
}

func (t *connStateTracker) Release(connKey, setID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if info, ok := t.conns[connKey]; ok && info.set != nil && info.set.Id == setID {
		info.set = nil
	}
}

func (t *connStateTracker) RecordEarlySynAck(clientIP string, clientPort uint16, serverIP string, serverPort uint16, ttl uint8, hasOpts bool) {
	if ttl == 0 {
		return
	}
	outKey := fmt.Sprintf(connKeyFormat, clientIP, clientPort, serverIP, serverPort)
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, registered := t.conns[outKey]; registered {
		return
	}
	if t.synAcks == nil {
		t.synAcks = make(map[string]earlySynAck)
	}
	if _, ok := t.synAcks[outKey]; !ok && len(t.synAcks) >= maxEarlySynAcks {
		t.pruneEarlySynAcksLocked(now)
		for k := range t.synAcks {
			if len(t.synAcks) < maxEarlySynAcks {
				break
			}
			delete(t.synAcks, k)
		}
	}
	t.synAcks[outKey] = earlySynAck{ttl: ttl, hasOpts: hasOpts, at: now}
}

func (t *connStateTracker) pruneEarlySynAcksLocked(now time.Time) {
	for k, v := range t.synAcks {
		if now.Sub(v.at) >= earlySynAckTTL {
			delete(t.synAcks, k)
		}
	}
}

func (t *connStateTracker) RecordServerResponse(clientIP string, clientPort uint16, serverIP string, serverPort uint16, ttl uint8, hasOpts bool) {
	outKey := fmt.Sprintf("%s:%d->%s:%d", clientIP, clientPort, serverIP, serverPort)
	t.mu.Lock()
	defer t.mu.Unlock()
	info, exists := t.conns[outKey]
	if !exists {
		return
	}
	info.responseSeen = true
	if !info.ttlRecorded {
		info.serverTTL = ttl
		info.ttlRecorded = true
	}
	if hasOpts {
		info.serverHasOpts = true
	}
}

func (t *connStateTracker) CheckRST(clientIP string, clientPort uint16, serverIP string, serverPort uint16, rstTTL uint8, rstHasOpts bool, rstHasACK bool, tolerance int) (drop bool, reason string) {
	outKey := fmt.Sprintf("%s:%d->%s:%d", clientIP, clientPort, serverIP, serverPort)
	t.mu.Lock()
	defer t.mu.Unlock()
	info, exists := t.conns[outKey]
	if !exists {
		return false, ""
	}

	info.rstCount++

	if info.rstCount > 1 {
		return true, fmt.Sprintf("multiple RSTs (count=%d)", info.rstCount)
	}

	if !info.responseSeen {
		return true, "RST before any server response"
	}

	if info.serverHasOpts && !rstHasOpts {
		return true, "TCP options stripped (server uses options, RST does not)"
	}

	if info.serverHasOpts && !rstHasACK {
		return true, "bare RST on established connection"
	}

	if info.ttlRecorded {
		delta := int(rstTTL) - int(info.serverTTL)
		if delta < 0 {
			delta = -delta
		}
		if delta > tolerance {
			return true, fmt.Sprintf("TTL mismatch (RST=%d, server=%d, delta=%d)", rstTTL, info.serverTTL, delta)
		}
	}

	return false, ""
}

func (t *connStateTracker) MarkEstablished(connKey string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if info, ok := t.conns[connKey]; ok {
		info.established = true
		info.lastSeen = time.Now()
	}
}

func (t *connStateTracker) ShouldDropOutboundRST(connKey string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	info, ok := t.conns[connKey]
	if !ok {
		return false
	}
	return !info.established
}

func (t *connStateTracker) GetSetForIncoming(clientIP string, clientPort uint16, serverIP string, serverPort uint16) *config.SetConfig {
	set, _ := t.incomingConn(clientIP, clientPort, serverIP, serverPort)
	return set
}

func (t *connStateTracker) incomingConn(clientIP string, clientPort uint16, serverIP string, serverPort uint16) (*config.SetConfig, bool) {
	outKey := fmt.Sprintf("%s:%d->%s:%d", clientIP, clientPort, serverIP, serverPort)

	t.mu.Lock()
	defer t.mu.Unlock()

	info, exists := t.conns[outKey]
	if !exists || info.set == nil {
		return nil, false
	}

	info.lastSeen = time.Now()
	return info.set, info.telegram
}

func (t *connStateTracker) TrackIncomingBytes(clientIP string, clientPort uint16, serverIP string, serverPort uint16, bytes uint64, inc *config.IncomingConfig) bool {
	outKey := fmt.Sprintf("%s:%d->%s:%d", clientIP, clientPort, serverIP, serverPort)

	t.mu.Lock()
	defer t.mu.Unlock()

	info, exists := t.conns[outKey]
	if !exists {
		return false
	}

	if info.threshold == 0 {
		minKB := inc.Min
		maxKB := inc.Max
		if maxKB == 0 || maxKB < minKB {
			maxKB = minKB
		}
		if minKB <= 0 {
			minKB = 14
			maxKB = 14
		}

		if minKB == maxKB {
			info.threshold = uint64(minKB * 1024)
		} else {
			info.threshold = uint64((minKB + rand.Intn(maxKB-minKB+1)) * 1024)
		}
	}

	prevBytes := info.bytesIn
	info.bytesIn += bytes
	info.lastSeen = time.Now()

	if prevBytes < info.threshold && info.bytesIn >= info.threshold {
		info.bytesIn = 0
		info.threshold = 0
		return true
	}

	return false
}

func (t *connStateTracker) Cleanup() {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	for k, v := range t.conns {
		if now.Sub(v.lastSeen) > 120*time.Second {
			delete(t.conns, k)
		}
	}
	t.pruneEarlySynAcksLocked(now)
}

func (c *tlsInfoCache) PublishCollected(matcher *sni.SuffixSet) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.current = matcher
	for _, info := range c.conns {
		if info.decidedBy != nil && matcher.SameConnectionPolicy(info.decidedBy) {
			info.decidedBy = matcher
			info.collectedPinned = true
			c.pinned.Store(true)
		}
	}
}

func (c *tlsInfoCache) HasPinned() bool {
	return c != nil && c.pinned.Load()
}
