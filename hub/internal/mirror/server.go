package mirror

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/daniellavrushin/b4/hubwire"
	"github.com/daniellavrushin/b4hub/internal/api"
	"github.com/daniellavrushin/b4hub/internal/asn"
	"github.com/daniellavrushin/b4hub/internal/catalogue"
)

const cacheNever = "no-cache"

//go:embed templates/index.html
var templateFS embed.FS

var page = template.Must(template.New("index.html").ParseFS(templateFS, "templates/index.html"))

func (s *Service) Router() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+hubwire.PathHealth, s.health)
	mux.HandleFunc("GET "+hubwire.PathManifest, s.manifest)
	mux.HandleFunc("GET "+hubwire.PathFiles+"{file}", s.catalogueFile)
	mux.HandleFunc("GET "+hubwire.PathBlob+"{hash}", s.blob)
	mux.HandleFunc("POST "+hubwire.PathMessage, s.message)
	mux.HandleFunc("GET /{$}", s.index)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/b4/") {
			w.Header().Set(HeaderNode, s.node)
		}
		mux.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"code": code, "error": message})
}

func (s *Service) health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", cacheNever)
	if s.current() == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("no catalogue copy yet"))
		return
	}
	_, _ = w.Write([]byte("ok"))
}

func (s *Service) manifest(w http.ResponseWriter, r *http.Request) {
	raw, err := os.ReadFile(filepath.Join(s.opts.Layout.Public(), catalogue.ManifestFile))
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusServiceUnavailable, "not_synced", "no catalogue copy yet")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", cacheNever)
	_, _ = w.Write(raw)
}

func (s *Service) catalogueFile(w http.ResponseWriter, r *http.Request) {
	api.ServeCatalogueFile(w, r, s.opts.Layout.Public())
}

func (s *Service) blob(w http.ResponseWriter, r *http.Request) {
	api.ServeBlob(w, r, s.opts.Layout.Blobs())
}

func (s *Service) message(w http.ResponseWriter, r *http.Request) {
	raw, ok := api.ReadMessage(w, r)
	if !ok {
		return
	}
	client := asn.ClientIP(r)
	s.noteUntrustedProxy(r, client)
	answer := s.relay.Handle(r.Context(), raw, client, r.Header.Get(HeaderVia))
	contentType := answer.ContentType
	if contentType == "" {
		contentType = "application/json"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", cacheNever)
	if answer.RetryAfter != "" {
		w.Header().Set("Retry-After", answer.RetryAfter)
	}
	w.WriteHeader(answer.Status)
	_, _ = w.Write(answer.Body)
}

var forwardingHeaders = []string{"X-Forwarded-For", "X-Real-IP", "CF-Connecting-IP"}

func (s *Service) noteUntrustedProxy(r *http.Request, client net.IP) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer := net.ParseIP(strings.Trim(host, "[]"))
	if peer == nil || client == nil || !peer.Equal(client) {
		return
	}
	for _, name := range forwardingHeaders {
		if r.Header.Get(name) == "" {
			continue
		}
		s.proxyNote.Do(func() {
			log.Printf("mirror: requests from %s carry %s, but --trusted-proxies does not name that proxy, so every router behind it counts as one client for the per-client limits", peer, name)
		})
		return
	}
}

func (s *Service) index(w http.ResponseWriter, r *http.Request) {
	status := s.Status()
	status.Queued = s.relay.Queued()
	var buf bytes.Buffer
	if err := page.Execute(&buf, newPageView(pageLang(r), status)); err != nil {
		log.Printf("mirror: render index: %v", err)
		http.Error(w, "page failed to render", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", cacheNever)
	w.Header().Set("Vary", "Accept-Language")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(buf.Bytes())
}
