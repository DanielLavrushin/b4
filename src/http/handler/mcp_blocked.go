package handler

import (
	"context"
	"fmt"
	"strings"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/metrics"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpBlockedIn struct {
	Limit int `json:"limit,omitempty" jsonschema:"Entries per list. Default 100, maximum 500."`
}

type mcpBlockedEntry struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
	Host    string `json:"host,omitempty"`
	Set     string `json:"set,omitempty"`
	Since   string `json:"since,omitempty"`
	Until   string `json:"until,omitempty"`
}

type mcpCollectedOut struct {
	Items   []mcpBlockedEntry `json:"items"`
	LeftOut int               `json:"left_out"`
	Active  bool              `json:"active"`
	Idle    string            `json:"idle"`
	Refused uint64            `json:"refused"`
	Unowned uint64            `json:"unowned"`
}

type mcpBlockedOut struct {
	Bans        []mcpBlockedEntry `json:"bans"`
	BansLeftOut int               `json:"bans_left_out"`
	Collected   mcpCollectedOut   `json:"collected"`
	Note        string            `json:"note"`
}

var mcpCollectedIdleNotes = map[string]string{
	"tun":            "Collection does not run under the TUN engine.",
	"skip_setup":     "Collection does not run while system.tables.skip_setup is on.",
	"discovery":      "Collection is paused while a Discovery search runs.",
	"reuse_inactive": "Every set that collects reuses its own addresses, and WSSIZE reuse does nothing while queue.mark shares bits with 0x240000, so these sets collect nothing and keep their usual strategy without the real TCP window (tcp.wssize_reuse.own_collected).",
	"no_consumer":    "No enabled set takes collected addresses: no set has targets.use_collected_ips, and no set that reuses its own addresses can run WSSIZE reuse (tcp.wssize_reuse.own_collected).",
}

func (api *API) addMCPBlockedTools(srv *mcp.Server) {
	addTool(srv, &mcp.Tool{
		Name:  "b4_blocked_addresses",
		Title: "Blocked addresses",
		Description: "Addresses b4 treats as blocked by IP: bans and the collected pool, each with port, host, set, since and until (UTC); " +
			"whether collection runs (idle) and what it skipped (refused, unowned). The note explains the result.",
		Annotations: mcpReadOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpBlockedIn) (*mcp.CallToolResult, any, error) {
		return nil, mcpBlocked(api.getCfg(), globalPool != nil, globalPool.GetBans(), globalPool.CollectedState(), mcpClampLimit(in.Limit)), nil
	})
}

func mcpFirstEntries[T any](items []T, limit int, entry func(T) mcpBlockedEntry) ([]mcpBlockedEntry, int) {
	out := make([]mcpBlockedEntry, 0, min(len(items), limit))
	for _, item := range items[:min(len(items), limit)] {
		out = append(out, entry(item))
	}
	return out, len(items) - len(out)
}

func mcpBlocked(cfg *config.Config, running bool, bans []metrics.BanEntry, pool metrics.CollectedList, limit int) mcpBlockedOut {
	out := mcpBlockedOut{Collected: mcpCollectedOut{Active: pool.Active, Idle: pool.Idle, Refused: pool.Refused, Unowned: pool.Unowned}}
	out.Bans, out.BansLeftOut = mcpFirstEntries(bans, limit, func(b metrics.BanEntry) mcpBlockedEntry {
		return mcpBlockedEntry{Address: b.IP, Port: b.Port, Host: b.Host, Set: b.Set, Since: mcpWallTime(b.Since), Until: mcpWallTime(b.Until)}
	})
	out.Collected.Items, out.Collected.LeftOut = mcpFirstEntries(pool.Items, limit, func(c metrics.CollectedEntry) mcpBlockedEntry {
		return mcpBlockedEntry{Address: c.IP, Port: int(c.Port), Host: c.Host, Set: c.Set, Since: mcpWallTime(c.Since), Until: mcpWallTime(c.Until)}
	})
	if !running {
		out.Note = "The packet engine is not running, so b4 holds no bans and collects no addresses."
		return out
	}

	var note []string
	switch {
	case !cfg.System.IPHealth.BansEnabled():
		note = append(note, "Bans are off (system.ip_health.bans_off): none are enforced or listed, and saved bans apply again once it is false.")
	case len(bans) == 0:
		note = append(note, "No address is banned.")
	case out.BansLeftOut > 0:
		note = append(note, fmt.Sprintf("%d bans, the %d that end last shown and %d left out.", len(bans), len(out.Bans), out.BansLeftOut))
	default:
		note = append(note, fmt.Sprintf("%d bans, latest end first.", len(bans)))
	}

	collects := false
	for _, set := range cfg.Sets {
		collects = collects || set != nil && set.Enabled && set.TCP.IPBlockDetect.Collects() && !set.Targets.UseCollectedIPs
	}
	switch {
	case !collects:
		note = append(note, "No enabled set collects addresses (tcp.ip_block_detect.action collect in a set without targets.use_collected_ips).")
	case mcpCollectedIdleNotes[pool.Idle] != "":
		note = append(note, mcpCollectedIdleNotes[pool.Idle])
	case !pool.Active:
		note = append(note, "Collection is not running.")
	case len(pool.Items) == 0:
		note = append(note, "Collection runs and the pool is empty: an address joins it after its connections stay silent once the server has the ClientHello, and only if a set takes its next connection (tcp.ip_block_detect.action).")
	}
	switch {
	case out.Collected.LeftOut > 0:
		note = append(note, fmt.Sprintf("%d collected addresses, the %d newest shown and %d left out.", len(pool.Items), len(out.Collected.Items), out.Collected.LeftOut))
	case len(pool.Items) > 0:
		note = append(note, fmt.Sprintf("%d collected addresses, newest first.", len(pool.Items)))
	}
	if pool.Refused > 0 {
		note = append(note, fmt.Sprintf("refused: %d addresses not collected since b4 started because the pool was full.", pool.Refused))
	}
	if pool.Unowned > 0 {
		note = append(note, fmt.Sprintf("unowned: %d addresses not collected since b4 started because no set took their next connection: no enabled set has targets.use_collected_ips, set order, IP priority or routing kept the connection from those sets, or the reuse relay of a set that reuses its own addresses did not take it (tcp.wssize_reuse.own_collected); one refused again counts again.", pool.Unowned))
	}
	out.Note = strings.Join(note, " ")
	return out
}
