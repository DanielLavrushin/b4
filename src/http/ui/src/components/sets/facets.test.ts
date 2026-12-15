import { test } from "node:test";
import assert from "node:assert/strict";
import type { B4SetConfig } from "../../models/config";
import defaults from "../../models/defaults.json";
import { buildSetFacets } from "@b4/design";

const set = {
  ...defaults,
  escalate: { ...defaults.escalate, to: "backup" },
} as unknown as B4SetConfig;

const escalateLabels = (options?: Parameters<typeof buildSetFacets>[4]) =>
  buildSetFacets(set, undefined, (key) => key, "Backup", options)
    .find((facet) => facet.key === "escalate")
    ?.rows.map((row) => row.label);

void test("the DNS trigger is listed unless the backup set blocks traffic", () => {
  const all = [
    "sets.card.f.to",
    "sets.card.f.onRst",
    "sets.card.f.onStall",
    "sets.card.f.onDns",
    "sets.card.f.ttlSec",
  ];
  assert.deepEqual(escalateLabels(), all);
  assert.deepEqual(
    escalateLabels({ escalatesToBlocks: true }),
    all.filter((label) => label !== "sets.card.f.onDns"),
  );
});
