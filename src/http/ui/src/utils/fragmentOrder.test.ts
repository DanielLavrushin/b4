import { test } from "node:test";
import assert from "node:assert/strict";
import type { B4SetConfig, FragmentationStrategy, FragmentOrder, UdpMode } from "../models/config";
import { createDefaultSet } from "../models/defaults";
import { projectionToSet } from "../models/hub";
import { createSetFromTemplate } from "../models/setTemplate";
import {
  impliedFragmentOrder,
  sparseFragmentOrders,
  withImpliedFragmentOrders,
} from "./fragmentOrder";
import { exportSetJson } from "./setExport";

(import.meta as unknown as { env: Record<string, string> }).env = {
  VITE_APP_VERSION: "test",
};

type Obj = Record<string, unknown>;

const orders = (set: Obj) => {
  const filled = withImpliedFragmentOrders(set) as {
    udp: { fragment_order: string };
    dns: { fragment_order: string };
  };
  return [filled.udp.fragment_order, filled.dns.fragment_order];
};

void test("the implied order matches the truth table of the Go side", () => {
  assert.equal(impliedFragmentOrder(true, true), "start_first");
  assert.equal(impliedFragmentOrder(true, false), "end_first");
  assert.equal(impliedFragmentOrder(false, true), "start_first");
  assert.equal(impliedFragmentOrder(false, false), "start_first");
});

void test("a set without a fragment order gets the order it sent before", () => {
  const cases: [string, Obj, string, string][] = [
    ["defaults", {}, "start_first", "start_first"],
    ["reverse off, fake by default", { fragmentation: { reverse_order: false } }, "end_first", "start_first"],
    ["reverse off, fake", { fragmentation: { reverse_order: false }, udp: { mode: "fake" } }, "end_first", "start_first"],
    ["reverse off, empty mode", { fragmentation: { reverse_order: false }, udp: { mode: "" } }, "end_first", "start_first"],
    ["reverse off, unknown mode", { fragmentation: { reverse_order: false }, udp: { mode: "bogus" } }, "end_first", "start_first"],
    ["reverse off, udp off", { fragmentation: { reverse_order: false }, udp: { mode: "off" } }, "start_first", "start_first"],
    ["reverse off, drop", { fragmentation: { reverse_order: false }, udp: { mode: "drop" } }, "start_first", "start_first"],
    [
      "reverse off, fragmented DNS",
      { fragmentation: { reverse_order: false }, udp: { mode: "off" }, dns: { fragment_query: true } },
      "start_first",
      "end_first",
    ],
    ["reverse on, fragmented DNS", { fragmentation: { reverse_order: true }, dns: { fragment_query: true } }, "start_first", "start_first"],
    [
      "empty strings",
      { fragmentation: { reverse_order: false }, udp: { fragment_order: "" }, dns: { fragment_query: true, fragment_order: "" } },
      "end_first",
      "end_first",
    ],
    [
      "explicit start",
      {
        fragmentation: { reverse_order: false },
        udp: { fragment_order: "start_first" },
        dns: { fragment_query: true, fragment_order: "start_first" },
      },
      "start_first",
      "start_first",
    ],
    ["explicit end", { udp: { fragment_order: "end_first" }, dns: { fragment_order: "end_first" } }, "end_first", "end_first"],
  ];
  for (const [name, set, udp, dns] of cases) assert.deepEqual(orders(set), [udp, dns], name);
});

void test("the fill leaves the raw set and its other fields alone", () => {
  const raw = { name: "a", udp: { mode: "fake", fake_len: 64 }, fragmentation: { reverse_order: false } };
  const before = structuredClone(raw);
  const filled = withImpliedFragmentOrders(raw);
  assert.deepEqual(raw, before);
  assert.deepEqual(filled.udp, { mode: "fake", fake_len: 64, fragment_order: "end_first" });
  assert.deepEqual(filled.fragmentation, { reverse_order: false });
});

void test("every merge onto the defaults keeps the order an old sparse set sent", () => {
  const old = { fragmentation: { reverse_order: false }, dns: { enabled: true, fragment_query: true } };
  const hub = projectionToSet(structuredClone(old), "t");
  assert.equal(hub.udp.fragment_order, "end_first");
  assert.equal(hub.dns.fragment_order, "end_first");
  const fromTemplate = createSetFromTemplate(0, structuredClone(old));
  assert.equal(fromTemplate.udp.fragment_order, "end_first");
  assert.equal(fromTemplate.dns.fragment_order, "end_first");
  assert.equal(createSetFromTemplate(0, {}).udp.fragment_order, "start_first");
  assert.equal(projectionToSet({}, "t").udp.fragment_order, "start_first");
});

const orderSet = (
  strategy: FragmentationStrategy,
  reverse: boolean,
  mode: UdpMode,
  dnsOn: boolean,
  query: boolean,
  udpOrder: FragmentOrder,
  dnsOrder: FragmentOrder,
): B4SetConfig => {
  const set = createDefaultSet(0);
  set.fragmentation = { ...set.fragmentation, strategy, reverse_order: reverse };
  set.udp = { ...set.udp, mode, fragment_order: udpOrder };
  set.dns = { ...set.dns, enabled: dnsOn, target_dns: dnsOn ? "9.9.9.9" : "", fragment_query: query, fragment_order: dnsOrder };
  return set;
};

const exported = (set: B4SetConfig) => JSON.parse(exportSetJson(set)) as Obj & { udp?: Obj; dns?: Obj; fragmentation?: Obj };

void test("an export leaves out an order the receiver would infer and writes any other", () => {
  const oldShape = exported(orderSet("combo", false, "fake", false, false, "end_first", "start_first"));
  assert.equal(oldShape.udp, undefined);
  assert.deepEqual(oldShape.fragmentation, { reverse_order: false });

  const decoupled = exported(orderSet("combo", false, "fake", true, true, "start_first", "start_first"));
  assert.equal(decoupled.udp?.fragment_order, "start_first");
  assert.equal(decoupled.dns?.fragment_order, "start_first");

  const dnsOff = exported(orderSet("combo", false, "fake", false, true, "end_first", "end_first"));
  assert.equal(dnsOff.dns?.fragment_order, undefined);
});

void test("a set without a TCP strategy exports the QUIC order it really sends", () => {
  const out = exported(orderSet("none", false, "fake", false, false, "end_first", "start_first"));
  assert.deepEqual(out.fragmentation, { strategy: "none" });
  assert.deepEqual(out.udp, { fragment_order: "end_first" });
});

void test("every order survives an export and an import", () => {
  const bools = [false, true];
  const values: FragmentOrder[] = ["start_first", "end_first"];
  for (const strategy of ["combo", "none"] as FragmentationStrategy[])
    for (const reverse of bools)
      for (const mode of ["fake", "off"] as UdpMode[])
        for (const dnsOn of bools)
          for (const query of bools)
            for (const udpOrder of values)
              for (const dnsOrder of values) {
                const set = orderSet(strategy, reverse, mode, dnsOn, query, udpOrder, dnsOrder);
                const back = projectionToSet(exported(set), "t");
                const name = JSON.stringify({ strategy, reverse, mode, dnsOn, query, udpOrder, dnsOrder });
                assert.equal(back.udp.fragment_order, udpOrder, name);
                assert.equal(back.dns.fragment_order, dnsOn ? dnsOrder : "start_first", name);
              }
});

void test("the encode rule drops an empty block it emptied and keeps the rest of it", () => {
  const full = { fragmentation: { reverse_order: false }, udp: { mode: "fake", fragment_order: "end_first" }, dns: { fragment_order: "start_first" } };
  const sparse: Obj = { udp: { fragment_order: "end_first" }, dns: { strict: true, fragment_order: "start_first" } };
  sparseFragmentOrders(sparse, full);
  assert.deepEqual(sparse, { dns: { strict: true } });
});
