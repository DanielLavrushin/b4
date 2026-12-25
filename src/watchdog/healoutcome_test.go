package watchdog

import (
	"errors"
	"testing"
)

var healOutcomes = map[string]func(*Watchdog, string){
	"succeeded":           func(w *Watchdog, id string) { w.healSucceeded(id, "combo", nil) },
	"failed":              func(w *Watchdog, id string) { w.healFailed(id, ReasonNone, "nothing loads") },
	"impossible":          func(w *Watchdog, id string) { w.healImpossible(id, ReasonDSCPUnsupportedTUN, errors.New("refused")) },
	"waits for a carrier": func(w *Watchdog, id string) { w.healWaitsForCarrier(id, errors.New("no carrier")) },
	"edited":              func(w *Watchdog, id string) { w.healEdited(id) },
	"requeued":            func(w *Watchdog, id string) { w.healRequeuedEdited(id) },
	"interrupted":         func(w *Watchdog, id string) { w.healInterrupted(id) },
	"aborted":             func(w *Watchdog, id string) { w.healAborted(id, "not watched") },
	"unverifiable":        func(w *Watchdog, id string) { w.healUnverifiable(id, ReasonNone) },
}

func TestAfterAnyHealOutcomeASetWithNewURLsIsCheckedAtOnce(t *testing.T) {
	for name, settle := range healOutcomes {
		h := newHarness(t, watchedSet("yt", ytURL))
		h.w.mu.Lock()
		h.w.syncSetStatesLocked(h.ptr.Load())
		st := h.w.setStates["yt"]
		st.Status = SetStatusHealing
		st.CooldownUntil = h.clock.Now()
		st.urlsChanged = true
		h.w.mu.Unlock()

		settle(h.w, "yt")

		if got := h.state("yt"); got.Status != SetStatusQueued || got.Reason != "" || !got.CooldownUntil.IsZero() {
			t.Errorf("%s: want the set queued without a cooldown, got %q (%q) until %s", name, got.Status, got.Reason, got.CooldownUntil)
		}
		h.w.mu.Lock()
		if st.urlsChanged {
			t.Errorf("%s: the changed URLs must be settled once", name)
		}
		h.w.mu.Unlock()
	}
}

func TestAHealOutcomeOfASetNoLongerWatchedIsDropped(t *testing.T) {
	for name, settle := range healOutcomes {
		h := newHarness(t, watchedSet("yt", ytURL))
		settle(h.w, "gone")
		h.w.mu.Lock()
		if len(h.w.setStates) != 0 {
			t.Errorf("%s: a set that is gone must not get a state back", name)
		}
		h.w.mu.Unlock()
	}
}
