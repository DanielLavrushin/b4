import { test } from "node:test";
import assert from "node:assert/strict";
import { comboSegmentCount } from "./comboSegments";

void test("SNI Split makes two cuts, every other split one", () => {
  const count = (first: boolean, ext: boolean, sni: boolean) =>
    comboSegmentCount({ first_byte_split: first, extension_split: ext }, sni);
  assert.equal(count(true, false, false), 2);
  assert.equal(count(true, true, false), 3);
  assert.equal(count(false, false, true), 3);
  assert.equal(count(false, true, true), 4);
  assert.equal(count(true, true, true), 5);
});
