package uicheck

import (
	"strings"
	"testing"
)

func TestTheGeoActiveChipIsTheOKBadge(t *testing.T) {
	src := readUI(t, "components/settings/Geo.tsx")
	el := jsxElement(t, src, "B4StatusBadge", `settings.Geo.active`)
	if !strings.Contains(el, `status="ok"`) {
		t.Error("the Active chip of a geodata file is not the OK status badge, so it drifts from every other OK marker")
	}
}

func TestTheRestartTilesStayNeutral(t *testing.T) {
	src := readUI(t, "components/settings/RestartDialog.tsx")
	for _, icon := range []string{"<CheckIcon sx={{ fontSize: 64", "<ErrorIcon sx={{ fontSize: 64"} {
		at := strings.Index(src, icon)
		if at < 0 {
			t.Fatalf("RestartDialog has no %s", icon)
		}
		tile := src[strings.LastIndex(src[:at], "bgcolor:"):at]
		if strings.Contains(tile, "colors.state") {
			t.Errorf("the tile behind %s is tinted with a status colour, which belongs on the icon only", icon)
		}
		if !strings.Contains(src[at:at+120], "colors.state") {
			t.Errorf("%s lost its status colour", icon)
		}
	}
}
