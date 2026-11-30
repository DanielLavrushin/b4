package handler

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/nfq"
)

var learnedYouTubeIP = net.ParseIP("203.0.113.7")

func poolWriteAPI(t *testing.T, configPath string) (*API, *http.ServeMux, *nfq.Pool) {
	t.Helper()
	api, mux := watchdogAPI(t, namedSet("yt", "YouTube", true, "youtube.com"))
	api.getCfg().ConfigPath = configPath
	poolCfg := api.getCfg().Clone()
	poolCfg.Queue.IsDiscovery = true
	_, copyListenerBefore := nfq.DNSQueryCopyStats()
	dropBefore := nfq.QUICDropPersistenceState()
	t.Cleanup(func() {
		if _, present := nfq.DNSQueryCopyStats(); present != copyListenerBefore {
			t.Error("the test pool left its DNS query copy listener published")
		}
		if !reflect.DeepEqual(nfq.QUICDropPersistenceState(), dropBefore) {
			t.Error("the test pool left its QUIC drop state published")
		}
	})
	pool := nfq.NewPool(poolCfg)
	t.Cleanup(pool.Stop)
	saved := globalPool
	globalPool = pool
	t.Cleanup(func() { globalPool = saved })
	matched, set := pool.GetMatcher().MatchSNI("youtube.com")
	if !matched {
		t.Fatal("the pool must match the enabled set before the write")
	}
	pool.GetMatcher().LearnIPToDomain(learnedYouTubeIP, "youtube.com", set)
	if matched, _, _ := pool.GetMatcher().MatchLearnedIP(learnedYouTubeIP); !matched {
		t.Fatal("the pool must know the learned address before the write")
	}
	return api, mux, pool
}

func setEnabled(api *API, id string) bool {
	set := api.getCfg().GetSetById(id)
	return set != nil && set.Enabled
}

func TestAFailedConfigSaveLeavesThePacketWorkersOnTheSavedConfig(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocker, nil, config.ConfigFileMode); err != nil {
		t.Fatal(err)
	}
	api, mux, pool := poolWriteAPI(t, filepath.Join(blocker, "b4.json"))

	rec := serve(mux, http.MethodPost, "/api/sets/batch-set-enabled", `{"ids":["yt"],"enabled":false}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("a write that cannot be saved must fail, got %d %s", rec.Code, rec.Body.String())
	}
	if !setEnabled(api, "yt") {
		t.Fatal("the API must keep the saved config after a failed save")
	}
	if matched, set := pool.GetMatcher().MatchSNI("youtube.com"); !matched || set.Id != "yt" {
		t.Fatal("the packet workers took a config that was never saved: the set the API still shows as enabled no longer matches")
	}
	if matched, set, _ := pool.GetMatcher().MatchLearnedIP(learnedYouTubeIP); !matched || set.Id != "yt" {
		t.Fatal("a failed save must not cost the packet workers the addresses they learned for the saved set")
	}
}

func TestASavedConfigWriteReachesThePacketWorkers(t *testing.T) {
	api, mux, pool := poolWriteAPI(t, filepath.Join(t.TempDir(), "b4.json"))

	rec := serve(mux, http.MethodPost, "/api/sets/batch-set-enabled", `{"ids":["yt"],"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body.String())
	}
	if setEnabled(api, "yt") {
		t.Fatal("the API must show the saved change")
	}
	if matched, _ := pool.GetMatcher().MatchSNI("youtube.com"); matched {
		t.Fatal("the packet workers must take a saved change")
	}
}
