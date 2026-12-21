package uicheck

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

const setsUI = "components/sets"

var tabRoots = []string{setsUI + "/tcp/TcpTabContainer.tsx", setsUI + "/Udp.tsx"}

var packetsTabOnly = []string{
	"mss_clamp.enabled",
	"mss_clamp.size",
	"tcp.http_methodeol",
	"tcp.incoming.fake_count",
	"tcp.incoming.fake_ttl",
	"tcp.incoming.max",
	"tcp.incoming.min",
	"tcp.incoming.mode",
	"tcp.incoming.strategy",
	"tcp.ip_block_detect.action",
	"tcp.ip_block_detect.cache_blocked_ips",
	"tcp.ip_block_detect.enabled",
	"tcp.ip_block_detect.heal_dns",
	"tcp.ip_block_detect.heal_ttl_sec",
	"tcp.ip_block_detect.retransmit_threshold",
	"tcp.ip_block_detect.syn_detect",
	"tcp.ip_block_detect.syn_threshold",
	"tcp.ip_block_detect.timeout_ms",
	"tcp.rst_protection.enabled",
	"tcp.rst_protection.ttl_tolerance",
}

var (
	pathPropRe      = regexp.MustCompile(`\bpath="([a-z_][a-z0-9_]*(?:\.[a-z0-9_]+)+)"`)
	writePathRe     = regexp.MustCompile(`\bonChange\(\s*"([a-z_][a-z0-9_]*(?:\.[a-z0-9_]+)+)"`)
	relImportRe     = regexp.MustCompile(`(?:from\s+|import\(\s*)"(\.\.?/[^"]+|@components/[^"]+|@/[^"]+)"`)
	computedPathRe  = regexp.MustCompile(`\bpath=\{|\bonChange\(\s*[^"\s)\[][^,()]*,`)
	partsLiteralRe  = regexp.MustCompile(`^\s*(?:"\w+"\s*,?\s*)*$`)
	topDeclRe       = regexp.MustCompile(`(?m)^(?:export\s+)?(?:default\s+)?(?:const|let|function|interface|type|enum|class)\s+([A-Za-z_]\w*)|^export default\b()`)
	jsxTagRe        = regexp.MustCompile(`<([A-Z]\w*)`)
	panelImportRe   = regexp.MustCompile(`import\s*\{([^}]*)\}\s*from\s*"(\.\./[^"]+)"`)
	quotedRe        = regexp.MustCompile(`"(\w+)"`)
	partMapRe       = regexp.MustCompile(`^\s*(\w+)\[section\]\s*$`)
	partsListRe     = regexp.MustCompile(`(?s)\bparts=\{\[(.*?)\]\}`)
	partsPropRe     = regexp.MustCompile(`\sparts=`)
	partsTypeRe     = regexp.MustCompile(`\bparts\?: readonly (\w+)\[\];`)
	literalUnionRe  = regexp.MustCompile(`^\s*(?:\|?\s*"\w+"\s*)+$`)
	tableEntryRe    = regexp.MustCompile(`(\w+): "(\w+)"`)
	caseGroupRe     = regexp.MustCompile(`((?:case "\w+":\s*)+)return\b`)
	caseLabelRe     = regexp.MustCompile(`case "(\w+)":`)
	gateRe          = regexp.MustCompile(`(!?)\b(?:parts\.includes|show)\("(\w+)"\)`)
	stmtStartRe     = regexp.MustCompile(`(?m)^  [A-Za-z_]`)
	localDeclRe     = regexp.MustCompile(`(?s)^  (const|let|function)\s+(?:([A-Za-z_]\w*)|([{\[].*?[}\]])\s*=)`)
	jsxHelperRe     = regexp.MustCompile(`^  (?:const \w+ = (?:\([^)\n]*[^\s)][^)\n]*\)|[A-Za-z_]\w*)\s*(?::[^=\n]+)?=>|function \w+\([^)\n]*[^\s)][^)\n]*\))`)
	jsxRe           = regexp.MustCompile(`<[A-Za-z>]`)
	identRe         = regexp.MustCompile(`[A-Za-z_]\w*`)
	bodyOpenRe      = regexp.MustCompile(`(?m)(?:=>|\))(?:\s*:\s*[^={}\n]+)?\s*\{$`)
	hookStmtRe      = regexp.MustCompile(`^  use[A-Z]\w*\(`)
	stringLitRe     = regexp.MustCompile(`"[^"\n]*"`)
	assignAheadRe   = regexp.MustCompile(`^\s*[-+*/]?=[^=>]`)
	partsWordRe     = regexp.MustCompile(`\bparts\b`)
	bareWordRe      = regexp.MustCompile(`\bbare\b`)
	partsSpellingRe = regexp.MustCompile(`(?m)^  parts,$|const show = \(part: \w+\) => !parts \|\| parts\.includes\(part\);|\{!parts && |\{parts \? \(|\n  if \(parts\)\s*(?:return\b|\{)|\bparts\.includes\("\w+"\)`)
	bareSpellingRe  = regexp.MustCompile(`(?m)^  bare(?: = false)?,$|\{!bare && `)
)

func pathsIn(re *regexp.Regexp, src string, into map[string]bool) {
	for _, m := range re.FindAllStringSubmatch(src, -1) {
		into[m[1]] = true
	}
}

func resolveImport(from, spec string) string {
	base := path.Join(path.Dir(from), spec)
	if rest, ok := strings.CutPrefix(spec, "@/"); ok {
		base = rest
	} else if rest, ok := strings.CutPrefix(spec, "@components/"); ok {
		base = "components/" + rest
	}
	for _, ext := range []string{".tsx", ".ts", "/index.tsx", "/index.ts"} {
		if _, err := os.Stat(filepath.Join(uiSrc, base+ext)); err == nil {
			return base + ext
		}
	}
	return ""
}

func tcpUdpFormFiles(t *testing.T) []string {
	t.Helper()
	seen := map[string]bool{}
	var walk func(rel string)
	walk = func(rel string) {
		if rel == "" || seen[rel] || !strings.HasPrefix(rel, setsUI+"/") || strings.HasPrefix(rel, setsUI+"/packets/") {
			return
		}
		seen[rel] = true
		for _, m := range relImportRe.FindAllStringSubmatch(readUI(t, rel), -1) {
			walk(resolveImport(rel, m[1]))
		}
	}
	for _, root := range tabRoots {
		walk(root)
	}
	files := make([]string, 0, len(seen))
	for f := range seen {
		files = append(files, f)
	}
	sort.Strings(files)
	return files
}

func withoutBlocks(src, open string) string {
	for {
		i := strings.Index(src, open)
		if i < 0 {
			return src
		}
		depth, j := 0, i
		for ; j < len(src); j++ {
			if src[j] == '{' {
				depth++
			} else if src[j] == '}' {
				depth--
				if depth == 0 {
					break
				}
			}
		}
		src = src[:i] + src[min(j+1, len(src)):]
	}
}

func withoutFullFormArms(src string) string {
	const open = "{parts ? ("
	from := 0
	for {
		i := strings.Index(src[from:], open)
		if i < 0 {
			return src
		}
		i += from
		from = i + len(open) - 1
		depth, colon, end := 0, -1, -1
	scan:
		for j := from; j < len(src); j++ {
			switch src[j] {
			case '(', '{', '[':
				depth++
			case ')', ']':
				depth--
			case '}':
				if depth == 0 {
					end = j
					break scan
				}
				depth--
			case ':':
				if depth == 0 && colon < 0 {
					colon = j
				}
			}
		}
		if colon >= 0 && end >= 0 {
			src = src[:colon] + src[end:]
		}
	}
}

func partsRendered(src string) string {
	return withoutFullFormArms(withoutBlocks(withoutBlocks(src, "{!parts &&"), "{!bare &&"))
}

func unreadUses(body string, word, spelling *regexp.Regexp) []string {
	var lines []string
	for _, line := range strings.Split(spelling.ReplaceAllString(body, ""), "\n") {
		if word.MatchString(line) {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	return lines
}

func refersTo(text, name string) bool {
	text = stringLitRe.ReplaceAllString(text, `""`)
	re := regexp.MustCompile(`(?:^|\.\.\.|[^.\w"'])(` + name + `)(?:[^:\w"']|$)`)
	for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
		if !assignAheadRe.MatchString(text[m[3]:]) {
			return true
		}
	}
	return false
}

func assigns(text, name string) bool {
	return regexp.MustCompile(`(?:^|[^.\w])` + name + `\s*[-+*/]?=[^=>]`).MatchString(text)
}

func pushes(text, name string) bool {
	return regexp.MustCompile(`(?:^|[^.\w])` + name + `\.push\(`).MatchString(text)
}

func renderedForParts(body string) (string, []string) {
	takesParts := partsWordRe.MatchString(body)
	partsBranch := strings.Contains(body, "\n  if (parts)")
	head := len(body)
	if open := bodyOpenRe.FindStringIndex(body); open != nil {
		head = open[1]
	}
	starts := stmtStartRe.FindAllStringIndex(body[head:], -1)
	for i := range starts {
		starts[i][0] += head
	}
	shown := body[:head]
	type local struct {
		names []string
		text  string
		let   bool
	}
	var locals []local
	var others []string
	var unread []string
	for k, st := range starts {
		end := len(body)
		if k+1 < len(starts) {
			end = starts[k+1][0]
		}
		text := body[st[0]:end]
		if m := localDeclRe.FindStringSubmatch(text); m != nil {
			names := []string{m[2]}
			if m[2] == "" {
				names = identRe.FindAllString(m[3], -1)
			}
			locals = append(locals, local{names, text, m[1] == "let"})
			if takesParts && jsxHelperRe.MatchString(text) && jsxRe.MatchString(text) {
				unread = append(unread, strings.TrimSpace(strings.SplitN(text, "\n", 2)[0]))
			}
		} else {
			others = append(others, text)
		}
	}
	for _, text := range others {
		switch {
		case hookStmtRe.MatchString(text):
		case strings.HasPrefix(text, "  if (parts)"):
			if i := strings.Index(text, "\n  } else"); i >= 0 {
				text = text[:i]
			}
			shown += text
		case strings.HasPrefix(text, "  return"):
			if !partsBranch {
				shown += text
			}
		default:
			attached := false
			for i, l := range locals {
				if slices.ContainsFunc(l.names, func(n string) bool { return l.let && assigns(text, n) || pushes(text, n) }) {
					locals[i].text += text
					attached = true
				}
			}
			if attached {
				continue
			}
			if takesParts {
				unread = append(unread, strings.TrimSpace(strings.SplitN(text, "\n", 2)[0]))
			} else {
				shown += text
			}
		}
	}
	shown = partsRendered(shown)
	used := make([]bool, len(locals))
	for grew := true; grew; {
		grew = false
		for i, l := range locals {
			if !used[i] && slices.ContainsFunc(l.names, func(n string) bool { return refersTo(shown, n) }) {
				used[i], grew = true, true
				shown += partsRendered(l.text)
			}
		}
	}
	return shown, unread
}

func gateRegion(src string) string {
	depth := 0
	for i := 0; i < len(src); i++ {
		switch src[i] {
		case '(', '{', '[':
			depth++
		case ')', '}', ']':
			if depth == 0 {
				return src[:i]
			}
			depth--
		}
	}
	return src
}

func jsxOpenTag(src string) string {
	depth := 0
	for i := 1; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
		case '"':
			if depth == 0 {
				if j := strings.IndexByte(src[i+1:], '"'); j >= 0 {
					i += j + 1
				}
			}
		case '>':
			if depth == 0 {
				return src[:i+1]
			}
		}
	}
	return src
}

func TestEveryTcpAndUdpSettingOpensInAPacketsPanelOrIsListedAsTabOnly(t *testing.T) {
	panelFile := setsUI + "/packets/SettingsPanel.tsx"
	panelSrc := readUI(t, panelFile)
	imports := panelImportRe.FindAllStringSubmatch(panelSrc, -1)
	if len(imports) == 0 {
		t.Fatal("SettingsPanel imports no field components from the TCP and UDP settings")
	}
	files := tcpUdpFormFiles(t)
	controls, writes := map[string]bool{}, map[string]bool{}
	for _, rel := range files {
		src := readUI(t, rel)
		pathsIn(pathPropRe, src, controls)
		pathsIn(writePathRe, src, writes)
		for _, m := range computedPathRe.FindAllString(src, -1) {
			t.Errorf("%s sets a path the coverage scan cannot read, write it as a string literal: %s", rel, m)
		}
	}
	for _, imp := range imports {
		if rel := resolveImport(panelFile, imp[2]); rel != "" && !slices.Contains(files, rel) {
			files = append(files, rel)
		}
	}
	decls := map[string]map[string]string{}
	for _, rel := range files {
		src := readUI(t, rel)
		locs := topDeclRe.FindAllStringSubmatchIndex(src, -1)
		for k, loc := range locs {
			end := len(src)
			if k+1 < len(locs) {
				end = locs[k+1][0]
			}
			name := ""
			if loc[2] >= 0 {
				name = src[loc[2]:loc[3]]
			}
			if decls[name] == nil {
				decls[name] = map[string]string{}
			}
			decls[name][rel] = src[loc[0]:end]
		}
	}
	lookup := func(file, name string) (string, string, bool) {
		if body, ok := decls[name][file]; ok {
			return file, body, true
		}
		if len(decls[name]) == 1 {
			for f, body := range decls[name] {
				return f, body, true
			}
		}
		return "", "", false
	}

	panelControls, panelWrites := map[string]bool{}, map[string]bool{}
	seen := map[string]bool{}
	var visit func(file, name string)
	visit = func(file, name string) {
		f, body, ok := lookup(file, name)
		if !ok || seen[f+"#"+name] {
			return
		}
		seen[f+"#"+name] = true
		for _, line := range unreadUses(body, partsWordRe, partsSpellingRe) {
			t.Errorf("%s in %s uses parts in a way the coverage scan cannot read: %s", name, f, line)
		}
		for _, line := range unreadUses(body, bareWordRe, bareSpellingRe) {
			t.Errorf("%s in %s uses bare in a way the coverage scan cannot read: %s", name, f, line)
		}
		if bareWordRe.MatchString(body) && !regexp.MustCompile(`<`+name+`\b[^>]*\sbare[\s/]`).MatchString(panelSrc) {
			t.Errorf("the scan drops the {!bare && } blocks of %s, but SettingsPanel does not pass it bare", name)
		}
		body, unread := renderedForParts(body)
		for _, stmt := range unread {
			t.Errorf("%s in %s takes parts and has a statement the coverage scan cannot read: %s", name, f, stmt)
		}
		pathsIn(pathPropRe, body, panelControls)
		pathsIn(writePathRe, body, panelWrites)
		for _, m := range jsxTagRe.FindAllStringSubmatch(body, -1) {
			visit(f, m[1])
		}
	}

	for _, imp := range imports {
		file := resolveImport(panelFile, imp[2])
		for _, raw := range strings.Split(imp[1], ",") {
			name := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "type "))
			usages := regexp.MustCompile(`<`+name+`\b`).FindAllStringIndex(panelSrc, -1)
			if name == "" || len(usages) == 0 {
				continue
			}
			f, body, ok := lookup(file, name)
			if !ok {
				t.Errorf("SettingsPanel renders %s from %s, which the scan does not find there", name, imp[2])
				continue
			}
			visit(file, name)
			passed := false
			for _, at := range usages {
				passed = passed || partsPropRe.MatchString(jsxOpenTag(panelSrc[at[0]:]))
			}
			if !partsWordRe.MatchString(body) {
				if passed {
					t.Errorf("SettingsPanel passes parts to %s, but %s in %s does not read parts itself, so the scan cannot see what each part shows", name, name, f)
				}
				continue
			}
			src := readUI(t, f)
			types := partsTypeRe.FindAllStringSubmatch(src, -1)
			if len(types) != 1 {
				t.Errorf("%s takes parts, but %s declares %d `parts?: readonly XPart[];` props, not one", name, f, len(types))
				continue
			}
			decl := strings.Index(src, "export type "+types[0][1]+" =")
			if decl < 0 {
				t.Errorf("%s takes parts of type %s, which %s does not export", name, types[0][1], f)
				continue
			}
			union := src[decl+len("export type "+types[0][1]+" ="):]
			if i := strings.IndexAny(union, ";"); i >= 0 {
				union = union[:i]
			}
			if i := strings.Index(union, "\n\n"); i >= 0 {
				union = union[:i]
			}
			if !literalUnionRe.MatchString(union) {
				t.Errorf("%s takes parts of type %s, which is not a union of string literals the scan can read", name, types[0][1])
				continue
			}
			var lists [][]string
			for _, at := range usages {
				list := partsListRe.FindStringSubmatch(jsxOpenTag(panelSrc[at[0]:]))
				if list == nil {
					t.Errorf("SettingsPanel renders %s without a parts={[...]} list the scan can read", name)
					continue
				}
				m := partMapRe.FindStringSubmatch(list[1])
				if m == nil {
					if !partsLiteralRe.MatchString(list[1]) {
						t.Errorf("SettingsPanel renders %s with a parts list the scan cannot read: %s", name, strings.TrimSpace(list[1]))
						continue
					}
					var one []string
					for _, q := range quotedRe.FindAllStringSubmatch(list[1], -1) {
						one = append(one, q[1])
					}
					lists = append(lists, one)
					continue
				}
				groups := caseGroupRe.FindAllStringSubmatch(panelSrc[:at[0]], -1)
				table := regexp.MustCompile(`(?s)const ` + m[1] + ` = \{(.*?)\}`).FindStringSubmatch(panelSrc)
				if len(groups) == 0 || table == nil {
					t.Errorf("SettingsPanel passes %s parts from %s, but the scan finds no case group or no such table", name, m[1])
					continue
				}
				values := map[string]string{}
				for _, e := range tableEntryRe.FindAllStringSubmatch(table[1], -1) {
					values[e[1]] = e[2]
				}
				for _, label := range caseLabelRe.FindAllStringSubmatch(groups[len(groups)-1][1], -1) {
					if v, ok := values[label[1]]; ok {
						lists = append(lists, []string{v})
					} else {
						t.Errorf("SettingsPanel section %q renders %s with parts from %s, which has no entry for it", label[1], name, m[1])
					}
				}
			}
			together := func(a, b string) bool {
				return slices.ContainsFunc(lists, func(l []string) bool { return slices.Contains(l, a) && slices.Contains(l, b) })
			}
			for _, q := range quotedRe.FindAllStringSubmatch(union, -1) {
				if !together(q[1], q[1]) {
					t.Errorf("part %q of %s opens in no Packets panel section", q[1], name)
				}
			}
			for _, g := range gateRe.FindAllStringSubmatchIndex(body, -1) {
				outer := body[g[4]:g[5]]
				if g[3] > g[2] {
					continue
				}
				for _, h := range gateRe.FindAllStringSubmatch(gateRegion(body[g[1]:]), -1) {
					if h[1] == "" && h[2] != outer && !together(outer, h[2]) {
						t.Errorf("%s shows part %q only inside part %q, and no Packets panel section passes both", name, h[2], outer)
					}
				}
			}
		}
	}

	sections := regexp.MustCompile(`export type PanelSection =\s*((?:\|?\s*"\w+"\s*)+);`).FindStringSubmatch(readUI(t, setsUI+"/packets/panelModel.ts"))
	if sections == nil {
		t.Fatal("panelModel.ts declares no PanelSection union")
	}
	cases := map[string]bool{}
	for _, c := range caseLabelRe.FindAllStringSubmatch(panelSrc, -1) {
		cases[c[1]] = true
	}
	for _, q := range quotedRe.FindAllStringSubmatch(sections[1], -1) {
		if !cases[q[1]] {
			t.Errorf("panel section %q has no case in SettingsPanel, so its panel renders nothing", q[1])
		}
	}

	form := map[string]bool{}
	for p := range controls {
		form[p] = true
	}
	for p := range writes {
		form[p] = true
	}
	shown := func(p string) bool {
		if controls[p] {
			return panelControls[p]
		}
		return panelWrites[p]
	}
	if len(form) < 90 || !shown("faking.sni") || !shown("udp.mode") || !form["tcp.incoming.mode"] {
		t.Fatalf("the scan lost its sources: %d form paths, %d panel controls", len(form), len(panelControls))
	}
	var missing []string
	for p := range form {
		if !shown(p) && !slices.Contains(packetsTabOnly, p) {
			missing = append(missing, p)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("TCP and UDP settings that open in no Packets panel; add each to a panel section or to packetsTabOnly: %v", missing)
	}
	for _, p := range packetsTabOnly {
		if !form[p] {
			t.Errorf("packetsTabOnly lists %s, which no TCP or UDP control sets", p)
		}
		if shown(p) {
			t.Errorf("packetsTabOnly lists %s, which a Packets panel shows", p)
		}
	}
}
