package uicheck

import (
	"regexp"
	"strings"
	"testing"
)

var (
	collapsedCellRe    = regexp.MustCompile(`(?s)export const SetGroupCollapsed = .*?<ButtonBase\b(.*?)\bsx=\{\{`)
	hiddenScrollRe     = regexp.MustCompile(`cardRefs\.current\.get\(standIn\.get\(setId\) \?\? setId\)`)
	hiddenTargetRe     = regexp.MustCompile(`const lit =\s*folded && block\.sets\.some\(\(s\) => s\.id === highlightedSetId\);`)
	collapsedHeaderRe  = regexp.MustCompile(`(?s)<SetGroupHeader\b.*?/>`)
	collapsedElementRe = regexp.MustCompile(`(?s)<SetGroupCollapsed\b.*?/>`)
)

func TestAnEscalationHoverReachesASetInsideACollapsedGroup(t *testing.T) {
	manager := readUI(t, "components/sets/Manager.tsx")
	if !hiddenScrollRe.MatchString(manager) {
		t.Error("hovering an escalation link scrolls nowhere when its set is hidden in a collapsed group")
	}
	if !hiddenTargetRe.MatchString(manager) {
		t.Error("a collapsed group does not know that the hovered escalation link points at one of its sets")
	}
	for what, re := range map[string]*regexp.Regexp{"band": collapsedHeaderRe, "cell": collapsedElementRe} {
		if !strings.Contains(re.FindString(manager), "highlighted={lit}") {
			t.Errorf("the collapsed group's %s is not outlined for a hovered escalation link", what)
		}
	}
	groups := readUI(t, "components/sets/SetGroups.tsx")
	if n := strings.Count(groups, "boxShadow: highlighted"); n != 2 {
		t.Errorf("the collapsed cell and the band must each draw the outline, found %d", n)
	}
}

func TestACollapsedGroupCellIsReadByItsSetsAndLeavesTheTabOrderToTheArrow(t *testing.T) {
	src := readUI(t, "components/sets/SetGroups.tsx")
	cell := collapsedCellRe.FindStringSubmatch(src)
	if cell == nil {
		t.Fatal("the collapsed group cell is not a button")
	}
	if strings.Contains(cell[1], "aria-label") {
		t.Error("the collapsed cell has a label of its own, which hides the set names it lists from a screen reader")
	}
	if !strings.Contains(cell[1], "tabIndex={-1}") {
		t.Error("the collapsed cell is a tab stop: it is unmounted on expand and drops keyboard focus, while the header arrow does the same and keeps it")
	}
	if !strings.Contains(cell[1], "aria-expanded={false}") {
		t.Error("the collapsed cell does not say it is collapsed")
	}
}
