import { test } from "node:test";
import assert from "node:assert/strict";
import type { TFunction } from "i18next";
import type { HubMatch, HubSet } from "../../models/hub";
import type { CoveredSet } from "../../models/sets";
import {
  coveredDomain,
  defaultTestDomain,
  lostTargets,
  searchText,
} from "./text";

const setWith = (match?: HubMatch): HubSet =>
  ({ match, targets: { domains: ["first.test"] } }) as HubSet;

const covering = setWith({
  entry: "example.com",
  relation: "covered",
  via: "domain",
});
const partial = setWith({
  entry: "*.api.example.com",
  relation: "covers",
  via: "domain",
});

const byCategory = setWith({
  entry: "youtube",
  relation: "covered",
  via: "category",
});
const named = setWith({ entry: "Example fix", relation: "", via: "title" });

void test("a test starts from the searched domain only when the set covers it", () => {
  assert.equal(defaultTestDomain(covering, "www.example.com"), "www.example.com");
  assert.equal(defaultTestDomain(partial, "example.com"), "api.example.com");
  assert.equal(defaultTestDomain(named, "example"), "first.test");
  assert.equal(defaultTestDomain(byCategory, "youtube"), "first.test");
  assert.equal(defaultTestDomain(setWith(), ""), "first.test");
});

void test("a report carries the searched domain only when the set covers it", () => {
  assert.equal(coveredDomain(covering, "www.example.com"), "www.example.com");
  assert.equal(coveredDomain(partial, "example.com"), undefined);
  assert.equal(coveredDomain(named, "example"), undefined);
  assert.equal(coveredDomain(byCategory, "youtube"), undefined);
  assert.equal(coveredDomain(byCategory, "youtube.com fix"), undefined);
  assert.equal(coveredDomain(byCategory, "x.com(twitter)"), undefined);
  assert.equal(coveredDomain(byCategory, "youtube.com"), "youtube.com");
  assert.equal(coveredDomain(byCategory, "пример.рф"), "пример.рф");
  assert.equal(coveredDomain(setWith(), "example.com"), undefined);
});

void test("a typed address is reduced to its host and a name is kept whole", () => {
  const cases: Record<string, string> = {
    " https://WWW.Example.com/watch?v=1 ": "www.example.com",
    "www.example.com:443": "www.example.com",
    "*.example.com": "example.com",
    "*example*": "example",
    "example.*": "example",
    "%example%": "example",
    "Video / Voice": "video / voice",
    "video/voice v1.2": "video/voice v1.2",
    "*": "",
  };
  for (const [typed, want] of Object.entries(cases))
    assert.equal(searchText(typed), want, typed);
});

void test("the targets a set lost are named in full, and nothing is said when none are", () => {
  const t = ((key: string, values?: { list?: string }) =>
    `${key} ${values?.list ?? ""}`) as unknown as TFunction;
  const none: CoveredSet = {
    set_id: "local",
    set_name: "local",
    domains: [],
    geosite: [],
    geoip: [],
    asns: [],
    idle: true,
    replaceable: true,
  };
  const domains = ["a.test", "b.test", "c.test", "d.test", "e.test"];
  assert.equal(lostTargets(t, none), "");
  assert.equal(
    lostTargets(t, { ...none, domains: null as unknown as string[] }),
    "",
  );
  assert.equal(lostTargets(t, { ...none, domains }), domains.join(", "));
  assert.equal(
    lostTargets(t, { ...none, domains: ["a.test"], geosite: ["youtube"] }),
    "a.test · hub.card.geosite youtube",
  );
});
