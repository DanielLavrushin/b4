package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/nfq"
)

func TestAWatchdogCommitThatCannotBeSavedNeverReachesThePacketWorkers(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocker, nil, config.ConfigFileMode); err != nil {
		t.Fatal(err)
	}
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "yt", "YouTube", true
	set.Targets.SNIDomains = []string{"youtube.com"}
	set.Targets.DomainsToMatch = []string{"youtube.com"}
	running := config.NewConfig()
	running.ConfigPath = filepath.Join(blocker, "b4.json")
	running.Queue.IsDiscovery = true
	running.Sets = []*config.SetConfig{&set}
	pool := nfq.NewPool(&running)
	t.Cleanup(pool.Stop)

	next := running.Clone()
	next.Sets[0].Enabled = false
	if err := saveThenApplyToEngines(next, pool, nil); err == nil {
		t.Fatal("a commit whose config file cannot be written must fail")
	}
	if matched, _ := pool.GetMatcher().MatchSNI("youtube.com"); !matched {
		t.Fatal("the packet workers took a config that was never saved")
	}

	next.ConfigPath = filepath.Join(t.TempDir(), "b4.json")
	if err := saveThenApplyToEngines(next, pool, nil); err != nil {
		t.Fatal(err)
	}
	if matched, _ := pool.GetMatcher().MatchSNI("youtube.com"); matched {
		t.Fatal("the packet workers must take a saved config")
	}
}
