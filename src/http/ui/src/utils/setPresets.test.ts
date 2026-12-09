import { test } from "node:test";
import assert from "node:assert/strict";
import { presetLabel, sourceSetOf } from "./discovery";

const t = (key: string, opts?: Record<string, unknown>) =>
  opts ? `${key}:${JSON.stringify(opts)}` : key;

void test("a set's strategy is named after the set, a repeated name included", () => {
  assert.equal(
    presetLabel("set:youtube", t),
    'discovery.presetNames.set:{"name":"youtube"}',
  );
  assert.equal(
    presetLabel("set:ntc#4", t),
    'discovery.presetNames.set:{"name":"ntc#4"}',
  );
  assert.equal(
    presetLabel("set:ntc#3f2a9c1e-4b5d-4e6f-8a9b-0c1d2e3f4a5b", t),
    'discovery.presetNames.set:{"name":"ntc#3f2a9c1e"}',
  );
});

void test("the run set's strategy and the presets keep their names", () => {
  assert.equal(presetLabel("set-current", t), "discovery.presetNames.setCurrent");
  assert.equal(presetLabel("combo-pastseq", t), "combo-pastseq");
});

void test("the set a strategy came from is found by its name, or by name and ID when the name repeats", () => {
  const sets = [
    { id: "1", name: "youtube" },
    { id: "3", name: "ntc" },
    { id: "4", name: "ntc" },
  ];
  assert.equal(sourceSetOf("set:youtube", sets)?.id, "1");
  assert.equal(sourceSetOf("set:ntc#4", sets)?.id, "4");
  assert.equal(sourceSetOf("set:ntc#3", sets)?.id, "3");
});

void test("a strategy that came from no listed set finds none", () => {
  const sets = [{ id: "1", name: "youtube" }];
  assert.equal(sourceSetOf("combo-pastseq", sets), undefined);
  assert.equal(sourceSetOf("set-current", sets), undefined);
  assert.equal(sourceSetOf("set:ntc#4", sets), undefined);
});
