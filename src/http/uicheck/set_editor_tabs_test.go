package uicheck

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestEveryLinkToASetEditorTabOpensOne(t *testing.T) {
	model := readUI(t, setsUI+"/editorTabs.ts")
	keys := regexp.MustCompile(`(?s)EDITOR_TAB_KEYS = \[(.*?)\]`).FindStringSubmatch(model)
	if keys == nil {
		t.Fatal("editorTabs has no EDITOR_TAB_KEYS")
	}
	var known []string
	for _, m := range quotedRe.FindAllStringSubmatch(keys[1], -1) {
		known = append(known, m[1])
	}
	for _, m := range regexp.MustCompile(`tab === "(\w+)"`).FindAllStringSubmatch(model, -1) {
		known = append(known, m[1])
	}
	links := regexp.MustCompile("/sets/\\$\\{[^`]*\\?tab=(\\w+)|\\bset(?:Path|Link)\\([\\w.]+, \"(\\w+)\"\\)|\\bonEdit\\(\\{ tab: \"(\\w+)\"")
	found := 0
	err := filepath.WalkDir(uiSrc, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".ts") && !strings.HasSuffix(p, ".tsx") {
			return err
		}
		rel, err := filepath.Rel(uiSrc, p)
		if err != nil {
			return err
		}
		for _, m := range links.FindAllStringSubmatch(readUI(t, rel), -1) {
			found++
			if tab := m[1] + m[2] + m[3]; !slices.Contains(known, tab) {
				t.Errorf("%s links to the set editor tab %q, which the editor does not have, so it opens Targets", rel, tab)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 5 {
		t.Errorf("found %d links to set editor tabs, so the scan no longer reads how they are written", found)
	}
}

func TestTheStrategyTabDrawsOneViewAtATime(t *testing.T) {
	editor := readUI(t, setsUI+"/Editor.tsx")
	for part, why := range map[string]string{
		`{protocolView === "drawing" && (`:                                  "a hidden drawing asks for a new preview on every edit in the forms",
		`{protocolView === "settings" && protocol === "tcp" && (`:           "the TCP settings do not follow the two switches",
		`{protocolView === "settings" && protocol === "udp" && (`:           "the UDP settings do not follow the two switches",
		"onSubChange={setTabSub}":                                           "a look at the drawing and back lands on General instead of the open TCP sub-tab",
		"place.view ? SETTINGS_VIEW_ID : `set-tab-${TAB_INDEX[place.tab]}`": "All settings in a panel drops the focus to the page with the panel that held it",
	} {
		if !strings.Contains(editor, part) {
			t.Errorf("the set editor lost %q: %s", part, why)
		}
	}
	if n := strings.Count(editor, "writeChoice(VIEW_STORAGE_KEY"); n != 1 {
		t.Errorf("the set editor saves the view in %d places, not only when the switch is pressed", n)
	}
	goTo := regexp.MustCompile(`(?s)const goTo = .*?\n  \}, \[\]\);`).FindString(editor)
	if goTo == "" || strings.Contains(goTo, "writeChoice") {
		t.Error("a link to one view changes the view every other set opens with")
	}
}

func TestAPacketsPanelClosesWithItsProtocol(t *testing.T) {
	tab := readUI(t, setsUI+"/packets/PacketsTab.tsx")
	if !regexp.MustCompile(`if \(panelProtocol !== protocol\) \{\s*setPanelProtocol\(protocol\);\s*setTarget\(null\);`).MatchString(tab) {
		t.Error("the settings panel of one protocol stays open over the drawing of the other")
	}
}

func TestNoTextSendsTheReaderToATabThatIsGone(t *testing.T) {
	gone := regexp.MustCompile(`\b(?:TCP|UDP|Packets) tabs?\b|\bStrategy tabs\b|вкладк\p{L}+ [«"]?(?:TCP|UDP|Packets|Пакеты)|вкладках стратегии`)
	for _, path := range []string{uiSrc + "/i18n/en.json", uiSrc + "/i18n/ru.json", "../../ai/topics.json"} {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(text), "\n") {
			if m := gone.FindString(line); m != "" {
				t.Errorf("%s:%d mentions %q, which the set editor no longer has", path, i+1, m)
			}
		}
	}
}
