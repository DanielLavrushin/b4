import { test } from "node:test";
import assert from "node:assert/strict";
import type { TFunction } from "i18next";
import type { Attention } from "../../models/metrics";
import {
  NFQUEUE_TAKEN_AFTER_MS,
  QUIET_AFTER_MS,
  buildAttentionItems,
  type AttentionInput,
} from "./attentionItems";

const t = ((key: string) => key) as unknown as TFunction;
const NOW = Date.UTC(2026, 11, 18, 12, 0, 0);

function attention(takenBy?: string): Attention {
  return {
    upstreams: [],
    binary_replaced: false,
    overload: { window_s: 600, inject_skipped: 0, raw_send_dropped: 0, queue_overflow: 0 },
    ...(takenBy ? { nfqueue_taken_by: takenBy } : {}),
  };
}

function keysFor(takenBy: string | undefined, silentMs: number, failingUpstream = false): string[] {
  const base = attention(takenBy);
  if (failingUpstream) {
    base.upstreams = [
      {
        set_id: "work",
        set_name: "Work",
        upstream: "10.0.0.9:1080",
        failures: 3,
        last_error: "refused",
        last_failure: NOW - 60_000,
        fail_open: false,
      },
    ];
  }
  const input: AttentionInput = {
    t,
    locale: "en",
    now: NOW,
    mode: "nfqueue",
    quiet: { since: NOW - silentMs, fromStart: false },
    watched: [],
    watchdog: { loaded: true, enabled: false, byId: new Map() },
    attention: base,
    threads: undefined,
    errors: [],
    system: undefined,
    bridge: undefined,
    dismissed: new Set(),
  };
  return buildAttentionItems(input).map((item) => `${item.key}:${item.level}`);
}

void test("a taken packet queue is an error once packets stopped for two minutes", () => {
  assert.deepEqual(keysFor("ark", NFQUEUE_TAKEN_AFTER_MS), ["nfqueue-taken:error"]);
});

void test("a taken packet queue waits while packets arrived in the last two minutes", () => {
  assert.deepEqual(keysFor("ark", NFQUEUE_TAKEN_AFTER_MS - 60_000), []);
});

void test("a taken packet queue replaces the generic quiet item", () => {
  assert.deepEqual(keysFor("ark", QUIET_AFTER_MS + 60_000), ["nfqueue-taken:error"]);
});

void test("without a module that took the queue the quiet item stays as it was", () => {
  assert.deepEqual(keysFor(undefined, NFQUEUE_TAKEN_AFTER_MS), []);
  assert.deepEqual(keysFor(undefined, QUIET_AFTER_MS + 60_000), ["quiet:warning"]);
});

void test("a taken packet queue comes before the errors it causes", () => {
  assert.deepEqual(keysFor("ark", NFQUEUE_TAKEN_AFTER_MS, true), [
    "nfqueue-taken:error",
    "upstream-work-10.0.0.9:1080:error",
  ]);
});

function ipv6Items(
  system: AttentionInput["system"],
  dismissed: string[] = [],
  mode: AttentionInput["mode"] = "nfqueue",
): string[] {
  return buildAttentionItems({
    t,
    locale: "en",
    now: NOW,
    mode,
    quiet: { since: NOW, fromStart: false },
    watched: [],
    watchdog: { loaded: true, enabled: false, byId: new Map() },
    attention: attention(),
    threads: undefined,
    errors: [],
    system,
    bridge: undefined,
    dismissed: new Set(dismissed),
  }).map((item) => item.text);
}

const OFF = { hostHasIPv6: true, ipv6BypassesSets: true, ipv6Uncaptured: false };
const UNCAPTURED = { ...OFF, ipv6Uncaptured: true };

void test("the IPv6 item names why IPv6 skips the sets", () => {
  assert.deepEqual(ipv6Items(OFF), ["dashboard.attention.ipv6"]);
  assert.deepEqual(ipv6Items(UNCAPTURED), ["dashboard.attention.ipv6Uncaptured"]);
  assert.deepEqual(ipv6Items(UNCAPTURED, [], "tun"), ["dashboard.attention.ipv6Tun"]);
  assert.deepEqual(ipv6Items({ ...OFF, ipv6BypassesSets: false }), []);
});

void test("hiding the item about the switch does not hide the one about the firewall rules", () => {
  assert.deepEqual(ipv6Items(OFF, ["ipv6"]), []);
  assert.deepEqual(ipv6Items(UNCAPTURED, ["ipv6"]), ["dashboard.attention.ipv6Uncaptured"]);
  assert.deepEqual(ipv6Items(UNCAPTURED, ["ipv6-uncaptured"]), []);
});
