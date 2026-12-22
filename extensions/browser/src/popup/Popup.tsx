import { type ReactNode, useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Alert,
  Box,
  Button,
  Checkbox,
  Chip,
  CircularProgress,
  LinearProgress,
  List,
  ListItem,
  Stack,
  TextField,
  Typography,
} from "@mui/material";
import {
  Add as AddIcon,
  Block as BlockedIcon,
  CheckCircle as SuccessIcon,
  ErrorOutline as UncoveredIcon,
  ExpandLess as ExpandLessIcon,
  ExpandMore as ExpandMoreIcon,
  HubOutlined as HubIcon,
  InfoOutlined as InfoOutlinedIcon,
  OpenInNew as OpenIcon,
  Refresh as RefreshIcon,
  Science as DiscoveryIcon,
  SkipNext as NextIcon,
  SwapHoriz as MoveIcon,
  ToggleOff as ToggleOffIcon,
  Undo as UndoIcon,
  VisibilityOffOutlined as HiddenIcon,
} from "@mui/icons-material";
import { colors } from "@design";
import {
  B4Error,
  B4Set,
  blocks,
  call,
  ENGINE_SETTINGS,
  engineName,
  HUB_SETTINGS,
  HubApplied,
  HubGroupApplied,
  HubOffer,
  ipPriority,
  Moved,
  openOffers,
  routes,
  saveAddress,
  scoped,
  setRevision,
  switchable,
  switched,
  switchProfile,
} from "@/api";
import {
  CURRENT_PRESET,
  ended,
  groupSites,
  pinsFor,
  probeHost,
  probeUrl,
  rerunBody,
  setFor,
  setRunUrls,
  similarTarget,
  SimilarSet,
  StrategyGroup,
} from "@/discovery";
import {
  addressFirst,
  addressSet,
  checkStatus,
  claimFor,
  handlerOf,
  hostOf,
  keptBy,
  LineKind,
  lineOf,
  moves,
  nextDeadline,
  offersRerun,
  offersTurnOn,
  pageStatus,
  Quiet,
  readsFeed,
  since,
  SiteGroup,
  siteOf,
  sites,
  siteVerdict,
  TabState,
  troubled,
  unseen,
  Verdict,
} from "@/hosts";
import { describeError, t } from "@/i18n";
import { Header } from "@/ui/Header";
import { LoginForm } from "@/ui/LoginForm";
import { ResultCard } from "@/ui/ResultCard";
import { CONTROL_HEIGHT, countPill, fieldSx, rowAction, textAction, type } from "@/ui/styles";
import { aside, changedSet, inScope, keptKey, returned, Undo, undoRequest, undoSets } from "@/undo";
import { DiscoveryPanel } from "./DiscoveryPanel";
import { useHubOffers } from "./hub";
import {
  canKeepOpen,
  currentTabId,
  inWindow,
  loadLocal,
  loadPopup,
  PopupData,
  readTab,
  rowsOf,
  tabKey,
  windowKey,
  withTab,
} from "./load";
import { NetLookup, useNetwork } from "./net";
import { NetList } from "./NetList";
import { usePlans, useRun } from "./run";

const LIVE_MS = 300;
const GRACE_MS = 400;
const HOSTS_LINE = 48;

const VERDICT_LOOK: Record<LineKind, { icon: typeof SuccessIcon; color: string }> = {
  handled: { icon: SuccessIcon, color: colors.state.success },
  address: { icon: SuccessIcon, color: colors.state.success },
  routed: { icon: SuccessIcon, color: colors.state.success },
  scoped: { icon: InfoOutlinedIcon, color: colors.state.info },
  listed: { icon: InfoOutlinedIcon, color: colors.state.info },
  disabled: { icon: ToggleOffIcon, color: colors.state.warning },
  none: { icon: UncoveredIcon, color: colors.secondary },
};

type Counts = Record<string, { fail: number; ok: number }>;

interface Result {
  status: "ok" | "warning" | "error";
  text: string;
  notes?: string[];
  before?: Counts;
  open?: string;
  undo?: Undo;
}

interface Check {
  before: Counts;
  since: number;
  undo?: Undo;
  done?: string;
}

interface Kept {
  page: string;
  address: string;
  profile: string;
  result: Result;
  since?: number;
}

const REPORT_MAX_HEIGHT = 300;

const openSettings = () => void chrome.runtime.openOptionsPage();

async function openTab(url: string, tabId: number | null) {
  const home = inWindow && tabId ? await chrome.tabs.get(tabId).catch(() => null) : null;
  await chrome.tabs.create({ url, windowId: home?.windowId });
  if (home) void chrome.windows.update(home.windowId, { focused: true });
}

let opening = false;

async function keepOpen(tabId: number) {
  if (opening) return;
  opening = true;
  const key = windowKey(tabId);
  const known = (await chrome.storage.session.get<Record<string, number | undefined>>(key))[key];
  const shown = known ? await chrome.windows.update(known, { focused: true }).catch(() => null) : null;
  if (!shown) {
    await chrome.storage.session.set({ [key]: 0 });
    const url = chrome.runtime.getURL(`popup.html?tabId=${tabId}&window=1`);
    await chrome.windows.create({ url, type: "popup", width: 420, height: 640 });
  }
  window.close();
}

interface IconNoteProps {
  icon: typeof SuccessIcon;
  color?: string;
  text: string;
  title?: string;
}

function IconNote({ icon: Icon, color = colors.text.secondary, text, title }: Readonly<IconNoteProps>) {
  return (
    <Stack direction="row" spacing={0.75} alignItems="flex-start" title={title} sx={{ minWidth: 0 }}>
      <Icon sx={{ fontSize: 16, color, mt: "1px" }} />
      <Typography sx={{ ...type.note, overflowWrap: "anywhere" }}>{text}</Typography>
    </Stack>
  );
}

function VerdictLine({ line, quiet }: Readonly<{ line: { kind: LineKind; set: string }; quiet?: boolean }>) {
  const text = t(`verdict_${line.kind}`, [line.set]);
  if (quiet) return <Typography sx={{ ...type.note, overflowWrap: "anywhere" }}>{text}</Typography>;
  const { icon, color } = VERDICT_LOOK[line.kind];
  return <IconNote icon={icon} color={color} text={text} />;
}

function brief(names: string[]): { names: string; rest: number } {
  let shown = 1;
  while (shown < names.length && names.slice(0, shown + 1).join(", ").length <= HOSTS_LINE) shown++;
  return { names: names.slice(0, shown).join(", "), rest: names.length - shown };
}

const hostsLine = (g: SiteGroup) => (g.hosts.length === 1 && g.hosts[0] === g.site ? null : brief(g.hosts));

function briefText(list: string[]): string {
  const { names, rest } = brief(list);
  return names + (rest ? ` +${rest}` : "");
}

interface SiteRowProps {
  group: SiteGroup;
  line: { kind: LineKind; set: string } | null;
  quiet: boolean;
  gutter: boolean;
  tickable: boolean;
  picked: boolean;
  onToggle: () => void;
  onHide?: () => void;
  offer?: { title: string; group: boolean; disabled: boolean; onApply: () => void; more: number; onMore: () => void };
  rerun?: { disabled: boolean; onClick: () => void };
  enable?: { disabled: boolean; onClick: () => void };
  net?: {
    open: boolean;
    onToggle: () => void;
    addresses: (host: string) => string[] | undefined;
    lookups: Record<string, NetLookup>;
  };
}

function SiteRow({
  group,
  line,
  quiet,
  gutter,
  tickable,
  picked,
  onToggle,
  onHide,
  offer,
  rerun,
  enable,
  net,
}: Readonly<SiteRowProps>) {
  const id = `site-${group.site}`;
  const netId = `net-${group.site}`;
  const hosts = hostsLine(group);
  return (
    <ListItem disableGutters divider alignItems="flex-start" sx={{ py: 1.25, "&:last-of-type": { borderBottom: 0 } }}>
      {gutter && (
        <Box sx={{ width: 30, flexShrink: 0 }}>
          {tickable && (
            <Checkbox
              size="small"
              checked={picked}
              onChange={onToggle}
              slotProps={{ input: { id } }}
              sx={{ p: 0.5, ml: -0.75, mt: -0.25 }}
            />
          )}
        </Box>
      )}
      <Stack spacing={0.75} sx={{ minWidth: 0, flex: 1 }}>
        <Box>
          <Stack direction="row" spacing={1} alignItems="center" justifyContent="space-between">
            <Typography
              component={tickable ? "label" : "div"}
              htmlFor={tickable ? id : undefined}
              sx={{ ...type.site, minWidth: 0, cursor: tickable ? "pointer" : "default" }}
            >
              {group.site}
            </Typography>
            {net && (
              <Button
                size="small"
                color="inherit"
                endIcon={net.open ? <ExpandLessIcon /> : <ExpandMoreIcon />}
                aria-expanded={net.open}
                aria-controls={netId}
                sx={{ ...rowAction, color: "text.secondary" }}
                onClick={net.onToggle}
              >
                {t("network")}
              </Button>
            )}
          </Stack>
          {hosts && (
            <Typography component="div" title={group.hosts.join(", ")} sx={{ ...type.hosts, display: "flex" }}>
              <Box component="span" sx={{ minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                {hosts.names}
              </Box>
              {hosts.rest > 0 && (
                <Box component="span" sx={{ flexShrink: 0, whiteSpace: "pre" }}>
                  {` +${hosts.rest}`}
                </Box>
              )}
            </Typography>
          )}
        </Box>
        {(group.fail > 0 || group.waiting) && (
          <Stack direction="row" spacing={1} alignItems="center" justifyContent="space-between">
            <Stack direction="row" alignItems="center" useFlexGap flexWrap="wrap" sx={{ gap: 0.75, minWidth: 0 }}>
              {group.errors.map((error) => (
                <Chip key={error} size="small" color="error" variant="outlined" label={t(`err_${error}`)} />
              ))}
              {group.waiting && <Chip size="small" color="warning" variant="outlined" label={t("noAnswer")} />}
              {group.fail > 0 && group.ok > 0 && (
                <Typography sx={type.note}>
                  {t("partlyFailed", [String(group.fail), String(group.fail + group.ok)])}
                </Typography>
              )}
            </Stack>
            {onHide && (
              <Button size="small" color="inherit" sx={{ ...rowAction, color: "text.secondary" }} onClick={onHide}>
                {t("hide")}
              </Button>
            )}
          </Stack>
        )}
        {line && (
          <Stack direction="row" spacing={1} alignItems="center" justifyContent="space-between">
            <VerdictLine line={line} quiet={quiet} />
            {rerun && (
              <Button
                size="small"
                color="secondary"
                startIcon={<DiscoveryIcon />}
                disabled={rerun.disabled}
                sx={rowAction}
                onClick={rerun.onClick}
              >
                {t("discovery")}
              </Button>
            )}
            {enable && (
              <Button size="small" color="secondary" disabled={enable.disabled} sx={rowAction} onClick={enable.onClick}>
                {t("turnOn")}
              </Button>
            )}
          </Stack>
        )}
        {offer && (
          <Stack direction="row" spacing={1} alignItems="center" justifyContent="space-between">
            <IconNote icon={HubIcon} text={t(offer.group ? "hubGroupOffer" : "hubOffer", [offer.title])} />
            <Stack direction="row" spacing={1.5} alignItems="center" sx={{ flexShrink: 0 }}>
              {offer.more > 0 && (
                <Button
                  size="small"
                  color="inherit"
                  title={t("openInB4")}
                  sx={{ ...rowAction, color: "text.secondary" }}
                  onClick={offer.onMore}
                >
                  {t("hubMore", [String(offer.more)])}
                </Button>
              )}
              <Button size="small" color="secondary" disabled={offer.disabled} sx={rowAction} onClick={offer.onApply}>
                {t("apply")}
              </Button>
            </Stack>
          </Stack>
        )}
        {net?.open && (
          <NetList
            id={netId}
            site={group.site}
            hosts={group.hosts}
            addresses={net.addresses}
            lookups={net.lookups}
          />
        )}
      </Stack>
    </ListItem>
  );
}

interface CheckPanelProps {
  check: Check;
  tab?: TabState;
  b4Host: string;
  quiet: Quiet;
  loading: boolean;
  onClose: () => void;
  another?: ReactNode;
  children?: ReactNode;
}

function CheckPanel({ check, tab, b4Host, quiet, loading, onClose, another, children }: Readonly<CheckPanelProps>) {
  const loaded = since(tab, check.since);
  const now = sites(loaded, Date.now(), b4Host, quiet);
  const rows = Object.entries(check.before).map(([site, before]) => {
    const { fail, ok, waiting } = now.find((g) => g.site === site) ?? { fail: 0, ok: 0, waiting: false };
    return { site, before, fail, ok, waiting, answer: pageStatus(loaded, site) };
  });
  const next = troubled(rows) ? another : undefined;
  return (
    <ResultCard
      status={checkStatus(rows, loading)}
      title={t("reloadCheck")}
      onClose={onClose}
      subtitle={
        <>
          {check.done && <Box>{check.done}</Box>}
          {rows.map((row) => (
            <Box key={row.site}>
              <Box component="span" sx={{ ...type.mono, color: colors.text.primary }}>
                {row.site}
              </Box>{" "}
              {row.answer ? t("answers", [String(row.answer)]) : checkText(row.before, row)}
            </Box>
          ))}
        </>
      }
    >
      {(loading || children || next) && (
        <>
          {loading && <LinearProgress color="secondary" sx={{ mb: children || next ? 1.5 : 0 }} />}
          <Stack direction="row" useFlexGap flexWrap="wrap" alignItems="center" sx={{ gap: 1 }}>
            {next}
            {children}
          </Stack>
        </>
      )}
    </ResultCard>
  );
}

function checkText(before: Counts[string], after: Pick<SiteGroup, "fail" | "ok" | "waiting">): string {
  if (after.waiting && after.fail === 0) return t("noAnswer");
  if (after.fail + after.ok === 0) return t("checkWaiting");
  return t("checkCounts", [String(before.fail), String(after.fail), String(after.ok)]);
}

function useTabLoading(tabId: number | null): boolean {
  const [loading, setLoading] = useState(false);
  useEffect(() => {
    if (!tabId) return undefined;
    const onUpdated = (id: number, info: { status?: string }) => {
      if (id === tabId && info.status) setLoading(info.status === "loading");
    };
    chrome.tabs.onUpdated.addListener(onUpdated);
    chrome.tabs.get(tabId).then(
      (tab) => setLoading(tab.status === "loading"),
      () => setLoading(false),
    );
    return () => chrome.tabs.onUpdated.removeListener(onUpdated);
  }, [tabId]);
  return loading;
}

const movedNotes = (moved?: Moved[] | null): string[] => (moved ?? []).map((m) => t("moved", [m.domain, m.set_name]));

const NAMED_HOSTS = 4;

function hostsNote(hosts: string[]): string[] {
  if (!hosts.length) return [];
  const named = hosts.slice(0, NAMED_HOSTS).join(", ");
  const rest = hosts.length - NAMED_HOSTS;
  return [t("pageHostsAdded", [rest > 0 ? t("andMore", [named, String(rest)]) : named])];
}

const restoredNotes = (moved?: Moved[]): string[] => (moved ?? []).map((m) => t("restored", [m.domain, m.set_name]));

const pageOf = (data: PopupData | null): string => siteOf(hostOf(data?.tab?.page || data?.url || ""));

const checkOf = (card: Result, at: number): Check => ({
  before: card.before ?? {},
  since: at,
  undo: card.undo,
  done: card.undo && card.text,
});

function countsOf(groups: SiteGroup[], names: string[]): Counts {
  return Object.fromEntries(
    groups.filter((g) => names.includes(g.site)).map((g) => [g.site, { fail: g.fail, ok: g.ok }]),
  );
}

export function Popup() {
  const [tabId, setTabId] = useState<number | null>(null);
  const [data, setData] = useState<PopupData | null>(null);
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set());
  const [setId, setSetId] = useState("");
  const [result, setResult] = useState<Result | null>(null);
  const [check, setCheck] = useState<Check | null>(null);
  const [busy, setBusy] = useState(false);
  const [retrying, setRetrying] = useState(false);
  const [netOpen, setNetOpen] = useState<ReadonlySet<string>>(new Set());
  const [spentHub, setSpentHub] = useState<ReadonlySet<string>>(new Set());
  const queue = useRef<Promise<void>>(Promise.resolve());
  const latest = useRef<PopupData | null>(null);
  const discovery = useRun(tabId, data?.access === "token" || data?.access === "open");
  const plans = usePlans(discovery.suite, [...(data?.sets ?? []), ...(data?.off ?? [])]);
  const joins = useMemo(() => {
    const usable = (s: SimilarSet) => (data?.sets ?? []).some((own) => own.id === s.id && !scoped(own) && !blocks(own));
    const found = Object.entries(plans.similar).map(([preset, sets]) => [preset, similarTarget(preset, sets.filter(usable))]);
    return Object.fromEntries(found.filter(([, set]) => set)) as Record<string, SimilarSet>;
  }, [plans.similar, data?.sets]);
  const loading = useTabLoading(tabId);
  const groups = useMemo(() => rowsOf(data), [data]);
  const openHosts = useMemo(
    () => groups.filter((g) => netOpen.has(g.site)).flatMap((g) => g.hosts),
    [groups, netOpen],
  );
  const canWrite = data?.access === "token" || data?.access === "open";
  const verdicts = useMemo(
    () => new Map(groups.map((g) => [g.site, data?.matches ? siteVerdict(g, data.matches) : null] as const)),
    [groups, data],
  );
  const engine = engineName(data?.system);
  const failedAs = (kind: Verdict["kind"]) => (data?.sites ?? []).some((g) => verdicts.get(g.site)?.kind === kind);
  const watch = readsFeed([...verdicts.values()], data?.sets ?? [], !!engine);
  const lineMoves = addressFirst(data?.sets ?? [], !!engine);
  const network = useNetwork(data?.tab, openHosts, watch);
  const uncovered = useMemo(() => {
    if (!canWrite || !data?.matches) return [];
    const open = data.sites.filter((g) => verdicts.get(g.site)?.kind === "none" && verdicts.get(g.site)?.addable);
    return open.map((g) => probeHost(g, data.tab, data.matches));
  }, [canWrite, data, verdicts]);
  const hub = useHubOffers(uncovered);
  const offers = hub.offers;

  const update = useCallback((step: (current: PopupData | null) => Promise<PopupData>) => {
    const run = queue.current.then(async () => {
      const next = await step(latest.current);
      latest.current = next;
      setData(next);
      setSetId((current) => {
        const has = (id: string) => next.sets.some((s) => s.id === id);
        if (has(current)) return current;
        return has(next.lastSet) ? next.lastSet : ((next.sets.find((s) => !blocks(s)) ?? next.sets[0])?.id ?? "");
      });
      setPicked((current) => new Set([...current].filter((site) => rowsOf(next).some((g) => g.site === site))));
    });
    queue.current = run.catch(() => undefined);
    return run;
  }, []);

  const reload = useCallback((id: number) => update(() => loadPopup(id)), [update]);

  const keep = (id: number, kept: Omit<Kept, "page" | "address" | "profile"> | null) => {
    const key = keptKey(id);
    const scope = {
      page: pageOf(latest.current),
      address: latest.current?.address ?? "",
      profile: latest.current?.profile ?? "",
    };
    if (kept) void chrome.storage.session.set({ [key]: { ...kept, ...scope } });
    else void chrome.storage.session.remove(key);
  };

  const show = (next: Result | null) => {
    setResult(next);
    if (tabId && next?.status !== "error") keep(tabId, next?.undo ? { result: next } : null);
  };

  useEffect(() => {
    const restore = async (id: number) => {
      const key = keptKey(id);
      const kept = (await chrome.storage.session.get<Record<string, Kept | undefined>>(key))[key];
      if (!kept) return;
      const now = latest.current;
      const at = { page: pageOf(now), profile: now?.profile ?? "" };
      if (!inScope(kept, now?.address ?? "", at.page, at.profile)) {
        if (!aside(kept, at.page, at.profile)) void chrome.storage.session.remove(key);
      } else if (kept.since) setCheck(checkOf(kept.result, kept.since));
      else setResult(kept.result);
    };
    void currentTabId().then((id) => {
      setTabId(id ?? 0);
      if (!id) return;
      const early = setTimeout(() => {
        void loadLocal(id).then((local) => local.address && setData((current) => current ?? local));
      }, GRACE_MS);
      const loaded = () => {
        clearTimeout(early);
        return restore(id);
      };
      void reload(id).then(loaded, loaded);
    });
  }, [reload]);

  useEffect(() => {
    if (!tabId) return undefined;
    const key = tabKey(tabId);
    let timer: ReturnType<typeof setTimeout> | undefined;
    const onChange = (changes: Record<string, chrome.storage.StorageChange>, area: string) => {
      if (area === "local" && switched(changes)) {
        location.reload();
        return;
      }
      if (area !== "session" || !(key in changes)) return;
      clearTimeout(timer);
      timer = setTimeout(() => {
        void update(async (current) => (current ? withTab(current, await readTab(tabId)) : loadPopup(tabId)));
      }, LIVE_MS);
    };
    chrome.storage.onChanged.addListener(onChange);
    return () => {
      clearTimeout(timer);
      chrome.storage.onChanged.removeListener(onChange);
    };
  }, [tabId, update]);

  useEffect(() => {
    const at = nextDeadline(data?.tab, data?.asOf ?? 0);
    if (!tabId || at === undefined) return undefined;
    const timer = setTimeout(() => {
      void update(async (current) => (current ? withTab(current, current.tab) : loadPopup(tabId)));
    }, at - Date.now());
    return () => clearTimeout(timer);
  }, [data, tabId, update]);

  useEffect(() => {
    if (!inWindow || !tabId) return undefined;
    const key = windowKey(tabId);
    void Promise.all([
      chrome.storage.session.get<Record<string, number>>(key),
      chrome.tabs.get(tabId).catch(() => null),
      chrome.windows.getCurrent(),
    ]).then(([stored, tab, own]) => {
      if (!tab || !(key in stored)) window.close();
      else void chrome.storage.session.set({ [key]: own.id });
    });
    const onRemoved = (id: number) => {
      if (id === tabId) window.close();
    };
    chrome.tabs.onRemoved.addListener(onRemoved);
    return () => chrome.tabs.onRemoved.removeListener(onRemoved);
  }, [tabId]);

  const watchRuns = discovery.watch;
  useEffect(() => {
    if (!inWindow || !tabId) return undefined;
    const onFocus = () => {
      void reload(tabId);
      void watchRuns();
    };
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [tabId, reload, watchRuns]);

  const page = pageOf(data);
  const shownPage = useRef("");
  useEffect(() => {
    if (!page) return;
    if (inWindow) document.title = `${page} - ${t("extName")}`;
    if (shownPage.current && shownPage.current !== page) {
      setResult(null);
      setCheck(null);
      if (tabId) void chrome.storage.session.remove(keptKey(tabId));
    }
    shownPage.current = page;
  }, [page, tabId]);

  const toggleNet = (site: string) =>
    setNetOpen((current) => {
      const next = new Set(current);
      if (!next.delete(site)) next.add(site);
      return next;
    });

  const toggle = (site: string) =>
    setPicked((current) => {
      const next = new Set(current);
      if (!next.delete(site)) next.add(site);
      return next;
    });

  const hide = (site: string) => {
    if (!tabId) return;
    void update(async (current) => {
      if (!current) return loadPopup(tabId);
      const hidden = [...new Set([...current.hidden, site])];
      await chrome.storage.local.set({ hidden });
      return withTab({ ...current, hidden }, current.tab);
    });
  };

  const spend = (add: string[], free: string[] = []) =>
    setSpentHub((current) => {
      const next = new Set(current);
      for (const id of free) next.delete(id);
      for (const id of add) next.add(id);
      return next;
    });

  const hubApply = async (offer: HubOffer, rest: HubOffer[], before: Counts): Promise<Result> => {
    try {
      const path = `/api/hub/${offer.group ? "groups" : "sets"}/${encodeURIComponent(offer.id)}/apply`;
      const res = await call<HubApplied | HubGroupApplied>(path, { method: "POST", body: {} });
      const made = "group" in res ? (res.sets ?? []) : [{ ...res, created: true }];
      const moved = made.flatMap((s) => s.moved ?? []);
      const affected = [...new Set(made.flatMap((s) => (s.covered ?? []).map((c) => c.set_name)))];
      const warnings = [...new Set(made.flatMap((s) => (s.warnings ?? []).map((w) => w.code)))];
      const notes = movedNotes(moved);
      if (affected.length) notes.push(t("hubAffected", [affected.join(", ")]));
      if (warnings.length) notes.push(t("hubWarnings", [warnings.join(", ")]));
      const sets = await Promise.all(made.map(async (s) => ({ id: s.id, name: s.name, revision: await setRevision(s.id) })));
      const whole = sets.length > 0 && made.every((s) => s.created) && sets.every((s) => s.revision);
      const names = made.map((s) => s.name).join(", ");
      return {
        status: affected.length || warnings.length ? "warning" : "ok",
        text: "group" in res ? t("createdGroup", [res.group, names]) : t("created", [names]),
        notes,
        before,
        open: "group" in res ? "/sets" : `/sets/${encodeURIComponent(res.id)}`,
        undo: whole
          ? {
              kind: "delete",
              id: sets[0].id,
              name: "group" in res ? res.group : sets[0].name,
              revision: sets[0].revision,
              moved,
              hub: offer.id,
              next: rest,
              sets: "group" in res ? sets : undefined,
            }
          : undefined,
      };
    } catch (e) {
      const member = offer.group && e instanceof B4Error ? e.member : "";
      if (e instanceof B4Error && (e.status === 400 || e.status === 404)) spend([offer.id]);
      const text = describeError(e);
      return { status: "error", text: member ? t("groupMemberFailed", [member, text]) : text };
    }
  };

  const applyHub = async (group: SiteGroup, offer: HubOffer, rest: HubOffer[]) => {
    if (!tabId) return;
    setBusy(true);
    setCheck(null);
    const card = await hubApply(offer, rest, countsOf(groups, [group.site]));
    await reload(tabId);
    if (card.status !== "error") spend([offer.id]);
    show(card);
    setBusy(false);
  };

  const turnOn = async (group: SiteGroup, set: B4Set) => {
    if (!tabId) return;
    setBusy(true);
    setCheck(null);
    try {
      await call("/api/sets/batch-set-enabled", { method: "POST", body: { ids: [set.id], enabled: true } });
      show({
        status: "ok",
        text: t("turnedOn", [set.name]),
        before: countsOf(groups, [group.site]),
        open: `/sets/${encodeURIComponent(set.id)}`,
        undo: { kind: "off", id: set.id, name: set.name },
      });
    } catch (e) {
      show({ status: "error", text: describeError(e) });
    }
    await reload(tabId);
    setBusy(false);
  };

  const revert = async (u: Undo, free: boolean): Promise<{ ok: boolean; done: Result; back: Moved[] }> => {
    let asked = u.name;
    try {
      const revisions: Record<string, string | undefined> = {};
      for (const set of u.kind === "delete" ? undoSets(u) : []) {
        asked = set.name;
        revisions[set.id] = (await call<B4Set>(`/api/sets/${encodeURIComponent(set.id)}`)).revision;
      }
      const request = undoRequest(u, revisions);
      if (!request) {
        const text = t("undoChanged", [changedSet(u, revisions)?.name ?? u.name]);
        return { ok: false, done: { status: "warning", text }, back: [] };
      }
      await call(request.path, { method: "POST", body: request.body });
      if (free && u.hub) spend([], [u.hub]);
      const { run } = discovery;
      if (u.preset && run) {
        const created = Object.fromEntries(Object.entries(run.created).filter(([preset]) => preset !== u.preset));
        await discovery.save({ ...run, created });
      }
      const text = u.kind === "off" ? "turnedOff" : u.sets ? "deletedGroup" : "deleted";
      return { ok: true, done: { status: "ok", text: t(text, [u.name]) }, back: u.kind === "delete" ? (u.moved ?? []) : [] };
    } catch (e) {
      const gone = e instanceof B4Error && e.status === 404;
      const done: Result = gone
        ? { status: "warning", text: t("undoGone", [asked]) }
        : { status: "error", text: describeError(e), undo: u };
      return { ok: false, done, back: [] };
    }
  };

  const restored = (back: Moved[]): string[] => {
    const sets = new Set([...(latest.current?.sets ?? []), ...(latest.current?.off ?? [])].map((s) => s.id));
    return restoredNotes(returned(back, sets));
  };

  const undo = async (u: Undo) => {
    if (!tabId) return;
    setBusy(true);
    setCheck(null);
    const { done, back } = await revert(u, true);
    await reload(tabId);
    show({ ...done, notes: restored(back) });
    setBusy(false);
  };

  const tryAnother = async (c: Check) => {
    const [next, ...rest] = c.undo?.next ?? [];
    if (!tabId || !c.undo || !next) return;
    setBusy(true);
    setCheck(null);
    const { ok, done, back } = await revert(c.undo, false);
    if (ok) keep(tabId, null);
    const card = ok ? await hubApply(next, rest, c.before) : done;
    await reload(tabId);
    const applied = ok && card.status !== "error";
    if (applied) spend([next.id]);
    if (applied && card.status === "ok") recheck(card);
    else show(ok ? { ...card, notes: [done.text, ...(applied ? (card.notes ?? []) : restored(back))] } : card);
    setBusy(false);
  };

  const add = async () => {
    if (!tabId || !data?.matches) return;
    const { matches } = data;
    const names = chosen.map((g) => g.site);
    const setName = data.sets.find((s) => s.id === setId)?.name ?? "";
    setBusy(true);
    setCheck(null);
    let done: Result;
    try {
      const { moved } = await call<{ moved?: Moved[] }>(`/api/sets/${encodeURIComponent(setId)}/add-domain`, {
        method: "POST",
        body: { domains: [...new Set(chosen.flatMap((g) => claimFor(g, matches, setId)))] },
      });
      const text = t("added", [names.join(", "), setName]);
      done = { status: "ok", text, notes: movedNotes(moved), before: countsOf(groups, names) };
      setPicked(new Set());
    } catch (e) {
      done = { status: "error", text: describeError(e) };
    }
    await reload(tabId);
    const kept = chosen.flatMap((g) =>
      keptBy(g, latest.current?.matches ?? [], setId).map((other) => t("stillHandled", [g.site, other])),
    );
    if (done.status === "ok" && kept.length) done = { ...done, status: "warning", notes: [...(done.notes ?? []), ...kept] };
    show(done);
    setBusy(false);
  };

  const begin = async (body: { check_urls: string[]; set_id?: string }) => {
    if (!tabId) return;
    setBusy(true);
    show(null);
    setCheck(null);
    try {
      const { id } = await call<{ id: string }>("/api/discovery/start", { method: "POST", body });
      await discovery.save({ id, tabId, created: {} });
      setPicked(new Set());
    } catch (e) {
      const running = e instanceof B4Error && e.status === 409 && !e.code;
      if (!(running && (await discovery.watch()))) show({ status: "error", text: describeError(e) });
    }
    window.scrollTo({ top: 0 });
    setBusy(false);
  };

  const discover = () => {
    if (!data) return;
    void begin({ check_urls: unhandled.map((g) => probeUrl(g, data.tab, data.matches)) });
  };

  const handlerSet = (group: SiteGroup): { host: string; set: B4Set } | null => {
    if (!data?.matches) return null;
    const host = probeHost(group, data.tab, null);
    const handler = handlerOf(host, data.matches);
    const set = data.sets.find((s) => s.id === handler?.set_id);
    return set ? { host, set } : null;
  };

  const rerunSet = (group: SiteGroup): { host: string; set: B4Set } | null => {
    const found = handlerSet(group);
    return found && !found.set.routing?.enabled ? found : null;
  };

  const routedBy = (group: SiteGroup): string | undefined => {
    const set = handlerSet(group)?.set;
    return set && routes(set) ? set.name : undefined;
  };

  const rerun = (group: SiteGroup) => {
    const target = rerunSet(group);
    if (!target || !data) return;
    const siblings = groups.flatMap((g) => {
      const other = rerunSet(g);
      return other?.set.id === target.set.id ? [`https://${other.host}/`] : [];
    });
    const urls = setRunUrls([`https://${target.host}/`, ...siblings], target.set.discovery?.urls);
    void begin({ set_id: target.set.id, check_urls: urls });
  };

  const replace = async () => {
    const { run, suite } = discovery;
    const v = suite?.set_verdict;
    const set = data?.sets.find((s) => s.id === suite?.set_id);
    if (!tabId || !data || !run || !suite || !v?.set || !set) return;
    const preset = v.winner_preset ?? "";
    const extra = plans.hosts[preset] ?? [];
    const before = countsOf(
      groups,
      (suite.domains ?? []).map((d) => siteOf(d.domain)),
    );
    setBusy(true);
    setCheck(null);
    try {
      const res = await call<{ name: string; moved?: Moved[] }>("/api/discovery/replace", {
        method: "POST",
        body: {
          set_id: set.id,
          set: v.set,
          domains: v.covered,
          pins: pinsFor(v.set, v.covered ?? []),
          strategy_only: true,
          keep_targets: true,
          probe_urls: set.discovery?.urls?.length ? undefined : (suite.domains ?? []).map((d) => d.check_url),
          dscp_path: suite.dscp_path,
          hosts: extra.length ? extra : undefined,
        },
      });
      await call("/api/discovery/history/applied", {
        method: "POST",
        body: { domains: v.covered, preset, set_id: set.id },
      }).catch(() => undefined);
      await discovery.save({ ...run, created: { ...run.created, [preset]: res.name } });
      const notes = [...movedNotes(res.moved), ...hostsNote(extra)];
      show({ status: "ok", text: t(preset === CURRENT_PRESET ? "dnsFixed" : "replaced", [res.name]), notes, before });
    } catch (e) {
      show({ status: "error", text: describeError(e) });
    }
    await reload(tabId);
    setBusy(false);
  };

  const stop = async (id: string, now: boolean): Promise<boolean> => {
    const run = encodeURIComponent(id);
    const finishing =
      !now &&
      (await call<{ success?: boolean } | null>(`/api/discovery/finish/${run}`, { method: "POST", body: {} }).then(
        (r) => !!r?.success,
        () => false,
      ));
    if (finishing) return true;
    return call(`/api/discovery/cancel/${run}`, { method: "DELETE" }).then(
      () => true,
      (e: unknown) => {
        show({ status: "error", text: describeError(e) });
        return false;
      },
    );
  };

  const create = async (group: StrategyGroup) => {
    const { run, suite } = discovery;
    if (!tabId || !data || !run || !suite) return;
    const before = countsOf(groups, groupSites(group));
    const extra = plans.hosts[group.winner_preset] ?? [];
    setBusy(true);
    setCheck(null);
    try {
      const res = await call<{ id: string; name: string; moved?: Moved[] }>("/api/discovery/add", {
        method: "POST",
        body: { set: setFor(suite, group), dscp_path: suite.dscp_path, hosts: extra.length ? extra : undefined },
      });
      await call("/api/discovery/history/applied", {
        method: "POST",
        body: { domains: group.domains, preset: group.winner_preset, set_id: res.id },
      }).catch(() => undefined);
      await discovery.save({ ...run, created: { ...run.created, [group.winner_preset]: res.name } });
      const revision = await setRevision(res.id);
      show({
        status: "ok",
        text: t("created", [res.name]),
        notes: [...movedNotes(res.moved), ...hostsNote(extra)],
        before,
        undo: revision
          ? { kind: "delete", id: res.id, name: res.name, revision, moved: res.moved ?? [], preset: group.winner_preset }
          : undefined,
      });
    } catch (e) {
      show({ status: "error", text: describeError(e) });
    }
    await reload(tabId);
    setBusy(false);
  };

  const join = async (group: StrategyGroup) => {
    const { run, suite } = discovery;
    const target = joins[group.winner_preset];
    if (!tabId || !run || !suite || !target) return;
    const names = groupSites(group);
    const extra = plans.hosts[group.winner_preset] ?? [];
    const before = countsOf(groups, names);
    const set = encodeURIComponent(target.id);
    setBusy(true);
    setCheck(null);
    try {
      const { moved } = await call<{ moved?: Moved[] }>(`/api/sets/${set}/add-domain`, {
        method: "POST",
        body: {
          domains: [...names, ...extra],
          pins: pinsFor(group.set ?? {}, group.domains),
          tested: group.set,
          dscp_path: suite.dscp_path,
        },
      });
      await call("/api/discovery/history/applied", {
        method: "POST",
        body: { domains: group.domains, preset: group.winner_preset, set_id: target.id },
      }).catch(() => undefined);
      await discovery.save({ ...run, created: { ...run.created, [group.winner_preset]: target.name } });
      show({
        status: "ok",
        text: t("added", [names.join(", "), target.name]),
        notes: [...movedNotes(moved), ...hostsNote(extra)],
        before,
        open: `/sets/${set}`,
      });
    } catch (e) {
      show({ status: "error", text: describeError(e) });
    }
    await reload(tabId);
    setBusy(false);
  };

  const again = () => {
    if (discovery.suite) void begin(rerunBody(discovery.suite));
  };

  const openB4 = (path: string) => {
    if (data?.address) void openTab(data.address + path, tabId);
  };

  const openDiscovery = () => openB4("/discovery");

  const engineLink = (
    <Button color="inherit" size="small" sx={{ whiteSpace: "nowrap" }} onClick={() => openB4(ENGINE_SETTINGS)}>
      {t("openInB4")}
    </Button>
  );

  const recheck = (card: Result) => {
    if (!tabId || !card.before) return;
    const at = Date.now();
    setResult(null);
    setCheck(checkOf(card, at));
    keep(tabId, { result: card, since: at });
    void chrome.tabs.reload(tabId, { bypassCache: true });
  };

  const retry = () => {
    if (!tabId) return;
    setRetrying(true);
    void reload(tabId).finally(() => setRetrying(false));
  };

  const adopt = async (origin: string) => {
    await saveAddress(origin);
    if (tabId) await reload(tabId);
  };

  const canAdd = canWrite && data.sets.length > 0;
  const pickBar = canWrite && groups.some((g) => verdicts.get(g.site)?.addable);
  const chosen = groups.filter((g) => picked.has(g.site));
  const unhandled = chosen.filter((g) => verdicts.get(g.site)?.kind !== "handled");
  const moving = moves(chosen, data?.matches ?? [], setId);
  const nothingToAdd = chosen.every((g) => g.hosts.every((h) => handlerOf(h, data?.matches ?? [])?.set_id === setId));
  const routedPick = chosen.length > 0 && unhandled.length === 0 && chosen.some((g) => routedBy(g));
  const other = discovery.other;
  const running = (!!discovery.run && (!discovery.suite || !ended(discovery.suite))) || !!other;
  const counted = check
    ? sites(since(data?.tab, check.since), Date.now(), hostOf(data?.address ?? ""), {
        hidden: data?.hidden,
        blocked: data?.blocked,
      })
    : [];
  const uncounted = (site: string) => !counted.some((g) => g.site === site && g.fail + g.ok > 0);
  const pending = new Set([
    ...Object.keys(result?.before ?? {}),
    ...Object.keys(check?.before ?? {}).filter(uncounted),
  ]);
  const runSetName = data?.sets.find((s) => s.id === discovery.suite?.set_id)?.name;
  const blockedLines = new Map<string, string[]>();
  for (const host of data?.blockedHere ?? []) {
    const name = data?.sets.find((s) => s.id === data.blocked[host])?.name;
    if (name) blockedLines.set(name, [...(blockedLines.get(name) ?? []), host]);
  }
  const connecting = !!data?.address && !data.access && !data.error;
  const hubOff = hub.off && failedAs("none");
  const quietPage =
    !!data && data.sites.length === 0 && !loading && !data.limited && blockedLines.size === 0 && data.hiddenHere.length === 0;

  const undoButton = (u: Undo) => (
    <Button
      size="small"
      color="secondary"
      startIcon={<UndoIcon />}
      disabled={busy || running}
      sx={{ ...textAction, ml: "auto", mr: -0.75 }}
      onClick={() => void undo(u)}
    >
      {t("undo")}
    </Button>
  );

  const row = (g: SiteGroup, failing: boolean) => {
    const v = verdicts.get(g.site) ?? null;
    const asked = failing && v?.kind === "none" && v.addable ? probeHost(g, data?.tab, data?.matches ?? null) : "";
    const [offer, ...rest] = openOffers(canWrite && asked ? offers[asked] : undefined, spentHub);
    const sets = data?.sets ?? [];
    const handler = v?.kind === "handled" ? sets.find((s) => s.id === v.setId) : undefined;
    const byAddress = addressSet(g, data?.matches ?? [], network.bySet, sets);
    const line = v
      ? lineOf(v, {
          engineDown: !!engine,
          scoped: !!handler && scoped(handler),
          routed: routedBy(g),
          byAddress: byAddress?.name,
          ipFirst: !!byAddress && ipPriority(byAddress),
        })
      : null;
    const rerunnable =
      canWrite && offersRerun(v, line?.kind, failing, lineMoves, network.settled) && !pending.has(g.site) && !!rerunSet(g);
    const off = v && offersTurnOn(line?.kind, failing, watch, network.settled);
    const sleeping = canWrite && off ? switchable(data?.off ?? [], v.setId) : undefined;
    return (
      <SiteRow
        key={g.site}
        group={g}
        line={line}
        quiet={!failing}
        gutter={pickBar}
        tickable={canWrite && !!v?.addable}
        picked={picked.has(g.site)}
        onToggle={() => toggle(g.site)}
        onHide={failing ? () => hide(g.site) : undefined}
        offer={
          offer && {
            title: offer.title,
            group: offer.group,
            disabled: busy,
            onApply: () => void applyHub(g, offer, rest),
            more: offer.more,
            onMore: () => openB4(`/hub?domain=${encodeURIComponent(asked)}`),
          }
        }
        rerun={rerunnable ? { disabled: busy || running, onClick: () => rerun(g) } : undefined}
        enable={sleeping && { disabled: busy || running, onClick: () => void turnOn(g, sleeping) }}
        net={
          data?.matches
            ? {
                open: netOpen.has(g.site),
                onToggle: () => toggleNet(g.site),
                addresses: network.addresses,
                lookups: network.lookups,
              }
            : undefined
        }
      />
    );
  };

  let body;
  let footer;
  if (tabId === null || (tabId && !data)) {
    body = (
      <Stack alignItems="center" sx={{ py: 4 }}>
        <CircularProgress size={24} />
      </Stack>
    );
  } else if (!tabId || !data) {
    body = <Alert severity="warning">{t("errNoTab")}</Alert>;
  } else {
    body = (
      <Stack spacing={1.5}>
        {!data.address && (
          <Alert
            severity="info"
            action={
              <Button
                color="inherit"
                size="small"
                sx={{ whiteSpace: "nowrap" }}
                onClick={data.found ? () => void adopt(data.found) : openSettings}
              >
                {t(data.found ? "use" : "openSettings")}
              </Button>
            }
          >
            {data.found ? t("b4Found", [new URL(data.found).host]) : t("errNoAddress")}
          </Alert>
        )}
        {data.limited && <Alert severity="warning">{t("limitedAccess")}</Alert>}
        {data.error && (
          <Alert
            severity="warning"
            action={
              <Button color="inherit" size="small" disabled={retrying} onClick={retry}>
                {t("retry")}
              </Button>
            }
          >
            {data.error}
          </Alert>
        )}
        {engine && (
          <Alert severity="warning" action={engineLink}>
            {t("engineFailed", [engine])}
          </Alert>
        )}
        {!engine && data.system?.ipv6_bypasses_sets && failedAs("handled") && (
          <Alert severity="warning" action={engineLink}>
            {t("ipv6Skips")}
          </Alert>
        )}
        {data.access === "login" && <LoginForm onDone={() => void reload(tabId)} />}
        {discovery.run && (
          <DiscoveryPanel
            key={discovery.run.id}
            suite={discovery.suite}
            error={discovery.error}
            created={discovery.run.created}
            busy={busy || !plans.ready}
            setName={runSetName}
            hosts={plans.hosts}
            joins={joins}
            onStop={(now) => (discovery.run ? stop(discovery.run.id, now) : Promise.resolve(false))}
            onCreate={(g) => void create(g)}
            onJoin={(g) => void join(g)}
            onAgain={again}
            onReplace={() => void replace()}
            onOpen={openDiscovery}
            onClose={() => void discovery.save(null)}
          />
        )}
        {other && (
          <DiscoveryPanel
            key={other.id}
            suite={other}
            error=""
            created={{}}
            busy={busy}
            onStop={(now) => stop(other.id, now)}
            onCreate={() => undefined}
            onReplace={() => undefined}
            onOpen={openDiscovery}
            onClose={() => undefined}
          />
        )}
        {data.sites.length === 0 && loading && (
          <Stack direction="row" spacing={1} alignItems="center" sx={{ py: 1 }}>
            <CircularProgress size={16} sx={{ color: colors.text.secondary }} />
            <Typography sx={type.mono}>{hostOf(data.tab?.page ?? "")}</Typography>
          </Stack>
        )}
        {quietPage && !unseen(data.tab, data.url) && (
          <Stack direction="row" spacing={1} alignItems="center" sx={{ py: 1 }}>
            <SuccessIcon fontSize="small" sx={{ color: colors.state.success }} />
            <Typography variant="body2">{t("noFailures")}</Typography>
          </Stack>
        )}
        {quietPage && unseen(data.tab, data.url) && (
          <Stack direction="row" spacing={1} alignItems="center" sx={{ py: 1 }}>
            <InfoOutlinedIcon fontSize="small" sx={{ color: colors.state.info }} />
            <Typography variant="body2" sx={{ flex: 1, minWidth: 0 }}>
              {t("pageUnseen")}
            </Typography>
            <Button
              size="small"
              color="secondary"
              startIcon={<RefreshIcon />}
              sx={rowAction}
              onClick={() => void chrome.tabs.reload(tabId, { bypassCache: true })}
            >
              {t("reload")}
            </Button>
          </Stack>
        )}
        {data.sites.length > 0 && (
          <Box component="section">
            <Stack direction="row" spacing={1} alignItems="center" sx={{ pb: 1 }}>
              <Typography component="h2" sx={type.section}>
                {t("failedSites")}
              </Typography>
              <Box component="span" sx={countPill}>
                {data.sites.length}
              </Box>
            </Stack>
            <List dense disablePadding sx={{ borderTop: `1px solid ${colors.border.light}` }}>
              {data.sites.map((g) => row(g, true))}
            </List>
          </Box>
        )}
        {data.page && (
          <Box component="section">
            <Typography component="h2" sx={{ ...type.section, pb: 1 }}>
              {t("thisSite")}
            </Typography>
            <List dense disablePadding sx={{ borderTop: `1px solid ${colors.border.light}` }}>
              {row(data.page, false)}
            </List>
          </Box>
        )}
        {(blockedLines.size > 0 || data.hiddenHere.length > 0 || hubOff) && (
          <Stack spacing={0.75}>
            {hubOff && (
              <Stack direction="row" spacing={1} alignItems="center" justifyContent="space-between">
                <IconNote icon={HubIcon} text={t("hubOff")} />
                <Button
                  size="small"
                  color="inherit"
                  sx={{ ...rowAction, color: "text.secondary" }}
                  onClick={() => openB4(HUB_SETTINGS)}
                >
                  {t("openInB4")}
                </Button>
              </Stack>
            )}
            {[...blockedLines].map(([name, hosts]) => (
              <IconNote
                key={name}
                icon={BlockedIcon}
                text={t("blockedBy", [name, briefText(hosts)])}
                title={hosts.join(", ")}
              />
            ))}
            {data.hiddenHere.length > 0 && (
              <IconNote
                icon={HiddenIcon}
                text={t("hiddenHere", [briefText(data.hiddenHere)])}
                title={data.hiddenHere.join(", ")}
              />
            )}
          </Stack>
        )}
      </Stack>
    );
    footer = (pickBar || result || check) && (
      <Stack
        spacing={1.5}
        sx={{
          position: "sticky",
          bottom: 0,
          px: 2,
          py: 1.5,
          bgcolor: "background.paper",
          borderTop: `1px solid ${colors.border.default}`,
        }}
      >
        {(result || check) && (
          <Stack spacing={1.5} sx={{ maxHeight: REPORT_MAX_HEIGHT, overflowY: "auto", flexShrink: 0 }}>
            {result && (
              <ResultCard
                status={result.status}
                title={result.text}
                subtitle={result.notes?.length ? result.notes.map((note) => <Box key={note}>{note}</Box>) : undefined}
                onClose={() => show(null)}
              >
                {(result.before || (result.undo && !result.open)) && (
                  <Stack direction="row" useFlexGap flexWrap="wrap" alignItems="center" sx={{ gap: 1 }}>
                    {result.before && (
                      <Button
                        size="small"
                        variant="outlined"
                        color="secondary"
                        startIcon={<RefreshIcon />}
                        onClick={() => recheck(result)}
                      >
                        {t("reloadCheck")}
                      </Button>
                    )}
                    {result.undo && !result.open && undoButton(result.undo)}
                  </Stack>
                )}
                {result.open && (
                  <Stack direction="row" alignItems="center" sx={{ mt: result.before ? 0.5 : 0 }}>
                    <Button
                      size="small"
                      color="secondary"
                      startIcon={<OpenIcon />}
                      sx={{ ...textAction, ml: -0.75 }}
                      onClick={() => openB4(result.open!)}
                    >
                      {t("openInB4")}
                    </Button>
                    {result.undo && undoButton(result.undo)}
                  </Stack>
                )}
              </ResultCard>
            )}
            {check && (
              <CheckPanel
                check={check}
                tab={data.tab}
                b4Host={hostOf(data.address)}
                quiet={{ hidden: data.hidden, blocked: data.blocked }}
                loading={loading}
                onClose={() => {
                  setCheck(null);
                  keep(tabId, null);
                }}
                another={
                  check.undo?.hub && check.undo.next?.length ? (
                    <Button
                      size="small"
                      variant="outlined"
                      color="secondary"
                      startIcon={<NextIcon />}
                      disabled={busy || running}
                      onClick={() => void tryAnother(check)}
                    >
                      {t("tryAnother")}
                    </Button>
                  ) : undefined
                }
              >
                {check.undo && undoButton(check.undo)}
              </CheckPanel>
            )}
          </Stack>
        )}
        {pickBar && (
          <Box sx={{ display: "grid", gridTemplateColumns: "minmax(0, 1fr) auto", gap: 1, alignItems: "center" }}>
            {canAdd && (
              <>
                <TextField
                  select
                  size="small"
                  label={t(moving ? "moveTo" : "addTo")}
                  value={setId}
                  onChange={(e) => {
                    setSetId(e.target.value);
                    void chrome.storage.local.set({ lastSet: e.target.value });
                  }}
                  slotProps={{ select: { native: true }, inputLabel: { shrink: true } }}
                  sx={{ ...fieldSx, "& select": { fontSize: "0.875rem" } }}
                >
                  {data.sets.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
                </TextField>
                <Button
                  variant="contained"
                  startIcon={moving ? <MoveIcon /> : <AddIcon />}
                  disabled={busy || !setId || nothingToAdd}
                  sx={{ height: CONTROL_HEIGHT }}
                  onClick={() => void add()}
                >
                  {t(moving ? "move" : "add")}
                </Button>
              </>
            )}
            <Typography sx={type.note}>{t(routedPick ? "routedHint" : "pickHint")}</Typography>
            <Button
              variant="outlined"
              startIcon={<DiscoveryIcon />}
              disabled={busy || running || unhandled.length === 0}
              sx={{ height: CONTROL_HEIGHT, whiteSpace: "nowrap" }}
              onClick={discover}
            >
              {t("discovery")}
            </Button>
          </Box>
        )}
      </Stack>
    );
  }

  return (
    <Box
      sx={{
        width: inWindow ? "100%" : 400,
        minHeight: inWindow ? "100vh" : 240,
        display: "flex",
        flexDirection: "column",
      }}
    >
      <Header
        access={data?.access}
        address={data?.address}
        profile={data?.profile}
        profiles={data?.profiles}
        onSwitch={(id) => void switchProfile(id)}
        waiting={connecting || retrying}
        onSettings={openSettings}
        onOpen={inWindow ? () => openB4("") : undefined}
        onKeepOpen={canKeepOpen && tabId ? () => void keepOpen(tabId) : undefined}
      />
      <Box sx={{ p: 2, flex: 1 }}>{body}</Box>
      {footer}
    </Box>
  );
}
