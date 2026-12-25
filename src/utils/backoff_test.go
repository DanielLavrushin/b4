package utils

import (
	"testing"
	"time"
)

func TestBackoffDoublesFromTheSecondFailureUpToTheLimit(t *testing.T) {
	for _, c := range []struct {
		base, limit time.Duration
		failures    int
		want        time.Duration
	}{
		{30 * time.Second, time.Hour, -1, 30 * time.Second},
		{30 * time.Second, time.Hour, 0, 30 * time.Second},
		{30 * time.Second, time.Hour, 1, 30 * time.Second},
		{30 * time.Second, time.Hour, 2, time.Minute},
		{30 * time.Second, time.Hour, 7, 32 * time.Minute},
		{30 * time.Second, time.Hour, 8, time.Hour},
		{30 * time.Second, time.Hour, 1 << 30, time.Hour},
		{2 * time.Hour, time.Hour, 1, time.Hour},
	} {
		if got := Backoff(c.base, c.limit, c.failures); got != c.want {
			t.Errorf("Backoff(%v, %v, %d) = %v, want %v", c.base, c.limit, c.failures, got, c.want)
		}
	}
}
