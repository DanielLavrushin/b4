package hubdata

import (
	"os"
	"testing"

	"github.com/daniellavrushin/b4/hubwire"
)

func TestStoredFilesKeepTheirContentAndMode(t *testing.T) {
	layout := Layout{Root: t.TempDir()}
	if err := layout.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	secret, err := layout.LoadOrCreateSecret()
	if err != nil {
		t.Fatal(err)
	}
	id, err := hubwire.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := layout.WriteIdentity(id, false); err != nil {
		t.Fatal(err)
	}
	hash, err := layout.Blobs().Put([]byte("payload"))
	if err != nil {
		t.Fatal(err)
	}
	blobPath, _ := layout.Blobs().Path(hash)
	for _, want := range []struct {
		path    string
		content string
		mode    os.FileMode
	}{
		{layout.SecretPath(), string(secret), 0o600},
		{layout.KeyPath(), hubwire.EncodeSeed(id.Seed()) + "\n", 0o600},
		{blobPath, "payload", 0o644},
	} {
		raw, err := os.ReadFile(want.path)
		if err != nil || string(raw) != want.content {
			t.Errorf("%s holds %q %v, want %q", want.path, raw, err, want.content)
		}
		info, err := os.Stat(want.path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want.mode {
			t.Errorf("%s has mode %o, want %o", want.path, info.Mode().Perm(), want.mode)
		}
	}
	for dir, want := range map[string]int{layout.Root: 5, layout.Blobs().Dir: 1} {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != want {
			t.Errorf("%s holds %v %v, want %d entries and no temporary file", dir, entries, err, want)
		}
	}
}
