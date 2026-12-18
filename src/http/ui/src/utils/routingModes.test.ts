import { test } from "node:test";
import assert from "node:assert/strict";
import {
  routingModeDisabled,
  routingModeNeedsIpset,
  routingModeOf,
} from "./routingModes";

void test("a set without a mode routes through an interface", () => {
  assert.equal(routingModeOf(undefined), "interface");
  assert.equal(routingModeOf(""), "interface");
  assert.equal(routingModeOf("block"), "block");
});

void test("only the interface and Telegram modes need ipsets", () => {
  assert.deepEqual(
    (["interface", "proxy", "mtproto-ws", "block"] as const).filter(
      routingModeNeedsIpset,
    ),
    ["interface", "mtproto-ws"],
  );
});

void test("a kernel without ipsets disables the modes that need them", () => {
  assert.equal(routingModeDisabled("interface", true, "block", "block"), true);
  assert.equal(routingModeDisabled("mtproto-ws", true, "proxy", "proxy"), true);
  assert.equal(routingModeDisabled("proxy", true, "block", "block"), false);
  assert.equal(routingModeDisabled("interface", false, "block", "block"), false);
});

void test("the draft and the saved mode stay selectable", () => {
  assert.equal(routingModeDisabled("interface", true, "interface", "block"), false);
  assert.equal(routingModeDisabled("interface", true, "block", "interface"), false);
});
