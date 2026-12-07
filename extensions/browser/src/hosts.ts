import { getDomain } from "tldts";

export type ErrorClass = "dns" | "reset" | "timeout" | "refused" | "protocol" | "tls" | "cert" | "page";

export interface HostStats {
  ok: number;
  fail: number;
  error: ErrorClass | "";
  last: number;
  ips?: string[];
}

export interface TabState {
  page: string;
  started?: number;
  hosts: Record<string, HostStats>;
}

export interface SiteGroup {
  site: string;
  hosts: string[];
  fail: number;
  ok: number;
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
  addable: boolean;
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

export function newTab(page: string, started = 0): TabState {
  return { page, started, hosts: {} };
}

export function record(
  tab: TabState,
  url: string,
  error: string | undefined,
  now: number,
  mainFrame = false,
  ip = "",
): ErrorClass | "ok" | null {
  const host = hostOf(url);
  if (!host) return null;
  const cls = error === undefined ? "ok" : failureClass(error, mainFrame);
  if (!cls) return null;
  const h = (tab.hosts[host] ??= { ok: 0, fail: 0, error: "", last: 0 });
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

export function sites(tab: TabState | undefined): SiteGroup[] {
  const groups = new Map<string, SiteGroup>();
  for (const [host, h] of Object.entries(tab?.hosts ?? {})) {
    const site = siteOf(host);
    let g = groups.get(site);
    if (!g) groups.set(site, (g = { site, hosts: [], fail: 0, ok: 0, errors: [] }));
    g.fail += h.fail;
    g.ok += h.ok;
    if (h.fail > 0) g.hosts.push(host);
    if (h.error && !g.errors.includes(h.error)) g.errors.push(h.error);
  }
  return [...groups.values()];
}

export function failingSites(tab: TabState | undefined): SiteGroup[] {
  return sites(tab)
    .filter((g) => g.fail > 0)
    .map((g) => ({ ...g, hosts: g.hosts.sort() }))
    .sort((a, b) => b.fail - a.fail || a.site.localeCompare(b.site));
}

export function chunks<T>(list: T[], size = CHECK_DOMAIN_LIMIT): T[][] {
  const out: T[][] = [];
  for (let i = 0; i < list.length; i += size) out.push(list.slice(i, i + size));
  return out;
}

export function verdict(host: string, matches: SetDomainMatch[]): Verdict {
  const mine = matches.filter((m) => m.domain === host && m.relation !== "covers");
  const handler = mine.find((m) => m.handles);
  if (handler) return { kind: "handled", set: handler.set_name, addable: false };
  const listed = mine.find((m) => !isCatchAll(m.entry));
  const addable = !isIP(host);
  if (!listed) return { kind: "none", set: "", addable };
  return { kind: listed.enabled ? "listed" : "disabled", set: listed.set_name, addable };
}

export function siteVerdict(group: SiteGroup, matches: SetDomainMatch[]): Verdict {
  const verdicts = group.hosts.map((h) => verdict(h, matches));
  const open = verdicts.find((v) => v.kind !== "handled");
  return { ...(open ?? verdicts[0]), addable: !!open && !isIP(group.site) };
}
