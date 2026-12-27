package log

import (
	"fmt"
	"sync"
)

const discoveryRingSize = 4000

var (
	discoveryHub     *DiscoveryLogHub
	discoveryHubOnce sync.Once
)

type DiscoveryLogHub struct {
	lineHub
}

func GetDiscoveryHub() *DiscoveryLogHub {
	discoveryHubOnce.Do(func() {
		discoveryHub = &DiscoveryLogHub{lineHub{ring: make([]string, discoveryRingSize)}}
	})
	return discoveryHub
}

func (h *DiscoveryLogHub) Reset() {
	h.mu.Lock()
	defer h.mu.Unlock()
	clear(h.ring)
	h.ringHead = 0
	h.ringFull = false
}

func DiscoveryLogf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	GetDiscoveryHub().Broadcast(msg)
	Infof("[DISCOVERY] %s", msg)
}
