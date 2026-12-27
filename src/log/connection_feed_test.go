package log

import (
	"testing"
	"time"
)

func TestTheFeedLineIsATimestampAndTheCSVColumns(t *testing.T) {
	cases := []struct {
		name string
		meta string
		want string
	}{
		{"with metadata", "dscp=8", ",TCP,set-a,example.com,192.0.2.1:40000,set-b,[2001:db8::1]:443,aa:bb:cc:dd:ee:ff,1.3,dscp=8"},
		{"without metadata", "", ",TCP,set-a,example.com,192.0.2.1:40000,set-b,[2001:db8::1]:443,aa:bb:cc:dd:ee:ff,1.3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hub := GetConnectionHub()
			ch, _ := hub.Subscribe()
			defer hub.Unsubscribe(ch)

			LogConnection("TCP", "set-a", "example.com", "192.0.2.1", 40000, "set-b", "2001:db8::1", 443, "aa:bb:cc:dd:ee:ff", "1.3", tc.meta)

			if len(ch) != 1 {
				t.Fatalf("the feed received %d lines, want 1", len(ch))
			}
			line := <-ch
			at := len(connectionTimestampLayout)
			if len(line) < at {
				t.Fatalf("line %q is shorter than a timestamp", line)
			}
			if _, err := time.Parse(connectionTimestampLayout, line[:at]); err != nil {
				t.Errorf("the line does not start with a timestamp: %v", err)
			}
			if got := line[at:]; got != tc.want {
				t.Errorf("columns = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTheFeedTimestampHasMicroseconds(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 6000, time.UTC)
	want := "2026/01/02 03:04:05.000006,UDP,,,192.0.2.1:1,,192.0.2.2:443,,"
	if got := connectionLine(at, "UDP", "", "", "192.0.2.1:1", "", "192.0.2.2:443", "", "", ""); got != want {
		t.Errorf("line = %q, want %q", got, want)
	}
	if got := connectionLine(at, "UDP", "", "", "192.0.2.1:1", "", "192.0.2.2:443", "", "", "meta"); got != want+",meta" {
		t.Errorf("line = %q, want %q", got, want+",meta")
	}
}
