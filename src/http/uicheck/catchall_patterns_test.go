package uicheck

import (
	"regexp"
	"testing"

	"github.com/daniellavrushin/b4/sni"
)

func TestEveryPatternTheSwitchShowsAsAnyDomainComesLastInTheMatcher(t *testing.T) {
	src := readUI(t, "components/sets/targets/catchall.ts")
	list := regexp.MustCompile(`(?s)UNIVERSAL_PATTERNS = new Set\(\[(.*?)\]\)`).FindStringSubmatch(src)
	if list == nil {
		t.Fatal("catchall.ts has no UNIVERSAL_PATTERNS")
	}
	patterns := regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(list[1], -1)
	if len(patterns) == 0 {
		t.Fatal("UNIVERSAL_PATTERNS is empty")
	}
	for _, p := range patterns {
		if !sni.IsCatchAllPattern(p[1]) {
			t.Errorf("the editor shows %q as Match any domain, but the matcher ranks it by list order", p[1])
		}
	}
}
