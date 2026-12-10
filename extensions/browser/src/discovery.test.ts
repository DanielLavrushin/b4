import { test } from "node:test";
import assert from "node:assert/strict";
import {
  canReplace,
  pinsFor,
  probeUrl,
  progressOf,
  setFor,
  setPresetName,
  setRunUrls,
  siteOutcomes,
  stopAction,
  stopKey,
  StrategyGroup,
  Suite,
  toneOf,
  unappliedNote,
  VerdictStatus,
} from "./discovery.ts";
import { failingSites, handlerOf, newTab, record, SetDomainMatch } from "./hosts.ts";

const suite = (over: Partial<Suite>): Suite => ({
  id: "run",
  status: "running",
  total_checks: 10,
  completed_checks: 3,
  domains: [
    { domain: "rr1.googlevideo.com", check_url: "https://rr1.googlevideo.com/" },
    { domain: "cdn.example.org", check_url: "https://cdn.example.org/" },
  ],
  ...over,
});

void test("probeUrl probes the host of the site that failed most", () => {
  const tab = newTab("https://www.youtube.com/");
  record(tab, "https://a.googlevideo.com/x", "net::ERR_CONNECTION_RESET", 1);
  for (let i = 0; i < 3; i++) record(tab, "https://rr3.googlevideo.com/x", "net::ERR_CONNECTION_RESET", 1);
  const [group] = failingSites(tab);
  assert.equal(probeUrl(group, tab, null), "https://rr3.googlevideo.com/");
  assert.equal(probeUrl({ ...group, hosts: [] }, tab, null), "https://googlevideo.com/");
  const handled: SetDomainMatch = {
    domain: "rr3.googlevideo.com",
    set_name: "yt",
    set_id: "yt",
    via: "manual",
    relation: "exact",
    entry: "rr3.googlevideo.com",
    enabled: true,
    handles: true,
  };
  assert.equal(probeUrl(group, tab, [handled]), "https://a.googlevideo.com/");
});

void test("siteOutcomes names each probed host by its site and waits for b4's outcome", () => {
  const running = suite({
    domain_discovery_results: {
      "rr1.googlevideo.com": { best_preset: "tcp-frag", outcome: "found", unconfirmed: true },
      "cdn.example.org": { outcome: "" },
    },
  });
  assert.deepEqual(
    siteOutcomes(running).map((o) => [o.site, o.outcome, o.preset, o.unconfirmed]),
    [
      ["googlevideo.com", "found", "tcp-frag", true],
      ["example.org", "checking", "", false],
    ],
  );
  const canceled = siteOutcomes({ ...running, status: "canceled" });
  assert.equal(canceled[1].outcome, "");
  assert.equal(siteOutcomes({ ...running, domains: undefined }).length, 0);
  const twoOfOneSite = siteOutcomes({
    ...running,
    domains: [
      { domain: "a.example.org", check_url: "https://a.example.org/" },
      { domain: "www.example.org", check_url: "https://www.example.org/" },
      { domain: "rr1.googlevideo.com", check_url: "https://rr1.googlevideo.com/" },
    ],
  });
  assert.deepEqual(
    twoOfOneSite.map((o) => o.site),
    ["a.example.org", "www.example.org", "googlevideo.com"],
  );
});

void test("setFor scopes the winning set to the sites and keeps the rest of it", () => {
  const group: StrategyGroup = {
    winner_preset: "tcp-frag",
    domains: ["rr1.googlevideo.com"],
    set: {
      name: "rr1.googlevideo.com",
      fragmentation: { strategy: "tcp" },
      targets: { sni_domains: ["rr1.googlevideo.com"], ip: ["1.2.3.4"] },
    },
  };
  assert.deepEqual(setFor(suite({}), group), {
    name: "googlevideo.com",
    fragmentation: { strategy: "tcp" },
    targets: { sni_domains: ["googlevideo.com"], ip: ["1.2.3.4"] },
    discovery: { urls: ["https://rr1.googlevideo.com/"] },
  });
});

void test("a set run probes the failing host first, then the set's own addresses, once per host and five at most", () => {
  const stored = [
    "https://www.youtube.com/",
    "https://rr3.googlevideo.com/videoplayback",
    "https://i.ytimg.com/",
    "https://yt3.ggpht.com/",
    "https://m.youtube.com/",
    "https://music.youtube.com/",
  ];
  assert.deepEqual(setRunUrls(["https://rr3.googlevideo.com/", "https://yt3.ggpht.com/"], stored), [
    "https://rr3.googlevideo.com/",
    "https://yt3.ggpht.com/",
    "https://www.youtube.com/",
    "https://i.ytimg.com/",
    "https://m.youtube.com/",
  ]);
  assert.deepEqual(setRunUrls(["https://a.example/"]), ["https://a.example/"]);
});

void test("handlerOf names the set that handles the probed host, not one that only covers it", () => {
  const base = { via: "manual", entry: "googlevideo.com", enabled: true };
  const matches: SetDomainMatch[] = [
    { ...base, domain: "rr3.googlevideo.com", set_name: "wide", set_id: "w", relation: "covers", handles: true },
    { ...base, domain: "rr3.googlevideo.com", set_name: "yt", set_id: "yt", relation: "subdomain", handles: true },
    { ...base, domain: "a.googlevideo.com", set_name: "other", set_id: "o", relation: "subdomain", handles: true },
  ];
  assert.equal(handlerOf("rr3.googlevideo.com", matches)?.set_id, "yt");
  assert.equal(handlerOf("x.googlevideo.com", matches), undefined);
});

void test("pinsFor keeps the pins of the covered names and their parents only", () => {
  const set = { dns: { pins: { "Example.org": ["1.1.1.1"], "other.net": ["2.2.2.2"] } } };
  assert.deepEqual(pinsFor(set, ["www.example.org"]), { "example.org": ["1.1.1.1"] });
  assert.equal(pinsFor(set, ["notexample.org"]), undefined);
  assert.equal(pinsFor({}, ["www.example.org"]), undefined);
});

void test("canReplace offers a replace only for a confirmed new strategy that covers the whole set", () => {
  const covered: Suite = suite({
    status: "complete",
    set_id: "yt",
    set_verdict: { status: "covered", winner_preset: "tcp-frag", family: "tcp_frag", set: {}, covered: ["a"] },
  });
  assert.equal(canReplace(covered), true);
  const verdict = covered.set_verdict!;
  assert.equal(canReplace({ ...covered, set_id: undefined }), false);
  assert.equal(canReplace({ ...covered, set_verdict: { ...verdict, status: "partial" } }), false);
  assert.equal(canReplace({ ...covered, set_verdict: { ...verdict, winner_preset: "set-current" } }), false);
  assert.equal(canReplace({ ...covered, set_verdict: { ...verdict, family: "alt_address" } }), false);
  assert.equal(canReplace({ ...covered, set_verdict: { ...verdict, set: undefined } }), false);
});

void test("toneOf colours a panel the way the router UI colours the same result", () => {
  assert.equal(toneOf(suite({})), "neutral");
  assert.equal(toneOf(suite({ status: "failed" })), "error");
  const verdict = { winner_preset: "tcp-frag", family: "tcp_frag" };
  const setRun = (status: VerdictStatus) =>
    toneOf(suite({ status: "complete", set_id: "yt", set_verdict: { ...verdict, status } }));
  assert.deepEqual((["covered", "current_works", "partial", "not_needed", "none", "incomplete"] as const).map(setRun), [
    "ok",
    "ok",
    "warning",
    "neutral",
    "error",
    "neutral",
  ]);
  assert.equal(
    toneOf(suite({ status: "complete", strategy_groups: [{ winner_preset: "a", domains: [], set: {} }] })),
    "ok",
  );
  const nothing = {
    "rr1.googlevideo.com": { outcome: "not_found" as const },
    "cdn.example.org": { outcome: "works_without_bypass" as const },
  };
  assert.equal(toneOf(suite({ status: "complete", domain_discovery_results: nothing })), "error");
  assert.equal(toneOf(suite({ status: "canceled" })), "neutral");
});

const found = { "rr1.googlevideo.com": { outcome: "found" as const, best_preset: "cached-2-desync", unconfirmed: true } };

void test("stopAction confirms what was found first and cancels only once b4 is confirming", () => {
  assert.deepEqual(stopAction(suite({ current_phase: "cached" })), { label: "stop", now: false });
  assert.deepEqual(stopAction(suite({ current_phase: "strategy_detection", domain_discovery_results: found })), {
    label: "stopConfirm",
    now: false,
  });
  assert.deepEqual(stopAction(suite({ current_phase: "strategy_detection", stopped_early: true })), { label: "stopNow", now: true });
  assert.deepEqual(stopAction(suite({ current_phase: "confirmation" })), { label: "stopNow", now: true });
  assert.deepEqual(stopAction(suite({ current_phase: "page_hosts", stopped_early: true, domain_discovery_results: found })), {
    label: "stop",
    now: false,
  });
});

void test("stopKey offers Stop again once a stopped search reaches the page host checks", () => {
  const search = stopKey(suite({ current_phase: "strategy_detection" }));
  const confirm = stopKey(suite({ current_phase: "strategy_detection", domain_discovery_results: found }));
  assert.equal(stopKey(suite({ current_phase: "strategy_detection" })), search);
  assert.notEqual(stopKey(suite({ current_phase: "strategy_detection", stopped_early: true })), search);
  const hosts = stopKey(suite({ current_phase: "page_hosts", stopped_early: true, domain_discovery_results: found }));
  assert.notEqual(hosts, search);
  assert.notEqual(hosts, confirm);
});

void test("progressOf counts only while b4 counts: the search, then the page hosts", () => {
  assert.deepEqual(progressOf(suite({ current_phase: "strategy_detection" })), { done: 3, total: 10 });
  assert.deepEqual(progressOf(suite({ current_phase: "dns_detection" })), { done: 3, total: 10 });
  assert.equal(progressOf(suite({ total_checks: 0, completed_checks: 0 })), null);
  assert.equal(progressOf(suite({ current_phase: "strategy_detection", stopped_early: true })), null);
  for (const current_phase of ["optimization", "combination", "confirmation"]) {
    assert.equal(progressOf(suite({ current_phase })), null);
  }
  const hosts = (over: Partial<Suite>) => progressOf(suite({ current_phase: "page_hosts", stopped_early: true, ...over }));
  assert.equal(hosts({}), null);
  assert.deepEqual(hosts({ hosts_total: 4, hosts_done: 1 }), { done: 1, total: 4 });
  assert.deepEqual(hosts({ hosts_total: 4, hosts_done: 9 }), { done: 4, total: 4 });
  assert.equal(hosts({ hosts_total: 4, hosts_done: 1, hosts_skipped: true }), null);
});

void test("unappliedNote says why a run that found a strategy offers no set", () => {
  const done = (over: Partial<Suite>) => suite({ status: "canceled", domain_discovery_results: found, ...over });
  assert.equal(unappliedNote(done({ rules_changed: true })), "rulesChanged");
  assert.equal(unappliedNote(done({ strategy_groups: [{ winner_preset: "cached-2-desync", domains: [] }] })), "noSet");
  assert.equal(unappliedNote(done({ strategy_groups: [{ winner_preset: "cached-2-desync", domains: [], set: {} }] })), "");
  assert.equal(unappliedNote(done({ set_id: "yt" })), "");
  assert.equal(unappliedNote(done({ domain_discovery_results: {} })), "");
  assert.equal(unappliedNote(suite({ domain_discovery_results: found })), "");
  assert.equal(unappliedNote(suite({ rules_changed: true })), "");
});

void test("a set's strategy is named after its set, with a short id when two sets share the name", () => {
  assert.equal(setPresetName("set:youtube"), "youtube");
  assert.equal(setPresetName("set:ntc#4"), "ntc#4");
  assert.equal(setPresetName("set:ntc#3f2a9c1e-4b5d-4e6f-8a9b-0c1d2e3f4a5b"), "ntc#3f2a9c1e");
  assert.equal(setPresetName("set-current"), undefined);
  assert.equal(setPresetName("cached-1-combo"), undefined);
});
