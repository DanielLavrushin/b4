package metrics

import (
	"net/netip"
	"strings"
	"sync"

	"github.com/daniellavrushin/b4/config"
)

const (
	flowTableCap  = 16384
	maxSetStates  = 1024
	setUntracked  = uint16(0xFFFF)
	setRingSlots  = 60
	setForgetNs   = 2 * hourNs
	rotateEveryNs = minuteNs
	staleGen      = uint8(0)
)

const (
	flowBlocked uint8 = 1 << iota
	flowNamed
)

type flowEntry struct {
	minSeq uint32
	tenSeq uint32
	born   uint32
	set    uint16
	flags  uint8
	gen    uint8
}

type flowSeen struct {
	fresh   bool
	blocked bool
	named   bool
	unnamed bool
	dropped bool
	born    uint32
	set     uint16
}

type setSlot struct {
	seq uint32
	n   uint32
}

type setState struct {
	id          string
	ring        [setRingSlots]setSlot
	lastMatch   int64
	matched     bool
	lastPresent int64
	dnsBlocked  uint64
	live        bool
}

type flowState struct {
	mu           sync.Mutex
	cap          int
	cur          map[FlowKey]flowEntry
	old          map[FlowKey]flowEntry
	rotatedAt    int64
	gen          uint8
	setIdx       map[string]uint16
	sets         []setState
	free         []uint16
	conns        uint64
	connsInSets  uint64
	blockedConns uint64
	blockedDNS   uint64
	minute       []minuteBucket
	ten          []tenBucket
	minSeq       uint32
	tenSeq       uint32
	cpuLast      cpuSample
}

func (f *flowState) init(capacity int, mono, off int64, cpu cpuSample) {
	f.cap = capacity
	f.cur = make(map[FlowKey]flowEntry)
	f.old = make(map[FlowKey]flowEntry)
	f.rotatedAt = mono
	f.gen = staleGen + 1
	f.setIdx = make(map[string]uint16)
	f.minute = make([]minuteBucket, MinuteBuckets)
	f.ten = make([]tenBucket, TenMinuteBuckets)
	f.minute[0] = minuteBucket{end: nextBoundary(0, off, minuteNs), cpuStart: cpu}
	f.ten[0] = tenBucket{end: nextBoundary(0, off, tenMinuteNs)}
	f.cpuLast = cpu
	f.roll(mono, off, cpu, [3]uint64{}, 0, 0)
}

func (m *MetricsCollector) ObserveFlow(key FlowKey, setID string) {
	m.ObserveFlowTo(key, netip.Addr{}, setID, "", Device{})
}

func (m *MetricsCollector) ObserveFlowTo(key FlowKey, dst netip.Addr, setID, host string, from Device) {
	m.initOnce.Do(m.init)
	now := m.tickMono.Load()
	tick := m.tickN.Load()
	f := &m.fl
	f.mu.Lock()
	seen := f.touch(key, setID, now, tick, false, host != "")
	flowSet := ""
	if seen.named || seen.unnamed {
		flowSet = f.setID(seen.set)
	}
	if seen.fresh {
		m.dev.count(from, now)
	}
	f.mu.Unlock()
	if seen.named {
		m.dom.note(host, flowSet, now)
		m.dev.name(from, host)
	}
	if !dst.IsValid() {
		return
	}
	switch {
	case seen.unnamed:
		m.addr.hold(dst, flowSet, tick, now)
	case seen.dropped:
		m.addr.drop(dst, seen.born)
	}
}

func (m *MetricsCollector) RecordDomain(host, setID string, from Device) {
	m.initOnce.Do(m.init)
	m.dom.note(host, setID, m.tickMono.Load())
	m.dev.name(from, host)
}

func (m *MetricsCollector) RecordAddress(dst netip.Addr, setID string) {
	if !dst.IsValid() {
		return
	}
	m.initOnce.Do(m.init)
	m.addr.record(dst, setID, m.tickMono.Load())
}

func (m *MetricsCollector) CountConnection(setID string, from Device) {
	m.initOnce.Do(m.init)
	now := m.tickMono.Load()
	f := &m.fl
	f.mu.Lock()
	f.addConn(f.setIndex(setID, now), now)
	f.mu.Unlock()
	m.dev.count(from, now)
}

func (m *MetricsCollector) CountRelayedConnection(from Device, host string) {
	m.initOnce.Do(m.init)
	m.dev.count(from, m.tickMono.Load())
	m.dev.name(from, host)
}

func (m *MetricsCollector) RecordBlockedFlow(key FlowKey, setID, target string, from Device) {
	m.initOnce.Do(m.init)
	now := m.tickMono.Load()
	f := &m.fl
	f.mu.Lock()
	seen := f.touch(key, setID, now, m.tickN.Load(), true, false)
	if seen.fresh {
		m.dev.count(from, now)
	}
	f.mu.Unlock()
	if seen.blocked {
		m.bl.note(target, from.MAC, now)
	}
}

func (m *MetricsCollector) RecordBlockedDNS(setID, target, mac string) {
	m.initOnce.Do(m.init)
	now := m.tickMono.Load()
	f := &m.fl
	f.mu.Lock()
	f.blockedDNS++
	if idx := f.setIndex(setID, now); idx != 0 && idx != setUntracked {
		s := &f.sets[idx-1]
		s.dnsBlocked++
		s.lastPresent = now
	}
	f.mu.Unlock()
	m.bl.note(target, mac, now)
}

func (f *flowState) touch(key FlowKey, setID string, now int64, tick uint32, block, named bool) flowSeen {
	if e, ok := f.cur[key]; ok {
		changed, seen := f.update(&e, setID, now, tick, block, named)
		if changed {
			f.cur[key] = e
		}
		return seen
	}
	if e, ok := f.old[key]; ok {
		_, seen := f.update(&e, setID, now, tick, block, named)
		f.insert(key, e, now)
		return seen
	}
	idx := f.setIndex(setID, now)
	f.addConn(idx, now)
	var flags uint8
	if block {
		f.blockedConns++
		flags |= flowBlocked
	}
	if named {
		flags |= flowNamed
	}
	f.insert(key, flowEntry{minSeq: f.minSeq, tenSeq: f.tenSeq, born: tick, set: idx, flags: flags, gen: f.gen}, now)
	return flowSeen{fresh: true, blocked: block, named: named, unnamed: !named, set: idx}
}

func (f *flowState) insert(key FlowKey, e flowEntry, now int64) {
	if len(f.cur) >= f.cap {
		f.rotate(now)
	}
	f.cur[key] = e
}

func (f *flowState) rotate(now int64) {
	f.cur, f.old = f.old, f.cur
	clear(f.cur)
	f.rotatedAt = now
}

func (f *flowState) update(e *flowEntry, setID string, now int64, tick uint32, block, named bool) (bool, flowSeen) {
	changed := false
	var seen flowSeen
	if e.set == 0 && setID != "" {
		f.classify(e, f.setIndex(setID, now), now)
		changed = true
	}
	current := e.gen == f.gen
	if named && e.flags&flowNamed == 0 {
		e.flags |= flowNamed
		changed = true
		if setID != "" {
			f.moveTo(e, f.setIndex(setID, now), now)
		}
		if current {
			seen.named = true
			seen.set = e.set
			seen.born = e.born
			seen.dropped = tick-e.born < addrSettleTicks
		}
	}
	if block && e.flags&flowBlocked == 0 {
		e.flags |= flowBlocked
		changed = true
		if current {
			f.blockedConns++
			seen.blocked = true
		}
	}
	return changed, seen
}

func (f *flowState) addConn(idx uint16, now int64) {
	f.conns++
	mb, tb := f.openMinute(), f.openTen()
	if idx == 0 {
		mb.notInSet++
		tb.notInSet++
		return
	}
	f.connsInSets++
	mb.inSets++
	tb.inSets++
	f.setHit(idx, now)
}

func (f *flowState) classify(e *flowEntry, idx uint16, now int64) {
	e.set = idx
	if e.gen == f.gen {
		f.connsInSets++
	}
	f.setHit(idx, now)
	if e.minSeq == f.minSeq {
		moveToSets(&f.openMinute().notInSet, &f.openMinute().inSets)
	}
	if e.tenSeq == f.tenSeq {
		moveToSets(&f.openTen().notInSet, &f.openTen().inSets)
	}
	e.minSeq = f.minSeq
}

func moveToSets(notInSet, inSets *uint64) {
	if *notInSet > 0 {
		*notInSet--
	}
	*inSets++
}

func (f *flowState) moveTo(e *flowEntry, idx uint16, now int64) {
	if e.set == idx {
		return
	}
	f.setUnhit(e.set, e.minSeq)
	f.setHit(idx, now)
	e.set = idx
}

func (f *flowState) setHit(idx uint16, now int64) {
	if idx == 0 || idx == setUntracked {
		return
	}
	s := &f.sets[idx-1]
	slot := &s.ring[f.minSeq%setRingSlots]
	if slot.seq != f.minSeq {
		slot.seq = f.minSeq
		slot.n = 0
	}
	slot.n++
	s.lastMatch = now
	s.matched = true
}

func (f *flowState) setUnhit(idx uint16, minSeq uint32) {
	if idx == 0 || idx == setUntracked {
		return
	}
	if slot := &f.sets[idx-1].ring[minSeq%setRingSlots]; slot.seq == minSeq && slot.n > 0 {
		slot.n--
	}
}

func (f *flowState) setIndex(setID string, now int64) uint16 {
	if setID == "" {
		return 0
	}
	setID = config.ProducerSetID(setID)
	if i, ok := f.setIdx[setID]; ok {
		return i + 1
	}
	if len(f.setIdx) >= maxSetStates {
		return setUntracked
	}
	var i uint16
	if n := len(f.free); n > 0 {
		i = f.free[n-1]
		f.free = f.free[:n-1]
	} else {
		i = uint16(len(f.sets))
		f.sets = append(f.sets, setState{})
	}
	id := strings.Clone(setID)
	f.sets[i] = setState{id: id, live: true, lastPresent: now}
	f.setIdx[id] = i
	return i + 1
}

func (f *flowState) setID(idx uint16) string {
	if idx == 0 || idx == setUntracked {
		return ""
	}
	return f.sets[idx-1].id
}

func (f *flowState) set(id string) *setState {
	if i, ok := f.setIdx[id]; ok {
		return &f.sets[i]
	}
	return nil
}

func (s *setState) conns60m(open uint32) uint64 {
	var sum uint64
	for i := range s.ring {
		if open-s.ring[i].seq < setRingSlots {
			sum += uint64(s.ring[i].n)
		}
	}
	return sum
}

func (f *flowState) forgetSets(present []SetMeta, mono int64) {
	for _, meta := range present {
		if s := f.set(meta.ID); s != nil {
			s.lastPresent = mono
		}
	}
	for i := range f.sets {
		s := &f.sets[i]
		if !s.live {
			continue
		}
		last := s.lastPresent
		if s.matched && s.lastMatch > last {
			last = s.lastMatch
		}
		if mono-last > setForgetNs {
			delete(f.setIdx, s.id)
			*s = setState{}
			f.free = append(f.free, uint16(i))
		}
	}
}

func (f *flowState) resetCounters() {
	f.conns = 0
	f.connsInSets = 0
	f.blockedConns = 0
	f.blockedDNS = 0
	for i := range f.sets {
		f.sets[i].dnsBlocked = 0
	}
	f.gen++
	if f.gen == staleGen {
		f.gen++
		markStale(f.cur)
		markStale(f.old)
	}
}

func markStale(flows map[FlowKey]flowEntry) {
	for k, e := range flows {
		e.gen = staleGen
		flows[k] = e
	}
}
