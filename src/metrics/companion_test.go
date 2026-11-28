package metrics

import (
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

func TestACompanionsTrafficCountsForItsProducer(t *testing.T) {
	r := newRig(t, rigStart, 0)
	withSetsProvider(t, []SetMeta{{ID: "video", Name: "Video"}}, 0)
	companion := config.CompanionSetID("video")
	dst := netip.MustParseAddr("203.0.113.9")
	r.m.ObserveFlowTo(flowKey(3), dst, companion, "rr1.googlevideo.com", Device{})
	r.m.CountConnection(companion, Device{})
	r.m.RecordDomain("rr2.googlevideo.com", companion, Device{})
	r.m.RecordAddress(dst, companion)
	r.stepEach(addrSettleTicks*time.Second, time.Second)
	fr := r.m.Hello()
	if got := setActivity(t, fr, "video").Conns60m; got != 2 {
		t.Fatalf("the producer's row counts %d connections, want the companion's 2", got)
	}
	for _, list := range []*TopList{fr.TopDomains, fr.TopAddresses} {
		if list == nil || len(list.Items) == 0 {
			t.Fatal("setup: no top entries")
		}
		for _, item := range list.Items {
			if !slices.Equal(item.Sets, []string{"video"}) {
				t.Fatalf("%s names sets %v, want the producer only", item.Key, item.Sets)
			}
		}
	}
}
