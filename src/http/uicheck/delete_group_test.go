package uicheck

import (
	"regexp"
	"testing"
)

var (
	groupMenuDeleteRe  = regexp.MustCompile(`(?s)<MenuItem\s+onClick=\{\(\) => run\(onDelete\)\}.*?t\("sets\.groups\.delete"\)`)
	groupHeaderTagRe   = regexp.MustCompile(`(?s)<SetGroupHeader\b.*?/>`)
	groupDeleteAllRe   = regexp.MustCompile(`(?s)onDelete=\{.*?setBatchDelete\(\{\s*sets: block\.all,\s*group: block\.group\s*\}\)`)
	groupDeleteGuardRe = regexp.MustCompile(`(?s)onDelete=\{\s*block\.all\.some\(\(s\) => isTempId\(s\.id\)\)\s*\?\s*undefined`)
	batchDeleteKeptRe  = regexp.MustCompile(`const shownBatchDelete = useLastTarget\(batchDelete\);`)
	collapsedPruneRe   = regexp.MustCompile(`(?s)useEffect\(\(\) => \{.*?settledCollapsed\(`)
	emptyListSkipRe    = regexp.MustCompile(`serverData\.length === 0\)\s*return`)
	batchDeleteListRe  = regexp.MustCompile(`(?s)<B4Dialog\s+open=\{batchDelete !== null\}.*?</B4Dialog>`)
	keptListRe         = regexp.MustCompile(`\{shownBatchDelete\?\.sets\.map\(`)
)

func TestTheGroupMenuDeletesTheGroupWithAllItsSets(t *testing.T) {
	groups := readUI(t, "components/sets/SetGroups.tsx")
	if !groupMenuDeleteRe.MatchString(groups) {
		t.Error("the group menu has no Delete group item")
	}

	manager := readUI(t, "components/sets/Manager.tsx")
	header := groupHeaderTagRe.FindString(manager)
	if !groupDeleteAllRe.MatchString(header) {
		t.Error("Delete group does not take every set of the group (block.all): a filtered or collapsed member would survive and keep the group alive")
	}
	if !groupDeleteGuardRe.MatchString(header) {
		t.Error("Delete group is offered while a set of the group is still being created, which would come back in the group")
	}
	if !batchDeleteKeptRe.MatchString(manager) {
		t.Error("the batch delete dialog does not keep its last target, so its title reads (0) while it fades out")
	}

	requireKeysInBothLocales(t, []string{
		"sets.groups.delete",
		"sets.groups.deleteTitle",
		"sets.groups.deleteConfirm",
	})
}

func TestDeletingTheLastSetsForgetsTheirCollapsedGroup(t *testing.T) {
	manager := readUI(t, "components/sets/Manager.tsx")
	effect := collapsedPruneRe.FindString(manager)
	if effect == "" {
		t.Fatal("no effect prunes the collapsed group names against the sets from the server")
	}
	if emptyListSkipRe.MatchString(effect) {
		t.Error("the collapsed group names are not pruned when no sets are left, so a deleted group's name stays collapsed in the browser")
	}
}

func TestTheBatchDeleteDialogKeepsItsListWhileItFadesOut(t *testing.T) {
	manager := readUI(t, "components/sets/Manager.tsx")
	dialog := batchDeleteListRe.FindString(manager)
	if dialog == "" {
		t.Fatal("no batch delete dialog opens on batchDelete")
	}
	if !keptListRe.MatchString(dialog) {
		t.Error("the batch delete dialog lists the sets from the live list, which drops them the moment the delete is confirmed, so the list empties while the dialog fades out")
	}
}
