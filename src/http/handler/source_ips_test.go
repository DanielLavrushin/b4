package handler

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"testing"

	"github.com/daniellavrushin/b4/watchdog"
)

func TestSourceIPSaveValidatesBeforePublishingOrWriting(t *testing.T) {
	api, mux := watchdogAPI(t, urlSet("source", "https://example.com/"))
	current := api.getCfg()
	before, err := os.ReadFile(current.ConfigPath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	bad := setBody(t, current.Sets[0], watchdog.SetRevision(current.Sets[0]), func(raw map[string]any) {
		raw["targets"].(map[string]any)["source_ips"] = []string{"192.0.2.0/99"}
	})
	rec := serve(mux, http.MethodPut, "/api/sets/source", bad)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid source status %d: %s", rec.Code, rec.Body.String())
	}
	if api.getCfg() != current {
		t.Fatal("invalid source changed running config")
	}
	after, _ := os.ReadFile(current.ConfigPath)
	if string(before) != string(after) {
		t.Fatal("invalid source changed saved config")
	}
	good := setBody(t, current.Sets[0], watchdog.SetRevision(current.Sets[0]), func(raw map[string]any) {
		raw["targets"].(map[string]any)["source_ips"] = []string{"192.0.2.0/24"}
	})
	rec = serve(mux, http.MethodPut, "/api/sets/source", good)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid source status %d: %s", rec.Code, rec.Body.String())
	}
	set := api.getCfg().GetSetById("source")
	if !set.MatchesSourceIP(net.ParseIP("192.0.2.7")) || set.MatchesSourceIP(net.ParseIP("198.51.100.1")) {
		t.Fatal("saved source selector was not compiled")
	}
	var response map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
}
