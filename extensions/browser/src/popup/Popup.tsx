import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Alert,
  Box,
  Button,
  Checkbox,
  Chip,
  CircularProgress,
  List,
  ListItem,
  Stack,
  TextField,
  Typography,
} from "@mui/material";
import {
  Add as AddIcon,
  CheckCircle as SuccessIcon,
  ErrorOutline as UncoveredIcon,
  ExpandLess as ExpandLessIcon,
  ExpandMore as ExpandMoreIcon,
  InfoOutlined as InfoOutlinedIcon,
  Refresh as RefreshIcon,
  Science as DiscoveryIcon,
  SwapHoriz as MoveIcon,
  ToggleOff as ToggleOffIcon,
} from "@mui/icons-material";
import { colors } from "@design";
import { B4Error, B4Set, call, Moved } from "@/api";
import {
  ended,
  groupSites,
  pinsFor,
  probeHost,
  probeUrl,
  setFor,
  setRunUrls,
  StrategyGroup,
} from "@/discovery";
import {
  claimFor,
  handlerOf,
  hostOf,
  keptBy,
  nextDeadline,
  since,
  SiteGroup,
  siteOf,
  sites,
  siteVerdict,
  TabState,
  Verdict,
  VerdictKind,
} from "@/hosts";
import { describeError, t } from "@/i18n";
import { Header } from "@/ui/Header";
import { LoginForm } from "@/ui/LoginForm";
import { ResultCard } from "@/ui/ResultCard";
import { CONTROL_HEIGHT, countPill, fieldSx, rowAction, type } from "@/ui/styles";
import { DiscoveryPanel } from "./DiscoveryPanel";
import { currentTabId, loadPopup, PopupData, readTab, tabKey, withTab } from "./load";
import { NetLookup, useNetwork } from "./net";
import { NetList } from "./NetList";
import { useRun } from "./run";

const LIVE_MS = 300;
const HOSTS_LINE = 48;

const VERDICT_LOOK: Record<VerdictKind, { icon: typeof SuccessIcon; color: string }> = {
  handled: { icon: SuccessIcon, color: colors.state.success },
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
}

interface Check {
  before: Counts;
  since: number;
}

const REPORT_MAX_HEIGHT = 300;

const openSettings = () => void chrome.runtime.openOptionsPage();

function VerdictLine({ v }: Readonly<{ v: Verdict }>) {
  const { icon: Icon, color } = VERDICT_LOOK[v.kind];
  return (
    <Stack direction="row" spacing={0.75} alignItems="flex-start" sx={{ minWidth: 0 }}>
      <Icon sx={{ fontSize: 16, color, mt: "1px" }} />
      <Typography sx={type.note}>{t(`verdict_${v.kind}`, [v.set])}</Typography>
    </Stack>
  );
}

function hostsLine(g: SiteGroup): string {
  if (g.hosts.length === 1 && g.hosts[0] === g.site) return "";
  let shown = 1;
  while (shown < g.hosts.length && g.hosts.slice(0, shown + 1).join(", ").length <= HOSTS_LINE) shown++;
  const rest = g.hosts.length - shown;
  return g.hosts.slice(0, shown).join(", ") + (rest ? ` +${rest}` : "");
}

interface SiteRowProps {
  group: SiteGroup;
  v: Verdict | null;
  gutter: boolean;
  tickable: boolean;
  picked: boolean;
  onToggle: () => void;
  rerun?: { disabled: boolean; onClick: () => void };
  net?: {
    open: boolean;
    onToggle: () => void;
    addresses: (host: string) => string[] | undefined;
    lookups: Record<string, NetLookup>;
  };
}

function SiteRow({ group, v, gutter, tickable, picked, onToggle, rerun, net }: Readonly<SiteRowProps>) {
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
            <Typography component="div" noWrap title={group.hosts.join(", ")} sx={type.hosts}>
              {hosts}
            </Typography>
          )}
        </Box>
        <Stack direction="row" alignItems="center" useFlexGap flexWrap="wrap" sx={{ gap: 0.75 }}>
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
        {v && (
          <Stack direction="row" spacing={1} alignItems="center" justifyContent="space-between">
            <VerdictLine v={v} />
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

function CheckPanel({ check, tab, onClose }: Readonly<{ check: Check; tab?: TabState; onClose: () => void }>) {
  const now = sites(since(tab, check.since));
  const rows = Object.entries(check.before).map(([site, before]) => ({
    site,
    before,
    after: now.find((g) => g.site === site) ?? { fail: 0, ok: 0, waiting: false },
  }));
  let status: "error" | "ok" | "neutral" = "neutral";
  if (rows.some((r) => r.after.fail > 0 || r.after.waiting)) status = "error";
  else if (rows.every((r) => r.after.ok > 0)) status = "ok";
  return (
    <ResultCard
      status={status}
      title={t("reloadCheck")}
      onClose={onClose}
      subtitle={rows.map(({ site, before, after }) => (
        <Box key={site}>
          <Box component="span" sx={{ ...type.mono, color: colors.text.primary }}>
            {site}
          </Box>{" "}
          {checkText(before, after)}
        </Box>
      ))}
    />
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
  const [netOpen, setNetOpen] = useState<ReadonlySet<string>>(new Set());
  const queue = useRef<Promise<void>>(Promise.resolve());
  const latest = useRef<PopupData | null>(null);
  const discovery = useRun(tabId, data?.access === "token" || data?.access === "open");
  const loading = useTabLoading(tabId);
  const openHosts = useMemo(
    () => (data?.sites ?? []).filter((g) => netOpen.has(g.site)).flatMap((g) => g.hosts),
    [data, netOpen],
  );
  const network = useNetwork(data?.tab, openHosts);

  const update = useCallback((step: (current: PopupData | null) => Promise<PopupData>) => {
    const run = queue.current.then(async () => {
      const next = await step(latest.current);
      latest.current = next;
      setData(next);
      setSetId((current) => (next.sets.some((s) => s.id === current) ? current : (next.sets[0]?.id ?? "")));
      setPicked((current) => new Set([...current].filter((site) => next.sites.some((g) => g.site === site))));
    });
    queue.current = run.catch(() => undefined);
    return run;
  }, []);

  const reload = useCallback((id: number) => update(() => loadPopup(id)), [update]);

  useEffect(() => {
    void currentTabId().then((id) => {
      setTabId(id ?? 0);
      if (id) void reload(id);
    });
  }, [reload]);

  useEffect(() => {
    if (!tabId) return undefined;
    const key = tabKey(tabId);
    let timer: ReturnType<typeof setTimeout> | undefined;
    const onChange = (changes: Record<string, unknown>, area: string) => {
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

  const add = async () => {
    if (!tabId || !data?.matches) return;
    const { matches } = data;
    const groups = data.sites.filter((g) => picked.has(g.site));
    const names = groups.map((g) => g.site);
    const setName = data.sets.find((s) => s.id === setId)?.name ?? "";
    setBusy(true);
    setCheck(null);
    let done: Result;
    try {
      const { moved } = await call<{ moved?: Moved[] }>(`/api/sets/${encodeURIComponent(setId)}/add-domain`, {
        method: "POST",
        body: { domains: [...new Set(groups.flatMap((g) => claimFor(g, matches, setId)))] },
      });
      const text = t("added", [names.join(", "), setName]);
      done = { status: "ok", text, notes: movedNotes(moved), before: countsOf(data.sites, names) };
      setPicked(new Set());
    } catch (e) {
      done = { status: "error", text: describeError(e) };
    }
    await reload(tabId);
    const kept = groups.flatMap((g) =>
      keptBy(g, latest.current?.matches ?? [], setId).map((other) => t("stillHandled", [g.site, other])),
    );
    if (done.status === "ok" && kept.length) done = { ...done, status: "warning", notes: [...(done.notes ?? []), ...kept] };
    setResult(done);
    setBusy(false);
  };

  const begin = async (body: { check_urls: string[]; set_id?: string }) => {
    if (!tabId) return;
    setBusy(true);
    setResult(null);
    setCheck(null);
    try {
      const { id } = await call<{ id: string }>("/api/discovery/start", { method: "POST", body });
      await discovery.save({ id, tabId, created: {} });
      setPicked(new Set());
    } catch (e) {
      const running = e instanceof B4Error && e.status === 409 && !e.code;
      if (!(running && (await discovery.watch()))) setResult({ status: "error", text: describeError(e) });
    }
    window.scrollTo({ top: 0 });
    setBusy(false);
  };

  const discover = () => {
    if (!data) return;
    void begin({ check_urls: unhandled.map((g) => probeUrl(g, data.tab, data.matches)) });
  };

  const rerunSet = (group: SiteGroup): { host: string; set: B4Set } | null => {
    if (!data?.matches) return null;
    const host = probeHost(group, data.tab, null);
    const handler = handlerOf(host, data.matches);
    const set = data.sets.find((s) => s.id === handler?.set_id);
    return set && !set.routing?.enabled ? { host, set } : null;
  };

  const rerun = (group: SiteGroup) => {
    const target = rerunSet(group);
    if (!target || !data) return;
    const siblings = data.sites.flatMap((g) => {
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
    const before = countsOf(
      data.sites,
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
        },
      });
      await call("/api/discovery/history/applied", {
        method: "POST",
        body: { domains: v.covered, preset, set_id: set.id },
      }).catch(() => undefined);
      await discovery.save({ ...run, created: { ...run.created, [preset]: res.name } });
      setResult({ status: "ok", text: t("replaced", [res.name]), notes: movedNotes(res.moved), before });
    } catch (e) {
      setResult({ status: "error", text: describeError(e) });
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
        setResult({ status: "error", text: describeError(e) });
        return false;
      },
    );
  };

  const create = async (group: StrategyGroup) => {
    const { run, suite } = discovery;
    if (!tabId || !data || !run || !suite) return;
    const before = countsOf(data.sites, groupSites(group));
    setBusy(true);
    setCheck(null);
    try {
      const res = await call<{ id: string; name: string; moved?: Moved[] }>("/api/discovery/add", {
        method: "POST",
        body: { set: setFor(suite, group), dscp_path: suite.dscp_path },
      });
      await call("/api/discovery/history/applied", {
        method: "POST",
        body: { domains: group.domains, preset: group.winner_preset, set_id: res.id },
      }).catch(() => undefined);
      await discovery.save({ ...run, created: { ...run.created, [group.winner_preset]: res.name } });
      setResult({ status: "ok", text: t("created", [res.name]), notes: movedNotes(res.moved), before });
    } catch (e) {
      setResult({ status: "error", text: describeError(e) });
    }
    await reload(tabId);
    setBusy(false);
  };

  const openDiscovery = () => {
    if (data?.address) void chrome.tabs.create({ url: `${data.address}/discovery` });
  };

  const recheck = (before: Counts) => {
    if (!tabId) return;
    setResult(null);
    setCheck({ before, since: Date.now() });
    void chrome.tabs.reload(tabId);
  };

  const canWrite = data?.access === "token" || data?.access === "open";
  const canAdd = canWrite && data.sets.length > 0;
  const verdicts = new Map(
    (data?.sites ?? []).map((g) => [g.site, data?.matches ? siteVerdict(g, data.matches) : null] as const),
  );
  const pickBar = canWrite && !!data?.sites.some((g) => verdicts.get(g.site)?.addable);
  const chosen = (data?.sites ?? []).filter((g) => picked.has(g.site));
  const unhandled = chosen.filter((g) => verdicts.get(g.site)?.kind !== "handled");
  const moving = chosen.length > unhandled.length;
  const nothingToAdd = chosen.every((g) => g.hosts.every((h) => handlerOf(h, data?.matches ?? [])?.set_id === setId));
  const other = discovery.other;
  const running = (!!discovery.run && (!discovery.suite || !ended(discovery.suite))) || !!other;
  const pending = new Set([...Object.keys(result?.before ?? {}), ...Object.keys(check?.before ?? {})]);
  const runSetName = data?.sets.find((s) => s.id === discovery.suite?.set_id)?.name;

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
              <Button color="inherit" size="small" sx={{ whiteSpace: "nowrap" }} onClick={openSettings}>
                {t("openSettings")}
              </Button>
            }
          >
            {t("errNoAddress")}
          </Alert>
        )}
        {data.error && <Alert severity="warning">{data.error}</Alert>}
        {data.access === "login" && <LoginForm onDone={() => void reload(tabId)} />}
        {discovery.run && (
          <DiscoveryPanel
            key={discovery.run.id}
            suite={discovery.suite}
            error={discovery.error}
            created={discovery.run.created}
            busy={busy}
            setName={runSetName}
            onStop={(now) => (discovery.run ? stop(discovery.run.id, now) : Promise.resolve(false))}
            onCreate={(g) => void create(g)}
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
        {data.sites.length === 0 && !loading && (
          <Stack direction="row" spacing={1} alignItems="center" sx={{ py: 1 }}>
            <SuccessIcon fontSize="small" sx={{ color: colors.state.success }} />
            <Typography variant="body2">{t("noFailures")}</Typography>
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
              {data.sites.map((g) => {
                const v = verdicts.get(g.site) ?? null;
                return (
                  <SiteRow
                    key={g.site}
                    group={g}
                    v={v}
                    gutter={pickBar}
                    tickable={canWrite && !!v?.addable}
                    picked={picked.has(g.site)}
                    onToggle={() => toggle(g.site)}
                    rerun={
                      canWrite && v?.kind === "handled" && !pending.has(g.site) && rerunSet(g)
                        ? { disabled: busy || running, onClick: () => rerun(g) }
                        : undefined
                    }
                    net={
                      data.matches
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
              })}
            </List>
          </Box>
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
                onClose={() => setResult(null)}
              >
                {result.before && (
                  <Button
                    size="small"
                    variant="outlined"
                    color="secondary"
                    startIcon={<RefreshIcon />}
                    onClick={() => recheck(result.before!)}
                  >
                    {t("reloadCheck")}
                  </Button>
                )}
              </ResultCard>
            )}
            {check && <CheckPanel check={check} tab={data.tab} onClose={() => setCheck(null)} />}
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
                  onChange={(e) => setSetId(e.target.value)}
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
            <Typography sx={type.note}>{t("pickHint")}</Typography>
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
    <Box sx={{ width: 400, minHeight: 240, display: "flex", flexDirection: "column" }}>
      <Header access={data?.access} address={data?.address} onSettings={openSettings} />
      <Box sx={{ p: 2, flex: 1 }}>{body}</Box>
      {footer}
    </Box>
  );
}
