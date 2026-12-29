package http

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/http/handler"
)

const (
	tokenTTL         = 24 * time.Hour
	rememberTokenTTL = 30 * 24 * time.Hour
	loginMaxFails    = 5
	loginWindow      = 15 * time.Minute
	loginLockout     = 5 * time.Minute
)

var checkPassword = config.CheckPassword

var (
	activeTokens   = make(map[string]*webSession)
	tokenSockets   = make(map[string]map[net.Conn]struct{})
	activeTokensMu sync.Mutex
)

func issueToken(cfg *config.Config, remember bool) (string, error) {
	return issueTokenUnder(func() *config.Config { return cfg }, remember)
}

func issueTokenUnder(current func() *config.Config, remember bool) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b)
	ttl := tokenTTL
	if remember {
		ttl = rememberTokenTTL
	}
	activeTokensMu.Lock()
	cfg := current()
	if cfg == nil {
		activeTokensMu.Unlock()
		return "", nil
	}
	stale := dropStaleLocked(cfg)
	activeTokens[hashToken(tok)] = &webSession{Expires: time.Now().Add(ttl), TTL: ttl, Creds: credsFingerprint(cfg)}
	activeTokensMu.Unlock()
	closeSockets(stale...)
	saveSessions()
	return tok, nil
}

func validateToken(cfg *config.Config, tok string) bool {
	return validateTokenUnder(func() *config.Config { return cfg }, tok)
}

func validateTokenUnder(current func() *config.Config, tok string) bool {
	if tok == "" {
		return false
	}
	h := hashToken(tok)
	now := time.Now()
	activeTokensMu.Lock()
	cfg := current()
	s, ok := activeTokens[h]
	if !ok {
		activeTokensMu.Unlock()
		return false
	}
	var stale []map[net.Conn]struct{}
	valid, save := true, false
	switch {
	case credsMismatch(s, cfg):
		stale = dropStaleLocked(cfg)
		valid, save = false, true
	case expiredLocked(h, s, now):
		delete(activeTokens, h)
		valid, save = false, true
	default:
		save = refreshSessionLocked(s, now)
	}
	activeTokensMu.Unlock()
	closeSockets(stale...)
	if save {
		saveSessions()
	}
	return valid
}

func revokeToken(tok string) {
	if tok == "" {
		return
	}
	h := hashToken(tok)
	activeTokensMu.Lock()
	_, known := activeTokens[h]
	sockets := dropSessionLocked(h)
	activeTokensMu.Unlock()
	closeSockets(sockets)
	if known {
		saveSessions()
	}
}

func trackSocket(tok string, conn net.Conn) (func(), bool) {
	h := hashToken(tok)
	activeTokensMu.Lock()
	defer activeTokensMu.Unlock()
	if _, live := activeTokens[h]; !live {
		return nil, false
	}
	if tokenSockets[h] == nil {
		tokenSockets[h] = make(map[net.Conn]struct{})
	}
	tokenSockets[h][conn] = struct{}{}
	return func() {
		activeTokensMu.Lock()
		delete(tokenSockets[h], conn)
		if len(tokenSockets[h]) == 0 {
			delete(tokenSockets, h)
		}
		save := false
		if s, live := activeTokens[h]; live {
			save = refreshSessionLocked(s, time.Now())
		}
		activeTokensMu.Unlock()
		if save {
			saveSessions()
		}
	}, true
}

type loginAttempt struct {
	fails       int
	windowStart time.Time
	lockedUntil time.Time
}

var (
	loginAttempts   = make(map[string]*loginAttempt)
	loginAttemptsMu sync.Mutex
	loginLastSweep  time.Time
)

func sweepLoginAttemptsLocked(now time.Time) {
	if now.Sub(loginLastSweep) < loginWindow {
		return
	}
	loginLastSweep = now
	for ip, a := range loginAttempts {
		if now.After(a.lockedUntil) && now.Sub(a.windowStart) > loginWindow {
			delete(loginAttempts, ip)
		}
	}
}

func loginAllowed(ip string) (bool, time.Duration) {
	now := time.Now()
	loginAttemptsMu.Lock()
	defer loginAttemptsMu.Unlock()
	a := loginAttempts[ip]
	if a == nil {
		return true, 0
	}
	if now.Before(a.lockedUntil) {
		return false, a.lockedUntil.Sub(now)
	}
	return true, 0
}

func recordLoginFailure(ip string) {
	now := time.Now()
	loginAttemptsMu.Lock()
	defer loginAttemptsMu.Unlock()
	sweepLoginAttemptsLocked(now)
	a := loginAttempts[ip]
	if a == nil || now.Sub(a.windowStart) > loginWindow {
		a = &loginAttempt{windowStart: now}
		loginAttempts[ip] = a
	}
	a.fails++
	if a.fails >= loginMaxFails {
		a.lockedUntil = now.Add(loginLockout)
		a.fails = 0
		a.windowStart = now
	}
}

func recordLoginSuccess(ip string) {
	loginAttemptsMu.Lock()
	delete(loginAttempts, ip)
	loginAttemptsMu.Unlock()
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func registerAuthEndpoints(mux *http.ServeMux, cfgPtr *atomic.Pointer[config.Config]) {
	mux.HandleFunc("/api/auth/login", handleLogin(cfgPtr))
	mux.HandleFunc("/api/auth/check", handleAuthCheck(cfgPtr))
	mux.HandleFunc("/api/auth/logout", handleLogout)
}

// @Summary Login with credentials
// @Tags Auth
// @Accept json
// @Produce json
// @Param body body object true "Login credentials (username, password) and an optional remember flag (bool) that keeps the session for 30 days instead of 24 hours"
// @Success 200 {object} object
// @Failure 401 {object} object
// @Router /auth/login [post]
func handleLogin(cfgPtr *atomic.Pointer[config.Config]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Remember bool   `json:"remember"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}

		cfg := cfgPtr.Load()
		if !authEnabled(cfg) {
			writeAuthJSON(w, http.StatusOK, map[string]interface{}{"auth_required": false})
			return
		}

		ip := clientIP(r)
		if ok, retry := loginAllowed(ip); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
			writeAuthJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many attempts, try again later"})
			return
		}

		expectedUser := cfg.System.WebServer.Username

		userOK := subtle.ConstantTimeCompare([]byte(req.Username), []byte(expectedUser)) == 1
		passOK := checkPassword(cfg.System.WebServer.Password, req.Password)
		if !userOK || !passOK {
			recordLoginFailure(ip)
			writeAuthJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
			return
		}

		finishLogin(w, ip, cfg, cfgPtr, req.Remember)
	}
}

func finishLogin(w http.ResponseWriter, ip string, checked *config.Config, cfgPtr *atomic.Pointer[config.Config], remember bool) {
	var current *config.Config
	token, err := issueTokenUnder(func() *config.Config {
		current = cfgPtr.Load()
		if !authEnabled(current) || credsFingerprint(current) != credsFingerprint(checked) {
			return nil
		}
		return current
	}, remember)
	switch {
	case err != nil:
		writeAuthJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
	case !authEnabled(current):
		writeAuthJSON(w, http.StatusOK, map[string]interface{}{"auth_required": false})
	case token == "":
		writeAuthJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
	default:
		recordLoginSuccess(ip)
		writeAuthJSON(w, http.StatusOK, map[string]string{"token": token})
	}
}

// @Summary Check authentication status
// @Tags Auth
// @Produce json
// @Success 200 {object} object
// @Security BearerAuth
// @Router /auth/check [get]
func handleAuthCheck(cfgPtr *atomic.Pointer[config.Config]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := cfgPtr.Load()
		language := cfg.System.WebServer.Language
		if !authEnabled(cfg) {
			writeAuthJSON(w, http.StatusOK, map[string]interface{}{"auth_required": false, "language": language})
			return
		}

		token := extractBearerToken(r)
		if token == "" {
			writeAuthJSON(w, http.StatusOK, map[string]interface{}{"auth_required": true, "authenticated": false, "language": language})
			return
		}

		valid := validateTokenUnder(cfgPtr.Load, token)

		writeAuthJSON(w, http.StatusOK, map[string]interface{}{"auth_required": true, "authenticated": valid, "language": language})
	}
}

// @Summary Logout and invalidate token
// @Tags Auth
// @Produce json
// @Success 200 {object} object
// @Security BearerAuth
// @Router /auth/logout [post]
func handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	revokeToken(extractBearerToken(r))

	writeAuthJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type authAtAcceptKey struct{}

type acceptedConnKey struct{}

var (
	loginDropGrace = 2 * time.Minute
	loginDroppedAt atomic.Int64
)

func noteLoginChanged(saved *config.Config) {
	if authEnabled(saved) {
		activeTokensMu.Lock()
		stale := dropStaleLocked(saved)
		activeTokensMu.Unlock()
		go closeSockets(stale...)
		saveSessions()
		return
	}
	loginDroppedAt.Store(time.Now().UnixNano())
	activeTokensMu.Lock()
	for _, s := range activeTokens {
		s.Creds = retiredCreds
	}
	activeTokensMu.Unlock()
	saveSessions()
}

func loginDroppedWithin(window time.Duration) bool {
	at := loginDroppedAt.Load()
	return at != 0 && time.Since(time.Unix(0, at)) < window
}

func authAtAccept(cfgPtr *atomic.Pointer[config.Config]) func(context.Context, net.Conn) context.Context {
	return func(ctx context.Context, conn net.Conn) context.Context {
		required := authEnabled(cfgPtr.Load()) || loginDroppedWithin(loginDropGrace)
		ctx = context.WithValue(ctx, authAtAcceptKey{}, required)
		return context.WithValue(ctx, acceptedConnKey{}, conn)
	}
}

func acceptedUnderAuth(ctx context.Context) bool {
	required, _ := ctx.Value(authAtAcceptKey{}).(bool)
	return required
}

func authMiddleware(cfgPtr *atomic.Pointer[config.Config], next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		loginOn := authEnabled(cfgPtr.Load())
		if !loginOn && !acceptedUnderAuth(r.Context()) {
			next.ServeHTTP(w, r)
			return
		}
		if !loginOn {
			w.Header().Set("Connection", "close")
		}

		// Allow auth endpoints without token
		if strings.HasPrefix(r.URL.Path, "/api/auth/") {
			next.ServeHTTP(w, r)
			return
		}

		// Allow version endpoint without token (used as health check after updates)
		if r.URL.Path == "/api/version" {
			next.ServeHTTP(w, r)
			return
		}

		// Allow non-API requests (SPA static files) without token —
		// the SPA itself will check auth and show the login page
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}

		token := extractBearerToken(r)

		// MCP clients authenticate with the long-lived MCP token instead of a
		// web session token; the MCP gate itself verifies it.
		if r.URL.Path == handler.MCPEndpoint && handler.MCPTokenAccepts(cfgPtr.Load(), token) {
			next.ServeHTTP(w, r)
			return
		}
		if mcp := cfgPtr.Load().System.WebServer.MCP; r.URL.Path == handler.MCPEndpoint && mcp.Enabled && mcp.Token != "" {
			handler.MCPRefuseToken(w, r)
			return
		}
		if token == "" {
			writeAuthJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}

		if !validateTokenUnder(cfgPtr.Load, token) {
			writeAuthJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid token"})
			return
		}

		if conn, ok := r.Context().Value(acceptedConnKey{}).(net.Conn); ok && isWebSocketRequest(r) {
			release, live := trackSocket(token, conn)
			if !live {
				writeAuthJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid token"})
				return
			}
			defer release()
		}

		next.ServeHTTP(w, r)
	})
}

func authEnabled(cfg *config.Config) bool {
	return cfg.System.WebServer.Username != "" && cfg.System.WebServer.Password != ""
}

func isWebSocketRequest(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade") &&
		strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

func extractBearerToken(r *http.Request) string {
	if token, _ := handler.BearerToken(r.Header.Get("Authorization")); token != "" {
		return token
	}
	// Fallback to query parameter only for WebSocket connections
	if isWebSocketRequest(r) || strings.HasPrefix(r.URL.Path, "/api/ws/") {
		if t := r.URL.Query().Get("token"); t != "" {
			return t
		}
	}
	return ""
}

func writeAuthJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}
