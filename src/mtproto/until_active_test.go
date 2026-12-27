package mtproto

import (
	"testing"
	"time"
)

func TestUntilActiveCountsTheLastInstantAsActive(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		name   string
		until  time.Time
		active bool
	}{
		{"later", now.Add(time.Nanosecond), true},
		{"exactly now", now, true},
		{"earlier", now.Add(-time.Nanosecond), false},
	} {
		m := map[string]time.Time{"k": c.until}
		if got := untilActive(m, "k", now); got != c.active {
			t.Errorf("%s: active = %v, want %v", c.name, got, c.active)
		}
		if _, kept := m["k"]; kept != c.active {
			t.Errorf("%s: record kept = %v, want %v", c.name, kept, c.active)
		}
	}
	if untilActive(map[string]time.Time{}, "k", now) {
		t.Error("a missing record counts as active")
	}
}
