export type Access = "open" | "token" | "login";

export class B4Error extends Error {
  status: number;
  code: string;
  member: string;

  constructor(status: number, message: string, code = "", member = "") {
    super(message);
    this.status = status;
    this.code = code;
    this.member = member;
  }
}

function parse(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return null;
  }
}

export interface B4Set {
  id: string;
  name: string;
  enabled: boolean;
  routing?: { enabled?: boolean; mode?: string };
  discovery?: { urls?: string[] };
  targets?: { source_ips?: string[]; source_devices?: string[]; source_devices_exclude?: boolean };
  revision?: string;
}

export const blocks = (set: B4Set): boolean => !!set.routing?.enabled && set.routing.mode === "block";

export const routes = (set: B4Set): boolean => !!set.routing?.enabled && !blocks(set);

export const scoped = (set: B4Set): boolean =>
  !!set.targets?.source_ips?.some((ip) => ip.trim()) ||
  (!!set.targets?.source_devices?.length && !set.targets.source_devices_exclude);

export function openSetNamed(sets: B4Set[], name: string): B4Set | undefined {
  const same = sets.filter((s) => s.name === name);
  return same.length === 1 && !scoped(same[0]) ? same[0] : undefined;
}

export interface SystemInfo {
  ipv6_bypasses_sets?: boolean;
  engine_failure?: { mode?: string };
}

export const ENGINE_SETTINGS = "/settings/general/engine";
export const HUB_SETTINGS = "/settings/api";

export const engineName = (system?: SystemInfo): string =>
  system?.engine_failure ? (system.engine_failure.mode === "tun" ? "TUN" : "NFQUEUE") : "";

export const switchable = (off: B4Set[], id?: string): B4Set | undefined => off.find((s) => s.id === id && !blocks(s));

export interface Moved {
  domain: string;
  set_name: string;
  set_id?: string;
}

export interface HubSet {
  id: string;
  title: string;
  set?: { routing?: { enabled?: boolean } };
  applied?: object | null;
}

export interface HubApplied {
  id: string;
  name: string;
  moved?: Moved[] | null;
  covered?: { set_name: string }[] | null;
  warnings?: { code: string }[] | null;
}

export const hubOffer = (sets?: HubSet[] | null): HubSet | undefined =>
  (sets ?? []).find((s) => !s.applied && !s.set?.routing?.enabled);

export interface HubGroup {
  id: string;
  title: string;
  members?: { set: HubSet; replaces?: object | null }[] | null;
  applied?: { state?: string } | null;
}

export interface HubGroupApplied {
  group: string;
  sets?:
    | {
        id: string;
        name: string;
        created?: boolean;
        moved?: Moved[] | null;
        covered?: { set_name: string }[] | null;
        warnings?: { code: string }[] | null;
      }[]
    | null;
}

export const hubGroupOffer = (groups?: HubGroup[] | null): HubGroup | undefined =>
  (groups ?? []).find(
    (g) =>
      (g.applied?.state ?? "none") === "none" &&
      !!g.members?.length &&
      g.members.every((m) => !m.replaces && !m.set.applied && !m.set.set?.routing?.enabled),
  );

export interface HubFound {
  sets?: HubSet[] | null;
  groups?: HubGroup[] | null;
  total?: number;
}

export async function hubSearch(
  ask: (limit: number) => Promise<HubFound | null>,
  limit: number,
): Promise<{ offer?: HubSet; group?: HubGroup; more: number } | null> {
  let found = await ask(limit);
  const total = found?.total ?? 0;
  if (Array.isArray(found?.sets) && !hubOffer(found.sets) && total > found.sets.length) {
    found = await ask(total);
  }
  if (!Array.isArray(found?.sets)) return null;
  const listed = (found.total ?? found.sets.length) + (found.groups?.length ?? 0);
  return { offer: hubOffer(found.sets), group: hubGroupOffer(found.groups), more: Math.max(listed - 1, 0) };
}

export interface HubOffer {
  id: string;
  title: string;
  more: number;
  group: boolean;
  alt?: HubOffer;
}

export const offerOf = (found: { offer?: HubSet; group?: HubGroup; more: number }): HubOffer | undefined => {
  const set = found.offer && { id: found.offer.id, title: found.offer.title, more: found.more, group: false };
  return found.group ? { id: found.group.id, title: found.group.title, more: found.more, group: true, alt: set } : set;
};

export const openOffer = (offer: HubOffer | undefined, spent: ReadonlySet<string>): HubOffer | undefined =>
  [offer, offer?.alt].find((o) => o && !spent.has(o.id));

export async function address(): Promise<string> {
  const { b4 = "" } = await chrome.storage.local.get<{ b4?: string }>("b4");
  return b4;
}

export async function saveAddress(b4: string): Promise<void> {
  if (b4 === (await address())) return;
  await chrome.storage.local.set({ b4 });
  await chrome.storage.local.remove(["token", "blocked", "lastSet"]);
}

export async function unhide(site: string): Promise<void> {
  const { hidden = [] } = await chrome.storage.local.get<{ hidden?: string[] }>("hidden");
  await chrome.storage.local.set({ hidden: hidden.filter((s) => s !== site) });
}

export function normalizeAddress(raw: string): string {
  const text = raw.trim();
  const u = new URL(/^[a-z]+:\/\//i.test(text) ? text : `http://${text}`);
  if (u.protocol !== "http:" && u.protocol !== "https:") throw new TypeError(u.protocol);
  return u.origin;
}

const B4_TITLE = /(^| - )B4$/;
const PROBE_MS = 3000;

export const isB4 = (version: unknown, auth: unknown): boolean =>
  typeof (version as { version?: unknown } | null)?.version === "string" &&
  typeof (auth as { auth_required?: unknown } | null)?.auth_required === "boolean";

export async function findB4(url: string, title: string): Promise<string> {
  if (!B4_TITLE.test(title)) return "";
  try {
    const origin = normalizeAddress(url);
    const get = async (path: string): Promise<unknown> =>
      (await fetch(origin + path, { signal: AbortSignal.timeout(PROBE_MS) })).json();
    const [version, auth] = await Promise.all([get("/api/version"), get("/api/auth/check")]);
    return isB4(version, auth) ? origin : "";
  } catch {
    return "";
  }
}

export async function call<T>(
  path: string,
  init: { method?: string; body?: unknown; timeout?: number } = {},
): Promise<T> {
  const b4 = await address();
  if (!b4) throw new B4Error(0, "no-address");
  const { token = "" } = await chrome.storage.local.get<{ token?: string }>("token");
  const headers: Record<string, string> = {};
  if (token) headers.Authorization = `Bearer ${token}`;
  if (init.body !== undefined) headers["Content-Type"] = "application/json";
  let res: Response;
  try {
    res = await fetch(b4 + path, {
      method: init.method ?? "GET",
      headers,
      body: init.body === undefined ? undefined : JSON.stringify(init.body),
      signal: init.timeout ? AbortSignal.timeout(init.timeout) : undefined,
    });
  } catch {
    throw new B4Error(0, "unreachable");
  }
  const text = await res.text().catch(() => "");
  const data = parse(text);
  if (res.status === 401 && token) await chrome.storage.local.remove("token");
  if (!res.ok) {
    const err = (data ?? {}) as { error?: string; code?: string; set_name?: string };
    throw new B4Error(res.status, err.error || text.trim() || res.statusText, err.code, err.set_name);
  }
  return data as T;
}

export const setRevision = (id: string): Promise<string | undefined> =>
  call<B4Set>(`/api/sets/${encodeURIComponent(id)}`).then(
    (set) => set.revision,
    () => undefined,
  );

export async function access(timeout?: number): Promise<Access> {
  const auth = await call<{ auth_required: boolean; authenticated?: boolean }>("/api/auth/check", { timeout });
  if (!auth.auth_required) return "open";
  if (auth.authenticated) return "token";
  await chrome.storage.local.remove("token");
  return "login";
}

export async function login(username: string, password: string): Promise<void> {
  const { token } = await call<{ token: string }>("/api/auth/login", {
    method: "POST",
    body: { username, password },
  });
  await chrome.storage.local.set({ token });
}

export async function logout(): Promise<void> {
  await call("/api/auth/logout", { method: "POST" }).catch(() => undefined);
  await chrome.storage.local.remove("token");
}
