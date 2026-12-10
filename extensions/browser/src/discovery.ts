import { hostOf, SetDomainMatch, SiteGroup, siteOf, TabState, verdict } from "./hosts";

export type RunStatus = "pending" | "running" | "complete" | "failed" | "canceled";

export type Outcome =
  | "found"
  | "works_without_bypass"
  | "address_blocked"
  | "gateway_intercepted"
  | "unresolved"
  | "bad_link"
  | "not_found";

export interface DomainResult {
  best_preset?: string;
  outcome?: Outcome | "";
  unconfirmed?: boolean;
  link_status?: number;
}

export interface StrategyGroup {
  winner_preset: string;
  domains: string[];
  set?: { targets?: object } & Record<string, unknown>;
}

export type VerdictStatus = "covered" | "current_works" | "partial" | "not_needed" | "none" | "incomplete";

export interface SetVerdict {
  status: VerdictStatus;
  winner_preset?: string;
  family?: string;
  set?: Record<string, unknown>;
  covered?: string[];
}

export interface Suite {
  id: string;
  status: RunStatus;
  total_checks: number;
  completed_checks: number;
  domains?: { domain: string; check_url: string }[];
  domain_discovery_results?: Record<string, DomainResult>;
  strategy_groups?: StrategyGroup[];
  dscp_path?: unknown;
  set_id?: string;
  set_verdict?: SetVerdict;
  current_phase?: string;
  stopped_early?: boolean;
  hosts_total?: number;
  hosts_done?: number;
  hosts_skipped?: boolean;
  rules_changed?: boolean;
}

export interface Run {
  id: string;
  tabId: number;
  created: Record<string, string>;
}

export interface SiteOutcome {
  site: string;
  outcome: Outcome | "checking" | "";
  preset: string;
  unconfirmed: boolean;
  linkStatus: number;
}

export const runKey = (tabId: number) => `discovery:${tabId}`;

export const ended = (suite: Suite): boolean =>
  suite.status === "complete" || suite.status === "failed" || suite.status === "canceled";

export const CURRENT_PRESET = "set-current";
const SET_PRESET_PREFIX = "set:";

export function setPresetName(preset: string): string | undefined {
  if (!preset.startsWith(SET_PRESET_PREFIX)) return undefined;
  return preset
    .slice(SET_PRESET_PREFIX.length)
    .replace(/#([0-9a-f]{8})-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i, "#$1");
}
const MAX_SET_URLS = 5;
const PLAIN_FIX_FAMILIES = new Set(["alt_address", "dns_redirect", "ech_strip"]);

export function probeHost(group: SiteGroup, tab: TabState | undefined, matches: SetDomainMatch[] | null): string {
  const fails = (host: string) => tab?.hosts[host]?.fail ?? 0;
  const open = group.hosts.filter((h) => !matches || verdict(h, matches).kind !== "handled");
  return [...(open.length ? open : group.hosts)].sort((a, b) => fails(b) - fails(a))[0] ?? group.site;
}

export const probeUrl = (group: SiteGroup, tab: TabState | undefined, matches: SetDomainMatch[] | null): string =>
  `https://${probeHost(group, tab, matches)}/`;

export function setRunUrls(probes: string[], stored: string[] = []): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  for (const url of [...probes, ...stored]) {
    const key = hostOf(url) || url;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(url);
    if (out.length === MAX_SET_URLS) break;
  }
  return out;
}

export function pinsFor(set: Record<string, unknown>, domains: string[]): Record<string, string[]> | undefined {
  const all = (set.dns as { pins?: Record<string, string[]> } | undefined)?.pins;
  if (!all) return undefined;
  const wanted = domains.map((d) => d.toLowerCase());
  const kept: Record<string, string[]> = {};
  for (const [pin, ips] of Object.entries(all)) {
    const key = pin.toLowerCase();
    if (wanted.some((d) => d === key || d.endsWith(`.${key}`))) kept[key] = ips;
  }
  return Object.keys(kept).length > 0 ? kept : undefined;
}

export function canReplace(suite: Suite): boolean {
  const v = suite.set_verdict;
  return (
    !!suite.set_id &&
    v?.status === "covered" &&
    !!v.set &&
    !!v.covered?.length &&
    !!v.winner_preset &&
    v.winner_preset !== CURRENT_PRESET &&
    !PLAIN_FIX_FAMILIES.has(v.family ?? "")
  );
}

export type Tone = "ok" | "warning" | "error" | "neutral";

const VERDICT_TONE: Partial<Record<VerdictStatus, Tone>> = {
  covered: "ok",
  current_works: "ok",
  partial: "warning",
  none: "error",
};

export function toneOf(suite: Suite): Tone {
  if (!ended(suite)) return "neutral";
  if (suite.status === "failed") return "error";
  if (suite.set_id) return VERDICT_TONE[suite.set_verdict?.status ?? "incomplete"] ?? "neutral";
  if ((suite.strategy_groups ?? []).some((g) => g.set)) return "ok";
  return siteOutcomes(suite).some((o) => o.outcome === "not_found") ? "error" : "neutral";
}

export function siteOutcomes(suite: Suite): SiteOutcome[] {
  const domains = (suite.domains ?? []).map((d) => d.domain);
  const shared = (domain: string) => domains.filter((d) => siteOf(d) === siteOf(domain)).length > 1;
  return domains.map((domain) => {
    const r = suite.domain_discovery_results?.[domain];
    return {
      site: shared(domain) ? domain : siteOf(domain),
      outcome: r?.outcome || (ended(suite) ? "" : "checking"),
      preset: r?.best_preset ?? "",
      unconfirmed: !!r?.unconfirmed,
      linkStatus: r?.link_status ?? 0,
    };
  });
}

export function stopAction(suite: Suite): { label: "stop" | "stopConfirm" | "stopNow"; now: boolean } {
  const inHosts = suite.current_phase === "page_hosts";
  if (!inHosts && (suite.stopped_early || suite.current_phase === "confirmation")) return { label: "stopNow", now: true };
  const found = siteOutcomes(suite).some((o) => o.outcome === "found");
  return { label: found && !inHosts ? "stopConfirm" : "stop", now: false };
}

export const stopKey = (suite: Suite): string => `${suite.current_phase ?? ""}:${stopAction(suite).label}`;

const UNCOUNTED_PHASES = new Set(["optimization", "combination", "confirmation"]);

export function progressOf(suite: Suite): { done: number; total: number } | null {
  if (suite.current_phase === "page_hosts") {
    const total = suite.hosts_total ?? 0;
    return total && !suite.hosts_skipped ? { done: Math.min(suite.hosts_done ?? 0, total), total } : null;
  }
  if (suite.stopped_early || !suite.total_checks || UNCOUNTED_PHASES.has(suite.current_phase ?? "")) return null;
  return { done: suite.completed_checks, total: suite.total_checks };
}

export function unappliedNote(suite: Suite): "rulesChanged" | "noSet" | "" {
  if (!ended(suite)) return "";
  if (suite.rules_changed) return "rulesChanged";
  if (suite.set_id || (suite.strategy_groups ?? []).some((g) => g.set)) return "";
  return siteOutcomes(suite).some((o) => o.outcome === "found") ? "noSet" : "";
}

export const groupSites = (group: StrategyGroup): string[] => [...new Set(group.domains.map(siteOf))];

export function setFor(suite: Suite, group: StrategyGroup): Record<string, unknown> {
  const sites = groupSites(group);
  const urls = (suite.domains ?? []).filter((d) => group.domains.includes(d.domain)).map((d) => d.check_url);
  return {
    ...group.set,
    name: sites[0],
    targets: { ...group.set?.targets, sni_domains: sites },
    discovery: { urls },
  };
}
