import { colors } from "@design/tokens";
import { runKey } from "./discovery";
import { keptKey } from "./undo";
import {
  failingSites,
  failureClass,
  hostOf,
  newTab,
  nextDeadline,
  Quiet,
  record,
  settle,
  start,
  TabState,
  WATCHED_TYPES,
} from "./hosts";

const KEY = "tab:";
const PRE = "pre:";
const WINDOW = "window:";
const FLUSH_MS = 250;
const tabs = new Map<number, TabState>();
const prerenders = new Map<number, Map<number, TabState>>();
const dirty = new Set<number>();
const staged = new Set<number>();
const timers = new Map<number, ReturnType<typeof setTimeout>>();
let restored: Promise<void> | undefined;
let flushTimer: ReturnType<typeof setTimeout> | undefined;
let b4Host = "";
let quiet: Quiet = {};

async function readKept(): Promise<void> {
  const kept = await chrome.storage.local.get<{ b4?: string } & Quiet>(["b4", "hidden", "blocked"]);
  b4Host = hostOf(kept.b4 ?? "");
  quiet = { hidden: kept.hidden, blocked: kept.blocked };
}

function ready(): Promise<void> {
  restored ??= Promise.all([chrome.storage.session.get<Record<string, unknown>>(null), readKept()]).then(([all]) => {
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
    showBadge(id);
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

function showBadge(tabId: number, now = Date.now()) {
  const n = failingSites(tabs.get(tabId), now, b4Host, quiet).length;
  void chrome.action.setBadgeText({ tabId, text: n ? String(n) : "" });
}

function arm(tabId: number, now = Date.now()) {
  if (timers.has(tabId)) return;
  const at = nextDeadline(tabs.get(tabId), now);
  if (at === undefined) return;
  const fire = () => {
    timers.delete(tabId);
    const checked = Date.now();
    showBadge(tabId, checked);
    arm(tabId, checked);
  };
  timers.set(tabId, setTimeout(fire, at - Date.now()));
}

function changed(tabId: number) {
  dirty.add(tabId);
  flushTimer ??= setTimeout(flush, FLUSH_MS);
  arm(tabId);
}

function restart(tabId: number, url: string, status = 0): TabState {
  const tab = newTab(url, Date.now(), status);
  tabs.set(tabId, tab);
  return tab;
}

interface RequestDetails {
  requestId: string;
  tabId: number;
  frameId: number;
  url: string;
  type: string;
  documentLifecycle?: string;
  ip?: string;
  statusCode?: number;
  fromCache?: boolean;
}

const documentStatus = (details: RequestDetails): number => (details.fromCache ? 0 : (details.statusCode ?? 0));

function prerender(details: RequestDetails, fresh: boolean): TabState {
  let frames = prerenders.get(details.tabId);
  if (!frames) prerenders.set(details.tabId, (frames = new Map()));
  let tab = frames.get(details.frameId);
  if (!tab || fresh) {
    tab = newTab(fresh ? details.url : "", Date.now(), fresh ? documentStatus(details) : 0);
    frames.set(details.frameId, tab);
  }
  stage(details.tabId);
  return tab;
}

function onRequestEnd(details: RequestDetails, error?: string) {
  if (details.tabId < 0) return;
  const mainFrame = details.type === "main_frame";
  void ready().then(() => {
    if (details.documentLifecycle === "prerender") {
      const tab = prerender(details, false);
      settle(tab, details.url, details.requestId, false);
      record(tab, details.url, error, Date.now(), mainFrame, details.ip, details.fromCache);
      return;
    }
    let tab = tabs.get(details.tabId);
    if (mainFrame && error !== undefined && failureClass(error, true)) tab = restart(details.tabId, details.url);
    tab ??= restart(details.tabId, "");
    const settled = settle(tab, details.url, details.requestId, false);
    const counted = record(tab, details.url, error, Date.now(), mainFrame, details.ip, details.fromCache);
    if (counted || settled) changed(details.tabId);
  });
}

function edit(details: RequestDetails, apply: (tab: TabState) => boolean) {
  if (details.tabId < 0) return;
  void ready().then(() => {
    if (details.documentLifecycle === "prerender") apply(prerender(details, false));
    else if (apply(tabs.get(details.tabId) ?? restart(details.tabId, ""))) changed(details.tabId);
  });
}

function answered(details: RequestDetails) {
  edit(details, (tab) => settle(tab, details.url, details.requestId, true));
  return undefined;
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
    restart(details.tabId, details.url, documentStatus(details));
    changed(details.tabId);
  });
}

function activated(tabId: number, url: string) {
  const next = [...(prerenders.get(tabId)?.values() ?? [])].find((tab) => tab.page === url);
  if (!next) return;
  prerenders.delete(tabId);
  stage(tabId);
  tabs.set(tabId, next);
  changed(tabId);
}

const watched = { urls: ["<all_urls>"], types: [...WATCHED_TYPES] };

chrome.webRequest.onBeforeRequest.addListener((details) => {
  if (details.type === "main_frame") onMainFrame(details, true);
  edit(details, (tab) => start(tab, details.url, details.requestId, Date.now()));
  return undefined;
}, watched);

chrome.webRequest.onHeadersReceived.addListener(answered, watched);
chrome.webRequest.onBeforeRedirect.addListener(answered, watched);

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
    clearTimeout(timers.get(tabId));
    timers.delete(tabId);
    dirty.delete(tabId);
    staged.delete(tabId);
    void chrome.storage.session.remove([KEY + tabId, PRE + tabId, WINDOW + tabId, runKey(tabId), keptKey(tabId)]);
  });
});

chrome.storage.onChanged.addListener((changes, area) => {
  if (area !== "local" || !(changes.b4 || changes.hidden || changes.blocked)) return;
  void ready()
    .then(readKept)
    .then(() => {
      for (const tabId of tabs.keys()) showBadge(tabId);
    });
});

chrome.runtime.onInstalled.addListener(({ reason }) => {
  void chrome.action.setBadgeBackgroundColor({ color: colors.primary });
  if (reason === "install") void chrome.runtime.openOptionsPage();
});
