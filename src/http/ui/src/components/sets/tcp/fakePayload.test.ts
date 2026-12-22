import { test } from "node:test";
import assert from "node:assert/strict";
import type { B4SetConfig } from "../../../models/config";
import defaults from "../../../models/defaults.json";
import { fakeTtlActive } from "./fakePayload";

const inUdpMode = (mode: string) => {
  const set = structuredClone(defaults) as unknown as B4SetConfig;
  return { ...set, udp: { ...set.udp, mode } } as B4SetConfig;
};

void test("Fake TTL can be set in every UDP mode that sends fakes with it", () => {
  for (const mode of ["fake", "coalesce"]) assert.equal(fakeTtlActive(inUdpMode(mode)), true, mode);
  for (const mode of ["off", "drop", "reject"]) assert.equal(fakeTtlActive(inUdpMode(mode)), false, mode);
});
