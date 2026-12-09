import { access, Access, address, B4Set, call } from "@/api";
import { chunks, failingSites, hostOf, SetDomainMatch, SiteGroup, TabState } from "@/hosts";
import { describeError } from "@/i18n";

export interface PopupData {
  address: string;
  access?: Access;
  tab?: TabState;
  asOf: number;
  sites: SiteGroup[];
  matches: SetDomainMatch[] | null;
  queried: ReadonlySet<string>;
  sets: B4Set[];
  error: string;
}

export const tabKey = (tabId: number) => `tab:${tabId}`;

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

export async function loadPopup(tabId: number): Promise<PopupData> {
  const tab = await readTab(tabId);
  const asOf = Date.now();
  const b4 = await address();
  const data: PopupData = {
    address: b4,
    tab,
    asOf,
    sites: failingSites(tab, asOf, hostOf(b4)),
    matches: null,
    queried: new Set(),
    sets: [],
    error: "",
  };
  if (!data.address) return data;
  try {
    data.access = await access();
    if (data.access === "login") return data;
    const hosts = data.sites.flatMap((s) => s.hosts);
    data.matches = await lookup(hosts);
    data.queried = new Set(hosts);
    data.sets = (await call<B4Set[]>("/api/sets")).filter((s) => s.enabled);
  } catch (e) {
    data.error = describeError(e);
  }
  return data;
}

export async function withTab(data: PopupData, tab: TabState | undefined): Promise<PopupData> {
  const asOf = Date.now();
  const next = { ...data, tab, asOf, sites: failingSites(tab, asOf, hostOf(data.address)) };
  const fresh = next.sites.flatMap((s) => s.hosts).filter((h) => !data.queried.has(h));
  if (!data.matches || !fresh.length) return next;
  try {
    next.matches = [...data.matches, ...(await lookup(fresh))];
    next.queried = new Set([...data.queried, ...fresh]);
  } catch (e) {
    next.error = describeError(e);
  }
  return next;
}
