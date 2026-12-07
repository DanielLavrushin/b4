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
  Settings as SettingsIcon,
  ToggleOff as ToggleOffIcon,
} from "@mui/icons-material";
import { colors, fonts } from "@design";
import { B4Error, B4Set, call, Moved } from "@/api";
import {
  ended,
  groupSites,
  handlerOf,
  pinsFor,
  probeHost,
  probeUrl,
  setFor,
  setRunUrls,
  StrategyGroup,
} from "@/discovery";
import {
  hostOf,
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
import { DiscoveryPanel } from "./DiscoveryPanel";
import { currentTabId, loadPopup, PopupData, readTab, tabKey, withTab } from "./load";
import { NetLookup, useNetwork } from "./net";
import { NetList } from "./NetList";
import { useRun } from "./run";

const LIVE_MS = 300;

const VERDICT_LOOK: Record<VerdictKind, { icon: typeof SuccessIcon; color: string }> = {
  handled: { icon: SuccessIcon, color: colors.state.success },
  listed: { icon: InfoOutlinedIcon, color: colors.state.info },
  disabled: { icon: ToggleOffIcon, color: colors.state.warning },
  none: { icon: UncoveredIcon, color: colors.secondary },
};

type Counts = Record<string, { fail: number; ok: number }>;

interface Result {
  ok: boolean;
  text: string;
  before?: Counts;
}

interface Check {
  before: Counts;
  since: number;
}

const openSettings = () => void chrome.runtime.openOptionsPage();

function VerdictLine({ v }: Readonly<{ v: Verdict }>) {
  const { icon: Icon, color } = VERDICT_LOOK[v.kind];
  return (
    <Stack direction="row" spacing={0.75} alignItems="center" sx={{ mt: 0.5 }}>
      <Icon sx={{ fontSize: 15, color }} />
      <Typography variant="caption" color="text.secondary">
        {t(`verdict_${v.kind}`, [v.set])}
      </Typography>
    </Stack>
  );
}

function hostsLine(g: SiteGroup): string {
  if (g.hosts.length === 1 && g.hosts[0] === g.site) return "";
  const shown = g.hosts.slice(0, 2).join(", ");
  return g.hosts.length > 2 ? `${shown} +${g.hosts.length - 2}` : shown;
}

interface SiteRowProps {
  group: SiteGroup;
  v: Verdict | null;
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

function SiteRow({ group, v, tickable, picked, onToggle, rerun, net }: Readonly<SiteRowProps>) {
  const id = `site-${group.site}`;
  const netId = `net-${group.site}`;
  const hosts = hostsLine(group);
  return (
    <ListItem disableGutters divider alignItems="flex-start" sx={{ py: 1 }}>
      <Box sx={{ width: 34, flexShrink: 0, mt: -0.75, ml: -1 }}>
        {tickable && <Checkbox size="small" checked={picked} onChange={onToggle} slotProps={{ input: { id } }} />}
      </Box>
      <Box sx={{ minWidth: 0, flex: 1 }}>
        <Typography
          component={tickable ? "label" : "div"}
          htmlFor={tickable ? id : undefined}
          sx={{
            fontFamily: fonts.mono,
            fontSize: "0.8rem",
            wordBreak: "break-all",
            cursor: tickable ? "pointer" : "default",
          }}
        >
          {group.site}
        </Typography>
        {hosts && (
          <Typography
            variant="caption"
            color="text.secondary"
            component="div"
            sx={{ fontFamily: fonts.mono, fontSize: "0.7rem", wordBreak: "break-all" }}
          >
            {hosts}
          </Typography>
        )}
        <Stack direction="row" spacing={0.5} alignItems="center" useFlexGap flexWrap="wrap" sx={{ mt: 0.5 }}>
          {group.errors.map((error) => (
            <Chip
              key={error}
              size="small"
              color="error"
              variant="outlined"
              label={t(`err_${error}`)}
              sx={{ height: 20, fontSize: "0.7rem" }}
            />
          ))}
          {group.waiting && (
            <Chip
              size="small"
              color="warning"
              variant="outlined"
              label={t("noAnswer")}
              sx={{ height: 20, fontSize: "0.7rem" }}
            />
          )}
          {group.fail > 0 && group.ok > 0 && (
            <Typography variant="caption" color="text.secondary" sx={{ pl: 0.5 }}>
              {t("partlyFailed", [String(group.fail), String(group.fail + group.ok)])}
            </Typography>
          )}
          {net && (
            <Button
              size="small"
              color="inherit"
              endIcon={net.open ? <ExpandLessIcon /> : <ExpandMoreIcon />}
              aria-expanded={net.open}
              aria-controls={netId}
              sx={{ ml: "auto", py: 0, minHeight: 24, color: "text.secondary", whiteSpace: "nowrap" }}
              onClick={net.onToggle}
            >
              {t("network")}
            </Button>
          )}
        </Stack>
        {v && (
          <Stack direction="row" spacing={1} alignItems="center" justifyContent="space-between">
            <VerdictLine v={v} />
            {rerun && (
              <Button
                size="small"
                startIcon={<DiscoveryIcon />}
                disabled={rerun.disabled}
                sx={{ flexShrink: 0, whiteSpace: "nowrap", py: 0 }}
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
      </Box>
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
          <Box component="span" sx={{ fontFamily: fonts.mono, color: colors.text.primary }}>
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

function resultText(first: string, moved?: Moved[] | null): string {
  return [first, ...(moved ?? []).map((m) => t("moved", [m.domain, m.set_name]))].join(" ");
}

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
    if (!tabId || !data) return;
    const domains = [...picked];
    const setName = data.sets.find((s) => s.id === setId)?.name ?? "";
    const before = countsOf(data.sites, domains);
    setBusy(true);
    setCheck(null);
    try {
      const { moved } = await call<{ moved?: Moved[] }>(`/api/sets/${encodeURIComponent(setId)}/add-domain`, {
        method: "POST",
        body: { domains },
      });
      setResult({ ok: true, text: resultText(t("added", [domains.join(", "), setName]), moved), before });
      setPicked(new Set());
    } catch (e) {
      setResult({ ok: false, text: describeError(e) });
    }
    await reload(tabId);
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
      if (!(running && (await discovery.watch()))) setResult({ ok: false, text: describeError(e) });
    }
    window.scrollTo({ top: 0 });
    setBusy(false);
  };

  const discover = () => {
    if (!data) return;
    const urls = data.sites.filter((g) => picked.has(g.site)).map((g) => probeUrl(g, data.tab, data.matches));
    void begin({ check_urls: urls });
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
      setResult({ ok: true, text: resultText(t("replaced", [res.name]), res.moved), before });
    } catch (e) {
      setResult({ ok: false, text: describeError(e) });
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
        setResult({ ok: false, text: describeError(e) });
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
      setResult({ ok: true, text: resultText(t("created", [res.name]), res.moved), before });
    } catch (e) {
      setResult({ ok: false, text: describeError(e) });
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
  const other = discovery.other;
  const running = (!!discovery.run && (!discovery.suite || !ended(discovery.suite))) || !!other;
  const pending = new Set([...Object.keys(result?.before ?? {}), ...Object.keys(check?.before ?? {})]);
  const runSetName = data?.sets.find((s) => s.id === discovery.suite?.set_id)?.name;

  let body;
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
              <Button color="inherit" size="small" startIcon={<SettingsIcon />} onClick={openSettings}>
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
            <Typography variant="body2" sx={{ fontFamily: fonts.mono }}>
              {hostOf(data.tab?.page ?? "")}
            </Typography>
          </Stack>
        )}
        {data.sites.length === 0 && !loading && (
          <Stack direction="row" spacing={1} alignItems="center" sx={{ py: 1 }}>
            <SuccessIcon fontSize="small" sx={{ color: colors.state.success }} />
            <Typography variant="body2">{t("noFailures")}</Typography>
          </Stack>
        )}
        {data.sites.length > 0 && (
          <Box>
            <Typography variant="overline" color="text.secondary">
              {t("failedSites", [String(data.sites.length)])}
            </Typography>
            <List dense disablePadding sx={{ borderTop: `1px solid ${colors.border.light}` }}>
              {data.sites.map((g) => {
                const v = verdicts.get(g.site) ?? null;
                return (
                  <SiteRow
                    key={g.site}
                    group={g}
                    v={v}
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
        {(pickBar || result || check) && (
          <Box
            sx={{
              position: "sticky",
              bottom: 0,
              mx: -2,
              px: 2,
              py: 1.5,
              bgcolor: "background.default",
              borderTop: `1px solid ${colors.border.light}`,
            }}
          >
            <Stack spacing={1.5}>
              {result && (
                <ResultCard status={result.ok ? "ok" : "error"} title={result.text} onClose={() => setResult(null)}>
                  {result.before && (
                    <Box>
                      <Button
                        size="small"
                        variant="outlined"
                        color="inherit"
                        startIcon={<RefreshIcon />}
                        sx={{ whiteSpace: "nowrap" }}
                        onClick={() => recheck(result.before!)}
                      >
                        {t("reloadCheck")}
                      </Button>
                    </Box>
                  )}
                </ResultCard>
              )}
              {check && <CheckPanel check={check} tab={data.tab} onClose={() => setCheck(null)} />}
              {pickBar && canAdd && (
                <Stack direction="row" spacing={1} alignItems="center">
                  <TextField
                    select
                    size="small"
                    label={t("addTo")}
                    value={setId}
                    onChange={(e) => setSetId(e.target.value)}
                    slotProps={{ select: { native: true }, inputLabel: { shrink: true } }}
                    sx={{ flex: 1, minWidth: 0 }}
                  >
                    {data.sets.map((s) => (
                      <option key={s.id} value={s.id}>
                        {s.name}
                      </option>
                    ))}
                  </TextField>
                  <Button
                    variant="contained"
                    startIcon={<AddIcon />}
                    disabled={busy || !setId || picked.size === 0}
                    onClick={() => void add()}
                  >
                    {t("add")}
                  </Button>
                </Stack>
              )}
              {pickBar && (
                <Stack direction="row" spacing={1} alignItems="center">
                  <Typography variant="caption" color="text.secondary" sx={{ flex: 1, minWidth: 0 }}>
                    {t("pickHint")}
                  </Typography>
                  <Button
                    variant="outlined"
                    startIcon={<DiscoveryIcon />}
                    disabled={busy || running || picked.size === 0}
                    sx={{ whiteSpace: "nowrap", flexShrink: 0 }}
                    onClick={discover}
                  >
                    {t("discovery")}
                  </Button>
                </Stack>
              )}
            </Stack>
          </Box>
        )}
      </Stack>
    );
  }

  return (
    <Box sx={{ width: 400, minHeight: 240 }}>
      <Header access={data?.access} address={data?.address} onSettings={openSettings} />
      <Box sx={{ p: 2 }}>{body}</Box>
    </Box>
  );
}
