package detector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFetchTextReturnsTheTrimmedStartOfAWholeAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != "curl/8.0" {
			t.Errorf("asked as %q, lookup services answer curl with plain text", r.UserAgent())
		}
		switch r.URL.Path {
		case "/ip":
			_, _ = w.Write([]byte("  203.0.113.7\n"))
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("203.0.113.7"))
		case "/long":
			_, _ = w.Write([]byte(strings.Repeat("x", 300)))
		case "/cut":
			w.Header().Set("Content-Length", "20")
			_, _ = w.Write([]byte("203.0.113.7"))
		}
	}))
	defer srv.Close()

	for path, want := range map[string]string{
		"/ip":      "203.0.113.7",
		"/missing": "",
		"/long":    strings.Repeat("x", 256),
		"/cut":     "",
		"/empty":   "",
	} {
		if got := fetchText(context.Background(), 0, srv.URL+path, 5*time.Second); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
	if got := fetchText(context.Background(), 0, "http://bad host/", time.Second); got != "" {
		t.Errorf("a broken URL gives %q, want nothing", got)
	}
}
