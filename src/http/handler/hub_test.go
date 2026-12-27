package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/capture"
	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/discovery"
	"github.com/daniellavrushin/b4/geodat"
	"github.com/daniellavrushin/b4/hub"
	"github.com/daniellavrushin/b4/hub/hubtest"
	"github.com/daniellavrushin/b4/hubwire"
	"github.com/daniellavrushin/b4/sni"
)

var hubTestBase struct {
	once    sync.Once
	scratch string
	dir     string
}

func TestMain(m *testing.M) {
	code := m.Run()
	if hubTestBase.scratch != "" {
		os.RemoveAll(hubTestBase.scratch)
	}
	os.Exit(code)
}

func hubTestConfigPath(t *testing.T) string {
	t.Helper()
	hubTestBase.once.Do(func() {
		scratch, err := os.MkdirTemp("", "b4-hub-handler-")
		if err != nil {
			panic(err)
		}
		hubTestBase.scratch = scratch
		seed := config.NewConfig()
		seed.ConfigPath = filepath.Join(scratch, "config.json")
		hubTestBase.dir = filepath.Dir(capture.GetManager(&seed).GetOutputPath())
	})
	base := hubTestBase.dir
	if err := os.MkdirAll(filepath.Join(base, "captures"), 0755); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(base, hub.DirName))
	os.Remove(filepath.Join(base, "config.json"))
	return filepath.Join(base, "config.json")
}

func hubAPI(t *testing.T) (*http.ServeMux, *config.Config) {
	t.Helper()
	cfg := config.NewConfig()
	cfg.ConfigPath = hubTestConfigPath(t)
	api := &API{cfgPtr: testCfgPtr(&cfg), geodataManager: geodat.NewGeodataManager("", "")}
	mux := http.NewServeMux()
	api.mux = mux
	api.RegisterHubApi()
	return mux, &cfg
}

type hubEnv struct {
	api *API
	mux *http.ServeMux
	hub *hubtest.FakeHub
	svc *hub.Service
}

func newHubEnv(t *testing.T) *hubEnv {
	t.Helper()
	return newHubEnvVia(t, nil)
}

func newHubEnvVia(t *testing.T, wrap func(http.RoundTripper) http.RoundTripper) *hubEnv {
	t.Helper()
	f := hubtest.New(t)
	cfg := f.Config(t, hubTestConfigPath(t))
	api := &API{cfgPtr: testCfgPtr(cfg), geodataManager: geodat.NewGeodataManager("", "")}
	mux := http.NewServeMux()
	api.mux = mux
	api.RegisterHubApi()
	client := *f.Client()
	if wrap != nil {
		client.Transport = wrap(client.Transport)
	}
	svc := hub.New(api.getCfg, hub.Options{Version: "1.83.0", HTTPClient: &client, BuiltinBases: []string{}})
	previous := globalHubService
	SetHubService(svc)
	t.Cleanup(func() { SetHubService(previous) })
	return &hubEnv{api: api, mux: mux, hub: f, svc: svc}
}

func (e *hubEnv) update(fn func(cfg *config.Config)) {
	clone := e.api.getCfg().Clone()
	fn(clone)
	e.api.cfgPtr.Store(clone)
}

func (e *hubEnv) publish(t *testing.T, sets ...hubwire.CatalogueSet) {
	t.Helper()
	e.hub.Publish(t, &hubwire.Catalogue{Epoch: 1, Seq: 1, Sets: sets}, time.Now().Add(time.Hour))
	if _, err := e.svc.Sync(context.Background()); err != nil {
		t.Fatalf("sync: %v", err)
	}
}

func (e *hubEnv) localSet(id string) *config.SetConfig {
	for _, set := range e.api.getCfg().Sets {
		if set.Id == id {
			return set
		}
	}
	return nil
}

func postJSON(t *testing.T, mux *http.ServeMux, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func getJSON(t *testing.T, mux *http.ServeMux, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func decodeInto(t *testing.T, rec *httptest.ResponseRecorder, out interface{}) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var ae APIError
	decodeInto(t, rec, &ae)
	return ae.Code
}

func expectCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("expected %d, got %d (%s)", status, rec.Code, rec.Body.String())
	}
	if got := errorCode(t, rec); got != code {
		t.Fatalf("expected code %q, got %q (%s)", code, got, rec.Body.String())
	}
}

func hubStrategySet(name string, domains ...string) config.SetConfig {
	set := config.NewSetConfig()
	set.Name = name
	set.Targets.SNIDomains = domains
	set.Fragmentation.Strategy = "tls"
	set.Faking.SNI = true
	set.Faking.TTL = 7
	return set
}

func TestHubEnvelopeStripsPrivateFields(t *testing.T) {
	mux, _ := hubAPI(t)
	set := config.NewSetConfig()
	set.Id = "abc"
	set.Name = "Proxy set"
	set.Targets.SNIDomains = []string{"example.com"}
	set.Routing.Enabled = true
	set.Routing.Mode = config.RoutingModeProxy
	set.Routing.Upstream.Host = "10.0.0.5"
	set.Routing.Upstream.Password = "secret"

	rec := postJSON(t, mux, "/api/hub/envelope", set)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Fatalf("credentials leaked into the envelope: %s", rec.Body.String())
	}
	var resp HubEnvelopeResponse
	decodeInto(t, rec, &resp)
	if resp.Envelope.Format != hubwire.Format || resp.Envelope.Title != "Proxy set" {
		t.Errorf("unexpected envelope header %+v", resp.Envelope)
	}
	if _, ok := resp.Envelope.Set["routing"]; ok {
		t.Errorf("routing must not cross")
	}
	found := false
	for _, s := range resp.Report.Stripped {
		if s.Path == "routing" && s.Reason == "routing_not_shareable" {
			found = true
		}
	}
	if !found {
		t.Errorf("report must name the stripped routing block: %+v", resp.Report)
	}
}

func TestHubImportInstallsPayloadAndStampsProvenance(t *testing.T) {
	mux, cfg := hubAPI(t)
	set := config.NewSetConfig()
	set.Name = "Shared"
	set.Targets.SNIDomains = []string{"example.com"}
	set.Faking.SNI = true
	set.Faking.SNIType = config.FakePayloadCapture
	set.Faking.PayloadFile = "captures/tls_www_google_com.bin"
	env, _, err := hubwire.Build(&set, hubwire.BuildOptions{ReadPayload: func(string) ([]byte, error) { return config.FakeSNI1, nil }})
	if err != nil {
		t.Fatal(err)
	}

	rec := postJSON(t, mux, "/api/hub/import", env)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var resp HubImportResponse
	decodeInto(t, rec, &resp)
	if resp.Set == nil || resp.Set.Hub == nil || resp.Set.Hub.Hash != env.Fingerprint {
		t.Fatalf("provenance not stamped: %+v", resp.Set)
	}
	if resp.Set.Id != "" || resp.Set.Name != "Shared" {
		t.Errorf("imported set must be unsaved and keep its title: %q %q", resp.Set.Id, resp.Set.Name)
	}
	if len(resp.Payloads) != 1 || !strings.HasPrefix(resp.Set.Faking.PayloadFile, "captures/") {
		t.Fatalf("payload not installed: %+v %q", resp.Payloads, resp.Set.Faking.PayloadFile)
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(cfg.ConfigPath), resp.Set.Faking.PayloadFile))
	if err != nil {
		t.Fatalf("installed payload is not on disk: %v", err)
	}
	if !bytes.Equal(data, config.FakeSNI1) {
		t.Errorf("installed payload differs from the shared one")
	}
	if got, err := cfg.ReadCapturePayload(resp.Set.Faking.PayloadFile); err != nil || !bytes.Equal(got, config.FakeSNI1) {
		t.Errorf("the set's payload reference must resolve through the config: %v", err)
	}
}

func TestHubImportRejectsOtherFormats(t *testing.T) {
	mux, _ := hubAPI(t)
	rec := postJSON(t, mux, "/api/hub/import", map[string]interface{}{"format": 7, "set": map[string]interface{}{}})
	expectCode(t, rec, http.StatusBadRequest, "unsupported_format")
}

func expectHubGateStatus(t *testing.T, rec *httptest.ResponseRecorder, enabled bool) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("a hub that is off or has no key is a state the status reports, expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var st struct {
		Enabled    *bool             `json:"enabled"`
		Configured *bool             `json:"configured"`
		URLs       []string          `json:"urls"`
		Mirrors    []string          `json:"mirrors"`
		SetMatches []json.RawMessage `json:"set_matches"`
	}
	decodeInto(t, rec, &st)
	if st.Enabled == nil || *st.Enabled != enabled || st.Configured == nil || *st.Configured {
		t.Fatalf("expected enabled=%v configured=false, got %s", enabled, rec.Body.String())
	}
	if st.URLs == nil || st.Mirrors == nil || st.SetMatches == nil {
		t.Fatalf("the UI reads urls, mirrors and set_matches as lists, got %s", rec.Body.String())
	}
}

func TestHubEndpointsAreGated(t *testing.T) {
	mux, cfg := hubAPI(t)
	previous := globalHubService
	SetHubService(nil)
	t.Cleanup(func() { SetHubService(previous) })
	builtin := hubwire.BuiltinHubKeys
	hubwire.BuiltinHubKeys = nil
	t.Cleanup(func() { hubwire.BuiltinHubKeys = builtin })

	expectHubGateStatus(t, getJSON(t, mux, "/api/hub/status"), false)
	expectCode(t, postJSON(t, mux, "/api/hub/share", HubShareRequest{SetID: "x"}), http.StatusConflict, "hub_disabled")
	expectCode(t, getJSON(t, mux, "/api/hub/identity"), http.StatusConflict, "hub_disabled")

	cfg.System.Hub.Enabled = true
	expectCode(t, getJSON(t, mux, "/api/hub/status"), http.StatusServiceUnavailable, "hub_unavailable")

	svc := hub.New(func() *config.Config { return cfg }, hub.Options{BuiltinBases: []string{}})
	SetHubService(svc)
	expectHubGateStatus(t, getJSON(t, mux, "/api/hub/status"), true)
	expectCode(t, getJSON(t, mux, "/api/hub/sets?domain=x"), http.StatusConflict, "hub_not_configured")
	expectCode(t, postJSON(t, mux, "/api/hub/sets/x/vote", HubVoteRequest{Kind: "works"}), http.StatusConflict, "hub_not_configured")
	expectCode(t, postJSON(t, mux, "/api/hub/groups/x/vote", HubVoteRequest{Kind: "works"}), http.StatusConflict, "hub_not_configured")

	signer, _ := hubwire.NewIdentity()
	cfg.System.Hub.PublicKey = signer.KeyID()
	rec := getJSON(t, mux, "/api/hub/status")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var st hub.Status
	decodeInto(t, rec, &st)
	if !st.Enabled || !st.Configured || st.KeyID == "" || st.Catalogue != nil || st.Outbox != 0 {
		t.Errorf("unexpected status %+v", st)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/hub/sync", strings.NewReader("{}"))
	req.Header.Set("Origin", "https://another.example")
	foreign := httptest.NewRecorder()
	mux.ServeHTTP(foreign, req)
	if foreign.Code == http.StatusForbidden {
		t.Fatalf("a foreign Origin must not be refused, the UI is often served from another host: %s", foreign.Body.String())
	}
}

func TestHubStatusNamesTheSetsThatMatchItsAddresses(t *testing.T) {
	env := newHubEnv(t)
	env.update(func(cfg *config.Config) {
		catchAll := config.NewSetConfig()
		catchAll.Name = "catch-all"
		catchAll.Targets.SNIDomains = []string{"regexp:.*"}
		catchAll.Enabled = true
		off := config.NewSetConfig()
		off.Name = "disabled"
		off.Targets.SNIDomains = []string{"b4core.app"}
		off.Enabled = false
		cfg.Sets = append(cfg.Sets, &catchAll, &off)
		cfg.System.Hub.URLs = []string{"https://mirror.example/base", env.hub.URL()}
	})
	rec := getJSON(t, env.mux, "/api/hub/status")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var st hubStatusResponse
	decodeInto(t, rec, &st)
	hosts := map[string]string{}
	for _, m := range st.SetMatches {
		hosts[m.Domain] = m.SetName
	}
	if hosts["mirror.example"] != "catch-all" || hosts["127.0.0.1"] != "catch-all" {
		t.Errorf("the enabled catch-all set must be reported for every hub host, got %+v", st.SetMatches)
	}
	for _, m := range st.SetMatches {
		if m.SetName == "disabled" {
			t.Errorf("a disabled set must not be reported: %+v", m)
		}
	}
}

func TestHubSyncEndpointReportsTheCatalogue(t *testing.T) {
	env := newHubEnv(t)
	set := hubStrategySet("Video", "youtube.com")
	cs, _ := hubtest.CatalogueSet(t, "yt-1", 1, &set, nil)
	env.hub.Publish(t, &hubwire.Catalogue{Epoch: 1, Seq: 1, Sets: []hubwire.CatalogueSet{cs}}, time.Now().Add(time.Hour))

	rec := postJSON(t, env.mux, "/api/hub/sync", map[string]interface{}{})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var st hub.Status
	decodeInto(t, rec, &st)
	if st.Catalogue == nil || st.Catalogue.Sets != 1 || st.LastSync == "" {
		t.Fatalf("sync must report the loaded catalogue: %+v", st)
	}

	env.hub.SetDown(true)
	expectCode(t, postJSON(t, env.mux, "/api/hub/sync", map[string]interface{}{}), http.StatusBadGateway, "sync_failed")
}

func TestHubApplyRefusesASetWhosePayloadCannotBeStored(t *testing.T) {
	env := newHubEnv(t)
	shared := hubStrategySet("Needs payload", "example.com")
	shared.Faking.SNIType = config.FakePayloadCapture
	shared.Faking.PayloadFile = "captures/tls_www_google_com.bin"
	cs, payloads := hubtest.CatalogueSet(t, "p-2", 1, &shared, func(string) ([]byte, error) { return config.FakeSNI1, nil })
	for _, p := range payloads {
		env.hub.AddBlob(p)
	}
	env.publish(t, cs)

	manager := capture.GetManager(env.api.getCfg())
	sum := sha256.Sum256(payloads[0].Data)
	for _, name := range []string{payloads[0].Domain, payloads[0].Domain + "-" + hex.EncodeToString(sum[:4])} {
		if err := manager.SaveUploadedCapture(payloads[0].Protocol, name, []byte("not the shared payload"), true); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { manager.DeleteCapture(payloads[0].Protocol, name) })
	}

	rec := postJSON(t, env.mux, "/api/hub/sets/p-2/apply", map[string]interface{}{})
	expectCode(t, rec, http.StatusInternalServerError, "payload_install_failed")
	if !strings.Contains(rec.Body.String(), `"path":"faking.payload_file"`) {
		t.Errorf("the error must name the payload slot, got %s", rec.Body.String())
	}
	if len(env.api.getCfg().Sets) != 0 {
		t.Errorf("no set may be created when the payload cannot be stored")
	}

	body := map[string]interface{}{}
	raw, _ := json.Marshal(cs.ToEnvelope())
	json.Unmarshal(raw, &body)
	body["payloads"] = []interface{}{map[string]interface{}{"sha256": payloads[0].SHA256, "protocol": payloads[0].Protocol, "domain": payloads[0].Domain, "size": payloads[0].Size, "data": payloads[0].Data}}
	expectCode(t, postJSON(t, env.mux, "/api/hub/import", body), http.StatusInternalServerError, "payload_install_failed")
}

func TestHubApplyCreatesSetWithPayloadAndStamp(t *testing.T) {
	env := newHubEnv(t)
	shared := hubStrategySet("Shared video", "youtube.com", "googlevideo.com")
	shared.Targets.GeoSiteCategories = []string{"youtube"}
	shared.Faking.SNIType = config.FakePayloadCapture
	shared.Faking.PayloadFile = "captures/tls_www_google_com.bin"
	cs, payloads := hubtest.CatalogueSet(t, "yt-1", 2, &shared, func(string) ([]byte, error) { return config.FakeSNI1, nil })
	if len(payloads) != 1 {
		t.Fatalf("the fixture must carry one payload, got %d", len(payloads))
	}
	for _, p := range payloads {
		env.hub.AddBlob(p)
	}
	env.publish(t, cs)

	old := hubStrategySet("Old", "youtube.com", "example.org")
	old.Id = "old-1"
	env.update(func(cfg *config.Config) { cfg.Sets = []*config.SetConfig{&old} })

	rec := postJSON(t, env.mux, "/api/hub/sets/yt-1/apply", map[string]interface{}{})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d (%s)", rec.Code, rec.Body.String())
	}
	var resp HubApplyResponse
	decodeInto(t, rec, &resp)
	if resp.ID == "" || resp.Name != "Shared video" {
		t.Fatalf("unexpected reply %+v", resp)
	}
	if len(resp.Moved) != 1 || resp.Moved[0].Domain != "youtube.com" || resp.Moved[0].SetId != "old-1" {
		t.Errorf("youtube.com must be released from the older set: %+v", resp.Moved)
	}
	if len(resp.Payloads) != 1 || !strings.HasPrefix(resp.Payloads[0].File, "captures/") {
		t.Errorf("payload must be installed: %+v", resp.Payloads)
	}
	geoWarned := false
	for _, w := range resp.Warnings {
		if w.Code == "geosite_missing" {
			geoWarned = true
		}
	}
	if !geoWarned {
		t.Errorf("dropping the geosite category must be reported: %+v", resp.Warnings)
	}

	cfg := env.api.getCfg()
	if len(cfg.Sets) != 2 || cfg.Sets[0].Id != resp.ID {
		t.Fatalf("the applied set must be saved in front: %+v", cfg.Sets)
	}
	applied := cfg.Sets[0]
	if applied.Hub == nil || applied.Hub.ID != "yt-1" || applied.Hub.Version != 2 || applied.Hub.Hash != cs.FP || applied.Hub.AppliedAt == "" {
		t.Fatalf("hub stamp missing or wrong: %+v (want fp %s)", applied.Hub, cs.FP)
	}
	if !applied.Enabled || applied.Faking.TTL != 7 || applied.Fragmentation.Strategy != "tls" {
		t.Errorf("strategy lost on apply: %+v", applied.Faking)
	}
	if len(applied.Targets.GeoSiteCategories) != 0 {
		t.Errorf("geosite categories must be dropped without a database: %v", applied.Targets.GeoSiteCategories)
	}
	if len(applied.Targets.DomainsToMatch) != 2 {
		t.Errorf("targets must be expanded for matching: %v", applied.Targets.DomainsToMatch)
	}
	data, err := cfg.ReadCapturePayload(applied.Faking.PayloadFile)
	if err != nil || !bytes.Equal(data, config.FakeSNI1) {
		t.Fatalf("installed payload must resolve through the config: %q %v", applied.Faking.PayloadFile, err)
	}
	if state := hubStateOf(cfg, applied); state != HubStateUnmodified {
		t.Errorf("a freshly applied set must read as unmodified, got %q", state)
	}
	if kept := env.localSet("old-1"); kept == nil || len(kept.Targets.SNIDomains) != 1 || kept.Targets.SNIDomains[0] != "example.org" {
		t.Errorf("older set must keep only its other domain: %+v", kept)
	}
	if _, err := os.Stat(cfg.ConfigPath); err != nil {
		t.Errorf("config must be saved to disk: %v", err)
	}

	rec = getJSON(t, env.mux, "/api/hub/sets?domain=www.youtube.com")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var list HubSetsResponse
	decodeInto(t, rec, &list)
	if list.Total != 1 || len(list.Sets) != 1 {
		t.Fatalf("expected one match, got %+v", list)
	}
	view := list.Sets[0]
	if view.ID != "yt-1" || view.Match == nil || view.Match.Via != hub.MatchViaDomain || view.Match.Entry != "youtube.com" {
		t.Errorf("unexpected match %+v", view.Match)
	}
	if view.Applied == nil || view.Applied.SetID != resp.ID || view.Applied.HubState != HubStateUnmodified {
		t.Errorf("the applied local set must be reported: %+v", view.Applied)
	}
	if len(view.Targets.Domains) != 2 || len(view.Targets.GeoSite) != 1 || view.Targets.IPCount != 0 || len(view.Payloads) != 1 || view.Flags == nil {
		t.Errorf("unexpected targets projection %+v %+v %v", view.Targets, view.Payloads, view.Flags)
	}

	rec = getJSON(t, env.mux, "/api/hub/sets/yt-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var one HubSet
	decodeInto(t, rec, &one)
	if one.Applied == nil || one.Match != nil || one.Display.Bucket != hubwire.BucketNone {
		t.Errorf("unexpected single set view %+v", one)
	}
	expectCode(t, getJSON(t, env.mux, "/api/hub/sets/missing"), http.StatusNotFound, "not_found")
	expectCode(t, postJSON(t, env.mux, "/api/hub/sets/missing/apply", map[string]interface{}{}), http.StatusNotFound, "not_found")
}

func TestHubSetsWidensTheSearchOnlyOnRequest(t *testing.T) {
	env := newHubEnv(t)
	named := hubCatalogueMember(t, "named", 1, "bob", "a.test")
	named.Title = "Adblock list"
	member := hubCatalogueMember(t, "member", 1, "alice", "b.test")
	member.Status = hubwire.SetStatusGrouped
	env.publishCatalogue(t, 1,
		[]hubwire.CatalogueSet{hubCatalogueMember(t, "sub", 1, "bob", "api.example.com"), hubCatalogueMember(t, "parent", 1, "bob", "example.com"), named, member},
		[]hubwire.CatalogueGroup{{ID: "G", Version: 1, Title: "My adblock", Author: "alice", Members: []hubwire.CatalogueGroupMember{{SetID: "member"}}}})

	var strict, wide HubSetsResponse
	decodeInto(t, getJSON(t, env.mux, "/api/hub/sets?domain=example.com"), &strict)
	if strict.Total != 1 || len(strict.Sets) != 1 || strict.Sets[0].ID != "parent" {
		t.Errorf("without wide only what covers the domain is listed, got %+v", strict)
	}
	decodeInto(t, getJSON(t, env.mux, "/api/hub/sets?domain=example.com&wide=true"), &wide)
	if wide.Total != 2 || len(wide.Sets) != 2 || wide.Sets[0].ID != "parent" || wide.Sets[1].ID != "sub" {
		t.Fatalf("with wide the partial matches follow the covering set, got %+v", wide)
	}
	if m := wide.Sets[1].Match; m == nil || m.Relation != "covers" || m.Entry != "api.example.com" {
		t.Errorf("a partial match names the subdomain, got %+v", m)
	}

	var strictName, wideName HubSetsResponse
	decodeInto(t, getJSON(t, env.mux, "/api/hub/sets?domain=adblock"), &strictName)
	if len(strictName.Sets) != 0 || len(strictName.Groups) != 0 {
		t.Errorf("without wide a name matches nothing, got %+v", strictName)
	}
	decodeInto(t, getJSON(t, env.mux, "/api/hub/sets?domain=adblock&wide=true"), &wideName)
	if len(wideName.Sets) != 1 || wideName.Sets[0].ID != "named" || wideName.Sets[0].Match == nil || wideName.Sets[0].Match.Via != hub.MatchViaTitle || len(wideName.Groups) != 1 {
		t.Errorf("with wide a name finds the set and the group, got %+v", wideName)
	}
}

func hubCoveredByID(covered []CoveredSet) map[string]CoveredSet {
	byID := make(map[string]CoveredSet, len(covered))
	for _, c := range covered {
		byID[c.SetId] = c
	}
	return byID
}

func hubApplyOK(t *testing.T, env *hubEnv, id string, body map[string]interface{}) HubApplyResponse {
	t.Helper()
	rec := postJSON(t, env.mux, "/api/hub/sets/"+id+"/apply", body)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d (%s)", rec.Code, rec.Body.String())
	}
	var resp HubApplyResponse
	decodeInto(t, rec, &resp)
	if resp.Moved == nil || slices.ContainsFunc(resp.Covered, func(c CoveredSet) bool { return c.Domains == nil }) {
		t.Errorf("the reply holds lists, never null: %+v", resp)
	}
	return resp
}

func TestHubApplyReportsTheSetsWhoseCategoriesItTakes(t *testing.T) {
	env := newHubEnv(t)
	geosite, geoip := writeTestGeoSite(t), writeTestGeoIP(t)
	env.api.geodataManager = geodat.NewGeodataManager(geosite, geoip)

	shared := hubStrategySet("video")
	shared.Targets.GeoSiteCategories = []string{"youtube", "netflix"}
	shared.Targets.GeoIpCategories = []string{"cloudflare"}
	cs, _ := hubtest.CatalogueSet(t, "vid-1", 1, &shared, nil)
	wider := hubStrategySet("video")
	wider.Targets.GeoSiteCategories = []string{"youtube", "netflix", "google"}
	wider.Targets.GeoIpCategories = []string{"cloudflare"}
	next, _ := hubtest.CatalogueSet(t, "vid-1", 2, &wider, nil)
	env.publish(t, cs)

	same := hubStrategySet("video")
	same.Id = "local-same"
	same.Targets.GeoSiteCategories = []string{"YouTube", "netflix"}
	same.Targets.GeoIpCategories = []string{"cloudflare"}
	mixed := hubStrategySet("mixed", "example.org")
	mixed.Id = "local-mixed"
	mixed.Targets.GeoSiteCategories = []string{"netflix", "google"}
	scoped := hubStrategySet("tablet")
	scoped.Id = "local-scoped"
	scoped.Targets.GeoSiteCategories = []string{"youtube"}
	scoped.Targets.SourceDevices = []string{"aa:bb:cc:dd:ee:ff"}
	off := hubStrategySet("off")
	off.Id = "local-off"
	off.Enabled = false
	off.Targets.GeoSiteCategories = []string{"youtube"}
	apart := hubStrategySet("apart", "example.net")
	apart.Id = "local-apart"
	env.update(func(cfg *config.Config) {
		cfg.System.Geo.GeoSitePath, cfg.System.Geo.GeoIpPath = geosite, geoip
		cfg.Sets = []*config.SetConfig{&same, &mixed, &scoped, &off, &apart}
		for _, set := range cfg.Sets {
			env.api.loadTargetsForSetCached(set)
		}
	})

	resp := hubApplyOK(t, env, "vid-1", map[string]interface{}{})
	if len(resp.Moved) != 0 {
		t.Errorf("no domain is listed twice, so nothing moves: %+v", resp.Moved)
	}
	covered := hubCoveredByID(resp.Covered)
	if len(resp.Covered) != 2 {
		t.Fatalf("exactly the two sets that lose categories must be reported: %+v", resp.Covered)
	}
	if got := covered["local-same"]; got.SetName != "video" || !slices.Equal(got.GeoSite, []string{"YouTube", "netflix"}) || !slices.Equal(got.GeoIP, []string{"cloudflare"}) || len(got.ASNs) != 0 || !got.Idle {
		t.Errorf("the set with the same categories lost all of them and matches nothing: %+v", got)
	}
	if got := covered["local-mixed"]; !slices.Equal(got.GeoSite, []string{"netflix"}) || len(got.GeoIP) != 0 || got.Idle {
		t.Errorf("the set that keeps a category and a domain of its own lost only netflix: %+v", got)
	}
	if raw, _ := json.Marshal(covered["local-mixed"]); !strings.Contains(string(raw), `"geoip":[],"asns":[]`) {
		t.Errorf("empty lists must be arrays in the reply, not null: %s", raw)
	}

	cfg := env.api.getCfg()
	if cfg.Sets[0].Id != resp.ID || cfg.Sets[1].Id != "local-same" || !cfg.Sets[1].Enabled {
		t.Fatalf("the applied set goes in front and the local sets stay as they were: %+v", cfg.Sets)
	}
	matcher := sni.NewSuffixSet(cfg.Sets)
	if _, owner := matcher.MatchSNIWithSource("www.youtube.com", ""); owner == nil || owner.Id != resp.ID {
		t.Errorf("the category must match the applied set, which is what the reply claims: %v", owner)
	}
	if _, owner := matcher.MatchSNIWithSource("www.youtube.com", "aa:bb:cc:dd:ee:ff"); owner == nil || owner.Id != "local-scoped" {
		t.Errorf("a set bound to a device keeps its traffic, so it must not be reported: %v", owner)
	}

	if again := hubApplyOK(t, env, "vid-1", map[string]interface{}{"replace": resp.ID}); len(again.Covered) != 0 {
		t.Errorf("replacing a set with the same targets takes nothing new: %+v", again.Covered)
	}

	env.hub.Publish(t, &hubwire.Catalogue{Epoch: 1, Seq: 2, Sets: []hubwire.CatalogueSet{next}}, time.Now().Add(time.Hour))
	if _, err := env.svc.Sync(context.Background()); err != nil {
		t.Fatalf("sync: %v", err)
	}
	updated := hubApplyOK(t, env, "vid-1", map[string]interface{}{"replace": resp.ID})
	if len(updated.Covered) != 1 || updated.Covered[0].SetId != "local-mixed" || !slices.Equal(updated.Covered[0].GeoSite, []string{"google"}) || updated.Covered[0].Idle {
		t.Errorf("the new version adds google, so only that category is news: %+v", updated.Covered)
	}
}

func TestHubApplyLeavesASetInUseOnThePortsTheAppliedSetLeavesOut(t *testing.T) {
	env := newHubEnv(t)
	geosite, geoip := writeTestGeoSite(t), writeTestGeoIP(t)
	env.api.geodataManager = geodat.NewGeodataManager(geosite, geoip)
	local := hubStrategySet("local")
	local.Id = "local"
	local.Targets.GeoSiteCategories = []string{"youtube"}
	env.update(func(cfg *config.Config) {
		cfg.System.Geo.GeoSitePath, cfg.System.Geo.GeoIpPath = geosite, geoip
		cfg.Sets = []*config.SetConfig{&local}
		env.api.loadTargetsForSetCached(&local)
	})

	applied := ""
	for i, step := range []struct {
		name, category, tcp string
		reported            bool
		geosite             []string
		idle                bool
		https               string
	}{
		{name: "HTTPS stays with the local set", category: "youtube", tcp: "80", reported: true, geosite: []string{"youtube"}, https: "local"},
		{name: "the update takes the last captured port", category: "youtube", tcp: "443", reported: true, idle: true, https: "applied"},
		{name: "a port only the update captures is no news", category: "youtube", tcp: "443,8443", https: "applied"},
		{name: "another category leaves the local set alone", category: "netflix", tcp: "443,8443", https: "local"},
		{name: "a port captured only before the update does not count", category: "youtube", tcp: "443", reported: true, geosite: []string{"youtube"}, idle: true, https: "applied"},
	} {
		shared := hubStrategySet("video")
		shared.Targets.GeoSiteCategories = []string{step.category}
		shared.TCP.DPortFilter, shared.UDP.DPortFilter = step.tcp, "443"
		cs, _ := hubtest.CatalogueSet(t, "vid-1", i+1, &shared, nil)
		env.hub.Publish(t, &hubwire.Catalogue{Epoch: 1, Seq: int64(i + 1), Sets: []hubwire.CatalogueSet{cs}}, time.Now().Add(time.Hour))
		if _, err := env.svc.Sync(context.Background()); err != nil {
			t.Fatalf("sync: %v", err)
		}
		body := map[string]interface{}{}
		if applied != "" {
			body["replace"] = applied
		}
		resp := hubApplyOK(t, env, "vid-1", body)
		applied = resp.ID

		switch {
		case !step.reported && len(resp.Covered) == 0:
		case step.reported && len(resp.Covered) == 1 && slices.Equal(resp.Covered[0].GeoSite, step.geosite) && resp.Covered[0].Idle == step.idle:
		default:
			t.Errorf("%s: want reported %v with geosite %v and idle %v, got %+v", step.name, step.reported, step.geosite, step.idle, resp.Covered)
		}
		owner := applied
		if step.https == "local" {
			owner = "local"
		}
		if _, set := sni.NewSuffixSet(env.api.getCfg().Sets).MatchSNIOnPort("www.youtube.com", "", 0x0304, 4, sni.TakesTCPPort(443)); set == nil || set.Id != owner {
			t.Errorf("%s: HTTPS must match the %s set, got %v", step.name, step.https, set)
		}
	}
}

func TestHubApplyWithAPortFilterLeavesDomainsInTheOtherSets(t *testing.T) {
	env := newHubEnv(t)
	env.api.mux.HandleFunc("/api/sets/batch-delete", env.api.handleBatchDeleteSets)
	only := hubStrategySet("only", "Video.example")
	only.Id = "only"
	wider := hubStrategySet("wider", "video.example", "kept.example")
	wider.Id = "wider"
	web := hubStrategySet("web", "web.example")
	web.Id = "web"
	web.TCP.DPortFilter = "80,443"
	env.update(func(cfg *config.Config) {
		cfg.Sets = []*config.SetConfig{&only, &wider, &web}
		for _, set := range cfg.Sets {
			env.api.loadTargetsForSetCached(set)
		}
	})
	owner := func(host string, port uint16) string {
		if _, set := sni.NewSuffixSet(env.api.getCfg().Sets).MatchSNIOnPort(host, "", 0x0304, 4, sni.TakesTCPPort(port)); set != nil {
			return set.Id
		}
		return ""
	}

	type covered struct {
		id      string
		domains []string
		idle    bool
	}
	applied, moved := "", []DomainReassignment{}
	for i, step := range []struct {
		name, tcp, udp, tls string
		moved               []string
		covered             []covered
		http, https         string
	}{
		{name: "a set for TLS 1.3 over HTTPS", tcp: "443", udp: "443", tls: "1.3", covered: []covered{{"only", []string{"Video.example"}, false}, {"wider", []string{"video.example"}, false}}, http: "only", https: "applied"},
		{name: "an update for plain HTTP", tcp: "80", covered: []covered{{"only", []string{"Video.example"}, false}, {"wider", []string{"video.example"}, false}}, http: "applied", https: "only"},
		{name: "the same ports again", tcp: "80", http: "applied", https: "only"},
		{name: "an update for both protocols", tcp: "80,443", udp: "443", covered: []covered{{"only", []string{"Video.example"}, true}, {"wider", []string{"video.example"}, false}}, http: "applied", https: "applied"},
		{name: "an update for QUIC alone", udp: "443", http: "applied", https: "applied"},
		{name: "an update without a port filter", moved: []string{"only", "wider"}, http: "applied", https: "applied"},
	} {
		shared := hubStrategySet("video", "video.example")
		shared.TCP.DPortFilter, shared.UDP.DPortFilter, shared.Targets.TLSVersion = step.tcp, step.udp, step.tls
		cs, _ := hubtest.CatalogueSet(t, "vid-1", i+1, &shared, nil)
		env.hub.Publish(t, &hubwire.Catalogue{Epoch: 1, Seq: int64(i + 1), Sets: []hubwire.CatalogueSet{cs}}, time.Now().Add(time.Hour))
		if _, err := env.svc.Sync(context.Background()); err != nil {
			t.Fatalf("sync: %v", err)
		}
		body := map[string]interface{}{}
		if applied != "" {
			body["replace"] = applied
		}
		resp := hubApplyOK(t, env, "vid-1", body)
		applied, moved = resp.ID, resp.Moved

		from := []string{}
		for _, m := range moved {
			from = append(from, m.SetId)
		}
		if !slices.Equal(from, step.moved) {
			t.Errorf("%s: want the domain moved out of %v, got %+v", step.name, step.moved, moved)
		}
		if listed := slices.Contains(env.localSet("wider").Targets.SNIDomains, "video.example"); listed != (len(step.moved) == 0) {
			t.Errorf("%s: the other set lists the domain: %v", step.name, listed)
		}
		if !slices.EqualFunc(resp.Covered, step.covered, func(got CoveredSet, want covered) bool {
			return got.SetId == want.id && slices.Equal(got.Domains, want.domains) && got.Idle == want.idle
		}) {
			t.Errorf("%s: want %+v reported, got %+v", step.name, step.covered, resp.Covered)
		}
		for port, want := range map[uint16]string{80: step.http, 443: step.https} {
			if want == "applied" {
				want = applied
			}
			if got := owner("video.example", port); got != want {
				t.Errorf("%s: port %d must match %q, got %q", step.name, port, want, got)
			}
		}
	}

	rec := postJSON(t, env.mux, "/api/sets/batch-delete", map[string]interface{}{"ids": []string{applied}, "restore": moved})
	if rec.Code != http.StatusOK {
		t.Fatalf("undo: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if got := owner("video.example", 443); got != "only" || !slices.Contains(env.localSet("wider").Targets.SNIDomains, "video.example") {
		t.Errorf("undo gives the moved domain back to both sets, HTTPS matches %q", got)
	}
}

func TestHubApplyOffersReplaceOnlyWhereTheSetKeepsItsTargets(t *testing.T) {
	geosite, geoip := writeTestGeoSite(t), writeTestGeoIP(t)
	idle := func() *config.SetConfig {
		set := hubStrategySet("idle", "b.example")
		set.Id = "idle"
		return &set
	}
	other := func(change func(*config.SetConfig)) *config.SetConfig {
		set := hubStrategySet("other", "kept.example")
		set.Id = "other"
		change(&set)
		return &set
	}
	domain := func(set *config.SetConfig) { set.Targets.SNIDomains = append(set.Targets.SNIDomains, "A.example") }
	for name, c := range map[string]struct {
		sets        []*config.SetConfig
		ports       string
		replaceable bool
	}{
		"nothing above":                {sets: []*config.SetConfig{idle()}, ports: "443", replaceable: true},
		"an unrelated set above":       {sets: []*config.SetConfig{other(func(*config.SetConfig) {}), idle()}, ports: "443", replaceable: true},
		"a shared domain above":        {sets: []*config.SetConfig{other(domain), idle()}, ports: "443"},
		"a shared domain below":        {sets: []*config.SetConfig{idle(), other(domain)}, ports: "443", replaceable: true},
		"a domain moved out of above":  {sets: []*config.SetConfig{other(domain), idle()}, replaceable: true},
		"a shared category above":      {sets: []*config.SetConfig{other(func(set *config.SetConfig) { set.Targets.GeoSiteCategories = []string{"youtube"} }), idle()}},
		"a domain of the category":     {sets: []*config.SetConfig{other(func(set *config.SetConfig) { set.Targets.SNIDomains = append(set.Targets.SNIDomains, "youtube.com") }), idle()}, ports: "443"},
		"a switched-off set above":     {sets: []*config.SetConfig{other(func(set *config.SetConfig) { domain(set); set.Enabled = false }), idle()}, ports: "443", replaceable: true},
		"a set limited to a device":    {sets: []*config.SetConfig{other(func(set *config.SetConfig) { domain(set); set.Targets.SourceDevices = []string{"aa:bb:cc:dd:ee:ff"} }), idle()}, ports: "443", replaceable: true},
		"a shared domain further away": {sets: []*config.SetConfig{other(domain), other(func(set *config.SetConfig) { set.Id, set.Name = "between", "between" }), idle()}, ports: "443"},
		"a pattern above":              {sets: []*config.SetConfig{other(func(set *config.SetConfig) { set.Targets.SNIDomains = []string{`regexp:(^|\.)a\.example$`} }), idle()}, ports: "443"},
		"unrelated addresses above":    {sets: []*config.SetConfig{other(func(set *config.SetConfig) { set.Targets.IPs = []string{"192.0.2.0/24"} }), idle()}, ports: "443", replaceable: true},
		"IP priority above": {sets: []*config.SetConfig{other(func(set *config.SetConfig) {
			set.Targets.IPs, set.Targets.IPPriority = []string{"192.0.2.0/24"}, true
		}), idle()}, ports: "443"},
		"a shared domain right above": {sets: []*config.SetConfig{other(func(set *config.SetConfig) { set.Id, set.Name = "first", "first" }), other(domain), idle()}, ports: "443"},
	} {
		t.Run(name, func(t *testing.T) {
			env := newHubEnv(t)
			env.api.geodataManager = geodat.NewGeodataManager(geosite, geoip)
			env.update(func(cfg *config.Config) {
				cfg.System.Geo.GeoSitePath, cfg.System.Geo.GeoIpPath = geosite, geoip
				cfg.Sets = c.sets
				for _, set := range cfg.Sets {
					env.api.loadTargetsForSetCached(set)
				}
			})
			shared := hubStrategySet("video", "a.example", "b.example")
			shared.Targets.GeoSiteCategories = []string{"youtube"}
			shared.TCP.DPortFilter, shared.UDP.DPortFilter = c.ports, c.ports
			cs, _ := hubtest.CatalogueSet(t, "vid-1", 1, &shared, nil)
			env.publish(t, cs)

			copied := hubApplyOK(t, env, "vid-1", nil)
			row := slices.IndexFunc(copied.Covered, func(c CoveredSet) bool { return c.SetId == "idle" })
			if row < 0 || !copied.Covered[row].Idle || copied.Covered[row].Replaceable != c.replaceable {
				t.Fatalf("want the idle set reported with replaceable %v, got %+v", c.replaceable, copied.Covered)
			}
			for _, got := range copied.Covered {
				if got.Replaceable && !got.Idle {
					t.Errorf("a set in use is never replaceable, got %+v", got)
				}
			}

			replaced := hubApplyOK(t, env, "vid-1", map[string]interface{}{"replace": "idle", "discard": copied.ID})
			kept, matcher := true, sni.NewSuffixSet(env.api.getCfg().Sets)
			_, byAddress, prefix := matcher.MatchIPWithSourceDetail(net.ParseIP("192.0.2.5"), "")
			for _, host := range []string{"a.example", "b.example", "www.youtube.com"} {
				_, set := matcher.MatchSNIOnPort(host, "", 0x0304, 4, sni.TakesTCPPort(443))
				kept = kept && set != nil && set.Id == replaced.ID && !matcher.AddressHolds(byAddress, prefix, set, "")
			}
			if kept != c.replaceable {
				t.Errorf("after Replace the community set keeps its targets: %v, the dialog said %v", kept, c.replaceable)
			}
		})
	}
}

func TestHubApplyReportsASetLeftWithoutTargets(t *testing.T) {
	env := newHubEnv(t)
	shared := hubStrategySet("Shared video", "youtube.com", "googlevideo.com")
	cs, _ := hubtest.CatalogueSet(t, "yt-2", 1, &shared, nil)
	env.publish(t, cs)

	emptied := hubStrategySet("Only video", "youtube.com")
	emptied.Id = "local-emptied"
	kept := hubStrategySet("Video and more", "googlevideo.com", "example.org")
	kept.Id = "local-kept"
	blank := hubStrategySet("Blank")
	blank.Id = "local-blank"
	below := hubStrategySet("Below", "youtube.com")
	below.Id = "local-below"
	env.update(func(cfg *config.Config) {
		cfg.Sets = []*config.SetConfig{&emptied, &kept, &blank}
		for _, set := range cfg.Sets {
			env.api.loadTargetsForSetCached(set)
		}
	})

	resp := hubApplyOK(t, env, "yt-2", map[string]interface{}{})
	if len(resp.Moved) != 2 {
		t.Fatalf("both listed domains must move: %+v", resp.Moved)
	}
	if len(resp.Covered) != 1 || resp.Covered[0].SetId != "local-emptied" || !resp.Covered[0].Idle || len(resp.Covered[0].GeoSite) != 0 {
		t.Errorf("only the set that lost its last domain is left matching nothing: %+v", resp.Covered)
	}

	env.update(func(cfg *config.Config) {
		env.api.loadTargetsForSetCached(&below)
		cfg.Sets = append([]*config.SetConfig{&below}, cfg.Sets...)
	})
	above := hubApplyOK(t, env, "yt-2", map[string]interface{}{"replace": resp.ID})
	if len(above.Covered) != 0 {
		t.Errorf("a set above the replaced one is not covered by it: %+v", above.Covered)
	}
}

func TestHubApplyReplaceRemovesTheEarlierCopyInTheSameSave(t *testing.T) {
	env := newHubEnv(t)
	shared := hubStrategySet("Shared video", "youtube.com")
	shared.Faking.SNIType = config.FakePayloadCapture
	shared.Faking.PayloadFile = "captures/tls_www_google_com.bin"
	cs, payloads := hubtest.CatalogueSet(t, "yt-3", 1, &shared, func(string) ([]byte, error) { return config.FakeSNI1, nil })
	for _, p := range payloads {
		env.hub.AddBlob(p)
	}
	env.publish(t, cs)

	local := hubStrategySet("Only video", "youtube.com")
	local.Id = "local-1"
	other := hubStrategySet("Other", "example.org")
	other.Id = "local-2"
	env.update(func(cfg *config.Config) {
		cfg.Sets = []*config.SetConfig{&local, &other}
		for _, set := range cfg.Sets {
			env.api.loadTargetsForSetCached(set)
		}
	})

	first := hubApplyOK(t, env, "yt-3", map[string]interface{}{})
	if len(first.Covered) != 1 || first.Covered[0].SetId != "local-1" || !first.Covered[0].Idle {
		t.Fatalf("the local set lost its only domain to the copy: %+v", first.Covered)
	}
	owner := func() string {
		_, set := sni.NewSuffixSet(env.api.getCfg().Sets).MatchSNI("youtube.com")
		if set == nil {
			return ""
		}
		return set.Id
	}
	replace := map[string]interface{}{"replace": "local-1", "discard": first.ID}

	env.hub.SetDown(true)
	expectCode(t, postJSON(t, env.mux, "/api/hub/sets/yt-3/apply", replace), http.StatusBadGateway, "hub_unreachable")
	if cfg := env.api.getCfg(); len(cfg.Sets) != 3 || cfg.Sets[0].Id != first.ID {
		t.Fatalf("a replace that fails must leave the copy where it was: %+v", cfg.Sets)
	}
	if got := owner(); got != first.ID {
		t.Fatalf("after a failed replace the copy must still handle youtube.com, got %q", got)
	}
	env.hub.SetDown(false)

	for name, body := range map[string]map[string]interface{}{
		"without replace":      {"discard": first.ID},
		"the replaced set":     {"replace": "local-1", "discard": "local-1"},
		"not a copy of yt-3":   {"replace": "local-1", "discard": "local-2"},
		"a set that is gone":   {"replace": "local-1", "discard": "missing"},
		"replace that is gone": {"replace": "missing", "discard": first.ID},
	} {
		rec := postJSON(t, env.mux, "/api/hub/sets/yt-3/apply", body)
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
			t.Errorf("discard %s: expected a refusal, got %d (%s)", name, rec.Code, rec.Body.String())
		}
		if len(env.api.getCfg().Sets) != 3 {
			t.Fatalf("discard %s: a refused request must change nothing: %+v", name, env.api.getCfg().Sets)
		}
	}

	done := hubApplyOK(t, env, "yt-3", replace)
	cfg := env.api.getCfg()
	if len(cfg.Sets) != 2 || cfg.Sets[0].Id != "local-1" || cfg.Sets[1].Id != "local-2" || done.ID != "local-1" {
		t.Fatalf("the hub set must stand where the local set stood and the copy must be gone: %+v", cfg.Sets)
	}
	if cfg.Sets[0].Hub == nil || cfg.Sets[0].Hub.ID != "yt-3" || env.localSet(first.ID) != nil {
		t.Errorf("the replaced set must carry the hub stamp, and the copy must not survive: %+v", cfg.Sets[0].Hub)
	}
	if len(done.Moved) != 0 || len(done.Covered) != 0 {
		t.Errorf("the copy already handled these targets, so nothing is news: moved %+v covered %+v", done.Moved, done.Covered)
	}
	if got := owner(); got != "local-1" {
		t.Errorf("youtube.com must be handled by the replaced set, got %q", got)
	}
}

func TestHubApplyDoesNotCallAnEscalationBackupIdle(t *testing.T) {
	apply := func(t *testing.T, primaryEnabled bool) HubApplyResponse {
		env := newHubEnv(t)
		shared := hubStrategySet("Video", "youtube.com")
		cs, _ := hubtest.CatalogueSet(t, "set-video", 1, &shared, nil)
		env.publish(t, cs)

		primary := hubStrategySet("Primary", "example.org")
		primary.Id = "local-primary"
		primary.Enabled = primaryEnabled
		primary.Escalate.To = "local-backup"
		backup := hubStrategySet("Backup", "youtube.com")
		backup.Id = "local-backup"
		env.update(func(cfg *config.Config) {
			cfg.Sets = []*config.SetConfig{&primary, &backup}
			for _, set := range cfg.Sets {
				env.api.loadTargetsForSetCached(set)
			}
		})
		resp := hubApplyOK(t, env, "set-video", map[string]interface{}{})
		if len(resp.Moved) != 1 || resp.Moved[0].SetId != "local-backup" {
			t.Fatalf("youtube.com must move out of the backup: %+v", resp.Moved)
		}
		return resp
	}

	if linked := apply(t, true); len(linked.Covered) != 0 {
		t.Errorf("an enabled set escalates to the backup, so it still handles connections and must not be offered for Disable: %+v", linked.Covered)
	}
	unlinked := apply(t, false)
	if len(unlinked.Covered) != 1 || unlinked.Covered[0].SetId != "local-backup" || !unlinked.Covered[0].Idle {
		t.Errorf("with the escalating set disabled nothing reaches the backup, so it is idle: %+v", unlinked.Covered)
	}
}

func TestHubApplyDoesNotCallASetB4UsesItselfIdle(t *testing.T) {
	for name, c := range map[string]struct {
		choose func(*config.Config)
		idle   bool
	}{
		"not chosen": {choose: func(*config.Config) {}, idle: true},
		"Telegram":   {choose: func(cfg *config.Config) { cfg.System.MTProto.UpstreamSet = "local" }},
		"AI Assistant": {choose: func(cfg *config.Config) {
			cfg.System.AI.Enabled, cfg.System.AI.UpstreamSet = true, "local"
		}},
	} {
		t.Run(name, func(t *testing.T) {
			env := newHubEnv(t)
			shared := hubStrategySet("Video", "youtube.com")
			cs, _ := hubtest.CatalogueSet(t, "set-video", 1, &shared, nil)
			env.publish(t, cs)
			local := hubStrategySet("Proxy", "youtube.com")
			local.Id = "local"
			local.Routing = config.RoutingConfig{Enabled: true, Mode: config.RoutingModeProxy, Upstream: config.UpstreamProxyConfig{Host: "192.0.2.1", Port: 1080}}
			env.update(func(cfg *config.Config) {
				c.choose(cfg)
				cfg.Sets = []*config.SetConfig{&local}
				env.api.loadTargetsForSetCached(&local)
			})
			resp := hubApplyOK(t, env, "set-video", map[string]interface{}{})
			if len(resp.Moved) != 1 {
				t.Fatalf("the only domain must move to the applied set: %+v", resp.Moved)
			}
			if idle := len(resp.Covered) == 1 && resp.Covered[0].Idle; idle != c.idle {
				t.Errorf("want idle %v for the proxy set left without targets, got %+v", c.idle, resp.Covered)
			}
		})
	}
}

func TestHubApplyReplaceComparesWithTheCopyOnlyBelowIt(t *testing.T) {
	apply := func(t *testing.T, copyOnTop bool) HubApplyResponse {
		env := newHubEnv(t)
		shared := hubStrategySet("Video", "youtube.com", "example.org")
		cs, _ := hubtest.CatalogueSet(t, "set-video", 1, &shared, nil)
		env.publish(t, cs)

		local := hubStrategySet("Only video", "youtube.com")
		local.Id = "local-1"
		middle := hubStrategySet("Middle", "example.org")
		middle.Id = "local-2"
		earlier := hubStrategySet("Video", "youtube.com", "example.org")
		earlier.Id = "copy-1"
		earlier.Hub = &config.HubOrigin{ID: "set-video", Version: 1}

		order := []*config.SetConfig{&local, &middle, &earlier}
		if copyOnTop {
			order = []*config.SetConfig{&earlier, &local, &middle}
		}
		env.update(func(cfg *config.Config) {
			cfg.Sets = order
			for _, set := range cfg.Sets {
				env.api.loadTargetsForSetCached(set)
			}
		})
		resp := hubApplyOK(t, env, "set-video", map[string]interface{}{"replace": "local-1", "discard": "copy-1"})
		if len(resp.Moved) != 1 || resp.Moved[0].SetId != "local-2" {
			t.Fatalf("example.org must move out of the set below the replaced one: %+v", resp.Moved)
		}
		return resp
	}

	below := apply(t, false)
	if len(below.Covered) != 1 || below.Covered[0].SetId != "local-2" || !below.Covered[0].Idle {
		t.Errorf("a copy that stood below the set took nothing from it, so losing its last domain to the replaced set is news: %+v", below.Covered)
	}
	if onTop := apply(t, true); len(onTop.Covered) != 0 {
		t.Errorf("a copy that stood above the set already handled its domain, so the replace reports nothing: %+v", onTop.Covered)
	}
}

type hubBlobGate struct {
	next    http.RoundTripper
	armed   atomic.Bool
	entered chan struct{}
	release chan struct{}
	reached sync.Once
	opened  sync.Once
}

func (g *hubBlobGate) RoundTrip(r *http.Request) (*http.Response, error) {
	if g.armed.Load() && strings.Contains(r.URL.Path, hubwire.PathBlob) {
		g.reached.Do(func() { close(g.entered) })
		<-g.release
	}
	return g.next.RoundTrip(r)
}

func (g *hubBlobGate) open() {
	g.opened.Do(func() { close(g.release) })
}

func TestHubApplyRefusesADiscardWhoseCopyWasReplacedMeanwhile(t *testing.T) {
	gate := &hubBlobGate{entered: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(gate.open)
	env := newHubEnvVia(t, func(next http.RoundTripper) http.RoundTripper {
		gate.next = next
		return gate
	})

	video := hubStrategySet("Video", "youtube.com")
	video.Faking.SNIType = config.FakePayloadCapture
	video.Faking.PayloadFile = "captures/tls_www_google_com.bin"
	csVideo, payloads := hubtest.CatalogueSet(t, "set-video", 1, &video, func(string) ([]byte, error) { return config.FakeSNI1, nil })
	for _, p := range payloads {
		env.hub.AddBlob(p)
	}
	other := hubStrategySet("Other", "example.net")
	csOther, _ := hubtest.CatalogueSet(t, "set-other", 1, &other, nil)
	env.publish(t, csVideo, csOther)

	local := hubStrategySet("Only video", "youtube.com")
	local.Id = "local-1"
	env.update(func(cfg *config.Config) {
		cfg.Sets = []*config.SetConfig{&local}
		env.api.loadTargetsForSetCached(cfg.Sets[0])
	})
	first := hubApplyOK(t, env, "set-video", map[string]interface{}{})

	gate.armed.Store(true)
	paused := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		raw, _ := json.Marshal(map[string]interface{}{"replace": "local-1", "discard": first.ID})
		rec := httptest.NewRecorder()
		env.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/hub/sets/set-video/apply", bytes.NewReader(raw)))
		paused <- rec
	}()
	select {
	case <-gate.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the replace never reached the payload fetch")
	}
	gate.armed.Store(false)

	hubApplyOK(t, env, "set-other", map[string]interface{}{"replace": first.ID})
	gate.open()

	expectCode(t, <-paused, http.StatusBadRequest, "bad_request")
	cfg := env.api.getCfg()
	if len(cfg.Sets) != 2 {
		t.Fatalf("a refused replace must leave both sets: %+v", cfg.Sets)
	}
	if kept := env.localSet(first.ID); kept == nil || kept.Hub == nil || kept.Hub.ID != "set-other" {
		t.Errorf("the set that took another hub set meanwhile is no copy of set-video and must stay: %+v", kept)
	}
	if kept := env.localSet("local-1"); kept == nil || kept.Hub != nil {
		t.Errorf("the local set must not be replaced by a refused request: %+v", kept)
	}
}

func hubDSCPOffWarning(ws []hubwire.Warning) (hubwire.Warning, bool) {
	for _, w := range ws {
		if w.Code == "dscp_off" {
			return w, true
		}
	}
	return hubwire.Warning{}, false
}

func TestHubApplyReplaceKeepsTheLocalEscalation(t *testing.T) {
	env := newHubEnv(t)
	shared := hubStrategySet("Shared video", "youtube.com")
	cs, _ := hubtest.CatalogueSet(t, "yt-9", 1, &shared, nil)
	env.publish(t, cs)

	local := hubStrategySet("Video here", "youtube.com")
	local.Id = "local-1"
	local.Targets.DomainsToMatch = []string{"youtube.com"}
	local.Escalate = config.EscalateConfig{To: "fallback", RstThreshold: 5}
	fallback := hubStrategySet("Fallback", "fallback.example")
	fallback.Id = "fallback"
	fallback.Targets.DomainsToMatch = []string{"fallback.example"}
	env.update(func(cfg *config.Config) { cfg.Sets = []*config.SetConfig{&local, &fallback} })

	rec := postJSON(t, env.mux, "/api/hub/sets/yt-9/apply", map[string]interface{}{"replace": "local-1"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d (%s)", rec.Code, rec.Body.String())
	}
	if got := env.localSet("local-1").Escalate; got != (config.EscalateConfig{To: "fallback", RstThreshold: 5}) {
		t.Errorf("the replaced set must keep its own escalation link, got %+v", got)
	}
}

func TestHubApplyReplaceKeepsTheLocalDSCP(t *testing.T) {
	env := newHubEnv(t)
	shared := hubStrategySet("Shared video", "youtube.com")
	cs, _ := hubtest.CatalogueSet(t, "yt-9", 1, &shared, nil)
	env.publish(t, cs)

	plain := hubStrategySet("Video here", "youtube.com")
	plain.Id = "local-1"
	plain.Targets.DomainsToMatch = []string{"youtube.com"}
	plain.DSCP = config.SetDSCPConfig{Enabled: true, Value: 31}
	proxied := hubStrategySet("Video by proxy", "googlevideo.com")
	proxied.Id = "local-2"
	proxied.Targets.DomainsToMatch = []string{"googlevideo.com"}
	proxied.Routing = config.RoutingConfig{Enabled: true, Mode: config.RoutingModeProxy, Upstream: config.UpstreamProxyConfig{Host: "10.0.0.9", Port: 1080}}
	proxied.DSCP = config.SetDSCPConfig{Enabled: true, Value: 25}
	env.update(func(cfg *config.Config) { cfg.Sets = []*config.SetConfig{&plain, &proxied} })

	rec := postJSON(t, env.mux, "/api/hub/sets/yt-9/apply", map[string]interface{}{"replace": "local-1"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d (%s)", rec.Code, rec.Body.String())
	}
	var resp HubApplyResponse
	decodeInto(t, rec, &resp)
	if w, ok := hubDSCPOffWarning(resp.Warnings); ok {
		t.Errorf("a DSCP value that applied before the replace must stay on without a warning: %+v", w)
	}
	if got := env.localSet("local-1").DSCP; got != (config.SetDSCPConfig{Enabled: true, Value: 31}) {
		t.Errorf("the replaced set must keep its own DSCP value, got %+v", got)
	}

	rec = postJSON(t, env.mux, "/api/hub/sets/yt-9/apply", map[string]interface{}{"replace": "local-2"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d (%s)", rec.Code, rec.Body.String())
	}
	resp = HubApplyResponse{}
	decodeInto(t, rec, &resp)
	w, ok := hubDSCPOffWarning(resp.Warnings)
	if !ok || w.Params["value"] != float64(25) {
		t.Errorf("switching a refused DSCP value off must be reported with the value: %+v", resp.Warnings)
	}
	replaced := env.localSet("local-2")
	if replaced.Routing.Enabled {
		t.Fatalf("the hub version carries no proxy routing, so the replaced set has none: %+v", replaced.Routing)
	}
	if replaced.DSCP != (config.SetDSCPConfig{Enabled: false, Value: 25}) {
		t.Errorf("a DSCP value the proxy mode kept from applying must stay, switched off, now that the set has no routing: %+v", replaced.DSCP)
	}
	if got := env.localSet("local-1").DSCP; got != (config.SetDSCPConfig{Enabled: true, Value: 31}) {
		t.Errorf("replacing another set changed this one's DSCP value: %+v", got)
	}
}

func TestHubApplyReplaceKeepsTheDSCPOfTargetsNotResolvedYet(t *testing.T) {
	env := newHubEnv(t)
	shared := hubStrategySet("Shared video", "youtube.com")
	cs, _ := hubtest.CatalogueSet(t, "yt-9", 1, &shared, nil)
	env.publish(t, cs)

	byASN := hubStrategySet("Video by ASN")
	byASN.Id = "local-asn"
	byASN.Targets.ASNs = []string{"13335"}
	byASN.DSCP = config.SetDSCPConfig{Enabled: true, Value: 31}
	byGeoIP := hubStrategySet("Video by GeoIP")
	byGeoIP.Id = "local-geoip"
	byGeoIP.Targets.GeoIpCategories = []string{"zz"}
	byGeoIP.DSCP = config.SetDSCPConfig{Enabled: true, Value: 6}
	env.update(func(cfg *config.Config) {
		cfg.System.Geo.GeoIpPath = filepath.Join(t.TempDir(), "geoip.dat")
		cfg.Sets = []*config.SetConfig{&byASN, &byGeoIP}
	})

	for id, want := range map[string]config.SetDSCPConfig{"local-asn": byASN.DSCP, "local-geoip": byGeoIP.DSCP} {
		rec := postJSON(t, env.mux, "/api/hub/sets/yt-9/apply", map[string]interface{}{"replace": id})
		if rec.Code != http.StatusAccepted {
			t.Fatalf("%s: expected 202, got %d (%s)", id, rec.Code, rec.Body.String())
		}
		var resp HubApplyResponse
		decodeInto(t, rec, &resp)
		if w, ok := hubDSCPOffWarning(resp.Warnings); ok {
			t.Errorf("%s: targets that are declared but not resolved yet are no refusal, the value must stay on: %+v", id, w)
		}
		if got := env.localSet(id).DSCP; got != want {
			t.Errorf("%s: the replaced set must keep its own DSCP value, got %+v, want %+v", id, got, want)
		}
	}
}

func TestHubApplyFailsWhenThePayloadIsUnreachable(t *testing.T) {
	env := newHubEnv(t)
	shared := hubStrategySet("Needs payload", "example.com")
	shared.Faking.SNIType = config.FakePayloadCapture
	shared.Faking.PayloadFile = "captures/tls_www_google_com.bin"
	cs, _ := hubtest.CatalogueSet(t, "p-1", 1, &shared, func(string) ([]byte, error) { return config.FakeSNI1, nil })
	env.publish(t, cs)

	expectCode(t, postJSON(t, env.mux, "/api/hub/sets/p-1/apply", map[string]interface{}{}), http.StatusBadGateway, "payload_missing")

	env.hub.SetDown(true)
	expectCode(t, postJSON(t, env.mux, "/api/hub/sets/p-1/apply", map[string]interface{}{}), http.StatusBadGateway, "hub_unreachable")
	if len(env.api.getCfg().Sets) != 0 {
		t.Errorf("no set may be created when the payload cannot be fetched")
	}
}

func TestHubVoteRefusesModifiedSets(t *testing.T) {
	env := newHubEnv(t)
	local := hubStrategySet("Applied", "example.com")
	local.Id = "local-1"
	fp, err := hubwire.LiveFingerprint(&local, nil)
	if err != nil {
		t.Fatal(err)
	}
	local.Hub = &config.HubOrigin{ID: "yt-1", Version: 3, Hash: fp, AppliedAt: "2026-09-12T10:00:00Z"}
	env.update(func(cfg *config.Config) { cfg.Sets = []*config.SetConfig{&local} })

	expectCode(t, postJSON(t, env.mux, "/api/hub/sets/other/vote", HubVoteRequest{Kind: "works"}), http.StatusConflict, "not_applied")
	expectCode(t, postJSON(t, env.mux, "/api/hub/sets/yt-1/vote", HubVoteRequest{Kind: "meh"}), http.StatusBadRequest, "bad_request")

	rec := postJSON(t, env.mux, "/api/hub/sets/yt-1/vote", HubVoteRequest{Kind: "works", Domain: "Example.com"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d (%s)", rec.Code, rec.Body.String())
	}
	var voted HubVoteResponse
	decodeInto(t, rec, &voted)
	if !voted.Sent || voted.Queued {
		t.Errorf("the vote must be delivered while the hub answers: %+v", voted)
	}
	records := env.hub.Records()
	if len(records) != 1 || records[0].Kind != hubwire.RecordVote {
		t.Fatalf("hub must have received one vote, got %+v", records)
	}
	var body hubwire.VoteBody
	if err := json.Unmarshal(records[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.SetID != "yt-1" || body.Version != 3 || body.FP != fp || body.Kind != hubwire.VoteWorks || body.Domain != "example.com" || body.B4Version != Version {
		t.Errorf("unexpected vote body %+v", body)
	}

	env.api.getCfg().Sets[0].Faking.TTL = 3
	expectCode(t, postJSON(t, env.mux, "/api/hub/sets/yt-1/vote", HubVoteRequest{Kind: "broken"}), http.StatusConflict, "modified")

	env.api.getCfg().Sets[0].Faking.TTL = 7
	env.hub.SetDown(true)
	rec = postJSON(t, env.mux, "/api/hub/sets/yt-1/vote", HubVoteRequest{Kind: "broken"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d (%s)", rec.Code, rec.Body.String())
	}
	decodeInto(t, rec, &voted)
	if voted.Sent || !voted.Queued || env.svc.OutboxCount() != 1 {
		t.Errorf("a vote must be queued while the hub is down: %+v outbox=%d", voted, env.svc.OutboxCount())
	}

	env.hub.SetDown(false)
	env.hub.SetAnswer(func(*hubwire.Record) hubtest.Answer {
		return hubtest.Answer{Status: http.StatusForbidden, Body: map[string]string{"code": "banned", "error": "key banned"}}
	})
	rec = postJSON(t, env.mux, "/api/hub/sets/yt-1/vote", HubVoteRequest{Kind: "works"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a hub refusal must pass through, got %d (%s)", rec.Code, rec.Body.String())
	}
	var remote HubRemoteError
	decodeInto(t, rec, &remote)
	if remote.Code != "banned" || remote.Message != "key banned" {
		t.Errorf("unexpected remote error %+v", remote)
	}
}

func TestHubShareRoundTrip(t *testing.T) {
	env := newHubEnv(t)
	local := hubStrategySet("My strategy", "example.com")
	local.Id = "local-1"
	local.Routing.Enabled = true
	local.Routing.Mode = config.RoutingModeProxy
	local.Routing.Upstream.Host = "10.0.0.5"
	local.Routing.Upstream.Port = 1080
	local.Routing.Upstream.Password = "secret"
	env.update(func(cfg *config.Config) { cfg.Sets = []*config.SetConfig{&local} })

	expectCode(t, postJSON(t, env.mux, "/api/hub/share", HubShareRequest{SetID: "nope"}), http.StatusNotFound, "not_found")
	expectCode(t, postJSON(t, env.mux, "/api/hub/share", HubShareRequest{}), http.StatusBadRequest, "bad_request")

	rec := postJSON(t, env.mux, "/api/hub/share", HubShareRequest{SetID: "local-1", Description: "works on my ISP"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d (%s)", rec.Code, rec.Body.String())
	}
	var resp HubShareResponse
	decodeInto(t, rec, &resp)
	if resp.HubID == "" || resp.Version != 1 || resp.Status != hubwire.SetStatusPending {
		t.Fatalf("unexpected share reply %+v", resp)
	}
	records := env.hub.Records()
	if len(records) != 1 || records[0].Kind != hubwire.RecordShare {
		t.Fatalf("hub must have received one share, got %+v", records)
	}
	if _, err := hubwire.VerifyRecord(records[0]); err != nil {
		t.Fatalf("share record must verify: %v", err)
	}
	var body hubwire.ShareBody
	if err := json.Unmarshal(records[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Envelope.Title != "My strategy" || body.Envelope.Description != "works on my ISP" || body.B4Version != Version {
		t.Errorf("unexpected share body %+v", body)
	}
	if _, ok := body.Envelope.Set["routing"]; ok || strings.Contains(string(records[0].Body), "secret") {
		t.Errorf("private routing must not leave the box: %s", records[0].Body)
	}
	stamped := env.localSet("local-1")
	if stamped == nil || stamped.Hub == nil || stamped.Hub.ID != resp.HubID || stamped.Hub.Version != 1 || stamped.Hub.Hash != body.Envelope.Fingerprint {
		t.Fatalf("shared set must be stamped with its hub id: %+v", stamped.Hub)
	}
	if hubStateOf(env.api.getCfg(), stamped) != HubStateUnmodified {
		t.Errorf("a set just shared reads as unmodified")
	}

	env.hub.SetAnswer(func(*hubwire.Record) hubtest.Answer {
		return hubtest.Answer{Status: http.StatusConflict, Body: map[string]interface{}{"code": "duplicate_strategy", "error": "already listed", "set_id": "dup-1", "version": 4}}
	})
	rec = postJSON(t, env.mux, "/api/hub/share", HubShareRequest{SetID: "local-1"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d (%s)", rec.Code, rec.Body.String())
	}
	var remote HubRemoteError
	decodeInto(t, rec, &remote)
	if remote.Code != "duplicate_strategy" || remote.HubID != "dup-1" || remote.Version != 4 {
		t.Errorf("duplicate answer must carry the hub id: %+v", remote)
	}

	env.hub.SetDown(true)
	expectCode(t, postJSON(t, env.mux, "/api/hub/share", HubShareRequest{SetID: "local-1"}), http.StatusBadGateway, "hub_unreachable")
	if env.svc.OutboxCount() != 0 {
		t.Errorf("a share is never queued")
	}
}

func TestHubShareAloneKeepsTheGroupStampOnlyForTheSameHubSet(t *testing.T) {
	env := newHubEnv(t)
	local := hubGroupStamp(hubGroupLocalSet("local-1", "Member", "video", "a.example"), "s1", 1, "g-video", 1)
	env.update(func(cfg *config.Config) { cfg.Sets = []*config.SetConfig{local} })
	for _, c := range []struct {
		hubID   string
		version int
		group   string
	}{{"s1", 2, "g-video"}, {"n1", 1, ""}} {
		env.hub.SetAnswer(func(*hubwire.Record) hubtest.Answer {
			return hubtest.Answer{Status: http.StatusAccepted, Body: map[string]interface{}{"set_id": c.hubID, "version": c.version, "status": hubwire.SetStatusPending}}
		})
		rec := postJSON(t, env.mux, "/api/hub/share", HubShareRequest{SetID: "local-1"})
		if rec.Code != http.StatusAccepted {
			t.Fatalf("expected 202, got %d (%s)", rec.Code, rec.Body.String())
		}
		if got := env.localSet("local-1").Hub; got.ID != c.hubID || got.Version != c.version || got.GroupID != c.group {
			t.Errorf("shared as %s v%d, the group stamp must be %q, got %+v", c.hubID, c.version, c.group, got)
		}
	}
}

func TestHubTestNeedsAPlainDomain(t *testing.T) {
	env := newHubEnv(t)
	set := hubStrategySet("Regex only", "regexp:^.*\\.example\\.com$")
	cs, _ := hubtest.CatalogueSet(t, "rx-1", 1, &set, nil)
	env.publish(t, cs)

	expectCode(t, postJSON(t, env.mux, "/api/hub/sets/rx-1/test", HubTestRequest{}), http.StatusBadRequest, "no_domain")
	expectCode(t, postJSON(t, env.mux, "/api/hub/sets/rx-1/test", HubTestRequest{Domain: "10.0.0.1"}), http.StatusBadRequest, "bad_request")
	expectCode(t, postJSON(t, env.mux, "/api/hub/sets/none/test", HubTestRequest{}), http.StatusNotFound, "not_found")
}

func TestHubIdentityEndpoints(t *testing.T) {
	env := newHubEnv(t)
	rec := getJSON(t, env.mux, "/api/hub/identity")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var id HubIdentityResponse
	decodeInto(t, rec, &id)
	if id.KeyID == "" || id.CreatedAt == "" {
		t.Fatalf("identity must be created on demand: %+v", id)
	}

	rec = postJSON(t, env.mux, "/api/hub/identity/recovery", map[string]interface{}{})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var code HubRecoveryCodeResponse
	decodeInto(t, rec, &code)
	if code.Code == "" {
		t.Fatal("recovery code must be returned")
	}

	expectCode(t, postJSON(t, env.mux, "/api/hub/identity/restore", HubRestoreRequest{Code: "garbage"}), http.StatusBadRequest, "bad_recovery_code")

	rec = postJSON(t, env.mux, "/api/hub/identity/restore", HubRestoreRequest{Code: strings.ToLower(code.Code)})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var restored HubRestoreResponse
	decodeInto(t, rec, &restored)
	if restored.KeyID != id.KeyID {
		t.Errorf("restoring the same code must give the same key: %s vs %s", restored.KeyID, id.KeyID)
	}
}

func TestCommunityPresetsKeepDistinctSetsWithTheSameStrategy(t *testing.T) {
	env := newHubEnv(t)
	forA := hubStrategySet("A", "a.example")
	forA.Faking.TTL = 12
	csA, _ := hubtest.CatalogueSet(t, "same-a", 1, &forA, nil)
	forB := hubStrategySet("B", "b.example")
	forB.Faking.TTL = 12
	csB, _ := hubtest.CatalogueSet(t, "same-b", 1, &forB, nil)
	if csA.FP != csB.FP {
		t.Fatalf("the fixture must publish one strategy under two sets")
	}
	env.publish(t, csA, csB)

	presets := env.api.communityPresets([]string{"a.example", "b.example"}, false, true)
	if len(presets) != 2 {
		t.Fatalf("both publications must be queued, got %d", len(presets))
	}
	for _, p := range presets {
		if p.Config.Hub == nil || len(p.Domains) != 1 {
			t.Fatalf("preset %s must carry its own provenance and one domain, got %+v %v", p.Description, p.Config.Hub, p.Domains)
		}
		want := map[string]string{"A": "a.example", "B": "b.example"}[p.Description]
		if p.Domains[0] != want {
			t.Errorf("%s must be tested for %s only, got %v", p.Description, want, p.Domains)
		}
	}
}

func TestCommunityPresetNamesTheCaptureItInstalled(t *testing.T) {
	env := newHubEnv(t)
	shared := hubStrategySet("Shared capture", "a.example")
	shared.Faking.SNIType = config.FakePayloadCapture
	shared.Faking.PayloadFile = "captures/tls_community_preset_example.bin"
	cs, payloads := hubtest.CatalogueSet(t, "capture-1", 1, &shared, func(string) ([]byte, error) { return config.FakeSNI2, nil })
	for _, p := range payloads {
		env.hub.AddBlob(p)
	}
	env.publish(t, cs)

	presets := env.api.communityPresets([]string{"a.example"}, false, true)
	if len(presets) != 1 {
		t.Fatalf("the shared capture set must be queued, got %d presets", len(presets))
	}
	faking := presets[0].Config.Faking
	if faking.SNIType != config.FakePayloadCapture || strings.HasPrefix(faking.PayloadFile, hubwire.RefPrefix) {
		t.Fatalf("the preset must name the installed file, got type %d file %q", faking.SNIType, faking.PayloadFile)
	}
	t.Cleanup(func() { os.Remove(filepath.Join(filepath.Dir(env.api.getCfg().ConfigPath), faking.PayloadFile)) })

	got, err := env.api.getCfg().ReadCapturePayload(faking.PayloadFile)
	if err != nil {
		t.Fatalf("a run loads the fake by the file the preset names: %v", err)
	}
	if !bytes.Equal(got, config.FakeSNI2) {
		t.Errorf("the named file must hold the shared payload, got %d bytes", len(got))
	}
}

func TestCommunityPresetsCoverEveryRequestedDomain(t *testing.T) {
	env := newHubEnv(t)
	var sets []hubwire.CatalogueSet
	for i, title := range []string{"A1", "A2", "A3", "A4"} {
		set := hubStrategySet(title, "a.example")
		set.Faking.TTL = uint8(10 + i)
		cs, _ := hubtest.CatalogueSet(t, "a-"+title, 1, &set, nil)
		sets = append(sets, cs)
	}
	forB := hubStrategySet("B1", "b.example")
	forB.Faking.TTL = 20
	csB, _ := hubtest.CatalogueSet(t, "b-1", 1, &forB, nil)
	shared := hubStrategySet("AB", "a.example", "b.example")
	shared.Faking.TTL = 30
	csAB, _ := hubtest.CatalogueSet(t, "ab-1", 1, &shared, nil)
	env.publish(t, append(sets, csB, csAB)...)

	presets := env.api.communityPresets([]string{"https://a.example/watch?v=1", "b.example:443"}, false, true)
	var titles []string
	perTitle := map[string]int{}
	for _, p := range presets {
		titles = append(titles, p.Description)
		perTitle[p.Description]++
		if p.Family != discovery.FamilyCommunity || p.Phase != discovery.PhaseCached {
			t.Errorf("preset %s must be a cached community preset, got %s/%s", p.Description, p.Family, p.Phase)
		}
	}
	if perTitle["B1"] != 1 {
		t.Fatalf("the second domain's own match must be queued, got %v", titles)
	}
	if perTitle["AB"] != 1 {
		t.Fatalf("a set matching both domains must be queued exactly once, got %v", titles)
	}
	if len(presets) > 2*communityCandidateLimit {
		t.Fatalf("at most %d presets per domain, got %v", communityCandidateLimit, titles)
	}
	if presets[0].Description == "B1" || presets[1].Description != "B1" && presets[1].Description != "AB" {
		t.Errorf("each domain's best match must come before any domain's second match, got %v", titles)
	}
	for _, p := range presets {
		switch p.Description {
		case "B1":
			if len(p.Domains) != 1 || p.Domains[0] != "b.example" {
				t.Errorf("B1 must be scoped to b.example, got %v", p.Domains)
			}
		case "AB":
			if len(p.Domains) != 2 {
				t.Errorf("a set matching both domains must be scoped to both, got %v", p.Domains)
			}
		default:
			if len(p.Domains) != 1 || p.Domains[0] != "a.example" {
				t.Errorf("%s must be scoped to a.example, got %v", p.Description, p.Domains)
			}
		}
	}

	if got := env.api.communityPresets([]string{"a.example", "b.example"}, true, true); got != nil {
		t.Errorf("skip must return no community presets, got %d", len(got))
	}
}

func TestMatchAddressesToSetsNamesTheSetCoveringTheHubAddress(t *testing.T) {
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "set-cloud", "cloud", true
	set.Targets.IpsToMatch = []string{"20.0.0.0/8"}
	matcher := sni.NewSuffixSet([]*config.SetConfig{&set})

	got := matchAddressesToSets(matcher, []string{"20.1.2.3", "8.8.8.8", "20.1.2.3", "not-an-address"})

	if len(got) != 1 || got[0].SetId != "set-cloud" || got[0].Domain != "20.1.2.3" || got[0].Via != "ip" || !got[0].Enabled {
		t.Fatalf("matches = %+v, want the cloud set once for 20.1.2.3: a set that targets the hub by address applies its strategy to b4's own connection too", got)
	}
	if matchAddressesToSets(nil, []string{"20.1.2.3"}) != nil {
		t.Fatal("without a running engine there is no matcher and nothing to report")
	}

	companion := set
	companion.Id = config.CompanionSetID("set-cloud")
	viaCompanion := matchAddressesToSets(sni.NewSuffixSet([]*config.SetConfig{&companion}), []string{"20.1.2.3"})
	if len(viaCompanion) != 1 || viaCompanion[0].SetId != "set-cloud" {
		t.Fatalf("matches = %+v, want the producer's id for an address its reuse companion holds", viaCompanion)
	}
}

func TestASetStampedBeforeTheFragmentOrdersExistedStaysUnmodified(t *testing.T) {
	const old = `{"fragmentation":{"strategy":"none"}}`
	const oldDNS = `{"dns":{"doh_url":"https://cloudflare-dns.com/dns-query","enabled":true,"fragment_query":true},"fragmentation":{"strategy":"none"}}`
	const dnsSet = `"dns":{"enabled":true,"fragment_query":true,"doh_url":"https://cloudflare-dns.com/dns-query"}`
	cases := []struct {
		name, set, shared, want string
	}{
		{"no strategy, reverse off", `{"fragmentation":{"strategy":"none","reverse_order":false}}`, old, HubStateUnmodified},
		{"no strategy, reverse off, fragmented DNS", `{"fragmentation":{"strategy":"none","reverse_order":false},` + dnsSet + `}`, oldDNS, HubStateUnmodified},
		{"no strategy, reverse on, QUIC end first", `{"fragmentation":{"strategy":"none"},"udp":{"fragment_order":"end_first"}}`, old, HubStateModified},
		{"no strategy, reverse on, DNS end first", `{"fragmentation":{"strategy":"none"},"dns":{"enabled":true,"fragment_query":true,"fragment_order":"end_first","doh_url":"https://cloudflare-dns.com/dns-query"}}`, oldDNS, HubStateModified},
		{"reverse off, QUIC start first", `{"fragmentation":{"reverse_order":false},"udp":{"fragment_order":"start_first"}}`, `{"fragmentation":{"reverse_order":false}}`, HubStateModified},
	}
	for _, c := range cases {
		set := config.NewSetConfig()
		if err := json.Unmarshal([]byte(c.set), &set); err != nil {
			t.Fatal(err)
		}
		var shared map[string]interface{}
		if err := json.Unmarshal([]byte(c.shared), &shared); err != nil {
			t.Fatal(err)
		}
		set.Hub = &config.HubOrigin{ID: "x", Version: 1, Hash: hubwire.Fingerprint(shared)}
		if got := hubStateOf(&config.Config{}, &set); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
