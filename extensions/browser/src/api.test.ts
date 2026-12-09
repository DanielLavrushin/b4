import { test } from "node:test";
import assert from "node:assert/strict";
import { blocks, hubOffer, hubSearch, HubSet, switchable, unhide } from "./api.ts";

void test("blocks is true only for a set whose routing is on in block mode", () => {
  const set = { id: "1", name: "s", enabled: true };
  assert.equal(blocks({ ...set, routing: { enabled: true, mode: "block" } }), true);
  assert.equal(blocks({ ...set, routing: { enabled: false, mode: "block" } }), false);
  assert.equal(blocks({ ...set, routing: { enabled: true, mode: "route" } }), false);
  assert.equal(blocks(set), false);
});

void test("switchable finds the turned-off set by id and leaves out one that would block", () => {
  const off = [
    { id: "a", name: "plain", enabled: false },
    { id: "b", name: "blocker", enabled: false, routing: { enabled: true, mode: "block" } },
    { id: "c", name: "routed", enabled: false, routing: { enabled: true, mode: "route" } },
  ];
  assert.equal(switchable(off, "a")?.name, "plain");
  assert.equal(switchable(off, "b"), undefined);
  assert.equal(switchable(off, "c")?.name, "routed");
  assert.equal(switchable(off, "x"), undefined);
  assert.equal(switchable(off), undefined);
});

void test("hubOffer takes the first community set that is not applied and does no routing", () => {
  const sets = [
    { id: "a", title: "applied", applied: { set_id: "x" } },
    { id: "b", title: "blocker", set: { routing: { enabled: true } }, applied: null },
    { id: "c", title: "first", set: { routing: { enabled: false } }, applied: null },
    { id: "d", title: "second" },
  ];
  assert.equal(hubOffer(sets)?.id, "c");
  assert.equal(hubOffer(sets.slice(0, 2)), undefined);
  assert.equal(hubOffer(null), undefined);
});

void test("unhide takes the site out of the list as stored at that moment", async () => {
  const stored: Record<string, unknown> = { hidden: ["a.example", "b.example"] };
  const local = {
    get: (key: string) => Promise.resolve({ [key]: stored[key] }),
    set: (items: Record<string, unknown>) => Promise.resolve(void Object.assign(stored, items)),
  };
  Object.assign(globalThis, { chrome: { storage: { local } } });
  await unhide("a.example");
  assert.deepEqual(stored.hidden, ["b.example"]);
  stored.hidden = ["b.example", "c.example"];
  await unhide("b.example");
  assert.deepEqual(stored.hidden, ["c.example"]);
  delete stored.hidden;
  await unhide("c.example");
  assert.deepEqual(stored.hidden, []);
});

void test("hubSearch asks for the whole list when none of the first sets can be offered", async () => {
  const routed = (id: string): HubSet => ({ id, title: id, set: { routing: { enabled: true } } });
  const plain: HubSet = { id: "plain", title: "Plain" };
  const five = ["a", "b", "c", "d", "e"].map(routed);
  const search = async (sets: HubSet[]) => {
    const limits: number[] = [];
    const ask = (limit: number) => {
      limits.push(limit);
      return Promise.resolve({ sets: sets.slice(0, limit), total: sets.length });
    };
    return { found: await hubSearch(ask, 5), limits };
  };
  assert.deepEqual(await search([...five, plain]), { found: { offer: plain, more: 5 }, limits: [5, 6] });
  assert.deepEqual(await search([...five, routed("f")]), { found: { offer: undefined, more: 5 }, limits: [5, 6] });
  assert.deepEqual(await search([plain, ...five]), { found: { offer: plain, more: 5 }, limits: [5] });
  assert.deepEqual(await search(five.slice(0, 2)), { found: { offer: undefined, more: 1 }, limits: [5] });
  assert.equal(await hubSearch(() => Promise.resolve(null), 5), null);
});
