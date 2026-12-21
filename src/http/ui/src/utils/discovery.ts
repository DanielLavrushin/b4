import { B4SetConfig } from "@models/config";
import {
  AppliedMark,
  DSCPPath,
  DiscoveryOutcome,
  DiscoveryResult,
  DiscoverySuite,
  DomainPresetResult,
  HistoryEntry,
  IPFamily,
  StrategyFamily,
} from "@models/discovery";
import { OfferedHost } from "./pageHosts";

export type SiteVerdict = DiscoveryOutcome | "checking";

export const NO_BYPASS_PRESET = "no-bypass";
export const SET_CURRENT_PRESET = "set-current";
export const SET_PRESET_PREFIX = "set:";
export const ECH_STRIP_PRESET = "ech-strip";
export const PLAIN_FIX_PRESETS = new Set([
  "alt-address",
  "dns-redirect",
  ECH_STRIP_PRESET,
]);
export const MAX_ALTERNATES = 12;

type TFn = (key: string, opts?: Record<string, unknown>) => string;

export function presetLabel(preset: string, t: TFn): string {
  if (preset === SET_CURRENT_PRESET) return t("discovery.presetNames.setCurrent");
  if (preset.startsWith(SET_PRESET_PREFIX)) {
    return t("discovery.presetNames.set", {
      name: preset
        .slice(SET_PRESET_PREFIX.length)
        .replace(/#([0-9a-f]{8})-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i, "#$1"),
    });
  }
  return preset;
}

export function sourceSetOf<T extends { id: string; name: string }>(
  preset: string,
  sets: T[],
): T | undefined {
  return sets.find(
    (s) =>
      preset === `${SET_PRESET_PREFIX}${s.name}` ||
      preset === `${SET_PRESET_PREFIX}${s.name}#${s.id}`,
  );
}

export function ipFamilyLabel(family: IPFamily): string {
  return family === "ipv6" ? "IPv6" : "IPv4";
}

export function otherIpFamily(family: IPFamily): IPFamily {
  return family === "ipv6" ? "ipv4" : "ipv6";
}

export function unresolvedLabel(family: IPFamily | undefined, t: TFn): string {
  return family
    ? t("discovery.status.noFamilyAddress", { family: ipFamilyLabel(family) })
    : t("discovery.status.unresolved");
}

export function suiteCheckUrls(suite: DiscoverySuite): string[] {
  return (suite.domains ?? []).map((d) => d.check_url);
}

interface VerdictSource {
  outcome?: DiscoveryOutcome;
  best_success?: boolean;
  best_preset?: string;
  baseline_works?: boolean;
  dns_result?: {
    transport_blocked?: boolean;
    expected_ips?: string[];
    alternative_ips?: string[];
    gateway_ips?: string[];
  };
}

export function gatewayIntercepted(dns?: VerdictSource["dns_result"]): boolean {
  return (
    !!dns?.gateway_ips?.length &&
    !dns.expected_ips?.length &&
    !dns.alternative_ips?.length
  );
}

export function verdictOf(r: VerdictSource, finished: boolean): SiteVerdict {
  if (r.outcome) return r.outcome;
  if (r.baseline_works) return "works_without_bypass";
  if (r.best_success && r.best_preset && r.best_preset !== NO_BYPASS_PRESET) {
    return "found";
  }
  if (gatewayIntercepted(r.dns_result)) return "gateway_intercepted";
  if (r.dns_result?.transport_blocked && !r.dns_result.alternative_ips?.length) {
    return "address_blocked";
  }
  return finished ? "not_found" : "checking";
}

export interface Confirmation {
  passed: number;
  tries: number;
}

interface ConfirmationCounts {
  confirmed?: number;
  confirm_tries?: number;
}

interface ConfirmationSource extends ConfirmationCounts {
  results?: Record<string, ConfirmationCounts>;
}

export function confirmationOf(
  source: ConfirmationSource,
  preset: string,
): Confirmation | null {
  const counts = source.results?.[preset] ?? source;
  const tries = counts.confirm_tries ?? 0;
  if (!tries) return null;
  return { passed: counts.confirmed ?? 0, tries };
}

function confirmationPassed(
  source: ConfirmationSource,
  preset: string,
): boolean {
  const c = confirmationOf(source, preset);
  return !!c && c.passed >= c.tries;
}

export interface ApplyTarget {
  domains: string[];
  set: B4SetConfig;
  preset: string;
  urls: string[];
  setId?: string;
  dscpPath?: DSCPPath;
  hosts?: OfferedHost[];
}

export function checkUrlsFor(
  suite: DiscoverySuite,
  domains: string[],
): string[] {
  const byDomain = new Map(
    (suite.domains ?? []).map((d) => [d.domain.toLowerCase(), d.check_url]),
  );
  return domains.map(
    (d) => byDomain.get(d.toLowerCase()) || `https://${d}/`,
  );
}

export interface FoundGroup {
  kind: "found";
  key: string;
  domains: string[];
  preset: string;
  family?: StrategyFamily;
  set: B4SetConfig | null;
  results: DiscoveryResult[];
  confirmation: Confirmation | null;
  unconfirmed: boolean;
  order: number;
  alternates?: string[];
}

export interface SiteEntry {
  kind: "site";
  key: string;
  domain: string;
  verdict: Exclude<SiteVerdict, "found">;
  result: DiscoveryResult;
  order: number;
}

export type ResultEntry = FoundGroup | SiteEntry;

const emptyDns = (): B4SetConfig["dns"] => ({
  enabled: false,
  target_dns: "",
  doh_url: "",
  fragment_query: false,
  fragment_order: "start_first",
  strict: false,
});

export function pinsFor(
  set: B4SetConfig,
  domains: string[],
): Record<string, string[]> | undefined {
  const all = set.dns?.pins;
  if (!all) return undefined;
  const wanted = domains.map((d) => d.toLowerCase());
  const kept: Record<string, string[]> = {};
  for (const [pin, ips] of Object.entries(all)) {
    const key = pin.toLowerCase();
    if (wanted.some((d) => d === key || d.endsWith(`.${key}`))) kept[key] = ips;
  }
  return Object.keys(kept).length > 0 ? kept : undefined;
}

export function normalizeSet(set: B4SetConfig): B4SetConfig {
  const targets = set.targets ?? ({} as B4SetConfig["targets"]);
  return {
    ...set,
    targets: {
      ...targets,
      sni_domains: targets.sni_domains ?? [],
      ip: targets.ip ?? [],
      geosite_categories: targets.geosite_categories ?? [],
      geoip_categories: targets.geoip_categories ?? [],
      asns: targets.asns ?? [],
    },
    dns: set.dns ?? emptyDns(),
  };
}

export function echCoverNames(
  results: { ech_cover_name?: string }[],
): string[] {
  return [
    ...new Set(
      results
        .map((r) => r.ech_cover_name)
        .filter((name): name is string => !!name),
    ),
  ];
}

export function scopeSet(
  set: B4SetConfig,
  domains: string[],
  keepDns: boolean,
  coverNames: string[] = [],
): B4SetConfig {
  const base = normalizeSet(set);
  const pins = pinsFor(base, domains);
  const names = [...domains];
  for (const cover of coverNames) {
    if (!names.includes(cover)) names.push(cover);
  }
  return {
    ...base,
    targets: {
      ...base.targets,
      sni_domains: names,
      ip: [],
      geosite_categories: [],
      geoip_categories: [],
      asns: [],
    },
    dns: {
      ...(keepDns ? base.dns : emptyDns()),
      pins,
      ...(base.dns.strip_ech ? { strip_ech: true } : {}),
    },
  };
}

export function extraTargetNames(set: B4SetConfig, domains: string[]): string[] {
  const shown = new Set(domains.map((d) => d.toLowerCase()));
  return (set.targets?.sni_domains ?? []).filter(
    (d) => !shown.has(d.toLowerCase()),
  );
}

export const hasPins = (set: B4SetConfig): boolean =>
  Object.keys(set.dns?.pins ?? {}).length > 0;

export function dnsPoisoned(results: DiscoveryResult[]): boolean {
  return results.some((dr) => !!dr.dns_result?.is_poisoned);
}

function alternatesKeepDns(
  results: Pick<DiscoveryResult, "dns_result">[],
): boolean {
  return results.some(
    (dr) =>
      !!dr.dns_result?.is_poisoned ||
      !!dr.dns_result?.system_serves_with_strategy,
  );
}

export function buildResultEntries(
  suite: DiscoverySuite,
  finished: boolean,
): ResultEntry[] {
  const results = suite.domain_discovery_results ?? {};
  const order = new Map<string, number>();
  (suite.domains ?? []).forEach((d, i) => order.set(d.domain, i));
  Object.keys(results).forEach((d) => {
    if (!order.has(d)) order.set(d, order.size);
  });
  const rank = (d: string) => order.get(d) ?? Number.MAX_SAFE_INTEGER;
  const byRank = (a: string, b: string) => rank(a) - rank(b);

  const entries: ResultEntry[] = [];
  const grouped = new Set<string>();

  const pushGroup = (
    domains: string[],
    preset: string,
    set: B4SetConfig | null,
    family?: StrategyFamily,
    alternates?: string[],
  ) => {
    const rs = domains.map((d) => results[d]).filter(Boolean);
    const confs = rs.map((dr) => confirmationOf(dr, preset));
    const confirmation =
      confs.length > 0 && confs.every((c) => c !== null)
        ? {
            passed: Math.min(...confs.map((c) => c.passed)),
            tries: confs[0].tries,
          }
        : null;
    const unconfirmed =
      suite.status === "canceled" ||
      rs.some((dr) => !confirmationPassed(dr, preset));
    entries.push({
      kind: "found",
      key: `${preset}::${domains.join(",")}`,
      domains,
      preset,
      family: family ?? rs[0]?.results?.[preset]?.family,
      set: suite.rules_changed ? null : set,
      results: rs,
      confirmation,
      unconfirmed,
      order: Math.min(...domains.map(rank)),
      alternates,
    });
    domains.forEach((d) => grouped.add(d));
  };

  for (const g of suite.strategy_groups ?? []) {
    const domains = g.domains
      .filter((d) => results[d] && verdictOf(results[d], finished) === "found")
      .sort(byRank);
    if (domains.length === 0) continue;
    pushGroup(
      domains,
      g.winner_preset,
      g.set ? normalizeSet(g.set) : null,
      g.family,
      g.alternates,
    );
  }

  const fallback = new Map<string, string[]>();
  for (const dr of Object.values(results)) {
    if (grouped.has(dr.domain)) continue;
    const verdict = verdictOf(dr, finished);
    if (verdict === "found") {
      const list = fallback.get(dr.best_preset) ?? [];
      list.push(dr.domain);
      fallback.set(dr.best_preset, list);
      continue;
    }
    entries.push({
      kind: "site",
      key: dr.domain,
      domain: dr.domain,
      verdict,
      result: dr,
      order: rank(dr.domain),
    });
  }
  for (const [preset, domains] of fallback) {
    const sorted = [...domains].sort(byRank);
    const rs = sorted.map((d) => results[d]);
    const raw = rs[0]?.results?.[preset]?.set;
    pushGroup(
      sorted,
      preset,
      raw ? scopeSet(raw, sorted, dnsPoisoned(rs), echCoverNames(rs)) : null,
    );
  }

  return entries.sort((a, b) => a.order - b.order);
}

export interface Alternate {
  preset: string;
  family?: StrategyFamily;
  set: B4SetConfig;
  speed: number;
}

interface PresetResults {
  results?: Record<string, DomainPresetResult>;
}

export function alternatesOf(
  sources: PresetResults[],
  domains: string[],
  winner: string,
  keepDns: boolean,
  coverNames: string[],
  limit = 5,
  listed?: string[],
): Alternate[] {
  const first = sources[0];
  if (!first?.results) return [];
  const out: Alternate[] = [];
  const names = listed ?? Object.keys(first.results);
  for (const preset of names) {
    const r = first.results[preset];
    if (!r || preset === winner || preset === NO_BYPASS_PRESET) continue;
    if (r.status !== "complete" || !r.set) continue;
    if (!sources.every((s) => s.results?.[preset]?.status === "complete")) {
      continue;
    }
    out.push({
      preset,
      family: r.family,
      set: scopeSet(r.set, domains, keepDns, coverNames),
      speed: Math.min(...sources.map((s) => s.results?.[preset]?.speed ?? 0)),
    });
  }
  if (!listed) out.sort((a, b) => b.speed - a.speed);
  return limit > 0 ? out.slice(0, limit) : out;
}

export function alternatesFor(
  group: FoundGroup,
  limit = MAX_ALTERNATES,
): Alternate[] {
  return alternatesOf(
    group.results,
    group.domains,
    group.preset,
    alternatesKeepDns(group.results),
    echCoverNames(group.results),
    limit,
    group.alternates,
  );
}

export function siteAlternates(
  dr: DiscoveryResult,
  limit = MAX_ALTERNATES,
): Alternate[] {
  return alternatesOf(
    [dr],
    [dr.domain],
    NO_BYPASS_PRESET,
    dnsPoisoned([dr]),
    echCoverNames([dr]),
    limit,
    dr.alternates,
  );
}

export function historyAlternates(
  entry: HistoryEntry,
  domains: string[],
  main: string,
  limit = MAX_ALTERNATES,
): Alternate[] {
  const found = historyVerdict(entry) === "found";
  const scope = domains.length > 0 ? domains : [entry.domain];
  const all = alternatesOf(
    [entry],
    scope,
    found ? main : NO_BYPASS_PRESET,
    alternatesKeepDns([entry]) || !!entry.set?.dns?.enabled,
    echCoverNames([entry]),
    0,
    entry.alternates,
  );
  const offered =
    entry.alternates || !found || scope.length < 2
      ? all
      : all.filter((a) => a.preset !== entry.best_preset);
  return limit > 0 ? offered.slice(0, limit) : offered;
}

export function appliedMarks(
  history: HistoryEntry[],
  domains: string[],
): Record<string, AppliedMark> {
  const wanted = new Set(domains.map((d) => d.toLowerCase()));
  const merged: Record<string, AppliedMark> = {};
  for (const entry of history) {
    if (!entry.applied || !wanted.has(entry.domain.toLowerCase())) continue;
    for (const [preset, mark] of Object.entries(entry.applied)) {
      const seen = merged[preset];
      if (!seen || new Date(mark.at) > new Date(seen.at)) merged[preset] = mark;
    }
  }
  return merged;
}

export interface TestedCounts {
  tested: number;
  worked: number;
  failed: number;
}

export function testedCounts(dr: DiscoveryResult): TestedCounts {
  const all = Object.values(dr.results ?? {});
  const worked = all.filter((r) => r.status === "complete").length;
  const failed = all.filter((r) => r.status === "failed").length;
  return { tested: all.length, worked, failed };
}

export function triesUntilFound(dr: DiscoveryResult, preset: string): number {
  const winner = dr.results?.[preset];
  if (!winner) return 0;
  const priority = winner.priority ?? 0;
  const before = Object.values(dr.results).filter(
    (r) =>
      r.preset_name !== preset &&
      (r.phase ?? "") === (winner.phase ?? "") &&
      (r.priority ?? 0) < priority,
  ).length;
  return before + 1;
}

const isOn = (mode?: string) => !!mode && mode !== "off";

export function describeStrategy(set: B4SetConfig, t: TFn): string {
  const S = (key: string, opts?: Record<string, unknown>) =>
    t(`discovery.strategy.${key}`, opts);
  const parts: string[] = [];
  const split = set.fragmentation?.strategy ?? "none";
  const faking = !!set.faking?.sni;
  const pinned = hasPins(set);

  if (split !== "none") {
    parts.push(S(`split.${split}`));
    if (faking) parts.push(S("fake"));
  } else if (faking) {
    parts.push(S("fakeOnly"));
  } else if (pinned) {
    parts.push(S("pinsOnly"));
  } else if (set.dns?.enabled) {
    parts.push(S("dnsOnly"));
  } else if (set.dns?.strip_ech) {
    parts.push(S("stripEchOnly"));
  } else {
    parts.push(S("split.none"));
  }

  const tcp = set.tcp;
  if (tcp?.drop_sack) parts.push(S("extras.sack"));
  if (isOn(tcp?.desync?.mode)) parts.push(S("extras.desync"));
  if (isOn(tcp?.incoming?.mode)) parts.push(S("extras.incoming"));
  if (isOn(tcp?.win?.mode)) parts.push(S("extras.window"));
  const ws = tcp?.wssize;
  if (ws?.enabled && (ws.window > 0 || ws.scale > 0 || ws.strip_scale)) {
    parts.push(S("extras.wssize"));
  }
  if ((tcp?.seg2delay ?? 0) > 0) parts.push(S("extras.delay"));
  if (faking && (set.faking.tcp_md5 || set.faking.md5_on_fake)) {
    parts.push(S("extras.md5"));
  }
  if (set.dns?.enabled && (split !== "none" || faking || pinned)) {
    parts.push(S("extras.dns"));
  }
  if (pinned && (split !== "none" || faking)) parts.push(S("extras.pins"));
  if (
    set.dns?.strip_ech &&
    (split !== "none" || faking || pinned || set.dns.enabled)
  ) {
    parts.push(S("extras.stripEch"));
  }

  const sentence = parts.join(S("join"));
  return sentence.charAt(0).toUpperCase() + sentence.slice(1) + S("end");
}

const SECOND_LEVEL = new Set(["co", "com", "org", "net", "gov", "edu", "ac"]);

export function suggestSetName(domain: string): string {
  const labels = domain
    .toLowerCase()
    .replace(/^\*\./, "")
    .split(".")
    .filter((l) => l.length > 0);
  if (labels.length === 0) return domain;
  if (labels[0] === "www" && labels.length > 1) labels.shift();
  if (labels.length === 1) return labels[0];
  if (/^\d+$/.test(labels[labels.length - 1])) return domain;
  const last = labels[labels.length - 1];
  const second = labels[labels.length - 2];
  if (labels.length >= 3 && last.length === 2 && SECOND_LEVEL.has(second)) {
    return labels[labels.length - 3];
  }
  return second;
}

export function strategySuffix(set: B4SetConfig): string {
  let suffix = "";
  if (set.targets?.tls) suffix += `-tls${set.targets.tls.replace(".", "")}`;
  if (set.targets?.ip_version) suffix += `-ipv${set.targets.ip_version}`;
  return suffix;
}

export function historyVerdict(e: HistoryEntry): DiscoveryOutcome {
  const v = verdictOf(e, true);
  return v === "checking" ? "not_found" : v;
}

export function historySet(e: HistoryEntry): B4SetConfig | null {
  if (e.rules_changed) return null;
  if (e.set) return normalizeSet(e.set);
  const raw = e.results?.[e.best_preset]?.set;
  if (!raw) return null;
  return scopeSet(
    raw,
    [e.domain],
    !!e.dns_result?.is_poisoned,
    echCoverNames([e]),
  );
}

export function historyUnconfirmed(e: HistoryEntry, preset: string): boolean {
  return e.status === "canceled" || !confirmationPassed(e, preset);
}

export function formatDuration(
  t: TFn,
  startStr: string,
  endStr?: string,
): string {
  const start = new Date(startStr).getTime();
  const end = endStr ? new Date(endStr).getTime() : Date.now();
  if (Number.isNaN(start) || Number.isNaN(end) || end < start) return "";
  const total = Math.floor((end - start) / 1000);
  const min = Math.floor(total / 60);
  const sec = total % 60;
  if (min === 0) return t("discovery.duration.seconds", { sec });
  return t("discovery.duration.minutes", { min, sec });
}

export function formatTimeAgo(
  t: TFn,
  dateStr: string,
  fallback?: string,
): string {
  let date = new Date(dateStr);
  if (Number.isNaN(date.getTime()) || date.getFullYear() < 1970) {
    if (fallback) {
      date = new Date(fallback);
    }
    if (Number.isNaN(date.getTime()) || date.getFullYear() < 1970) {
      return "";
    }
  }
  const diff = Date.now() - date.getTime();
  if (diff < 0) return t("core.timeAgo.justNow");
  const minutes = Math.floor(diff / 60000);
  if (minutes < 1) return t("core.timeAgo.justNow");
  if (minutes < 60) return t("core.timeAgo.minutesAgo", { count: minutes });
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return t("core.timeAgo.hoursAgo", { count: hours });
  const days = Math.floor(hours / 24);
  if (days < 30) return t("core.timeAgo.daysAgo", { count: days });
  return t("core.timeAgo.monthsAgo", { count: Math.floor(days / 30) });
}

export function formatSpeed(bytesPerSec: number): string {
  if (!bytesPerSec || bytesPerSec <= 0) return "";
  const kb = bytesPerSec / 1024;
  if (kb >= 1024) return `${(kb / 1024).toFixed(1)} MB/s`;
  return `${kb.toFixed(0)} KB/s`;
}
