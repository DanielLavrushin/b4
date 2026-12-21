import test from "node:test";
import assert from "node:assert/strict";
import { FACET_SECTIONS } from "@b4/design";
import { EDITOR_TAB_KEYS, PROTOCOL_GROUPS, TAB_INDEX, editorPlace, touches } from "./editorTabs";
import { PANEL_HOME, noteLink } from "./packets/panelModel";

void test("a link to the TCP or UDP settings opens them in the merged tab", () => {
  assert.deepEqual(editorPlace("tcp"), { tab: "strategy", protocol: "tcp", view: "settings" });
  assert.deepEqual(editorPlace("udp"), { tab: "strategy", protocol: "udp", view: "settings" });
});

void test("a link to the drawing keeps the protocol", () => {
  assert.deepEqual(editorPlace("packets"), { tab: "strategy", view: "drawing" });
});

void test("every other tab opens under its own key and an unknown one opens nothing", () => {
  for (const key of EDITOR_TAB_KEYS) assert.deepEqual(editorPlace(key), { tab: key });
  for (const none of [null, undefined, "", "TCP", "constructor"]) assert.equal(editorPlace(none), null);
  assert.equal(TAB_INDEX.targets, 0);
  assert.equal(TAB_INDEX.importExport, EDITOR_TAB_KEYS.length - 1);
});

void test("the set card's chips and the panels' All settings lead to a tab of the editor", () => {
  for (const { tab } of [...Object.values(FACET_SECTIONS), ...Object.values(PANEL_HOME)])
    assert.ok(editorPlace(tab), tab);
  assert.equal(editorPlace(FACET_SECTIONS.fake.tab)?.view, "settings");
  assert.equal(editorPlace(PANEL_HOME.fragment.tab)?.protocol, "udp");
  const view = {} as Parameters<typeof noteLink>[1];
  for (const [note, tab] of [["routed", "routing"], ["synNever", "targets"]]) {
    const link = noteLink(note, view);
    assert.ok(link && "tab" in link, note);
    assert.equal(editorPlace(link.tab)?.tab, tab);
  }
});

void test("a change marks the protocol whose settings hold it", () => {
  const marked = (path: string) => PROTOCOL_GROUPS.filter((g) => touches([path], g.prefixes)).map((g) => g.key);
  assert.deepEqual(marked("fragmentation.strategy"), ["tcp"]);
  assert.deepEqual(marked("mss_clamp"), ["tcp"]);
  assert.deepEqual(marked("udp.mode"), ["udp"]);
  assert.deepEqual(marked("udpx.mode"), []);
  assert.deepEqual(marked("dns.enabled"), []);
});
