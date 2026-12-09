import { test } from "node:test";
import assert from "node:assert/strict";
import type { TargetsConfig } from "../models/config";
import { declaresIpTargets, mssClampIpScope, setsHoldingAddress } from "./targets";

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

void test("setsHoldingAddress finds the sets whose own addresses or ASNs cover an address", () => {
  const sets = [
    { id: "exact", targets: targets({ ip: ["203.0.113.7"] }) },
    { id: "subnet", targets: targets({ ip: ["203.0.113.0/24"] }) },
    { id: "other", targets: targets({ ip: ["198.51.100.0/24", "2001:db8::/32"] }) },
    { id: "asn", targets: targets({ asns: ["AS13335"] }) },
    { id: "collected", targets: targets({ use_collected_ips: true }) },
    { id: "geoip", targets: targets({ geoip_categories: ["ru"] }) },
  ];
  const ids = (ip: string, asn?: string) => setsHoldingAddress(sets, ip, asn).map((s) => s.id);
  assert.deepEqual(ids("203.0.113.7"), ["exact", "subnet"]);
  assert.deepEqual(ids("203.0.113.8"), ["subnet"]);
  assert.deepEqual(ids("2001:db8::1"), ["other"]);
  assert.deepEqual(ids("192.0.2.1", "13335"), ["asn"]);
  assert.deepEqual(ids("192.0.2.1"), []);
  assert.deepEqual(setsHoldingAddress([{ targets: {} }], "203.0.113.7"), []);
});
