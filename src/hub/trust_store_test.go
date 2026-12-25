package hub

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/hubwire"
	"github.com/daniellavrushin/b4/log"
)

func storeWarnings(t *testing.T, dir string) []string {
	t.Helper()
	cfg := config.NewConfig()
	cfg.ConfigPath = filepath.Join(dir, "config.json")
	revoked, err := hubwire.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	svc := New(func() *config.Config { return &cfg }, Options{BuiltinBases: []string{}})

	buf := &bytes.Buffer{}
	previous := log.Level(log.CurLevel.Load())
	log.Init(io.Discard, log.LevelError, true)
	log.StartCapture(buf)
	defer func() {
		log.StopCapture(buf)
		log.Init(os.Stderr, previous, true)
	}()
	svc.adoptManifest(&hubwire.Manifest{KeyID: "signer", Mirrors: []string{"https://mirror.example"}, RevokedKeys: []string{revoked.KeyID()}})

	var warnings []string
	for line := range strings.Lines(buf.String()) {
		if _, text, ok := strings.Cut(line, "[WARN] hub: could not store "); ok {
			warnings = append(warnings, strings.TrimSpace(text))
		}
	}
	return warnings
}

func TestAManifestThatCannotBeStoredIsReportedForEachFile(t *testing.T) {
	t.Run("the directory cannot be created", func(t *testing.T) {
		blocked := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(blocked, nil, 0600); err != nil {
			t.Fatal(err)
		}
		reason := "mkdir " + blocked + ": not a directory"
		got := storeWarnings(t, blocked)
		if want := []string{"mirrors.json: " + reason, "revoked_keys.json: " + reason}; strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("warnings = %q, want %q", got, want)
		}
	})
	t.Run("the files cannot be replaced", func(t *testing.T) {
		dir := t.TempDir()
		for _, name := range []string{"mirrors.json", "revoked_keys.json"} {
			if err := os.MkdirAll(filepath.Join(dir, DirName, name), 0700); err != nil {
				t.Fatal(err)
			}
		}
		got := storeWarnings(t, dir)
		if len(got) != 2 || !strings.HasPrefix(got[0], "mirrors.json: rename ") || !strings.HasPrefix(got[1], "revoked_keys.json: rename ") {
			t.Errorf("warnings = %q, want a failed rename for each file", got)
		}
	})
	t.Run("nothing fails", func(t *testing.T) {
		if got := storeWarnings(t, t.TempDir()); len(got) != 0 {
			t.Errorf("warnings = %q, want none", got)
		}
	})
}
