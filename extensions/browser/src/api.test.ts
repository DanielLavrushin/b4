import { test } from "node:test";
import assert from "node:assert/strict";
import {
  blocks,
  engineName,
  findB4,
  HubGroup,
  hubGroupOffers,
  hubOffers,
  hubSearch,
  openOffers,
  HubSet,
  isB4,
  openSetNamed,
  routes,
  scoped,
  switchable,
  unhide,
} from "./api.ts";

void test("scoped is true for a set limited to source addresses or to listed devices", () => {
  const set = { id: "s", name: "S", enabled: true };
  assert.equal(scoped(set), false);
  assert.equal(scoped({ ...set, targets: { source_ips: ["192.168.1.5"] } }), true);
  assert.equal(scoped({ ...set, targets: { source_ips: [" "] } }), false);
  assert.equal(scoped({ ...set, targets: { source_devices: ["aa:bb:cc:dd:ee:ff"] } }), true);
  assert.equal(scoped({ ...set, targets: { source_devices: ["aa:bb:cc:dd:ee:ff"], source_devices_exclude: true } }), false);
});

void test("blocks is true only for a set whose routing is on in block mode", () => {
  const set = { id: "1", name: "s", enabled: true };
  assert.equal(blocks({ ...set, routing: { enabled: true, mode: "block" } }), true);
  assert.equal(blocks({ ...set, routing: { enabled: false, mode: "block" } }), false);
  assert.equal(blocks({ ...set, routing: { enabled: true, mode: "route" } }), false);
  assert.equal(blocks(set), false);
});

void test("routes is true for a set whose routing is on in any mode but block", () => {
  const set = { id: "1", name: "s", enabled: true };
  assert.equal(routes({ ...set, routing: { enabled: true, mode: "proxy" } }), true);
  assert.equal(routes({ ...set, routing: { enabled: true } }), true);
  assert.equal(routes({ ...set, routing: { enabled: true, mode: "block" } }), false);
  assert.equal(routes({ ...set, routing: { enabled: false, mode: "interface" } }), false);
  assert.equal(routes(set), false);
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

void test("hubOffers keeps the community sets that are not applied and do no routing, in order", () => {
  const sets = [
    { id: "a", title: "applied", applied: { set_id: "x" } },
    { id: "b", title: "blocker", set: { routing: { enabled: true } }, applied: null },
    { id: "c", title: "first", set: { routing: { enabled: false } }, applied: null },
    { id: "d", title: "second" },
  ];
  assert.deepEqual(
    hubOffers(sets).map((s) => s.id),
    ["c", "d"],
  );
  assert.deepEqual(hubOffers(sets.slice(0, 2)), []);
  assert.deepEqual(hubOffers(null), []);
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

void test("hubSearch asks for the whole list when one of the first sets cannot be offered", async () => {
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
  const offer = (more: number) => [{ id: "plain", title: "Plain", more, group: false }];
  assert.deepEqual(await search([...five, plain]), { found: offer(5), limits: [5, 6] });
  assert.deepEqual(await search([...five, routed("f")]), { found: [], limits: [5, 6] });
  assert.deepEqual(await search([plain, ...five]), { found: offer(5), limits: [5, 6] });
  const second: HubSet = { id: "second", title: "Second" };
  assert.deepEqual(await search([plain, ...five.slice(0, 4), second]), {
    found: [
      { id: "plain", title: "Plain", more: 5, group: false },
      { id: "second", title: "Second", more: 5, group: false },
    ],
    limits: [5, 6],
  });
  const six = ["p", "q", "r", "s", "t", "u"].map((id): HubSet => ({ id, title: id }));
  assert.deepEqual((await search(six)).limits, [5]);
  assert.deepEqual(await search(five.slice(0, 2)), { found: [], limits: [5] });
  assert.equal(await hubSearch(() => Promise.resolve(null), 5), null);
});

void test("hubSearch keeps the first answer when the request for the whole list fails", async () => {
  const plain: HubSet = { id: "plain", title: "Plain" };
  const routed: HubSet = { id: "r", title: "r", set: { routing: { enabled: true } } };
  const first = { sets: [plain, routed], total: 6 };
  const offer = [{ id: "plain", title: "Plain", more: 5, group: false }];
  const failing = (limit: number) => (limit === 5 ? Promise.resolve(first) : Promise.reject(new Error("down")));
  const empty = (limit: number) => Promise.resolve(limit === 5 ? first : null);
  assert.deepEqual(await hubSearch(failing, 5), offer);
  assert.deepEqual(await hubSearch(empty, 5), offer);
});

void test("hubGroupOffers keeps the groups that are new here, take over no set and do no routing", () => {
  const member = (id: string, extra: object = {}) => ({ set: { id, title: id }, ...extra });
  const groups: HubGroup[] = [
    { id: "applied", title: "Applied", members: [member("a")], applied: { state: "applied" } },
    { id: "takes", title: "Takes over", members: [member("b"), member("c", { replaces: { set_id: "x" } })] },
    { id: "routes", title: "Routes", members: [{ set: { id: "d", title: "d", set: { routing: { enabled: true } } } }] },
    { id: "copied", title: "Copied", members: [{ set: { id: "e", title: "e", applied: { set_id: "y" } } }] },
    { id: "empty", title: "Empty", members: [] },
    { id: "trio", title: "Trio", members: [member("f"), member("g")], applied: { state: "none" } },
    { id: "later", title: "Later", members: [member("h")] },
  ];
  assert.deepEqual(
    hubGroupOffers(groups).map((g) => g.id),
    ["trio", "later"],
  );
  assert.deepEqual(hubGroupOffers(groups.slice(0, 5)), []);
  assert.deepEqual(hubGroupOffers(null), []);
});

void test("hubSearch lists the groups ahead of the single sets and counts the groups among the others", async () => {
  const plain: HubSet = { id: "plain", title: "Plain" };
  const second: HubSet = { id: "second", title: "Second" };
  const trio: HubGroup = { id: "trio", title: "Trio", members: [{ set: { id: "m", title: "m" } }] };
  const taken: HubGroup = { id: "taken", title: "Taken", members: [{ set: { id: "n", title: "n" }, replaces: {} }] };
  const search = (sets: HubSet[], groups: HubGroup[]) =>
    hubSearch(() => Promise.resolve({ sets, groups, total: sets.length }), 5);
  assert.deepEqual(await search([plain, second], [trio]), [
    { id: "trio", title: "Trio", more: 2, group: true },
    { id: "plain", title: "Plain", more: 2, group: false },
    { id: "second", title: "Second", more: 2, group: false },
  ]);
  assert.deepEqual(await search([plain], [taken]), [{ id: "plain", title: "Plain", more: 1, group: false }]);
  assert.deepEqual(await search([], [trio]), [{ id: "trio", title: "Trio", more: 0, group: true }]);
});

void test("openOffers leaves out the offers already applied or refused", () => {
  const offers = ["trio", "plain", "second"].map((id) => ({ id, title: id, more: 2, group: id === "trio" }));
  const ids = (spent: string[]) => openOffers(offers, new Set(spent)).map((o) => o.id);
  assert.deepEqual(ids([]), ["trio", "plain", "second"]);
  assert.deepEqual(ids(["trio"]), ["plain", "second"]);
  assert.deepEqual(ids(["trio", "plain", "second"]), []);
  assert.deepEqual(openOffers(undefined, new Set()), []);
});

void test("isB4 needs the shape of both of b4's open answers", () => {
  const version = { version: "1.80.0", commit: "abc", build_date: "" };
  assert.equal(isB4(version, { auth_required: false }), true);
  assert.equal(isB4(version, { auth_required: true, authenticated: false }), true);
  assert.equal(isB4(version, {}), false);
  assert.equal(isB4({ version: 2 }, { auth_required: false }), false);
  assert.equal(isB4(null, null), false);
});

void test("findB4 asks only a page titled as b4's web interface and returns its origin", async () => {
  const asked: string[] = [];
  const answers: Record<string, unknown> = {
    "/api/version": { version: "1.80.0" },
    "/api/auth/check": { auth_required: false },
  };
  const fetch = (url: string) => {
    asked.push(url);
    return Promise.resolve({ json: () => Promise.resolve(answers[new URL(url).pathname]) });
  };
  Object.assign(globalThis, { fetch });
  assert.equal(await findB4("https://shop.example/cart", "Cart - Shop"), "");
  assert.equal(await findB4("https://shop.example/b4", "Vitamin B4"), "");
  assert.equal(asked.length, 0);
  assert.equal(await findB4("http://192.168.1.1:7000/sets", "Sets - B4"), "http://192.168.1.1:7000");
  assert.deepEqual(asked.sort((a, b) => a.localeCompare(b)), ["http://192.168.1.1:7000/api/auth/check", "http://192.168.1.1:7000/api/version"]);
  assert.equal(await findB4("chrome://extensions/", "B4"), "");
  answers["/api/auth/check"] = "<!doctype html>";
  assert.equal(await findB4("https://other.example/", "B4"), "");
});

void test("openSetNamed finds a set only by a name one set has, and never a set limited to devices", () => {
  const open = { id: "a", name: "Video", enabled: true };
  const twin = { id: "b", name: "Twin", enabled: true };
  const limited = { id: "d", name: "Kids", enabled: true, targets: { source_devices: ["aa:bb:cc:dd:ee:ff"] } };
  const sets = [open, twin, { ...twin, id: "c" }, limited];
  assert.equal(openSetNamed(sets, "Video"), open);
  assert.equal(openSetNamed(sets, "Twin"), undefined);
  assert.equal(openSetNamed(sets, "Kids"), undefined);
  assert.equal(openSetNamed(sets, "Gone"), undefined);
  assert.equal(openSetNamed(sets, ""), undefined);
});

void test("engineName names the engine that did not start, and nothing while it runs", () => {
  assert.equal(engineName(undefined), "");
  assert.equal(engineName({ ipv6_bypasses_sets: true }), "");
  assert.equal(engineName({ engine_failure: { mode: "tun" } }), "TUN");
  assert.equal(engineName({ engine_failure: { mode: "nfqueue" } }), "NFQUEUE");
  assert.equal(engineName({ engine_failure: {} }), "NFQUEUE");
});
