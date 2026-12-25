package tables

import (
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestABlockSetInstallsItsIPv4RulesFirstAndMatchesEachFamilyByItsOwnSet(t *testing.T) {
	st := routeState{
		setID: "blk", mode: config.RoutingModeBlock, blockAction: config.BlockActionDrop,
		setV4: "b4r_blk_v4", setV6: "b4r_blk_v6", chainPre: "b4r_blk_pre",
	}
	for _, tc := range []struct {
		be   routeBackend
		want []string
	}{
		{&routeNftBackend{}, []string{
			"nft add rule inet b4_route b4r_blk_pre ip daddr @b4r_blk_v4 drop",
			"nft add rule inet b4_route b4r_blk_pre ip daddr @b4r_blk_v4_d drop",
			"nft add rule inet b4_route b4r_blk_pre ip6 daddr @b4r_blk_v6 drop",
			"nft add rule inet b4_route b4r_blk_pre ip6 daddr @b4r_blk_v6_d drop",
		}},
		{&routeIptBackend{}, []string{
			"iptables -w -t filter -A b4r_blk_pre -m set --match-set b4r_blk_v4 dst -j DROP",
			"ip6tables -w -t filter -A b4r_blk_pre -m set --match-set b4r_blk_v6 dst -j DROP",
		}},
	} {
		t.Run(tc.be.name(), func(t *testing.T) {
			stubBinaries(t, backendIPTables, backendIP6Tables)
			calls := discoveryRecordRun(t, nil)
			set := orderTestSet("blk", config.RoutingModeBlock, nil)
			cfg := familyTestConfig(true, true)
			cfg.Sets = []*config.SetConfig{set}
			if err := routeEnsureBlockRule(tc.be, cfg, set, st, nil); err != nil {
				t.Fatal(err)
			}
			got := slices.DeleteFunc(*calls, func(c string) bool {
				return !strings.HasSuffix(c, " drop") && !strings.HasSuffix(c, " DROP")
			})
			if !slices.Equal(got, tc.want) {
				t.Errorf("drop rules:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}
