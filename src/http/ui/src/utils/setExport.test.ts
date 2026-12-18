import { test } from "node:test";
import assert from "node:assert/strict";
import { createDefaultSet } from "../models/defaults";
import { exportSetJson } from "./setExport";

(import.meta as unknown as { env: Record<string, string> }).env = {
  VITE_APP_VERSION: "test",
};

const exportedDns = (patch: Record<string, unknown>) => {
  const set = createDefaultSet(0);
  set.dns = { ...set.dns, enabled: false, ...patch };
  const out = JSON.parse(exportSetJson(set)) as { dns?: Record<string, unknown> };
  return out.dns ?? {};
};

void test("an export keeps the AAAA switch of a set whose DNS redirect is off", () => {
  assert.equal(exportedDns({ strip_aaaa: true }).strip_aaaa, true);
});

void test("an export keeps the ECH switch of a set whose DNS redirect is off", () => {
  assert.equal(exportedDns({ strip_ech: true }).strip_ech, true);
});
