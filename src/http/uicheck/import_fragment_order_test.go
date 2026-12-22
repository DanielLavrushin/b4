package uicheck

import (
	"regexp"
	"testing"
)

func TestTheSetEditorImportFillsTheFragmentOrdersBeforeTheDefaults(t *testing.T) {
	src := readUI(t, "components/sets/ImportExport.tsx")
	if !regexp.MustCompile(`mergeWithDefaults\(\s*withImpliedFragmentOrders\(`).MatchString(src) {
		t.Error("Import JSON merges the raw set onto the defaults before filling its fragment orders, so an old set with reverse_order off imports with the QUIC and DNS start first")
	}
}
