import { colors } from "@design/tokens";
import { runKey } from "./discovery";
import { failingSites, failureClass, newTab, record, TabState } from "./hosts";

const KEY = "tab:";
const PRE = "pre:";
const FLUSH_MS = 250;
const tabs = new Map<number, TabState>();
const prerenders = new Map<number, Map<number, TabState>>();
const dirty = new Set<number>();
const staged = new Set<number>();
let restored: Promise<void> | undefined;
let flushTimer: ReturnType<typeof setTimeout> | undefined;

function ready(): Promise<void> {
  restored ??= chrome.storage.session.get<Record<string, unknown>>(null).then((all) => {
    for (const [key, value] of Object.entries(all)) {
      const id = Number(key.slice(KEY.length));
      if (key.startsWith(KEY) && !tabs.has(id)) tabs.set(id, value as TabState);
      if (key.startsWith(PRE) && !prerenders.has(id)) {
        const frames = Object.entries(value as Record<string, TabState>).map(([frame, tab]) => [Number(frame), tab] as const);
        prerenders.set(id, new Map(frames));
      }
    }
  });
  return restored;
}

function flush() {
  flushTimer = undefined;
  const put: Record<string, unknown> = {};
  const gone: string[] = [];
  for (const id of dirty) {
    const tab = tabs.get(id);
    if (tab) put[KEY + id] = tab;
  }
  for (const id of staged) {
    const frames = prerenders.get(id);
    if (frames) put[PRE + id] = Object.fromEntries(frames);
    else gone.push(PRE + id);
  }
  dirty.clear();
  staged.clear();
  void chrome.storage.session.set(put);
  if (gone.length) void chrome.storage.session.remove(gone);
}

function stage(tabId: number) {
  staged.add(tabId);
  flushTimer ??= setTimeout(flush, FLUSH_MS);
}

function showBadge(tabId: number) {
  const n = failingSites(tabs.get(tabId)).length;
  void chrome.action.setBadgeText({ tabId, text: n ? String(n) : "" });
}

function changed(tabId: number, badge: boolean) {
  dirty.add(tabId);
  flushTimer ??= setTimeout(flush, FLUSH_MS);
  if (badge) showBadge(tabId);
}

function restart(tabId: number, url: string): TabState {
  const tab = newTab(url, Date.now());
  tabs.set(tabId, tab);
  return tab;
}

interface RequestDetails {
  tabId: number;
  frameId: number;
  url: string;
  type: string;
  documentLifecycle?: string;
  ip?: string;
}

function prerender(details: RequestDetails, fresh: boolean): TabState {
  let frames = prerenders.get(details.tabId);
  if (!frames) prerenders.set(details.tabId, (frames = new Map()));
  let tab = frames.get(details.frameId);
  if (!tab || fresh) frames.set(details.frameId, (tab = newTab(fresh ? details.url : "", Date.now())));
  stage(details.tabId);
  return tab;
}

function onRequestEnd(details: RequestDetails, error?: string) {
  if (details.tabId < 0) return;
  const mainFrame = details.type === "main_frame";
  void ready().then(() => {
    if (details.documentLifecycle === "prerender") {
      record(prerender(details, false), details.url, error, Date.now(), mainFrame, details.ip);
      return;
    }
    let tab = tabs.get(details.tabId);
    if (mainFrame && error !== undefined && failureClass(error, true)) tab = restart(details.tabId, details.url);
    tab ??= restart(details.tabId, "");
    const cls = record(tab, details.url, error, Date.now(), mainFrame, details.ip);
    if (cls) changed(details.tabId, cls !== "ok");
  });
}

function onMainFrame(details: RequestDetails, keepSamePage: boolean) {
  if (details.tabId < 0) return;
  void ready().then(() => {
    if (details.documentLifecycle === "prerender") {
      prerender(details, true);
      return;
    }
    if (keepSamePage && tabs.get(details.tabId)?.page === details.url) return;
    if (prerenders.delete(details.tabId)) stage(details.tabId);
    restart(details.tabId, details.url);
    changed(details.tabId, true);
  });
}

function activated(tabId: number, url: string) {
  const next = [...(prerenders.get(tabId)?.values() ?? [])].find((tab) => tab.page === url);
  if (!next) return;
  prerenders.delete(tabId);
  stage(tabId);
  tabs.set(tabId, next);
  changed(tabId, true);
}

chrome.webRequest.onBeforeRequest.addListener(
  (details) => {
    onMainFrame(details, true);
    return undefined;
  },
  { urls: ["<all_urls>"], types: ["main_frame"] },
);

chrome.webRequest.onResponseStarted.addListener((details) => onMainFrame(details, false), {
  urls: ["<all_urls>"],
  types: ["main_frame"],
});

chrome.webRequest.onCompleted.addListener((details) => onRequestEnd(details), { urls: ["<all_urls>"] });
chrome.webRequest.onErrorOccurred.addListener((details) => onRequestEnd(details, details.error), {
  urls: ["<all_urls>"],
});

chrome.tabs.onUpdated.addListener((tabId, info) => {
  if (info.url) {
    const url = info.url;
    void ready().then(() => activated(tabId, url));
  }
  if (info.status === "complete") void ready().then(() => showBadge(tabId));
});

chrome.tabs.onRemoved.addListener((tabId) => {
  void ready().then(() => {
    tabs.delete(tabId);
    prerenders.delete(tabId);
    dirty.delete(tabId);
    staged.delete(tabId);
    void chrome.storage.session.remove([KEY + tabId, PRE + tabId, runKey(tabId)]);
  });
});

chrome.runtime.onInstalled.addListener(() => {
  void chrome.action.setBadgeBackgroundColor({ color: colors.primary });
});
