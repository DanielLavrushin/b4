package uicheck

import (
	"strings"
	"testing"
)

func TestTheAAAASwitchMarksItselfChanged(t *testing.T) {
	src := readUI(t, "components/sets/routing/DnsRedirect.tsx")
	el := jsxElement(t, src, "B4Switch", `checked={dnsConfig.strip_aaaa`)
	if !strings.Contains(el, `path="dns.strip_aaaa"`) {
		t.Error("the AAAA switch has no path, so it shows no changed-value dot while the set has unsaved changes")
	}
}
