import { test } from "node:test";
import assert from "node:assert/strict";
import {
  addressFirst,
  addressSet,
  blockedBy,
  BLOCKED_LIMIT,
  checkStatus,
  chunks,
  claimFor,
  errorClass,
  failingSites,
  failureClass,
  hostOf,
  isCatchAll,
  keptBy,
  lineOf,
  lookupHosts,
  moves,
  mergeBlocked,
  newTab,
  nextDeadline,
  NO_ANSWER_MS,
  offersRerun,
  offersTurnOn,
  pageSite,
  pageStatus,
  readsFeed,
  record,
  settle,
  since,
  SetDomainMatch,
  siteOf,
  sites,
  siteVerdict,
  start,
  troubled,
  unseen,
  verdict,
} from "./hosts.ts";

const match = (m: Partial<SetDomainMatch> & Pick<SetDomainMatch, "domain" | "set_name">): SetDomainMatch => ({
  set_id: m.set_name,
  via: "manual",
  relation: "exact",
  entry: m.domain,
  enabled: true,
  ...m,
});

void test("errorClass keeps network failures and drops cancellations and blockers", () => {
  assert.equal(errorClass("net::ERR_CONNECTION_RESET"), "reset");
  assert.equal(errorClass("net::ERR_SOCKET_NOT_CONNECTED"), "reset");
  assert.equal(errorClass("net::ERR_CONNECTION_REFUSED"), "refused");
  assert.equal(errorClass("net::ERR_NAME_NOT_RESOLVED"), "dns");
  assert.equal(errorClass("net::ERR_SSL_PROTOCOL_ERROR"), "tls");
  assert.equal(errorClass("net::ERR_CERT_AUTHORITY_INVALID"), "cert");
  assert.equal(errorClass("net::ERR_ABORTED"), null);
  assert.equal(errorClass("net::ERR_BLOCKED_BY_CLIENT"), null);
  assert.equal(errorClass("net::ERR_SOMETHING_NEW"), null);
});

void test("errorClass reads the Firefox strings measured in Firefox 161", () => {
  assert.equal(errorClass("NS_ERROR_NET_RESET"), "reset");
  assert.equal(errorClass("NS_ERROR_CONNECTION_REFUSED"), "refused");
  assert.equal(errorClass("NS_ERROR_UNKNOWN_HOST"), "dns");
  assert.equal(errorClass("NS_ERROR_NET_TIMEOUT"), "timeout");
  assert.equal(errorClass("SSL received a record that exceeded the maximum permissible length."), "tls");
  assert.equal(errorClass("NS_BINDING_ABORTED"), null);
  assert.equal(errorClass("NS_ERROR_DOM_NETWORK_ERR"), null);
});

void test("failureClass counts any failed page load except a cancellation, and only known errors below it", () => {
  assert.equal(failureClass("net::ERR_TUNNEL_CONNECTION_FAILED", true), "page");
  assert.equal(failureClass("net::ERR_TUNNEL_CONNECTION_FAILED", false), null);
  assert.equal(failureClass("net::ERR_CONNECTION_RESET", true), "reset");
  assert.equal(failureClass("net::ERR_ABORTED", true), null);
  assert.equal(failureClass("NS_BINDING_ABORTED", true), null);
  const tab = newTab("https://blocked.example/");
  assert.equal(record(tab, "https://blocked.example/", "net::ERR_TUNNEL_CONNECTION_FAILED", 1, true), "page");
  assert.deepEqual(
    failingSites(tab).map((g) => [g.site, g.fail, g.errors]),
    [["blocked.example", 1, ["page"]]],
  );
});

void test("hostOf takes web hosts only", () => {
  assert.equal(hostOf("https://Example.COM:8443/a?b"), "example.com");
  assert.equal(hostOf("wss://ws.example.com/x"), "ws.example.com");
  assert.equal(hostOf("data:text/plain,x"), "");
  assert.equal(hostOf("chrome-extension://abc/popup.html"), "");
  assert.equal(hostOf("not a url"), "");
});

void test("siteOf takes the registrable domain and keeps private suffixes and addresses whole", () => {
  assert.equal(siteOf("rr4---sn-q4fzen7e.googlevideo.com"), "googlevideo.com");
  assert.equal(siteOf("yt3.ggpht.com"), "ggpht.com");
  assert.equal(siteOf("a.b.example.co.uk"), "example.co.uk");
  assert.equal(siteOf("shop.msk.ru"), "shop.msk.ru");
  assert.equal(siteOf("192.168.1.1"), "192.168.1.1");
  assert.equal(siteOf("localhost"), "localhost");
});

void test("failingSites groups hosts by site with site-wide counts, most failures first", () => {
  const tab = newTab("https://www.youtube.com/");
  assert.equal(record(tab, "https://rr1---sn-a.googlevideo.com/v", "net::ERR_CONNECTION_TIMED_OUT", 1), "timeout");
  assert.equal(record(tab, "https://rr1---sn-a.googlevideo.com/v", "net::ERR_CONNECTION_TIMED_OUT", 2), "timeout");
  assert.equal(record(tab, "https://rr2---sn-b.googlevideo.com/v", "net::ERR_QUIC_PROTOCOL_ERROR", 3), "protocol");
  assert.equal(record(tab, "https://rr3---sn-c.googlevideo.com/v", undefined, 4), "ok");
  assert.equal(record(tab, "https://yt3.ggpht.com/a.jpg", "net::ERR_CONNECTION_RESET", 5), "reset");
  assert.equal(record(tab, "https://www.youtube.com/", undefined, 6), "ok");
  assert.equal(record(tab, "https://x.test/1", "net::ERR_ABORTED", 7), null);
  assert.deepEqual(
    failingSites(tab).map((g) => [g.site, g.hosts, g.fail, g.ok, g.errors]),
    [
      ["googlevideo.com", ["rr1---sn-a.googlevideo.com", "rr2---sn-b.googlevideo.com"], 3, 1, ["timeout", "protocol"]],
      ["ggpht.com", ["yt3.ggpht.com"], 1, 0, ["reset"]],
    ],
  );
  assert.deepEqual(
    sites(tab).find((g) => g.site === "youtube.com"),
    { site: "youtube.com", hosts: [], fail: 0, ok: 1, waiting: false, errors: [] },
  );
  assert.deepEqual(failingSites(undefined), []);
});

void test("failingSites leaves out b4's own host and local addresses", () => {
  const tab = newTab("http://router.example:7000/discovery");
  const local = ["192.168.1.1", "10.0.0.5", "172.20.1.1", "127.0.0.1", "169.254.1.1", "localhost", "app.localhost"];
  for (const host of [...local, "[::1]", "[fe80::1]", "[fd00::1]", "router.example"]) {
    record(tab, `http://${host}:7000/api/x`, "net::ERR_TIMED_OUT", 1);
  }
  for (const host of ["172.32.0.1", "11.0.0.1", "[2001:db8::1]", "cdn.router.example", "blocked.test"]) {
    record(tab, `https://${host}/x`, "net::ERR_CONNECTION_RESET", 1);
  }
  assert.deepEqual(
    failingSites(tab, 2, "router.example")
      .flatMap((g) => g.hosts)
      .sort(),
    ["11.0.0.1", "172.32.0.1", "[2001:db8::1]", "blocked.test", "cdn.router.example"],
  );
  assert.deepEqual(
    failingSites(tab, 2).map((g) => g.hosts).find((hosts) => hosts.includes("router.example")),
    ["cdn.router.example", "router.example"],
  );
});

void test("siteVerdict reports the first host no set handles, and every named site can be ticked", () => {
  const group = {
    site: "googlevideo.com",
    hosts: ["a.googlevideo.com", "b.googlevideo.com"],
    fail: 2,
    ok: 0,
    waiting: false,
    errors: [],
  };
  const handlesA = match({ domain: "a.googlevideo.com", set_name: "yt", relation: "covered", handles: true });
  assert.deepEqual(siteVerdict(group, [handlesA]), { kind: "none", set: "", addable: true });
  const handlesB = { ...handlesA, domain: "b.googlevideo.com" };
  assert.deepEqual(siteVerdict(group, [handlesA, handlesB]), { kind: "handled", set: "yt", setId: "yt", addable: true });
  const ip = { site: "10.0.0.1", hosts: ["10.0.0.1"], fail: 1, ok: 0, waiting: false, errors: [] };
  assert.deepEqual(siteVerdict(ip, []), { kind: "none", set: "", addable: false });
});

void test("claimFor sends the site and the deeper entries another set handles its hosts through", () => {
  const group = {
    site: "cdn.test",
    hosts: ["deep.cdn.test", "geo.cdn.test", "re.cdn.test", "own.cdn.test", "wide.cdn.test"],
    fail: 5,
    ok: 0,
    waiting: false,
    errors: [],
  };
  const held = (host: string, over: Partial<SetDomainMatch>) =>
    match({ domain: host, set_name: "old", handles: true, ...over });
  const matches = [
    held("deep.cdn.test", {}),
    held("geo.cdn.test", { via: "geosite" }),
    held("re.cdn.test", { relation: "regexp", entry: "regexp:re.cdn.test" }),
    held("own.cdn.test", { set_name: "target" }),
    held("wide.cdn.test", { relation: "covered", entry: "cdn.test" }),
  ];
  assert.deepEqual(claimFor(group, matches, "target"), ["cdn.test", "deep.cdn.test"]);
  assert.deepEqual(claimFor(group, [], "target"), ["cdn.test"]);
});

void test("keptBy names the other sets that still handle a site's hosts after an add", () => {
  const group = { site: "cdn.test", hosts: ["a.cdn.test", "b.cdn.test"], fail: 2, ok: 0, waiting: false, errors: [] };
  const moved = [
    match({ domain: "a.cdn.test", set_name: "target", handles: true }),
    match({ domain: "b.cdn.test", set_name: "target", handles: true }),
  ];
  assert.deepEqual(keptBy(group, moved, "target"), []);
  const stuck = [moved[0], match({ domain: "b.cdn.test", set_name: "geo", via: "geosite", handles: true }), moved[1]];
  assert.deepEqual(keptBy(group, stuck, "target"), ["geo"]);
  assert.deepEqual(keptBy(group, [match({ domain: "a.cdn.test", set_name: "listed" })], "target"), []);
});

void test("moves is true when another set handles a ticked host, whatever the site's verdict", () => {
  const site = (name: string, hosts: string[]) => ({ site: name, hosts, fail: 1, ok: 0, waiting: false, errors: [] });
  const partly = site("cdn.test", ["a.cdn.test", "b.cdn.test"]);
  const old = [match({ domain: "a.cdn.test", set_name: "old", handles: true })];
  assert.equal(siteVerdict(partly, old).kind, "none");
  assert.deepEqual(claimFor(partly, old, "target"), ["cdn.test", "a.cdn.test"]);
  assert.equal(moves([partly], old, "target"), true);
  const own = [match({ domain: "own.test", set_name: "target", handles: true })];
  const picked = [site("own.test", ["own.test"]), site("new.test", ["new.test"])];
  assert.equal(siteVerdict(picked[0], own).kind, "handled");
  assert.equal(moves(picked, own, "target"), false);
  assert.equal(moves([], old, "target"), false);
});

void test("chunks respects check-domain's 32-name cap", () => {
  const names = Array.from({ length: 70 }, (_, i) => `h${i}.test`);
  assert.deepEqual(
    chunks(names).map((c) => c.length),
    [32, 32, 6],
  );
});

void test("verdict prefers the set that handles the host and ignores sets that only list a subdomain", () => {
  const matches = [
    match({ domain: "a.test", set_name: "Off", enabled: false }),
    match({ domain: "a.test", set_name: "On", relation: "covered", handles: true }),
    match({ domain: "b.test", set_name: "Off", enabled: false }),
    match({ domain: "c.test", set_name: "Sub", relation: "covers" }),
  ];
  assert.deepEqual(verdict("a.test", matches), { kind: "handled", set: "On", setId: "On", addable: true });
  assert.deepEqual(verdict("b.test", matches), { kind: "disabled", set: "Off", setId: "Off", addable: true });
  assert.deepEqual(verdict("c.test", matches), { kind: "none", set: "", addable: true });
  assert.deepEqual(verdict("10.0.0.1", []), { kind: "none", set: "", addable: false });
});

void test("a catch-all entry names a set only when that set handles the host", () => {
  const off = match({ domain: "x.test", set_name: "all2doh", relation: "regexp", entry: "regexp:.*", enabled: false });
  assert.deepEqual(verdict("x.test", [off]), { kind: "none", set: "", addable: true });
  const named = match({ domain: "x.test", set_name: "Named", enabled: false });
  assert.deepEqual(verdict("x.test", [off, named]), { kind: "disabled", set: "Named", setId: "Named", addable: true });
  const on = { ...off, set_name: "Everything", enabled: true, handles: true };
  assert.deepEqual(verdict("x.test", [on]), { kind: "handled", set: "Everything", setId: "all2doh", addable: true });
  assert.equal(isCatchAll("regexp: ^.+$ "), true);
  assert.equal(isCatchAll("regexp:.*\\.ru$"), false);
  assert.equal(isCatchAll("example.com"), false);
});

void test("a host whose request has no answer for NO_ANSWER_MS is listed as waiting until it answers or fails", () => {
  const tab = newTab("https://news.example/");
  start(tab, "https://img.stalled.example/a.png", "1", 1000);
  start(tab, "https://img.stalled.example/b.png", "2", 3000);
  const due = 1000 + NO_ANSWER_MS;
  assert.deepEqual(failingSites(tab, due - 1), []);
  assert.equal(nextDeadline(tab, due - 1), due);
  assert.deepEqual(
    failingSites(tab, due).map((g) => [g.site, g.hosts, g.fail, g.waiting]),
    [["stalled.example", ["img.stalled.example"], 0, true]],
  );
  assert.equal(nextDeadline(tab, due), 3000 + NO_ANSWER_MS);
  record(tab, "https://img.stalled.example/a.png", "net::ERR_CONNECTION_TIMED_OUT", due + 5000);
  settle(tab, "https://img.stalled.example/a.png", "1", false);
  assert.deepEqual(
    failingSites(tab, due + 5000).map((g) => [g.site, g.fail, g.waiting, g.errors]),
    [["stalled.example", 1, false, ["timeout"]]],
  );
});

void test("a host that answered once is never waiting, and a redirect moves the wait to its target", () => {
  const tab = newTab("https://news.example/");
  start(tab, "https://cdn.example/x.css", "1", 0);
  assert.equal(settle(tab, "https://cdn.example/x.css", "1", true), true);
  start(tab, "https://cdn.example/slow.css", "2", 0);
  start(tab, "http://short.example/go", "3", 0);
  settle(tab, "http://short.example/go", "3", true);
  start(tab, "https://target.example/img.png", "3", 0);
  assert.equal(settle(tab, "https://cdn.example/x.css", "1", true), false);
  assert.deepEqual(
    failingSites(tab, NO_ANSWER_MS).map((g) => [g.site, g.waiting]),
    [["target.example", true]],
  );
  assert.equal(tab.hosts["short.example"].open, undefined);
  assert.equal(nextDeadline(tab, NO_ANSWER_MS), undefined);
});

void test("since shows a reload that kept the old state only through the requests started after it", () => {
  const tab = newTab("https://meduza.example/", 0);
  record(tab, "https://meduza.example/", undefined, 100, true);
  record(tab, "https://cdn.meduza.example/a.js", "net::ERR_CONNECTION_RESET", 100);
  start(tab, "https://cdn.meduza.example/old.js", "1", 100);
  start(tab, "https://meduza.example/", "2", 5000);
  assert.equal(since(tab, 0), tab);
  const view = since(tab, 4000);
  assert.deepEqual(
    sites(view, 4000 + NO_ANSWER_MS).map((g) => [g.site, g.fail, g.ok, g.waiting]),
    [["meduza.example", 0, 0, false]],
  );
  assert.deepEqual(
    sites(view, 5000 + NO_ANSWER_MS).map((g) => [g.site, g.hosts, g.waiting]),
    [["meduza.example", ["meduza.example"], true]],
  );
  assert.equal(nextDeadline(tab, 4000), 100 + NO_ANSWER_MS);
  assert.equal(nextDeadline(tab, 100 + NO_ANSWER_MS), 5000 + NO_ANSWER_MS);
  assert.deepEqual(sites(since(tab, 6000)), []);
});

void test("failingSites leaves out blocked hosts with their counts, and hidden sites whole", () => {
  const tab = newTab("https://news.example/");
  record(tab, "https://news.example/", undefined, 1, true);
  record(tab, "https://img.news.example/a.png", "net::ERR_CONNECTION_RESET", 1);
  record(tab, "https://ads.news.example/a.js", "net::ERR_CONNECTION_REFUSED", 1);
  record(tab, "https://ads.news.example/b.js", "net::ERR_CONNECTION_REFUSED", 1);
  record(tab, "https://tracker.example/t.js", "net::ERR_CONNECTION_REFUSED", 1);
  record(tab, "https://cdn.noise.example/x.js", "net::ERR_CONNECTION_RESET", 1);
  const quiet = {
    hidden: ["noise.example"],
    blocked: { "ads.news.example": "adblock", "tracker.example": "adblock" },
  };
  assert.deepEqual(
    failingSites(tab, 2, "", quiet).map((g) => [g.site, g.hosts, g.fail, g.errors]),
    [["news.example", ["img.news.example"], 1, ["reset"]]],
  );
  assert.equal(failingSites(tab, 2).length, 3);
  assert.equal(failingSites(tab, 2, "", { hidden: [], blocked: {} }).length, 3);
});

void test("pageSite is the open page's site unless it fails already, is local, an address, hidden or blocked", () => {
  const row = { site: "example.com", hosts: ["www.example.com"], fail: 0, ok: 0, waiting: false, errors: [] };
  assert.deepEqual(pageSite("https://www.example.com/watch?v=1", []), row);
  assert.equal(pageSite("https://www.example.com/", [{ ...row, hosts: ["cdn.example.com"], fail: 2 }]), undefined);
  assert.equal(pageSite("https://www.example.com/", [], "www.example.com"), undefined);
  assert.equal(pageSite("https://www.example.com/", [], "", { hidden: ["example.com"] }), undefined);
  assert.equal(pageSite("https://www.example.com/", [], "", { blocked: { "www.example.com": "adblock" } }), undefined);
  for (const page of ["http://192.168.1.1/", "http://8.8.8.8/", "http://localhost:3000/", "chrome://newtab/", ""]) {
    assert.equal(pageSite(page, []), undefined);
  }
});

void test("lookupHosts asks about the page host even when another host of its site fails", () => {
  const tab = newTab("https://www.example.com/");
  record(tab, "https://www.example.com/", undefined, 1, true);
  record(tab, "https://ads.example.com/a.js", "net::ERR_CONNECTION_REFUSED", 1);
  assert.deepEqual(lookupHosts(tab, tab.page, 2), ["ads.example.com", "www.example.com"]);
  record(tab, "https://www.example.com/app.js", "net::ERR_CONNECTION_RESET", 1);
  assert.deepEqual(lookupHosts(tab, tab.page, 2), ["ads.example.com", "www.example.com"]);
  assert.deepEqual(lookupHosts(tab, tab.page, 2, "", ["example.com"]), []);
  assert.deepEqual(lookupHosts(tab, tab.page, 2, "www.example.com"), ["ads.example.com"]);
  assert.deepEqual(lookupHosts(newTab("http://192.168.1.1/"), "http://192.168.1.1/", 2), []);
});

void test("blockedBy keeps the hosts a blocking set handles, and mergeBlocked refreshes the stored map", () => {
  const matches = [
    match({ domain: "ads.example", set_name: "adblock", handles: true }),
    match({ domain: "video.example", set_name: "YouTube", handles: true }),
    match({ domain: "listed.example", set_name: "adblock" }),
  ];
  const blockers = new Set(["adblock"]);
  const asked = new Set(["ads.example", "video.example", "listed.example", "free.example", "was.example"]);
  const found = blockedBy(asked, matches, blockers);
  assert.deepEqual(found, { "ads.example": "adblock" });
  const stored = { "was.example": "adblock", "other.example": "adblock", "gone.example": "removed-set" };
  assert.deepEqual(mergeBlocked(stored, asked, found, blockers), {
    "other.example": "adblock",
    "ads.example": "adblock",
  });
  assert.deepEqual(mergeBlocked(stored, asked, {}, new Set()), {});
  const many = Object.fromEntries(Array.from({ length: BLOCKED_LIMIT + 5 }, (_, i) => [`h${i}.example`, "adblock"]));
  const capped = Object.keys(mergeBlocked(many, new Set(), { "new.example": "adblock" }, blockers));
  assert.equal(capped.length, BLOCKED_LIMIT);
  assert.equal(capped.at(-1), "new.example");
  assert.equal(capped.includes("h0.example"), false);
});

void test("record leaves a request answered from the cache out of the counts", () => {
  const tab = newTab("https://a.example/", 1);
  start(tab, "https://a.example/app.js", "1", 10);
  assert.equal(settle(tab, "https://a.example/app.js", "1", false), true);
  assert.equal(record(tab, "https://a.example/app.js", undefined, 20, false, "", true), null);
  assert.deepEqual(sites(tab, 20_000), [{ site: "a.example", hosts: [], fail: 0, ok: 0, waiting: false, errors: [] }]);
  assert.equal(record(tab, "https://a.example/app.js", undefined, 30), "ok");
  assert.equal(record(tab, "https://a.example/app.js", "net::ERR_CONNECTION_RESET", 40, false, "", true), "reset");
  assert.deepEqual(tab.hosts["a.example"], { ok: 1, fail: 1, error: "reset", last: 40 });
});

void test("pageStatus is the error status of the page's own document, and since drops the one of the load before", () => {
  assert.deepEqual(newTab("https://a.example/", 1), { page: "https://a.example/", started: 1, hosts: {} });
  const refused = newTab("https://www.a.example/", 5000, 403);
  assert.equal(pageStatus(refused, "a.example"), 403);
  assert.equal(pageStatus(refused, "cdn.example"), 0);
  assert.equal(pageStatus(since(refused, 4000), "a.example"), 403);
  assert.equal(pageStatus(since(refused, 6000), "a.example"), 0);
  assert.equal(pageStatus(newTab("https://a.example/", 1, 200), "a.example"), 0);
  assert.equal(pageStatus(undefined, "a.example"), 0);
});

void test("the row's line follows what b4 does with the site", () => {
  const handled = { kind: "handled" as const, set: "Home", setId: "1", addable: true };
  const none = { kind: "none" as const, set: "", addable: true };
  const off = { kind: "disabled" as const, set: "Old", setId: "2", addable: true };
  assert.deepEqual(lineOf(handled, {}), { kind: "handled", set: "Home" });
  assert.deepEqual(lineOf(handled, { scoped: true }), { kind: "scoped", set: "Home" });
  assert.deepEqual(lineOf(handled, { routed: "Vpn" }), { kind: "routed", set: "Vpn" });
  assert.deepEqual(lineOf(handled, { routed: "Vpn", scoped: true }), { kind: "scoped", set: "Home" });
  assert.deepEqual(lineOf(handled, { routed: "Vpn", engineDown: true }), { kind: "listed", set: "Home" });
  assert.deepEqual(lineOf(none, { routed: "Vpn" }), { kind: "none", set: "" });
  assert.deepEqual(lineOf(handled, { scoped: true, engineDown: true }), { kind: "listed", set: "Home" });
  assert.deepEqual(lineOf(handled, { byAddress: "Cdn" }), { kind: "handled", set: "Home" });
  assert.deepEqual(lineOf(handled, { byAddress: "Cdn", routed: "Vpn" }), { kind: "routed", set: "Vpn" });
  assert.deepEqual(lineOf(handled, { byAddress: "Cdn", ipFirst: true }), { kind: "address", set: "Cdn" });
  assert.deepEqual(lineOf(handled, { byAddress: "Cdn", ipFirst: true, routed: "Vpn" }), { kind: "address", set: "Cdn" });
  assert.deepEqual(lineOf(handled, { byAddress: "Home", ipFirst: true }), { kind: "handled", set: "Home" });
  assert.deepEqual(lineOf(handled, { byAddress: "Cdn", ipFirst: true, scoped: true }), { kind: "scoped", set: "Home" });
  assert.deepEqual(lineOf(handled, { byAddress: "Cdn", ipFirst: true, engineDown: true }), { kind: "listed", set: "Home" });
  assert.deepEqual(lineOf(handled, { ipFirst: true }), { kind: "handled", set: "Home" });
  assert.deepEqual(lineOf(none, { byAddress: "Cdn" }), { kind: "address", set: "Cdn" });
  assert.deepEqual(lineOf(none, { byAddress: "Cdn", engineDown: true }), { kind: "none", set: "" });
  assert.deepEqual(lineOf(none, { scoped: true }), { kind: "none", set: "" });
  assert.deepEqual(lineOf(off, { byAddress: "Cdn" }), { kind: "address", set: "Cdn" });
  assert.deepEqual(lineOf({ ...off, kind: "listed" }, { byAddress: "Cdn" }), { kind: "address", set: "Cdn" });
  assert.deepEqual(lineOf(off, { byAddress: "Cdn", engineDown: true }), { kind: "disabled", set: "Old" });
  assert.deepEqual(lineOf(off, {}), { kind: "disabled", set: "Old" });
});

void test("the address set of a row comes from the hosts whose own verdict is the row's", () => {
  const site = (name: string, hosts: string[]) => ({ site: name, hosts, fail: 1, ok: 0, waiting: false, errors: [] });
  const sets = [
    { id: "cdn", name: "Cdn", enabled: true },
    { id: "tor", name: "Tor", enabled: true },
    { id: "kids", name: "Kids", enabled: true, targets: { source_devices: ["aa:bb:cc:dd:ee:ff"] } },
  ];
  const off = (domain: string) => match({ domain, set_name: "Stun", relation: "covered", enabled: false });
  const sibling = site("x.test", ["a.x.test", "b.x.test"]);
  assert.equal(addressSet(sibling, [off("a.x.test")], new Map([["b.x.test", "Cdn"]]), sets), undefined);
  assert.equal(addressSet(sibling, [off("a.x.test")], new Map([["a.x.test", "Cdn"]]), sets), sets[0]);
  const meduza = site("medu.test", ["cdn.medu.test", "medu.test"]);
  const listed = [off("cdn.medu.test"), off("medu.test")];
  assert.equal(addressSet(meduza, listed, new Map([["medu.test", "Tor"]]), sets), sets[1]);
  assert.equal(addressSet(meduza, listed, new Map([["medu.test", "Kids"]]), sets), undefined);
  assert.equal(addressSet(meduza, listed, new Map(), sets), undefined);
  const home = (domain: string, set: string) => match({ domain, set_name: set, relation: "covered", handles: true });
  const handled = site("y.test", ["a.y.test", "b.y.test"]);
  const two = [home("a.y.test", "Home"), home("b.y.test", "Other")];
  assert.equal(addressSet(handled, two, new Map([["b.y.test", "Cdn"]]), sets), undefined);
  assert.equal(addressSet(handled, two, new Map([["a.y.test", "Cdn"]]), sets), undefined);
  const prio = [...sets, { id: "fast", name: "Fast", enabled: true, targets: { ip_priority: true } }];
  assert.equal(addressSet(handled, two, new Map([["a.y.test", "Fast"]]), prio), prio[3]);
});

void test("a handled row takes the address set with IP priority whichever host carries its line", () => {
  const group = { site: "q.test", hosts: ["a.q.test", "b.q.test"], fail: 1, ok: 0, waiting: false, errors: [] };
  const sets = [
    { id: "other", name: "Other", enabled: true },
    { id: "cdn", name: "Cdn", enabled: true, targets: { ip_priority: true } },
  ];
  const home = (domain: string) => match({ domain, set_name: "Home", relation: "covered", handles: true });
  const matches = [home("a.q.test"), home("b.q.test")];
  const forward = new Map([
    ["a.q.test", "Other"],
    ["b.q.test", "Cdn"],
  ]);
  const backward = new Map([
    ["a.q.test", "Cdn"],
    ["b.q.test", "Other"],
  ]);
  assert.equal(addressSet(group, matches, forward, sets), sets[1]);
  assert.equal(addressSet(group, matches, backward, sets), sets[1]);
});

void test("a handled row's line can move only while an unlimited set with IP priority runs", () => {
  const prio = { id: "p", name: "P", enabled: true, targets: { ip_priority: true } };
  assert.equal(addressFirst([prio], false), true);
  assert.equal(addressFirst([prio], true), false);
  assert.equal(addressFirst([{ ...prio, targets: { ip_priority: true, tls: "1.3" } }], false), false);
  assert.equal(addressFirst([{ ...prio, targets: { ip_priority: true, source_ips: ["10.0.0.2"] } }], false), false);
  assert.equal(addressFirst([{ id: "n", name: "N", enabled: true }], false), false);
});

void test("a handled row passes over a log line naming its own set and takes the next host's set", () => {
  const site = (name: string, hosts: string[]) => ({ site: name, hosts, fail: 1, ok: 0, waiting: false, errors: [] });
  const sets = [
    { id: "Home", name: "Home", enabled: true },
    { id: "Lst", name: "Lst", enabled: true },
    { id: "cdn", name: "Cdn", enabled: true, targets: { ip_priority: true } },
  ];
  const group = site("z.test", ["a.z.test", "b.z.test"]);
  const home = (domain: string) => match({ domain, set_name: "Home", relation: "covered", handles: true });
  const log = new Map([
    ["a.z.test", "Home"],
    ["b.z.test", "Cdn"],
  ]);
  assert.equal(addressSet(group, [home("a.z.test"), home("b.z.test")], log, sets), sets[2]);
  assert.equal(addressSet(group, [home("a.z.test"), home("b.z.test")], new Map([["a.z.test", "Home"]]), sets), undefined);
  const lst = (domain: string) => match({ domain, set_name: "Lst", relation: "covered" });
  const own = new Map([
    ["a.z.test", "Lst"],
    ["b.z.test", "Cdn"],
  ]);
  assert.equal(addressSet(group, [lst("a.z.test"), lst("b.z.test")], own, sets), sets[1]);
});

void test("a host handled by a set does not lend its log line to a row only listed in that set", () => {
  const group = { site: "s.test", hosts: ["a.s.test", "b.s.test"], fail: 1, ok: 0, waiting: false, errors: [] };
  const sets = [{ id: "cdn", name: "Cdn", enabled: true }];
  const matches = [
    match({ domain: "a.s.test", set_name: "S", relation: "covered", handles: true }),
    match({ domain: "b.s.test", set_name: "S", relation: "covered" }),
  ];
  assert.equal(addressSet(group, matches, new Map([["a.s.test", "Cdn"]]), sets), undefined);
});

void test("the connection log is read for a row no set handles by name, or a handled row while a set puts addresses first", () => {
  const handled = { kind: "handled" as const, set: "Home", setId: "1", addable: true };
  const none = { kind: "none" as const, set: "", addable: true };
  const off = { kind: "disabled" as const, set: "Old", setId: "2", addable: true };
  const plain = { id: "cdn", name: "Cdn", enabled: true, targets: { ip_priority: false } };
  const first = { id: "tor", name: "Tor", enabled: true, targets: { ip_priority: true } };
  const tls = { id: "t13", name: "T13", enabled: true, targets: { ip_priority: true, tls: "1.3" } };
  assert.equal(readsFeed([handled], [plain], false), false);
  assert.equal(readsFeed([handled], [plain, first], false), true);
  assert.equal(readsFeed([handled], [tls], false), false);
  assert.equal(readsFeed([handled], [first], true), false);
  assert.equal(readsFeed([handled, none], [plain], false), true);
  assert.equal(readsFeed([off], [], false), true);
  assert.equal(readsFeed([off], [], true), false);
  assert.equal(readsFeed([null, undefined], [first], false), false);
  assert.equal(readsFeed([], [first], false), false);
});

void test("a device-limited set that puts addresses first does not open the connection log for handled rows", () => {
  const handled = { kind: "handled" as const, set: "Home", setId: "1", addable: true };
  const kids = { id: "kids", name: "Kids", enabled: true, targets: { ip_priority: true, source_devices: ["aa:bb:cc:dd:ee:ff"] } };
  const lan = { id: "lan", name: "Lan", enabled: true, targets: { ip_priority: true, source_ips: ["192.168.1.5"] } };
  const first = { id: "tor", name: "Tor", enabled: true, targets: { ip_priority: true } };
  assert.equal(readsFeed([handled], [kids], false), false);
  assert.equal(readsFeed([handled], [lan], false), false);
  assert.equal(readsFeed([handled], [kids, first], false), true);
});

void test("the Discovery re-run waits for the connection log replay while the popup reads it", () => {
  const handled = { kind: "handled" as const, set: "Home", setId: "1", addable: true };
  const none = { kind: "none" as const, set: "", addable: true };
  assert.equal(offersRerun(handled, "handled", true, true, false), false);
  assert.equal(offersRerun(handled, "handled", true, true, true), true);
  assert.equal(offersRerun(handled, "handled", true, false, false), true);
  assert.equal(offersRerun(handled, "scoped", true, true, true), true);
  assert.equal(offersRerun(handled, "listed", true, false, false), true);
  assert.equal(offersRerun(handled, "address", true, true, true), false);
  assert.equal(offersRerun(handled, "handled", false, false, true), false);
  assert.equal(offersRerun(none, "none", true, false, true), false);
  assert.equal(offersRerun(null, undefined, true, false, true), false);
});

void test("Turn on waits for the connection log replay while the popup reads it", () => {
  assert.equal(offersTurnOn("disabled", true, true, false), false);
  assert.equal(offersTurnOn("disabled", true, true, true), true);
  assert.equal(offersTurnOn("disabled", true, false, false), true);
  assert.equal(offersTurnOn("disabled", false, false, true), false);
  assert.equal(offersTurnOn("address", true, true, true), false);
  assert.equal(offersTurnOn("listed", true, false, true), false);
  assert.equal(offersTurnOn(undefined, true, false, true), false);
});

void test("a set that lists the host outranks a turned-off one when no set handles it", () => {
  const off = match({ domain: "m.test", set_name: "Stun", enabled: false });
  const on = match({ domain: "m.test", set_name: "Gpt", relation: "covered" });
  assert.deepEqual(verdict("m.test", [off, on]), { kind: "listed", set: "Gpt", setId: "Gpt", addable: true });
  assert.deepEqual(verdict("m.test", [on, off]), { kind: "listed", set: "Gpt", setId: "Gpt", addable: true });
  assert.deepEqual(verdict("m.test", [off]), { kind: "disabled", set: "Stun", setId: "Stun", addable: true });
});

void test("a page counts as unseen until a load of it was recorded", () => {
  const url = "https://example.net/a";
  assert.equal(unseen(undefined, url), true);
  assert.equal(unseen(newTab("", 1), url), true);
  assert.equal(unseen(newTab(url, 1), url), false);
  assert.equal(unseen(undefined, "about:blank"), false);
  assert.equal(unseen(undefined, "chrome://newtab/"), false);
  assert.equal(unseen(undefined, ""), false);
});

void test("a check with no answer yet is undecided while the page loads and an error once the load has ended", () => {
  const row = { fail: 0, ok: 0, waiting: false, answer: 0 };
  const silent = [{ ...row, waiting: true }];
  const loaded = [{ ...row, ok: 4 }];
  const failed = [{ ...row, ok: 4, fail: 1 }];
  const refused = [{ ...row, ok: 1, answer: 403 }];
  assert.equal(checkStatus(silent, true), "neutral");
  assert.equal(checkStatus(silent, false), "error");
  assert.equal(checkStatus(loaded, true), "neutral");
  assert.equal(checkStatus(loaded, false), "ok");
  assert.equal(checkStatus(failed, true), "error");
  assert.equal(checkStatus(failed, false), "error");
  assert.equal(checkStatus(refused, true), "warning");
  assert.equal(checkStatus(refused, false), "warning");
  assert.equal(checkStatus([row], false), "neutral");
  assert.equal(checkStatus([...loaded, row], false), "neutral");
  assert.equal(troubled(silent), true);
  assert.equal(troubled(failed), true);
  assert.equal(troubled(loaded), false);
  assert.equal(troubled(refused), false);
});
