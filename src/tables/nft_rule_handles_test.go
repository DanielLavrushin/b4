package tables

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/tproxy"
)

func TestNftRulesAreDeletedByHandleInTheOrderOfTheListing(t *testing.T) {
	const list = "nft -a list chain inet b4_route prerouting"
	calls := discoveryRecordRun(t, map[string]string{list: `table inet b4_route { # handle 1
	chain prerouting { # handle 2
		jump b4r_one_pre # handle 9
		jump b4r_two_pre # handle 4
		meta mark 0x00000042 jump b4r_one_pre # handle 7
		jump b4r_one_pre
` + "\t\tjump b4r_one_pre # handle \n" + `	}
}
`})

	if got := nftJumpHandles("b4_route", "prerouting", "b4r_one_pre"); !slices.Equal(got, []string{"9", "7"}) {
		t.Errorf("handles of the jumps to b4r_one_pre: %v", got)
	}
	*calls = nil
	deleteNftJumpRules("b4_route", "prerouting", "b4r_one_pre")
	want := []string{
		list,
		"nft delete rule inet b4_route prerouting handle 9",
		"nft delete rule inet b4_route prerouting handle 7",
	}
	if !slices.Equal(*calls, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(*calls, "\n"), strings.Join(want, "\n"))
	}
}

func TestTheNftInputExemptionGoesByItsMarkAndTheSweepTakesOnlyProxyMarks(t *testing.T) {
	if tproxy.InMarkRange(0x200) || !tproxy.InMarkRange(tproxy.MarkBase) || !tproxy.InMarkRange(tproxy.MarkBase+1) {
		t.Fatal("the marks of this test no longer sit where it needs them")
	}
	list := func(table string) string { return "nft -a list chain inet " + table + " input" }
	rule := func(mark uint32, verdict string, handle int) string {
		return fmt.Sprintf("\t\tmeta mark & 0x%08x == 0x%08x %s # handle %d\n", mark, mark, verdict, handle)
	}
	listing := rule(0x200, "accept", 3) + rule(tproxy.MarkBase, "accept", 4) + rule(tproxy.MarkBase+1, "return", 5) + rule(tproxy.MarkBase+1, "accept", 6)
	calls := discoveryRecordRun(t, map[string]string{list("filter"): listing, list("fw4"): listing})

	for _, tc := range []struct {
		name    string
		run     func()
		handles []string
	}{
		{"by mark", func() { removeProxyInputAcceptNft(tproxy.MarkBase + 1) }, []string{"6"}},
		{"sweep", sweepProxyInputAcceptsNft, []string{"4", "6"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			*calls = nil
			tc.run()
			var want []string
			for _, table := range []string{"filter", "fw4"} {
				want = append(want, list(table))
				for _, h := range tc.handles {
					want = append(want, "nft delete rule inet "+table+" input handle "+h)
				}
			}
			if !slices.Equal(*calls, want) {
				t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(*calls, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}
