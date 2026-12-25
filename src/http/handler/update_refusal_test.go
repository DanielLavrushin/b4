package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAnUpdateB4CannotDoIsRefusedWithTheSameAnswerOnBothRoutes(t *testing.T) {
	const (
		docker     = `{"success":false,"message":"Cannot update: B4 is running inside Docker. Pull the latest image and recreate your container to update.","service_manager":"docker"}`
		standalone = `{"success":false,"message":"Cannot update: B4 is not running as a service. Please update manually.","service_manager":"standalone"}`
		badTag     = `{"success":false,"message":"Cannot update: \"1.84.0\" is not a release tag such as v1.84.0","service_manager":""}`
	)
	for _, c := range []struct{ name, manager, path, body, want string }{
		{"docker", "docker", "/api/system/update", `{"version":"v1.84.0"}`, docker},
		{"docker upload", "docker", "/api/system/update/upload", "", docker},
		{"standalone", "standalone", "/api/system/update", `{}`, standalone},
		{"standalone upload", "standalone", "/api/system/update/upload", "", standalone},
		{"not a release tag", "systemd", "/api/system/update", `{"version":"1.84.0"}`, badTag},
	} {
		t.Run(c.name, func(t *testing.T) {
			api, launched := newUploadTestAPI(t, c.manager)
			api.mux.HandleFunc("/api/system/update", api.handleUpdate)
			rec := serve(api.mux, http.MethodPost, c.path, c.body)
			if rec.Code != http.StatusBadRequest || rec.Body.String() != c.want+"\n" {
				t.Errorf("got %d %q, want 400 %q", rec.Code, rec.Body.String(), c.want)
			}
			expectPlainJSONAnswer(t, rec)
			if len(*launched) != 0 {
				t.Errorf("a refused update must not start the installer: %+v", *launched)
			}
		})
	}
}

func expectPlainJSONAnswer(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" || rec.Flushed {
		t.Errorf("content type %q, flushed %v: want JSON sent in one piece", got, rec.Flushed)
	}
}
