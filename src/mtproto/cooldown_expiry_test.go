package mtproto

import (
	"sync"
	"testing"
	"time"
)

func TestACooldownEndsOnceItsTimeHasPassed(t *testing.T) {
	const name = "cooldown.example.org"
	cases := map[string]struct {
		mu     *sync.Mutex
		set    func(until time.Time)
		active func() bool
		kept   func() bool
	}{
		"tcp address": {
			&tcpStateMu,
			func(u time.Time) { tcpCooldownTo[name] = u },
			func() bool { return tcpAddrInCooldown(name) },
			func() bool { _, ok := tcpCooldownTo[name]; return ok },
		},
		"data center": {
			&wsStateMu,
			func(u time.Time) { wsCooldownTo[wsKeyFromDC(-2)] = u },
			func() bool { return wsCooldownActive(-2) },
			func() bool { _, ok := wsCooldownTo[wsKeyFromDC(-2)]; return ok },
		},
		"endpoint name": {
			&wsStateMu,
			func(u time.Time) { wsEndpointTo[wsEndpointKey("192.0.2.1", name)] = u },
			func() bool { return wsEndpointCooling("192.0.2.1", name) },
			func() bool { _, ok := wsEndpointTo[wsEndpointKey("192.0.2.1", name)]; return ok },
		},
		"endpoint address": {
			&wsStateMu,
			func(u time.Time) { wsEndpointTo[wsAddressKey("192.0.2.1")] = u },
			func() bool { return wsEndpointCooling("192.0.2.1", name) },
			func() bool { _, ok := wsEndpointTo[wsAddressKey("192.0.2.1")]; return ok },
		},
		"front name": {
			&wsStateMu,
			func(u time.Time) { wsFrontNo["edge|"+name] = u },
			func() bool { return wsFrontRefused("edge", name) },
			func() bool { _, ok := wsFrontNo["edge|"+name]; return ok },
		},
		"fail-open address": {
			&failOpenMu,
			func(u time.Time) { failOpenDirect[name] = u },
			func() bool { return failOpenPrefersDirect(name) },
			func() bool { _, ok := failOpenDirect[name]; return ok },
		},
		"worker": {
			&workerStallMu,
			func(u time.Time) { workerStallUntil[name] = u },
			func() bool { return workerInCooldown(name) },
			func() bool { _, ok := workerStallUntil[name]; return ok },
		},
	}
	for what, c := range cases {
		t.Run(what, func(t *testing.T) {
			resetCooldowns()
			t.Cleanup(resetCooldowns)

			set := func(until time.Time) {
				c.mu.Lock()
				defer c.mu.Unlock()
				c.set(until)
			}
			kept := func() bool {
				c.mu.Lock()
				defer c.mu.Unlock()
				return c.kept()
			}

			if c.active() || kept() {
				t.Fatal("active without a record")
			}
			set(time.Now().Add(time.Minute))
			if !c.active() || !kept() {
				t.Fatal("ended or forgotten before its time")
			}
			set(time.Now().Add(-time.Second))
			if c.active() {
				t.Fatal("still active after its time")
			}
			if kept() {
				t.Fatal("the lapsed record was kept")
			}
		})
	}
}

func resetCooldowns() {
	wsResetState()
	tcpResetState()
	workerResetStall()
	failOpenMu.Lock()
	failOpenDirect = map[string]time.Time{}
	failOpenMu.Unlock()
}
