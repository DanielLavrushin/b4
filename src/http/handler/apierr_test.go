package handler

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/hubwire"
)

func logLinesAt(level, logged string) []string {
	var lines []string
	for _, line := range strings.Split(logged, "\n") {
		if _, text, ok := strings.Cut(line, "["+level+"] "); ok {
			lines = append(lines, text)
		}
	}
	return lines
}

func TestEveryKindOfErrorKeepsItsAnswer(t *testing.T) {
	refusal := &APIError{Status: http.StatusConflict, Code: "in_use", Message: "Taken"}
	cases := []struct {
		name   string
		err    error
		status int
		body   string
		logged []string
	}{
		{"API error", refusal, http.StatusConflict, `{"code":"in_use","error":"Taken"}`, nil},
		{"wrapped API error", fmt.Errorf("save: %w", refusal), http.StatusConflict, `{"code":"in_use","error":"Taken"}`, nil},
		{"validation error", fmt.Errorf("save: %w", &config.ValidationError{Fields: []config.ValidationField{{Path: "queue.mark", Code: "bad", Message: "No", Params: map[string]any{"max": 3}}}}),
			http.StatusBadRequest, `{"code":"validation_failed","error":"Configuration is invalid","fields":[{"path":"queue.mark","code":"bad","message":"No","params":{"max":3}}]}`, nil},
		{"any other error", errors.New("disk full"), http.StatusInternalServerError, `{"code":"internal","error":"Internal server error"}`, []string{"internal API error: disk full"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			logged := captureLog(t)
			rec := httptest.NewRecorder()
			writeAPIError(rec, c.err)
			if rec.Code != c.status || rec.Body.String() != c.body+"\n" || rec.Flushed {
				t.Errorf("got %d %q flushed=%v, want %d %q", rec.Code, rec.Body.String(), rec.Flushed, c.status, c.body)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
				t.Errorf("content type %q", got)
			}
			if got := logLinesAt("ERROR", logged.String()); !slices.Equal(got, c.logged) {
				t.Errorf("logged %q, want %q", got, c.logged)
			}

			member := hubMemberErrorOf(2, c.err)
			rec = httptest.NewRecorder()
			writeHubMemberError(rec, member)
			if want := strings.TrimSuffix(c.body, "}") + `,"member":2}` + "\n"; member.Status != c.status || rec.Code != c.status || rec.Body.String() != want {
				t.Errorf("group member answer %d %q, want %d %q", rec.Code, rec.Body.String(), c.status, want)
			}
			if got := logLinesAt("ERROR", logged.String()); len(got) != 2*len(c.logged) {
				t.Errorf("logged %q after the group member answer", got)
			}
		})
	}
}

type editRequest struct{ method, path, body string }

func unsavableConfigPath(t *testing.T) string {
	t.Helper()
	blocker := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocker, nil, config.ConfigFileMode); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(blocker, "b4.json")
}

func expectLoggedSaveFailure(t *testing.T, mux *http.ServeMux, req editRequest, what string) {
	t.Helper()
	logged := captureLog(t)
	expectCode(t, serve(mux, req.method, req.path, req.body), http.StatusInternalServerError, "internal")
	lines := logLinesAt("ERROR", logged.String())
	if len(lines) != 3 {
		t.Fatalf("logged %q, want the cause, the failed action and the internal error", lines)
	}
	cause := "failed to save config to file: " + lines[0]
	if lines[1] != what+": "+cause || lines[2] != "internal API error: "+cause {
		t.Errorf("logged %q, want %q with the cause", lines, what)
	}
}

func TestAFailedSaveLogsWhichActionFailed(t *testing.T) {
	cases := []struct {
		what string
		req  editRequest
	}{
		{"Failed to save config", editRequest{http.MethodPost, "/api/discovery/add", `{"targets":{"sni_domains":["example.org"]}}`}},
		{"Failed to save config", editRequest{http.MethodPost, "/api/discovery/replace", `{"set_id":"tr","domains":["rutracker.org"],"set":{"fragmentation":{"strategy":"disorder"}}}`}},
		{"Failed to save config after grouping sets", editRequest{http.MethodPost, "/api/sets/batch-set-group", `{"ids":["tr"],"group":"Work"}`}},
		{"Failed to save config after importing sets", editRequest{http.MethodPost, "/api/sets/import", `{"group":"Work","sets":[{"name":"new"}]}`}},
		{"Failed to save watchdog config", editRequest{http.MethodPut, "/api/watchdog/sets/yt", `{"enabled":true}`}},
		{"Failed to save watchdog config", editRequest{http.MethodPost, "/api/watchdog/domains/rutracker.org/move", `{"set_id":"tr"}`}},
		{"Failed to add targets to set tr", editRequest{http.MethodPut, "/api/geoip", `{"set_id":"tr","cidr":["192.0.2.0/24"]}`}},
	}
	for _, c := range cases {
		t.Run(c.req.path, func(t *testing.T) {
			api, mux := concurrentAdoptAPI(t)
			api.RegisterGeoipApi()
			api.getCfg().ConfigPath = unsavableConfigPath(t)
			expectLoggedSaveFailure(t, mux, c.req, c.what)
		})
	}

	for path, what := range map[string]string{
		"/api/hub/sets/s1/apply":  "Hub apply: failed to save config",
		"/api/hub/groups/g/apply": "Hub group apply: failed to save config",
	} {
		t.Run(path, func(t *testing.T) {
			env := newHubEnv(t)
			members := []hubwire.CatalogueSet{hubCatalogueMember(t, "s1", 1, "alice", "a.example"), hubCatalogueMember(t, "s2", 1, "alice", "b.example")}
			env.publishCatalogue(t, 1, members, []hubwire.CatalogueGroup{{ID: "g", Version: 1, Title: "video", Author: "alice", Members: []hubwire.CatalogueGroupMember{{SetID: "s1"}, {SetID: "s2"}}}})
			env.api.getCfg().ConfigPath = unsavableConfigPath(t)
			expectLoggedSaveFailure(t, env.mux, editRequest{http.MethodPost, path, `{}`}, what)
		})
	}
}

func TestARefusedEditLogsNoError(t *testing.T) {
	for _, req := range []editRequest{
		{http.MethodPost, "/api/discovery/replace", `{"set_id":"nope","domains":["rutracker.org"]}`},
		{http.MethodPost, "/api/sets/batch-set-group", `{"ids":["nope"],"group":"Work"}`},
		{http.MethodPut, "/api/watchdog/sets/nope", `{"enabled":true}`},
		{http.MethodPost, "/api/watchdog/domains/rutracker.org/move", `{"set_id":"nope"}`},
		{http.MethodPut, "/api/geoip", `{"set_id":"nope","cidr":["192.0.2.0/24"]}`},
	} {
		t.Run(req.path, func(t *testing.T) {
			api, mux := concurrentAdoptAPI(t)
			api.RegisterGeoipApi()
			logged := captureLog(t)
			expectCode(t, serve(mux, req.method, req.path, req.body), http.StatusNotFound, "not_found")
			if got := logLinesAt("ERROR", logged.String()); got != nil {
				t.Errorf("a refusal must not be logged as an error: %q", got)
			}
		})
	}
}

func TestASoftRestartIsLoggedOnlyWhenTheFirewallChanged(t *testing.T) {
	const done = "Soft restart completed successfully"
	for _, c := range []struct {
		name string
		req  editRequest
		want bool
	}{
		{"add with new ports", editRequest{http.MethodPost, "/api/discovery/add", `{"targets":{"sni_domains":["example.org"]},"tcp":{"dport_filter":"8443"}}`}, true},
		{"add without", editRequest{http.MethodPost, "/api/discovery/add", `{"targets":{"sni_domains":["example.org"]}}`}, false},
		{"replace that reads replies", editRequest{http.MethodPost, "/api/discovery/replace", `{"set_id":"tr","domains":["rutracker.org"],"set":{"tcp":{"incoming":{"mode":"fake"}}}}`}, true},
		{"replace without", editRequest{http.MethodPost, "/api/discovery/replace", `{"set_id":"tr","domains":["rutracker.org"],"set":{"fragmentation":{"strategy":"disorder"}}}`}, false},
		{"import with new ports", editRequest{http.MethodPost, "/api/sets/import", `{"group":"Work","sets":[{"name":"new","enabled":true,"targets":{"sni_domains":["example.org"]},"tcp":{"dport_filter":"8443"}}]}`}, true},
		{"import without", editRequest{http.MethodPost, "/api/sets/import", `{"group":"Work","sets":[{"name":"new"}]}`}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, mux := concurrentAdoptAPI(t)
			logged := captureLog(t)
			if rec := serve(mux, c.req.method, c.req.path, c.req.body); rec.Code >= http.StatusBadRequest {
				t.Fatalf("status %d (%s)", rec.Code, rec.Body.String())
			}
			if got := slices.Contains(logLinesAt("INFO", logged.String()), done); got != c.want {
				t.Errorf("%q logged: %v, want %v\n%s", done, got, c.want, logged.String())
			}
		})
	}
}
