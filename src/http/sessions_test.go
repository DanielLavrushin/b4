package http

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/gorilla/websocket"
)

func useSessionStore(t *testing.T) (restart func(), file string) {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "b4.json")
	loadSessions(cfgPath)
	t.Cleanup(func() { loadSessions("") })
	return func() { loadSessions(cfgPath) }, filepath.Join(filepath.Dir(cfgPath), sessionsFileName)
}

func storedSession(tok string) (webSession, bool) {
	activeTokensMu.Lock()
	defer activeTokensMu.Unlock()
	s, ok := activeTokens[hashToken(tok)]
	if !ok {
		return webSession{}, false
	}
	return *s, true
}

func sessionCount() int {
	activeTokensMu.Lock()
	defer activeTokensMu.Unlock()
	return len(activeTokens)
}

func mustIssue(t *testing.T, cfg *config.Config, remember bool) string {
	t.Helper()
	tok, err := issueToken(cfg, remember)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	return tok
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return raw
}

func TestARestartedServerKeepsTheSessionsItIssued(t *testing.T) {
	hash, err := config.HashPassword("admin")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.NewConfig()
	cfg.ConfigPath = filepath.Join(t.TempDir(), "config.json")
	cfg.System.WebServer.Username = "admin"
	cfg.System.WebServer.Password = hash

	base, srv := startChainWith(t, cfg)
	token := chainLogin(t, base, `{"username":"admin","password":"admin","remember":true}`)
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	loadSessions("")

	base, _ = startChainWith(t, cfg)
	req, err := http.NewRequest(http.MethodGet, base+"/api/auth/check", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var check struct {
		Authenticated bool `json:"authenticated"`
	}
	err = json.NewDecoder(resp.Body).Decode(&check)
	resp.Body.Close()
	if err != nil || !check.Authenticated {
		t.Fatalf("a session issued before the restart is not authenticated after it: %v", err)
	}
	if code, err := openStream(t, base, liveStreams[0], "http://tool.example", token); err != nil {
		t.Fatalf("a session issued before the restart cannot open a live stream after it, got %d: %v", code, err)
	}
	if s, ok := storedSession(token); !ok || s.TTL != rememberTokenTTL {
		t.Fatalf("the restored session lost its remembered lifetime")
	}
}

func TestASessionSurvivesARestart(t *testing.T) {
	restart, _ := useSessionStore(t)
	cfg := sessionCfg()
	tok := mustIssue(t, cfg, false)

	restart()

	if !validateToken(cfg, tok) {
		t.Fatalf("a session issued before a restart must still be valid after it")
	}
}

func TestARememberedLoginKeepsItsThirtyDaysAcrossARestart(t *testing.T) {
	restart, _ := useSessionStore(t)
	hash, err := config.HashPassword("secret")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.NewConfig()
	cfg.System.WebServer.Username = "admin"
	cfg.System.WebServer.Password = hash
	cfgPtr := &atomic.Pointer[config.Config]{}
	cfgPtr.Store(&cfg)
	login := handleLogin(cfgPtr)

	signIn := func(body string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		login(rec, httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body)))
		var resp struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil || resp.Token == "" {
			t.Fatalf("login %s answered %d: %v", body, rec.Code, err)
		}
		return resp.Token
	}
	remembered := signIn(`{"username":"admin","password":"secret","remember":true}`)
	plain := signIn(`{"username":"admin","password":"secret"}`)

	restart()

	for _, tc := range []struct {
		name string
		tok  string
		ttl  time.Duration
	}{{"remembered", remembered, rememberTokenTTL}, {"plain", plain, tokenTTL}} {
		if !validateToken(&cfg, tc.tok) {
			t.Fatalf("the %s session must survive a restart", tc.name)
		}
		s, _ := storedSession(tc.tok)
		left := time.Until(s.Expires)
		if s.TTL != tc.ttl || left > tc.ttl || left < tc.ttl-time.Minute {
			t.Fatalf("the %s session has ttl %s and %s left, want %s", tc.name, s.TTL, left, tc.ttl)
		}
	}
}

func TestAnExpiredSessionIsNotRestored(t *testing.T) {
	restart, file := useSessionStore(t)
	cfg := sessionCfg()
	expired := mustIssue(t, cfg, true)
	live := mustIssue(t, cfg, false)
	activeTokensMu.Lock()
	snapshot := make(map[string]webSession, len(activeTokens))
	for h, s := range activeTokens {
		snapshot[h] = *s
	}
	activeTokensMu.Unlock()
	past := snapshot[hashToken(expired)]
	past.Expires = time.Now().Add(-time.Minute)
	snapshot[hashToken(expired)] = past
	if err := writeSessions(file, snapshot); err != nil {
		t.Fatal(err)
	}

	restart()

	if _, ok := storedSession(expired); ok {
		t.Fatalf("an expired session came back after a restart")
	}
	if _, ok := storedSession(live); !ok {
		t.Fatalf("a live session saved next to an expired one must come back")
	}
}

func TestALoggedOutSessionIsNotRestored(t *testing.T) {
	restart, _ := useSessionStore(t)
	cfg := sessionCfg()
	leaving := mustIssue(t, cfg, true)
	staying := mustIssue(t, cfg, true)

	req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	req.Header.Set("Authorization", "Bearer "+leaving)
	rec := httptest.NewRecorder()
	handleLogout(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout answered %d", rec.Code)
	}

	restart()

	if validateToken(cfg, leaving) {
		t.Fatalf("a session ended by logout came back after a restart")
	}
	if !validateToken(cfg, staying) {
		t.Fatalf("logging out one session must keep the other")
	}
}

func TestTheSessionsFileHoldsNoTokenAndOnlyItsOwnerReadsIt(t *testing.T) {
	_, file := useSessionStore(t)
	tok := mustIssue(t, sessionCfg(), true)

	raw := readFile(t, file)
	if bytes.Contains(raw, []byte(tok)) {
		t.Fatalf("the sessions file holds a raw token")
	}
	if !bytes.Contains(raw, []byte(hashToken(tok))) {
		t.Fatalf("the sessions file does not hold the session")
	}
	if strings.Contains(string(raw), "hashed") {
		t.Fatalf("the sessions file holds the stored password")
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("the sessions file has mode %o, want 600", info.Mode().Perm())
	}
}

func TestChangingTheCredentialsEndsEverySession(t *testing.T) {
	restart, file := useSessionStore(t)
	cfgPtr := &atomic.Pointer[config.Config]{}
	cfgPtr.Store(sessionCfg())
	h := authMiddleware(cfgPtr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	get := func(tok string) int {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	for _, tc := range []struct {
		name   string
		change func(*config.Config)
	}{
		{"password", func(c *config.Config) { c.System.WebServer.Password = "rehashed" }},
		{"username", func(c *config.Config) { c.System.WebServer.Username = "owner" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := sessionCfg()
			cfgPtr.Store(before)
			old := mustIssue(t, before, true)
			if got := get(old); got != http.StatusOK {
				t.Fatalf("a fresh session answered %d", got)
			}

			after := sessionCfg()
			tc.change(after)
			cfgPtr.Store(after)
			if got := get(old); got != http.StatusUnauthorized {
				t.Fatalf("a session issued under the old %s answered %d, want 401", tc.name, got)
			}
			if bytes.Contains(readFile(t, file), []byte(hashToken(old))) {
				t.Fatalf("a session ended by a %s change is still in the sessions file", tc.name)
			}
			fresh := mustIssue(t, after, false)
			if got := get(fresh); got != http.StatusOK {
				t.Fatalf("a session issued after the %s change answered %d", tc.name, got)
			}

			cfgPtr.Store(before)
			restart()
			if got := get(old); got != http.StatusUnauthorized {
				t.Fatalf("a session ended by a %s change came back when the old %s returned, answered %d", tc.name, tc.name, got)
			}
		})
	}
}

func TestTheOwnersSessionKeepsWorkingRightAfterLoginIsTurnedOff(t *testing.T) {
	withoutAuth := config.NewConfig()
	cfgPtr := &atomic.Pointer[config.Config]{}
	cfgPtr.Store(&withoutAuth)
	t.Cleanup(func() { loginDroppedAt.Store(0) })
	srv := httptest.NewUnstartedServer(authMiddleware(cfgPtr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))
	srv.Config.ConnContext = authAtAccept(cfgPtr)
	srv.Start()
	t.Cleanup(srv.Close)
	token := mustIssue(t, sessionCfg(), false)
	t.Cleanup(func() { revokeToken(token) })

	noteLoginChanged(&withoutAuth)
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/config", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a session issued under the login must keep working while login is being turned off, got %d", resp.StatusCode)
	}
}

func TestASessionEndedByTurningLoginOffStaysEndedWhenTheCredentialsReturn(t *testing.T) {
	t.Cleanup(func() { loginDroppedAt.Store(0) })
	off := config.NewConfig()
	for _, tc := range []struct {
		name      string
		restarted bool
	}{{"live", false}, {"after a restart", true}} {
		t.Run(tc.name, func(t *testing.T) {
			restart, file := useSessionStore(t)
			cfg := sessionCfg()
			tok := mustIssue(t, cfg, true)

			noteLoginChanged(&off)
			if !validateToken(&off, tok) {
				t.Fatalf("a session must keep working while login is being turned off")
			}

			if tc.restarted {
				restart()
				keepSessionsOf(cfg)
				if bytes.Contains(readFile(t, file), []byte(hashToken(tok))) {
					t.Fatalf("a start under the returned credentials kept a session from before login was turned off in the sessions file")
				}
			}
			if validateToken(cfg, tok) {
				t.Fatalf("a session from before login was turned off came back when the same credentials returned")
			}
			if bytes.Contains(readFile(t, file), []byte(hashToken(tok))) {
				t.Fatalf("a session from before login was turned off is still in the sessions file")
			}
		})
	}
}

func TestAStartUnderOtherCredentialsOrWithoutLoginDropsTheStoredSessions(t *testing.T) {
	hash, err := config.HashPassword("admin")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*config.Config)
	}{
		{"other credentials", func(c *config.Config) { c.System.WebServer.Password = "rehashed" }},
		{"login off", func(c *config.Config) { c.System.WebServer.Username, c.System.WebServer.Password = "", "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.NewConfig()
			cfg.ConfigPath = filepath.Join(t.TempDir(), "config.json")
			cfg.System.WebServer.Username = "admin"
			cfg.System.WebServer.Password = hash
			file := filepath.Join(filepath.Dir(cfg.ConfigPath), sessionsFileName)
			stop := func(srv *http.Server) {
				t.Helper()
				if err := srv.Shutdown(context.Background()); err != nil {
					t.Fatal(err)
				}
				loadSessions("")
			}

			base, srv := startChainWith(t, cfg)
			token := chainLogin(t, base, `{"username":"admin","password":"admin","remember":true}`)
			stop(srv)

			changed := cfg
			tc.change(&changed)
			_, srv = startChainWith(t, changed)
			var stored map[string]webSession
			if err := json.Unmarshal(readFile(t, file), &stored); err != nil || len(stored) != 0 {
				t.Fatalf("a start with %s left %d sessions in the sessions file: %v", tc.name, len(stored), err)
			}
			if _, ok := storedSession(token); ok {
				t.Fatalf("a start with %s kept a session issued under the old credentials", tc.name)
			}
			stop(srv)

			base, _ = startChainWith(t, cfg)
			req, err := http.NewRequest(http.MethodGet, base+"/api/auth/check", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			var check struct {
				AuthRequired  bool `json:"auth_required"`
				Authenticated bool `json:"authenticated"`
			}
			err = json.NewDecoder(resp.Body).Decode(&check)
			resp.Body.Close()
			if err != nil || !check.AuthRequired || check.Authenticated {
				t.Fatalf("a session dropped by a start with %s came back when the old credentials returned: %+v %v", tc.name, check, err)
			}
		})
	}
}

func TestASessionEndedByACredentialChangeStaysEndedWhenTheOldCredentialsReturn(t *testing.T) {
	t.Cleanup(func() { loginDroppedAt.Store(0) })
	changed := sessionCfg()
	changed.System.WebServer.Password = "rehashed"
	for _, tc := range []struct {
		name      string
		restarted bool
	}{{"under the new credentials", false}, {"after a restart under the old credentials", true}} {
		t.Run(tc.name, func(t *testing.T) {
			restart, file := useSessionStore(t)
			cfg := sessionCfg()
			tok := mustIssue(t, cfg, true)

			loginDroppedAt.Store(0)
			noteLoginChanged(changed)
			if loginDroppedAt.Load() != 0 {
				t.Fatalf("a credential change that keeps login on was taken for login turned off")
			}
			if !tc.restarted {
				if validateToken(changed, tok) {
					t.Fatalf("a session issued under the old credentials is accepted under the new ones")
				}
				return
			}
			restart()
			keepSessionsOf(cfg)
			if validateToken(cfg, tok) {
				t.Fatalf("a session ended by a credential change came back after a restart under the old credentials")
			}
			if bytes.Contains(readFile(t, file), []byte(hashToken(tok))) {
				t.Fatalf("a session ended by a credential change is still in the sessions file")
			}
		})
	}
}

func TestALoginThatFinishesAfterASaveFollowsTheSavedLogin(t *testing.T) {
	t.Cleanup(func() { loginDroppedAt.Store(0) })
	const ip = "192.0.2.7"
	failures := func() int {
		loginAttemptsMu.Lock()
		defer loginAttemptsMu.Unlock()
		if a := loginAttempts[ip]; a != nil {
			return a.fails
		}
		return 0
	}
	off := config.NewConfig()
	other := sessionCfg()
	other.System.WebServer.Password = "rehashed"
	for _, tc := range []struct {
		name     string
		saved    *config.Config
		loginOff bool
		code     int
		body     string
	}{
		{"login turned off", &off, true, http.StatusOK, `{"auth_required":false}`},
		{"credentials changed", other, false, http.StatusUnauthorized, `{"error":"invalid credentials"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useSessionStore(t)
			t.Cleanup(func() { recordLoginSuccess(ip) })
			checked := sessionCfg()
			owner := mustIssue(t, checked, true)
			recordLoginFailure(ip)
			cfgPtr := &atomic.Pointer[config.Config]{}
			cfgPtr.Store(tc.saved)
			noteLoginChanged(tc.saved)
			before := sessionCount()

			rec := httptest.NewRecorder()
			finishLogin(rec, ip, checked, cfgPtr, true)

			if got := strings.TrimSpace(rec.Body.String()); rec.Code != tc.code || got != tc.body {
				t.Fatalf("a login checked against the old credentials answered %d %s, want %d %s", rec.Code, got, tc.code, tc.body)
			}
			if _, ok := storedSession(owner); ok != tc.loginOff || sessionCount() != before {
				t.Fatalf("the login changed the sessions: the owner's is kept %v, %d in all, %d before the login", ok, sessionCount(), before)
			}
			if tc.loginOff && !validateToken(&off, owner) {
				t.Fatalf("the owner's session stopped working right after login was turned off")
			}
			if n := failures(); n != 1 {
				t.Fatalf("the login left %d failures on record, want the 1 from before", n)
			}
		})
	}

	t.Run("credentials unchanged", func(t *testing.T) {
		useSessionStore(t)
		checked := sessionCfg()
		recordLoginFailure(ip)
		cfgPtr := &atomic.Pointer[config.Config]{}
		cfgPtr.Store(sessionCfg())

		rec := httptest.NewRecorder()
		finishLogin(rec, ip, checked, cfgPtr, false)

		var resp struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil || rec.Code != http.StatusOK || !validateToken(checked, resp.Token) {
			t.Fatalf("a login under unchanged credentials answered %d without a working token: %v", rec.Code, err)
		}
		if n := failures(); n != 0 {
			t.Fatalf("a successful login left %d failures on record", n)
		}
	})
}

func TestTheSlidingRefreshWritesAtMostOnceAnHour(t *testing.T) {
	_, file := useSessionStore(t)
	cfg := sessionCfg()
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("the sessions file exists before any login: %v", err)
	}
	tok := mustIssue(t, cfg, false)
	issued := readFile(t, file)

	if !validateToken(cfg, tok) {
		t.Fatalf("a fresh session must validate")
	}
	if !bytes.Equal(readFile(t, file), issued) {
		t.Fatalf("a request within the hour rewrote the sessions file")
	}

	activeTokensMu.Lock()
	s := activeTokens[hashToken(tok)]
	s.written = s.Expires.Add(-sessionWriteSlack - time.Minute)
	activeTokensMu.Unlock()
	if !validateToken(cfg, tok) {
		t.Fatalf("the session must still validate")
	}
	moved := readFile(t, file)
	if bytes.Equal(moved, issued) {
		t.Fatalf("an expiry that moved more than an hour was not written")
	}
	var stored map[string]webSession
	if err := json.Unmarshal(moved, &stored); err != nil {
		t.Fatal(err)
	}
	if got, want := stored[hashToken(tok)].Expires, s.Expires; !got.Equal(want) {
		t.Fatalf("the file holds expiry %s, want %s", got, want)
	}
}

func TestARestoredSessionOpensALiveStream(t *testing.T) {
	restart, _ := useSessionStore(t)
	rig := newSocketRig(t, false)
	tok := mustIssue(t, sessionCfg(), false)

	restart()

	rig.open(t, tok)
	activeTokensMu.Lock()
	tracked := len(tokenSockets[hashToken(tok)])
	activeTokensMu.Unlock()
	if tracked != 1 {
		t.Fatalf("the restored session tracks %d sockets, want 1", tracked)
	}
}

func TestAMissingOrCorruptSessionsFileStartsEmpty(t *testing.T) {
	restart, file := useSessionStore(t)
	cfg := sessionCfg()

	restart()
	if n := sessionCount(); n != 0 {
		t.Fatalf("a missing file restored %d sessions", n)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("loading must not create the file: %v", err)
	}

	tok := mustIssue(t, cfg, false)
	if err := os.WriteFile(file, []byte(`{"not json`), 0600); err != nil {
		t.Fatal(err)
	}
	restart()
	if _, ok := storedSession(tok); ok || sessionCount() != 0 {
		t.Fatalf("a corrupt file must start empty")
	}
	fresh := mustIssue(t, cfg, false)
	var stored map[string]webSession
	if err := json.Unmarshal(readFile(t, file), &stored); err != nil || len(stored) != 1 {
		t.Fatalf("the next login must replace a corrupt file, got %d sessions: %v", len(stored), err)
	}

	future := time.Now().Add(time.Hour)
	entries := map[string]any{
		hashToken(fresh):     map[string]any{"expires": future, "ttl": tokenTTL, "creds": credsFingerprint(cfg)},
		hashToken("no-ttl"):  map[string]any{"expires": future, "ttl": 0, "creds": credsFingerprint(cfg)},
		hashToken("odd-ttl"): map[string]any{"expires": future, "ttl": time.Hour, "creds": credsFingerprint(cfg)},
		hashToken("no-cred"): map[string]any{"expires": future, "ttl": tokenTTL},
		hashToken("bad-exp"): map[string]any{"expires": "soon", "ttl": tokenTTL, "creds": credsFingerprint(cfg)},
		hashToken("bad-ttl"): map[string]any{"expires": future, "ttl": "long", "creds": credsFingerprint(cfg)},
		"not-a-hash":         map[string]any{"expires": future, "ttl": tokenTTL, "creds": credsFingerprint(cfg)},
		hashToken("null"):    nil,
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	restart()
	if n := sessionCount(); n != 1 || !validateToken(cfg, fresh) {
		t.Fatalf("malformed entries must be skipped and the valid one kept, restored %d", n)
	}
}

func TestABackupRestoreDoesNotBringBackALoggedOutSession(t *testing.T) {
	hash, err := config.HashPassword("admin")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.NewConfig()
	cfg.ConfigPath = filepath.Join(t.TempDir(), "config.json")
	cfg.System.WebServer.Username = "admin"
	cfg.System.WebServer.Password = hash
	if err := os.WriteFile(cfg.ConfigPath, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}

	base, srv := startChainWith(t, cfg)
	lost := chainLogin(t, base, `{"username":"admin","password":"admin","remember":true}`)
	owner := chainLogin(t, base, `{"username":"admin","password":"admin","remember":true}`)
	send := func(base, method, path, token string, body *bytes.Buffer, contentType string) *http.Response {
		t.Helper()
		if body == nil {
			body = &bytes.Buffer{}
		}
		req, err := http.NewRequest(method, base+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	resp := send(base, http.MethodGet, "/api/backup", owner, nil, "")
	archive, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("backup answered %d: %v", resp.StatusCode, err)
	}
	gr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gr)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(header.Name, sessionsFileName) {
			t.Errorf("the backup carries the sessions file as %s", header.Name)
		}
	}

	resp = send(base, http.MethodPost, "/api/auth/logout", lost, nil, "")
	resp.Body.Close()

	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	part, err := mw.CreateFormFile("file", "backup.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	part.Write(archive)
	mw.Close()
	resp = send(base, http.MethodPost, "/api/backup/restore", owner, &form, mw.FormDataContentType())
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("restore answered %d", resp.StatusCode)
	}

	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	loadSessions("")
	base, _ = startChainWith(t, cfg)

	for _, tc := range []struct {
		name  string
		token string
		want  bool
	}{{"logged-out", lost, false}, {"owner's", owner, true}} {
		resp := send(base, http.MethodGet, "/api/auth/check", tc.token, nil, "")
		var check struct {
			Authenticated bool `json:"authenticated"`
		}
		err := json.NewDecoder(resp.Body).Decode(&check)
		resp.Body.Close()
		if err != nil || check.Authenticated != tc.want {
			t.Fatalf("the %s session is authenticated=%v after a restore and a restart, want %v: %v", tc.name, check.Authenticated, tc.want, err)
		}
	}
}

func TestACredentialChangeClosesTheStreamsOfEveryOldSession(t *testing.T) {
	_, file := useSessionStore(t)
	rig := newSocketRig(t, false)
	other := mustIssue(t, sessionCfg(), true)
	owner := mustIssue(t, sessionCfg(), true)
	conn := rig.open(t, other)

	changed := sessionCfg()
	changed.System.WebServer.Password = "rehashed"
	rig.cfg.Store(changed)
	if validateToken(changed, owner) {
		t.Fatalf("a session issued under the old password must be refused")
	}

	expectClosed(t, conn)
	activeTokensMu.Lock()
	_, inMemory := activeTokens[hashToken(other)]
	tracked := len(tokenSockets[hashToken(other)])
	activeTokensMu.Unlock()
	if inMemory || tracked != 0 {
		t.Fatalf("another old session is still live after the change: in memory %v, %d sockets", inMemory, tracked)
	}
	if bytes.Contains(readFile(t, file), []byte(hashToken(other))) {
		t.Fatalf("another old session is still in the sessions file after the change")
	}
}

func TestACredentialChangeEndsTheOldSessionsAndClosesTheirStreamsAtOnce(t *testing.T) {
	_, file := useSessionStore(t)
	rig := newSocketRig(t, false)
	old := mustIssue(t, sessionCfg(), true)
	conn := rig.open(t, old)

	changed := sessionCfg()
	changed.System.WebServer.Password = "rehashed"
	rig.cfg.Store(changed)
	fresh := "issued-under-the-new-login"
	activeTokensMu.Lock()
	activeTokens[hashToken(fresh)] = &webSession{Expires: time.Now().Add(tokenTTL), TTL: tokenTTL, Creds: credsFingerprint(changed)}
	activeTokensMu.Unlock()
	noteLoginChanged(changed)

	expectClosed(t, conn)
	if _, ok := storedSession(old); ok {
		t.Fatalf("a session issued under the old password is still live after the change")
	}
	if bytes.Contains(readFile(t, file), []byte(hashToken(old))) {
		t.Fatalf("a session issued under the old password is still in the sessions file after the change")
	}
	if s, ok := storedSession(fresh); !ok || s.Creds != credsFingerprint(changed) {
		t.Fatalf("a session issued under the new password ended with the old ones")
	}
}

type stalledConn struct {
	net.Conn
	release, closed chan struct{}
}

func (c *stalledConn) Close() error {
	<-c.release
	close(c.closed)
	return nil
}

func TestAStreamSlowToCloseDoesNotHoldUpTheSaveThatChangedTheLogin(t *testing.T) {
	useSessionStore(t)
	old := mustIssue(t, sessionCfg(), true)
	conn := &stalledConn{release: make(chan struct{}), closed: make(chan struct{})}
	activeTokensMu.Lock()
	tokenSockets[hashToken(old)] = map[net.Conn]struct{}{conn: {}}
	activeTokensMu.Unlock()
	t.Cleanup(func() {
		activeTokensMu.Lock()
		delete(tokenSockets, hashToken(old))
		activeTokensMu.Unlock()
	})

	changed := sessionCfg()
	changed.System.WebServer.Password = "rehashed"
	done := make(chan struct{})
	go func() {
		noteLoginChanged(changed)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		close(conn.release)
		t.Fatalf("the login change waited for an old stream to finish closing")
	}
	if _, ok := storedSession(old); ok {
		t.Fatalf("a session issued under the old password is still live while its stream closes")
	}
	close(conn.release)
	select {
	case <-conn.closed:
	case <-time.After(2 * time.Second):
		t.Fatalf("the stream of a session issued under the old password was never closed")
	}
}

func TestAStopKeepsASessionThatOnlyAnOpenStreamKeptAlive(t *testing.T) {
	restart, _ := useSessionStore(t)
	tok := mustIssue(t, sessionCfg(), false)
	h := hashToken(tok)
	stream, peer := net.Pipe()
	t.Cleanup(func() {
		stream.Close()
		peer.Close()
		activeTokensMu.Lock()
		delete(tokenSockets, h)
		activeTokensMu.Unlock()
	})
	activeTokensMu.Lock()
	activeTokens[h].Expires = time.Now().Add(-time.Minute)
	tokenSockets[h] = map[net.Conn]struct{}{stream: {}}
	activeTokensMu.Unlock()
	saveSessions()

	checkpointSessions()
	restart()
	s, ok := storedSession(tok)
	if !ok || !s.Expires.After(time.Now()) {
		t.Fatalf("a session in use by an open stream was not kept across the stop: kept %v, expires %v", ok, s.Expires)
	}
}

func TestALogoutWhoseWriteFailsDoesNotComeBackAfterARestart(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}
	restart, file := useSessionStore(t)
	cfg := sessionCfg()
	leaving := mustIssue(t, cfg, true)
	dir := filepath.Dir(file)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0700) })

	revokeToken(leaving)
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	restart()

	if validateToken(cfg, leaving) {
		t.Fatalf("a session ended by logout came back after a restart because the logout write failed")
	}
}

func TestAWriteLeavesExpiredSessionsOutOfTheFile(t *testing.T) {
	_, file := useSessionStore(t)
	cfg := sessionCfg()
	expired := mustIssue(t, cfg, true)
	live := mustIssue(t, cfg, false)
	activeTokensMu.Lock()
	activeTokens[hashToken(expired)].Expires = time.Now().Add(-10 * 24 * time.Hour)
	s := activeTokens[hashToken(live)]
	s.written = s.Expires.Add(-sessionWriteSlack - time.Minute)
	activeTokensMu.Unlock()

	if !validateToken(cfg, live) {
		t.Fatalf("the live session must validate")
	}
	var stored map[string]webSession
	if err := json.Unmarshal(readFile(t, file), &stored); err != nil {
		t.Fatal(err)
	}
	if e, ok := stored[hashToken(expired)]; ok {
		t.Fatalf("a session that expired at %s is still written to the file", e.Expires)
	}
	if _, ok := stored[hashToken(live)]; !ok {
		t.Fatalf("the live session is missing from the file")
	}
}

func TestALeftoverTempFileNeitherStaysNorWidensTheSessionsFile(t *testing.T) {
	_, file := useSessionStore(t)
	dir := filepath.Dir(file)
	leftover := filepath.Join(dir, "."+sessionsFileName+".tmp")
	if err := os.WriteFile(leftover, []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(leftover, 0644); err != nil {
		t.Fatal(err)
	}

	mustIssue(t, sessionCfg(), false)

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != sessionsFileName {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("the sessions directory holds %v, want only %s", names, sessionsFileName)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("a leftover temp file left the sessions file with mode %o, want 600", info.Mode().Perm())
	}
}

func TestTokensAreCheckedAgainstTheConfigReadUnderTheSessionLock(t *testing.T) {
	useSessionStore(t)
	cfg := sessionCfg()
	locked := func() *config.Config {
		if activeTokensMu.TryLock() {
			activeTokensMu.Unlock()
			t.Errorf("the configuration was read outside the session lock")
		}
		return cfg
	}
	tok, err := issueTokenUnder(locked, false)
	if err != nil || tok == "" {
		t.Fatalf("issue: %q, %v", tok, err)
	}
	if !validateTokenUnder(locked, tok) {
		t.Fatalf("a fresh session must validate")
	}
}

func TestALoginOvertakenByALoginOffSaveDuringThePasswordCheckIssuesNothing(t *testing.T) {
	useSessionStore(t)
	withA := sessionCfg()
	cfgPtr := &atomic.Pointer[config.Config]{}
	cfgPtr.Store(withA)
	owner := mustIssue(t, withA, true)
	off := config.NewConfig()
	prev := checkPassword
	checkPassword = func(string, string) bool {
		cfgPtr.Store(&off)
		noteLoginChanged(&off)
		return true
	}
	t.Cleanup(func() {
		checkPassword = prev
		loginDroppedAt.Store(0)
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"admin","remember":true}`))
	handleLogin(cfgPtr)(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"auth_required":false`) {
		t.Fatalf("the login answered %d %s, want 200 with auth_required false", rec.Code, rec.Body.String())
	}
	if n := sessionCount(); n != 1 {
		t.Fatalf("%d sessions after the login, want only the owner's", n)
	}
	if !validateToken(&off, owner) {
		t.Fatalf("the owner's session ended inside the grace window")
	}
}

func TestACredentialChangeSavedThroughTheRunningServerEndsTheSessions(t *testing.T) {
	hash, err := config.HashPassword("admin")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.NewConfig()
	cfg.ConfigPath = filepath.Join(t.TempDir(), "config.json")
	cfg.System.WebServer.Username = "admin"
	cfg.System.WebServer.Password = hash
	base, _ := startChainWith(t, cfg)
	token := chainLogin(t, base, `{"username":"admin","password":"admin","remember":true}`)

	send := func(method string, body io.Reader) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, base+"/api/config", body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp := send(http.MethodGet, nil)
	var running map[string]any
	err = json.NewDecoder(resp.Body).Decode(&running)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("reading the config answered %d: %v", resp.StatusCode, err)
	}
	running["system"].(map[string]any)["web_server"].(map[string]any)["username"] = "owner"
	raw, err := json.Marshal(running)
	if err != nil {
		t.Fatal(err)
	}
	resp = send(http.MethodPut, bytes.NewReader(raw))
	saved, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("saving a new username answered %d: %s", resp.StatusCode, saved)
	}
	if _, ok := storedSession(token); ok {
		t.Fatalf("a username change saved through the running server left the session issued under the old login in place")
	}
}

func TestTurningLoginBackOnThroughTheRunningServerClosesTheStreamsFromBefore(t *testing.T) {
	t.Cleanup(func() { loginDroppedAt.Store(0) })
	hash, err := config.HashPassword("admin")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.NewConfig()
	cfg.ConfigPath = filepath.Join(t.TempDir(), "config.json")
	cfg.System.WebServer.Username = "admin"
	cfg.System.WebServer.Password = hash
	base, _ := startChainWith(t, cfg)
	token := chainLogin(t, base, `{"username":"admin","password":"admin","remember":true}`)
	stream, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/api/ws/logs?token="+token, nil)
	if err != nil {
		t.Fatalf("a stream with a live token must open: %v", err)
	}
	t.Cleanup(func() { stream.Close() })

	send := func(method string, body io.Reader) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, base+"/api/config", body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	save := func(what, username, password string) {
		t.Helper()
		resp := send(http.MethodGet, nil)
		var running map[string]any
		err := json.NewDecoder(resp.Body).Decode(&running)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("reading the config before %s answered %d: %v", what, resp.StatusCode, err)
		}
		ws := running["system"].(map[string]any)["web_server"].(map[string]any)
		ws["username"], ws["password"] = username, password
		raw, err := json.Marshal(running)
		if err != nil {
			t.Fatal(err)
		}
		resp = send(http.MethodPut, bytes.NewReader(raw))
		saved, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s answered %d: %s", what, resp.StatusCode, saved)
		}
	}

	save("turning login off", "", "")
	activeTokensMu.Lock()
	tracked := len(tokenSockets[hashToken(token)])
	activeTokensMu.Unlock()
	if tracked != 1 {
		t.Fatalf("turning login off left %d tracked streams of the owner's session, want 1", tracked)
	}

	save("turning login back on", "admin", "admin")
	expectClosed(t, stream)
	if _, ok := storedSession(token); ok {
		t.Fatalf("a session from before login was turned off is still live after it was turned back on")
	}
}

func TestAuthCheckCarriesTheInterfaceLanguageInEveryLoginState(t *testing.T) {
	useSessionStore(t)
	cfg := sessionCfg()
	cfg.System.WebServer.Language = "ru"
	token := mustIssue(t, cfg, true)
	open := config.NewConfig()
	open.System.WebServer.Language = "ru"
	for _, tc := range []struct {
		name  string
		cfg   *config.Config
		token string
	}{
		{"no login set", &open, ""},
		{"signed out", cfg, ""},
		{"signed in", cfg, token},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfgPtr := &atomic.Pointer[config.Config]{}
			cfgPtr.Store(tc.cfg)
			req := httptest.NewRequest(http.MethodGet, "/api/auth/check", nil)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			rec := httptest.NewRecorder()
			handleAuthCheck(cfgPtr)(rec, req)
			var body struct {
				Authenticated bool   `json:"authenticated"`
				Language      string `json:"language"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Language != "ru" || body.Authenticated != (tc.token != "") {
				t.Fatalf("the auth check answered %s, want language ru", rec.Body.String())
			}
		})
	}
}
