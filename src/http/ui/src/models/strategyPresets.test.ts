import { test } from "node:test";
import assert from "node:assert/strict";
import type { B4SetConfig } from "./config";
import { createDefaultSet } from "./defaults";
import { STRATEGY_PRESETS, presetOf, withTcpStrategy } from "./strategyPresets";

const presetSet = (key: string) => STRATEGY_PRESETS.find((preset) => preset.key === key)!.set;

const tuned = (): B4SetConfig => {
  const set = createDefaultSet(0);
  set.targets.sni_domains = ["example.org"];
  set.tcp.dport_filter = "443,8443";
  set.tcp.rst_protection = { enabled: true, ttl_tolerance: 3 };
  set.tcp.drop_sack = true;
  set.udp.mode = "reject";
  set.fragmentation.strategy = "hybrid";
  set.faking.ttl = 3;
  return set;
};

void test("a new set starts as the first preset", () => {
  assert.equal(presetOf(createDefaultSet(0)), STRATEGY_PRESETS[0].key);
});

void test("every preset is recognized after it is applied, so no two are the same", () => {
  for (const { key, set } of STRATEGY_PRESETS) assert.equal(presetOf(withTcpStrategy(tuned(), set)), key);
});

void test("a preset replaces the TCP techniques and keeps the rest of the set", () => {
  const before = tuned();
  const after = withTcpStrategy(before, presetSet("oneByte"));
  assert.equal(after.fragmentation.strategy, "none");
  assert.equal(after.faking.custom_payload, "\u0016");
  assert.equal(after.tcp.drop_sack, false);
  assert.equal(after.tcp.dport_filter, "443,8443");
  assert.equal(after.tcp.rst_protection?.enabled, true);
  assert.equal(after.faking.ttl, 3);
  assert.deepEqual(after.targets, before.targets);
  assert.deepEqual(after.udp, before.udp);
  assert.deepEqual(before, { ...tuned(), id: before.id });
});

void test("settings that fit no preset come back unchanged", () => {
  const own = tuned();
  assert.equal(presetOf(own), undefined);
  const back = withTcpStrategy(withTcpStrategy(own, presetSet("reversed")), own);
  assert.deepEqual(back, own);
});

void test("the window of a set that reuses warmed connections stays", () => {
  const set = tuned();
  set.tcp.wssize = { ...set.tcp.wssize!, enabled: true, window: 5 };
  set.tcp.wssize_reuse = { ...set.tcp.wssize_reuse!, enabled: true };
  assert.equal(withTcpStrategy(set, STRATEGY_PRESETS[0].set).tcp.wssize?.window, 5);
});
