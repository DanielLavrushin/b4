package uicheck

import (
	"strings"
	"testing"
)

func TestTheSavedLanguageIsAppliedBeforeTheFirstPage(t *testing.T) {
	auth := readUI(t, "context/AuthProvider.tsx")
	applied := strings.Index(auth, "onLanguage(data.language)")
	shown := strings.Index(auth, "setIsLoading(false)")
	if applied < 0 || shown < 0 || applied > shown || !strings.Contains(readUI(t, "index.tsx"), "onLanguage={setLanguage}") {
		t.Error("the auth check does not apply the saved language before the interface shows, so a new browser stays in English until Settings opens")
	}
}

func TestLeavingSettingsWithoutSavingRestoresTheSavedLanguage(t *testing.T) {
	page := readUI(t, "components/settings/Page.tsx")
	_, leave, found := strings.Cut(page, "open={blocker.state === \"blocked\"}")
	if !found {
		t.Fatal("the settings page has no dialog for leaving with unsaved changes")
	}
	leave, _, _ = strings.Cut(leave, "/>")
	if !strings.Contains(leave, "setLanguage(originalConfig") {
		t.Error("leaving Settings without saving keeps the language that was not saved")
	}
}
