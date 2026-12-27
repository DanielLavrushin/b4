package geodat

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/log"
)

type cachedDatabase struct {
	kind    GeodataType
	name    string
	noun    string
	content []byte
	entries []string
	open    func(path string) *GeodataManager
	load    func(gm *GeodataManager, category string) ([]string, error)
	count   func(gm *GeodataManager, categories []string) (map[string]int, error)
	cache   func(gm *GeodataManager) (map[string][]string, map[string]int)
}

func cachedDatabases() []cachedDatabase {
	return []cachedDatabase{
		{
			kind:    GEOSITE,
			name:    "geosite",
			noun:    "domains",
			content: slices.Concat(rawEntry("A", rawDomain("one.example"), rawDomain("two.example")), rawEntry("B", rawDomain("three.example"))),
			entries: []string{"one.example", "two.example"},
			open:    func(path string) *GeodataManager { return NewGeodataManager(path, "") },
			load:    (*GeodataManager).LoadGeositeCategory,
			count:   (*GeodataManager).GetGeositeCategoryCounts,
			cache: func(gm *GeodataManager) (map[string][]string, map[string]int) {
				return gm.categoryDomains, gm.categoryDomainsCounts
			},
		},
		{
			kind:    GEOIP,
			name:    "geoip",
			noun:    "IPs",
			content: slices.Concat(rawEntry("A", rawCIDR([]byte{192, 0, 2, 0}, 24), rawCIDR([]byte{198, 51, 100, 0}, 24)), rawEntry("B", rawCIDR([]byte{203, 0, 113, 0}, 24))),
			entries: []string{"192.0.2.0/24", "198.51.100.0/24"},
			open:    func(path string) *GeodataManager { return NewGeodataManager("", path) },
			load:    (*GeodataManager).LoadGeoipCategory,
			count:   (*GeodataManager).GetGeoipCategoryCounts,
			cache: func(gm *GeodataManager) (map[string][]string, map[string]int) {
				return gm.categoryIps, gm.categoryIpsCounts
			},
		},
	}
}

func captureLog(t *testing.T, w io.Writer, level log.Level) {
	t.Helper()
	previous := log.Level(log.CurLevel.Load())
	log.Init(io.Discard, level, true)
	log.StartCapture(w)
	t.Cleanup(func() {
		log.StopCapture(w)
		log.Init(os.Stderr, previous, true)
	})
}

func TestACategoryIsReadOnceFromEitherDatabase(t *testing.T) {
	for _, db := range cachedDatabases() {
		t.Run(db.name, func(t *testing.T) {
			var logged bytes.Buffer
			captureLog(t, &logged, log.LevelTrace)
			path := writeBytes(t, db.name+".dat", db.content)
			gm := db.open(path)

			if got, err := db.load(gm, "a"); err != nil || !slices.Equal(got, db.entries) {
				t.Fatalf("load = %q, %v, want %q", got, err, db.entries)
			}
			if got, err := db.count(gm, []string{"b", "absent"}); err != nil || !maps.Equal(got, map[string]int{"b": 1, "absent": 0}) {
				t.Fatalf("counts = %v, %v", got, err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}

			if got, err := db.load(gm, "a"); err != nil || !slices.Equal(got, db.entries) {
				t.Errorf("cached load = %q, %v, want %q", got, err, db.entries)
			}
			if got, err := db.count(gm, []string{"a", "b", "absent"}); err != nil || !maps.Equal(got, map[string]int{"a": 2, "b": 1, "absent": 0}) {
				t.Errorf("cached counts = %v, %v", got, err)
			}
			if got, err := db.count(gm, nil); err != nil || got == nil || len(got) != 0 {
				t.Errorf("counts of no category = %#v, %v, want an empty map", got, err)
			}
			for _, want := range []string{
				"[TRACE] Loaded and cached 2 " + db.noun + " for category: a\n",
				"[TRACE] Using cached " + db.noun + " for category: a (2 " + db.noun + ")\n",
			} {
				if strings.Count(logged.String(), want) != 1 {
					t.Errorf("the log misses %q:\n%s", want, logged.String())
				}
			}
		})
	}
}

func TestADamagedCategoryIsNotReadAgainUntilTheFileChanges(t *testing.T) {
	for _, db := range cachedDatabases() {
		t.Run(db.name, func(t *testing.T) {
			var logged bytes.Buffer
			captureLog(t, &logged, log.LevelDebug)
			path := writeBytes(t, db.name+".dat", db.content[:len(db.content)-1])
			gm := db.open(path)

			if got, err := db.count(gm, []string{"b"}); err != nil || !maps.Equal(got, map[string]int{"b": 0}) {
				t.Errorf("counts of a damaged category = %v, %v, want 0", got, err)
			}
			if want := "[DEBUG] Failed to count " + db.name + " categories [b]: "; strings.Count(logged.String(), want) != 1 {
				t.Errorf("the log misses %q:\n%s", want, logged.String())
			}

			_, first := db.load(gm, "b")
			_, second := db.load(gm, "b")
			if !errors.As(first, new(*DamageError)) || first != second {
				t.Errorf("load = %v, then %v, want the same damage error", first, second)
			}

			if err := os.WriteFile(path, db.content, 0o644); err != nil {
				t.Fatal(err)
			}
			if got, err := db.load(gm, "b"); err != nil || len(got) != 1 {
				t.Errorf("load after the repair = %q, %v, want one entry", got, err)
			}
		})
	}
}

func TestAMissingPathIsAnErrorForALoadAndZeroForACount(t *testing.T) {
	for _, db := range cachedDatabases() {
		t.Run(db.name, func(t *testing.T) {
			captureLog(t, io.Discard, log.LevelError)
			gm := db.open("")
			if got, err := db.load(gm, "a"); got != nil || err == nil || err.Error() != db.name+" path not configured" {
				t.Errorf("load = %q, %v", got, err)
			}
			if got, err := db.count(gm, []string{"a"}); err != nil || !maps.Equal(got, map[string]int{"a": 0}) {
				t.Errorf("counts = %v, %v, want 0", got, err)
			}
		})
	}
}

type cacheClearingLog struct {
	gm    *GeodataManager
	lines int
}

func (c *cacheClearingLog) Write(p []byte) (int, error) {
	c.lines++
	c.gm.ClearCache()
	return len(p), nil
}

func TestACategoryReadWhileTheCacheIsClearedIsKeptInTheNewCache(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.dat")
	for _, db := range cachedDatabases() {
		for name, read := range map[string]func(gm *GeodataManager) error{
			"load": func(gm *GeodataManager) error {
				_, err := db.load(gm, "a")
				return err
			},
			"count": func(gm *GeodataManager) error {
				_, err := db.count(gm, []string{"a"})
				return err
			},
			"preload": func(gm *GeodataManager) error {
				_, err := gm.PreloadCategories(db.kind, []string{"a"})
				return err
			},
		} {
			t.Run(db.name+" "+name, func(t *testing.T) {
				gm := db.open(missing)
				clearing := &cacheClearingLog{gm: gm}
				captureLog(t, clearing, log.LevelError)

				if err := read(gm); err != nil {
					t.Fatal(err)
				}

				if clearing.lines != 1 {
					t.Fatalf("the read of a missing file logged %d lines, want 1", clearing.lines)
				}
				lists, counts := db.cache(gm)
				if _, ok := counts["a"]; !ok {
					t.Error("the count went to the cache that was thrown away")
				}
				if _, ok := lists["a"]; ok != (name != "count") {
					t.Errorf("the category list is cached: %t", ok)
				}
			})
		}
	}
}
