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
  targets?: {
    source_ips?: string[];
    source_devices?: string[];
    source_devices_exclude?: boolean;
    ip_priority?: boolean;
    tls?: string;
  };
  revision?: string;
}

export const ipPriority = (set: B4Set): boolean => !!set.targets?.ip_priority && !set.targets.tls;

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

export const hubOffers = (sets?: HubSet[] | null): HubSet[] =>
  (sets ?? []).filter((s) => !s.applied && !s.set?.routing?.enabled);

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

export const hubGroupOffers = (groups?: HubGroup[] | null): HubGroup[] =>
  (groups ?? []).filter(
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

export interface HubOffer {
  id: string;
  title: string;
  more: number;
  group: boolean;
}

export async function hubSearch(
  ask: (limit: number) => Promise<HubFound | null>,
  limit: number,
): Promise<HubOffer[] | null> {
  let found = await ask(limit);
  const total = found?.total ?? 0;
  if (Array.isArray(found?.sets) && hubOffers(found.sets).length < found.sets.length && total > found.sets.length) {
    found = (await ask(total).catch(() => null)) ?? found;
  }
  if (!Array.isArray(found?.sets)) return null;
  const more = Math.max((found.total ?? found.sets.length) + (found.groups?.length ?? 0) - 1, 0);
  const offer =
    (group: boolean) =>
    (pick: { id: string; title: string }): HubOffer => ({ id: pick.id, title: pick.title, more, group });
  return [...hubGroupOffers(found.groups).map(offer(true)), ...hubOffers(found.sets).map(offer(false))];
}

export const openOffers = (offers: readonly HubOffer[] | undefined, spent: ReadonlySet<string>): HubOffer[] =>
  (offers ?? []).filter((o) => !spent.has(o.id));

export interface Profile {
  id: string;
  name: string;
  b4: string;
  token?: string;
}

export interface Stored {
  b4?: string;
  token?: string;
  profile?: string;
  profiles?: Profile[];
}

export interface Active {
  b4: string;
  token: string;
  profile: string;
}

export interface Profiles extends Active {
  profiles: Profile[];
}

export const FIRST = "first";
export const PROFILE_KEYS: (keyof Stored)[] = ["b4", "token", "profile", "profiles"];
const RESET = { blocked: {}, lastSet: "" };

export function derive(s: Stored): Profiles {
  const b4 = s.b4 ?? "";
  const token = s.token ?? "";
  const profile = s.profile ?? FIRST;
  const list = s.profiles ?? (b4 ? [{ id: FIRST, name: "", b4 }] : []);
  return { b4, token, profile, profiles: list.map((p) => (p.id === profile ? { ...p, b4, token } : p)) };
}

const stored = (): Promise<Stored> => chrome.storage.local.get<Stored>(PROFILE_KEYS);

export const profileLabel = (p: Profile): string => p.name || new URL(p.b4).host;

export function labelClash(profiles: readonly Profile[], id: string, name: string, b4: string): string {
  try {
    const label = profileLabel({ id, name, b4: normalizeAddress(b4) });
    return profiles.some((p) => p.id !== id && profileLabel(p) === label) ? label : "";
  } catch {
    return "";
  }
}

export const switched = (changes: Readonly<Record<string, chrome.storage.StorageChange>>): boolean =>
  (!!changes.b4?.oldValue && changes.b4.oldValue !== changes.b4.newValue) ||
  (!!changes.profile && (changes.profile.oldValue ?? FIRST) !== (changes.profile.newValue ?? FIRST));

const activate = (profiles: Profile[], p: Profile) => ({
  profiles,
  profile: p.id,
  b4: p.b4,
  token: p.token ?? "",
  ...RESET,
});

export async function address(): Promise<string> {
  const { b4 = "" } = await chrome.storage.local.get<{ b4?: string }>("b4");
  return b4;
}

export async function saveAddress(b4: string): Promise<void> {
  const s = await stored();
  if (b4 === (s.b4 ?? "")) return;
  const now = derive(s);
  const profiles = now.profiles.map((p) => (p.id === now.profile ? { ...p, b4, token: "" } : p));
  await chrome.storage.local.set({ b4, token: "", ...RESET, ...(s.profiles && { profiles }) });
}

export async function switchProfile(id: string): Promise<void> {
  const now = derive(await stored());
  const next = now.profiles.find((p) => p.id === id);
  if (next && id !== now.profile) await chrome.storage.local.set(activate(now.profiles, next));
}

export async function addProfile(name: string, b4: string): Promise<void> {
  const now = derive(await stored());
  const added = { id: crypto.randomUUID(), name, b4 };
  await chrome.storage.local.set(activate([...now.profiles, added], added));
}

export async function renameProfile(id: string, name: string): Promise<void> {
  const now = derive(await stored());
  const profiles = now.profiles.map((p) => (p.id === id ? { ...p, name } : p));
  await chrome.storage.local.set({ profiles });
}

export async function removeProfile(id: string): Promise<void> {
  const now = derive(await stored());
  const rest = now.profiles.filter((p) => p.id !== id);
  if (!rest.length) return;
  await chrome.storage.local.set(id === now.profile ? activate(rest, rest[0]) : { profiles: rest });
}

async function rejected(sent: Active): Promise<void> {
  const shared = derive(await stored()).profiles.some((p) => p.id !== sent.profile && p.b4 === sent.b4);
  if (!shared) await dropToken(sent.token);
}

async function dropToken(token: string): Promise<void> {
  const s = await stored();
  const held = !!s.profiles?.some((p) => p.token === token);
  if (s.token !== token && !held) return;
  await chrome.storage.local.set({
    ...(s.token === token && { token: "" }),
    ...(held && { profiles: s.profiles?.map((p) => (p.token === token ? { ...p, token: "" } : p)) }),
  });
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

export async function current(): Promise<Active> {
  const s = await chrome.storage.local.get<Stored>(["b4", "token", "profile"]);
  return { b4: s.b4 ?? "", token: s.token ?? "", profile: s.profile ?? FIRST };
}

type Init = { method?: string; body?: unknown; timeout?: number };

async function request<T>(path: string, init: Init, as?: Active): Promise<{ data: T; sent: Active }> {
  const sent = as ?? (await current());
  const { b4, token } = sent;
  if (!b4) throw new B4Error(0, "no-address");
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
  if (res.status === 401 && token) await rejected(sent);
  if (!res.ok) {
    const err = (data ?? {}) as { error?: string; code?: string; set_name?: string };
    throw new B4Error(res.status, err.error || text.trim() || res.statusText, err.code, err.set_name);
  }
  return { data: data as T, sent };
}

export async function call<T>(path: string, init: Init = {}): Promise<T> {
  return (await request<T>(path, init)).data;
}

export const setRevision = (id: string): Promise<string | undefined> =>
  call<B4Set>(`/api/sets/${encodeURIComponent(id)}`).then(
    (set) => set.revision,
    () => undefined,
  );

export async function access(timeout?: number): Promise<Access> {
  const { data: auth, sent } = await request<{ auth_required: boolean; authenticated?: boolean }>("/api/auth/check", {
    timeout,
  });
  if (!auth.auth_required) return "open";
  if (auth.authenticated) return "token";
  if (sent.token) await rejected(sent);
  return "login";
}

export async function login(username: string, password: string): Promise<void> {
  const { data, sent } = await request<{ token: string }>("/api/auth/login", {
    method: "POST",
    body: { username, password, remember: true },
  });
  const { token } = data;
  const s = await stored();
  const now = derive(s);
  const sentTo = (id: string, b4: string) => id === sent.profile && b4 === sent.b4;
  const profiles = now.profiles.map((p) => (sentTo(p.id, p.b4) ? { ...p, token } : p));
  await chrome.storage.local.set({ ...(sentTo(now.profile, now.b4) && { token }), ...(s.profiles && { profiles }) });
}

export async function logout(): Promise<void> {
  const sent = await current();
  await request("/api/auth/logout", { method: "POST" }, sent).catch(() => undefined);
  if (sent.token) await dropToken(sent.token);
}
