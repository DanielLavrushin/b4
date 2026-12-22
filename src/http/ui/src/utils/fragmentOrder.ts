import type { FragmentOrder } from "@models/config";
import { createDefaultSet } from "@models/defaults";
import { isPlainObject } from "./common";

type Obj = Record<string, unknown>;

const UDP_MODES = new Set(["off", "fake", "drop", "reject", "coalesce"]);
const ORDER_BLOCKS = ["udp", "dns"] as const;

export function impliedFragmentOrder(
  applies: boolean,
  reverseOrder: boolean,
): FragmentOrder {
  return applies && !reverseOrder ? "end_first" : "start_first";
}

const isFragmentOrder = (value: unknown): value is FragmentOrder =>
  value === "start_first" || value === "end_first";

const block = (set: Obj, key: string): Obj => {
  const value = set[key];
  return isPlainObject(value) ? value : {};
};

const boolOr = (value: unknown, fallback: boolean) =>
  typeof value === "boolean" ? value : fallback;

export function impliedFragmentOrders(
  set: Obj,
): Record<(typeof ORDER_BLOCKS)[number], FragmentOrder> {
  const defaults = createDefaultSet(0);
  const reverse = boolOr(
    block(set, "fragmentation").reverse_order,
    defaults.fragmentation.reverse_order,
  );
  const mode = block(set, "udp").mode;
  const udpMode =
    typeof mode === "string" && UDP_MODES.has(mode) ? mode : defaults.udp.mode;
  const query = boolOr(
    block(set, "dns").fragment_query,
    defaults.dns.fragment_query,
  );
  return {
    udp: impliedFragmentOrder(udpMode === "fake", reverse),
    dns: impliedFragmentOrder(query, reverse),
  };
}

export function withImpliedFragmentOrders(set: Obj): Obj {
  const implied = impliedFragmentOrders(set);
  const filled: Obj = { ...set };
  for (const key of ORDER_BLOCKS) {
    const current = block(set, key);
    if (!isFragmentOrder(current.fragment_order)) {
      filled[key] = { ...current, fragment_order: implied[key] };
    }
  }
  return filled;
}

export function sparseFragmentOrders(sparse: Obj, full: Obj): void {
  const implied = impliedFragmentOrders(full);
  for (const key of ORDER_BLOCKS) {
    const order = block(full, key).fragment_order;
    const { fragment_order: _, ...rest } = block(sparse, key);
    if (typeof order === "string" && order !== "" && order !== implied[key]) {
      sparse[key] = { ...rest, fragment_order: order };
    } else if (Object.keys(rest).length > 0) {
      sparse[key] = rest;
    } else {
      delete sparse[key];
    }
  }
}
