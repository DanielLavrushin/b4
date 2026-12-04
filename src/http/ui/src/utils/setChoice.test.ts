import { test } from "node:test";
import assert from "node:assert/strict";
import { missingSetChoice } from "./setChoice";

const sets = [{ id: "a" }, { id: "b" }];

void test("a chosen set that no longer exists keeps an option of its own", () => {
  assert.deepEqual(missingSetChoice("gone", sets, "Set no longer exists"), [
    { value: "gone", label: "Set no longer exists" },
  ]);
});

void test("an existing choice or no choice adds no option", () => {
  assert.deepEqual(missingSetChoice("a", sets, "x"), []);
  assert.deepEqual(missingSetChoice("", sets, "x"), []);
});
