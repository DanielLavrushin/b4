package mtproto

import (
	"fmt"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestCloudflarePlansKeepTheMediaSignOutOfTheHostName(t *testing.T) {
	wsResetState()
	t.Cleanup(wsResetState)
	const custom = "relay.example.org"

	for dc, host := range map[int]string{1: "kws1.", -1: "kws1.", 2: "kws2.", -4: "kws4.", 203: "kws203.", -203: "kws203."} {
		client, err := planTransports(&config.MTProtoConfig{UpstreamMode: "ws", WSCustomDomain: custom, CFProxyEnabled: true},
			config.QueueConfig{IPv4Enabled: true}, dc, dialTarget{})
		if err != nil {
			t.Fatalf("DC %d: %v", dc, err)
		}
		pool := wsPlansForDC(dc, &MTProtoUpstream{WSCustomDomain: custom, CFProxyEnabled: true})

		for from, plans := range map[string][]transportPlan{"client": client, "pool": pool} {
			t.Run(fmt.Sprintf("%s DC %d", from, dc), func(t *testing.T) {
				shared := withoutNative(plans)
				if len(shared) == 0 || shared[0].cfBase != custom {
					t.Fatalf("the user's own domain is not the first shared route: %+v", shared)
				}
				for _, p := range shared {
					want := transportPlan{kind: transportWS, dc: dc, sni: host + p.cfBase, cfBase: p.cfBase}
					if p != want {
						t.Errorf("plan = %+v, want %+v", p, want)
					}
				}
			})
		}
	}
}
