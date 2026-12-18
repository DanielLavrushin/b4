package http

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/http/handler"
	"github.com/daniellavrushin/b4/log"
)

const (
	sessionsFileName  = handler.WebSessionsFileName
	sessionWriteSlack = time.Hour
	retiredCreds      = "retired"
)

type webSession struct {
	Expires time.Time     `json:"expires"`
	TTL     time.Duration `json:"ttl"`
	Creds   string        `json:"creds"`
	written time.Time
}

var (
	sessionsPath    string
	sessionsWriteMu sync.Mutex
)

func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

func credsFingerprint(cfg *config.Config) string {
	ws := cfg.System.WebServer
	sum := sha256.Sum256([]byte(ws.Username + "\x00" + ws.Password))
	return hex.EncodeToString(sum[:])
}

func credsMismatch(s *webSession, cfg *config.Config) bool {
	return authEnabled(cfg) && s.Creds != credsFingerprint(cfg)
}

func dropStaleLocked(cfg *config.Config) []map[net.Conn]struct{} {
	var stale []map[net.Conn]struct{}
	for h, s := range activeTokens {
		if credsMismatch(s, cfg) {
			stale = append(stale, dropSessionLocked(h))
		}
	}
	return stale
}

func expiredLocked(h string, s *webSession, now time.Time) bool {
	return now.After(s.Expires) && len(tokenSockets[h]) == 0
}

func dropSessionLocked(h string) map[net.Conn]struct{} {
	delete(activeTokens, h)
	sockets := tokenSockets[h]
	delete(tokenSockets, h)
	return sockets
}

func closeSockets(sockets ...map[net.Conn]struct{}) {
	for _, set := range sockets {
		for conn := range set {
			conn.Close()
		}
	}
}

func refreshSessionLocked(s *webSession, now time.Time) bool {
	s.Expires = now.Add(s.TTL)
	return s.Expires.Sub(s.written) > sessionWriteSlack
}

func loadSessions(configPath string) {
	path := ""
	if configPath != "" {
		path = filepath.Join(filepath.Dir(configPath), sessionsFileName)
	}
	loaded := readSessions(path)
	activeTokensMu.Lock()
	activeTokens = loaded
	sessionsPath = path
	activeTokensMu.Unlock()
}

func keepSessionsOf(cfg *config.Config) {
	activeTokensMu.Lock()
	pruned := false
	for h, s := range activeTokens {
		if !authEnabled(cfg) || s.Creds != credsFingerprint(cfg) {
			delete(activeTokens, h)
			pruned = true
		}
	}
	activeTokensMu.Unlock()
	if pruned {
		saveSessions()
	}
}

func checkpointSessions() {
	now := time.Now()
	held := false
	activeTokensMu.Lock()
	for h, s := range activeTokens {
		if len(tokenSockets[h]) > 0 {
			refreshSessionLocked(s, now)
			held = true
		}
	}
	activeTokensMu.Unlock()
	if held {
		saveSessions()
	}
}

func readSessions(path string) map[string]*webSession {
	sessions := make(map[string]*webSession)
	if path == "" {
		return sessions
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		if err != nil && !os.IsNotExist(err) {
			log.Errorf("web sessions: failed to read %s: %v", path, err)
		}
		return sessions
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(raw, &stored); err != nil {
		log.Errorf("web sessions: %s is corrupt, starting without saved sessions: %v", path, err)
		return sessions
	}
	now := time.Now()
	for h, entry := range stored {
		var s webSession
		if json.Unmarshal(entry, &s) != nil || !validStoredSession(h, &s, now) {
			continue
		}
		s.written = s.Expires
		sessions[h] = &s
	}
	return sessions
}

func validStoredSession(h string, s *webSession, now time.Time) bool {
	if _, err := hex.DecodeString(h); err != nil || len(h) != sha256.Size*2 {
		return false
	}
	return (s.TTL == tokenTTL || s.TTL == rememberTokenTTL) && s.Creds != "" && s.Expires.After(now)
}

func saveSessions() {
	sessionsWriteMu.Lock()
	defer sessionsWriteMu.Unlock()
	now := time.Now()
	activeTokensMu.Lock()
	path := sessionsPath
	snapshot := make(map[string]webSession, len(activeTokens))
	for h, s := range activeTokens {
		if expiredLocked(h, s, now) {
			delete(activeTokens, h)
			continue
		}
		s.written = s.Expires
		snapshot[h] = *s
	}
	activeTokensMu.Unlock()
	if path == "" {
		return
	}
	if err := writeSessions(path, snapshot); err != nil {
		log.Errorf("web sessions: failed to save %s, clearing it: %v", path, err)
		if err := os.Truncate(path, 0); err != nil && !os.IsNotExist(err) {
			log.Errorf("web sessions: failed to clear %s: %v", path, err)
		}
	}
}

func writeSessions(path string, snapshot map[string]webSession) error {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(path), "."+sessionsFileName+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(raw); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
