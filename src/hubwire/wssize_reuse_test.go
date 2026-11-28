package hubwire

import (
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestWSReuseNeverCrossesHub(t *testing.T) {
	set := sampleSet()
	set.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	plain, _, err := Build(&set, BuildOptions{B4Version: "1.91.0"})
	if err != nil {
		t.Fatal(err)
	}
	set.TCP.WSSizeReuse = config.WSSizeReuseConfig{Enabled: true, MaxAgeSeconds: 45}
	env, _, err := Build(&set, BuildOptions{B4Version: "1.91.0"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := lookupPath(env.Set, "tcp.wssize_reuse"); ok {
		t.Fatal("local policy published")
	}
	if env.Fingerprint != plain.Fingerprint {
		t.Fatal("local policy changed shared fingerprint")
	}
	tcp := env.Set["tcp"].(map[string]interface{})
	tcp["wssize_reuse"] = map[string]interface{}{"enabled": true, "max_age_seconds": 45}
	imported, err := Open(env, OpenOptions{B4Version: "1.91.0"})
	if err != nil {
		t.Fatal(err)
	}
	if imported.Set.TCP.WSSizeReuse.Enabled || imported.Set.TCP.WSSizeReuse.MaxAgeSeconds != config.DefaultWSReuseMaxAgeSeconds {
		t.Fatal("crafted import enabled local reuse")
	}
	if !imported.Set.TCP.WSSize.Enabled {
		t.Fatal("ordinary WSSIZE was removed")
	}
}

func ownReuseSharedSet() config.SetConfig {
	set := config.NewSetConfig()
	set.Id = "gv"
	set.Name = "googlevideo"
	set.Enabled = true
	set.Targets.SNIDomains = []string{"googlevideo.com"}
	set.Fragmentation.Strategy = "combo"
	set.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	set.TCP.IPBlockDetect.Enabled = true
	set.TCP.IPBlockDetect.Action = "collect"
	set.TCP.WSSizeReuse = config.WSSizeReuseConfig{Enabled: true, MaxAgeSeconds: 45}
	return set
}

func sharedWSSize(t *testing.T, set config.SetConfig) (config.WSSizeConfig, string) {
	t.Helper()
	env, _, err := Build(&set, BuildOptions{B4Version: "1.93.0"})
	if err != nil {
		t.Fatal(err)
	}
	imported, err := Open(env, OpenOptions{B4Version: "1.93.0"})
	if err != nil {
		t.Fatal(err)
	}
	return imported.Set.TCP.WSSize, env.Fingerprint
}

func TestASetThatReusesItsOwnAddressesSharesNoSYNWindow(t *testing.T) {
	set := ownReuseSharedSet()
	if !set.ReusesOwnCollected() {
		t.Fatal("setup: the set does not reuse its own collected addresses")
	}
	window, fingerprint := sharedWSSize(t, set)
	if window.Rewrites() {
		t.Fatalf("the shared set rewrites the SYN window (%+v) of every connection it matches by name, which the set itself never does: only its relay warms carry the window", window)
	}

	set.Enabled = false
	if _, off := sharedWSSize(t, set); off != fingerprint {
		t.Fatal("switching the set off changed the shared strategy")
	}

	plain := ownReuseSharedSet()
	plain.TCP.IPBlockDetect.Enabled, plain.TCP.WSSizeReuse.Enabled = false, false
	if window, _ := sharedWSSize(t, plain); !window.Rewrites() {
		t.Fatal("a domain set that rewrites its SYN window no longer shares the window")
	}

	ipReuse := ownReuseSharedSet()
	ipReuse.Targets.SNIDomains, ipReuse.Targets.IPs = nil, []string{"74.125.0.0/16"}
	ipReuse.TCP.IPBlockDetect.Enabled = false
	if window, _ := sharedWSSize(t, ipReuse); !window.Rewrites() {
		t.Fatal("a Reuse set on IP targets no longer shares the window its relay warms use")
	}
}
