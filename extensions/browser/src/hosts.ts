import { getDomain } from "tldts";
import { B4Set, ipPriority, openSetNamed, scoped } from "./api";

export type ErrorClass = "dns" | "reset" | "timeout" | "refused" | "protocol" | "tls" | "cert" | "page";

export interface HostStats {
  ok: number;
  fail: number;
  error: ErrorClass | "";
  last: number;
  ips?: string[];
  open?: Record<string, number>;
  answered?: boolean;
}

export interface TabState {
  page: string;
  started?: number;
  status?: number;
  hosts: Record<string, HostStats>;
}

export interface SiteGroup {
  site: string;
  hosts: string[];
  fail: number;
  ok: number;
  waiting: boolean;
  errors: ErrorClass[];
}

export interface SetDomainMatch {
  domain: string;
  set_name: string;
  set_id: string;
  via: string;
  relation: string;
  entry: string;
  enabled: boolean;
  handles?: boolean;
}

export type VerdictKind = "handled" | "listed" | "disabled" | "none";

export interface Verdict {
  kind: VerdictKind;
  set: string;
  setId?: string;
  addable: boolean;
}

export type LineKind = VerdictKind | "scoped" | "address" | "routed";

export interface LineFacts {
  engineDown?: boolean;
  scoped?: boolean;
  byAddress?: string;
  ipFirst?: boolean;
  routed?: string;
}

const ERROR_CLASSES: Record<string, ErrorClass> = {
  "net::ERR_NAME_NOT_RESOLVED": "dns",
  "net::ERR_NAME_RESOLUTION_FAILED": "dns",
  "net::ERR_CONNECTION_RESET": "reset",
  "net::ERR_CONNECTION_CLOSED": "reset",
  "net::ERR_CONNECTION_ABORTED": "reset",
  "net::ERR_EMPTY_RESPONSE": "reset",
  "net::ERR_SOCKET_NOT_CONNECTED": "reset",
  "net::ERR_CONNECTION_TIMED_OUT": "timeout",
  "net::ERR_TIMED_OUT": "timeout",
  "net::ERR_CONNECTION_REFUSED": "refused",
  "net::ERR_ADDRESS_UNREACHABLE": "refused",
  "net::ERR_QUIC_PROTOCOL_ERROR": "protocol",
  "net::ERR_HTTP2_PROTOCOL_ERROR": "protocol",
  NS_ERROR_UNKNOWN_HOST: "dns",
  NS_ERROR_NET_RESET: "reset",
  NS_ERROR_CONNECTION_REFUSED: "refused",
  NS_ERROR_NET_TIMEOUT: "timeout",
};

const ABORTED = new Set(["net::ERR_ABORTED", "NS_BINDING_ABORTED"]);

export const CHECK_DOMAIN_LIMIT = 32;

export const MAX_HOST_IPS = 4;

export const NO_ANSWER_MS = 10_000;

export const HTTP_ERROR = 400;

export const WATCHED_TYPES = ["main_frame", "sub_frame", "stylesheet", "script", "image", "font"] as const;

const CATCH_ALL_PATTERNS = new Set([".*", "^.*$", ".+", "^.+$", "(.*)", "^(.*)$"]);

export function isCatchAll(entry = ""): boolean {
  const value = entry.trim().toLowerCase();
  return value.startsWith("regexp:") && CATCH_ALL_PATTERNS.has(value.slice("regexp:".length).trim());
}

export function errorClass(error: string): ErrorClass | null {
  if (ERROR_CLASSES[error]) return ERROR_CLASSES[error];
  if (error.startsWith("net::ERR_CERT_")) return "cert";
  if (error.startsWith("net::ERR_SSL_") || error.startsWith("SSL ")) return "tls";
  return null;
}

export function failureClass(error: string, mainFrame: boolean): ErrorClass | null {
  const cls = errorClass(error);
  if (cls || !mainFrame || ABORTED.has(error)) return cls;
  return "page";
}

export function hostOf(url: string): string {
  try {
    const u = new URL(url);
    return ["http:", "https:", "ws:", "wss:"].includes(u.protocol) ? u.hostname : "";
  } catch {
    return "";
  }
}

export function isIP(host: string): boolean {
  return host.startsWith("[") || /^[\d.]+$/.test(host);
}

const LOCAL_HOST =
  /^(localhost|.+\.localhost|127(\.\d+){3}|10(\.\d+){3}|192\.168(\.\d+){2}|172\.(1[6-9]|2\d|3[01])(\.\d+){2}|169\.254(\.\d+){2}|\[::1\]|\[f[cd][0-9a-f]{2}:.*\]|\[fe[89ab][0-9a-f]:.*\])$/;

export function isLocal(host: string): boolean {
  return LOCAL_HOST.test(host);
}

export function newTab(page: string, started = 0, status = 0): TabState {
  return status ? { page, started, status, hosts: {} } : { page, started, hosts: {} };
}

function statsOf(tab: TabState, host: string): HostStats {
  return (tab.hosts[host] ??= { ok: 0, fail: 0, error: "", last: 0 });
}

export function start(tab: TabState, url: string, id: string, now: number): boolean {
  const host = hostOf(url);
  if (!host) return false;
  (statsOf(tab, host).open ??= {})[id] = now;
  return true;
}

export function settle(tab: TabState, url: string, id: string, answered: boolean): boolean {
  const h = tab.hosts[hostOf(url)];
  if (!h?.open || !(id in h.open)) return false;
  delete h.open[id];
  if (!Object.keys(h.open).length) delete h.open;
  if (answered) h.answered = true;
  return true;
}

export function isWaiting(h: HostStats, now: number): boolean {
  if (h.ok || h.fail || h.answered) return false;
  return Object.values(h.open ?? {}).some((t) => t + NO_ANSWER_MS <= now);
}

export function nextDeadline(tab: TabState | undefined, now: number): number | undefined {
  const due = Object.values(tab?.hosts ?? {})
    .flatMap((h) => Object.values(h.open ?? {}))
    .map((t) => t + NO_ANSWER_MS)
    .filter((at) => at > now);
  return due.length ? Math.min(...due) : undefined;
}

export const unseen = (tab: TabState | undefined, url: string): boolean => !tab?.page && /^https?:\/\//i.test(url);

export function since(tab: TabState | undefined, from: number): TabState | undefined {
  if (!tab || (tab.started ?? 0) >= from) return tab;
  const hosts: Record<string, HostStats> = {};
  for (const [host, h] of Object.entries(tab.hosts)) {
    const open = Object.entries(h.open ?? {}).filter(([, t]) => t >= from);
    if (open.length) hosts[host] = { ok: 0, fail: 0, error: "", last: 0, open: Object.fromEntries(open) };
  }
  return { page: tab.page, started: from, hosts };
}

export interface CheckRow {
  fail: number;
  ok: number;
  waiting: boolean;
  answer: number;
}

export const troubled = (rows: readonly CheckRow[]): boolean => rows.some((r) => r.fail > 0 || r.waiting);

export function checkStatus(rows: readonly CheckRow[], loading: boolean): "error" | "warning" | "ok" | "neutral" {
  if (rows.some((r) => r.fail > 0 || (r.waiting && !loading))) return "error";
  if (rows.some((r) => r.answer)) return "warning";
  return !loading && rows.every((r) => r.ok > 0) ? "ok" : "neutral";
}

export function pageStatus(tab: TabState | undefined, site: string): number {
  const status = tab?.status ?? 0;
  return status >= HTTP_ERROR && siteOf(hostOf(tab?.page ?? "")) === site ? status : 0;
}

export function record(
  tab: TabState,
  url: string,
  error: string | undefined,
  now: number,
  mainFrame = false,
  ip = "",
  cached = false,
): ErrorClass | "ok" | null {
  const host = hostOf(url);
  if (!host) return null;
  const cls = error === undefined ? "ok" : failureClass(error, mainFrame);
  if (!cls || (cached && cls === "ok")) return null;
  const h = statsOf(tab, host);
  if (cls === "ok") {
    h.ok++;
  } else {
    h.fail++;
    h.error = cls;
    h.last = now;
  }
  if (ip && !h.ips?.includes(ip)) h.ips = [ip, ...(h.ips ?? [])].slice(0, MAX_HOST_IPS);
  return cls;
}

export function siteOf(host: string): string {
  return getDomain(host, { allowPrivateDomains: true }) ?? host;
}

export interface Quiet {
  hidden?: readonly string[];
  blocked?: Readonly<Record<string, string>>;
}

export const BLOCKED_LIMIT = 500;

function muted(host: string, b4Host: string, quiet: Quiet): boolean {
  if (host === b4Host || isLocal(host)) return true;
  if (quiet.blocked && Object.hasOwn(quiet.blocked, host)) return true;
  return !!quiet.hidden?.length && quiet.hidden.includes(siteOf(host));
}

export function sites(tab: TabState | undefined, now = Date.now(), b4Host = "", quiet: Quiet = {}): SiteGroup[] {
  const groups = new Map<string, SiteGroup>();
  for (const [host, h] of Object.entries(tab?.hosts ?? {})) {
    if (muted(host, b4Host, quiet)) continue;
    const site = siteOf(host);
    let g = groups.get(site);
    if (!g) groups.set(site, (g = { site, hosts: [], fail: 0, ok: 0, waiting: false, errors: [] }));
    g.fail += h.fail;
    g.ok += h.ok;
    const waiting = isWaiting(h, now);
    g.waiting ||= waiting;
    if (h.fail > 0 || waiting) g.hosts.push(host);
    if (h.error && !g.errors.includes(h.error)) g.errors.push(h.error);
  }
  return [...groups.values()];
}

export function failingSites(
  tab: TabState | undefined,
  now = Date.now(),
  b4Host = "",
  quiet: Quiet = {},
): SiteGroup[] {
  return sites(tab, now, b4Host, quiet)
    .filter((g) => g.fail > 0 || g.waiting)
    .map((g) => ({ ...g, hosts: g.hosts.sort() }))
    .sort((a, b) => b.fail - a.fail || a.site.localeCompare(b.site));
}

export function pageSite(page: string, failing: SiteGroup[], b4Host = "", quiet: Quiet = {}): SiteGroup | undefined {
  const host = hostOf(page);
  if (!host || isIP(host) || muted(host, b4Host, quiet)) return undefined;
  const site = siteOf(host);
  if (failing.some((g) => g.site === site)) return undefined;
  return { site, hosts: [host], fail: 0, ok: 0, waiting: false, errors: [] };
}

export function lookupHosts(
  tab: TabState | undefined,
  page: string,
  now = Date.now(),
  b4Host = "",
  hidden: readonly string[] = [],
): string[] {
  const failing = failingSites(tab, now, b4Host, { hidden }).flatMap((g) => g.hosts);
  return [...new Set([...failing, ...(pageSite(page, [], b4Host, { hidden })?.hosts ?? [])])];
}

export function blockedBy(
  hosts: Iterable<string>,
  matches: SetDomainMatch[],
  blockers: ReadonlySet<string>,
): Record<string, string> {
  const out: Record<string, string> = {};
  for (const host of hosts) {
    const m = handlerOf(host, matches);
    if (m && blockers.has(m.set_id)) out[host] = m.set_id;
  }
  return out;
}

export function mergeBlocked(
  stored: Readonly<Record<string, string>>,
  asked: ReadonlySet<string>,
  found: Readonly<Record<string, string>>,
  blockers: ReadonlySet<string>,
): Record<string, string> {
  const kept = Object.entries(stored).filter(([host, set]) => blockers.has(set) && !asked.has(host));
  return Object.fromEntries([...kept, ...Object.entries(found)].slice(-BLOCKED_LIMIT));
}

export function chunks<T>(list: T[], size = CHECK_DOMAIN_LIMIT): T[][] {
  const out: T[][] = [];
  for (let i = 0; i < list.length; i += size) out.push(list.slice(i, i + size));
  return out;
}

export const handlerOf = (host: string, matches: SetDomainMatch[]): SetDomainMatch | undefined =>
  matches.find((m) => m.domain === host && m.relation !== "covers" && m.handles);

export function verdict(host: string, matches: SetDomainMatch[]): Verdict {
  const mine = matches.filter((m) => m.domain === host && m.relation !== "covers");
  const addable = !isIP(host);
  const handler = mine.find((m) => m.handles);
  if (handler) return { kind: "handled", set: handler.set_name, setId: handler.set_id, addable };
  const named = mine.filter((m) => !isCatchAll(m.entry));
  const listed = named.find((m) => m.enabled) ?? named[0];
  if (!listed) return { kind: "none", set: "", addable };
  return { kind: listed.enabled ? "listed" : "disabled", set: listed.set_name, setId: listed.set_id, addable };
}

export function lineOf(v: Verdict, facts: LineFacts): { kind: LineKind; set: string } {
  if (v.kind === "handled") {
    if (facts.engineDown) return { kind: "listed", set: v.set };
    if (facts.scoped) return { kind: "scoped", set: v.set };
    if (facts.byAddress && facts.ipFirst && facts.byAddress !== v.set) return { kind: "address", set: facts.byAddress };
    return facts.routed ? { kind: "routed", set: facts.routed } : { kind: "handled", set: v.set };
  }
  if (facts.byAddress && !facts.engineDown) return { kind: "address", set: facts.byAddress };
  return { kind: v.kind, set: v.set };
}

export function siteVerdict(group: SiteGroup, matches: SetDomainMatch[]): Verdict {
  const verdicts = group.hosts.map((h) => verdict(h, matches));
  const open = verdicts.find((v) => v.kind !== "handled");
  return { ...(open ?? verdicts[0]), addable: !isIP(group.site) };
}

export function addressSet(
  group: SiteGroup,
  matches: SetDomainMatch[],
  bySet: ReadonlyMap<string, string>,
  sets: B4Set[],
): B4Set | undefined {
  const row = siteVerdict(group, matches);
  const same = (host: string) => {
    const v = verdict(host, matches);
    return v.kind === row.kind && v.setId === row.setId;
  };
  return group.hosts
    .filter(same)
    .map((host) => openSetNamed(sets, bySet.get(host) ?? ""))
    .find((set) => set && (row.kind !== "handled" || (set.name !== row.set && ipPriority(set))));
}

export const addressFirst = (sets: B4Set[], engineDown: boolean): boolean =>
  !engineDown && sets.some((s) => ipPriority(s) && !scoped(s));

export function readsFeed(verdicts: readonly (Verdict | null | undefined)[], sets: B4Set[], engineDown: boolean): boolean {
  if (engineDown) return false;
  const kinds = verdicts.map((v) => v?.kind);
  return kinds.some((kind) => !!kind && kind !== "handled") || (kinds.includes("handled") && addressFirst(sets, engineDown));
}

const lineFinal = (watch: boolean, settled: boolean): boolean => !watch || settled;

export const offersTurnOn = (line: LineKind | undefined, failing: boolean, watch: boolean, settled: boolean): boolean =>
  failing && line === "disabled" && lineFinal(watch, settled);

export const offersRerun = (
  v: Verdict | null,
  line: LineKind | undefined,
  failing: boolean,
  watch: boolean,
  settled: boolean,
): boolean => failing && v?.kind === "handled" && line !== "address" && lineFinal(watch, settled);

export function claimFor(group: SiteGroup, matches: SetDomainMatch[], setId: string): string[] {
  const deeper = group.hosts.flatMap((host) => {
    const m = handlerOf(host, matches);
    const named = m?.via === "manual" && m.relation !== "regexp" && m.entry.endsWith(`.${group.site}`);
    return named && m.set_id !== setId ? [m.entry] : [];
  });
  return [...new Set([group.site, ...deeper])];
}

export function keptBy(group: SiteGroup, matches: SetDomainMatch[], setId: string): string[] {
  const others = group.hosts.flatMap((host) => {
    const m = handlerOf(host, matches);
    return m && m.set_id !== setId ? [m.set_name] : [];
  });
  return [...new Set(others)];
}

export const moves = (groups: SiteGroup[], matches: SetDomainMatch[], setId: string): boolean =>
  groups.some((g) => keptBy(g, matches, setId).length > 0);
