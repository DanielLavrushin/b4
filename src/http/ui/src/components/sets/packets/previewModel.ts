import type { PreviewField, PreviewPacket, PreviewQuic, PreviewStep, PreviewUdp, SetPreview } from "@models/setPreview";
import {
  UDP_FAKE_PAYLOAD_AUTO_QUIC,
  UDP_FAKE_PAYLOAD_AUTO_STUN,
  UDP_FAKE_PAYLOAD_PRESET_1,
  UDP_FAKE_PAYLOAD_PRESET_2,
  type B4SetConfig,
} from "@models/config";
import { declaresIpTargets } from "../../../utils/targets";
import { normalizeUdpL7 } from "../udpL7";

const QUIC_ROUTE_NOTE = { blocked: "blocked", routed: "routed", refused: "quicRefused" } as const;

export function quicNote(quic: PreviewQuic, blocking: boolean): string | undefined {
  if (quic.route) return QUIC_ROUTE_NOTE[quic.route];
  if (quic.match === "port_filter") return "quicPortFilter";
  if (quic.match === "calls") return "quicCalls";
  if (quic.match === "none") return "quicNone";
  if (blocking) return quic.match === "port" ? "quicBlockPort" : undefined;
  const drawn = quic.packets ?? [];
  if (quic.mode === "off") return "quicOff";
  if (quic.mode === "drop" && !drawn.length) return "quicDrop";
  if (quic.mode === "reject" && !drawn.length) return "quicReject";
  return undefined;
}

export type Note = [key: string, values?: Record<string, string | number | undefined>];

export const routingBlocks = (set: Pick<B4SetConfig, "routing">) =>
  !!set.routing?.enabled && set.routing.mode === "block";

export const listsNoTargets = ({ targets }: Pick<B4SetConfig, "targets">) =>
  !targets?.sni_domains?.length && !targets?.geosite_categories?.length && !declaresIpTargets(targets);

export function noTcpNote(
  set: Pick<B4SetConfig, "routing" | "targets" | "tcp" | "udp">,
  usedWithoutTargets = false,
): "tcpCalls" | "tcpNone" | undefined {
  if (!listsNoTargets(set) || set.tcp.dport_filter?.trim() || usedWithoutTargets) return undefined;
  if (normalizeUdpL7(set.udp.filter_l7).length) return "tcpCalls";
  return routingBlocks(set) ? undefined : "tcpNone";
}

export const wssizeRewrites = (set: Pick<B4SetConfig, "tcp" | "routing">) =>
  !!set.tcp.wssize?.enabled && !set.routing?.enabled && !set.tcp.duplicate?.enabled;

export function blocksLookups(set: Pick<B4SetConfig, "routing" | "targets">, shownMatch?: string): boolean {
  const lists = (set.targets?.sni_domains?.length ?? 0) > 0 || (set.targets?.geosite_categories?.length ?? 0) > 0;
  return lists && (!shownMatch || shownMatch === "invalid") && routingBlocks(set);
}

export function takenNote(preview: SetPreview, protocol: "tcp" | "udp"): { note: Note; drawn: boolean } | undefined {
  const { quic } = preview;
  const [set, match, passes] =
    protocol === "tcp"
      ? [preview.taken_by, preview.host_match, preview.port_filter || preview.outside_tls_filter]
      : [preview.quic_taken_by, preview.quic_host_match, quic?.match === "port_filter" || quic?.match === "calls" || quic?.match === "none"];
  if (!set) return undefined;
  const drawn = !passes && (!match || match === "invalid");
  return { note: [drawn ? "takenDrawn" : "taken", { host: preview.domain, set }], drawn };
}

const hasFragments = (packets: PreviewPacket[] | null) => packets?.some((p) => p.fragment) ?? false;

export function tcpNotes(preview: SetPreview & { blocking?: boolean }, wssize: boolean, blocks: boolean): Note[] {
  if (preview.port_filter) return blocks ? [["tcpPortFilter"], ["blockedLookups"]] : [["tcpPortFilter"]];
  const notes: Note[] = [];
  if (preview.blocked) notes.push(["blocked"]);
  if (preview.routed) notes.push(["routed"]);
  if (preview.duplicate) notes.push(["duplicate", { count: preview.duplicate }]);
  if (preview.untouched) notes.push([preview.blocking ? "tcpBlockPort" : "untouched"]);
  if (preview.syn_match === "never" && !preview.blocked && !(preview.routed && preview.host_match === "escalated"))
    notes.push(preview.host_match === "escalated" ? ["synNeverEscalated", { set: preview.escalated_from }] : ["synNever"]);
  if (wssize && preview.tun && !preview.routed) notes.push(["wssizeTun"]);
  if (preview.real_len !== preview.hello_len) notes.push(["mutated", { count: preview.real_len }]);
  if (hasFragments(preview.hello)) notes.push(["ipFragments"]);
  if (preview.truncated)
    notes.push(["truncated", { count: Math.max(preview.syn?.length ?? 0, preview.hello?.length ?? 0) }]);
  return notes;
}

export function quicNotes(quic: PreviewQuic, blocks: boolean, blocking: boolean): Note[] {
  const note = quicNote(quic, blocking);
  const notes: Note[] = note ? [[note]] : [];
  if (note === "quicPortFilter" && blocks) notes.push(["blockedLookups"]);
  if (hasFragments(quic.packets)) notes.push(["ipFragments"]);
  if (quic.truncated) notes.push(["truncated", { count: quic.packets?.length ?? 0 }]);
  return notes;
}

const UDP_PASS_NOTE = {
  calls_pass: "udpCallsPass",
  calls_other: "udpCallsOther",
  calls_no_ports: "udpCallsNoPorts",
  calls_dns_port: "udpCallsDnsPort",
  block_port: "udpBlockPort",
} as const;

const UDP_ROUTE_NOTE = { blocked: "blocked", routed: "routed", refused: "udpRefused" } as const;

const UDP_MODE_NOTE: Record<string, string> = {
  off: "udpOff",
  drop: "udpDrop",
  reject: "udpReject",
  coalesce: "udpCoalesce",
};

export function udpNote(udp: PreviewUdp, blocking: boolean): string | undefined {
  if (udp.route) return UDP_ROUTE_NOTE[udp.route];
  if (udp.pass) return UDP_PASS_NOTE[udp.pass];
  if (udp.match === "none") return "udpDomainOnly";
  if (blocking) return undefined;
  if ((udp.mode === "drop" || udp.mode === "reject") && udp.packets?.length) return undefined;
  if (udp.mode === "fake") return udp.match === "calls" ? "udpCallFirst" : undefined;
  return UDP_MODE_NOTE[udp.mode];
}

export function udpNotes(udp: PreviewUdp, blocking: boolean): Note[] {
  const note = udpNote(udp, blocking);
  const notes: Note[] = note ? [[note]] : [];
  if (udp.truncated) notes.push(["truncated", { count: udp.packets?.length ?? 0 }]);
  return notes;
}

const UDP_PAYLOAD_NAME = new Map([
  ["", "sets.udp.fakePayloadFileNone"],
  [UDP_FAKE_PAYLOAD_AUTO_QUIC, "sets.udp.fakePayloadFileAutoQuicOption"],
  [UDP_FAKE_PAYLOAD_AUTO_STUN, "sets.udp.fakePayloadFileAutoStunOption"],
  [UDP_FAKE_PAYLOAD_PRESET_1, "sets.udp.fakePayloadFilePreset1"],
  [UDP_FAKE_PAYLOAD_PRESET_2, "sets.udp.fakePayloadFilePreset2"],
]);

export const udpPayloadKey = (file: string | undefined, loaded: number, mode?: string) =>
  mode === "coalesce"
    ? "sets.udp.fakePayloadFileAutoStunOption"
    : (UDP_PAYLOAD_NAME.get(file ?? "") ?? (loaded ? undefined : "sets.udp.fakePayloadFileNone"));

export function udpPayloadCut(
  stage: Pick<PreviewQuic, "packets" | "fake_payload_len"> & { mode?: string },
): { len: number; count: number } | undefined {
  if (stage.mode === "coalesce") return undefined;
  const sent = stage.packets?.find((p) => p.step === "udp_fake")?.len;
  const from = stage.fake_payload_len ?? 0;
  return sent !== undefined && from > sent ? { len: sent, count: from } : undefined;
}

export interface Span {
  left: number;
  width: number;
  pattern: number;
  outside: boolean;
  clippedLeft: boolean;
  clippedRight: boolean;
}

export interface ByteScale {
  total: number;
  at: (n: number) => number;
}

export function linearScale(total: number): ByteScale {
  return { total, at: (n) => (total > 0 ? Math.min(Math.max(n / total, 0), 1) : 0) };
}

export interface LabelRoom {
  width: number;
  need: (b: MapBlock, short?: boolean) => number;
}

const LEAST_SHRINK = 0.5;

function roomForLabels(points: number[], weights: number[], blocks: MapBlock[], room: LabelRoom): number[] {
  const owner = weights.map((_, i) => blocks.findIndex((b) => points[i] >= b.start && points[i + 1] <= b.end));
  const blockWeight = blocks.map((_, j) => weights.reduce((n, w, i) => (owner[i] === j ? n + w : n), 0));
  const need = blocks.map((b) => room.need(b));
  const sum = weights.reduce((a, b) => a + b, 0);
  const base = room.width / sum;
  const solve = (chosen: Set<number>) => {
    const fixed = new Set<number>();
    for (;;) {
      let fixedNeed = 0;
      let fixedWeight = 0;
      for (const j of fixed) {
        fixedNeed += need[j];
        fixedWeight += blockWeight[j];
      }
      const k = sum > fixedWeight ? (room.width - fixedNeed) / (sum - fixedWeight) : 0;
      const short = [...chosen].filter((j) => !fixed.has(j) && k * blockWeight[j] < need[j]);
      if (!short.length) return { k, fixed };
      for (const j of short) fixed.add(j);
    }
  };
  const cost = (j: number) => need[j] - base * blockWeight[j];
  const rank = (j: number) => (blocks[j].name === NAME_BLOCK ? -Infinity : cost(j));
  let chosen = new Set(blocks.map((_, j) => j).filter((j) => blockWeight[j] > 0 && cost(j) <= 0));
  const order = blocks
    .map((_, j) => j)
    .filter((j) => blockWeight[j] > 0 && !chosen.has(j))
    .sort((x, y) => rank(x) - rank(y));
  for (const j of order) {
    const trial = new Set([...chosen, j]);
    const affordable = [false, true].some((short) => {
      need[j] = room.need(blocks[j], short);
      return solve(trial).k >= LEAST_SHRINK * base;
    });
    if (affordable) chosen = trial;
  }
  const { k, fixed } = solve(chosen);
  return weights.map((w, i) => (fixed.has(owner[i]) ? (w / blockWeight[owner[i]]) * need[owner[i]] : k * w));
}

export function readableScale(
  total: number,
  layout: PreviewField[],
  marks: number[],
  emphasis?: [number, number],
  room?: LabelRoom,
): ByteScale {
  if (total <= 0) return linearScale(total);
  const points = [
    ...new Set([0, total, ...layout.flatMap((f) => [f.start, f.end]), ...marks, ...(emphasis ?? [])]),
  ]
    .filter((n) => n >= 0 && n <= total)
    .sort((a, b) => a - b);
  const plain = points.slice(1).map((end, i) => {
    const start = points[i];
    if (!emphasis || start < emphasis[0] || end > emphasis[1]) return Math.sqrt(end - start);
    return (2 * (end - start)) / Math.sqrt(emphasis[1] - emphasis[0]);
  });
  const weights = room && room.width > 0 && layout.length ? roomForLabels(points, plain, mapBlocks(layout, emphasis), room) : plain;
  const sum = weights.reduce((a, b) => a + b, 0);
  const pos = [0];
  for (const w of weights) pos.push(pos[pos.length - 1] + w / sum);
  return {
    total,
    at: (n) => {
      if (n <= 0) return 0;
      if (n >= total) return 1;
      let i = 1;
      while (points[i] < n) i++;
      const from = points[i - 1];
      return pos[i - 1] + ((n - from) / (points[i] - from)) * (pos[i] - pos[i - 1]);
    },
  };
}

export function realBytes(p: PreviewPacket): [number, number] | null {
  if (p.step !== "segment" && p.step !== "fragment") return null;
  const from = Math.max(p.seq + (p.overlap ?? 0), 0);
  const to = p.seq + p.len - 1;
  return to >= from ? [from, to] : null;
}

export interface NameBytes {
  start: number;
  text: string;
}

export const nameBytes = (at: { sni?: string; sni_start?: number }): NameBytes | undefined =>
  at.sni && /^[ -~]+$/.test(at.sni) ? { start: at.sni_start ?? 0, text: at.sni } : undefined;

export function pieceLetters(p: PreviewPacket, name?: NameBytes): NameBytes | undefined {
  if (!name || p.fake || !DATA_STEPS.has(p.step)) return undefined;
  const from = Math.max(p.seq + (p.overlap ?? 0), name.start);
  const text = name.text.slice(from - name.start, Math.max(p.seq + p.len - name.start, 0));
  return text ? { start: from, text } : undefined;
}

export function clearLabels(labels: { x: number; px: number }[], gap: number, slide = 0): Map<number, number> {
  const shifts = new Map<number, number>();
  let edge = -Infinity;
  labels.forEach(({ x, px }, i) => {
    const shift = Math.max(edge + gap - (x - px / 2), 0);
    const toNext = (labels[i + 1]?.x ?? Infinity) - x;
    if (shift > Math.min(px * slide, toNext / 2)) return;
    shifts.set(i, shift);
    edge = x + shift + px / 2;
  });
  return shifts;
}

export const beforeStream = (p: PreviewPacket) => p.seq < 0 && p.seq + p.len <= 0;

export interface PacketGroup {
  first: number;
  count: number;
}

export function packetGroups(packets: PreviewPacket[]): PacketGroup[] {
  const groups: PacketGroup[] = [];
  packets.forEach((p, i) => {
    const last = groups.at(-1);
    if (last && JSON.stringify(packets[last.first]) === JSON.stringify(p)) last.count++;
    else groups.push({ first: i, count: 1 });
  });
  return groups;
}

export function packetSpan(p: PreviewPacket, scale: ByteScale): Span | null {
  const { total } = scale;
  if (total <= 0) return null;
  const pct = (n: number) => scale.at(n) * 100;
  const start = p.seq;
  const end = p.seq + p.len;
  if (p.len === 0) {
    const outside = start < 0 || start > total;
    return { left: pct(start), width: 0, pattern: 0, outside, clippedLeft: false, clippedRight: false };
  }
  if (end <= 0 || start >= total) {
    return { left: 0, width: 100, pattern: 0, outside: true, clippedLeft: false, clippedRight: false };
  }
  const from = Math.max(start, 0);
  const to = Math.min(end, total);
  const left = pct(from);
  const width = pct(to) - left;
  const patternEnd = Math.min(Math.max(start + (p.overlap ?? 0), from), to);
  return {
    left,
    width,
    pattern: width > 0 ? ((pct(patternEnd) - left) / width) * 100 : 0,
    outside: false,
    clippedLeft: start < 0,
    clippedRight: end > total,
  };
}

export function cutPoints(packets: PreviewPacket[]): number[] {
  const cuts = new Set<number>();
  for (const p of packets) {
    if ((p.step !== "segment" && p.step !== "fragment") || p.fake) continue;
    const at = p.seq + (p.overlap ?? 0);
    if (at > 0) cuts.add(at);
  }
  return [...cuts].sort((a, b) => a - b);
}

export interface Gap {
  us: number;
  height: number;
  label: boolean;
}

const GAP_LABEL_US = 1000;
const GAP_LABEL_PX = 14;
const GAP_MAX_PX = 44;
const GAP_BUDGET_PX = 320;

function gapPx(us: number): number {
  if (us < 100) return 0;
  if (us < GAP_LABEL_US) return Math.round(2 + 4 * Math.log10(us / 100));
  return Math.round(Math.min(GAP_MAX_PX, GAP_LABEL_PX + 8 * Math.log10(us / GAP_LABEL_US)));
}

export function timelineGaps(packets: PreviewPacket[]): Gap[] {
  const raw = packets.map((p, i) => {
    const us = Math.max(p.at_us - (i ? packets[i - 1].at_us : 0), 0);
    return { us, px: gapPx(us) };
  });
  const sum = raw.reduce((n, g) => n + g.px, 0);
  const scale = sum > GAP_BUDGET_PX ? GAP_BUDGET_PX / sum : 1;
  return raw.map(({ us, px }) => {
    const height = Math.round(px * scale);
    return { us, height, label: us >= GAP_LABEL_US && height >= GAP_LABEL_PX };
  });
}

const DATA_STEPS: ReadonlySet<PreviewStep> = new Set<PreviewStep>([
  "hello",
  "segment",
  "initial",
  "fragment",
  "coalesced",
  "datagram",
]);

export interface ServerRun {
  start: number;
  end: number;
  piece: number;
  contested: boolean;
}

export interface ServerView {
  runs: ServerRun[];
  pieceOf: number[];
  pieces: number;
  received: number;
  contested: number;
  missing: number;
  inOrder: boolean;
}

export function serverView(packets: PreviewPacket[], total: number): ServerView | null {
  if (total <= 0) return null;
  const owner = new Int32Array(total);
  const pattern = new Uint8Array(total);
  const genuine = new Uint8Array(total);
  const firsts: number[] = [];
  const pieceOf = packets.map((p) => {
    if (p.fake || p.len <= 0 || !DATA_STEPS.has(p.step)) return 0;
    const piece = firsts.length + 1;
    const realFrom = p.seq + (p.overlap ?? 0);
    let first = -1;
    for (let b = Math.max(p.seq, 0), end = Math.min(p.seq + p.len, total); b < end; b++) {
      if (b >= realFrom) genuine[b] = 1;
      if (owner[b]) continue;
      owner[b] = piece;
      if (b < realFrom) pattern[b] = 1;
      if (first < 0) first = b;
    }
    if (first < 0) return 0;
    firsts.push(first);
    return piece;
  });
  if (!firsts.length) return null;
  const runs: ServerRun[] = [];
  let received = 0;
  let contested = 0;
  for (let b = 0; b < total; b++) {
    const piece = owner[b];
    const isPattern = pattern[b] === 1;
    received += genuine[b];
    if (piece && isPattern) contested++;
    const last = runs[runs.length - 1];
    if (last && last.piece === piece && last.contested === isPattern) last.end = b + 1;
    else runs.push({ start: b, end: b + 1, piece, contested: isPattern });
  }
  return {
    runs,
    pieceOf,
    pieces: firsts.length,
    received,
    contested,
    missing: total - received,
    inOrder: firsts.every((f, i) => i === 0 || f > firsts[i - 1]),
  };
}

export interface Duration {
  value: string;
  unit: "us" | "ms" | "s";
}

export function formatDuration(us: number): Duration {
  if (us < 1000) return { value: String(Math.round(us)), unit: "us" };
  if (us < 1_000_000) {
    const ms = us / 1000;
    return { value: ms < 100 ? ms.toFixed(1) : String(Math.round(ms)), unit: "ms" };
  }
  return { value: (us / 1_000_000).toFixed(2), unit: "s" };
}

export interface MapBlock {
  name: string;
  start: number;
  end: number;
  quiet?: boolean;
}

export const NAME_BLOCK = "sni";

const HEADER_FIELDS = new Set(["record_header", "handshake_header", "version"]);

export function mapBlocks(layout: PreviewField[], sni?: [number, number]): MapBlock[] {
  const out: MapBlock[] = [];
  const holdsName = (f: PreviewField) => !!sni && f.name === "server_name" && f.start <= sni[0] && f.end >= sni[1];
  const named = layout.some(holdsName);
  for (const f of layout) {
    const name = HEADER_FIELDS.has(f.name) ? "header" : f.name;
    const last = out[out.length - 1];
    if (last && last.name === "header" && name === "header") {
      last.end = f.end;
      continue;
    }
    if (!sni || !holdsName(f)) {
      out.push({ name, start: f.start, end: f.end, ...(named && name === "server_name" && { quiet: true }) });
      continue;
    }
    for (const b of [
      { name, start: f.start, end: sni[0], quiet: true },
      { name: NAME_BLOCK, start: sni[0], end: sni[1] },
      { name, start: sni[1], end: f.end, quiet: true },
    ])
      if (b.end > b.start) out.push(b);
  }
  return out;
}
