package uicheck

import (
	"strings"
	"testing"
)

func TestTheSetDSCPBlockHearsWhenNoFamilyWritesSetValues(t *testing.T) {
	src := readUI(t, "components/sets/routing/TrafficRouting.tsx")
	el := jsxElement(t, src, "SetDscp", "noIPSet=")
	if !strings.Contains(el, "dscp_ipset_unusable") {
		t.Error("the per-set DSCP block is told only about routing's ipset gap, so a router with no routing set never hears that set values are not written")
	}
}
