import { mock, test } from "node:test";
import assert from "node:assert/strict";
import {
  environmentManager,
  QueryClient,
  QueryObserver,
} from "@tanstack/react-query";
import { systemApi } from "../api/settings";
import type { SystemInfo } from "../models/settings";
import { systemInfoQuery } from "./useSystemInfo";

const base: SystemInfo = {
  service_manager: "systemd",
  os: "linux",
  arch: "arm64",
  can_restart: true,
  is_docker: false,
};
const failed: SystemInfo = {
  ...base,
  engine_failure: {
    mode: "nfqueue",
    error: "bind failed",
    retry_at: 0,
    retries_left: 3,
  },
};
const recovered: SystemInfo = {
  ...base,
  ipv6_bypass_cause: "uncaptured",
  ipv6_uncaptured: true,
};

const settle = async () => {
  for (let i = 0; i < 20; i++) await Promise.resolve();
  mock.timers.tick(0);
};

void test("the status is read again until a failed engine recovers", async (t) => {
  environmentManager.setIsServer(() => false);
  mock.timers.enable({ apis: ["setTimeout", "setInterval"] });
  const answers: (SystemInfo | Error)[] = [
    failed,
    failed,
    new Error("b4 is restarting"),
    recovered,
  ];
  const info = mock.method(systemApi, "info", () => {
    const answer = answers.shift() ?? recovered;
    return answer instanceof Error
      ? Promise.reject(answer)
      : Promise.resolve(answer);
  });
  const client = new QueryClient();
  const observer = new QueryObserver(client, systemInfoQuery);
  const unsubscribe = observer.subscribe(() => {});
  t.after(() => {
    unsubscribe();
    client.clear();
    mock.timers.reset();
    mock.restoreAll();
  });

  await settle();
  assert.deepEqual(observer.getCurrentResult().data, failed);

  for (const calls of [2, 3]) {
    mock.timers.tick(15_000);
    await settle();
    assert.equal(info.mock.callCount(), calls);
    assert.deepEqual(observer.getCurrentResult().data, failed);
  }

  mock.timers.tick(15_000);
  await settle();
  assert.deepEqual(observer.getCurrentResult().data, recovered);

  mock.timers.tick(60_000);
  await settle();
  assert.equal(info.mock.callCount(), 4);
});
