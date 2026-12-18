import { access, Access, B4Set, blocks, call, derive, findB4, Profile, PROFILE_KEYS, Stored, SystemInfo } from "@/api";
import {
  blockedBy,
  chunks,
  failingSites,
  hostOf,
  lookupHosts,
  mergeBlocked,
  pageSite,
  SetDomainMatch,
  SiteGroup,
  TabState,
} from "@/hosts";
import { describeError } from "@/i18n";

export interface PopupData {
  address: string;
  profile: string;
  profiles: Profile[];
  found: string;
  url: string;
  limited: boolean;
  access?: Access;
  tab?: TabState;
  asOf: number;
  sites: SiteGroup[];
  page?: SiteGroup;
  hidden: string[];
  hiddenHere: string[];
  blocked: Record<string, string>;
  blockedHere: string[];
  lastSet: string;
  matches: SetDomainMatch[] | null;
  queried: ReadonlySet<string>;
  sets: B4Set[];
  off: B4Set[];
  system?: SystemInfo;
  error: string;
}

export const ANSWER_MS = 5000;

export const tabKey = (tabId: number) => `tab:${tabId}`;
export const windowKey = (tabId: number) => `window:${tabId}`;
export const inWindow = new URLSearchParams(location.search).has("window");
export const canKeepOpen = !inWindow && "windows" in chrome;

export const rowsOf = (data: PopupData | null): SiteGroup[] =>
  data ? [...data.sites, ...(data.page ? [data.page] : [])] : [];

export async function currentTabId(): Promise<number | undefined> {
  const forced = Number(new URLSearchParams(location.search).get("tabId"));
  if (forced) return forced;
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  return tab?.id;
}

export async function readTab(tabId: number): Promise<TabState | undefined> {
  const key = tabKey(tabId);
  return (await chrome.storage.session.get<Record<string, TabState>>(key))[key];
}

export async function lookup(hosts: string[]): Promise<SetDomainMatch[]> {
  const answers = await Promise.all(
    chunks(hosts).map((list) =>
      call<SetDomainMatch[]>(`/api/sets/check-domain?domain=${encodeURIComponent(list.join(","))}`),
    ),
  );
  return answers.flat();
}

function arrange(data: PopupData, tab: TabState | undefined): PopupData {
  const asOf = Date.now();
  const b4Host = hostOf(data.address);
  const quiet = { hidden: data.hidden, blocked: data.blocked };
  const shown = failingSites(tab, asOf, b4Host, { hidden: data.hidden });
  const sites = failingSites(tab, asOf, b4Host, quiet);
  return {
    ...data,
    tab,
    asOf,
    sites,
    page: data.matches ? pageSite(tab?.page || data.url, sites, b4Host, quiet) : undefined,
    hiddenHere: failingSites(tab, asOf, b4Host)
      .map((g) => g.site)
      .filter((site) => data.hidden.includes(site)),
    blockedHere: shown.flatMap((g) => g.hosts).filter((host) => Object.hasOwn(data.blocked, host)),
  };
}

const wanted = (data: PopupData): string[] =>
  lookupHosts(data.tab, data.tab?.page || data.url, data.asOf, hostOf(data.address), data.hidden);

function learn(data: PopupData): PopupData {
  const blockers = new Set(data.sets.filter(blocks).map((s) => s.id));
  const found = blockedBy(data.queried, data.matches ?? [], blockers);
  const blocked = mergeBlocked(data.blocked, data.queried, found, blockers);
  if (JSON.stringify(blocked) !== JSON.stringify(data.blocked)) void chrome.storage.local.set({ blocked });
  return arrange({ ...data, blocked }, data.tab);
}

async function local(tabId: number): Promise<[PopupData, string]> {
  const [tab, kept, shown, granted] = await Promise.all([
    readTab(tabId),
    chrome.storage.local.get<Stored & Pick<Partial<PopupData>, "hidden" | "blocked" | "lastSet">>([
      ...PROFILE_KEYS,
      "hidden",
      "blocked",
      "lastSet",
    ]),
    chrome.tabs.get(tabId).then(
      (t) => ({ url: t.url ?? "", title: t.title ?? "" }),
      () => ({ url: "", title: "" }),
    ),
    chrome.permissions.contains({ origins: ["<all_urls>"] }),
  ]);
  const { b4, profile, profiles } = derive(kept);
  const data = arrange(
    {
      address: b4,
      profile,
      profiles,
      found: "",
      url: shown.url,
      limited: !granted,
      asOf: 0,
      sites: [],
      hidden: kept.hidden ?? [],
      hiddenHere: [],
      blocked: kept.blocked ?? {},
      blockedHere: [],
      lastSet: kept.lastSet ?? "",
      matches: null,
      queried: new Set(),
      sets: [],
      off: [],
      error: "",
    },
    tab,
  );
  return [data, shown.title];
}

export const loadLocal = async (tabId: number): Promise<PopupData> => (await local(tabId))[0];

export async function loadPopup(tabId: number): Promise<PopupData> {
  const [data, title] = await local(tabId);
  if (!data.address) return { ...data, found: await findB4(data.url, title) };
  try {
    data.access = await access(ANSWER_MS);
    if (data.access === "login") return data;
    const hosts = wanted(data);
    data.matches = await lookup(hosts);
    data.queried = new Set(hosts);
    const [all, system] = await Promise.all([
      call<B4Set[]>("/api/sets"),
      call<SystemInfo | null>("/api/system/info").catch(() => null),
    ]);
    data.system = system ?? undefined;
    data.sets = all.filter((s) => s.enabled);
    data.off = all.filter((s) => !s.enabled);
    return learn(data);
  } catch (e) {
    data.error = describeError(e);
  }
  return data;
}

export async function withTab(data: PopupData, tab: TabState | undefined): Promise<PopupData> {
  const next = arrange(data, tab);
  const fresh = wanted(next).filter((h) => !data.queried.has(h));
  if (!data.matches || !fresh.length) return next;
  try {
    next.matches = [...data.matches, ...(await lookup(fresh))];
    next.queried = new Set([...data.queried, ...fresh]);
    return learn(next);
  } catch (e) {
    next.error = describeError(e);
  }
  return next;
}
