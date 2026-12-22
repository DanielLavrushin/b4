import { test } from "node:test";
import assert from "node:assert/strict";
import type { B4SetConfig } from "../../../models/config";
import type { PreviewPacket, PreviewStep, SetPreview } from "../../../models/setPreview";
import {
  addItems,
  hasPanel,
  keyboardClick,
  mapTarget,
  markedRow,
  noteLink,
  openPanel,
  PANEL_HOME,
  panelHome,
  panelSections,
  panelTitle,
  rowPanel,
  rowPick,
  rowTarget,
  shownSections,
  type AddStage,
  type GateView,
  type PanelSection,
  type PanelTarget,
} from "./panelModel";

type PanelCfg = Pick<B4SetConfig, "tcp" | "fragmentation" | "routing" | "targets">;

const tcp = (syn_ttl: number, seq_overlap_length = 0) =>
  ({ tcp: { syn_ttl }, fragmentation: { seq_overlap_length }, routing: { enabled: false } }) as PanelCfg;

void test("a cut opens the split settings of the method that ran, not the configured one", () => {
  assert.deepEqual(panelSections("cut", "combo", tcp(0)), ["comboCuts"]);
  assert.deepEqual(panelSections("cut", "disorder", tcp(0)), ["disorderCuts"]);
  assert.deepEqual(panelSections("cut", "ip", tcp(0)), ["tcpIpCuts"]);
  assert.deepEqual(panelSections("cut", "tls", tcp(0)), ["tlsCut"]);
  assert.deepEqual(panelSections("cut", "oob", tcp(0)), ["oobCut"]);
});

void test("a cut with no setting of its own opens nothing", () => {
  assert.deepEqual(panelSections("cut", "firstbyte", tcp(0)), []);
  assert.deepEqual(panelSections("cut", "extsplit", tcp(0)), []);
});

void test("a real piece opens the order and timing its method reads", () => {
  assert.deepEqual(panelSections("segment", "combo", tcp(0)), ["comboOrder", "comboTiming"]);
  assert.deepEqual(panelSections("segment", "disorder", tcp(0)), ["disorderOrder", "disorderTiming", "segDelay"]);
  assert.deepEqual(panelSections("segment", "firstbyte", tcp(0)), ["segDelay"]);
  assert.deepEqual(panelSections("segment", "tls", tcp(0)), ["segDelay", "reverseOrder"]);
});

void test("a piece sent whole opens nothing", () => {
  assert.deepEqual(panelSections("segment", "none", tcp(0)), []);
});

void test("a piece that carries overlap bytes also opens the overlap settings", () => {
  assert.deepEqual(panelSections("segment", "combo", tcp(0, 4)), ["comboOrder", "comboTiming", "comboFakes"]);
  assert.deepEqual(panelSections("segment", "disorder", tcp(0, 4)), [
    "disorderOrder",
    "disorderTiming",
    "segDelay",
    "disorderFakes",
  ]);
  assert.deepEqual(panelSections("segment", "tls", tcp(0, 4)), ["segDelay", "reverseOrder"]);
});

void test("the fake TTL joins the SYN fake only while the SYN fake has no TTL of its own", () => {
  assert.deepEqual(panelSections("syn_fake", "combo", tcp(0)), ["synFake", "fakeTtl"]);
  assert.deepEqual(panelSections("syn_fake", "combo", tcp(5)), ["synFake"]);
  assert.deepEqual(panelSections("syn_md5", "combo", tcp(5)), ["synFake", "fakeTtl"]);
});

void test("fakes open the settings that build them", () => {
  assert.deepEqual(panelSections("fake_hello", "combo", tcp(0)), ["fakeSni"]);
  assert.deepEqual(panelSections("decoy", "combo", tcp(0)), ["comboDecoy", "fakePayload", "fakeTtl"]);
  assert.deepEqual(panelSections("shadow", "disorder", tcp(0)), ["disorderFakes", "fakeTtl"]);
  assert.deepEqual(panelSections("shadow", "combo", tcp(0)), ["comboFakes", "fakeTtl"]);
  assert.deepEqual(panelSections("post_desync", "tcp", tcp(0)), ["postDesync", "fakeTtl"]);
  assert.deepEqual(panelSections("oob", "oob", tcp(0)), ["oobCut", "fakeTtl"]);
  assert.deepEqual(panelSections("udp_fake", "", tcp(0)), ["udpFake", "fakeTtl", "udpDelay"]);
});

void test("a QUIC fragment opens the fragment order and the pause between fragments", () => {
  assert.deepEqual(panelSections("fragment", "", tcp(0)), ["udpOrder", "udpDelay"]);
});

void test("elements without settings of their own open nothing", () => {
  for (const step of ["hello", "initial", "coalesced"] as const)
    assert.deepEqual(panelSections(step, "combo", tcp(0)), []);
});

const split = (strategy: string, strategy_pool: string[] = []) =>
  ({
    tcp: { syn_ttl: 0 },
    fragmentation: { strategy, strategy_pool, seq_overlap_length: 0 },
    routing: { enabled: false },
  }) as unknown as PanelCfg;

void test("an open panel keeps the method it was opened on when the pool draws another", () => {
  const pool = split("combo", ["combo", "tls", "firstbyte"]);
  const open = openPanel("cut", "combo", pool);
  assert.deepEqual(shownSections(open, pool), ["comboCuts"]);
});

void test("an element with no settings of its own closes the open panel", () => {
  assert.equal(openPanel("cut", "firstbyte", split("firstbyte")), null);
  assert.equal(openPanel("hello", "combo", split("combo")), null);
  assert.deepEqual(shownSections(null, split("combo")), []);
});

void test("a panel hides once the set's split method or pool changes", () => {
  const open = openPanel("cut", "combo", split("combo"));
  assert.deepEqual(shownSections(open, split("tls")), []);
  assert.deepEqual(shownSections(open, split("combo", ["combo", "tls"])), []);
  assert.deepEqual(shownSections(open, split("combo")), ["comboCuts"]);
});

void test("a set without a pool reads as an empty pool", () => {
  const bare = {
    tcp: { syn_ttl: 0 },
    fragmentation: { strategy: "combo", strategy_pool: null },
    routing: { enabled: false },
  } as unknown as PanelCfg;
  assert.deepEqual(shownSections(openPanel("cut", "combo", bare), split("combo")), ["comboCuts"]);
});

const pkt = (step: PreviewStep, seq = 0, len = 0) => ({ step, seq, len }) as PreviewPacket;
const segs = (...starts: number[]) => starts.map((seq) => pkt("segment", seq, 4));

void test("the clicked piece stays marked when a redraw reorders the pieces", () => {
  const before = segs(8, 4, 0);
  const open = openPanel("segment", "tcp", split("tcp"), rowPick(before, 2));
  assert.equal(markedRow(before, open), 2);
  const after = [pkt("shadow"), pkt("shadow"), ...segs(0, 4, 8)];
  assert.equal(markedRow(after, open), 2);
});

void test("a row without bytes keeps its place among rows of its kind", () => {
  const before = [pkt("fake_hello"), pkt("fake_hello"), ...segs(0)];
  const open = openPanel("fake_hello", "tcp", split("tcp"), rowPick(before, 1));
  assert.equal(markedRow([pkt("decoy"), pkt("fake_hello"), pkt("fake_hello"), pkt("fake_hello")], open), 2);
});

void test("a piece whose start byte is gone falls back to its place in sending order", () => {
  const open = openPanel("segment", "tcp", split("tcp"), rowPick(segs(0, 4, 8), 1));
  assert.equal(markedRow(segs(0, 6, 10), open), 1);
});

void test("the mark falls back to the last row of the kind when its place is gone", () => {
  const open = openPanel("fake_hello", "tcp", split("tcp"), { nth: 3 });
  assert.equal(markedRow([pkt("fake_hello"), pkt("fake_hello"), ...segs(0)], open), 1);
});

void test("no row is marked without an open panel or a row of its kind", () => {
  const list = [pkt("syn"), pkt("syn_fake")];
  assert.equal(markedRow(list, null), -1);
  assert.equal(markedRow(list, openPanel("desync", "tcp", split("tcp"))), -1);
});

void test("a keyboard or screen reader press of a button counts as keyboard, a mouse click does not", () => {
  assert.equal(keyboardClick({ detail: 0, isTrusted: true }), true);
  assert.equal(keyboardClick({ detail: 1, isTrusted: true, mozInputSource: 0 }), true);
  assert.equal(keyboardClick({ detail: 1, isTrusted: true, mozInputSource: 1 }), false);
  assert.equal(keyboardClick({ detail: 1, isTrusted: true }), false);
  assert.equal(keyboardClick({ detail: 1, isTrusted: false, mozInputSource: 0 }), false);
});

type AddConfig = Pick<B4SetConfig, "tcp" | "faking" | "fragmentation" | "udp">;
type AddView = Pick<SetPreview, "strategy" | "syn_matched" | "port_filter" | "quic" | "hello"> & { blocking?: boolean };

const factory = () => ({
  tcp: {
    syn_fake: false,
    desync: { mode: "off", post_desync: false },
    win: { mode: "off" },
    duplicate: { enabled: false, count: 3 },
    wssize: { enabled: false },
    wssize_reuse: { enabled: false },
  },
  faking: { sni: true, tcp_md5: false },
  fragmentation: {
    strategy: "combo",
    strategy_pool: [] as string[],
    seq_overlap_pattern: [] as string[],
    seq_overlap_length: 0,
    combo: { decoy_enabled: false, shuffle_mode: "full", fake_per_segment: false },
    disorder: { shuffle_mode: "full", fake_per_segment: false },
  },
  udp: { mode: "fake" },
});

const offered = (
  stage: AddStage,
  change: (c: ReturnType<typeof factory>) => void = () => {},
  view: {
    strategy?: string;
    syn_matched?: boolean;
    port_filter?: boolean;
    blocking?: boolean;
    quic?: { match: string; route?: string };
    udp?: { match: string; route?: string; pass?: string };
    hello?: PreviewPacket[];
  } = {},
) => {
  const c = factory();
  change(c);
  const config: AddConfig = c as unknown as AddConfig;
  const seen: AddView = { strategy: "combo", syn_matched: true, quic: { match: "domain" }, hello: null, ...view } as unknown as AddView;
  return addItems(stage, seen, config);
};
const names = (...a: Parameters<typeof offered>) => offered(...a).map((i) => String(i.to));

void test("a factory set offers what it does not send yet", () => {
  assert.deepEqual(names("handshake"), ["syn_fake", "syn_md5"]);
  assert.deepEqual(names("hello"), ["desync", "window", "decoy", "shadow", "post_desync", "duplicate"]);
  assert.deepEqual(names("quic"), []);
  assert.deepEqual(names("udp", undefined, { udp: { match: "port" } }), []);
});

void test("what a set already sends is not offered again", () => {
  const all = (c: ReturnType<typeof factory>) => {
    c.tcp.syn_fake = true;
    c.faking.tcp_md5 = true;
    c.tcp.desync = { mode: "rst", post_desync: true };
    c.tcp.win.mode = "zero";
    c.fragmentation.combo.decoy_enabled = true;
    c.fragmentation.seq_overlap_pattern = ["0x16"];
  };
  assert.deepEqual(names("handshake", all), []);
  assert.deepEqual(names("hello", all), ["duplicate"]);
  assert.deepEqual(names("hello", (c) => (c.faking.sni = false)).includes("fake_hello"), true);
});

void test("each item turns its feature on with a value that draws rows", () => {
  const item = (stage: AddStage, to: string, change?: (c: ReturnType<typeof factory>) => void) =>
    offered(stage, change).find((i) => i.to === to);
  assert.deepEqual(item("hello", "desync"), { to: "desync", path: "tcp.desync.mode", value: "rst" });
  assert.deepEqual(item("hello", "window"), { to: "window", path: "tcp.win.mode", value: "zero" });
  assert.deepEqual(item("hello", "shadow"), {
    to: "shadow",
    path: "fragmentation.seq_overlap_pattern",
    value: ["0x16", "0x03", "0x03", "0x00", "0x00"],
  });
  assert.deepEqual(item("hello", "duplicate"), { to: "duplicate", path: "tcp.duplicate.enabled", value: true });
  assert.deepEqual(item("quic", "udp_fake", (c) => (c.udp.mode = "off")), { to: "udp_fake", path: "udp.mode", value: "fake" });
});

void test("an unmatched SYN gets no SYN fakes and no duplication", () => {
  assert.deepEqual(names("handshake", undefined, { syn_matched: false }), []);
  assert.deepEqual(names("hello", undefined, { syn_matched: false }).includes("duplicate"), false);
});

void test("the MD5 SYN is offered only with the fake SYN or a split method", () => {
  const none = (c: ReturnType<typeof factory>) => (c.fragmentation.strategy = "none");
  assert.deepEqual(names("handshake", none), ["syn_fake"]);
  assert.deepEqual(names("handshake", (c) => (none(c), (c.fragmentation.strategy_pool = ["tcp"]))), ["syn_fake", "syn_md5"]);
  assert.deepEqual(names("handshake", (c) => (none(c), (c.tcp.syn_fake = true))), ["syn_md5"]);
});

void test("decoys and overlapping fakes follow the method that is drawn", () => {
  assert.deepEqual(names("hello", undefined, { strategy: "disorder" }), ["desync", "window", "shadow", "post_desync", "duplicate"]);
  assert.deepEqual(names("hello", undefined, { strategy: "tcp" }), ["desync", "window", "post_desync", "duplicate"]);
});

void test("an overlapping fake is not offered when the piece sent first is always too short for it", () => {
  const sent = (...lens: number[]) => ({ hello: lens.map((len) => ({ ...pkt("segment"), len })) });
  const middle = (c: ReturnType<typeof factory>) => (c.fragmentation.combo.shuffle_mode = "middle");
  const has = (change: Parameters<typeof offered>[1], view?: Parameters<typeof offered>[2]) =>
    names("hello", change, view).includes("shadow");
  assert.equal(has(middle, sent(1, 90, 200)), false);
  assert.equal(has(middle, sent(4, 90)), false);
  assert.equal(has(middle, sent(5, 90)), true);
  assert.equal(has(middle, sent(200, 1)), true);
  assert.equal(has(undefined, sent(1, 90, 200)), true);
  assert.equal(has((c) => (middle(c), (c.fragmentation.combo.fake_per_segment = true)), sent(1, 90)), true);
  assert.equal(has((c) => (middle(c), (c.fragmentation.seq_overlap_length = 4)), sent(1, 90)), true);
  assert.equal(has((c) => (middle(c), (c.fragmentation.seq_overlap_length = 3)), sent(1, 90)), false);
  const disorder = (...lens: number[]) => ({ ...sent(...lens), strategy: "disorder" });
  const inOrder = (c: ReturnType<typeof factory>) => (c.fragmentation.disorder.shuffle_mode = "none");
  assert.equal(has(inOrder, disorder(1, 90)), false);
  assert.equal(has((c) => (inOrder(c), (c.fragmentation.seq_overlap_length = 4)), disorder(1, 90)), false);
  assert.equal(has(inOrder, disorder(5, 90)), true);
  assert.equal(has((c) => (inOrder(c), (c.fragmentation.disorder.fake_per_segment = true)), disorder(1, 90)), true);
  assert.equal(has(middle, disorder(1, 90)), true);
  assert.equal(has(middle), true);
});

void test("duplication or a port filter leaves nothing to add over TCP, and QUIC keeps its own item", () => {
  const dup = (c: ReturnType<typeof factory>) => ((c.tcp.duplicate.enabled = true), (c.udp.mode = "off"));
  assert.deepEqual(names("handshake", dup), []);
  assert.deepEqual(names("hello", dup), []);
  assert.deepEqual(names("quic", dup), ["udp_fake"]);
  const off = (c: ReturnType<typeof factory>) => (c.udp.mode = "off");
  assert.deepEqual(names("hello", off, { port_filter: true }), []);
  assert.deepEqual(names("quic", off, { port_filter: true }), ["udp_fake"]);
});

void test("QUIC offers fakes only while its action is off", () => {
  for (const mode of ["fake", "drop", "reject", "coalesce"])
    assert.deepEqual(names("quic", (c) => (c.udp.mode = mode)), [], mode);
  assert.deepEqual(names("quic", (c) => (c.udp.mode = "off")), ["udp_fake"]);
});

void test("the duplication panel opens with duplication on or off", () => {
  assert.deepEqual(panelSections("duplicate", "", tcp(0)), ["duplicate"]);
});

void test("QUIC offers fakes only when the set takes the Initial", () => {
  const off = (c: ReturnType<typeof factory>) => (c.udp.mode = "off");
  for (const match of ["domain", "address", "port"])
    assert.deepEqual(names("quic", off, { quic: { match } }), ["udp_fake"], match);
  for (const match of ["port_filter", "calls", "none"])
    assert.deepEqual(names("quic", off, { quic: { match } }), [], match);
  for (const route of ["routed", "blocked", "refused"])
    assert.deepEqual(names("quic", off, { quic: { match: "domain", route } }), [], route);
  for (const match of ["address", "port"])
    assert.deepEqual(names("quic", off, { blocking: true, quic: { match } }), [], `${match} in a set that blocks`);
});

void test("duplication is not offered next to WSSIZE, which a set cannot save with it", () => {
  assert.equal(names("hello", (c) => (c.tcp.wssize.enabled = true)).includes("duplicate"), false);
  assert.equal(names("hello", (c) => (c.tcp.wssize_reuse.enabled = true)).includes("duplicate"), false);
});

void test("the duplication panel marks the first ClientHello copy when opened from the menu", () => {
  const syn = [pkt("syn"), pkt("syn"), pkt("syn")];
  const hello = [pkt("hello"), pkt("hello"), pkt("hello")];
  const open = openPanel("duplicate", "", split("tcp"));
  assert.equal(markedRow(hello, open), 0);
  assert.equal(markedRow(syn, open), -1);
});

void test("a clicked copy is the one the duplication panel marks", () => {
  const syn = [pkt("syn"), pkt("syn"), pkt("syn")];
  const hello = [pkt("hello"), pkt("hello"), pkt("hello")];
  const open = openPanel("duplicate", "", split("tcp"), rowPick(syn, 1));
  assert.equal(markedRow(syn, open), 1);
  assert.equal(markedRow(hello, open), -1);
});

void test("the SYN, the two maps and the notes' settings open panels of their own", () => {
  assert.deepEqual(panelSections("syn", "", tcp(0)), ["dropSack", "wssize"]);
  assert.deepEqual(panelSections("hello_map", "combo", tcp(0)), ["method", "mutation"]);
  assert.deepEqual(panelSections("quic_map", "", tcp(0)), ["udpMode", "udpMatching", "udpPorts"]);
  assert.deepEqual(panelSections("tcp_ports", "", tcp(0)), ["tcpPorts"]);
  assert.deepEqual(panelSections("udp_ports", "", tcp(0)), ["udpPorts"]);
  assert.deepEqual(panelSections("udp_calls", "", tcp(0)), ["udpCalls"]);
  assert.deepEqual(panelSections("udp_matching", "", tcp(0)), ["udpMatching"]);
});

void test("the QUIC panel shows the UDP Port Filter only for a set that matches by port alone", () => {
  const targets = (t: Partial<B4SetConfig["targets"]>) => ({ ...tcp(0), targets: t }) as PanelCfg;
  const byPort = ["udpMode", "udpMatching", "udpPorts"];
  const byTarget = ["udpMode", "udpMatching"];
  assert.deepEqual(panelSections("quic_map", "", targets({})), byPort);
  assert.deepEqual(panelSections("quic_map", "", targets({ sni_domains: [], ip: [] })), byPort);
  assert.deepEqual(panelSections("quic_map", "", targets({ sni_domains: ["youtube.com"] })), byTarget);
  assert.deepEqual(panelSections("quic_map", "", targets({ geosite_categories: ["youtube"] })), byTarget);
  assert.deepEqual(panelSections("quic_map", "", targets({ ip: ["203.0.113.0/24"] })), byTarget);
  assert.deepEqual(panelSections("quic_map", "", targets({ geoip_categories: ["ru"] })), byTarget);
  assert.deepEqual(panelSections("quic_map", "", targets({ asns: ["13335"] })), byTarget);
  assert.deepEqual(panelSections("quic_map", "", targets({ use_collected_ips: true })), byTarget);
});

void test("an escalated QUIC Initial shows only Action Mode: escalation ignores the set's QUIC Matching and Port Filter", () => {
  for (const targets of [{}, { sni_domains: ["youtube.com"] }]) {
    const escalated = { ...tcp(0), targets, quicEscalated: true } as PanelCfg & { quicEscalated: boolean };
    assert.deepEqual(panelSections("quic_map", "", escalated), ["udpMode"]);
    assert.deepEqual(shownSections(openPanel("quic_map", "", escalated), escalated), ["udpMode"]);
  }
});

void test("the ClientHello panel stays open while its own split method changes", () => {
  const open = openPanel("hello_map", "none", split("none"));
  assert.deepEqual(shownSections(open, split("combo")), ["method", "mutation"]);
  assert.deepEqual(shownSections(open, split("combo", ["tls"])), ["method", "mutation"]);
  for (const to of ["syn", "quic_map", "udp_map", "tcp_ports", "udp_ports", "udp_calls", "udp_matching"] as const)
    assert.notDeepEqual(shownSections(openPanel(to, "none", split("none")), split("tls")), [], to);
  assert.deepEqual(shownSections(openPanel("segment", "tls", split("tls")), split("combo")), []);
});

const view = (v: Partial<GateView> = {}) =>
  ({ syn_matched: true, quic: { match: "domain" }, ...v }) as unknown as GateView;

void test("rows open the panel of what they draw only where its settings change the drawing", () => {
  assert.equal(rowTarget("syn", view()), "syn");
  assert.equal(rowTarget("syn", view({ syn_matched: false })), null);
  assert.equal(rowTarget("hello", view()), "hello_map");
  assert.equal(rowTarget("hello", view({ port_filter: true })), null);
  assert.equal(rowTarget("hello", view({ outside_tls_filter: true })), null);
  assert.equal(rowTarget("initial", view()), "quic_map");
  assert.equal(rowTarget("coalesced", view()), "quic_map");
  for (const match of ["port_filter", "calls", "none"])
    assert.equal(rowTarget("initial", view({ quic: { match } as SetPreview["quic"] })), null, match);
  assert.equal(rowTarget("initial", view({ quic: { match: "domain", route: "routed" } as SetPreview["quic"] })), null);
  assert.equal(rowTarget("segment", view()), "segment");
  assert.equal(rowTarget("udp_fake", view()), "udp_fake");
  assert.equal(
    rowTarget("udp_fake", view({ quic: { match: "domain", mode: "coalesce" } as SetPreview["quic"] })),
    "quic_map",
  );
});

void test("a row or cut is clickable only when its panel has settings", () => {
  assert.equal(rowPanel("segment", view(), "combo", split("combo")), "segment");
  assert.equal(rowPanel("segment", view(), "none", split("none")), null);
  assert.equal(rowPanel("syn", view({ syn_matched: false }), "tcp", split("tcp")), null);
  assert.equal(rowPanel("hello", view(), "tcp", split("tcp")), "hello_map");
  assert.equal(hasPanel("cut", "tls", split("tls")), true);
  for (const strategy of ["hybrid", "extsplit", "firstbyte"])
    assert.equal(hasPanel("cut", strategy, split(strategy)), false, strategy);
});

void test("All settings opens the editor tab that holds the panel's own fields", () => {
  assert.deepEqual(PANEL_HOME.segment, { tab: "tcp", sub: "splitting" });
  assert.deepEqual(PANEL_HOME.fragment, { tab: "udp" });
  assert.deepEqual(PANEL_HOME.fake_hello, { tab: "tcp", sub: "faking" });
  assert.deepEqual(PANEL_HOME.syn, { tab: "tcp", sub: "general" });
  assert.deepEqual(PANEL_HOME.hello_map, { tab: "tcp", sub: "splitting" });
  assert.deepEqual(PANEL_HOME.udp_map, { tab: "udp" });
});

void test("All settings of a First-Byte Desync piece opens General, where its only field is", () => {
  assert.deepEqual(panelSections("segment", "firstbyte", tcp(0)), ["segDelay"]);
  assert.deepEqual(panelHome({ to: "segment", strategy: "firstbyte" }), { tab: "tcp", sub: "general" });
  assert.deepEqual(panelHome({ to: "segment", strategy: "disorder" }), { tab: "tcp", sub: "splitting" });
  assert.deepEqual(panelHome({ to: "fake_hello", strategy: "firstbyte" }), { tab: "tcp", sub: "faking" });
});

void test("copies of duplicated packets open the duplication panel", () => {
  assert.equal(rowTarget("syn", view({ duplicate: 3 })), "duplicate");
  assert.equal(rowTarget("hello", view({ duplicate: 3 })), "duplicate");
  assert.equal(mapTarget("hello_map", view({ duplicate: 3 })), null);
});

void test("the maps open their panels under the same conditions as their rows", () => {
  assert.equal(mapTarget("hello_map", view()), "hello_map");
  assert.equal(mapTarget("hello_map", view({ port_filter: true })), null);
  assert.equal(mapTarget("quic_map", view()), "quic_map");
  assert.equal(mapTarget("quic_map", view({ quic: { match: "calls" } as SetPreview["quic"] })), null);
});

void test("a note links to the setting it explains", () => {
  const link = (key: string, v?: Partial<GateView>) => noteLink(key, view(v));
  assert.deepEqual(link("duplicate"), { to: "duplicate" });
  assert.deepEqual(link("mutated"), { to: "hello_map" });
  assert.deepEqual(link("untouched"), { to: "hello_map" });
  assert.deepEqual(link("wssizeTun"), { to: "syn" });
  for (const key of ["quicOff", "quicDrop", "quicReject"]) assert.deepEqual(link(key), { to: "quic_map" }, key);
  assert.deepEqual(link("tcpPortFilter"), { to: "tcp_ports" });
  assert.deepEqual(link("quicPortFilter"), { to: "udp_ports" });
  assert.deepEqual(link("quicCalls"), { to: "udp_calls" });
  assert.deepEqual(link("quicBlockPort", { blocking: true }), { to: "udp_matching" });
  for (const key of ["routed", "blocked", "quicRefused"])
    assert.deepEqual(link(key), { tab: "routing", sub: "traffic" }, key);
  assert.deepEqual(link("synNever"), { tab: "targets", sub: "domains" });
  assert.deepEqual(link("tcpBlockPort", { blocking: true }), { tab: "targets", sub: "domains" });
  assert.deepEqual(link("quicNone"), { tab: "targets", sub: "domains" });
  assert.deepEqual(link("tcpNone"), { tab: "targets", sub: "domains" });
  assert.deepEqual(link("tcpCalls"), { to: "udp_calls" });
});

void test("a note whose panel would change nothing in the drawing links nowhere", () => {
  assert.equal(noteLink("wssizeTun", view({ syn_matched: false })), null);
  assert.equal(noteLink("wssizeTun", view({ blocked: true })), null);
  assert.equal(noteLink("wssizeTun", view({ duplicate: 3 })), null);
  for (const key of ["truncated", "blockedLookups", "synNeverEscalated", "tlsFilter"])
    assert.equal(noteLink(key, view()), null, key);
});

void test("a ClientHello row marks itself in the ClientHello panel until the split replaces it", () => {
  const hello = [pkt("hello")];
  const open = openPanel("hello_map", "none", split("none"), rowPick(hello, 0));
  assert.equal(markedRow(hello, open), 0);
  assert.equal(markedRow([pkt("segment", 0, 5), pkt("segment", 5, 5)], open), -1);
  assert.equal(markedRow(hello, openPanel("hello_map", "none", split("none"))), -1);
});

void test("a set that blocks opens no QUIC panel, since Action Mode never applies to its QUIC", () => {
  const blocking = view({ blocking: true });
  assert.equal(rowTarget("initial", blocking), null);
  assert.equal(rowTarget("coalesced", blocking), null);
  assert.equal(mapTarget("quic_map", blocking), null);
  for (const key of ["quicOff", "quicDrop", "quicReject"]) assert.equal(noteLink(key, blocking), null, key);
  assert.equal(rowTarget("syn", view({ blocking: true, syn: [pkt("syn_fake"), pkt("syn")] })), "syn");
});

void test("a set that blocks opens only the panels of packets it still changes and offers no packet settings to add", () => {
  const blocking = view({ blocking: true });
  assert.equal(rowTarget("syn", blocking), null);
  assert.equal(rowTarget("syn", view({ blocking: true, syn: [pkt("syn_md5"), pkt("syn")] })), "syn");
  assert.equal(rowTarget("hello", blocking), null);
  assert.equal(mapTarget("hello_map", blocking), null);
  assert.equal(noteLink("untouched", blocking), null);
  assert.deepEqual(names("hello", undefined, { blocking: true }), []);
  assert.deepEqual(names("handshake", undefined, { blocking: true }), []);
  assert.notDeepEqual(names("hello"), []);
});

void test("the SYN panel leaves out WSSIZE while routing or duplication keeps it from working", () => {
  const syn = (mod: (c: PanelCfg) => void) => {
    const c = {
      tcp: { syn_ttl: 0, wssize: { enabled: false }, duplicate: { enabled: false } },
      fragmentation: { seq_overlap_length: 0 },
      routing: { enabled: false },
    } as unknown as PanelCfg;
    mod(c);
    return panelSections("syn", "", c);
  };
  assert.deepEqual(syn(() => {}), ["dropSack", "wssize"]);
  assert.deepEqual(syn((c) => (c.routing.enabled = true)), ["dropSack"]);
  assert.deepEqual(syn((c) => (c.tcp.duplicate!.enabled = true)), ["dropSack"]);
  assert.deepEqual(
    syn((c) => {
      c.routing.enabled = true;
      c.tcp.wssize!.enabled = true;
    }),
    ["dropSack", "wssize"],
  );
});

void test("the QUIC panel takes the name its map shows", () => {
  assert.equal(panelTitle("quic_map", false), "sets.packets.step.initial");
  assert.equal(panelTitle("quic_map", true), "sets.packets.step.coalesced");
  assert.equal(panelTitle("udp_fake", true), "sets.packets.step.udp_fake");
  assert.equal(panelTitle("udp_matching", false), "sets.udp.quicFilter");
  assert.equal(panelTitle("udp_map", false), "sets.packets.stage.udp");
  assert.equal(panelTitle("duplicate", false), "sets.tcp.general.packetDuplication");
});

type UdpCfg = PanelCfg & { udp: { filter_l7: string[] } };

const udpCfg = (filter_l7: string[] = [], mode = "", routing = mode !== "") =>
  ({ ...tcp(0), routing: { enabled: routing, mode }, udp: { filter_l7 } }) as unknown as UdpCfg;

const udpView = (udp: { match: string; route?: string; pass?: string }, v: Partial<GateView> = {}) =>
  view({ udp: udp as SetPreview["udp"], ...v });

void test("the datagram panel shows the settings that decide the datagram", () => {
  assert.deepEqual(panelSections("udp_map", "", udpCfg()), ["udpMode", "udpCalls", "udpPorts"]);
  assert.deepEqual(panelSections("udp_map", "", tcp(0)), ["udpMode", "udpCalls", "udpPorts"]);
  assert.deepEqual(panelSections("udp_map", "", udpCfg([" STUN "])), ["udpMode", "udpCalls"]);
  assert.deepEqual(panelSections("udp_map", "", udpCfg(["discord", "stun"])), ["udpMode", "udpCalls"]);
  assert.deepEqual(panelSections("udp_map", "", udpCfg([], "block")), ["udpCalls", "udpPorts"]);
  assert.deepEqual(panelSections("udp_map", "", udpCfg(["stun"], "block")), ["udpCalls"]);
  assert.deepEqual(panelSections("udp_map", "", udpCfg([], "block", false)), ["udpMode", "udpCalls", "udpPorts"]);
  assert.deepEqual(panelSections("udp_map", "", udpCfg([], "proxy")), ["udpMode", "udpCalls", "udpPorts"]);
  const portRouted = {
    ...udpCfg(),
    routing: { enabled: true, mode: "proxy", upstream: { udp: true } },
    targets: { source_ips: ["192.168.1.20"] },
    udp: { filter_l7: [], dport_filter: "5000" },
  } as unknown as UdpCfg;
  assert.deepEqual(panelSections("udp_map", "", portRouted), ["udpMode", "udpCalls", "udpPorts"]);
  assert.equal(mapTarget("udp_map", udpView({ match: "port", route: "routed" })), null);
  assert.deepEqual(shownSections(openPanel("udp_map", "", udpCfg(["stun"])), udpCfg(["stun"])), ["udpMode", "udpCalls"]);
});

void test("the datagram row and its map open the datagram panel while the set takes the datagram", () => {
  for (const match of ["port", "address", "learned", "calls"]) {
    assert.equal(rowTarget("datagram", udpView({ match })), "udp_map", match);
    assert.equal(mapTarget("udp_map", udpView({ match })), "udp_map", match);
  }
  for (const pass of ["calls_pass", "calls_other", "calls_no_ports", "calls_dns_port", "block_port"])
    assert.equal(mapTarget("udp_map", udpView({ match: "port", pass })), "udp_map", pass);
  assert.equal(rowTarget("datagram", udpView({ match: "none" })), null);
  assert.equal(mapTarget("udp_map", udpView({ match: "none" })), null);
  for (const route of ["routed", "blocked", "refused"]) {
    assert.equal(rowTarget("datagram", udpView({ match: "port", route })), null, route);
    assert.equal(mapTarget("udp_map", udpView({ match: "port", route })), null, route);
  }
  assert.equal(mapTarget("udp_map", view()), null);
  assert.equal(rowTarget("udp_fake", udpView({ match: "port" })), "udp_fake");
});

void test("a set that blocks still opens the datagram panel, where Calls and the Port Filter decide the datagram", () => {
  const blocking = udpView({ match: "port", pass: "block_port" }, { blocking: true });
  assert.equal(rowTarget("datagram", blocking), "udp_map");
  assert.equal(mapTarget("udp_map", blocking), "udp_map");
  assert.deepEqual(noteLink("udpCallsPass", udpView({ match: "address", pass: "calls_pass" }, { blocking: true })), {
    to: "udp_map",
  });
  assert.equal(mapTarget("quic_map", blocking), null);
});

void test("a datagram note links to the setting it explains", () => {
  const taken = udpView({ match: "port" });
  for (const key of ["udpCallsPass", "udpCallsOther", "udpOff", "udpDrop", "udpReject", "udpCoalesce", "udpCallFirst"]) {
    assert.deepEqual(noteLink(key, taken), { to: "udp_map" }, key);
    assert.equal(noteLink(key, udpView({ match: "none" })), null, `${key} for a datagram the set does not take`);
  }
  assert.deepEqual(noteLink("udpCallsNoPorts", udpView({ match: "calls", pass: "calls_no_ports" })), { to: "udp_calls" });
  assert.deepEqual(noteLink("udpCallsNoPorts", view()), { to: "udp_calls" });
  assert.deepEqual(noteLink("udpCallsDnsPort", udpView({ match: "calls", pass: "calls_dns_port" })), { to: "udp_calls" });
  assert.deepEqual(noteLink("udpRefused", udpView({ match: "learned", route: "refused" })), {
    tab: "routing",
    sub: "traffic",
  });
  for (const key of ["udpBlockPort", "udpDomainOnly"])
    assert.deepEqual(noteLink(key, udpView({ match: "none" })), { tab: "targets", sub: "domains" }, key);
});

void test("the datagram offers fakes only while its action is off and the set takes it", () => {
  const off = (c: ReturnType<typeof factory>) => (c.udp.mode = "off");
  assert.deepEqual(offered("udp", off, { udp: { match: "port" } }), [
    { to: "udp_fake", path: "udp.mode", value: "fake", note: "udp_fake_datagram" },
  ]);
  for (const match of ["address", "learned", "calls"])
    assert.deepEqual(names("udp", off, { udp: { match } }), ["udp_fake"], match);
  for (const mode of ["fake", "drop", "reject", "coalesce"])
    assert.deepEqual(names("udp", (c) => (c.udp.mode = mode), { udp: { match: "port" } }), [], mode);
  assert.deepEqual(names("udp", off, { udp: { match: "none" } }), []);
  for (const route of ["routed", "blocked"]) assert.deepEqual(names("udp", off, { udp: { match: "port", route } }), [], route);
  for (const pass of ["calls_pass", "calls_other", "calls_no_ports", "calls_dns_port", "block_port"])
    assert.deepEqual(names("udp", off, { udp: { match: "port", pass } }), [], pass);
  assert.deepEqual(names("udp", off, { blocking: true, udp: { match: "learned" } }), []);
  assert.deepEqual(names("udp", off), []);
  assert.deepEqual(names("quic", off, { udp: { match: "port" } }), ["udp_fake"]);
  assert.equal(offered("quic", off)[0].note, undefined);
});

void test("only the list the panel was opened from marks its row", () => {
  const quicRows = [pkt("udp_fake"), pkt("udp_fake"), pkt("fragment", 0, 152), pkt("fragment", 152, 1048)];
  const udpRows = [pkt("udp_fake"), pkt("udp_fake"), pkt("datagram", 0, 64)];
  const fromUdp = openPanel("udp_fake", "", split("tcp"), { nth: 0, stage: "udp" });
  assert.equal(markedRow(udpRows, fromUdp, "udp"), 0);
  assert.equal(markedRow(quicRows, fromUdp, "quic"), -1);
  const fromQuic = openPanel("udp_fake", "", split("tcp"), { ...rowPick(quicRows, 1), stage: "quic" });
  assert.equal(markedRow(quicRows, fromQuic, "quic"), 1);
  assert.equal(markedRow(udpRows, fromQuic, "udp"), -1);
  const datagram = openPanel("udp_map", "", split("tcp"), { ...rowPick(udpRows, 2), stage: "udp" });
  assert.equal(markedRow(udpRows, datagram, "udp"), 2);
  assert.equal(markedRow(quicRows, datagram, "quic"), -1);
  const fromNote = openPanel("fragment", "", split("tcp"));
  assert.equal(markedRow(quicRows, fromNote, "quic"), 2);
  assert.equal(markedRow(udpRows, openPanel("udp_map", "", split("tcp")), "udp"), -1);
  assert.equal(markedRow(udpRows, fromUdp), 0);
});

void test("every panel section opens from some row", () => {
  const every: Record<PanelSection, true> = {
    fakeSni: true,
    fakePayload: true,
    fakeTtl: true,
    synFake: true,
    desync: true,
    postDesync: true,
    window: true,
    segDelay: true,
    reverseOrder: true,
    comboCuts: true,
    comboDecoy: true,
    comboOrder: true,
    comboTiming: true,
    comboFakes: true,
    disorderCuts: true,
    disorderOrder: true,
    disorderTiming: true,
    disorderFakes: true,
    tcpIpCuts: true,
    tlsCut: true,
    oobCut: true,
    udpFake: true,
    udpDelay: true,
    udpOrder: true,
    duplicate: true,
    wssize: true,
    dropSack: true,
    method: true,
    mutation: true,
    udpMode: true,
    tcpPorts: true,
    udpPorts: true,
    udpCalls: true,
    udpMatching: true,
  };
  const strategies = ["combo", "disorder", "tcp", "ip", "tls", "oob", "firstbyte", "extsplit", "hybrid", "none"];
  const opened = new Set(
    (Object.keys(PANEL_HOME) as PanelTarget[]).flatMap((to) =>
      strategies.flatMap((strategy) => [tcp(0), tcp(7, 4)].flatMap((config) => panelSections(to, strategy, config))),
    ),
  );
  assert.deepEqual([...opened].sort(), Object.keys(every).sort());
});
