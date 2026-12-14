import { test } from "node:test";
import assert from "node:assert/strict";
import {
  canReplace,
  hostPlans,
  joinable,
  pageHosts,
  pinsFor,
  plansKey,
  probeUrl,
  progressOf,
  rerunBody,
  setFor,
  setPresetName,
  setRunUrls,
  similarTarget,
  siteOutcomes,
  stopAction,
  stopKey,
  StrategyGroup,
  Suite,
  toneOf,
  unappliedNote,
  unclaimed,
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

void test("canReplace offers a replace for every verdict that covers the whole set with something to write", () => {
  const covered: Suite = suite({
    status: "complete",
    set_id: "yt",
    set_verdict: { status: "covered", winner_preset: "tcp-frag", family: "tcp_frag", set: {}, covered: ["a"] },
  });
  assert.equal(canReplace(covered), true);
  const verdict = covered.set_verdict!;
  assert.equal(canReplace({ ...covered, set_id: undefined }), false);
  assert.equal(canReplace({ ...covered, set_verdict: { ...verdict, status: "partial" } }), false);
  assert.equal(canReplace({ ...covered, set_verdict: { ...verdict, winner_preset: "set-current" } }), true);
  assert.equal(canReplace({ ...covered, set_verdict: { ...verdict, status: "current_works", winner_preset: "set-current" } }), false);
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

const needed = (host: string, over: object = {}) => ({ host, verdict: "needed", context: "script", ...over });

const hostRun = (over: Partial<Suite> = {}): Suite =>
  suite({
    status: "complete",
    domain_discovery_results: {
      "rr1.googlevideo.com": {
        outcome: "found",
        best_preset: "tcp-frag",
        page_hosts: {
          preset: "tcp-frag",
          hosts: [
            needed("Static.Example.net"),
            needed("img.example.net", { context: "image" }),
            needed("rr2.googlevideo.com"),
            needed("stats.tracker.io", { tracker: true }),
            needed("pay.tracker.io", { tracker: true }),
            needed("player.video.io", { service: "Video", blocking: true }),
            needed("frame.example.net", { context: "frame" }),
            needed("hint.example.net", { context: "preconnect" }),
            { host: "open.example.net", verdict: "loads_without", context: "script" },
            { host: "dead.example.net", verdict: "not_fixed", context: "script" },
          ],
        },
      },
      "cdn.example.org": {
        outcome: "found",
        best_preset: "tcp-frag",
        page_hosts: {
          preset: "tcp-frag",
          hosts: [
            needed("pay.tracker.io", { tracker: true, blocking: true, context: "inline" }),
            needed("frame.example.net", { context: "stylesheet" }),
            needed("static.example.net"),
          ],
        },
      },
    },
    ...over,
  });

void test("pageHosts keeps the hosts b4's own dialog ticks: needed, loaded by the page, no tracker or other service, not under a name being added", () => {
  const both = ["rr1.googlevideo.com", "cdn.example.org"];
  assert.deepEqual(pageHosts(hostRun(), both, "tcp-frag", ["googlevideo.com", "example.org"]), [
    "static.example.net",
    "img.example.net",
    "pay.tracker.io",
    "frame.example.net",
  ]);
  assert.deepEqual(pageHosts(hostRun(), ["rr1.googlevideo.com"], "tcp-frag", ["googlevideo.com"]), [
    "static.example.net",
    "img.example.net",
  ]);
  assert.deepEqual(pageHosts(hostRun(), both, "other-preset", []), []);
  assert.deepEqual(pageHosts(hostRun(), both, "tcp-frag", ["example.net", "googlevideo.com", "tracker.io"]), []);
});

void test("unclaimed stops at the number of hosts b4 takes in one request, counted after the covered ones", () => {
  const many = Array.from({ length: 80 }, (_, i) => needed(`h${i}.example.net`));
  const run = suite({
    status: "complete",
    domain_discovery_results: { "cdn.example.org": { page_hosts: { preset: "p", hosts: many } } },
  });
  const hosts = pageHosts(run, ["cdn.example.org"], "p", []);
  const covered = hosts.slice(0, 20).map(
    (domain): SetDomainMatch => ({
      domain,
      set_name: "S",
      set_id: "s",
      via: "sni",
      relation: "exact",
      entry: domain,
      enabled: true,
    }),
  );
  assert.equal(hosts.length, 80);
  assert.equal(unclaimed(hosts, []).length, 64);
  assert.equal(unclaimed(hosts, covered).length, 60);
});

void test("unclaimed drops a host an enabled set already covers or handles", () => {
  const match = (domain: string, over: Partial<SetDomainMatch>): SetDomainMatch => ({
    domain,
    set_name: "S",
    set_id: "s",
    via: "sni",
    relation: "exact",
    entry: domain,
    enabled: true,
    ...over,
  });
  const matches = [
    match("a.example.net", {}),
    match("b.example.net", { relation: "covered", entry: "example.net" }),
    match("c.example.net", { enabled: false }),
    match("d.example.net", { relation: "covers", entry: "x.d.example.net" }),
    match("e.example.net", { relation: "covers", handles: true }),
  ];
  const hosts = ["a.example.net", "b.example.net", "c.example.net", "d.example.net", "e.example.net", "f.example.net"];
  assert.deepEqual(unclaimed(hosts, matches), ["c.example.net", "d.example.net", "f.example.net"]);
});

void test("plansKey changes when a set is added, removed or edited, and with the run", () => {
  const sets = [
    { id: "a", revision: "1" },
    { id: "b", revision: "2" },
  ];
  const key = plansKey("run-1", sets);
  assert.equal(plansKey("run-1", [...sets]), key);
  assert.notEqual(plansKey("run-1", [{ id: "c", revision: "3" }, ...sets]), key);
  assert.notEqual(plansKey("run-1", sets.slice(1)), key);
  assert.notEqual(plansKey("run-1", [{ id: "a", revision: "9" }, sets[1]]), key);
  assert.notEqual(plansKey("run-2", sets), key);
});

void test("hostPlans lists the page hosts per strategy a finished run can apply", () => {
  const group = { winner_preset: "tcp-frag", domains: ["rr1.googlevideo.com"], set: {} };
  assert.deepEqual(hostPlans(hostRun({ strategy_groups: [group, { winner_preset: "bare", domains: ["cdn.example.org"] }] })), [
    { preset: "tcp-frag", hosts: ["static.example.net", "img.example.net"] },
  ]);
  assert.deepEqual(hostPlans(hostRun({ status: "running", strategy_groups: [group] })), []);
  const verdict = { status: "covered" as const, winner_preset: "tcp-frag", set: {}, covered: ["rr1.googlevideo.com"] };
  assert.deepEqual(hostPlans(hostRun({ set_id: "yt", set_verdict: verdict })), [
    { preset: "tcp-frag", hosts: ["static.example.net", "img.example.net", "rr2.googlevideo.com"] },
  ]);
  assert.deepEqual(hostPlans(hostRun({ set_id: "yt", set_verdict: { ...verdict, status: "partial" } })), []);
  const own = {
    "gone.example.com": { page_hosts: { preset: "set-current", hosts: [needed("cdn.example.com")] } },
  };
  const fixed = { ...verdict, winner_preset: "set-current", covered: ["gone.example.com"] };
  assert.deepEqual(hostPlans(hostRun({ set_id: "yt", set_verdict: fixed, domain_discovery_results: own })), [
    { preset: "set-current", hosts: ["cdn.example.com"] },
  ]);
});

void test("similarTarget prefers the set the strategy was taken from", () => {
  const sets = [
    { id: "1", name: "First" },
    { id: "0a1b2c3d-0000-4000-8000-000000000000", name: "Video" },
  ];
  assert.equal(similarTarget("set:Video", sets)?.name, "Video");
  assert.equal(similarTarget("set:Video#0a1b2c3d-0000-4000-8000-000000000000", sets)?.name, "Video");
  assert.equal(similarTarget("tcp-frag", sets)?.name, "First");
  assert.equal(similarTarget("tcp-frag", []), undefined);
});

void test("rerunBody restarts a run with its own addresses and its set", () => {
  const urls = ["https://rr1.googlevideo.com/", "https://cdn.example.org/"];
  assert.deepEqual(rerunBody(suite({})), { check_urls: urls, set_id: undefined });
  assert.deepEqual(rerunBody(suite({ set_id: "yt" })), { check_urls: urls, set_id: "yt" });
});

void test("joinable offers an existing set only for a finished plain run and a strategy without a DNS redirect", () => {
  const plain = { winner_preset: "tcp-frag", domains: ["cdn.example.org"], set: {} };
  const redirect = { winner_preset: "dns", domains: ["cdn.example.org"], set: { dns: { enabled: true } } };
  const bare = { winner_preset: "bare", domains: ["cdn.example.org"] };
  const groups = [plain, redirect, bare];
  assert.deepEqual(joinable(suite({ status: "complete", strategy_groups: groups })), [plain]);
  assert.deepEqual(joinable(suite({ status: "running", strategy_groups: groups })), []);
  assert.deepEqual(joinable(suite({ status: "complete", set_id: "yt", strategy_groups: groups })), []);
});
