package dns

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

func testSeenAnswers() (*SeenAnswers, *time.Time) {
	s := NewSeenAnswers()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	return s, &now
}

func TestSeenAnswersKeepTheNewestAddressesOfAName(t *testing.T) {
	s, now := testSeenAnswers()
	s.Record("WWW.Example.COM.", ips("93.184.216.34"))
	*now = now.Add(time.Minute)
	s.Record("www.example.com", ips("2606:2800:220:1::1", "93.184.216.34"))

	want := []string{"2606:2800:220:1::1", "93.184.216.34"}
	if got := s.Lookup("www.example.com."); !reflect.DeepEqual(got, want) {
		t.Fatalf("Lookup = %v, want %v", got, want)
	}
	if got := s.Lookup("example.com"); got != nil {
		t.Fatalf("a parent name got the child's addresses: %v", got)
	}
}

func TestSeenAnswersForgetOldAnswers(t *testing.T) {
	s, now := testSeenAnswers()
	s.Record("a.test", ips("1.1.1.1"))
	*now = now.Add(seenAnswersTTL + time.Second)
	if got := s.Lookup("a.test"); got != nil {
		t.Fatalf("an expired answer was returned: %v", got)
	}
	s.Record("a.test", ips("2.2.2.2"))
	if got := s.Lookup("a.test"); !reflect.DeepEqual(got, []string{"2.2.2.2"}) {
		t.Fatalf("an expired answer was merged into a fresh one: %v", got)
	}
}

func TestSeenAnswersForgetEachAddressAfterItsOwnAnswer(t *testing.T) {
	s, now := testSeenAnswers()
	s.Record("a.test", ips("1.1.1.1"))
	*now = now.Add(20 * time.Minute)
	s.Record("a.test", ips("2.2.2.2"))
	*now = now.Add(11 * time.Minute)
	if got := s.Lookup("a.test"); !reflect.DeepEqual(got, []string{"2.2.2.2"}) {
		t.Fatalf("an address last answered 31 minutes ago was returned: %v", got)
	}
	s.Record("a.test", ips("3.3.3.3"))
	if got := s.Lookup("a.test"); !reflect.DeepEqual(got, []string{"3.3.3.3", "2.2.2.2"}) {
		t.Fatalf("an expired address was carried into a fresh answer: %v", got)
	}
}

func TestSeenAnswersDropExpiredNamesFromMemory(t *testing.T) {
	s, now := testSeenAnswers()
	s.Record("old.test", ips("1.1.1.1"))
	*now = now.Add(seenAnswersTTL + time.Second)
	s.Record("new.test", ips("2.2.2.2"))
	if _, kept := s.entries["old.test"]; kept || s.lru.Len() != 1 {
		t.Fatalf("a recording left an expired name in memory: %d names", s.lru.Len())
	}
	*now = now.Add(seenAnswersTTL + time.Second)
	s.Lookup("other.test")
	if len(s.entries) != 0 || s.lru.Len() != 0 {
		t.Fatalf("a lookup left %d expired names in memory", len(s.entries))
	}
}

func TestSeenAnswersAreBounded(t *testing.T) {
	s, _ := testSeenAnswers()
	s.limit = 3
	for i := range 5 {
		s.Record(fmt.Sprintf("h%d.test", i), ips(fmt.Sprintf("10.0.0.%d", i)))
	}
	if len(s.entries) != 3 || s.lru.Len() != 3 {
		t.Fatalf("kept %d names (%d in the LRU), want 3", len(s.entries), s.lru.Len())
	}
	if s.Lookup("h0.test") != nil || s.Lookup("h4.test") == nil {
		t.Fatal("the oldest names were not the ones dropped")
	}

	many := make([]string, 0, 12)
	for i := range 12 {
		many = append(many, fmt.Sprintf("10.1.0.%d", i))
	}
	s.Record("wide.test", ips(many...))
	if got := len(s.Lookup("wide.test")); got != seenAnswerIPs {
		t.Fatalf("kept %d addresses for one name, want %d", got, seenAnswerIPs)
	}
}

func TestSeenAnswersIgnoreUnusableInput(t *testing.T) {
	s, _ := testSeenAnswers()
	s.Record("", ips("1.1.1.1"))
	s.Record("localhost", ips("127.0.0.1"))
	s.Record("1.2.3.4", ips("1.2.3.4"))
	s.Record("empty.test", nil)
	if len(s.entries) != 0 {
		t.Fatalf("kept %d unusable answers", len(s.entries))
	}
	var none *SeenAnswers
	none.Record("a.test", ips("1.1.1.1"))
	if none.Lookup("a.test") != nil {
		t.Fatal("a nil log must be inert")
	}
}
