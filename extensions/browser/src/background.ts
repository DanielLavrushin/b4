import { colors } from "@design/tokens";
import { runKey } from "./discovery";
import { errorClass, failingSites, newTab, record, TabState } from "./hosts";

const KEY = "tab:";
const FLUSH_MS = 250;
const tabs = new Map<number, TabState>();
const dirty = new Set<number>();
let restored: Promise<void> | undefined;
let flushTimer: ReturnType<typeof setTimeout> | undefined;

function ready(): Promise<void> {
  restored ??= chrome.storage.session.get<Record<string, TabState>>(null).then((all) => {
    for (const [key, tab] of Object.entries(all)) {
      const id = Number(key.slice(KEY.length));
      if (key.startsWith(KEY) && !tabs.has(id)) tabs.set(id, tab);
    }
  });
  return restored;
}

function flush() {
  flushTimer = undefined;
  const put: Record<string, TabState> = {};
  for (const id of dirty) {
    const tab = tabs.get(id);
    if (tab) put[KEY + id] = tab;
  }
  dirty.clear();
  void chrome.storage.session.set(put);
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

function onRequestEnd(details: { tabId: number; url: string; type: string }, error?: string) {
  if (details.tabId < 0) return;
  void ready().then(() => {
    let tab = tabs.get(details.tabId);
    if (details.type === "main_frame" && error !== undefined && errorClass(error))
      tab = restart(details.tabId, details.url);
    tab ??= restart(details.tabId, "");
    const cls = record(tab, details.url, error, Date.now());
    if (cls) changed(details.tabId, cls !== "ok");
  });
}

chrome.webRequest.onBeforeRequest.addListener(
  (details) => {
    if (details.tabId < 0) return undefined;
    void ready().then(() => {
      if (tabs.get(details.tabId)?.page === details.url) return;
      restart(details.tabId, details.url);
      changed(details.tabId, true);
    });
    return undefined;
  },
  { urls: ["<all_urls>"], types: ["main_frame"] },
);

chrome.webRequest.onResponseStarted.addListener(
  (details) => {
    if (details.tabId < 0) return;
    void ready().then(() => {
      restart(details.tabId, details.url);
      changed(details.tabId, true);
    });
  },
  { urls: ["<all_urls>"], types: ["main_frame"] },
);

chrome.webRequest.onCompleted.addListener((details) => onRequestEnd(details), { urls: ["<all_urls>"] });
chrome.webRequest.onErrorOccurred.addListener((details) => onRequestEnd(details, details.error), {
  urls: ["<all_urls>"],
});

chrome.tabs.onUpdated.addListener((tabId, info) => {
  if (info.status === "complete") void ready().then(() => showBadge(tabId));
});

chrome.tabs.onRemoved.addListener((tabId) => {
  void ready().then(() => {
    tabs.delete(tabId);
    dirty.delete(tabId);
    void chrome.storage.session.remove([KEY + tabId, runKey(tabId)]);
  });
});

chrome.runtime.onInstalled.addListener(() => {
  void chrome.action.setBadgeBackgroundColor({ color: colors.primary });
});
