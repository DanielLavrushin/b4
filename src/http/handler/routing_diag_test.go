package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/tables"
)

func TestRoutingDiagnosticsLeaveOutAnEmptyReusePool(t *testing.T) {
	prev := routingStatus
	t.Cleanup(func() { routingStatus = prev })
	routingStatus = func() tables.RoutingState { return tables.RoutingState{} }
	cfg := config.NewConfig()
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "video", "Video", true
	set.Targets.SNIDomains = []string{"googlevideo.com"}
	set.Targets.DomainsToMatch = []string{"googlevideo.com"}
	set.TCP.IPBlockDetect = config.IPBlockDetectConfig{Enabled: true, Action: "collect"}
	set.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	set.TCP.WSSizeReuse.Enabled = true
	cfg.Sets = []*config.SetConfig{&set}
	view := cfg.WithCollectedIPs(nil)
	if view.GetSetById(config.CompanionSetID("video")) == nil {
		t.Fatal("setup: the view has no companion")
	}
	if got := collectRoutingInfo(view); got != nil {
		t.Fatalf("System Info shows a routing row for a set whose reuse pool is empty, which routing skips by design: %+v", got)
	}
	filled := cfg.WithCollectedIPsFrom([]string{"203.0.113.7"}, map[string]string{"203.0.113.7": "video"})
	if got := collectRoutingInfo(filled); got == nil || got.Sets != 1 {
		t.Fatalf("with a collected address the relay counts as a routing set, got %+v", got)
	}

	consumer := config.NewSetConfig()
	consumer.Id, consumer.Name, consumer.Enabled = "cons", "Consumer", true
	consumer.Targets.UseCollectedIPs = true
	consumer.Targets.ASNs = []string{"15169"}
	consumer.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	consumer.TCP.WSSizeReuse.Enabled = true
	withASN := config.NewConfig()
	withASN.Sets = []*config.SetConfig{&consumer}
	if got := collectRoutingInfo(withASN.WithCollectedIPs(nil)); got == nil || got.Sets != 1 {
		t.Fatalf("a reuse set whose ASN has not resolved must still count as a routing set, as on main, got %+v", got)
	}

	orphan := config.NewSetConfig()
	orphan.Id, orphan.Name, orphan.Enabled = "orphan", "Orphan", true
	orphan.Targets.UseCollectedIPs = true
	orphan.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	orphan.TCP.WSSizeReuse.Enabled = true
	alone := config.NewConfig()
	alone.Sets = []*config.SetConfig{&orphan}
	if got := collectRoutingInfo(alone.WithCollectedIPs(nil)); got == nil || got.Sets != 1 {
		t.Fatalf("a reuse set with Use collected IPs that no set collects for must count as a routing set, as on main, got %+v", got)
	}
	ownOnly := config.NewConfig()
	ownOnly.Sets = []*config.SetConfig{&orphan, &set}
	if got := collectRoutingInfo(ownOnly.WithCollectedIPs(nil)); got == nil || got.Sets != 1 {
		t.Fatalf("addresses a set collects for its own reuse go to that set only, so the other reuse set still counts, got %+v", got)
	}
}

func TestRoutingDiagnostics(t *testing.T) {
	prev := routingStatus
	t.Cleanup(func() { routingStatus = prev })
	status := tables.RoutingState{}
	routingStatus = func() tables.RoutingState { return status }

	routed := func(enabled bool) *config.Config {
		cfg := config.NewConfig()
		set := config.NewSetConfig()
		set.Id, set.Name = "s1", "Video"
		set.Enabled = true
		set.Routing.Enabled = enabled
		cfg.Sets = []*config.SetConfig{&set}
		return &cfg
	}

	if got := collectRoutingInfo(routed(false)); got != nil {
		t.Fatalf("System Info shows a routing row for a configuration without routing: %+v", got)
	}

	since := time.Date(2026, 10, 4, 10, 0, 0, 0, time.UTC)
	status = tables.RoutingState{
		Backend:      "nftables",
		MissingTool:  "ipset",
		Error:        "ensure table: exit status 1: Error: Could not process rule: Not supported",
		FailingSince: since,
		LastAttempt:  since.Add(630 * time.Second),
		NextRetry:    since.Add(1230 * time.Second),
	}
	got := collectRoutingInfo(routed(true))
	if got == nil {
		t.Fatalf("a routing set whose base cannot be installed is missing from System Info")
	}
	if got.Sets != 1 || got.Installed != 0 || got.Backend != "nftables" || got.MissingTool != "ipset" || got.Error != status.Error {
		t.Fatalf("the routing row lost a field: %+v", got)
	}
	if got.FailingSince != "2026-10-04T10:00:00Z" || got.LastAttempt != "2026-10-04T10:10:30Z" || got.NextRetry != "2026-10-04T10:20:30Z" {
		t.Fatalf("the routing row carries the wrong times: %+v", got)
	}

	status = tables.RoutingState{Backend: "iptables", SetErrors: []tables.RoutingSetError{{ID: "s1", Set: "Video", Error: "ipset create: Kernel error received: Protocol not supported"}}}
	got = collectRoutingInfo(routed(false))
	if got == nil || len(got.SetErrors) != 1 || got.SetErrors[0].ID != "s1" || got.SetErrors[0].Set != "Video" || got.NextRetry != "" {
		t.Fatalf("a set that failed to install is not named in System Info: %+v", got)
	}
}

func TestSystemInfoNamesAKernelWithoutIPSet(t *testing.T) {
	prev := routingStatus
	t.Cleanup(func() { routingStatus = prev })
	const kernelErr = "ipset v7.24: Kernel error received: Invalid argument"
	status := tables.RoutingState{Backend: "iptables-legacy", IPSetUnusable: kernelErr}
	routingStatus = func() tables.RoutingState { return status }

	cfg := config.NewConfig()
	got := collectRoutingInfo(&cfg)
	if got == nil || got.IPSetUnusable != kernelErr || len(got.SetErrors) != 0 || got.NextRetry != "" {
		t.Fatalf("System Info does not say that the kernel refuses ipsets: %+v", got)
	}
	rows := ipsetCapabilityRows(status)
	if len(rows) != 1 || rows[0].Name != "ipset" || rows[0].Available || len(rows[0].Reasons) != 1 || rows[0].Reasons[0] != kernelErr || !strings.Contains(rows[0].Detail, "iptables-legacy") {
		t.Fatalf("Kernel Capabilities has no ipset row naming the kernel's answer: %+v", rows)
	}
	listed := func() bool {
		for _, row := range collectKernelModules(&cfg, true, diagTUNRules{}).Capabilities {
			if row.Name == "ipset" {
				return true
			}
		}
		return false
	}
	if !listed() {
		t.Fatal("Kernel Capabilities in System Info does not list the ipset row")
	}

	api := &API{cfgPtr: testCfgPtr(&cfg), overrideServiceManager: func() string { return "standalone" }}
	info := func() SystemInfoResponse {
		rec := httptest.NewRecorder()
		api.handleSystemInfo(rec, httptest.NewRequest(http.MethodGet, "/api/system/info", nil))
		var resp SystemInfoResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("system info: %v", err)
		}
		return resp
	}
	if !info().IPSetUnusable {
		t.Fatalf("the set editor is not told that routing cannot install on this kernel")
	}

	status = tables.RoutingState{Backend: "iptables-legacy"}
	if len(ipsetCapabilityRows(status)) != 0 || listed() || info().IPSetUnusable {
		t.Fatalf("a kernel whose ipsets were never found missing is reported without them")
	}
}

func TestSystemInfoSaysSetDSCPValuesAreNotWritten(t *testing.T) {
	prev := dscpValuesUnwritable
	t.Cleanup(func() { dscpValuesUnwritable = prev })
	unwritable, waited := true, time.Duration(0)
	dscpValuesUnwritable = func(_ *config.Config, wait time.Duration) bool {
		waited = wait
		return unwritable
	}
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg), overrideServiceManager: func() string { return "standalone" }}
	info := func() SystemInfoResponse {
		rec := httptest.NewRecorder()
		api.handleSystemInfo(rec, httptest.NewRequest(http.MethodGet, "/api/system/info", nil))
		var resp SystemInfoResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("system info: %v", err)
		}
		return resp
	}
	if !info().DSCPIPSetUnusable {
		t.Fatal("the set editor is not told that the firewall cannot write a set's own DSCP value")
	}
	if waited <= 0 {
		t.Error("System Info does not wait for the DSCP pass a save started, so the editor's refetch after a save reads the old answer")
	}
	unwritable = false
	if info().DSCPIPSetUnusable {
		t.Error("the set editor is told set values are not written on a firewall that writes them")
	}
}
