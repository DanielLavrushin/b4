import { access, Access, address, B4Set, blocks, call } from "@/api";
import {
  blockedBy,
  chunks,
  failingSites,
  hostOf,
  mergeBlocked,
  pageSite,
  SetDomainMatch,
  SiteGroup,
  TabState,
} from "@/hosts";
import { describeError } from "@/i18n";

export interface PopupData {
  address: string;
  url: string;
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
  error: string;
}

export const tabKey = (tabId: number) => `tab:${tabId}`;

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

async function lookup(hosts: string[]): Promise<SetDomainMatch[]> {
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

function wanted(data: PopupData): string[] {
  const b4Host = hostOf(data.address);
  const quiet = { hidden: data.hidden };
  const failing = failingSites(data.tab, data.asOf, b4Host, quiet);
  const page = pageSite(data.tab?.page || data.url, failing, b4Host, quiet);
  return [...failing.flatMap((g) => g.hosts), ...(page?.hosts ?? [])];
}

function learn(data: PopupData): PopupData {
  const blockers = new Set(data.sets.filter(blocks).map((s) => s.id));
  const found = blockedBy(data.queried, data.matches ?? [], blockers);
  const blocked = mergeBlocked(data.blocked, data.queried, found, blockers);
  if (JSON.stringify(blocked) !== JSON.stringify(data.blocked)) void chrome.storage.local.set({ blocked });
  return arrange({ ...data, blocked }, data.tab);
}

export async function loadPopup(tabId: number): Promise<PopupData> {
  const [tab, b4, kept, url] = await Promise.all([
    readTab(tabId),
    address(),
    chrome.storage.local.get<Pick<Partial<PopupData>, "hidden" | "blocked" | "lastSet">>(["hidden", "blocked", "lastSet"]),
    chrome.tabs.get(tabId).then(
      (t) => t.url ?? "",
      () => "",
    ),
  ]);
  const data = arrange(
    {
      address: b4,
      url,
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
  if (!data.address) return data;
  try {
    data.access = await access();
    if (data.access === "login") return data;
    const hosts = wanted(data);
    data.matches = await lookup(hosts);
    data.queried = new Set(hosts);
    const all = await call<B4Set[]>("/api/sets");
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
