package tproxy

import (
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

const (
	nameHintInterval = time.Hour
	nameHintSets     = 256
)

type hintThrottle struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (h *hintThrottle) due(key string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if at, seen := h.last[key]; seen && now.Sub(at) < nameHintInterval {
		return false
	}
	if h.last == nil {
		h.last = make(map[string]time.Time)
	}
	if len(h.last) >= nameHintSets {
		for seen, at := range h.last {
			if now.Sub(at) >= nameHintInterval {
				delete(h.last, seen)
			}
		}
		if len(h.last) >= nameHintSets {
			return false
		}
	}
	h.last[key] = now
	return true
}

func (l *Listener) logSlots(setID, setName, host string) (sniSet, ipSet string) {
	if host != "" && l.Names != nil && l.Names.SetHasDomain(config.ProducerSetID(setID), host) {
		return setName, ""
	}
	return "", setName
}

func (l *Listener) noteNameAbove(host, srcMAC string, tlsVersion uint16, client, dst net.IP, dport int) {
	above, ok := l.Names.(NameAbove)
	if !ok || host == "" || l.Names.SetHasDomain(config.ProducerSetID(l.SetID), host) {
		return
	}
	owner, prefix := above.NameListedAbove(l.SetID, host, srcMAC, tlsVersion, client, dst, uint16(dport))
	if owner == nil || !l.nameHints.due(owner.Id, time.Now()) {
		return
	}
	how := ""
	if prefix != "" {
		how = fmt.Sprintf(" (%s in its targets)", prefix)
	} else if learned := l.Names.LearnedName(dst, l.SetID); learned != "" {
		how = fmt.Sprintf(" (learned for %s)", learned)
	}
	log.Infof("tproxy: set %q took a connection to %s by its address%s, although set %q higher in the list has that domain: routing goes by destination address, before the domain is known", l.SetName, host, how, owner.Name)
}
