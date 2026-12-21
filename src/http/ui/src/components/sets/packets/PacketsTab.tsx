import { useEffect, useRef, useState, type Dispatch, type SetStateAction } from "react";
import {
  Autocomplete,
  Box,
  Button,
  CircularProgress,
  createFilterOptions,
  Link,
  Slide,
  Stack,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from "@mui/material";
import { useTranslation } from "react-i18next";
import { B4Alert, B4Section } from "@b4.elements";
import { B4Switch } from "@common/B4Switch";
import { B4TextField } from "@b4.fields";
import { PacketsIcon, RefreshIcon } from "@b4.icons";
import { colors } from "@design";
import { setsApi } from "@api/sets";
import { payloadFileName } from "@api/capture";
import { FakingPayloadType, type B4SetConfig } from "@models/config";
import type {
  PreviewPacket,
  PreviewQuic,
  PreviewUdp,
  SetPreview,
  UdpSample,
} from "@models/setPreview";
import type { CallsSession } from "../udpL7";
import { useLabelRoom } from "./FieldBlocks";
import { HelloMap } from "./HelloMap";
import { PacketRows } from "./PacketRows";
import { SettingsPanel } from "./SettingsPanel";
import { AddMenu } from "./AddMenu";
import {
  addItems,
  hasPanel,
  mapTarget,
  markedRow,
  noteLink,
  openPanel,
  panelHome,
  panelTitle,
  rowPanel,
  shownSections,
  type AddItem,
  type AddStage,
  type EditorTab,
  type GateView,
  type NoteLink,
  type OpenPanel,
  type PanelTarget,
  type RowPick,
  type RowStage,
} from "./panelModel";
import {
  blocksLookups,
  cutPoints,
  linearScale,
  nameBytes,
  quicNotes,
  readableScale,
  routingBlocks,
  takenNote,
  tcpNotes,
  udpNotes,
  udpPayloadCut,
  udpPayloadKey,
  wssizeRewrites,
  type Note,
} from "./previewModel";

type Protocol = "tcp" | "udp";

export type PacketsInputs = {
  protocol?: Protocol;
  addressKnown?: boolean;
  draw?: number;
  host?: string;
  udpSample?: UdpSample;
};

const hostFilter = createFilterOptions<string>({ limit: 50 });

interface PacketsTabProps {
  config: B4SetConfig;
  escalationDomains?: string[];
  queueMode?: string;
  skipSetup?: boolean;
  queueMark?: number;
  callsSession: CallsSession;
  onCallsSessionChange: (session: CallsSession) => void;
  inputs: PacketsInputs;
  onInputsChange: Dispatch<SetStateAction<PacketsInputs>>;
  onChange: (
    field: string,
    value: string | number | boolean | string[] | number[] | undefined,
  ) => void;
  onTab: (tab: EditorTab, sub?: string) => void;
}

const STRATEGY_KEY: Record<string, string> = {
  tcp: "strategyTcp",
  ip: "strategyIp",
  tls: "strategyTls",
  oob: "strategyOob",
  none: "strategyNone",
  combo: "strategyCombo",
  hybrid: "strategyHybrid",
  disorder: "strategyDisorder",
  extsplit: "strategyExtSplit",
  firstbyte: "strategyFirstByte",
};

const PAYLOAD_KEY: Record<FakingPayloadType, string> = {
  [FakingPayloadType.RANDOM]: "payloadRandom",
  [FakingPayloadType.CUSTOM]: "payloadCustom",
  [FakingPayloadType.DEFAULT]: "payloadGoogle",
  [FakingPayloadType.DEFAULT2]: "payloadVk",
  [FakingPayloadType.CAPTURE]: "payloadFile",
  [FakingPayloadType.ZERO]: "payloadZeros",
  [FakingPayloadType.INVERTED]: "payloadInverted",
  [FakingPayloadType.DOMAIN]: "payloadDomainOption",
  [FakingPayloadType.STUN]: "payloadStun",
};

const UDP_SAMPLES: UdpSample[] = ["game", "stun", "discord"];

const UDP_SAMPLE_LINE: Partial<Record<PreviewUdp["match"], string>> = {
  address: "sets.packets.sampleUdpAddress",
  learned: "sets.packets.sampleUdpLearned",
};

const Stage = ({
  title,
  add,
  children,
}: {
  title: string;
  add?: React.ReactNode;
  children: React.ReactNode;
}) => (
  <Box>
    <Stack direction="row" sx={{ alignItems: "center", px: 1 }}>
      <Typography variant="overline" sx={{ color: colors.text.disabled }}>
        {title}
      </Typography>
      {add}
    </Stack>
    {children}
  </Box>
);

const Lines = ({ lines }: { lines: string[] }) =>
  lines.length ? (
    <Stack spacing={0.5} sx={{ px: 1, overflowWrap: "anywhere" }}>
      {lines.map((l) => (
        <Typography
          key={l}
          variant="body2"
          sx={{ color: colors.text.secondary }}
        >
          {l}
        </Typography>
      ))}
    </Stack>
  ) : null;

const NoteLines = ({
  notes,
  view,
  onLink,
}: {
  notes: Note[];
  view: GateView;
  onLink: (link: NoteLink, el: HTMLElement) => void;
}) => {
  const { t } = useTranslation();
  if (!notes.length) return null;
  return (
    <Stack spacing={0.5} sx={{ px: 1, overflowWrap: "anywhere", alignItems: "flex-start" }}>
      {notes.map(([key, values]) => {
        const text = values
          ? t(`sets.packets.note.${key}`, values)
          : t(`sets.packets.note.${key}`);
        const link = noteLink(key, view);
        return link ? (
          <Link
            key={key}
            component="button"
            type="button"
            variant="body2"
            sx={{ textAlign: "left" }}
            onClick={(e) => onLink(link, e.currentTarget)}
          >
            {text}
          </Link>
        ) : (
          <Typography key={key} variant="body2" sx={{ color: colors.text.secondary }}>
            {text}
          </Typography>
        );
      })}
    </Stack>
  );
};

const MARKED = '[aria-current="true"]';

type Reveal = { row: "opener" | "marked"; after?: SetPreview | null };

type FocusMemo = {
  opener: HTMLElement | null;
  list: HTMLElement | null;
  inPanel: boolean;
};

function focusBack(
  panel: HTMLElement | null,
  drawing: HTMLElement | null,
  memo: FocusMemo,
) {
  const now = document.activeElement;
  const lost = !now || now === document.body;
  if (lost ? !memo.inPanel : !panel?.contains(now)) return;
  const live = memo.opener?.isConnected ? memo.opener : null;
  const listed = memo.list?.isConnected
    ? [...memo.list.querySelectorAll<HTMLElement>(":scope > [role=button], :scope > button")]
    : [];
  const near = listed.length
    ? listed
    : [...(drawing?.querySelectorAll<HTMLElement>("[role=button]") ?? [])];
  const back =
    (live?.matches(MARKED) ? live : drawing?.querySelector<HTMLElement>(MARKED)) ??
    live ??
    near.at(-1);
  back?.focus();
}

export const PacketsTab = ({
  config,
  escalationDomains,
  queueMode,
  skipSetup,
  queueMark,
  callsSession,
  onCallsSessionChange,
  inputs,
  onInputsChange,
  onChange,
  onTab,
}: PacketsTabProps) => {
  const { t } = useTranslation();
  const { protocol = "tcp", addressKnown = true, draw = 1, host = "", udpSample = null } = inputs;
  const [sampleHost, setSampleHost] = useState("");
  const [preview, setPreview] = useState<SetPreview | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [mapWidth, setMapWidth] = useState(0);
  const [target, setTarget] = useState<OpenPanel | null>(null);
  const [viewH, setViewH] = useState(() => window.innerHeight);
  const wide = useMediaQuery(useTheme().breakpoints.up(1400));
  const room = useLabelRoom(
    preview ? nameBytes(protocol === "udp" ? (preview.quic ?? {}) : preview) : undefined,
    mapWidth,
  );
  const rowRef = useRef<HTMLDivElement>(null);
  const drawingRef = useRef<HTMLDivElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const memoRef = useRef<FocusMemo>({ opener: null, list: null, inPanel: false });
  const revealRef = useRef<Reveal | null>(null);
  const wasWide = useRef(wide);

  useEffect(() => {
    let view = rowRef.current?.parentElement ?? null;
    while (view && getComputedStyle(view).overflowY !== "auto") view = view.parentElement;
    if (!view) return;
    const box = view;
    const watch = new ResizeObserver(() => setViewH(box.clientHeight));
    watch.observe(box);
    return () => watch.disconnect();
  }, []);

  useEffect(() => {
    const request = new AbortController();
    const timer = setTimeout(() => {
      setLoading(true);
      setsApi.preview(config, addressKnown, host.trim(), udpSample, draw, request.signal).then(
        (p) => {
          if (request.signal.aborted) return;
          setPreview(p);
          if (!p.syn_changes)
            onInputsChange((v) => (v.addressKnown === false ? { ...v, addressKnown: true } : v));
          if (!host.trim()) setSampleHost(p.domain);
          setError(null);
          setLoading(false);
        },
        (e: unknown) => {
          if (request.signal.aborted) return;
          setError(e instanceof Error ? e.message : String(e));
          setLoading(false);
        },
      );
    }, 300);
    return () => {
      request.abort();
      clearTimeout(timer);
    };
  }, [config, addressKnown, host, draw, udpSample, onInputsChange]);

  const strategy = preview?.strategy ?? config.fragmentation.strategy;
  const panelConfig = { ...config, quicEscalated: preview?.quic_host_match === "escalated" };
  const open = (to: PanelTarget, el: HTMLElement, row?: RowPick) => {
    const next = openPanel(to, strategy, panelConfig, row);
    memoRef.current.opener = el;
    memoRef.current.list = el.parentElement;
    memoRef.current.inPanel = false;
    revealRef.current = next && !wide ? { row: "opener" } : null;
    setTarget(next);
  };
  const follow = (link: NoteLink, el: HTMLElement) => {
    if ("to" in link) return open(link.to, el);
    setTarget(null);
    onTab(link.tab, link.sub);
  };
  const quic = preview?.quic;
  const quicPackets = quic?.packets ?? [];
  const coalesced = quicPackets.some((p) => p.step === "coalesced");
  const label = (to: PanelTarget) => t(panelTitle(to, coalesced));
  const add = (item: AddItem, el: HTMLElement, row?: RowPick) => {
    onChange(item.path, item.value);
    open(item.to, el, row);
    revealRef.current = { row: "marked", after: preview };
  };
  const sections = shownSections(target, panelConfig);
  if (target && !sections.length) setTarget(null);
  const shown = target && sections.length > 0 ? target : null;
  const panelOpen = shown !== null;
  useEffect(() => {
    if (!panelOpen) return;
    const memo = memoRef.current;
    const track = (e: Event) => {
      memo.inPanel =
        e.target instanceof Node && !!panelRef.current?.contains(e.target);
    };
    const close = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;
      if (e.isComposing || e.keyCode === 229) return;
      focusBack(panelRef.current, drawingRef.current, memo);
      setTarget(null);
    };
    document.addEventListener("focusin", track);
    document.addEventListener("pointerdown", track, true);
    document.addEventListener("keydown", close);
    return () => {
      document.removeEventListener("focusin", track);
      document.removeEventListener("pointerdown", track, true);
      document.removeEventListener("keydown", close);
    };
  }, [panelOpen]);
  useEffect(() => {
    const narrowed = wasWide.current && !wide;
    wasWide.current = wide;
    const want: Reveal | null = revealRef.current ?? (narrowed ? { row: "marked" } : null);
    if (!want || !shown || (want.row === "marked" && preview === want.after)) return;
    const row =
      want.row === "marked"
        ? drawingRef.current?.querySelector<HTMLElement>(MARKED)
        : memoRef.current.opener;
    if (!row?.isConnected) return;
    revealRef.current = null;
    row.scrollIntoView({ behavior: "smooth", block: wide ? "nearest" : "start" });
    if (!document.activeElement || document.activeElement === document.body)
      row.focus({ preventScroll: true });
  }, [preview, shown, wide]);
  const panel = shown && (
    <SettingsPanel
      title={label(shown.to)}
      sections={sections}
      strategy={shown.strategy}
      config={config}
      queueMode={queueMode}
      skipSetup={skipSetup}
      queueMark={queueMark}
      callsSession={callsSession}
      onCallsSessionChange={onCallsSessionChange}
      onChange={onChange}
      onEditor={() => {
        const home = panelHome(shown);
        onTab(home.tab, home.sub);
      }}
      onClose={(keyboard) => {
        if (keyboard)
          focusBack(panelRef.current, drawingRef.current, memoRef.current);
        setTarget(null);
      }}
    />
  );
  const hello = preview?.hello ?? [];
  const syn = preview?.syn ?? [];
  const cuts = cutPoints(hello);
  const scale = readableScale(
    preview?.real_len ?? 0,
    preview?.layout ?? [],
    cuts,
    [preview?.sni_start ?? 0, preview?.sni_end ?? 0],
    room,
  );
  const quicCuts = cutPoints(quicPackets);
  const quicScale = readableScale(
    quic?.len ?? 0,
    quic?.layout ?? [],
    quicCuts,
    [quic?.sni_start ?? 0, quic?.sni_end ?? 0],
    room,
  );
  const faking = config.faking;
  const payloadType =
    (faking.sni_type === FakingPayloadType.CAPTURE && !faking.payload_file) ||
    (faking.sni_type === FakingPayloadType.DOMAIN && !faking.payload_domain?.trim())
      ? FakingPayloadType.DEFAULT
      : faking.sni_type;
  const payloadKey = PAYLOAD_KEY[payloadType];
  const fakePayload = t("sets.packets.badge.payload", {
    name:
      payloadType === FakingPayloadType.CAPTURE
        ? payloadFileName(faking.payload_file)
        : payloadKey
          ? t(`sets.faking.fakeSni.${payloadKey}`)
          : String(payloadType),
  });
  const udpFile = config.udp.fake_payload_file ?? "";
  const udpCaption = (stage: Pick<PreviewQuic, "packets" | "fake_payload_len">) => {
    const key = udpPayloadKey(udpFile, stage.fake_payload_len ?? 0);
    const name = key ? t(key) : payloadFileName(udpFile);
    const cut = udpPayloadCut(stage);
    return cut
      ? t("sets.packets.badge.payloadCut", { name, ...cut })
      : t("sets.packets.badge.payload", { name });
  };
  const hostOptions = Array.from(
    new Set(
      [
        ...(config.targets.sni_domains ?? []),
        ...(escalationDomains ?? []),
      ].filter(
        (d) =>
          d.includes(".") &&
          !d.includes("*") &&
          !d.toLowerCase().startsWith("regexp:"),
      ),
    ),
  );
  const verdicts = error ? undefined : preview;
  const view = verdicts ? { ...verdicts, blocking: routingBlocks(config) } : null;
  const opens = (p: PreviewPacket) => !!view && !!rowPanel(p.step, view, strategy, panelConfig);
  const pick = (p: PreviewPacket, el: HTMLElement, row: RowPick) => {
    const to = view && rowPanel(p.step, view, strategy, panelConfig);
    if (to) open(to, el, row);
  };
  const udp = verdicts?.udp;
  const udpPackets = udp?.packets ?? [];
  const udpScale = readableScale(udp?.len ?? 0, udp?.layout ?? [], [], undefined, room);
  const hostMatch = verdicts?.host_match;
  const shownMatch =
    protocol === "udp" && hostMatch !== "invalid"
      ? verdicts?.quic_host_match
      : hostMatch;
  const blocks = blocksLookups(config, shownMatch);
  const taken = verdicts ? takenNote(verdicts, protocol) : undefined;
  const elsewhere = !!taken && !taken.drawn;
  const outsideTls = protocol === "tcp" && !elsewhere && !!verdicts?.outside_tls_filter;
  const drawn =
    view &&
    !elsewhere &&
    !outsideTls &&
    (!shownMatch ||
      shownMatch === "address" ||
      shownMatch === "learned" ||
      shownMatch === "escalated" ||
      shownMatch === "invalid")
      ? view
      : null;
  const mapOpen = (
    to: "hello_map" | "quic_map" | "udp_map",
    packets: PreviewPacket[],
    stage?: RowStage,
  ) => {
    const can = view && mapTarget(to, view);
    return {
      onOpen: can ? (el: HTMLElement) => open(can, el) : undefined,
      opened: shown?.to === to && markedRow(packets, shown, stage) < 0,
    };
  };
  const addMenu = (stage: AddStage, title: string) =>
    view && (
      <AddMenu
        stage={title}
        items={addItems(stage, view, config)}
        label={label}
        onAdd={(item, el) =>
          add(item, el, stage === "quic" || stage === "udp" ? { nth: 0, stage } : undefined)
        }
      />
    );
  const pickIn = (stage: RowStage) => (p: PreviewPacket, el: HTMLElement, row: RowPick) =>
    pick(p, el, { ...row, stage });
  const handshake = (adds?: boolean) => syn.length > 0 && (
    <Stage
      title={t("sets.packets.stage.handshake")}
      add={adds && addMenu("handshake", t("sets.packets.stage.handshake"))}
    >
      <PacketRows
        packets={syn}
        scale={linearScale(0)}
        cuts={[]}
        marked={markedRow(syn, shown)}
        opens={opens}
        onPick={pick}
      />
    </Stage>
  );

  return (
    <Stack spacing={3}>
      <Box ref={rowRef} sx={{ display: "flex", gap: 2, alignItems: "flex-start" }}>
        <Box
          ref={drawingRef}
          sx={{ flex: 1, minWidth: 0 }}
          onKeyDownCapture={(e) => {
            if (
              e.key === "Enter" &&
              e.repeat &&
              e.target instanceof Element &&
              e.target.matches("[role=button], [role=menuitem], button")
            ) {
              e.preventDefault();
              e.stopPropagation();
            }
          }}
        >
          <B4Section
            title={t("sets.packets.title")}
            description={t("sets.packets.description")}
            icon={<PacketsIcon />}
            action={
              <Tooltip title={t("sets.packets.drawAgainHint")}>
                <span>
                  <Button
                    size="small"
                    variant="outlined"
                    startIcon={
                      loading ? <CircularProgress size={14} /> : <RefreshIcon />
                    }
                    disabled={loading}
                    onClick={() => onInputsChange((v) => ({ ...v, draw: (v.draw ?? 1) + 1 }))}
                  >
                    {t("sets.packets.drawAgain")}
                  </Button>
                </span>
              </Tooltip>
            }
          >
            <Stack spacing={2}>
              <Stack
                direction="row"
                spacing={2}
                useFlexGap
                sx={{ px: 1, flexWrap: "wrap", alignItems: "flex-start" }}
              >
                <ToggleButtonGroup
                  size="small"
                  exclusive
                  value={protocol}
                  onChange={(_, next: Protocol | null) => {
                    if (!next) return;
                    onInputsChange((v) => ({ ...v, protocol: next }));
                    setTarget(null);
                  }}
                  aria-label={t("sets.packets.protocol")}
                >
                  <ToggleButton value="tcp">
                    {t("sets.editor.tabs.tcp")}
                  </ToggleButton>
                  <ToggleButton value="udp">
                    {t("sets.editor.tabs.udp")}
                  </ToggleButton>
                </ToggleButtonGroup>
                <Autocomplete
                  freeSolo
                  size="small"
                  options={hostOptions}
                  filterOptions={hostFilter}
                  inputValue={host}
                  onInputChange={(_, value) => onInputsChange((v) => ({ ...v, host: value }))}
                  sx={{ flex: 1, minWidth: 220, maxWidth: 420 }}
                  renderInput={(params) => (
                    <B4TextField
                      {...params}
                      label={t("sets.packets.host")}
                      placeholder={sampleHost}
                      error={hostMatch === "invalid"}
                      helperText={
                        hostMatch === "invalid"
                          ? t("sets.packets.hostInvalid")
                          : undefined
                      }
                    />
                  )}
                />
              </Stack>
              {error && (
                <B4Alert severity="error">
                  {t("sets.packets.error", { message: error })}
                </B4Alert>
              )}
              {!preview && !error && <CircularProgress size={20} />}
              {taken && view && <NoteLines notes={[taken.note]} view={view} onLink={follow} />}
              {!taken && shownMatch && shownMatch !== "invalid" && preview && (
                <Lines
                  lines={[
                    t(`sets.packets.note.host_${shownMatch}`, {
                      host: preview.domain,
                      set: preview.escalated_from,
                    }),
                  ]}
                />
              )}
              {outsideTls && verdicts && (
                <>
                  <NoteLines
                    notes={[
                      ...(shownMatch === "tls_filter"
                        ? []
                        : [["tlsFilter", { host: verdicts.domain }] as Note]),
                      ...(wssizeRewrites(config) && verdicts.tun
                        ? [["wssizeTun"] as Note]
                        : []),
                    ]}
                    view={verdicts}
                    onLink={follow}
                  />
                  {handshake()}
                  {!verdicts.untouched && hello.length > 0 && (
                    <Stage title={t("sets.packets.stage.hello")}>
                      <PacketRows
                        packets={hello}
                        scale={scale}
                        cuts={cuts}
                        showWindow
                        server={!verdicts.truncated}
                        fakePayload={fakePayload}
                        marked={markedRow(hello, shown)}
                        opens={opens}
                        onPick={pick}
                      />
                    </Stage>
                  )}
                </>
              )}
              {drawn && protocol === "tcp" && (
                <>
                  <Box sx={{ px: 1, overflowWrap: "anywhere" }}>
                    <Typography
                      variant="body2"
                      sx={{ color: colors.text.secondary }}
                    >
                      {t("sets.packets.sample", { domain: drawn.domain })}
                    </Typography>
                    {drawn.strategy && (
                      <Typography
                        variant="body2"
                        sx={{ color: colors.text.secondary }}
                      >
                        {t("sets.packets.method", {
                          name: STRATEGY_KEY[drawn.strategy]
                            ? t(
                                `sets.tcp.splitting.${STRATEGY_KEY[drawn.strategy]}`,
                              )
                            : drawn.strategy,
                        })}
                      </Typography>
                    )}
                  </Box>
                  <NoteLines
                    notes={tcpNotes(
                      drawn,
                      wssizeRewrites(config),
                      blocks,
                    )}
                    view={drawn}
                    onLink={follow}
                  />
                  {drawn.syn_match === "known" &&
                    drawn.syn_changes &&
                    hostMatch !== "address" &&
                    hostMatch !== "learned" &&
                    !drawn.routed &&
                    !drawn.blocked &&
                    !drawn.port_filter && (
                      <Box sx={{ px: 1 }}>
                        <B4Switch
                          label={t("sets.packets.addressKnown")}
                          description={t("sets.packets.addressKnownHelp")}
                          checked={addressKnown}
                          onChange={(checked: boolean) => onInputsChange((v) => ({ ...v, addressKnown: checked }))}
                        />
                      </Box>
                    )}
                  {handshake(true)}
                  {hello.length > 0 && (
                    <Stage
                      title={t("sets.packets.stage.hello")}
                      add={addMenu("hello", t("sets.packets.stage.hello"))}
                    >
                      <HelloMap
                        title={t("sets.packets.step.hello")}
                        layout={drawn.layout ?? []}
                        scale={scale}
                        sniStart={drawn.sni_start}
                        sniEnd={drawn.sni_end}
                        sni={nameBytes(drawn)}
                        cuts={cuts}
                        onWidth={setMapWidth}
                        onCut={hasPanel("cut", strategy, panelConfig) ? (el) => open("cut", el) : undefined}
                        cutsMarked={shown?.to === "cut"}
                        {...mapOpen("hello_map", hello)}
                      />
                      <Box sx={{ mt: 1 }}>
                        <PacketRows
                          packets={hello}
                          scale={scale}
                          cuts={cuts}
                          fakePayload={fakePayload}
                          name={nameBytes(drawn)}
                          width={mapWidth}
                          showWindow={
                            drawn.wssize && (config.tcp.wssize?.window ?? 0) > 0
                          }
                          server={!drawn.truncated}
                          marked={markedRow(hello, shown)}
                          opens={opens}
                          onPick={pick}
                        />
                      </Box>
                    </Stage>
                  )}
                </>
              )}
              {drawn && protocol === "udp" && (
                <>
                  {quic && (
                    <Typography
                      variant="body2"
                      sx={{
                        color: colors.text.secondary,
                        px: 1,
                        overflowWrap: "anywhere",
                      }}
                    >
                      {t("sets.packets.sampleQuic", { domain: drawn.domain })}
                    </Typography>
                  )}
                  {quic && (
                    <NoteLines
                      notes={quicNotes(
                        quic,
                        blocks,
                        routingBlocks(config),
                      )}
                      view={drawn}
                      onLink={follow}
                    />
                  )}
                  {quic && (
                    <Stage
                      title={t("sets.packets.stage.quic")}
                      add={addMenu("quic", t("sets.packets.stage.quic"))}
                    >
                      <HelloMap
                        title={t(
                          coalesced
                            ? "sets.packets.step.coalesced"
                            : "sets.packets.step.initial",
                        )}
                        layout={quic.layout ?? []}
                        scale={quicScale}
                        sniStart={quic.sni_start}
                        sniEnd={quic.sni_end}
                        sni={nameBytes(quic)}
                        cuts={quicCuts}
                        onWidth={setMapWidth}
                        {...mapOpen("quic_map", quicPackets, "quic")}
                      />
                      {quicPackets.length > 0 && (
                        <Box sx={{ mt: 1 }}>
                          <PacketRows
                            packets={quicPackets}
                            scale={quicScale}
                            cuts={quicCuts}
                            server={!quic.truncated}
                            fakePayload={udpCaption(quic)}
                            marked={markedRow(quicPackets, shown, "quic")}
                            opens={opens}
                            onPick={pickIn("quic")}
                          />
                        </Box>
                      )}
                    </Stage>
                  )}
                </>
              )}
              {protocol === "udp" && udp && view && (
                <Stage
                  title={t("sets.packets.stage.udp")}
                  add={addMenu("udp", t("sets.packets.stage.udp"))}
                >
                  <Stack spacing={1}>
                    {udp.port > 0 && (
                      <>
                        <Box sx={{ px: 1 }}>
                          <ToggleButtonGroup
                            size="small"
                            exclusive
                            value={udpSample ?? udp.sample}
                            onChange={(_, next: UdpSample | null) => {
                              if (next) onInputsChange((v) => ({ ...v, udpSample: next }));
                            }}
                            aria-label={t("sets.packets.udpSample.label")}
                          >
                            {UDP_SAMPLES.map((s) => (
                              <ToggleButton key={s} value={s}>
                                {t(`sets.packets.udpSample.${s}`)}
                              </ToggleButton>
                            ))}
                          </ToggleButtonGroup>
                        </Box>
                        <Typography
                          variant="body2"
                          sx={{
                            color: colors.text.secondary,
                            px: 1,
                            overflowWrap: "anywhere",
                          }}
                        >
                          {t(UDP_SAMPLE_LINE[udp.match] ?? "sets.packets.sampleUdp", {
                            sample: t(`sets.packets.udpSampleName.${udp.sample}`),
                            port: udp.port,
                          })}
                        </Typography>
                      </>
                    )}
                    <NoteLines
                      notes={udpNotes(udp, view.blocking)}
                      view={view}
                      onLink={follow}
                    />
                    {udp.port > 0 && (
                      <HelloMap
                        title={t(`sets.packets.udpSample.${udp.sample}`)}
                        layout={udp.layout ?? []}
                        scale={udpScale}
                        sniStart={0}
                        sniEnd={0}
                        cuts={[]}
                        onWidth={drawn && quic ? undefined : setMapWidth}
                        {...mapOpen("udp_map", udpPackets, "udp")}
                      />
                    )}
                  </Stack>
                  {udpPackets.length > 0 && (
                    <Box sx={{ mt: 1 }}>
                      <PacketRows
                        packets={udpPackets}
                        scale={udpScale}
                        cuts={[]}
                        server={!udp.truncated}
                        fakePayload={udpCaption(udp)}
                        marked={markedRow(udpPackets, shown, "udp")}
                        opens={opens}
                        onPick={pickIn("udp")}
                      />
                    </Box>
                  )}
                </Stage>
              )}
            </Stack>
          </B4Section>
        </Box>
        {wide && panel && (
          <Box
            ref={panelRef}
            sx={{
              width: 420,
              flexShrink: 0,
              position: "sticky",
              top: 8,
              maxHeight: viewH - 16,
              overflowY: "auto",
              pb: 9,
            }}
          >
            {panel}
          </Box>
        )}
      </Box>
      {!wide && panel && (
        <Slide in direction="up" appear>
          <Box
            ref={panelRef}
            sx={{
              position: "sticky",
              bottom: -16,
              zIndex: 2,
              maxHeight: viewH * 0.55,
              overflowY: "auto",
              pb: 9,
              bgcolor: colors.background.paper,
              boxShadow: 8,
            }}
          >
            {panel}
          </Box>
        </Slide>
      )}
    </Stack>
  );
};
