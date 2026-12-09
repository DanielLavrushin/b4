import { test } from "node:test";
import assert from "node:assert/strict";
import type { TargetsConfig } from "../models/config";
import { addressHolders, declaresIpTargets, mssClampIpScope } from "./targets";

const targets = (over: Partial<TargetsConfig> = {}): TargetsConfig => ({
  sni_domains: [],
  ip: [],
  geosite_categories: [],
  geoip_categories: [],
  asns: [],
  ...over,
});

const ipCases: [string, TargetsConfig, boolean][] = [
  ["no targets", targets(), false],
  ["Use collected IPs alone", targets({ use_collected_ips: true }), true],
  ["an address", targets({ ip: ["203.0.113.0/24"] }), true],
  ["a GeoIP category", targets({ geoip_categories: ["ru"] }), true],
  ["an ASN", targets({ asns: ["13335"] }), true],
  ["a domain", targets({ sni_domains: ["example.com"] }), false],
  ["a GeoSite category", targets({ geosite_categories: ["youtube"] }), false],
  ["a source device", targets({ source_devices: ["aa:bb:cc:dd:ee:ff"] }), false],
  ["Use collected IPs off", targets({ use_collected_ips: false }), false],
];

void test("declaresIpTargets counts Use collected IPs as an IP target, as Go DeclaresIPTargets does", () => {
  for (const [name, set, want] of ipCases) {
    assert.equal(declaresIpTargets(set), want, name);
  }
});

void test("mssClampIpScope counts Use collected IPs as an MSS clamp scope, as Go validation does", () => {
  for (const [name, set, want] of ipCases) {
    assert.equal(mssClampIpScope(set), want, name);
  }
});

void test("mssClampIpScope counts listed source IPs as an MSS clamp scope, as Go validation does", () => {
  assert.equal(mssClampIpScope(targets({ source_ips: ["192.168.88.0/24"] })), true);
  assert.equal(mssClampIpScope(targets({ source_ips: [" "] })), false);
  assert.equal(declaresIpTargets(targets({ source_ips: ["192.168.88.0/24"] })), false);
});

void test("missing target lists count as empty", () => {
  assert.equal(declaresIpTargets(undefined), false);
  assert.equal(declaresIpTargets({}), false);
  assert.equal(mssClampIpScope({ use_collected_ips: true }), true);
});

void test("addressHolders finds the enabled sets whose own addresses or ASNs cover an address", () => {
  const sets = [
    { id: "exact", enabled: true, targets: targets({ ip: ["203.0.113.7"] }) },
    { id: "subnet", enabled: true, targets: targets({ ip: ["203.0.113.0/24", "not an address"] }) },
    { id: "other", enabled: true, targets: targets({ ip: ["198.51.100.0/24", "2001:db8::/32"] }) },
    { id: "asn", enabled: true, targets: targets({ asns: ["AS13335"] }) },
    { id: "collected", enabled: true, targets: targets({ use_collected_ips: true }) },
    { id: "geoip", enabled: true, targets: targets({ geoip_categories: ["ru"] }) },
    { id: "disabled", enabled: false, targets: targets({ ip: ["203.0.113.0/24"], asns: ["13335"] }) },
  ];
  const holders = addressHolders(sets);
  const ids = (ip: string, asn?: string) => holders(ip, asn).map((s) => s.id);
  assert.deepEqual(ids("203.0.113.7"), ["exact", "subnet"]);
  assert.deepEqual(ids("203.0.113.8"), ["subnet"]);
  assert.deepEqual(ids("2001:db8::1"), ["other"]);
  assert.deepEqual(ids("192.0.2.1", "13335"), ["asn"]);
  assert.deepEqual(ids("192.0.2.1"), []);
  assert.deepEqual(addressHolders([{ enabled: true, targets: {} }])("203.0.113.7"), []);
});

void test("addressHolders answers a full collected pool against thousands of set entries in well under a second", () => {
  const sets = Array.from({ length: 10 }, (_, s) => ({
    enabled: true,
    targets: targets({ ip: Array.from({ length: 200 }, (_, i) => `10.${s}.${i}.0/24`) }),
  }));
  const started = performance.now();
  const holders = addressHolders(sets);
  for (let i = 0; i < 1024; i++) holders(`203.0.${i >> 8}.${i & 255}`);
  assert.ok(performance.now() - started < 1000, `took ${Math.round(performance.now() - started)} ms`);
});
