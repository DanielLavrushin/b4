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
