package nfq

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

func TestAFullCacheDropsExpiredEntriesAndOnlyThenTheOldestOne(t *testing.T) {
	caches := []struct {
		name    string
		limit   int
		expiry  time.Duration
		entries func(s *runtimeState) any
		seed    func(s *runtimeState, key string, at time.Time)
		add     func(s *runtimeState, key string)
	}{
		{"TLS names", maxTLSCacheEntries, 120 * time.Second,
			func(s *runtimeState) any { return s.tlsCache.conns },
			func(s *runtimeState, key string, at time.Time) { s.tlsCache.conns[key] = &tlsInfo{lastSeen: at} },
			func(s *runtimeState, key string) { s.tlsCache.Store(key, "example.com", 0x0304, 1, 1, 100) }},
		{"connections", maxConnStateEntries, 120 * time.Second,
			func(s *runtimeState) any { return s.connState.conns },
			func(s *runtimeState, key string, at time.Time) { s.connState.conns[key] = &connInfo{lastSeen: at} },
			func(s *runtimeState, key string) { s.connState.RegisterOutgoing(key, &config.SetConfig{}, false) }},
		{"escalations", maxEscalationCacheEntries, 7 * time.Minute,
			func(s *runtimeState) any { return s.destState.escalations },
			func(s *runtimeState, key string, at time.Time) {
				s.destState.escalations[key] = &escalationEntry{setAt: at, ttl: 7 * time.Minute}
			},
			func(s *runtimeState, key string) { s.destState.SetEscalation(key, "backup", "", time.Minute) }},
		{"RST kills", maxRSTKillEntries, 3 * time.Minute,
			func(s *runtimeState) any { return s.destState.rstKills },
			func(s *runtimeState, key string, at time.Time) {
				s.destState.rstKills[key] = &failEntry{firstAt: at, window: 3 * time.Minute}
			},
			func(s *runtimeState, key string) { s.destState.RecordRSTKill(key, 3, time.Minute) }},
		{"voice flows", maxVoiceFlowEntries, voiceFlowIdle,
			func(s *runtimeState) any { return s.voiceFlows.flows },
			func(s *runtimeState, key string, at time.Time) { s.voiceFlows.flows[key] = &voiceFlow{lastSeen: at} },
			func(s *runtimeState, key string) { s.voiceFlows.Store(key, "voice") }},
		{"UDP twins", maxUDPTwinEntries, udpTwinFlowTTL,
			func(s *runtimeState) any { return s.udpTwins.flows },
			func(s *runtimeState, key string, at time.Time) { s.udpTwins.flows[key] = &udpTwinFlow{lastSeen: at} },
			func(s *runtimeState, key string) { s.udpTwins.NoteConfirmed(key, time.Now()) }},
	}
	for _, c := range caches {
		for _, tc := range []struct {
			name       string
			expired    int
			oldestKept bool
			want       int
		}{
			{"none expired", 0, false, c.limit},
			{"two expired", 2, true, c.limit - 1},
			{"all expired but the oldest", c.limit - 1, true, 2},
			{"all expired", c.limit, false, 1},
		} {
			t.Run(c.name+"/"+tc.name, func(t *testing.T) {
				s := newRuntimeState()
				now := time.Now()
				expired := now.Add(-time.Second - c.expiry)
				for i := range c.limit - 1 {
					at := now.Add(10*time.Second - c.expiry)
					if i < tc.expired {
						at = expired
					}
					c.seed(s, fmt.Sprintf("entry-%d", i), at)
				}
				oldest := now.Add(5*time.Second - c.expiry)
				if tc.expired == c.limit {
					oldest = expired
				}
				c.seed(s, "oldest", oldest)
				c.add(s, "new")

				entries := reflect.ValueOf(c.entries(s))
				has := func(key string) bool { return entries.MapIndex(reflect.ValueOf(key)).IsValid() }
				if entries.Len() != tc.want || has("oldest") != tc.oldestKept || !has("new") {
					t.Fatalf("%d entries, oldest kept %v, new kept %v; want %d entries, oldest kept %v, new kept",
						entries.Len(), has("oldest"), has("new"), tc.want, tc.oldestKept)
				}
			})
		}
	}
}
