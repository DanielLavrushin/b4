package api

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/daniellavrushin/b4/hubwire"
)

func TestOnlyCatalogueFileNamesAreServed(t *testing.T) {
	h := startHub(t)
	for _, name := range []string{"catalogue-1-2.json.gz", "Catalogue-1-2.json.gz", "catalogue-1-2.json", "catalogue-1-2.json.gz\n", "xcatalogue-1-2.json.gz"} {
		if err := os.WriteFile(filepath.Join(h.api.PublicDir, name), []byte("copy"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]struct {
		status int
		body   string
	}{
		"catalogue-1-2.json.gz":    {http.StatusOK, "copy"},
		"catalogue-1-3.json.gz":    {http.StatusNotFound, `{"code":"not_found","error":"no such catalogue"}` + "\n"},
		"Catalogue-1-2.json.gz":    {http.StatusNotFound, `{"code":"not_found","error":"no such file"}` + "\n"},
		"catalogue-1-2.json":       {http.StatusNotFound, `{"code":"not_found","error":"no such file"}` + "\n"},
		"catalogue-1-2.json.gz%0A": {http.StatusNotFound, `{"code":"not_found","error":"no such file"}` + "\n"},
		"xcatalogue-1-2.json.gz":   {http.StatusNotFound, `{"code":"not_found","error":"no such file"}` + "\n"},
		"%2e%2e%2fhub.key":         {http.StatusNotFound, `{"code":"not_found","error":"no such file"}` + "\n"},
	} {
		resp, body := h.get(hubwire.PathFiles + path)
		if resp.StatusCode != want.status || string(body) != want.body {
			t.Errorf("%s: got %d %q, want %d %q", path, resp.StatusCode, body, want.status, want.body)
		}
	}
}
