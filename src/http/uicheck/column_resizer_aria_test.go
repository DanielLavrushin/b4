package uicheck

import (
	"strings"
	"testing"
)

func TestColumnEdgeTellsAScreenReaderItsWidth(t *testing.T) {
	resizer := readUI(t, "components/connections/ColumnResizer.tsx")
	for _, want := range []string{
		`role="separator"`,
		"aria-valuemin={MIN_COLUMN_WIDTH}",
		"aria-valuemax={MAX_COLUMN_WIDTH}",
		`setAttribute("aria-valuenow"`,
		"onFocus={announce}",
		"requestAnimationFrame(announce)",
	} {
		if !strings.Contains(resizer, want) {
			t.Errorf("the column edge has no %s, so a screen reader announces no width when it is focused or moved with the arrow keys", want)
		}
	}
	if n := strings.Count(resizer, "requestAnimationFrame(announce)"); n < 3 {
		t.Errorf("the column edge rereads its width after %d of the 3 ways to change it (keys, drag, restore), so its announced width goes stale", n)
	}
}
