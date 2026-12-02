package uicheck

import (
	"regexp"
	"testing"
)

var (
	groupMenuDeleteRe  = regexp.MustCompile(`(?s)<MenuItem\s+onClick=\{\(\) => run\(onDelete\)\}.*?t\("sets\.groups\.delete"\)`)
	groupHeaderTagRe   = regexp.MustCompile(`(?s)<SetGroupHeader\b.*?/>`)
	groupDeleteAllRe   = regexp.MustCompile(`(?s)onDelete=\{.*?setBatchDelete\(\{\s*ids: block\.all\.map\(\(s\) => s\.id\),\s*group: block\.group,`)
	groupDeleteGuardRe = regexp.MustCompile(`(?s)onDelete=\{\s*block\.all\.some\(\(s\) => isTempId\(s\.id\)\)\s*\?\s*undefined`)
	batchDeleteKeptRe  = regexp.MustCompile(`const shownBatchDelete = useLastTarget\(batchDelete\);`)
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
