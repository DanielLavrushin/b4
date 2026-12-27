package tables

import "testing"

func TestDiscoveryOnNftSpreadsItsProbesOverEveryQueueOfTheRun(t *testing.T) {
	for threads, queues := range map[int]string{1: "541", 4: "541-544"} {
		calls := discoveryRecordRun(t, nil)
		if err := (&discoveryNftBackend{}).apply(0x8001, 0x8002, 541, threads, nil); err != nil {
			t.Fatalf("apply: %v", err)
		}
		want := "nft add rule inet b4_mangle b4_discovery meta mark 0x8001 queue num " + queues + " bypass"
		if discoveryCallIndex(*calls, want) < 0 {
			t.Errorf("%d threads: missing %q", threads, want)
		}
	}
}
