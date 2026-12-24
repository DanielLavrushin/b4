import { diffConfigLeaves } from "../utils/configDiff";
import type { B4SetConfig } from "./config";
import { createSetFromTemplate } from "./setTemplate";
import raw from "./strategyPresets.json";

export const STRATEGY_PRESETS = raw.map(({ key, set }) => ({
  key,
  set: createSetFromTemplate(0, set),
}));

export function withTcpStrategy(set: B4SetConfig, from: B4SetConfig): B4SetConfig {
  const { conn_bytes_limit, dport_filter, rst_protection, ip_block_detect, wssize, wssize_reuse } = set.tcp;
  return {
    ...set,
    tcp: {
      ...structuredClone(from.tcp),
      conn_bytes_limit,
      dport_filter,
      rst_protection,
      ip_block_detect,
      wssize_reuse,
      ...(wssize_reuse?.enabled ? { wssize } : {}),
    },
    fragmentation: structuredClone(from.fragmentation),
    faking: { ...structuredClone(from.faking), ttl: set.faking.ttl },
  };
}

const parts = ({ tcp, fragmentation, faking }: B4SetConfig) => ({ tcp, fragmentation, faking });

export const presetOf = (set: B4SetConfig): string | undefined =>
  STRATEGY_PRESETS.find(
    (preset) => diffConfigLeaves(parts(withTcpStrategy(set, preset.set)), parts(set)).length === 0,
  )?.key;
