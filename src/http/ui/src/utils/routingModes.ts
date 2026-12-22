import type { RoutingMode } from "../models/config";

const NEEDS_IPSET: readonly RoutingMode[] = ["interface", "mtproto-ws"];

export const routingModeOf = (value: unknown): RoutingMode =>
  value === "proxy" || value === "mtproto-ws" || value === "block"
    ? value
    : "interface";

export const routingModeNeedsIpset = (mode: RoutingMode) =>
  NEEDS_IPSET.includes(mode);

export const routingModeDisabled = (
  mode: RoutingMode,
  noIPSet: boolean,
  draft: RoutingMode,
  saved: RoutingMode,
) =>
  noIPSet && routingModeNeedsIpset(mode) && mode !== draft && mode !== saved;
