import { test } from "node:test";
import assert from "node:assert/strict";
import { aside, changedSet, inScope, keptKey, returned, Undo, undoRequest } from "./undo.ts";

void test("returned keeps only the names whose set is still in b4", () => {
  const moved = [
    { domain: "a.example", set_name: "Old", set_id: "old" },
    { domain: "b.example", set_name: "Gone", set_id: "gone" },
    { domain: "c.example", set_name: "No id" },
  ];
  assert.deepEqual(returned(moved, new Set(["old", "other"])), [moved[0]]);
  assert.deepEqual(returned(undefined, new Set(["old"])), []);
});

void test("undoRequest deletes a created set only at the revision it was created with, and gives the moved names back", () => {
  const moved = [{ domain: "a.example", set_name: "Old", set_id: "old" }];
  const created: Undo = { kind: "delete", id: "new", name: "New", revision: "r1", moved };
  assert.deepEqual(undoRequest(created, { new: "r1" }), {
    path: "/api/sets/batch-delete",
    body: { ids: ["new"], restore: moved },
  });
  assert.equal(undoRequest(created, { new: "r2" }), null);
  assert.equal(undoRequest(created), null);
  assert.equal(undoRequest({ ...created, revision: undefined }, { new: "r1" }), null);
});

void test("undoRequest deletes every set of a group in one request, or none when one of them changed", () => {
  const moved = [{ domain: "a.example", set_name: "Old", set_id: "old" }];
  const sets = [
    { id: "one", name: "One", revision: "r1" },
    { id: "two", name: "Two", revision: "r2" },
  ];
  const group: Undo = { kind: "delete", id: "one", name: "Trio", revision: "r1", moved, sets };
  assert.deepEqual(undoRequest(group, { one: "r1", two: "r2" }), {
    path: "/api/sets/batch-delete",
    body: { ids: ["one", "two"], restore: moved },
  });
  assert.equal(undoRequest(group, { one: "r1", two: "r3" }), null);
  assert.equal(changedSet(group, { one: "r1", two: "r3" })?.name, "Two");
  assert.equal(changedSet(group, { one: "r1" })?.name, "Two");
  assert.equal(changedSet(group, { one: "r1", two: "r2" }), undefined);
  assert.equal(changedSet({ kind: "off", id: "s", name: "S" }, {}), undefined);
});

void test("undoRequest turns a set off again whatever its revision", () => {
  assert.deepEqual(undoRequest({ kind: "off", id: "s", name: "S" }), {
    path: "/api/sets/batch-set-enabled",
    body: { ids: ["s"], enabled: false },
  });
  assert.equal(keptKey(7), "kept:7");
});

void test("a kept card belongs to the b4 profile, its address and the page it was made on", () => {
  const kept = { page: "example.org", address: "http://192.168.1.1:7000", profile: "home" };
  assert.equal(inScope(kept, "http://192.168.1.1:7000", "example.org", "home"), true);
  assert.equal(inScope(kept, "http://192.168.2.1:7000", "example.org", "home"), false);
  assert.equal(inScope(kept, "http://192.168.1.1:7000", "example.com", "home"), false);
  assert.equal(inScope({ page: "example.org" }, "http://192.168.1.1:7000", "example.org", "home"), false);
});

void test("a kept card does not cross to another profile at the same address", () => {
  const kept = { page: "example.org", address: "http://192.168.1.1:7000", profile: "home" };
  assert.equal(inScope(kept, "http://192.168.1.1:7000", "example.org", "office"), false);
  assert.equal(inScope({ ...kept, profile: undefined }, "http://192.168.1.1:7000", "example.org", "office"), false);
});

void test("a kept card made under another profile on the same page is set aside, not dropped", () => {
  const kept = { page: "example.org", address: "http://192.168.1.1:7000", profile: "second" };
  assert.equal(aside(kept, "example.org", "first"), true);
  const elsewhere = { ...kept, address: "http://10.0.0.1:7000" };
  assert.equal(aside(elsewhere, "example.org", "first"), true);
  assert.equal(aside(kept, "example.com", "first"), false);
  assert.equal(aside(kept, "example.org", "second"), false);
});
