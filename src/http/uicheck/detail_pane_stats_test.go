package uicheck

import (
	"strings"
	"testing"
)

func TestDetailPaneStatsWrapAsWholeItems(t *testing.T) {
	pane := readUI(t, "components/connections/views/DetailPane.tsx")
	stats := strings.Index(pane, `t("connections.aggregated.packets")`)
	if stats < 0 {
		t.Fatal("the Detail pane shows no packet count")
	}
	open := strings.LastIndex(pane[:stats], "<Stack")
	if open < 0 {
		t.Fatal("the Detail pane's packet count is not in a Stack")
	}
	row := pane[open:stats]
	for _, want := range []string{`flexWrap: "wrap"`, `whiteSpace: "nowrap"`} {
		if !strings.Contains(row, want) {
			t.Errorf("the Detail pane's stats line has no %s, so long values split each label from its value", want)
		}
	}
}
