package nfq

import (
	"sync"
	"time"
)

const (
	dnsPinNoteTTL      = 10 * time.Second
	dnsPinNoteMax      = 4096
	dnsPinNoteSweepGap = time.Second
)

type dnsPinNoteKey struct {
	ver   byte
	port  uint16
	txid  uint16
	qtype uint16
	name  string
}

type dnsPinNote struct {
	setID   string
	expires time.Time
}

type dnsNoteStore struct {
	mu    sync.Mutex
	notes map[dnsPinNoteKey]dnsPinNote
	swept time.Time
}

var (
	dnsPinNotes       = &dnsNoteStore{notes: map[dnsPinNoteKey]dnsPinNote{}}
	dnsRefusedQueries = &dnsNoteStore{notes: map[dnsPinNoteKey]dnsPinNote{}}
)

func (s *dnsNoteStore) put(key dnsPinNoteKey, setID string) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.notes) >= dnsPinNoteMax {
		if now.Sub(s.swept) < dnsPinNoteSweepGap {
			return
		}
		s.swept = now
		for k, n := range s.notes {
			if now.After(n.expires) {
				delete(s.notes, k)
			}
		}
		if len(s.notes) >= dnsPinNoteMax {
			return
		}
	}
	s.notes[key] = dnsPinNote{setID: setID, expires: now.Add(dnsPinNoteTTL)}
}

func (s *dnsNoteStore) take(key dnsPinNoteKey) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.notes[key]
	if !ok {
		return "", false
	}
	delete(s.notes, key)
	if time.Now().After(n.expires) {
		return "", false
	}
	return n.setID, true
}

func noteDNSPinSet(key dnsPinNoteKey, setID string) {
	dnsPinNotes.put(key, setID)
}

func takeDNSPinSet(key dnsPinNoteKey) (string, bool) {
	return dnsPinNotes.take(key)
}
