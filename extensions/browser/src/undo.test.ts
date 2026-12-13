import { test } from "node:test";
import assert from "node:assert/strict";
import { keptKey, returned, Undo, undoRequest } from "./undo.ts";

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
  assert.deepEqual(undoRequest(created, "r1"), {
    path: "/api/sets/batch-delete",
    body: { ids: ["new"], restore: moved },
  });
  assert.equal(undoRequest(created, "r2"), null);
  assert.equal(undoRequest(created), null);
  assert.equal(undoRequest({ ...created, revision: undefined }), null);
});

void test("undoRequest turns a set off again whatever its revision", () => {
  assert.deepEqual(undoRequest({ kind: "off", id: "s", name: "S" }), {
    path: "/api/sets/batch-set-enabled",
    body: { ids: ["s"], enabled: false },
  });
  assert.equal(keptKey(7), "kept:7");
});
