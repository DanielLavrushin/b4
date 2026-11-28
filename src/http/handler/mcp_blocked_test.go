package handler

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/metrics"
	"github.com/daniellavrushin/b4/nfq"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func blockedCfg(action string) *config.Config {
	cfg := config.NewConfig()
	set := config.NewSetConfig()
	set.Enabled = true
	set.TCP.IPBlockDetect.Enabled = action != ""
	set.TCP.IPBlockDetect.Action = action
	cfg.Sets = []*config.SetConfig{&set}
	return &cfg
}

func TestTheUnownedNoteNamesEveryReasonAnAddressGoesUncollected(t *testing.T) {
	out := mcpBlocked(blockedCfg("collect"), true, nil, metrics.CollectedList{Active: true, Unowned: 3}, 100)
	_, unowned, found := strings.Cut(out.Note, "unowned:")
	if !found {
		t.Fatalf("no unowned sentence in %q", out.Note)
	}
	for _, cause := range []string{"targets.use_collected_ips", "IP priority", "tcp.wssize_reuse.own_collected"} {
		if !strings.Contains(unowned, cause) {
			t.Errorf("the unowned note leaves out %s: %q", cause, unowned)
		}
	}
}

func TestBlockedAddressesCapsEachListAndSaysHowManyWereLeftOut(t *testing.T) {
	since := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	var bans []metrics.BanEntry
	var items []metrics.CollectedEntry
	for i := range 5 {
		bans = append(bans, metrics.BanEntry{IP: fmt.Sprintf("192.0.2.%d", i), Port: 443, Host: "rr1.googlevideo.com", Set: "youtube", Since: since.UnixMilli(), Until: since.Add(24 * time.Hour).UnixMilli()})
	}
	for i := range 3 {
		items = append(items, metrics.CollectedEntry{IP: fmt.Sprintf("198.51.100.%d", i), Port: 8443, Host: "rr2.googlevideo.com", Set: "youtube", Since: since.UnixMilli(), Until: since.Add(time.Hour).UnixMilli()})
	}
	pool := metrics.CollectedList{Items: items, Active: true, Refused: 4, Unowned: 2}

	out := mcpBlocked(blockedCfg("collect"), true, bans, pool, 2)

	if len(out.Bans) != 2 || out.BansLeftOut != 3 || len(out.Collected.Items) != 2 || out.Collected.LeftOut != 1 {
		t.Fatalf("bans %d left out %d, collected %d left out %d; want 2, 3, 2, 1", len(out.Bans), out.BansLeftOut, len(out.Collected.Items), out.Collected.LeftOut)
	}
	if got := out.Bans[0]; got.Address != "192.0.2.0" || got.Port != 443 || got.Host != "rr1.googlevideo.com" || got.Set != "youtube" || got.Since != "2026-11-28T10:00:00Z" || got.Until != "2026-11-29T10:00:00Z" {
		t.Errorf("first ban %+v", got)
	}
	if got := out.Collected.Items[1]; got.Address != "198.51.100.1" || got.Port != 8443 || got.Until != "2026-11-28T11:00:00Z" {
		t.Errorf("second collected entry %+v", got)
	}
	if !out.Collected.Active || out.Collected.Idle != "" || out.Collected.Refused != 4 || out.Collected.Unowned != 2 {
		t.Errorf("collection state %+v", out.Collected)
	}
	for _, want := range []string{"5 bans, the 2 that end last shown and 3 left out.", "3 collected addresses, the 2 newest shown and 1 left out.", "refused: 4 addresses", "unowned: 2 addresses"} {
		if !strings.Contains(out.Note, want) {
			t.Errorf("note does not say %q: %s", want, out.Note)
		}
	}
}

func TestBlockedAddressesNamesWhyCollectionIsIdle(t *testing.T) {
	for _, idle := range []string{"tun", "skip_setup", "discovery", "reuse_inactive", "no_consumer"} {
		out := mcpBlocked(blockedCfg("collect"), true, nil, metrics.CollectedList{Idle: idle}, 100)
		if out.Collected.Idle != idle || mcpCollectedIdleNotes[idle] == "" || !strings.Contains(out.Note, mcpCollectedIdleNotes[idle]) {
			t.Errorf("idle %q: the note does not explain it: %s", idle, out.Note)
		}
		if strings.Contains(out.Note, "Collection runs") {
			t.Errorf("idle %q reads as running: %s", idle, out.Note)
		}
	}
	running := mcpBlocked(blockedCfg("collect"), true, nil, metrics.CollectedList{Active: true}, 100)
	if !strings.Contains(running.Note, "Collection runs and the pool is empty") {
		t.Errorf("an empty pool that collects does not say so: %s", running.Note)
	}
	stopped := mcpBlocked(blockedCfg("collect"), true, nil, metrics.CollectedList{}, 100)
	if strings.Contains(stopped.Note, "Collection runs") || !strings.Contains(stopped.Note, "Collection is not running.") {
		t.Errorf("a pool that reports neither active nor an idle reason reads as running: %s", stopped.Note)
	}
	for _, action := range []string{"", "block"} {
		out := mcpBlocked(blockedCfg(action), true, nil, metrics.CollectedList{Idle: "no_consumer"}, 100)
		if !strings.Contains(out.Note, "No enabled set collects addresses") || strings.Contains(out.Note, mcpCollectedIdleNotes["no_consumer"]) {
			t.Errorf("action %q: with no set collecting the note must say so, not ask for a consumer: %s", action, out.Note)
		}
	}
}

func TestBlockedAddressesSaysWhenBansAreOff(t *testing.T) {
	cfg := blockedCfg("block")
	if out := mcpBlocked(cfg, true, nil, metrics.CollectedList{}, 100); !strings.Contains(out.Note, "No address is banned.") {
		t.Errorf("no bans: %s", out.Note)
	}
	cfg.System.IPHealth.BansOff = true
	if out := mcpBlocked(cfg, true, nil, metrics.CollectedList{}, 100); !strings.Contains(out.Note, "system.ip_health.bans_off") || strings.Contains(out.Note, "No address is banned.") {
		t.Errorf("bans off: %s", out.Note)
	}
}

func TestBlockedAddressesToolIsAlwaysServedAndReturnsLists(t *testing.T) {
	saved := globalPool
	t.Cleanup(func() { globalPool = saved })
	for _, c := range []struct {
		pool *nfq.Pool
		want string
	}{
		{nil, "The packet engine is not running"},
		{&nfq.Pool{}, "No address is banned."},
	} {
		globalPool = c.pool
		session, ctx := connectMCP(t, newMCPTestServer(t, mcpTestCfg()))
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "b4_blocked_addresses", Arguments: map[string]any{"limit": 5}})
		if err != nil || res.IsError {
			t.Fatalf("call: %v %+v", err, res)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(mustStructured(t, res), &raw); err != nil {
			t.Fatal(err)
		}
		var out mcpBlockedOut
		if err := json.Unmarshal(mustStructured(t, res), &out); err != nil {
			t.Fatal(err)
		}
		if string(raw["bans"]) != "[]" || out.Collected.Items == nil || !strings.Contains(out.Note, c.want) {
			t.Errorf("pool %v: bans %s, collected %v, note %q; want empty lists and %q", c.pool != nil, raw["bans"], out.Collected.Items, out.Note, c.want)
		}
	}
}
