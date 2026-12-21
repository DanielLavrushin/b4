import { test } from "node:test";
import assert from "node:assert/strict";
import type { HubMatch, HubSet } from "../../models/hub";
import { coveredDomain, defaultTestDomain } from "./text";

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
  assert.equal(coveredDomain(byCategory, "youtube.com"), "youtube.com");
  assert.equal(coveredDomain(setWith(), "example.com"), undefined);
});
