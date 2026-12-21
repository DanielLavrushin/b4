package uicheck

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestANarrowPacketsPanelScrollsToItsRowOnlyOnceItIsDrawn(t *testing.T) {
	src := readUI(t, setsUI+"/packets/PacketsTab.tsx")
	open := regexp.MustCompile(`(?s)\n  const open = \(.*?\n  };\n`).FindString(src)
	if open == "" {
		t.Fatal("PacketsTab has no open()")
	}
	if strings.Contains(open, "scrollIntoView") {
		t.Error("open() scrolls before the panel is laid out, so below 1400 px the scroll stops at the old end of the drawing and the panel covers the clicked row")
	}
	if !strings.Contains(open, `"opener"`) {
		t.Error("open() never asks the reveal effect to scroll to the element that opened the panel")
	}
}

func TestThePacketsDrawingKeepsWhatItDrawsAcrossTabSwitches(t *testing.T) {
	tab := readUI(t, setsUI+"/packets/PacketsTab.tsx")
	for _, m := range regexp.MustCompile(`const \[(protocol|addressKnown|draw|round|host|udpSample),`).FindAllStringSubmatch(tab, -1) {
		t.Errorf("PacketsTab keeps %s in its own state, which goes with the tab when another tab opens, so All settings and back resets the drawing", m[1])
	}
	editor := readUI(t, setsUI+"/Editor.tsx")
	inputs := regexp.MustCompile(`\binputs=\{(\w+)\}`).FindStringSubmatch(regexp.MustCompile(`(?s)<PacketsTab\b.*?/>`).FindString(editor))
	if inputs == nil || !regexp.MustCompile(`const \[`+inputs[1]+`, \w+\] = useState`).MatchString(editor) {
		t.Error("the set editor does not hold the Packets tab's inputs, so the drawing's protocol, host, address switch, sample number and UDP sample reset on every tab switch")
	}
}

func TestThePacketsDrawingHoldsStillUntilDrawAgain(t *testing.T) {
	tab := readUI(t, setsUI+"/packets/PacketsTab.tsx")
	if !strings.Contains(tab, "udpSample, draw, request.signal)") || !strings.Contains(tab, "[config, addressKnown, host, draw, udpSample, onInputsChange]") {
		t.Error("PacketsTab asks for a drawing without its draw number, so every edit re-rolls the random lengths, positions and delays")
	}
	if !strings.Contains(tab, "draw = 1,") {
		t.Error("the first drawing has no draw number, so it is a live sample that re-rolls on every edit")
	}
	if !strings.Contains(tab, "draw: (v.draw ?? 1) + 1") {
		t.Error("Draw again does not change the draw number, so the button gives back the same sample")
	}
	if !strings.Contains(readUI(t, "api/sets.ts"), "        seed,\n") {
		t.Error("the preview request drops the seed of the drawing")
	}
}

func TestTheAddressSwitchShowsOnlyWhenItChangesTheHandshake(t *testing.T) {
	tab := readUI(t, setsUI+"/packets/PacketsTab.tsx")
	at := strings.Index(tab, `label={t("sets.packets.addressKnown")}`)
	if at < 0 {
		t.Fatal("PacketsTab has no Address known at the SYN switch")
	}
	from := strings.LastIndex(tab[:at], `drawn.syn_match === "known"`)
	if from < 0 || !strings.Contains(tab[from:at], "drawn.syn_changes") {
		t.Error("the Address known at the SYN switch shows for a set that leaves the SYN alone, where it changes nothing")
	}
	if !regexp.MustCompile(`if \(!p\.syn_changes\)\s*onInputsChange\(\(v\) => \(v\.addressKnown === false \? \{ \.\.\.v, addressKnown: true \} : v\)\);`).MatchString(tab) {
		t.Error("a switch that was turned off stays off while it is hidden, so the next SYN setting is drawn as if the set never applied it")
	}
}

func TestAHostAnotherSetTakesIsNotDrawn(t *testing.T) {
	tab := readUI(t, setsUI+"/packets/PacketsTab.tsx")
	drawn := regexp.MustCompile(`(?s)\n  const drawn =.*?;\n`).FindString(tab)
	if !strings.Contains(tab, "const elsewhere = !!taken && !taken.drawn;") || !strings.Contains(drawn, "!elsewhere &&") {
		t.Error("the packets are drawn for a host that another set takes and this set does not")
	}
}

func TestAMapBlockPrintsOnlyALabelThatFits(t *testing.T) {
	src := readUI(t, setsUI+"/packets/FieldBlocks.tsx")
	for part, why := range map[string]string{
		"b.name === NAME_BLOCK && name && !short ? lettersPx(name.text)":                  "a site name too long for the map never asks for the room of the short SNI label",
		"isName && name && lettersPx(name.text) <= share * width ? name.text : undefined": "the letters of a site name are printed in a block too narrow for them",
		"const fits = !letters && !b.quiet && labelPx(label) <= share * width + 0.5;":     "a site name that does not fit leaves its block without the SNI label, or the bytes before it are labelled again",
		"if (b.quiet && name) return 0;":                                                  "the bytes before the site name ask for the room of a label they never print",
		"px: fits ? 0.5 : 0,":                                                             "a block narrower than its padding spills over the site name next to it",
		"<NameLetters text={letters} width={share * width} /> : fits && label":            "a block prints neither the letters nor the label that fits",
	} {
		if !strings.Contains(src, part) {
			t.Errorf("FieldBlocks lost %q: %s", part, why)
		}
	}
}

func TestTheQUICRowsGetTheSiteNameOfTheirMap(t *testing.T) {
	tab := readUI(t, setsUI+"/packets/PacketsTab.tsx")
	rows := regexp.MustCompile(`(?s)<PacketRows\s+packets=\{quicPackets\}.*?/>`).FindString(tab)
	for _, part := range []string{"name={nameBytes(quic)}", "width={mapWidth}"} {
		if !strings.Contains(rows, part) {
			t.Errorf("the QUIC rows lost %q, so no fragment shows the letters of the site name it carries", part)
		}
	}
}

func TestAPacketRowTellsWhatItsGroupCarries(t *testing.T) {
	src := readUI(t, setsUI+"/packets/PacketRows.tsx")
	for part, why := range map[string]string{
		"marked >= i && marked < i + count":    "a marked packet inside a group of equal ones marks no row",
		"i + count === packets.length":         "the timeline runs past the last row when it stands for several packets",
		"{count > 1 && ` ×${count}`}":          "a row of equal packets does not tell how many there are",
		`t("sets.packets.badge.oldSequence")`:  "a fake before the stream shows its raw sequence number",
		`t("sets.packets.badge.oldTimestamp")`: "a fake with an old timestamp shows the raw difference",
		"pieceLetters(p, name)":                "a piece does not show the letters of the site name it carries",
		"{numbered.has(r) && (":                "Server receives leaves the number out of a piece too narrow for it",
		"if (p.step === \"window\" && !p.layout?.length) out.push(`win ${p.window}`);": "a Window Manipulation fake without data hides its window value",
		"...(p.step === \"window\" ? [`win ${p.window}`] : []),":                       "a Window Manipulation fake with data hides its window value",
	} {
		if !strings.Contains(src, part) {
			t.Errorf("PacketRows lost %q: %s", part, why)
		}
	}
}

func TestServerReceivesPrintsTheNumberOfANarrowPiece(t *testing.T) {
	src := readUI(t, setsUI+"/packets/PacketRows.tsx")
	if !strings.Contains(src, "const numbered = new Set(pieces.filter((_, i) => clear.has(i)));") {
		t.Error("something other than a collision with the number before it leaves a piece without its number")
	}
	run := regexp.MustCompile(`(?s)title=\{runTitle\(r, t\)\}(.*?)\{numbered\.has\(r\) && \((.*?)\{r\.piece\}`).FindStringSubmatch(src)
	if run == nil {
		t.Fatal("the Server receives row has no numbered piece")
	}
	if strings.Contains(run[1], "overflow") {
		t.Error("a piece narrower than its number cuts the number off")
	}
	if !strings.Contains(run[2], `position: "relative"`) || !strings.Contains(run[2], "zIndex: 1") {
		t.Error("the next piece paints over the number of a narrow one")
	}
}

func TestACutNumberMovesOffTheOneBeforeIt(t *testing.T) {
	src := readUI(t, setsUI+"/packets/HelloMap.tsx")
	if !regexp.MustCompile(`(?s)const labelled = clearLabels\([^;]*CUT_LABEL_GAP_PX,\s*0\.5,\s*\);`).MatchString(src) {
		t.Error("a cut number next to another one is left out instead of moving aside")
	}
	if !strings.Contains(src, "transform: `translateX(calc(-50% + ${labelled.get(i)}px))`") {
		t.Error("a cut number that has to move aside is printed over the one before it")
	}
}

func TestAMarkedPacketRowWithoutAPanelCanTakeFocusBack(t *testing.T) {
	src := readUI(t, setsUI+"/packets/PacketRows.tsx")
	plain := regexp.MustCompile(`<Box aria-current=\{selected \|\| undefined\}([^>]*)>`).FindStringSubmatch(src)
	if plain == nil {
		t.Fatal("PacketRows has no plain row for a packet without a panel")
	}
	if !strings.Contains(plain[1], "tabIndex={-1}") {
		t.Error("a row without a panel must stay focusable: Escape focuses the marked row and then closes the panel, and a row that loses tabIndex as it is unmarked drops focus to the page")
	}
}

func revealEffect(t *testing.T, src string) string {
	t.Helper()
	end := strings.Index(src, "}, [preview, shown, wide]);")
	if end < 0 {
		t.Fatal("PacketsTab has no reveal effect on [preview, shown, wide]")
	}
	return src[strings.LastIndex(src[:end], "useEffect(() => {"):end]
}

func TestAnAddedPacketRowIsRevealedInTheDrawingThatFollowsTheChange(t *testing.T) {
	src := readUI(t, setsUI+"/packets/PacketsTab.tsx")
	add := regexp.MustCompile(`(?s)\n  const add = \(.*?\n  };\n`).FindString(src)
	if add == "" {
		t.Fatal("PacketsTab has no add()")
	}
	if !strings.Contains(add, "after: preview") || !strings.Contains(revealEffect(t, src), "preview === want.after") {
		t.Error("an added row is revealed in the drawing from before the change: Duplicate marks the ClientHello row the old drawing already has, so the page scrolls at once and the copies drawn later push the marked row under the bottom sheet")
	}
}

func TestNarrowingThePageRevealsTheRowOfTheOpenPanel(t *testing.T) {
	src := readUI(t, setsUI+"/packets/PacketsTab.tsx")
	if !strings.Contains(revealEffect(t, src), "wasWide.current && !wide") {
		t.Error("below 1400 px the side panel becomes a bottom sheet over the drawing, and nothing scrolls the marked row out from under it")
	}
}

var muiBreakpoints = []string{"xs", "sm", "md", "lg", "xl"}

func byBreakpoint(v string) map[string]float64 {
	if n, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
		return map[string]float64{"xs": n}
	}
	m := map[string]float64{}
	for _, kv := range regexp.MustCompile(`(xs|sm|md|lg|xl):\s*(-?\d+(?:\.\d+)?)`).FindAllStringSubmatch(v, -1) {
		m[kv[1]], _ = strconv.ParseFloat(kv[2], 64)
	}
	return m
}

func atBreakpoint(m map[string]float64, bp string) float64 {
	v := 0.0
	for _, b := range muiBreakpoints {
		if n, ok := m[b]; ok {
			v = n
		}
		if b == bp {
			break
		}
	}
	return v
}

func TestThePacketTimelineDotKeepsClearOfTheTimeAndTheRowAtEveryWidth(t *testing.T) {
	src := readUI(t, setsUI+"/packets/PacketRows.tsx")
	value := `(\{[^}]*\}|-?\d+)`
	gap := regexp.MustCompile(`(?s)PACKET_ROW_SX = \{.*?columnGap: ` + value + `,`).FindStringSubmatch(src)
	rail := regexp.MustCompile(`"&::after": \{\s*content: '""',\s*position: "absolute",\s*right: ` + value + `,`).FindStringSubmatch(src)
	dot := regexp.MustCompile(`"&::before": \{\s*content: '""',\s*position: "absolute",\s*right: ` + value + `,\s*top: "50%",\s*width: (\d+),`).FindStringSubmatch(src)
	if gap == nil || rail == nil || dot == nil {
		t.Fatal("PacketRows no longer has the row grid's column gap, the timeline rail and its dot in the shape this check reads")
	}
	size, _ := strconv.ParseFloat(dot[2], 64)
	g, r, d := byBreakpoint(gap[1]), byBreakpoint(rail[1]), byBreakpoint(dot[1])
	for _, bp := range muiBreakpoints {
		start, end := -atBreakpoint(d, bp)-size, -atBreakpoint(d, bp)
		if start < 3 {
			t.Errorf("at %s the timeline dot starts %.0f px after the time column, so it touches the time label", bp, start)
		}
		if room := atBreakpoint(g, bp)*8 - end; room < 3 {
			t.Errorf("at %s the timeline dot ends %.0f px before the row's text, so it touches the packet's name and details", bp, room)
		}
		if line := -atBreakpoint(r, bp) - 0.5; math.Abs(line-(start+end)/2) > 1 {
			t.Errorf("at %s the timeline rail runs %.1f px from the middle of its dots", bp, line-(start+end)/2)
		}
	}
}

func TestTheNarrowPacketsSheetSitsOnTheBottomEdgeOfTheEditor(t *testing.T) {
	pb := regexp.MustCompile(`<Box ref=\{contentRef\} sx=\{\{[^}]*\bpb: (\d+)`).FindStringSubmatch(readUI(t, setsUI+"/Editor.tsx"))
	sheet := regexp.MustCompile(`(?s)\{!wide && panel && \(.*?position: "sticky",\s*bottom: (-?\d+),`).FindStringSubmatch(readUI(t, setsUI+"/packets/PacketsTab.tsx"))
	if pb == nil || sheet == nil {
		t.Fatal("the editor's scroll box padding or the narrow settings sheet's sticky bottom is not in the shape this check reads")
	}
	padding, _ := strconv.Atoi(pb[1])
	bottom, _ := strconv.Atoi(sheet[1])
	if bottom != -8*padding {
		t.Errorf("the settings sheet below 1400 px sticks %d px above the bottom of the editor's scroll box, whose bottom padding is %d px, so a strip of the drawing shows under it", bottom+8*padding, 8*padding)
	}
}

func TestAPacketsDetailLineWrapsOnAPhoneInsteadOfBeingCut(t *testing.T) {
	src := readUI(t, setsUI+"/packets/PacketRows.tsx")
	line := regexp.MustCompile(`(?s)<Typography\b[^<]*?title=\{detail\}[^<]*?>`).FindString(src)
	if line == "" {
		t.Fatal("PacketRows has no detail line with the full text as its title")
	}
	if regexp.MustCompile(`\bnoWrap\b`).MatchString(line) || !regexp.MustCompile(`whiteSpace: \{ xs: "normal"`).MatchString(line) {
		t.Error("a packet's detail line is cut to one line at every width, and a phone has no hover to show the rest from its title")
	}
}
