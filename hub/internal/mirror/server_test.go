package mirror

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/hubwire"
	"github.com/daniellavrushin/b4hub/internal/hubdata"
	"github.com/daniellavrushin/b4hub/internal/ingest"
	"github.com/daniellavrushin/b4hub/internal/testkit"
)

func TestAMirrorServesItsCopiesLikeTheHub(t *testing.T) {
	layout := hubdata.Layout{Root: t.TempDir()}
	svc, err := New(Options{Upstream: "https://hub.example.net", Layout: layout})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(layout.Public(), "catalogue-1-2.json.gz")
	if err := os.WriteFile(file, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	written := time.Date(2026, 9, 12, 12, 0, 0, 0, time.UTC)
	if err := os.Chtimes(file, written, written); err != nil {
		t.Fatal(err)
	}
	hash, err := layout.Blobs().Put([]byte("payload"))
	if err != nil {
		t.Fatal(err)
	}

	const (
		forever     = "public, max-age=31536000, immutable"
		noFile      = `{"code":"not_found","error":"no such file"}` + "\n"
		noCatalogue = `{"code":"not_found","error":"no such catalogue"}` + "\n"
		noPayload   = `{"code":"not_found","error":"no such payload"}` + "\n"
	)
	files, blobs := hubwire.PathFiles, hubwire.PathBlob
	for _, c := range []struct {
		method, path, header, value string
		status                      int
		contentType, cache, body    string
	}{
		{http.MethodGet, files + "catalogue-1-2.json.gz", "", "", http.StatusOK, "application/gzip", forever, "0123456789"},
		{http.MethodHead, files + "catalogue-1-2.json.gz", "", "", http.StatusOK, "application/gzip", forever, ""},
		{http.MethodGet, files + "catalogue-1-2.json.gz", "Range", "bytes=2-4", http.StatusPartialContent, "application/gzip", forever, "234"},
		{http.MethodGet, files + "catalogue-1-2.json.gz", "If-None-Match", "*", http.StatusNotModified, "", forever, ""},
		{http.MethodGet, files + "catalogue-1-2.json.gz", "If-Modified-Since", written.Format(http.TimeFormat), http.StatusNotModified, "", forever, ""},
		{http.MethodGet, files + "catalogue-1-3.json.gz", "", "", http.StatusNotFound, "application/json", "", noCatalogue},
		{http.MethodGet, files + "catalogue-1-2.json", "", "", http.StatusNotFound, "application/json", "", noFile},
		{http.MethodGet, files + "%2e%2e%2fhub.key", "", "", http.StatusNotFound, "application/json", "", noFile},
		{http.MethodGet, blobs + hash, "", "", http.StatusOK, "application/octet-stream", forever, "payload"},
		{http.MethodGet, blobs + strings.ToUpper(hash), "", "", http.StatusOK, "application/octet-stream", forever, "payload"},
		{http.MethodHead, blobs + hash, "", "", http.StatusOK, "application/octet-stream", forever, ""},
		{http.MethodGet, blobs + hash, "Range", "bytes=0-2", http.StatusPartialContent, "application/octet-stream", forever, "pay"},
		{http.MethodGet, blobs + hash, "If-None-Match", "*", http.StatusNotModified, "", forever, ""},
		{http.MethodGet, blobs + hash[1:], "", "", http.StatusNotFound, "application/json", "", noPayload},
		{http.MethodGet, blobs + strings.Repeat("0", 64), "", "", http.StatusNotFound, "application/json", "", noPayload},
	} {
		req := httptest.NewRequest(c.method, c.path, nil)
		if c.header != "" {
			req.Header.Set(c.header, c.value)
		}
		rec := httptest.NewRecorder()
		svc.Router().ServeHTTP(rec, req)
		name := strings.TrimSpace(c.method + " " + c.path + " " + c.header)
		if rec.Code != c.status || rec.Body.String() != c.body {
			t.Errorf("%s: got %d %q, want %d %q", name, rec.Code, rec.Body, c.status, c.body)
		}
		if got := rec.Header().Get("Content-Type"); got != c.contentType {
			t.Errorf("%s: content type %q, want %q", name, got, c.contentType)
		}
		if got := rec.Header().Get("Cache-Control"); got != c.cache {
			t.Errorf("%s: cache control %q, want %q", name, got, c.cache)
		}
		if rec.Header().Get(HeaderNode) != svc.node {
			t.Errorf("%s: a mirror names its node in every answer", name)
		}
	}
}

func TestAMirrorRefusesAnOversizedRecordBeforeForwarding(t *testing.T) {
	log := &upstreamLog{}
	svc, err := New(Options{Upstream: acceptingUpstream(t, log).URL, Layout: hubdata.Layout{Root: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	record := string(voteFor(t, testkit.Identity(t), time.Now()))
	post := func(size int) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		body := record + strings.Repeat(" ", size-len(record))
		svc.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, hubwire.PathMessage, strings.NewReader(body)))
		return rec
	}
	if rec := post(ingest.MaxBodyBytes); rec.Code != http.StatusAccepted || log.count() != 1 {
		t.Errorf("a record at the limit is forwarded, got %d %s", rec.Code, rec.Body)
	}
	rec := post(ingest.MaxBodyBytes + 1)
	if want := `{"code":"too_large","error":"record exceeds the message limit"}` + "\n"; rec.Code != http.StatusRequestEntityTooLarge || rec.Body.String() != want {
		t.Errorf("one byte over the limit: got %d %s, want %s", rec.Code, rec.Body, want)
	}
	if log.count() != 1 {
		t.Errorf("the hub received %d records, want 1", log.count())
	}
}
