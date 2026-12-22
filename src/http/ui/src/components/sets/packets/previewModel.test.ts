import { test } from "node:test";
import assert from "node:assert/strict";
import type { PreviewPacket, PreviewQuic, PreviewUdp, SetPreview } from "../../../models/setPreview";
import type { B4SetConfig } from "../../../models/config";
import { beforeStream, blocksLookups, clearLabels, cutPoints, formatDuration, linearScale, mapBlocks, nameBytes, noTcpNote, packetGroups, packetSpan, pieceLetters, quicNote, quicNotes, readableScale, realBytes, serverView, takenNote, tcpNotes, timelineGaps, udpNote, udpNotes, udpPayloadCut, udpPayloadKey, wssizeRewrites } from "./previewModel";

const pkt = (over: Partial<PreviewPacket>): PreviewPacket => ({
  at_us: 0,
  step: "segment",
  fake: false,
  flags: ["ACK"],
  seq: 0,
  len: 0,
  ttl: 64,
  window: 502,
  scale: -1,
  ...over,
});

const quic = (over: Partial<PreviewQuic>): PreviewQuic => ({
  len: 1200,
  sni_start: 146,
  sni_end: 157,
  layout: null,
  mode: "fake",
  match: "domain",
  packets: null,
  ...over,
});

const udp = (over: Partial<PreviewUdp>): PreviewUdp => ({
  sample: "game",
  port: 5000,
  len: 64,
  layout: null,
  mode: "fake",
  match: "port",
  packets: null,
  ...over,
});

const preview = (over: Partial<SetPreview>): SetPreview => ({
  domain: "www.youtube.com",
  hello_len: 517,
  real_len: 517,
  sni_start: 0,
  sni_end: 0,
  layout: null,
  strategy: "combo",
  syn_match: "known",
  syn_matched: true,
  syn: null,
  hello: null,
  ...over,
});

const STUN_FIELDS = [
  { name: "stun_type", start: 0, end: 2 },
  { name: "stun_length", start: 2, end: 4 },
  { name: "magic_cookie", start: 4, end: 8 },
  { name: "transaction_id", start: 8, end: 20 },
];

void test("a segment inside the hello maps to its share of the width", () => {
  assert.deepEqual(packetSpan(pkt({ seq: 100, len: 50 }), linearScale(200)), {
    left: 50,
    width: 25,
    pattern: 0,
    outside: false,
    clippedLeft: false,
    clippedRight: false,
  });
});

void test("a fake before the stream is drawn outside it", () => {
  const span = packetSpan(pkt({ seq: -10000, len: 1235, fake: true }), linearScale(663));
  assert.equal(span?.outside, true);
});

void test("a fake longer than the hello is clipped at the right edge", () => {
  const span = packetSpan(pkt({ seq: 0, len: 1235, fake: true }), linearScale(663));
  assert.equal(span?.width, 100);
  assert.equal(span?.clippedRight, true);
});

void test("an overlap segment starts before the stream and is clipped on the left", () => {
  const span = packetSpan(pkt({ seq: -8, len: 20 }), linearScale(100));
  assert.equal(span?.left, 0);
  assert.equal(span?.width, 12);
  assert.equal(span?.clippedLeft, true);
});

void test("a header-only packet is a tick at its sequence number", () => {
  assert.equal(packetSpan(pkt({ seq: 663, len: 0 }), linearScale(663))?.left, 100);
  assert.equal(packetSpan(pkt({ seq: -10000, len: 0 }), linearScale(663))?.outside, true);
  assert.equal(packetSpan(pkt({ seq: -10000, len: 0 }), linearScale(663))?.left, 0);
  assert.equal(packetSpan(pkt({ seq: 100000, len: 0 }), linearScale(663))?.left, 100);
});

const HELLO_FIELDS = [
  { name: "record_header", start: 0, end: 5 },
  { name: "handshake_header", start: 5, end: 9 },
  { name: "random", start: 9, end: 41 },
  { name: "server_name", start: 41, end: 61 },
  { name: "key_share", start: 61, end: 600 },
];

void test("the readable scale runs from 0 to 1 and never goes back", () => {
  const scale = readableScale(600, HELLO_FIELDS, [1, 2, 300], [50, 61]);
  assert.equal(scale.at(0), 0);
  assert.equal(scale.at(600), 1);
  assert.equal(scale.at(-10000), 0);
  assert.equal(scale.at(100000), 1);
  for (let n = 1; n <= 600; n++) assert.ok(scale.at(n) > scale.at(n - 1), `byte ${n}`);
});

void test("the readable scale widens small fields and keeps large ones larger", () => {
  const scale = readableScale(600, HELLO_FIELDS, []);
  const share = (from: number, to: number) => scale.at(to) - scale.at(from);
  assert.ok(share(0, 5) > (5 / 600) * 4);
  assert.ok(share(61, 600) > share(9, 41));
  assert.ok(share(61, 600) < 539 / 600);
});

void test("the readable scale keeps cuts one byte apart visibly apart", () => {
  const scale = readableScale(600, HELLO_FIELDS, [1, 2]);
  assert.ok(scale.at(2) - scale.at(1) > (1 / 600) * 10);
});

void test("the readable scale gives the host name extra room", () => {
  const plain = readableScale(600, HELLO_FIELDS, []);
  const stressed = readableScale(600, HELLO_FIELDS, [], [45, 61]);
  assert.ok(stressed.at(61) - stressed.at(45) > plain.at(61) - plain.at(45));
});

void test("the readable scale without a layout still covers the bytes", () => {
  const scale = readableScale(100, [], [40]);
  assert.equal(scale.at(100), 1);
  assert.ok(scale.at(40) > 0 && scale.at(40) < 1);
  assert.equal(readableScale(0, HELLO_FIELDS, []).at(10), 0);
});

const NEEDS: Record<string, number> = { header: 45, random: 45, server_name: 20, sni: 74, key_share: 62 };

void test("the readable scale makes room for every label it can afford", () => {
  const room = { width: 300, need: (b: { name: string }) => NEEDS[b.name] };
  const plain = readableScale(600, HELLO_FIELDS, [], [50, 61]);
  const scale = readableScale(600, HELLO_FIELDS, [], [50, 61], room);
  const px = (s: typeof scale, from: number, to: number) => (s.at(to) - s.at(from)) * 300;
  assert.ok(px(plain, 0, 9) < 45);
  for (const [from, to, need] of [[0, 9, 45], [9, 41, 45], [41, 50, 20], [50, 61, 74], [61, 600, 62]])
    assert.ok(px(scale, from, to) >= need - 0.01, `${from}-${to}`);
  assert.ok(px(scale, 61, 600) >= px(plain, 61, 600) / 2);
  assert.equal(scale.at(600), 1);
});

void test("the readable scale skips a label that would squeeze the rest too far", () => {
  const room = { width: 300, need: (b: { name: string }) => (b.name === "header" ? 250 : NEEDS[b.name]) };
  const plain = readableScale(600, HELLO_FIELDS, []);
  const scale = readableScale(600, HELLO_FIELDS, [], undefined, room);
  assert.ok((scale.at(9) - scale.at(0)) * 300 < 250);
  assert.ok(scale.at(600) - scale.at(61) >= (plain.at(600) - plain.at(61)) / 2);
});

void test("the overlap stripe ends where the real bytes start on the shared scale", () => {
  const scale = readableScale(600, HELLO_FIELDS, [130]);
  const span = packetSpan(pkt({ seq: 100, len: 100, overlap: 30 }), scale);
  assert.ok(span);
  const stripeEnd = span.left + (span.pattern / 100) * span.width;
  assert.ok(Math.abs(stripeEnd - scale.at(130) * 100) < 1e-9);
});

void test("overlap bytes before the stream leave no stripe on the visible part", () => {
  const span = packetSpan(pkt({ seq: -10, len: 110, overlap: 10 }), linearScale(100));
  assert.equal(span?.pattern, 0);
  assert.equal(packetSpan(pkt({ seq: -10, len: 110, overlap: 15 }), linearScale(100))?.pattern, 5);
});

void test("a host name too long for its letters still gets room for the short label", () => {
  const room = {
    width: 250,
    need: (b: { name: string }, short?: boolean) => (b.name === "sni" ? (short ? 60 : 260) : (NEEDS[b.name] ?? 60)),
  };
  const px = (s: ReturnType<typeof readableScale>) => (s.at(61) - s.at(50)) * 250;
  assert.ok(px(readableScale(600, HELLO_FIELDS, [], [50, 61])) < 60);
  assert.ok(px(readableScale(600, HELLO_FIELDS, [], [50, 61], room)) >= 60 - 0.01);
  const wide = { width: 300, need: (b: { name: string }, short?: boolean) => (short ? 20 : NEEDS[b.name]) };
  const scale = readableScale(600, HELLO_FIELDS, [], [50, 61], wide);
  assert.ok((scale.at(61) - scale.at(50)) * 300 >= NEEDS.sni - 0.01);
});

void test("a host name too long for the track never pushes the scale backwards", () => {
  const room = { width: 250, need: (b: { name: string }) => (b.name === "sni" ? 260 : NEEDS[b.name] ?? 60) };
  const plain = readableScale(600, HELLO_FIELDS, [1, 120], [50, 61]);
  const scale = readableScale(600, HELLO_FIELDS, [1, 120], [50, 61], room);
  for (let n = 1; n <= 600; n++) assert.ok(scale.at(n) > scale.at(n - 1), `byte ${n}`);
  assert.ok(scale.at(9) - scale.at(0) >= (plain.at(9) - plain.at(0)) / 2);
  assert.ok((scale.at(61) - scale.at(50)) * 250 < 260);
});

void test("cut points come from the real segments, past their overlap bytes", () => {
  const packets = [
    pkt({ step: "fake_hello", fake: true, seq: -10000, len: 1235 }),
    pkt({ seq: 132, len: 531 }),
    pkt({ seq: 0, len: 1 }),
    pkt({ seq: 109, len: 23, overlap: 8 }),
    pkt({ step: "shadow", fake: true, seq: 1, len: 115 }),
    pkt({ seq: 1, len: 116 }),
  ];
  assert.deepEqual(cutPoints(packets), [1, 117, 132]);
});

void test("a QUIC Initial is cut where its tail fragment starts, whichever is sent first", () => {
  const packets = [
    pkt({ step: "udp_fake", fake: true, flags: null, seq: 0, len: 64 }),
    pkt({ step: "fragment", flags: null, seq: 152, len: 1048, fragment: true, frag_offset: 160 }),
    pkt({ step: "fragment", flags: null, seq: 0, len: 152, fragment: true }),
  ];
  assert.deepEqual(cutPoints(packets), [152]);
});

void test("durations pick a readable unit", () => {
  assert.deepEqual(formatDuration(40), { value: "40", unit: "us" });
  assert.deepEqual(formatDuration(30_190), { value: "30.2", unit: "ms" });
  assert.deepEqual(formatDuration(250_000), { value: "250", unit: "ms" });
  assert.deepEqual(formatDuration(2_500_000), { value: "2.50", unit: "s" });
});

void test("the record, handshake and version headers merge into one block", () => {
  const blocks = mapBlocks([
    { name: "record_header", start: 0, end: 5 },
    { name: "handshake_header", start: 5, end: 9 },
    { name: "version", start: 9, end: 11 },
    { name: "random", start: 11, end: 43 },
    { name: "server_name", start: 120, end: 144 },
  ]);
  assert.deepEqual(blocks, [
    { name: "header", start: 0, end: 11 },
    { name: "random", start: 11, end: 43 },
    { name: "server_name", start: 120, end: 144 },
  ]);
});

void test("the host name is a block of its own after the extension's header", () => {
  const field = [{ name: "server_name", start: 116, end: 136 }];
  assert.deepEqual(mapBlocks(field, [125, 136]), [
    { name: "server_name", start: 116, end: 125, quiet: true },
    { name: "sni", start: 125, end: 136 },
  ]);
  assert.deepEqual(mapBlocks([{ name: "server_name", start: 116, end: 140 }], [125, 136]).at(-1), {
    name: "server_name",
    start: 136,
    end: 140,
    quiet: true,
  });
  assert.deepEqual(mapBlocks(field, [0, 0]), field);
  assert.deepEqual(mapBlocks([{ name: "crypto_frame", start: 100, end: 160 }], [125, 136]).length, 1);
});

void test("the server_name extensions a mutation adds are as quiet as the one with the host name", () => {
  const added = { name: "server_name", start: 200, end: 215 };
  const fields = [{ name: "server_name", start: 116, end: 136 }, { name: "key_share", start: 136, end: 200 }, added];
  assert.deepEqual(mapBlocks(fields, [125, 136]).slice(2), [
    { name: "key_share", start: 136, end: 200 },
    { ...added, quiet: true },
  ]);
  assert.deepEqual(mapBlocks(fields, [0, 0]), fields);
  assert.deepEqual(mapBlocks(fields), fields);
});

void test("every byte of the host name takes the same width, with cuts inside it too", () => {
  const scale = readableScale(600, HELLO_FIELDS, [55, 56], [50, 61]);
  const step = scale.at(51) - scale.at(50);
  for (let n = 51; n < 61; n++) assert.ok(Math.abs(scale.at(n + 1) - scale.at(n) - step) < 1e-9, `byte ${n}`);
});

void test("the bytes before the host name take no more room than their size gives them", () => {
  const needs: Record<string, number> = { header: 45, random: 45, sni: 74, key_share: 62 };
  const width = 300;
  const px = (need: number) => {
    const room = { width, need: (b: { name: string }) => needs[b.name] ?? need };
    const scale = readableScale(600, HELLO_FIELDS, [], [50, 61], room);
    assert.ok((scale.at(61) - scale.at(50)) * width >= needs.sni - 0.01);
    return (scale.at(50) - scale.at(41)) * width;
  };
  assert.ok(px(0) > 0);
  assert.ok(px(0) < 20 && px(40) >= 40 - 0.01);
});

void test("a number is left out only where it would run into the one before it", () => {
  const at = (...xs: number[]) => [...clearLabels(xs.map((x) => ({ x, px: 6 })), 1).keys()];
  assert.deepEqual(at(1, 200, 300), [0, 1, 2]);
  assert.deepEqual(at(1, 8, 12, 16), [0, 1, 3]);
  assert.deepEqual(at(), []);
});

void test("a cut number slides off the one before it, by half its width at most", () => {
  const at = (...xs: number[]) => [...clearLabels(xs.map((x) => ({ x, px: 18 })), 4, 0.5)];
  assert.deepEqual(at(100, 200), [[0, 0], [1, 0]]);
  assert.deepEqual(at(100, 116, 150), [[0, 0], [1, 6], [2, 0]]);
  assert.deepEqual(at(100, 116, 140), [[0, 0], [1, 6], [2, 4]]);
  assert.deepEqual(at(100, 104, 130), [[0, 0], [2, 0]]);
});

void test("a cut number that would slide closer to the next cut is left out", () => {
  const at = (...xs: number[]) => [...clearLabels(xs.map((x) => ({ x, px: 18 })), 4, 0.5)];
  assert.deepEqual(at(100, 116, 126), [[0, 0], [2, 0]]);
  assert.deepEqual(at(100, 116, 128), [[0, 0], [1, 6]]);
  assert.deepEqual(at(0, 0, 0), [[0, 0]]);
});

const NAME = { start: 125, text: "youtube.com" };

void test("a piece shows the letters of the host name it carries, at the bytes they take", () => {
  assert.deepEqual(pieceLetters(pkt({ seq: 0, len: 130 }), NAME), { start: 125, text: "youtu" });
  assert.deepEqual(pieceLetters(pkt({ seq: 130, len: 533 }), NAME), { start: 130, text: "be.com" });
  assert.deepEqual(pieceLetters(pkt({ step: "hello", seq: 0, len: 663 }), NAME), NAME);
  assert.deepEqual(pieceLetters(pkt({ seq: 127, len: 2 }), NAME), { start: 127, text: "ut" });
  assert.equal(pieceLetters(pkt({ seq: 0, len: 125 }), NAME), undefined);
  assert.equal(pieceLetters(pkt({ seq: 136, len: 500 }), NAME), undefined);
  assert.equal(pieceLetters(pkt({ seq: 0, len: 120 }), NAME), undefined);
});

void test("overlap bytes and fakes show no letters", () => {
  assert.deepEqual(pieceLetters(pkt({ seq: 122, len: 541, overlap: 8 }), NAME), { start: 130, text: "be.com" });
  assert.equal(pieceLetters(pkt({ seq: 100, len: 30, overlap: 30 }), NAME), undefined);
  assert.equal(pieceLetters(pkt({ step: "decoy", fake: true, seq: 0, len: 663 }), NAME), undefined);
  assert.equal(pieceLetters(pkt({ step: "udp_fake", fake: true, seq: 0, len: 663 }), NAME), undefined);
  assert.equal(pieceLetters(pkt({ fake: true, seq: 0, len: 663 }), NAME), undefined);
  assert.equal(pieceLetters(pkt({ seq: 0, len: 663 })), undefined);
});

void test("IP fragments, a whole Initial and a coalesced datagram show the letters they carry", () => {
  const name = { start: 146, text: "www.youtube.com" };
  const tail = pkt({ step: "fragment", fragment: true, frag_offset: 160, seq: 152, len: 1048 });
  const head = pkt({ step: "fragment", fragment: true, seq: 0, len: 152 });
  assert.deepEqual([tail, head].map((p) => pieceLetters(p, name)?.text), ["utube.com", "www.yo"]);
  const short = { start: 146, text: "meduza.io" };
  const cut = [pkt({ step: "fragment", fragment: true, seq: 0, len: 144 }), pkt({ step: "fragment", fragment: true, seq: 144, len: 1056 })];
  assert.deepEqual(cut.map((p) => pieceLetters(p, short)?.text), [undefined, "meduza.io"]);
  for (const step of ["initial", "coalesced"] as const)
    assert.deepEqual(pieceLetters(pkt({ step, seq: 0, len: 1200 }), name), name);
  assert.deepEqual(pieceLetters(pkt({ fragment: true, seq: 0, len: 130 }), NAME), { start: 125, text: "youtu" });
});

void test("the letters of all pieces together spell the host name", () => {
  const pieces = [pkt({ seq: 0, len: 1 }), pkt({ seq: 1, len: 126 }), pkt({ seq: 127, len: 3 }), pkt({ seq: 130, len: 533 })];
  assert.equal(pieces.map((p) => pieceLetters(p, NAME)?.text ?? "").join(""), NAME.text);
});

void test("the host name's place comes with the name, for a fake from its first byte", () => {
  assert.deepEqual(nameBytes({ sni: "youtube.com", sni_start: 125 }), NAME);
  assert.deepEqual(nameBytes({ sni: "youtube.com" }), { start: 0, text: "youtube.com" });
  assert.equal(nameBytes({ sni_start: 125 }), undefined);
  assert.equal(nameBytes({ sni: "\u043f\u0440\u0438\u043c\u0435\u0440.\u0440\u0444", sni_start: 125 }), undefined);
});

void test("only a fake that ends before the stream has an old sequence number", () => {
  assert.equal(beforeStream(pkt({ seq: -10000, len: 663, fake: true })), true);
  assert.equal(beforeStream(pkt({ seq: -10000, len: 0, fake: true })), true);
  assert.equal(beforeStream(pkt({ seq: -8, len: 20, overlap: 8 })), false);
  assert.equal(beforeStream(pkt({ seq: 0, len: 663, fake: true })), false);
  assert.equal(beforeStream(pkt({ seq: 100000, len: 0, fake: true })), false);
});

void test("neighbours equal in every field share a row, any difference starts a new one", () => {
  const fake = pkt({ step: "udp_fake", fake: true, flags: null, seq: 0, len: 64, ttl: 7 });
  const frag = pkt({ step: "fragment", flags: null, seq: 0, len: 152, fragment: true });
  assert.deepEqual(packetGroups([fake, { ...fake }, { ...fake }, frag, { ...frag, seq: 152 }]), [
    { first: 0, count: 3 },
    { first: 3, count: 1 },
    { first: 4, count: 1 },
  ]);
  assert.equal(packetGroups([fake, { ...fake, at_us: 10_000 }]).length, 2);
  assert.equal(packetGroups([fake, { ...fake, sni: "a.com" }]).length, 2);
  assert.equal(packetGroups([fake, frag, fake]).length, 3);
  assert.deepEqual(packetGroups([]), []);
});

void test("another set's host is told apart from one this set would take as well", () => {
  const values = { host: "www.youtube.com", set: "Video" };
  const cases: [string, Partial<SetPreview>, "tcp" | "udp", unknown][] = [
    ["nobody", {}, "tcp", undefined],
    ["only this set lists it", { host_match: "none" }, "tcp", undefined],
    ["both list it", { taken_by: "Video" }, "tcp", { note: ["takenDrawn", values], drawn: true }],
    ["only the other set lists it", { taken_by: "Video", host_match: "none" }, "tcp", { note: ["taken", values], drawn: false }],
    ["this set leaves TCP 443 out", { taken_by: "Video", port_filter: true }, "tcp", { note: ["taken", values], drawn: false }],
    ["this set's TLS filter", { taken_by: "Video", outside_tls_filter: true }, "tcp", { note: ["taken", values], drawn: false }],
    ["an invalid host leaves the drawing of an empty one", { taken_by: "Video", host_match: "invalid" }, "tcp", { note: ["takenDrawn", values], drawn: true }],
    ...(["calls", "none"] as const).map((match): [string, Partial<SetPreview>, "udp", unknown] => [
      `this set takes no QUIC (${match})`,
      { quic_taken_by: "Video", quic: quic({ match }) },
      "udp",
      { note: ["taken", values], drawn: false },
    ]),
    ["TCP winner on the UDP side", { taken_by: "Video", quic: quic({}) }, "udp", undefined],
    ["both list it for QUIC", { quic_taken_by: "Video", quic: quic({}) }, "udp", { note: ["takenDrawn", values], drawn: true }],
    [
      "this set does not take the QUIC host",
      { quic_taken_by: "Video", quic_host_match: "quic_by_sni", quic: quic({}) },
      "udp",
      { note: ["taken", values], drawn: false },
    ],
    [
      "this set leaves UDP 443 out",
      { quic_taken_by: "Video", quic: quic({ match: "port_filter" }) },
      "udp",
      { note: ["taken", values], drawn: false },
    ],
  ];
  for (const [name, over, protocol, want] of cases) assert.deepEqual(takenNote(preview(over), protocol), want, name);
});

void test("the QUIC note follows what the engine drew", () => {
  const initial = [pkt({ step: "initial", len: 1200 })];
  const frags = [pkt({ step: "udp_fake", fake: true }), pkt({ step: "fragment", len: 144 }), pkt({ step: "fragment", seq: 144 })];
  const cases: [string, PreviewQuic, string | undefined][] = [
    ["no targets, fake", quic({ match: "none", packets: initial }), "quicNone"],
    ["no targets, drop", quic({ match: "none", mode: "drop", packets: initial }), "quicNone"],
    ["port match, drop, Initial drawn", quic({ match: "port", mode: "drop", packets: initial }), undefined],
    ["fragments", quic({ packets: frags }), undefined],
    ["drop", quic({ mode: "drop", packets: null }), "quicDrop"],
    ["reject", quic({ mode: "reject", packets: [] }), "quicReject"],
    ["off", quic({ mode: "off", packets: initial }), "quicOff"],
    ["coalesce", quic({ mode: "coalesce", packets: [pkt({ step: "coalesced" })] }), undefined],
    ["port filter", quic({ match: "port_filter", packets: initial }), "quicPortFilter"],
    ["calls", quic({ match: "calls", packets: initial }), "quicCalls"],
    ["refused", quic({ route: "refused" }), "quicRefused"],
    ["routed", quic({ route: "routed" }), "routed"],
    ["blocked", quic({ route: "blocked", mode: "drop" }), "blocked"],
  ];
  for (const [name, q, want] of cases) assert.equal(quicNote(q, false), want, name);
});

void test("a set that blocks says why its QUIC Initial passes, never naming Action Mode", () => {
  const initial = [pkt({ step: "initial" })];
  for (const mode of ["off", "fake", "drop", "reject", "coalesce"])
    assert.equal(quicNote(quic({ match: "port", mode, packets: initial }), true), "quicBlockPort", mode);
  assert.equal(quicNote(quic({ match: "port", route: "blocked" }), true), "blocked");
  assert.equal(quicNote(quic({ match: "port_filter", packets: initial }), true), "quicPortFilter");
  assert.equal(quicNote(quic({ match: "none", packets: initial }), true), "quicNone");
  assert.equal(quicNote(quic({ match: "address", mode: "off", packets: initial }), true), undefined);
});

void test("the QUIC fakes' payload is named after the setting's choice, a file by its name", () => {
  assert.equal(udpPayloadKey("", 0), "sets.udp.fakePayloadFileNone");
  assert.equal(udpPayloadKey(undefined, 0), "sets.udp.fakePayloadFileNone");
  assert.equal(udpPayloadKey("@quic_initial", 0), "sets.udp.fakePayloadFileAutoQuicOption");
  assert.equal(udpPayloadKey("@stun", 0), "sets.udp.fakePayloadFileAutoStunOption");
  assert.equal(udpPayloadKey("@preset:quic1", 0), "sets.udp.fakePayloadFilePreset1");
  assert.equal(udpPayloadKey("@preset:quic2", 0), "sets.udp.fakePayloadFilePreset2");
  assert.equal(udpPayloadKey("captures/quic_google.bin", 1200), undefined);
});

void test("the decoys of a coalesced Initial are STUN requests whatever payload the set names", () => {
  assert.equal(udpPayloadKey("@preset:quic1", 1200, "coalesce"), "sets.udp.fakePayloadFileAutoStunOption");
  const packets = [pkt({ step: "udp_fake", fake: true, len: 64 }), pkt({ step: "coalesced", len: 1290 })];
  assert.equal(udpPayloadCut({ mode: "coalesce", packets, fake_payload_len: 1200 }), undefined);
});

void test("a payload file that did not load is named like the default, which is what the fakes carry", () => {
  assert.equal(udpPayloadKey("captures/missing.bin", 0), "sets.udp.fakePayloadFileNone");
  assert.equal(udpPayloadKey("../etc/passwd", 0), "sets.udp.fakePayloadFileNone");
  assert.equal(udpPayloadKey("@preset:quic1", 0), "sets.udp.fakePayloadFilePreset1");
});

void test("the QUIC fakes say how much of a longer payload they carry", () => {
  const fakes = [pkt({ step: "udp_fake", fake: true, len: 64 }), pkt({ step: "udp_fake", fake: true, len: 64 }), pkt({ step: "initial", len: 1200 })];
  assert.deepEqual(udpPayloadCut(quic({ packets: fakes, fake_payload_len: 1200 })), { len: 64, count: 1200 });
  assert.equal(udpPayloadCut(quic({ packets: fakes, fake_payload_len: 64 })), undefined);
  assert.equal(udpPayloadCut(quic({ packets: fakes, fake_payload_len: 30 })), undefined);
  assert.equal(udpPayloadCut(quic({ packets: fakes })), undefined);
  assert.equal(udpPayloadCut(quic({ packets: [pkt({ step: "initial", len: 1200 })], fake_payload_len: 1200 })), undefined);
  assert.equal(udpPayloadCut(quic({ packets: null, fake_payload_len: 1200 })), undefined);
});

void test("the timeline spaces packets by the wait before them, on a log scale", () => {
  const gaps = timelineGaps([
    pkt({ at_us: 0 }),
    pkt({ at_us: 50 }),
    pkt({ at_us: 500 }),
    pkt({ at_us: 40_500 }),
    pkt({ at_us: 70_500 }),
    pkt({ at_us: 3_070_500 }),
  ]);
  assert.deepEqual(gaps.map((g) => g.us), [0, 50, 450, 40_000, 30_000, 3_000_000]);
  assert.deepEqual(gaps.map((g) => g.label), [false, false, false, true, true, true]);
  assert.equal(gaps[0].height, 0);
  assert.equal(gaps[1].height, 0);
  assert.ok(gaps[2].height > 0 && gaps[2].height < 14, `a sub-millisecond wait gets a little room: ${gaps[2].height}`);
  assert.ok(gaps[4].height < gaps[3].height && gaps[3].height < gaps[5].height, "a longer wait gets more room");
  assert.ok(gaps[5].height <= 44, "a long wait is capped");
});

void test("a leading wait and a long run of waits stay inside the budget", () => {
  assert.equal(timelineGaps([pkt({ at_us: 40_000 })])[0].label, true);
  const many = timelineGaps(Array.from({ length: 256 }, (_, i) => pkt({ at_us: i * 10_000 })));
  const sum = many.reduce((n, g) => n + g.height, 0);
  assert.ok(sum <= 330, `256 waits of 10 ms add ${sum} px`);
  assert.ok(many.slice(1).every((g) => !g.label), "squeezed waits drop their labels");
});

void test("the server row numbers the real pieces in the order they were sent", () => {
  const view = serverView(
    [
      pkt({ step: "fake_hello", fake: true, seq: -10000, len: 1235 }),
      pkt({ step: "decoy", fake: true, seq: 0, len: 678 }),
      pkt({ seq: 0, len: 1 }),
      pkt({ seq: 1, len: 115 }),
      pkt({ seq: 124, len: 8 }),
      pkt({ seq: 116, len: 8 }),
      pkt({ seq: 132, len: 531 }),
    ],
    663,
  );
  assert.ok(view);
  assert.deepEqual(
    view.runs.map((r) => [r.start, r.end, r.piece, r.contested]),
    [
      [0, 1, 1, false],
      [1, 116, 2, false],
      [116, 124, 4, false],
      [124, 132, 3, false],
      [132, 663, 5, false],
    ],
  );
  assert.deepEqual([view.pieces, view.received, view.missing, view.contested, view.inOrder], [5, 663, 0, 0, false]);
  assert.deepEqual(view.pieceOf, [0, 0, 1, 2, 3, 4, 5]);
});

void test("overlap bytes that arrive before the real ones are contested, earlier ones are not", () => {
  const reversed = serverView([pkt({ seq: 100, len: 100, overlap: 10 }), pkt({ seq: 0, len: 110 })], 200);
  assert.deepEqual(
    reversed?.runs.map((r) => [r.start, r.end, r.piece, r.contested]),
    [
      [0, 100, 2, false],
      [100, 110, 1, true],
      [110, 200, 1, false],
    ],
  );
  assert.deepEqual([reversed?.contested, reversed?.received, reversed?.missing], [10, 200, 0]);
  const neverReal = serverView([pkt({ seq: 0, len: 60, overlap: 10 }), pkt({ seq: 50, len: 50 })], 100);
  assert.deepEqual([neverReal?.contested, neverReal?.received, neverReal?.missing], [10, 90, 10]);
  const inOrder = serverView([pkt({ seq: 0, len: 110 }), pkt({ seq: 100, len: 100, overlap: 10 })], 200);
  assert.deepEqual([inOrder?.contested, inOrder?.received, inOrder?.pieces, inOrder?.inOrder], [0, 200, 2, true]);
  const behindStart = serverView([pkt({ seq: -5, len: 50, overlap: 5 }), pkt({ seq: 45, len: 55 })], 100);
  assert.deepEqual([behindStart?.contested, behindStart?.received, behindStart?.runs.length], [0, 100, 2]);
});

void test("the server row shows what is missing, ignores copies and has nothing without real data", () => {
  const half = serverView([pkt({ seq: 0, len: 50 }), pkt({ seq: 0, len: 50 })], 100);
  assert.deepEqual(half?.runs.map((r) => [r.start, r.end, r.piece]), [[0, 50, 1], [50, 100, 0]]);
  assert.deepEqual([half?.pieces, half?.missing, half?.pieceOf], [1, 50, [1, 0]]);
  assert.equal(serverView([pkt({ step: "decoy", fake: true, seq: 0, len: 100 })], 100), null);
  assert.equal(serverView([pkt({ step: "syn", flags: ["SYN"], len: 0 })], 0), null);
  const quic = serverView([pkt({ step: "fragment", seq: 144, len: 1056 }), pkt({ step: "fragment", seq: 0, len: 144 })], 1200);
  assert.deepEqual([quic?.pieces, quic?.inOrder, quic?.received], [2, false, 1200]);
});

void test("segments and fragments are named by their real bytes, leading overlap bytes left out", () => {
  assert.deepEqual(realBytes(pkt({ seq: 136, len: 523 })), [136, 658]);
  assert.deepEqual(realBytes(pkt({ seq: 117, len: 15, overlap: 8 })), [125, 131]);
  assert.deepEqual(realBytes(pkt({ seq: 0, len: 1 })), [0, 0]);
  assert.deepEqual(realBytes(pkt({ seq: -5, len: 50, overlap: 5 })), [0, 44]);
  assert.equal(realBytes(pkt({ seq: 10, len: 0 })), null);
  assert.deepEqual(realBytes(pkt({ step: "fragment", seq: 144, len: 1056, fragment: true, frag_offset: 152 })), [144, 1199]);
  assert.equal(realBytes(pkt({ step: "hello", seq: 0, len: 659 })), null);
  assert.equal(realBytes(pkt({ step: "initial", seq: 0, len: 1200 })), null);
});

void test("the TCP notes say why the connection looks the way it does", () => {
  const cases: [string, SetPreview & { blocking?: boolean }, boolean, boolean, unknown][] = [
    ["port filter", preview({ port_filter: true, untouched: true, syn_match: "never" }), false, false, [["tcpPortFilter"]]],
    ["port filter of a block set", preview({ port_filter: true, untouched: true }), true, true, [["tcpPortFilter"], ["blockedLookups"]]],
    ["blocked", preview({ blocked: true }), false, true, [["blocked"]]],
    ["blocked domain-only", preview({ blocked: true, syn_match: "never" }), false, true, [["blocked"]]],
    [
      "escalated from a domain-only set to a set that blocks",
      preview({ blocked: true, syn_match: "never", host_match: "escalated", escalated_from: "YouTube" }),
      false,
      false,
      [["blocked"]],
    ],
    ["domain only", preview({ syn_match: "never" }), false, false, [["synNever"]]],
    [
      "escalated from a domain-only set",
      preview({ syn_match: "never", host_match: "escalated", escalated_from: "YouTube" }),
      false,
      false,
      [["synNeverEscalated", { set: "YouTube" }]],
    ],
    [
      "escalated from a domain-only set to a routing set",
      preview({ syn_match: "never", host_match: "escalated", escalated_from: "YouTube", routed: true }),
      false,
      false,
      [["routed"]],
    ],
    ["window under TUN", preview({ tun: true }), true, false, [["wssizeTun"]]],
    ["window under TUN while routed", preview({ tun: true, routed: true }), true, false, [["routed"]]],
    ["duplicate", preview({ duplicate: 3 }), false, false, [["duplicate", { count: 3 }]]],
    ["mutated", preview({ real_len: 600 }), false, false, [["mutated", { count: 600 }]]],
    ["untouched", preview({ untouched: true, strategy: "" }), false, false, [["untouched"]]],
    [
      "untouched ClientHello of a set that blocks",
      { ...preview({ untouched: true, strategy: "" }), blocking: true },
      false,
      false,
      [["tcpBlockPort"]],
    ],
  ];
  for (const [name, p, wssize, blocks, want] of cases) assert.deepEqual(tcpNotes(p, wssize, blocks), want, name);
});

void test("a set that takes no TCP connections by itself says so", () => {
  type NoTcpSet = Parameters<typeof noTcpNote>[0];
  const set = (targets: object = {}, more: { tcp?: object; udp?: object; routing?: object } = {}) =>
    ({ targets, tcp: {}, udp: {}, ...more }) as unknown as NoTcpSet;
  const calls = { udp: { filter_l7: ["stun"], dport_filter: "50000-50100" } };
  assert.equal(noTcpNote(set()), "tcpNone");
  assert.equal(noTcpNote(set({}, { udp: { dport_filter: "443" } })), "tcpNone");
  assert.equal(noTcpNote(set({ source_devices: ["AA:BB:CC:DD:EE:FF"], source_ips: ["192.168.1.0/24"] })), "tcpNone");
  assert.equal(noTcpNote(set({}, calls)), "tcpCalls");
  assert.equal(noTcpNote(set(), true), undefined);
  assert.equal(noTcpNote(set({}, calls), true), undefined);
  assert.equal(noTcpNote(set({}, { tcp: { dport_filter: "443" } })), undefined);
  assert.equal(noTcpNote(set({}, { routing: { enabled: true, mode: "block" } })), undefined);
  for (const targets of [{ sni_domains: ["youtube.com"] }, { geosite_categories: ["youtube"] }, { ip: ["1.1.1.1"] }, { use_collected_ips: true }])
    assert.equal(noTcpNote(set(targets)), undefined, JSON.stringify(targets));
});

void test("drawn IP fragments carry a note about NAT, TCP segments do not", () => {
  const fragments = [
    pkt({ step: "segment", seq: 0, len: 168, fragment: true }),
    pkt({ step: "segment", seq: 148, len: 500, fragment: true, frag_offset: 168 }),
  ];
  assert.deepEqual(tcpNotes(preview({ hello: fragments }), false, false), [["ipFragments"]]);
  assert.deepEqual(tcpNotes(preview({ hello: [pkt({ step: "segment", seq: 0, len: 168 })] }), false, false), []);
  assert.deepEqual(quicNotes(quic({ packets: fragments }), false, false), [["ipFragments"]]);
  assert.deepEqual(quicNotes(quic({ packets: [pkt({ step: "initial", seq: 0, len: 1200 })] }), false, false), []);
});

void test("a block set that leaves UDP port 443 out still blocks its lookups", () => {
  assert.deepEqual(quicNotes(quic({ match: "port_filter" }), true, true), [["quicPortFilter"], ["blockedLookups"]]);
  assert.deepEqual(quicNotes(quic({ match: "port_filter" }), false, false), [["quicPortFilter"]]);
  assert.deepEqual(quicNotes(quic({ route: "blocked" }), true, true), [["blocked"]]);
  assert.deepEqual(quicNotes(quic({ truncated: true, packets: [] }), false, false), [["truncated", { count: 0 }]]);
});

void test("the DNS line goes under a block set's own domains only", () => {
  const set = (mode: string, sni: string[], geosite: string[] = [], enabled = true) =>
    ({ routing: { enabled, mode }, targets: { sni_domains: sni, geosite_categories: geosite } }) as unknown as Pick<
      B4SetConfig,
      "routing" | "targets"
    >;
  assert.equal(blocksLookups(set("block", ["youtube.com"])), true);
  assert.equal(blocksLookups(set("block", ["youtube.com"]), "invalid"), true);
  assert.equal(blocksLookups(set("block", [], ["youtube"])), true);
  assert.equal(blocksLookups(set("block", ["youtube.com"]), "none"), false);
  assert.equal(blocksLookups(set("block", ["youtube.com"]), "learned"), false);
  assert.equal(blocksLookups(set("block", [])), false);
  assert.equal(blocksLookups(set("block", ["youtube.com"], [], false)), false);
  assert.equal(blocksLookups(set("proxy", ["youtube.com"])), false);
});

void test("WSSIZE rewrites windows only in a set without Traffic Routing or duplication", () => {
  const set = (wssize: boolean, routing: boolean, duplicate: boolean) =>
    ({
      tcp: { wssize: { enabled: wssize }, duplicate: { enabled: duplicate } },
      routing: { enabled: routing, mode: "block" },
    }) as unknown as Pick<B4SetConfig, "tcp" | "routing">;
  assert.equal(wssizeRewrites(set(true, false, false)), true);
  assert.equal(wssizeRewrites(set(false, false, false)), false);
  assert.equal(wssizeRewrites(set(true, true, false)), false);
  assert.equal(wssizeRewrites(set(true, false, true)), false);
});

void test("the datagram note follows what the engine did with it", () => {
  const datagram = [pkt({ step: "datagram", flags: null, len: 64 })];
  const fakes = [pkt({ step: "udp_fake", fake: true, flags: null, len: 64 }), ...datagram];
  const cases: [string, PreviewUdp, string | undefined][] = [
    ["blocked", udp({ match: "address", route: "blocked" }), "blocked"],
    ["routed", udp({ route: "routed" }), "routed"],
    ["routed though the mode drops", udp({ route: "routed", mode: "drop" }), "routed"],
    ["UDP/443 refused in Traffic Routing", udp({ port: 443, match: "learned", route: "refused" }), "udpRefused"],
    ["Pass call setup", udp({ sample: "stun", pass: "calls_pass", packets: datagram }), "udpCallsPass"],
    ["a class Which calls leaves out", udp({ match: "calls", pass: "calls_other", packets: datagram }), "udpCallsOther"],
    ["only calls without ports", udp({ match: "calls", pass: "calls_no_ports", port: 0 }), "udpCallsNoPorts"],
    ["only calls on the DNS port", udp({ match: "calls", pass: "calls_dns_port", port: 0 }), "udpCallsDnsPort"],
    ["port only in a set that blocks", udp({ pass: "block_port", packets: datagram }), "udpBlockPort"],
    ["domain only", udp({ match: "none", packets: datagram }), "udpDomainOnly"],
    ["domain only, drop", udp({ match: "none", mode: "drop", packets: datagram }), "udpDomainOnly"],
    ["off", udp({ mode: "off", packets: datagram }), "udpOff"],
    ["drop", udp({ mode: "drop" }), "udpDrop"],
    ["reject", udp({ mode: "reject", packets: [] }), "udpReject"],
    ["drop, datagram drawn", udp({ mode: "drop", packets: datagram }), undefined],
    ["coalesce", udp({ mode: "coalesce", packets: datagram }), "udpCoalesce"],
    ["fake by port", udp({ packets: fakes }), undefined],
    ["fake by address", udp({ match: "address", packets: fakes }), undefined],
    ["fake by a learned address", udp({ match: "learned", packets: fakes }), undefined],
    ["fake, calls only", udp({ match: "calls", sample: "stun", packets: fakes }), "udpCallFirst"],
    ["off, calls only", udp({ match: "calls", mode: "off", packets: datagram }), "udpOff"],
    ["drop, calls only", udp({ match: "calls", mode: "drop" }), "udpDrop"],
    ["unknown mode", udp({ mode: "spray", packets: datagram }), undefined],
  ];
  for (const [name, u, want] of cases) assert.equal(udpNote(u, false), want, name);
});

void test("a set that blocks says why its datagram passes, never naming Action Mode", () => {
  const datagram = [pkt({ step: "datagram", flags: null, len: 64 })];
  for (const mode of ["off", "fake", "drop", "reject", "coalesce"]) {
    assert.equal(udpNote(udp({ match: "learned", mode, packets: datagram }), true), undefined, mode);
    assert.equal(udpNote(udp({ mode, pass: "block_port", packets: datagram }), true), "udpBlockPort", mode);
  }
  assert.equal(udpNote(udp({ match: "address", route: "blocked" }), true), "blocked");
  assert.equal(udpNote(udp({ sample: "stun", pass: "calls_pass", packets: datagram }), true), "udpCallsPass");
  assert.equal(udpNote(udp({ match: "none", packets: datagram }), true), "udpDomainOnly");
});

void test("the datagram notes add the drawing cap", () => {
  assert.deepEqual(udpNotes(udp({ mode: "off" }), false), [["udpOff"]]);
  assert.deepEqual(udpNotes(udp({ truncated: true, packets: [pkt({ step: "udp_fake", fake: true })] }), false), [
    ["truncated", { count: 1 }],
  ]);
  assert.deepEqual(udpNotes(udp({ match: "calls", truncated: true, packets: [] }), false), [
    ["udpCallFirst"],
    ["truncated", { count: 0 }],
  ]);
});

void test("the server row counts the datagram sent whole and leaves the fakes out", () => {
  const view = serverView(
    [pkt({ step: "udp_fake", fake: true, flags: null, len: 64 }), pkt({ step: "datagram", flags: null, len: 20 })],
    20,
  );
  assert.ok(view);
  assert.deepEqual([view.pieces, view.received, view.missing, view.inOrder], [1, 20, 0, true]);
  assert.deepEqual(view.pieceOf, [0, 1]);
  assert.equal(realBytes(pkt({ step: "datagram", len: 20 })), null);
});

void test("the datagram's fakes say how much of a longer payload they carry", () => {
  const packets = [pkt({ step: "udp_fake", fake: true, len: 64 }), pkt({ step: "datagram", len: 20 })];
  assert.deepEqual(udpPayloadCut(udp({ packets, fake_payload_len: 1200 })), { len: 64, count: 1200 });
  assert.equal(udpPayloadCut(udp({ packets, fake_payload_len: 64 })), undefined);
  assert.equal(udpPayloadCut(udp({ packets: [pkt({ step: "datagram", len: 20 })], fake_payload_len: 1200 })), undefined);
  assert.equal(udpPayloadCut(udp({ packets: null, fake_payload_len: 1200 })), undefined);
});

void test("a fake longer than the datagram fills the track and is clipped, while the map keeps the datagram's length", () => {
  const room = { width: 300, need: () => 40 };
  const scale = readableScale(20, STUN_FIELDS, [], undefined, room);
  assert.equal(scale.total, 20);
  const fake = packetSpan(pkt({ step: "udp_fake", fake: true, flags: null, len: 64 }), scale);
  assert.deepEqual([fake?.left, fake?.width, fake?.clippedRight, fake?.outside], [0, 100, true, false]);
  const real = packetSpan(pkt({ step: "datagram", flags: null, len: 20 }), scale);
  assert.deepEqual([real?.left, real?.width, real?.clippedRight], [0, 100, false]);
  const short = packetSpan(pkt({ step: "udp_fake", fake: true, flags: null, len: 10 }), scale);
  assert.ok(short && short.width > 0 && short.width < 100 && !short.clippedRight);
});
