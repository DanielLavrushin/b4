package handler

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/geodat"
)

func geodatRemoveAPI(t *testing.T, sitePath, ipPath string) (*API, *http.ServeMux) {
	t.Helper()
	api, mux := concurrentAdoptAPI(t)
	storeConcurrently(t, api, func(c *config.Config) {
		c.System.Geo.GeoSitePath, c.System.Geo.GeoIpPath = sitePath, ipPath
	})
	return api, mux
}

func writeGeodat(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func undeletableGeodat(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Join(path, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}

func geoPaths(api *API) geodat.GeoDatConfig {
	geo := api.getCfg().System.Geo
	return geodat.GeoDatConfig{GeoSitePath: geo.GeoSitePath, GeoIpPath: geo.GeoIpPath}
}

func onDisk(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestGeodatRemoveDeletesTheFilesB4WroteAndKeepsTheOthers(t *testing.T) {
	site, ip := writeGeodat(t, "geosite.dat"), writeGeodat(t, "mine.dat")
	api, mux := geodatRemoveAPI(t, site, ip)
	logged := captureLog(t)

	rec := serve(mux, http.MethodPost, "/api/geodat/remove", `{"type":"both"}`)
	want := `{"success":true,"message":"Disabled: geosite, geoip. Deleted: ` + site + `","removed":["` + site + `"],"kept":["` + ip + `"]}` + "\n"
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Errorf("got %d %q, want %q", rec.Code, rec.Body.String(), want)
	}
	if onDisk(site) || !onDisk(ip) || geoPaths(api) != (geodat.GeoDatConfig{}) {
		t.Errorf("geosite.dat on disk %v, mine.dat on disk %v, paths %+v", onDisk(site), onDisk(ip), geoPaths(api))
	}
	keeping := "geodat remove: keeping " + ip + " on disk, " + ip + " is not named geoip.dat: file was not written by b4"
	if got := logLinesAt("WARN", logged.String()); !slices.Contains(got, keeping) {
		t.Errorf("logged %q, want %q", got, keeping)
	}
}

func TestGeodatRemoveTouchesOnlyTheRequestedKind(t *testing.T) {
	site, ip := writeGeodat(t, "geosite.dat"), writeGeodat(t, "geoip.dat")
	api, mux := geodatRemoveAPI(t, site, ip)

	rec := serve(mux, http.MethodPost, "/api/geodat/remove", `{"type":"geoip"}`)
	want := `{"success":true,"message":"Disabled: geoip. Deleted: ` + ip + `","removed":["` + ip + `"],"kept":[]}` + "\n"
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Errorf("got %d %q, want %q", rec.Code, rec.Body.String(), want)
	}
	if !onDisk(site) || onDisk(ip) || geoPaths(api) != (geodat.GeoDatConfig{GeoSitePath: site}) {
		t.Errorf("geosite.dat on disk %v, geoip.dat on disk %v, paths %+v", onDisk(site), onDisk(ip), geoPaths(api))
	}
}

func TestGeodatRemoveStopsAtAFileItCannotDelete(t *testing.T) {
	for kind, name := range map[string]string{"geosite": "geosite.dat", "geoip": "geoip.dat"} {
		t.Run(kind, func(t *testing.T) {
			site, ip := writeGeodat(t, "geosite.dat"), writeGeodat(t, "geoip.dat")
			failed := undeletableGeodat(t, name)
			if kind == "geosite" {
				site = failed
			} else {
				ip = failed
			}
			api, mux := geodatRemoveAPI(t, site, ip)
			before := geoPaths(api)
			logged := captureLog(t)

			rec := serve(mux, http.MethodPost, "/api/geodat/remove", `{"type":"both"}`)
			reason := "failed to delete " + failed + ": remove " + failed + ": directory not empty"
			if rec.Code != http.StatusInternalServerError || rec.Body.String() != `{"error":"`+reason+`"}`+"\n" {
				t.Errorf("got %d %q, want 500 with %q", rec.Code, rec.Body.String(), reason)
			}
			if got := logLinesAt("ERROR", logged.String()); !slices.Equal(got, []string{"geodat remove: " + reason}) {
				t.Errorf("logged %q", got)
			}
			if !onDisk(ip) || geoPaths(api) != before {
				t.Errorf("geoip.dat on disk %v, paths %+v, want the file and the settings kept", onDisk(ip), geoPaths(api))
			}
		})
	}
}
