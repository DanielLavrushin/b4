import type { PreviewPacket, PreviewQuic, PreviewStep, PreviewUdp, SetPreview } from "@models/setPreview";
import type { B4SetConfig } from "@models/config";
import { declaresIpTargets } from "../../../utils/targets";
import { normalizeUdpL7 } from "../udpL7";
import { realBytes, routingBlocks } from "./previewModel";

export type PanelSection =
  | "fakeSni"
  | "fakePayload"
  | "fakeTtl"
  | "synFake"
  | "desync"
  | "postDesync"
  | "window"
  | "segDelay"
  | "reverseOrder"
  | "comboCuts"
  | "comboDecoy"
  | "comboOrder"
  | "comboTiming"
  | "comboFakes"
  | "disorderCuts"
  | "disorderOrder"
  | "disorderTiming"
  | "disorderFakes"
  | "tcpIpCuts"
  | "tlsCut"
  | "oobCut"
  | "udpFake"
  | "udpDelay"
  | "udpOrder"
  | "duplicate"
  | "wssize"
  | "dropSack"
  | "method"
  | "mutation"
  | "udpMode"
  | "tcpPorts"
  | "udpPorts"
  | "udpCalls"
  | "udpMatching";

export type PanelTarget =
  | PreviewStep
  | "cut"
  | "duplicate"
  | "hello_map"
  | "quic_map"
  | "udp_map"
  | "tcp_ports"
  | "udp_ports"
  | "udp_calls"
  | "udp_matching";

export type RowStage = "quic" | "udp";

export type RowPick = { nth: number; from?: number; step?: PreviewStep; stage?: RowStage };

export type OpenPanel = { to: PanelTarget; strategy: string; method: string; row: RowPick };

type PanelConfig = Pick<B4SetConfig, "tcp" | "fragmentation" | "routing" | "targets"> & {
  quicEscalated?: boolean;
  udp?: Pick<B4SetConfig["udp"], "filter_l7">;
};

const matchesByPortOnly = ({ targets }: Pick<B4SetConfig, "targets">) =>
  !targets?.sni_domains?.length && !targets?.geosite_categories?.length && !declaresIpTargets(targets);

const methodOf = (config: PanelConfig) =>
  [config.fragmentation.strategy, ...(config.fragmentation.strategy_pool ?? [])].join(",");

const CUT_SECTIONS: Record<string, PanelSection[]> = {
  combo: ["comboCuts"],
  disorder: ["disorderCuts"],
  tcp: ["tcpIpCuts"],
  ip: ["tcpIpCuts"],
  tls: ["tlsCut"],
  oob: ["oobCut"],
};

const PIECE_SECTIONS: Record<string, PanelSection[]> = {
  combo: ["comboOrder", "comboTiming"],
  disorder: ["disorderOrder", "disorderTiming", "segDelay"],
  firstbyte: ["segDelay"],
  none: [],
};

const OVERLAP_SECTION: Record<string, PanelSection> = {
  combo: "comboFakes",
  disorder: "disorderFakes",
};

export function panelSections(
  target: PanelTarget,
  strategy: string,
  config: PanelConfig,
): PanelSection[] {
  if (target === "cut") return CUT_SECTIONS[strategy] ?? [];
  switch (target) {
    case "fake_hello":
      return ["fakeSni"];
    case "syn_fake":
      return config.tcp.syn_ttl ? ["synFake"] : ["synFake", "fakeTtl"];
    case "syn_md5":
      return ["synFake", "fakeTtl"];
    case "desync":
      return ["desync"];
    case "post_desync":
      return ["postDesync", "fakeTtl"];
    case "window":
      return ["window"];
    case "decoy":
      return ["comboDecoy", "fakePayload", "fakeTtl"];
    case "shadow":
      return [strategy === "disorder" ? "disorderFakes" : "comboFakes", "fakeTtl"];
    case "oob":
      return ["oobCut", "fakeTtl"];
    case "segment": {
      const pieces = PIECE_SECTIONS[strategy] ?? ["segDelay", "reverseOrder"];
      const overlap = OVERLAP_SECTION[strategy];
      return overlap && config.fragmentation.seq_overlap_length > 0
        ? [...pieces, overlap]
        : pieces;
    }
    case "fragment":
      return ["udpOrder", "udpDelay"];
    case "udp_fake":
      return ["udpFake", "fakeTtl", "udpDelay"];
    case "duplicate":
      return ["duplicate"];
    case "syn":
      return (config.routing.enabled || config.tcp.duplicate?.enabled) && !config.tcp.wssize?.enabled
        ? ["dropSack"]
        : ["dropSack", "wssize"];
    case "hello_map":
      return ["method", "mutation"];
    case "quic_map":
      if (config.quicEscalated) return ["udpMode"];
      return matchesByPortOnly(config) ? ["udpMode", "udpMatching", "udpPorts"] : ["udpMode", "udpMatching"];
    case "udp_map": {
      const calls: PanelSection[] = normalizeUdpL7(config.udp?.filter_l7).length
        ? ["udpCalls"]
        : ["udpCalls", "udpPorts"];
      return routingBlocks(config) ? calls : ["udpMode", ...calls];
    }
    case "tcp_ports":
      return ["tcpPorts"];
    case "udp_ports":
      return ["udpPorts"];
    case "udp_calls":
      return ["udpCalls"];
    case "udp_matching":
      return ["udpMatching"];
    default:
      return [];
  }
}

const PANEL_TITLE: Partial<Record<PanelTarget, string>> = {
  cut: "sets.packets.panel.cut",
  duplicate: "sets.tcp.general.packetDuplication",
  hello_map: "sets.packets.step.hello",
  quic_map: "sets.packets.step.initial",
  udp_map: "sets.packets.stage.udp",
  tcp_ports: "sets.tcp.general.portFilter",
  udp_ports: "sets.udp.portFilter",
  udp_calls: "sets.udp.calls",
  udp_matching: "sets.udp.quicFilter",
};

export const panelTitle = (to: PanelTarget, coalesced: boolean) =>
  to === "quic_map" && coalesced ? "sets.packets.step.coalesced" : (PANEL_TITLE[to] ?? `sets.packets.step.${to}`);

export const hasPanel = (to: PanelTarget, strategy: string, config: PanelConfig) =>
  panelSections(to, strategy, config).length > 0;

export function openPanel(
  to: PanelTarget,
  strategy: string,
  config: PanelConfig,
  row: RowPick = { nth: 0 },
): OpenPanel | null {
  return hasPanel(to, strategy, config) ? { to, strategy, method: methodOf(config), row } : null;
}

export const rowPick = (packets: PreviewPacket[], i: number): RowPick => ({
  nth: packets.slice(0, i).filter((p) => p.step === packets[i].step).length,
  from: realBytes(packets[i])?.[0],
  step: packets[i].step,
});

export function markedRow(packets: PreviewPacket[], open: OpenPanel | null, stage?: RowStage): number {
  if (!open || (stage && open.row.stage && open.row.stage !== stage)) return -1;
  const step = open.row.step ?? (open.to === "duplicate" ? "hello" : open.to);
  const rows = packets.flatMap((p, i) => (p.step === step ? [i] : []));
  const same = rows.find((i) => open.row.from !== undefined && realBytes(packets[i])?.[0] === open.row.from);
  return same ?? rows[Math.min(open.row.nth, rows.length - 1)] ?? -1;
}

const METHOD_FREE: ReadonlySet<PanelTarget> = new Set<PanelTarget>([
  "syn",
  "hello_map",
  "quic_map",
  "udp_map",
  "tcp_ports",
  "udp_ports",
  "udp_calls",
  "udp_matching",
]);

export function shownSections(open: OpenPanel | null, config: PanelConfig): PanelSection[] {
  if (!open || (!METHOD_FREE.has(open.to) && open.method !== methodOf(config))) return [];
  return panelSections(open.to, open.strategy, config);
}

export const keyboardClick = (e: { detail: number; isTrusted: boolean; mozInputSource?: number }) =>
  e.detail === 0 || (e.mozInputSource === 0 && e.isTrusted);

export type AddStage = "handshake" | "hello" | RowStage;

export type AddItem = { to: PanelTarget; path: string; value: boolean | string | string[]; note?: string };

type AddView = Pick<SetPreview, "strategy" | "syn_matched" | "port_filter" | "quic" | "udp" | "hello"> & {
  blocking?: boolean;
};

const QUIC_TAKEN = ["domain", "address", "port"];

const quicTaken = ({ quic, blocking }: { quic?: PreviewQuic; blocking?: boolean }) =>
  !blocking && !quic?.route && QUIC_TAKEN.includes(quic?.match ?? "none");

const udpTaken = ({ udp }: { udp?: PreviewUdp }) => !!udp && !udp.route && udp.match !== "none";

export type GateView = Pick<
  SetPreview,
  "syn_matched" | "blocked" | "port_filter" | "duplicate" | "outside_tls_filter" | "quic" | "udp" | "syn"
> & { blocking?: boolean };

const OPENS: Partial<Record<PanelTarget, (view: GateView) => boolean>> = {
  syn: (view) =>
    view.syn_matched &&
    !view.blocked &&
    !view.duplicate &&
    (!view.blocking || !!view.syn?.some((p) => p.step === "syn_fake" || p.step === "syn_md5")),
  hello_map: (view) => !view.blocking && !view.port_filter && !view.outside_tls_filter && !view.duplicate,
  quic_map: quicTaken,
  udp_map: udpTaken,
};

const opens = (to: PanelTarget, view: GateView) => OPENS[to]?.(view) ?? true;

export function rowTarget(step: PreviewStep, view: GateView): PanelTarget | null {
  if (view.duplicate && (step === "syn" || step === "hello")) return "duplicate";
  const to: PanelTarget =
    step === "hello"
      ? "hello_map"
      : step === "initial" || step === "coalesced"
        ? "quic_map"
        : step === "datagram"
          ? "udp_map"
          : step;
  return opens(to, view) ? to : null;
}

export function rowPanel(step: PreviewStep, view: GateView, strategy: string, config: PanelConfig): PanelTarget | null {
  const to = rowTarget(step, view);
  return to && hasPanel(to, strategy, config) ? to : null;
}

export const mapTarget = (to: "hello_map" | "quic_map" | "udp_map", view: GateView) => (opens(to, view) ? to : null);

export type EditorTab = "routing" | "targets" | "tcp" | "udp";

export type TcpSub = "general" | "splitting" | "faking";

export type PanelHome = { tab: "tcp"; sub: TcpSub } | { tab: "udp"; sub?: undefined };

const GENERAL = { tab: "tcp", sub: "general" } as const;
const SPLITTING = { tab: "tcp", sub: "splitting" } as const;
const FAKING = { tab: "tcp", sub: "faking" } as const;
const UDP = { tab: "udp" } as const;

export const PANEL_HOME: Record<PanelTarget, PanelHome> = {
  syn: GENERAL,
  syn_fake: FAKING,
  syn_md5: FAKING,
  hello: SPLITTING,
  fake_hello: FAKING,
  segment: SPLITTING,
  decoy: SPLITTING,
  shadow: SPLITTING,
  oob: SPLITTING,
  desync: FAKING,
  window: FAKING,
  post_desync: FAKING,
  initial: UDP,
  fragment: UDP,
  udp_fake: UDP,
  coalesced: UDP,
  datagram: UDP,
  cut: SPLITTING,
  duplicate: GENERAL,
  hello_map: SPLITTING,
  quic_map: UDP,
  udp_map: UDP,
  tcp_ports: GENERAL,
  udp_ports: UDP,
  udp_calls: UDP,
  udp_matching: UDP,
};

export const panelHome = (open: Pick<OpenPanel, "to" | "strategy">): PanelHome =>
  open.to === "segment" && open.strategy === "firstbyte" ? GENERAL : PANEL_HOME[open.to];

export type NoteLink = { to: PanelTarget } | { tab: EditorTab; sub: string };

const NOTE_PANEL: Record<string, PanelTarget> = {
  duplicate: "duplicate",
  mutated: "hello_map",
  untouched: "hello_map",
  wssizeTun: "syn",
  quicOff: "quic_map",
  quicDrop: "quic_map",
  quicReject: "quic_map",
  tcpPortFilter: "tcp_ports",
  quicPortFilter: "udp_ports",
  quicCalls: "udp_calls",
  quicBlockPort: "udp_matching",
  udpCallsPass: "udp_map",
  udpCallsOther: "udp_map",
  udpOff: "udp_map",
  udpDrop: "udp_map",
  udpReject: "udp_map",
  udpCoalesce: "udp_map",
  udpCallFirst: "udp_map",
  udpCallsNoPorts: "udp_calls",
  udpCallsDnsPort: "udp_calls",
};

const TRAFFIC = { tab: "routing", sub: "traffic" } as const;
const DOMAINS = { tab: "targets", sub: "domains" } as const;

const NOTE_TAB: Record<string, { tab: EditorTab; sub: string }> = {
  routed: TRAFFIC,
  blocked: TRAFFIC,
  quicRefused: TRAFFIC,
  udpRefused: TRAFFIC,
  synNever: DOMAINS,
  tcpBlockPort: DOMAINS,
  quicNone: DOMAINS,
  udpBlockPort: DOMAINS,
  udpDomainOnly: DOMAINS,
};

export function noteLink(key: string, view: GateView): NoteLink | null {
  const to = NOTE_PANEL[key];
  if (to) return opens(to, view) ? { to } : null;
  return NOTE_TAB[key] ?? null;
}

type AddConfig = Pick<B4SetConfig, "tcp" | "faking" | "fragmentation" | "udp">;

const OVERLAP_PATTERN = ["0x16", "0x03", "0x03", "0x00", "0x00"];

const overlapFakeNeverFits = (
  view: AddView,
  { combo, disorder, seq_overlap_length }: AddConfig["fragmentation"],
) => {
  const first = view.hello?.find((p) => p.step === "segment");
  if (!first) return false;
  return view.strategy === "combo"
    ? combo.shuffle_mode === "middle" &&
        !combo.fake_per_segment &&
        first.len + seq_overlap_length < OVERLAP_PATTERN.length
    : disorder.shuffle_mode === "none" && !disorder.fake_per_segment && first.len < OVERLAP_PATTERN.length;
};

export function addItems(stage: AddStage, view: AddView, config: AddConfig): AddItem[] {
  if (stage === "quic")
    return config.udp.mode === "off" && quicTaken(view)
      ? [{ to: "udp_fake", path: "udp.mode", value: "fake" }]
      : [];
  if (stage === "udp")
    return config.udp.mode === "off" && !view.blocking && udpTaken(view) && !view.udp?.pass
      ? [{ to: "udp_fake", path: "udp.mode", value: "fake", note: "udp_fake_datagram" }]
      : [];
  const { tcp, faking, fragmentation: frag } = config;
  if (view.blocking || view.port_filter || tcp.duplicate?.enabled) return [];
  const splits = frag.strategy !== "none" || (frag.strategy_pool ?? []).length > 0;
  const offer: [boolean, PanelTarget, string, AddItem["value"]][] =
    stage === "handshake"
      ? [
          [view.syn_matched && !tcp.syn_fake, "syn_fake", "tcp.syn_fake", true],
          [view.syn_matched && !faking.tcp_md5 && (tcp.syn_fake || splits), "syn_md5", "faking.tcp_md5", true],
        ]
      : [
          [tcp.desync.mode === "off", "desync", "tcp.desync.mode", "rst"],
          [tcp.win.mode === "off", "window", "tcp.win.mode", "zero"],
          [!faking.sni, "fake_hello", "faking.sni", true],
          [view.strategy === "combo" && !frag.combo.decoy_enabled, "decoy", "fragmentation.combo.decoy_enabled", true],
          [
            (view.strategy === "combo" || view.strategy === "disorder") &&
              !frag.seq_overlap_pattern?.length &&
              !overlapFakeNeverFits(view, frag),
            "shadow",
            "fragmentation.seq_overlap_pattern",
            OVERLAP_PATTERN,
          ],
          [!tcp.desync.post_desync, "post_desync", "tcp.desync.post_desync", true],
          [
            view.syn_matched && !tcp.wssize?.enabled && !tcp.wssize_reuse?.enabled,
            "duplicate",
            "tcp.duplicate.enabled",
            true,
          ],
        ];
  return offer.flatMap(([show, to, path, value]) => (show ? [{ to, path, value }] : []));
}
