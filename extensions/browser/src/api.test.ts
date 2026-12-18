import { test } from "node:test";
import assert from "node:assert/strict";
import {
  access,
  addProfile,
  blocks,
  call,
  derive,
  engineName,
  findB4,
  FIRST,
  login,
  logout,
  Profile,
  removeProfile,
  renameProfile,
  saveAddress,
  switched,
  switchProfile,
  HubGroup,
  hubGroupOffers,
  hubOffers,
  hubSearch,
  openOffers,
  HubSet,
  ipPriority,
  isB4,
  labelClash,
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

void test("ipPriority holds for a set that puts its addresses first and filters no TLS version, as b4 applies it", () => {
  const set = { id: "1", name: "s", enabled: true };
  assert.equal(ipPriority({ ...set, targets: { ip_priority: true } }), true);
  assert.equal(ipPriority({ ...set, targets: { ip_priority: true, tls: "" } }), true);
  assert.equal(ipPriority({ ...set, targets: { ip_priority: true, tls: "1.3" } }), false);
  assert.equal(ipPriority({ ...set, targets: { ip_priority: false } }), false);
  assert.equal(ipPriority(set), false);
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

const HOME = "http://192.168.1.1:7000";
const OFFICE = "http://10.0.0.1:7000";

function storage(initial: Record<string, unknown>) {
  const stored: Record<string, unknown> = structuredClone(initial);
  const writes: Record<string, unknown>[] = [];
  const removes: unknown[] = [];
  let next: (() => void) | undefined;
  const local = {
    get: (keys: string | string[]) => {
      const out = Object.fromEntries(
        [keys]
          .flat()
          .filter((k) => k in stored)
          .map((k) => [k, structuredClone(stored[k])]),
      );
      const hook = next;
      next = undefined;
      hook?.();
      return Promise.resolve(out);
    },
    set: (items: Record<string, unknown>) => {
      writes.push(structuredClone(items));
      Object.assign(stored, structuredClone(items));
      return Promise.resolve();
    },
    remove: (keys: string | string[]) => {
      removes.push(keys);
      for (const k of [keys].flat()) delete stored[k];
      return Promise.resolve();
    },
  };
  Object.assign(globalThis, { chrome: { storage: { local } } });
  return {
    stored,
    writes,
    removes,
    afterNextGet: (fn: () => void) => (next = fn),
    profiles: () => stored.profiles as Profile[],
    tokenOf: (id: string) => (stored.profiles as Profile[]).find((p) => p.id === id)?.token ?? "",
  };
}

interface Sent {
  url: string;
  auth?: string;
  body?: Record<string, unknown>;
}

function server(answer: (url: string) => { status: number; body: unknown }, during?: () => void): Sent[] {
  const sent: Sent[] = [];
  const fetch = (url: string, init?: { headers?: Record<string, string>; body?: string }) => {
    sent.push({ url, auth: init?.headers?.Authorization, body: init?.body ? JSON.parse(init.body) : undefined });
    during?.();
    const { status, body } = answer(url);
    return Promise.resolve(new Response(JSON.stringify(body), { status }));
  };
  Object.assign(globalThis, { fetch });
  return sent;
}

const two = (activeToken = "a1", office = HOME) => ({
  b4: HOME,
  token: activeToken,
  profile: "home",
  profiles: [
    { id: "home", name: "Home", b4: HOME, token: activeToken },
    { id: "office", name: "Office", b4: office, token: "c1" },
  ],
  blocked: { "x.example": "block" },
  lastSet: "set-1",
  hidden: ["kept.example"],
});

void test("call reads the address and the token together, so a switch in between cannot mix two profiles", async () => {
  const st = storage({ ...two(), profiles: [two().profiles[0], { id: "work", name: "", b4: OFFICE, token: "w1" }] });
  st.afterNextGet(() => Object.assign(st.stored, { b4: OFFICE, token: "w1", profile: "work" }));
  const sent = server(() => ({ status: 200, body: {} }));
  await call("/api/version");
  assert.deepEqual(sent, [{ url: `${HOME}/api/version`, auth: "Bearer a1", body: undefined }]);
});

void test("a 401 drops the token from the active pair and from its profile in one write", async () => {
  const st = storage(two("a1", OFFICE));
  server(() => ({ status: 401, body: { error: "unauthorized" } }));
  await assert.rejects(call("/api/sets"));
  assert.equal(st.stored.token, "");
  assert.equal(st.tokenOf("home"), "");
  assert.equal(st.tokenOf("office"), "c1");
  assert.equal(st.writes.length, 1);
  assert.equal(st.removes.length, 0);
});

void test("a 401 never drops the token of a profile that became active meanwhile", async () => {
  const st = storage(two("a1", OFFICE));
  const sent = server(
    () => ({ status: 401, body: {} }),
    () => Object.assign(st.stored, { b4: OFFICE, profile: "office", token: "c1" }),
  );
  await assert.rejects(call("/api/sets"));
  assert.equal(sent[0].auth, "Bearer a1");
  assert.equal(st.stored.token, "c1");
  assert.equal(st.tokenOf("office"), "c1");
  assert.equal(st.tokenOf("home"), "");
});

void test("access drops only the token b4 no longer accepts, even after a switch to another profile", async () => {
  const st = storage(two("a1", OFFICE));
  server(
    () => ({ status: 200, body: { auth_required: true, authenticated: false } }),
    () => Object.assign(st.stored, { b4: OFFICE, profile: "office", token: "c1" }),
  );
  assert.equal(await access(), "login");
  assert.equal(st.stored.token, "c1");
  assert.equal(st.tokenOf("office"), "c1");
  assert.equal(st.tokenOf("home"), "");
});

void test("a b4 that refuses the token keeps it while another saved b4 has the same address", async () => {
  const st = storage(two());
  server((url) =>
    url.endsWith("/api/auth/check")
      ? { status: 200, body: { auth_required: true, authenticated: false } }
      : { status: 401, body: {} },
  );
  assert.equal(await access(), "login");
  await assert.rejects(call("/api/sets"));
  assert.equal(st.stored.token, "a1");
  assert.equal(st.tokenOf("home"), "a1");
  assert.equal(st.tokenOf("office"), "c1");
  assert.equal(st.writes.length, 0);
});

void test("login asks for a long session and stores the token in the active pair and its profile in one write", async () => {
  const st = storage(two(""));
  const sent = server(() => ({ status: 200, body: { token: "a2" } }));
  await login("admin", "secret");
  assert.deepEqual(sent[0].body, { username: "admin", password: "secret", remember: true });
  assert.equal(st.stored.token, "a2");
  assert.equal(st.tokenOf("home"), "a2");
  assert.equal(st.tokenOf("office"), "c1");
  assert.equal(st.writes.length, 1);
});

void test("a login answered after a switch to a profile at the same address keeps the token with the profile it was made for", async () => {
  const st = storage(two(""));
  server(
    () => ({ status: 200, body: { token: "a2" } }),
    () => Object.assign(st.stored, { profile: "office", token: "c1" }),
  );
  await login("admin", "secret");
  assert.equal(st.stored.token, "c1");
  assert.equal(st.tokenOf("office"), "c1");
  assert.equal(st.tokenOf("home"), "a2");
});

void test("logout ends the session it read and removes that token from the active pair and from its profile", async () => {
  const st = storage(two());
  st.afterNextGet(() => Object.assign(st.stored, { profile: "office", token: "c1" }));
  const sent = server(() => ({ status: 200, body: {} }));
  await logout();
  assert.deepEqual(sent.map((s) => s.auth), ["Bearer a1"]);
  assert.equal(st.tokenOf("home"), "");
  assert.equal(st.tokenOf("office"), "c1");
  assert.equal(st.stored.token, "c1");
});

void test("saveAddress changes the address, drops the token and resets the per-b4 caches in one write", async () => {
  const st = storage({ b4: HOME, token: "a1", blocked: { "x.example": "block" }, lastSet: "set-1", hidden: ["kept.example"] });
  await saveAddress(OFFICE);
  assert.equal(st.writes.length, 1);
  assert.equal(st.removes.length, 0);
  assert.equal(st.stored.b4, OFFICE);
  assert.equal(st.stored.token || "", "");
  assert.deepEqual(st.stored.blocked ?? {}, {});
  assert.equal(st.stored.lastSet || "", "");
  assert.deepEqual(st.stored.hidden, ["kept.example"]);
  assert.equal(st.stored.profiles, undefined);
  await saveAddress(OFFICE);
  assert.equal(st.writes.length, 1);
});

void test("saveAddress on a saved list changes only the active profile and drops only its token", async () => {
  const st = storage(two());
  await saveAddress(OFFICE);
  assert.deepEqual(st.profiles(), [
    { id: "home", name: "Home", b4: OFFICE, token: "" },
    { id: "office", name: "Office", b4: HOME, token: "c1" },
  ]);
  assert.equal(st.writes.length, 1);
});

void test("an install from before profiles reads as one unnamed profile and keeps its token", async () => {
  assert.deepEqual(derive({ b4: HOME, token: "a1" }), {
    b4: HOME,
    token: "a1",
    profile: FIRST,
    profiles: [{ id: FIRST, name: "", b4: HOME, token: "a1" }],
  });
  assert.deepEqual(derive({}).profiles, []);
  const st = storage({ b4: HOME, token: "a1", blocked: { "x.example": "block" }, lastSet: "set-1" });
  await addProfile("Office", OFFICE);
  assert.equal(st.writes.length, 1);
  const added = st.profiles()[1];
  assert.deepEqual(st.profiles(), [
    { id: FIRST, name: "", b4: HOME, token: "a1" },
    { id: added.id, name: "Office", b4: OFFICE },
  ]);
  assert.deepEqual(
    { b4: st.stored.b4, token: st.stored.token, profile: st.stored.profile },
    { b4: OFFICE, token: "", profile: added.id },
  );
  assert.deepEqual([st.stored.blocked, st.stored.lastSet], [{}, ""]);
  await switchProfile(FIRST);
  assert.deepEqual([st.stored.b4, st.stored.token, st.stored.profile], [HOME, "a1", FIRST]);
});

void test("a switch writes the active pair, the profile id and the per-b4 resets in one write and keeps the token it leaves", async () => {
  const st = storage({ ...two(), token: "a2" });
  await switchProfile("office");
  assert.equal(st.writes.length, 1);
  assert.deepEqual(Object.keys(st.writes[0]).sort(), ["b4", "blocked", "lastSet", "profile", "profiles", "token"]);
  assert.deepEqual([st.stored.b4, st.stored.token, st.stored.profile], [HOME, "c1", "office"]);
  assert.deepEqual([st.stored.blocked, st.stored.lastSet], [{}, ""]);
  assert.deepEqual(st.stored.hidden, ["kept.example"]);
  assert.equal(st.tokenOf("home"), "a2");
  await switchProfile("office");
  await switchProfile("gone");
  assert.equal(st.writes.length, 1);
});

void test("profiles at one address keep their own tokens across switches", async () => {
  const st = storage(two());
  const sent = server(() => ({ status: 200, body: {} }));
  await switchProfile("office");
  await call("/api/sets");
  await switchProfile("home");
  await call("/api/sets");
  assert.deepEqual(
    sent.map((s) => [s.url, s.auth]),
    [
      [`${HOME}/api/sets`, "Bearer c1"],
      [`${HOME}/api/sets`, "Bearer a1"],
    ],
  );
  assert.deepEqual([st.tokenOf("home"), st.tokenOf("office")], ["a1", "c1"]);
});

void test("switched sees a change of the active profile even when the address stays the same", () => {
  const change = (oldValue?: unknown, newValue?: unknown) => ({ oldValue, newValue });
  assert.equal(switched({ profile: change("home", "office") }), true);
  assert.equal(switched({ profile: change(undefined, "office") }), true);
  assert.equal(switched({ b4: change(HOME, OFFICE) }), true);
  assert.equal(switched({ b4: change(undefined, HOME) }), false);
  assert.equal(switched({ profile: change(undefined, FIRST) }), false);
  assert.equal(switched({ token: change("a1", "a2"), profiles: change([], []) }), false);
  assert.equal(switched({ b4: change(HOME, HOME), profile: change("home", "home") }), false);
});

void test("removing the active profile makes the next one active in the same write; the last one stays", async () => {
  const st = storage(two());
  await renameProfile("office", "Work");
  assert.deepEqual(st.profiles()[1], { id: "office", name: "Work", b4: HOME, token: "c1" });
  assert.equal(st.tokenOf("home"), "a1");
  const before = st.writes.length;
  await removeProfile("home");
  assert.equal(st.writes.length, before + 1);
  assert.deepEqual([st.stored.b4, st.stored.token, st.stored.profile], [HOME, "c1", "office"]);
  assert.deepEqual(st.profiles().map((p) => p.id), ["office"]);
  await removeProfile("office");
  assert.deepEqual(st.profiles().map((p) => p.id), ["office"]);
});

void test("a rename or a removal whose write lands after a switch leaves the switch and every address as they are", async () => {
  const work = { id: "work", name: "Work", b4: OFFICE, token: "w1" };
  const lab = { id: "lab", name: "Lab", b4: OFFICE, token: "l1" };
  const st = storage({ ...two(), profiles: [two().profiles[0], work, lab] });
  const toWork = () => Object.assign(st.stored, { b4: OFFICE, token: "w1", profile: "work" });
  st.afterNextGet(toWork);
  await renameProfile("work", "Office");
  let v = derive(st.stored);
  assert.deepEqual([v.profile, v.b4, v.token], ["work", OFFICE, "w1"]);
  assert.deepEqual(
    v.profiles.map((p) => [p.id, p.name, p.b4, p.token]),
    [
      ["home", "Home", HOME, "a1"],
      ["work", "Office", OFFICE, "w1"],
      ["lab", "Lab", OFFICE, "l1"],
    ],
  );
  Object.assign(st.stored, { b4: HOME, token: "a1", profile: "home" });
  st.afterNextGet(toWork);
  await removeProfile("lab");
  v = derive(st.stored);
  assert.deepEqual([v.profile, v.b4, v.token], ["work", OFFICE, "w1"]);
  assert.equal(v.profiles.find((p) => p.id === "home")?.b4, HOME);
});

void test("labelClash names the label a name or an unnamed address would share with another saved b4", () => {
  const saved: Profile[] = [
    { id: "first", name: "", b4: HOME },
    { id: "office", name: "Office", b4: HOME },
  ];
  assert.equal(labelClash(saved, "", "", "192.168.1.1:7000"), "192.168.1.1:7000");
  assert.equal(labelClash(saved, "", "", HOME), "192.168.1.1:7000");
  assert.equal(labelClash(saved, "", "Office", OFFICE), "Office");
  assert.equal(labelClash(saved, "", "192.168.1.1:7000", OFFICE), "192.168.1.1:7000");
  assert.equal(labelClash(saved, "", "Lab", HOME), "");
  assert.equal(labelClash(saved, "", "", OFFICE), "");
  assert.equal(labelClash(saved, "office", "", HOME), "192.168.1.1:7000");
  assert.equal(labelClash(saved, "office", "Office", HOME), "");
  assert.equal(labelClash(saved, "first", "", HOME), "");
  assert.equal(labelClash(saved, "first", "", "http://["), "");
  assert.equal(labelClash([], "", "", HOME), "");
});

void test("labelClash names the address two unnamed saved b4s at one address would share", () => {
  const saved: Profile[] = [
    { id: "home", name: "", b4: HOME },
    { id: "lab", name: "", b4: OFFICE },
  ];
  assert.equal(labelClash(saved, "lab", "", HOME), "192.168.1.1:7000");
  assert.equal(labelClash(saved, "lab", "", "192.168.1.1:7000/"), "192.168.1.1:7000");
  assert.equal(labelClash(saved, "lab", "", OFFICE), "");
  assert.equal(labelClash(saved, "lab", "Lab", HOME), "");
});
