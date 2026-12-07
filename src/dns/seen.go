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

type seenAnswer struct {
	name string
	ips  []string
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

func (s *SeenAnswers) Record(name string, ips []net.IP) {
	n := CleanHostName(name)
	if s == nil || n == "" || len(ips) == 0 {
		return
	}
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()
	var rec *seenAnswer
	if el, ok := s.entries[n]; ok {
		rec = el.Value.(*seenAnswer)
		s.lru.MoveToFront(el)
		if now.Sub(rec.seen) > s.ttl {
			rec.ips = nil
		}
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

	merged := make([]string, 0, seenAnswerIPs)
	add := func(ip string) {
		if ip != "" && len(merged) < seenAnswerIPs && !slices.Contains(merged, ip) {
			merged = append(merged, ip)
		}
	}
	for _, ip := range ips {
		if ip != nil {
			add(ip.String())
		}
	}
	for _, ip := range rec.ips {
		add(ip)
	}
	rec.ips = merged
}

func (s *SeenAnswers) Lookup(name string) []string {
	n := CleanHostName(name)
	if s == nil || n == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	el, ok := s.entries[n]
	if !ok {
		return nil
	}
	rec := el.Value.(*seenAnswer)
	if s.now().Sub(rec.seen) > s.ttl {
		return nil
	}
	return slices.Clone(rec.ips)
}
