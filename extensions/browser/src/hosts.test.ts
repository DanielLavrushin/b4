import { test } from "node:test";
import assert from "node:assert/strict";
import {
  chunks,
  errorClass,
  failingSites,
  failureClass,
  hostOf,
  isCatchAll,
  newTab,
  record,
  SetDomainMatch,
  siteOf,
  sites,
  siteVerdict,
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
    { site: "youtube.com", hosts: [], fail: 0, ok: 1, errors: [] },
  );
  assert.deepEqual(failingSites(undefined), []);
});

void test("siteVerdict reports the first host no set handles, and nothing to add once every host is handled", () => {
  const group = {
    site: "googlevideo.com",
    hosts: ["a.googlevideo.com", "b.googlevideo.com"],
    fail: 2,
    ok: 0,
    errors: [],
  };
  const handlesA = match({ domain: "a.googlevideo.com", set_name: "yt", relation: "covered", handles: true });
  assert.deepEqual(siteVerdict(group, [handlesA]), { kind: "none", set: "", addable: true });
  const handlesB = { ...handlesA, domain: "b.googlevideo.com" };
  assert.deepEqual(siteVerdict(group, [handlesA, handlesB]), { kind: "handled", set: "yt", addable: false });
  const ip = { site: "10.0.0.1", hosts: ["10.0.0.1"], fail: 1, ok: 0, errors: [] };
  assert.deepEqual(siteVerdict(ip, []), { kind: "none", set: "", addable: false });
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
  assert.deepEqual(verdict("a.test", matches), { kind: "handled", set: "On", addable: false });
  assert.deepEqual(verdict("b.test", matches), { kind: "disabled", set: "Off", addable: true });
  assert.deepEqual(verdict("c.test", matches), { kind: "none", set: "", addable: true });
  assert.deepEqual(verdict("10.0.0.1", []), { kind: "none", set: "", addable: false });
});

void test("a catch-all entry names a set only when that set handles the host", () => {
  const off = match({ domain: "x.test", set_name: "all2doh", relation: "regexp", entry: "regexp:.*", enabled: false });
  assert.deepEqual(verdict("x.test", [off]), { kind: "none", set: "", addable: true });
  const named = match({ domain: "x.test", set_name: "Named", enabled: false });
  assert.deepEqual(verdict("x.test", [off, named]), { kind: "disabled", set: "Named", addable: true });
  const on = { ...off, set_name: "Everything", enabled: true, handles: true };
  assert.deepEqual(verdict("x.test", [on]), { kind: "handled", set: "Everything", addable: false });
  assert.equal(isCatchAll("regexp: ^.+$ "), true);
  assert.equal(isCatchAll("regexp:.*\\.ru$"), false);
  assert.equal(isCatchAll("example.com"), false);
});
