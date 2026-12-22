import { test } from "node:test";
import assert from "node:assert/strict";
import type { HubMatch, HubSet } from "../../models/hub";
import { coveredDomain, defaultTestDomain, searchText } from "./text";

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
