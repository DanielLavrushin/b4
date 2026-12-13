import { test } from "node:test";
import assert from "node:assert/strict";
import { newTab, record } from "./hosts.ts";
import {
  asnText,
  connectionAddress,
  hostsToAsk,
  MAX_FEED_HOSTS,
  mergeAddresses,
  placeText,
  remember,
  rememberSet,
  splitHostPort,
} from "./net.ts";

const line = (domain: string, destination: string, protocol = "TCP") =>
  `2026/12/07 10:00:00.000000,${protocol},,${domain},192.168.1.20:51000,,${destination},aa:bb:cc:dd:ee:ff,1.3`;

void test("splitHostPort reads IPv4 and bracketed IPv6 destinations", () => {
  assert.deepEqual(splitHostPort("104.16.1.2:443"), { ip: "104.16.1.2", port: "443" });
  assert.deepEqual(splitHostPort("[2606:4700::6810:102]:443"), { ip: "2606:4700::6810:102", port: "443" });
  assert.equal(splitHostPort("2606:4700::6810:102"), null);
  assert.equal(splitHostPort(""), null);
});

void test("connectionAddress takes the name and destination of a b4 connection line", () => {
  assert.deepEqual(connectionAddress(line("Rr1---sn-a.googlevideo.com.", "173.194.1.2:443")), {
    host: "rr1---sn-a.googlevideo.com",
    ip: "173.194.1.2",
  });
  assert.deepEqual(connectionAddress(`${line("x.test", "[2001:db8::1]:443", "UDP")},quic`), {
    host: "x.test",
    ip: "2001:db8::1",
  });
});

void test("connectionAddress skips DNS lines, lines without a name and short lines", () => {
  assert.equal(connectionAddress(line("x.test", "192.168.1.1:53", "UDP")), null);
  assert.equal(connectionAddress(line("", "1.2.3.4:443")), null);
  assert.equal(connectionAddress("2026/12/07,TCP,,x.test"), null);
});

void test("remember keeps each host's destinations newest first, once each", () => {
  const known = new Map<string, string[]>();
  const lines = [
    line("a.test", "1.1.1.1:443"),
    line("b.test", "2.2.2.2:443"),
    line("a.test", "1.1.1.2:443"),
    line("a.test", "1.1.1.2:443"),
    line("a.test", "192.168.1.1:53", "UDP"),
  ];
  assert.deepEqual(
    lines.map((l) => remember(known, l)),
    [true, true, true, false, false],
  );
  assert.deepEqual(Object.fromEntries(known), { "a.test": ["1.1.1.2", "1.1.1.1"], "b.test": ["2.2.2.2"] });
  assert.equal(remember(known, line("a.test", "1.1.1.1:443")), true);
  assert.deepEqual(known.get("a.test"), ["1.1.1.1", "1.1.1.2"]);
});

void test("remember keeps at most four addresses per host", () => {
  const known = new Map<string, string[]>();
  for (let i = 0; i < 6; i++) remember(known, line("a.test", `10.0.0.${i}:443`));
  assert.deepEqual(known.get("a.test"), ["10.0.0.5", "10.0.0.4", "10.0.0.3", "10.0.0.2"]);
});

void test("record keeps the browser's address of a host, newest first and once each", () => {
  const tab = newTab("https://a.test/");
  record(tab, "https://a.test/1", undefined, 1, false, "1.1.1.1");
  record(tab, "https://a.test/2", undefined, 2, false, "1.1.1.2");
  record(tab, "https://a.test/3", undefined, 3, false, "1.1.1.1");
  record(tab, "https://a.test/4", "net::ERR_CONNECTION_RESET", 4);
  record(tab, "https://a.test/5", "net::ERR_ABORTED", 5, false, "9.9.9.9");
  assert.deepEqual(tab.hosts["a.test"].ips, ["1.1.1.2", "1.1.1.1"]);
  assert.equal(tab.hosts["a.test"].fail, 1);
});

void test("mergeAddresses joins the lists without repeats", () => {
  assert.deepEqual(mergeAddresses(["1.1.1.1"], undefined, ["1.1.1.1", "2.2.2.2"]), ["1.1.1.1", "2.2.2.2"]);
});

void test("hostsToAsk asks again for a host whose section was closed and reopened", () => {
  const asked = new Set<string>();
  assert.deepEqual(hostsToAsk(asked, ["a.example.com", "b.example.com"]), ["a.example.com", "b.example.com"]);
  assert.deepEqual(hostsToAsk(asked, ["a.example.com", "b.example.com"]), []);
  assert.deepEqual(hostsToAsk(asked, ["a.example.com"]), []);
  assert.deepEqual(hostsToAsk(asked, ["a.example.com", "b.example.com"]), ["b.example.com"]);
});

void test("asnText shows every origin and the prefix", () => {
  assert.equal(
    asnText({ ip: "104.16.1.2", prefix: "104.16.0.0/13", asns: [{ id: "13335", name: "CLOUDFLARENET" }] }),
    "AS13335 CLOUDFLARENET · 104.16.0.0/13",
  );
  assert.equal(
    asnText({ ip: "1.2.3.4", prefix: "", asns: [{ id: "1", name: "" }, { id: "2", name: "TWO" }] }),
    "AS1, AS2 TWO",
  );
  assert.equal(asnText({ ip: "10.0.0.1", prefix: "", asns: [] }), "");
});

void test("asnText does not repeat an AS number the name already starts with", () => {
  assert.equal(
    asnText({ ip: "8.6.112.0", prefix: "8.6.112.0/24", asns: [{ id: "13335", name: "AS13335 Cloudflare, Inc." }] }),
    "AS13335 Cloudflare, Inc. · 8.6.112.0/24",
  );
  assert.equal(
    asnText({ ip: "1.2.3.4", prefix: "", asns: [{ id: "1", name: "AS10 Other" }] }),
    "AS1 AS10 Other",
  );
});

void test("placeText joins the IPInfo place and host name", () => {
  assert.equal(
    placeText({ city: "Frankfurt am Main", region: "Hesse", country: "DE", hostname: "edge.example.net" }),
    "Frankfurt am Main, Hesse, DE · edge.example.net",
  );
  assert.equal(placeText({ country: "NL" }), "NL");
  assert.equal(placeText({}), "");
});

void test("rememberSet keeps the set that took a host's latest connection by address alone", () => {
  const flow = (host: string, byName: string, byAddress: string, destination = "172.66.157.237:443") =>
    `2026/12/13 17:26:32.462208,TCP,${byName},${host},10.0.2.100:53764,${byAddress},${destination},,1.3`;
  const sets = new Map<string, string>();
  assert.equal(rememberSet(sets, flow("", "", "ByAddr")), false);
  assert.equal(rememberSet(sets, flow("Example.org.", "", "ByAddr")), true);
  assert.equal(rememberSet(sets, flow("example.org", "", "ByAddr")), false);
  assert.equal(sets.get("example.org"), "ByAddr");
  assert.equal(rememberSet(sets, flow("example.org", "", "", "192.168.1.1:53")), false);
  assert.equal(sets.get("example.org"), "ByAddr");
  assert.equal(rememberSet(sets, flow("named.test", "ByName", "")), false);
  assert.equal(sets.has("named.test"), false);
  assert.equal(rememberSet(sets, flow("example.org", "", "")), true);
  assert.equal(sets.has("example.org"), false);
  assert.equal(rememberSet(sets, flow("example.org", "ByName", "ByAddr")), false);
  assert.equal(sets.has("example.org"), false);
});

void test("the feed's maps keep the hosts seen last and drop the oldest past the limit", () => {
  const line = (host: string, set = "S") => `2026/12/13 17:26:32.4,TCP,,${host},10.0.2.100:5,${set},203.0.113.7:443,,1.3`;
  const sets = new Map<string, string>();
  const known = new Map<string, string[]>();
  for (let i = 0; i <= MAX_FEED_HOSTS; i++) {
    if (i === MAX_FEED_HOSTS) {
      rememberSet(sets, line("h0.test", "Other"));
      remember(known, line("h0.test").replace("203.0.113.7", "203.0.113.8"));
    }
    rememberSet(sets, line(`h${i}.test`));
    remember(known, line(`h${i}.test`));
  }
  assert.equal(sets.size, MAX_FEED_HOSTS);
  assert.equal(known.size, MAX_FEED_HOSTS);
  assert.equal(sets.get("h0.test"), "Other");
  assert.deepEqual(known.get("h0.test"), ["203.0.113.8", "203.0.113.7"]);
  assert.equal(sets.has("h1.test"), false);
  assert.equal(known.has("h1.test"), false);
  assert.equal(sets.get(`h${MAX_FEED_HOSTS}.test`), "S");
});

void test("a host seen again with the same value outlives the hosts seen once before it", () => {
  const line = (host: string) => `2026/12/13 17:26:32.4,TCP,,${host},10.0.2.100:5,S,203.0.113.7:443,,1.3`;
  const sets = new Map<string, string>();
  const known = new Map<string, string[]>();
  rememberSet(sets, line("busy.test"));
  remember(known, line("busy.test"));
  for (let i = 0; i < MAX_FEED_HOSTS; i++) {
    assert.equal(rememberSet(sets, line("busy.test")), false);
    assert.equal(remember(known, line("busy.test")), false);
    rememberSet(sets, line(`h${i}.test`));
    remember(known, line(`h${i}.test`));
  }
  assert.equal(sets.get("busy.test"), "S");
  assert.deepEqual(known.get("busy.test"), ["203.0.113.7"]);
  assert.equal(sets.has("h0.test"), false);
  assert.equal(known.has("h0.test"), false);
  assert.equal(sets.size, MAX_FEED_HOSTS);
});
