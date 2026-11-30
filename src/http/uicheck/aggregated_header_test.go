package uicheck

import (
	"strings"
	"testing"
)

func TestAggregatedHeaderSharesTheScrollBoxWithItsRows(t *testing.T) {
	list := readUI(t, "components/connections/views/GroupList.tsx")
	box := strings.Index(list, "ref={containerRef}")
	header := strings.Index(list, "{columns.map(")
	rows := strings.Index(list, "{visible.map(")
	if box < 0 || header < 0 || rows < 0 {
		t.Fatal("the Aggregated list has no scroll box, no header or no rows")
	}
	if header < box || header > rows {
		t.Error("the Aggregated header is outside the box that scrolls the rows, so the scrollbar narrows the rows only and the headers sit off their columns")
	}
}
