package uicheck

import (
	"regexp"
	"strings"
	"testing"
)

func TestASetForCallsOnlyOffersNoQUICFragmentOrder(t *testing.T) {
	src := readUI(t, udpFile)
	uses := regexp.MustCompile(`\{([^{}]*)fragmentOrderField\}`).FindAllStringSubmatch(src, -1)
	if len(uses) != 2 {
		t.Fatalf("the UDP tab and the Packets panel should each show the fragment order once, found %d", len(uses))
	}
	for _, use := range uses {
		if !strings.Contains(use[1], "!onlyCalls &&") {
			t.Errorf("a set that takes only calls never fragments QUIC, but %s shows it the fragment order", use[0])
		}
	}
	if !strings.Contains(src, "(!onlyCalls && config.udp.fragment_order !== DEFAULT_UDP.fragment_order ? 1 : 0)") {
		t.Error("Advanced counts a fragment order it does not show")
	}
}
