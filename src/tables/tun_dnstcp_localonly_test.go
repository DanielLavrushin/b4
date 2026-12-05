package tables

import (
	"slices"
	"testing"
)

func TestTUNLocalOnlyScopeRedirectsOnlyThisDevicesOwnDNSOverTCP(t *testing.T) {
	t.Cleanup(func() { SetTUNLocalOnly(false) })
	jump := goldenIptCanon(dnsTCPJumpSpec())

	t.Run(backendIPTables, func(t *testing.T) {
		h, cfg := tunDNSTCPRig(t, backendIPTables)
		SetTUNLocalOnly(true)
		if err := RefreshTUNFirewall(cfg); err != nil {
			t.Fatalf("refresh: %v", err)
		}
		if rules := goldenIptRules(h, backendIPTables, "nat", "OUTPUT"); len(rules) == 0 || rules[0] != jump {
			t.Errorf("nat OUTPUT = %q, want the jump to %s at the top for this device's own queries", rules, dnsTCPChainName)
		}
		if rules := goldenIptRules(h, backendIPTables, "nat", "PREROUTING"); len(rules) != 0 {
			t.Errorf("nat PREROUTING = %q, want no jump while TUN captures only this device's own connections, as with their UDP DNS", rules)
		}
		if got, want := goldenIptRules(h, backendIPTables, "nat", dnsTCPChainName), tunDNSTCPWantChain(cfg, 5453); !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", dnsTCPChainName, got, want)
		}

		m := tunDNSTCPMonitor(cfg, backendIPTables)
		h.take()
		before, _ := RulesRestores()
		m.tick(false)
		if lines := iptMutations(h.take()); len(lines) != 0 {
			t.Fatalf("the monitor changed a redirect that is complete for the local-only scope: %q", lines)
		}

		SetTUNLocalOnly(false)
		m.tick(false)
		if rules := goldenIptRules(h, backendIPTables, "nat", "PREROUTING"); !slices.Equal(rules, []string{jump}) {
			t.Errorf("after the scope widened nat PREROUTING = %q, want the jump", rules)
		}
		SetTUNLocalOnly(true)
		m.tick(false)
		if rules := goldenIptRules(h, backendIPTables, "nat", "PREROUTING"); len(rules) != 0 {
			t.Errorf("after the scope narrowed nat PREROUTING = %q, want no jump", rules)
		}
		if after, _ := RulesRestores(); after != before {
			t.Errorf("a scope change counted %d restores of removed rules", after-before)
		}
	})

	t.Run(backendNFTables, func(t *testing.T) {
		_, cfg := tunDNSTCPRig(t, backendNFTables)
		nft := newTUNNftStub(t)
		SetTUNLocalOnly(true)
		if err := RefreshTUNFirewall(cfg); err != nil {
			t.Fatalf("refresh: %v", err)
		}
		ret := "meta mark & 0x8000 == 0x8000 return"
		if got := nft.chain("ip", nftDNSTCPTableName, nftDNSTCPPreChain); !slices.Equal(got, []string{ret}) {
			t.Errorf("%s = %q, want no redirect for other hosts while TUN captures only this device's own connections", nftDNSTCPPreChain, got)
		}
		if got := nft.chain("ip", nftDNSTCPTableName, nftDNSTCPOutChain); !slices.Equal(got, []string{ret, "tcp dport 53 redirect to :5453"}) {
			t.Errorf("%s = %q, want the redirect for this device's own queries", nftDNSTCPOutChain, got)
		}

		m := tunDNSTCPMonitor(cfg, backendNFTables)
		nft.take()
		before, _ := RulesRestores()
		m.tick(false)
		if lines := nftMutations(nft.take()); len(lines) != 0 {
			t.Fatalf("the monitor changed a redirect that is complete for the local-only scope: %q", lines)
		}
		if after, _ := RulesRestores(); after != before {
			t.Errorf("the monitor counted %d restores", after-before)
		}
	})
}
