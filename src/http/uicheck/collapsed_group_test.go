package uicheck

import (
	"regexp"
	"strings"
	"testing"
)

var collapsedCellRe = regexp.MustCompile(`(?s)export const SetGroupCollapsed = .*?<ButtonBase\b(.*?)\bsx=\{\{`)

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
