package uicheck

import (
	"encoding/json"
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
		`{protocolView === "drawing" && (`:                                                              "a hidden drawing asks for a new preview on every edit in the forms",
		`{protocolView === "settings" && protocol === "tcp" && (`:                                       "the TCP settings do not follow the two switches",
		`{protocolView === "settings" && protocol === "udp" && (`:                                       "the UDP settings do not follow the two switches",
		"setTabSub((open) => sub ?? open)":                                                              "All settings in a UDP panel sends the TCP settings back to General",
		"setTabSub(undefined);\n    if (place) goTo(place);\n  }, [requestedTab, requestedSub, goTo]);": "a link to a sub-tab of the open set loses to an earlier click",
		"onSubChange={setTabSub}":                                                                       "a look at the drawing and back lands on General instead of the open TCP sub-tab",
		"place.view ? SETTINGS_VIEW_ID : `set-tab-${TAB_INDEX[place.tab]}`":                             "All settings in a panel drops the focus to the page with the panel that held it",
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

func TestRussianPacketNotesQuoteControlsByTheirLabel(t *testing.T) {
	labels := map[string]bool{}
	var collect func(v any)
	collect = func(v any) {
		switch v := v.(type) {
		case string:
			labels[v] = true
		case map[string]any:
			for _, child := range v {
				collect(child)
			}
		}
	}
	doc := loadLocale(t, "ru.json")
	collect(doc)
	notes, _ := doc["sets"].(map[string]any)["packets"].(map[string]any)["note"].(map[string]any)
	quoted := 0
	for key, text := range notes {
		for _, m := range regexp.MustCompile(`«([^»]+)»`).FindAllStringSubmatch(text.(string), -1) {
			quoted++
			if !labels[m[1]] {
				t.Errorf("the note %s mentions «%s», and no control has that label", key, m[1])
			}
		}
	}
	if quoted < 10 {
		t.Errorf("found %d quoted controls in the notes, so the scan no longer reads them", quoted)
	}
}

func TestTextsOutsideTheStrategyTabSayWhereItsSettingsAre(t *testing.T) {
	points := regexp.MustCompile(`in the (?:set's )?(?:TCP|UDP) settings|в настройках (?:TCP|UDP)`)
	tab := map[string]string{"en.json": "Strategy tab", "ru.json": "вкладке «Стратегия»"}
	inside := regexp.MustCompile(`^sets\.(?:tcp|udp|faking|packets)\.`)
	for _, locale := range locales {
		var walk func(key string, v any)
		walk = func(key string, v any) {
			switch v := v.(type) {
			case string:
				if points.MatchString(v) && !strings.Contains(v, tab[locale]) && !inside.MatchString(key) {
					t.Errorf("%s %s points at settings without the tab they are on: %s", locale, key, v)
				}
			case map[string]any:
				for name, child := range v {
					walk(strings.TrimPrefix(key+"."+name, "."), child)
				}
			}
		}
		walk("", loadLocale(t, locale))
	}
}

func TestHintsLeadToTheViewThatHasTheSetting(t *testing.T) {
	paths := map[string]map[string]string{
		"en.json": {"tcp": "Strategy > TCP > General", "udp": "Strategy > UDP"},
		"ru.json": {"tcp": "«Стратегия > TCP > Основные»", "udp": "«Стратегия > UDP»"},
	}
	hints := map[string]string{
		"sets.escalation.escalateNeedsRstProtection":  "tcp",
		"sets.importExport.warnings.udp_l7_tcp_ports": "tcp",
		"sets.editor.telegramSetPortFilter":           "tcp",
		"errors.udp_l7_tcp_ports":                     "tcp",
		"sets.routing.noDestinationPortHint":          "udp",
		"errors.udp_l7_ports":                         "udp",
		"errors.udp_l7_targets":                       "udp",
		"sets.routing.udpInfo":                        "udp",
		"sets.convert.reason.l7FilterNeedsPorts":      "udp",
	}
	for _, locale := range locales {
		doc := loadLocale(t, locale)
		for key, view := range hints {
			var v any = doc
			for _, part := range strings.Split(key, ".") {
				v, _ = v.(map[string]any)[part]
			}
			text, _ := v.(string)
			if !strings.Contains(text, paths[locale][view]) {
				t.Errorf("%s %s does not say %s: %q", locale, key, paths[locale][view], text)
			}
		}
	}
}

func TestRussianTextsTellSubTabsFromTabs(t *testing.T) {
	sets, err := json.Marshal(loadLocale(t, "ru.json")["sets"])
	if err != nil {
		t.Fatal(err)
	}
	subTab := `вкладк\p{L}+ «(?:Основные|Разделение|Фейкинг|\{\{tab\}\})»`
	for _, m := range regexp.MustCompile(`(?:^|[^д])`+subTab).FindAllString(string(sets), -1) {
		t.Errorf("%q calls a sub-tab a tab", m)
	}
	if n := len(regexp.MustCompile(`под`+subTab).FindAllString(string(sets), -1)); n < 8 {
		t.Errorf("found %d texts with a sub-tab, so the scan no longer reads them", n)
	}
}
