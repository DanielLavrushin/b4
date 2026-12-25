package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4hub/internal/store"
)

func TestTheFirstBadQueryParameterIsNamed(t *testing.T) {
	f := newFixture(t, password)
	id, _ := f.share("Video", authorAddress, "video.example")
	const (
		limit   = "limit must be a positive number"
		version = "version must be a positive number"
		since   = "since must be an RFC 3339 time"
		until   = "until must be an RFC 3339 time"
	)
	for path, want := range map[string]string{
		"/sets/rows?limit=0":                         limit,
		"/sets/rows?tab=bogus&limit=0":               "unknown tab",
		"/feedback?limit=x":                          limit,
		"/catalogue/builds?limit=-1":                 limit,
		"/catalogue/builds?limit=0&before=x":         limit,
		"/catalogue/builds?before=x":                 "before must be a build id",
		"/sets/" + id + "/1/similar?limit=0":         limit,
		"/votes?limit=0":                             limit,
		"/votes?version=0&limit=0":                   version,
		"/votes?limit=0&since=x":                     limit,
		"/votes?since=x&until=y":                     since,
		"/votes?until=2026-09-12":                    until,
		"/reports?state=bogus&version=0":             "state must be open, dismissed, resolved or all",
		"/reports?version=x&limit=0":                 version,
		"/reports?limit=99999999999999999999&since=": limit,
		"/reports?since=x&until=y":                   since,
		"/reports?since=2026-09-12T00:00:00Z&until=": "",
		"/reports?until=y":                           until,
		"/audit?limit=0&before=x&since=x":            limit,
		"/audit?before=x&since=x":                    "before must be an entry id",
		"/audit?since=x&until=y":                     since,
		"/audit?until=y":                             until,
		"/audit?limit=99999999":                      "",
	} {
		resp := f.admin(http.MethodGet, PathAPI+path, nil)
		if want == "" {
			f.expectStatus(resp, http.StatusOK)
			continue
		}
		if body := f.expectError(resp, http.StatusBadRequest, codeBadRequest); body.Error != want {
			t.Errorf("%s: got %q, want %q", path, body.Error, want)
		}
	}
}

func TestALimitStopsAtItsMaximum(t *testing.T) {
	for raw, want := range map[string]int{"": 50, "1": 1, "500": 500, "501": 500} {
		if got, ok := limitParam(httptest.NewRecorder(), url.Values{"limit": {raw}}, 50, 500); !ok || got != want {
			t.Errorf("limit %q: got %d %v, want %d", raw, got, ok, want)
		}
	}
}

func TestAnAddressThatNamesNothingAnswersNotFound(t *testing.T) {
	f := newFixture(t, password)
	id, _ := f.share("Video", authorAddress, "video.example")
	for request, subject := range map[string]string{
		"GET /sets/nope":                       "a set",
		"POST /sets/nope/withdraw":             "a set",
		"POST /sets/nope/reinstate":            "a set",
		"POST /sets/nope/delete":               "a set",
		"POST /sets/nope/1/approve":            "a set version",
		"POST /sets/" + id + "/0/approve":      "a set version",
		"POST /sets/" + id + "/0/preview":      "a set version",
		"POST /sets/" + id + "/x/edit":         "a set version",
		"POST /sets/" + id + "/-1/text":        "a set version",
		"POST /sets/" + id + "/0/reports/open": "a set version",
		"GET /sets/" + id + "/x/similar":       "a set version",
		"GET /groups/nope":                     "a group",
		"POST /groups/" + id + "/0/approve":    "a group version",
		"POST /mirrors/0/approve":              "a mirror",
		"POST /mirrors/x/check":                "a mirror",
		"POST /reports/-1/dismiss":             "a report",
		"PUT /reasons/0":                       "a preset",
		"POST /reasons/x/move":                 "a preset",
		"DELETE /reasons/0":                    "a preset",
		"POST /keys/nope/ban":                  "a key",
	} {
		method, path, _ := strings.Cut(request, " ")
		body := f.expectError(f.admin(method, PathAPI+path, map[string]string{}), http.StatusNotFound, codeNotFound)
		if want := "the address does not name " + subject; body.Error != want {
			t.Errorf("%s: got %q, want %q", request, body.Error, want)
		}
	}
}

func TestSetRowsPassTheirFilter(t *testing.T) {
	f := newFixture(t, password)
	quiet, _ := f.share("Quiet", authorAddress, "quiet.example")
	reported, _ := f.share("Reported", otherAddress, "reported.example")
	for _, id := range []string{quiet, reported} {
		f.approve(id)
	}
	if err := f.store.InsertReport(context.Background(), store.Report{SetID: reported, Version: 1, KeyHMAC: "reader", ReceivedAt: f.clock}); err != nil {
		t.Fatal(err)
	}
	f.build()
	for filter, want := range map[string]int{"": 2, "reports": 1, "attention": 1, "edited": 0, "grouped": 0, "unknown": 2} {
		var view SetRowsView
		f.expectStatus(f.admin(http.MethodGet, PathAPI+"/sets/rows?tab=listed&filter="+filter, nil), http.StatusOK).decode(t, &view)
		if len(view.Rows) != want {
			t.Errorf("filter %q: %d rows, want %d", filter, len(view.Rows), want)
		}
		if view.Tabs[TabListed] != 2 {
			t.Errorf("filter %q must not change the tab count, got %d", filter, view.Tabs[TabListed])
		}
	}
}

func TestTheHiddenTabListsTheHiddenVersions(t *testing.T) {
	f := newFixture(t, password)
	hidden, _ := f.share("Hidden", authorAddress, "hidden.example")
	f.share("Waiting", otherAddress, "waiting.example")
	f.expectOK(f.admin(http.MethodPost, setPath(hidden, 1, ActionHide), map[string]string{"reason": "checking"}))
	var view SetRowsView
	f.expectStatus(f.admin(http.MethodGet, PathAPI+"/sets/rows?tab=hidden", nil), http.StatusOK).decode(t, &view)
	if len(view.Rows) != 1 || view.Rows[0].SetID != hidden {
		t.Fatalf("want only %s, got %+v", hidden, view.Rows)
	}
}
