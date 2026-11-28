package metrics

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCollectedMetricsRevisionAndIndependentSnapshots(t *testing.T) {
	m := &MetricsCollector{}
	if list := m.collected.list(); list.Items == nil || len(list.Items) != 0 {
		t.Fatal("empty list is null")
	}
	a := CollectedEntry{IP: "1.2.3.4", Host: "first.example.org", Since: 1000}
	b := CollectedEntry{IP: "8.8.8.8", Host: "second.example.org", Since: 2000}
	m.UpdateCollectedIPs([]CollectedEntry{a, b})
	list := m.collected.list()
	if list.Rev != 1 || list.Items[0] != b {
		t.Fatal("bad list", list)
	}
	m.UpdateCollectedIPs([]CollectedEntry{b, a})
	if m.collected.currentRev() != 1 {
		t.Fatal("same entries advanced revision")
	}
	list.Items[0].Host = "changed"
	if m.collected.list().Items[0].Host == "changed" {
		t.Fatal("list aliases storage")
	}
	full := m.Hello()
	if full.Collected == nil || len(full.Collected.Items) != 2 {
		t.Fatal("hello missing collected entries")
	}
	sent := &SentRevs{}
	if tick := m.Tick(sent); tick.Collected == nil {
		t.Fatal("first tick missed update")
	}
	if tick := m.Tick(sent); tick.Collected != nil {
		t.Fatal("unchanged list repeated")
	}
	m.UpdateCollectedIPs(nil)
	if tick := m.Tick(sent); tick.Collected == nil || tick.Collected.Items == nil || len(tick.Collected.Items) != 0 {
		t.Fatal("clear not transmitted")
	}
}

func TestCollectedRefusalsBumpTheRevision(t *testing.T) {
	m := &MetricsCollector{}
	m.UpdateCollectedRefused(2)
	sent := &SentRevs{}
	if tick := m.Tick(sent); tick.Collected == nil || tick.Collected.Refused != 2 {
		t.Fatalf("a refusal count must reach the next frame, got %+v", tick.Collected)
	}
	m.UpdateCollectedRefused(2)
	if tick := m.Tick(sent); tick.Collected != nil {
		t.Fatal("an unchanged refusal count sent the list again")
	}
	m.UpdateCollectedRefused(3)
	if tick := m.Tick(sent); tick.Collected == nil || tick.Collected.Refused != 3 {
		t.Fatal("a new refusal did not reach the frame")
	}
}

func TestCollectedStatusReachesTheFrameAndBumpsTheRevision(t *testing.T) {
	m := &MetricsCollector{}
	sent := &SentRevs{}
	m.UpdateCollectedStatus(true, "")
	tick := m.Tick(sent)
	if tick.Collected == nil || !tick.Collected.Active || tick.Collected.Idle != "" {
		t.Fatalf("an active pool must reach the next frame, got %+v", tick.Collected)
	}
	m.UpdateCollectedStatus(true, "")
	if tick := m.Tick(sent); tick.Collected != nil {
		t.Fatal("an unchanged status sent the list again")
	}
	m.UpdateCollectedStatus(false, "no_consumer")
	if tick := m.Tick(sent); tick.Collected == nil || tick.Collected.Active || tick.Collected.Idle != "no_consumer" {
		t.Fatalf("an idle reason did not reach the frame, got %+v", tick.Collected)
	}
	m.UpdateCollectedUnowned(4)
	if tick := m.Tick(sent); tick.Collected == nil || tick.Collected.Unowned != 4 {
		t.Fatalf("the unowned count did not reach the frame, got %+v", tick.Collected)
	}
	m.UpdateCollectedUnowned(4)
	if tick := m.Tick(sent); tick.Collected != nil {
		t.Fatal("an unchanged unowned count sent the list again")
	}
	raw, err := json.Marshal(m.collected.list())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"active":false`, `"idle":"no_consumer"`, `"unowned":4`, `"port":443`} {
		if key == `"port":443` {
			m.UpdateCollectedIPs([]CollectedEntry{{IP: "1.2.3.4", Port: 443}})
			raw, _ = json.Marshal(m.collected.list())
		}
		if !strings.Contains(string(raw), key) {
			t.Fatalf("the wire list misses %s: %s", key, raw)
		}
	}
}
