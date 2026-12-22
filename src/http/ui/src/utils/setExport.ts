import { B4SetConfig } from "@models/config";
import { createDefaultSet } from "@models/defaults";
import { isPlainObject } from "./common";
import { leafEqual } from "./configDiff";
import { sparseFragmentOrders } from "./fragmentOrder";

type Obj = Record<string, unknown>;

function stripObjectDefaults(obj: Obj, defaults: Obj): unknown {
  const result: Obj = {};
  for (const key of Object.keys(obj)) {
    if (!(key in defaults)) {
      result[key] = obj[key];
      continue;
    }
    const stripped = stripDefaults(obj[key], defaults[key]);
    if (stripped !== undefined) {
      result[key] = stripped;
    }
  }
  return Object.keys(result).length > 0 ? result : undefined;
}

function stripDefaults(obj: unknown, defaults: unknown): unknown {
  if (Array.isArray(obj)) {
    if (!Array.isArray(defaults) || obj.length !== defaults.length) return obj;
    const same = obj.every((item, i) =>
      leafEqual(item, (defaults as unknown[])[i]),
    );
    return same ? undefined : obj;
  }
  if (isPlainObject(obj) && isPlainObject(defaults)) {
    return stripObjectDefaults(obj, defaults);
  }
  return obj === defaults ? undefined : obj;
}

const FEATURE_OFF_RULES: Array<{
  path: string[];
  toggle: string;
  offValue: unknown;
  keep?: string[];
}> = [
  { path: ["faking"], toggle: "sni", offValue: false },
  { path: ["tcp", "duplicate"], toggle: "enabled", offValue: false },
  { path: ["tcp", "ip_block_detect"], toggle: "enabled", offValue: false },
  { path: ["tcp", "rst_protection"], toggle: "enabled", offValue: false },
  { path: ["tcp", "desync"], toggle: "mode", offValue: "off" },
  { path: ["tcp", "win"], toggle: "mode", offValue: "off" },
  { path: ["tcp", "wssize"], toggle: "enabled", offValue: false },
  { path: ["tcp", "incoming"], toggle: "mode", offValue: "off" },
  { path: ["fragmentation"], toggle: "strategy", offValue: "none" },
  { path: ["dns"], toggle: "enabled", offValue: false, keep: ["pins", "strip_aaaa", "strip_ech"] },
  { path: ["routing"], toggle: "enabled", offValue: false },
  { path: ["dscp"], toggle: "enabled", offValue: false },
];

function resolveObjPath(root: Obj, path: string[]): Obj | undefined {
  let node: unknown = root;
  for (const seg of path) {
    if (!isPlainObject(node)) return undefined;
    node = node[seg];
  }
  return isPlainObject(node) ? node : undefined;
}

function setObjPath(root: Obj, path: string[], value: Obj): void {
  let node: Obj = root;
  for (let i = 0; i < path.length - 1; i++) {
    const next = node[path[i]];
    if (!isPlainObject(next)) return;
    node = next;
  }
  const lastKey = path.at(-1);
  if (lastKey !== undefined) node[lastKey] = value;
}

function resetInertWSSize(cfg: Obj, defaults: Obj): void {
  const path = ["tcp", "wssize"];
  const node = resolveObjPath(cfg, path);
  const def = resolveObjPath(defaults, path);
  if (!node || !def || node.enabled !== true) return;
  const window = typeof node.window === "number" ? node.window : 0;
  const scale = typeof node.scale === "number" ? node.scale : 0;
  const strip = node.strip_scale === true;
  if (window <= 0 && scale <= 0 && !strip) {
    setObjPath(cfg, path, { ...def });
    return;
  }
  if (strip && scale !== 0) node.scale = 0;
  if (window <= 0 || node.cutoff !== "first_data") {
    setObjPath(cfg, path, { ...node, cutoff: def.cutoff });
  }
}

function resetDisabledFeatures(cfg: Obj, defaults: Obj): void {
  for (const rule of FEATURE_OFF_RULES) {
    const node = resolveObjPath(cfg, rule.path);
    const def = resolveObjPath(defaults, rule.path);
    if (!node || !def || node[rule.toggle] !== rule.offValue) continue;
    const reset: Obj = { ...def, [rule.toggle]: rule.offValue };
    for (const key of rule.keep ?? []) {
      if (node[key] !== undefined) reset[key] = node[key];
    }
    setObjPath(cfg, rule.path, reset);
  }
}

export function exportSetJson(config: B4SetConfig, space?: number): string {
  const defaults = createDefaultSet(0);
  const alwaysInclude = new Set(["name", "enabled"]);
  const skip = new Set(["id", "group", "stats", "hub_state", "revision"]);
  const configObj = structuredClone(config) as unknown as Record<
    string,
    unknown
  >;
  const defaultsObj = defaults as unknown as Record<string, unknown>;
  resetDisabledFeatures(configObj, defaultsObj);
  resetInertWSSize(configObj, defaultsObj);

  const result: Record<string, unknown> = {
    b4_version: import.meta.env.VITE_APP_VERSION || "dev",
  };

  for (const key of Object.keys(configObj)) {
    if (skip.has(key)) continue;
    if (alwaysInclude.has(key)) {
      result[key] = configObj[key];
      continue;
    }
    const stripped = stripDefaults(configObj[key], defaultsObj[key]);
    if (stripped !== undefined) {
      result[key] = stripped;
    }
  }
  sparseFragmentOrders(result, configObj);

  if (isPlainObject(result.targets)) {
    delete result.targets.source_ips;
    delete result.targets.source_devices;
    delete result.targets.ip_priority;
  }
  if ((config.targets.source_devices ?? []).length > 0 || (config.targets.source_ips ?? []).length > 0) {
    delete result.dscp;
  }

  if (isPlainObject(result.discovery)) {
    const discovery = result.discovery;
    delete discovery.watchdog;
    if (Array.isArray(discovery.urls) && discovery.urls.length === 0) {
      delete discovery.urls;
    }
    if (Object.keys(discovery).length === 0) delete result.discovery;
  }
  delete result.escalate;

  return JSON.stringify(result, null, space);
}

export function exportSetGroupJson(
  group: string,
  sets: B4SetConfig[],
  space?: number,
): string {
  const members = sets.map((set) => {
    const { b4_version: _, ...rest } = JSON.parse(exportSetJson(set)) as Record<
      string,
      unknown
    >;
    return rest;
  });
  return JSON.stringify(
    {
      b4_version: import.meta.env.VITE_APP_VERSION || "dev",
      group,
      sets: members,
    },
    null,
    space,
  );
}
