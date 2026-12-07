package dns

import (
	"container/list"
	"net"
	"slices"
	"sync"
	"time"
)

const (
	seenAnswersLimit = 2048
	seenAnswersTTL   = 30 * time.Minute
	seenAnswerIPs    = 8
)

type seenIP struct {
	ip string
	at time.Time
}

type seenAnswer struct {
	name string
	ips  []seenIP
	seen time.Time
}

type SeenAnswers struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	lru     *list.List
	limit   int
	ttl     time.Duration
	now     func() time.Time
}

func NewSeenAnswers() *SeenAnswers {
	return &SeenAnswers{
		entries: make(map[string]*list.Element),
		lru:     list.New(),
		limit:   seenAnswersLimit,
		ttl:     seenAnswersTTL,
		now:     time.Now,
	}
}

var Seen = NewSeenAnswers()

func (s *SeenAnswers) dropExpired(now time.Time) {
	for el := s.lru.Back(); el != nil && now.Sub(el.Value.(*seenAnswer).seen) > s.ttl; el = s.lru.Back() {
		delete(s.entries, el.Value.(*seenAnswer).name)
		s.lru.Remove(el)
	}
}

func (s *SeenAnswers) Record(name string, ips []net.IP) {
	n := CleanHostName(name)
	if s == nil || n == "" || len(ips) == 0 {
		return
	}
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropExpired(now)
	var rec *seenAnswer
	if el, ok := s.entries[n]; ok {
		rec = el.Value.(*seenAnswer)
		s.lru.MoveToFront(el)
	} else {
		if len(s.entries) >= s.limit {
			if oldest := s.lru.Back(); oldest != nil {
				delete(s.entries, oldest.Value.(*seenAnswer).name)
				s.lru.Remove(oldest)
			}
		}
		rec = &seenAnswer{name: n}
		s.entries[n] = s.lru.PushFront(rec)
	}
	rec.seen = now

	merged := make([]seenIP, 0, seenAnswerIPs)
	add := func(ip string, at time.Time) {
		if ip == "" || len(merged) >= seenAnswerIPs || now.Sub(at) > s.ttl {
			return
		}
		if !slices.ContainsFunc(merged, func(m seenIP) bool { return m.ip == ip }) {
			merged = append(merged, seenIP{ip: ip, at: at})
		}
	}
	for _, ip := range ips {
		if ip != nil {
			add(ip.String(), now)
		}
	}
	for _, old := range rec.ips {
		add(old.ip, old.at)
	}
	rec.ips = merged
}

func (s *SeenAnswers) Lookup(name string) []string {
	n := CleanHostName(name)
	if s == nil || n == "" {
		return nil
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropExpired(now)
	el, ok := s.entries[n]
	if !ok {
		return nil
	}
	var out []string
	for _, ip := range el.Value.(*seenAnswer).ips {
		if now.Sub(ip.at) <= s.ttl {
			out = append(out, ip.ip)
		}
	}
	return out
}
