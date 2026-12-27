package nfq

import (
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
)

func TestAUDPDNSQueryIsLoggedWithItsFlowAndOutcome(t *testing.T) {
	block := func(action string) func(*config.SetConfig) {
		return func(set *config.SetConfig) {
			set.Routing.Enabled = true
			set.Routing.Mode = config.RoutingModeBlock
			set.Routing.BlockAction = action
		}
	}
	redirect := func(target string) func(*config.SetConfig) {
		return func(set *config.SetConfig) {
			set.DNS.Enabled = true
			set.DNS.TargetDNS = target
		}
	}
	for _, tc := range []struct {
		name string
		set  func(*config.SetConfig)
		busy bool
		want []string
	}{
		{"dropped by a block set", block(config.BlockActionDrop), false, []string{"dns-block"}},
		{"refused by a block set", block(config.BlockActionReject), false, []string{"dns-sinkhole"}},
		{"pinned", func(set *config.SetConfig) { set.DNS.Pins = map[string][]string{"www.example.com": {"203.0.113.7"}} }, false, []string{"dns-pin"}},
		{"no redirect", func(*config.SetConfig) {}, false, []string{"dns-passthrough"}},
		{"unusable redirect", redirect("resolver.local"), false, []string{"dns-bad-target"}},
		{"redirect asked by its own resolver", redirect("192.168.1.100"), false, []string{"dns-from-target"}},
		{"too many lookups running", redirect("192.0.2.53"), true, []string{"dns-forward->192.0.2.53", "dns-overload"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thisHost(t)
			t.Cleanup(stopDNSRouteCleanup)
			set := config.NewSetConfig()
			set.Id, set.Name, set.Enabled = "media", "media", true
			set.Targets.DomainsToMatch = []string{"example.com"}
			tc.set(&set)
			cfg := config.NewConfig()
			cfg.Sets = []*config.SetConfig{&set}
			w := passiveDNSWorker(t, &cfg)
			captureSends(t)
			if tc.busy {
				for range maxDNSResolveInflight {
					select {
					case dnsResolveInflight <- struct{}{}:
						t.Cleanup(func() { <-dnsResolveInflight })
					default:
						t.Fatal("another test left a lookup running")
					}
				}
			}
			lines := connectionLines(t)

			query := lanQuery("192.168.1.100", "1.1.1.1")
			query.srcMac = "AA:BB:CC:DD:EE:01"
			w.processDnsPacket(&verdictCtx{q: newFakeQueue(), id: 1}, query, 40000, 53, dns.BuildQuery("www.example.com", 25, dnsTypeA))

			var got []string
			for _, line := range drainLines(lines) {
				action, _ := strings.CutPrefix(line[strings.Index(line, ",")+1:], "UDP,media,www.example.com,192.168.1.100:40000,,1.1.1.1:53,AA:BB:CC:DD:EE:01,,")
				got = append(got, action)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %q, want the flow with %q", got, tc.want)
			}
		})
	}
}

func TestAUDPDNSQueryB4CannotAnswerIsLoggedWithTheReason(t *testing.T) {
	unattributed := lanQuery("192.168.1.100", "1.1.1.1")
	unattributed.srcUnattributed = true
	for action, query := range map[string]*pktInfo{
		"dns-no-client":     unattributed,
		"dns-ipv6-disabled": lanQuery("fd00::100", "2001:db8::53"),
	} {
		t.Run(action, func(t *testing.T) {
			thisHost(t)
			w := redirectWorker(t, false, redirectSet("192.0.2.53", ""))
			w.srcResolver = &tunSrcResolver{}
			lines := connectionLines(t)
			w.processDnsPacket(&verdictCtx{q: newFakeQueue(), id: 1}, query, 40000, 53, dns.BuildQuery("www.example.com", 25, dnsTypeA))
			if got := drainLines(lines); len(got) != 1 || !strings.HasSuffix(got[0], ","+action) {
				t.Fatalf("got %q, want one %s row", got, action)
			}
		})
	}
}
