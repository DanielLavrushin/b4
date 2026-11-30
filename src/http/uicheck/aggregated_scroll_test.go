package uicheck

import (
	"strings"
	"testing"
)

func TestAggregatedRowsScrollBothWaysInOneBox(t *testing.T) {
	list := readUI(t, "components/connections/views/GroupList.tsx")
	box := strings.Index(list, "ref={containerRef}")
	rows := strings.Index(list, "{visible.map(")
	if box < 0 || rows < 0 {
		t.Fatal("the Aggregated list has no scroll box or no rows")
	}
	before, sx := list[:box], list[box:rows]
	if !strings.Contains(sx, `overflow: "auto"`) || strings.Contains(sx, "overflowX") || strings.Contains(sx, "overflowY") {
		t.Error("the box that scrolls the Aggregated rows does not scroll them both ways, so a wide list puts its vertical scrollbar off screen")
	}
	if strings.Contains(before, `overflowX: "auto"`) {
		t.Error("a box around the Aggregated rows scrolls sideways on its own, so the rows' vertical scrollbar moves with the content")
	}
}
