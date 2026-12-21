export type Protocol = "tcp" | "udp";

export type ProtocolView = "drawing" | "settings";

export const PROTOCOL_VIEWS: readonly ProtocolView[] = ["drawing", "settings"];

export const EDITOR_TAB_KEYS = [
  "targets",
  "strategy",
  "routing",
  "escalation",
  "discovery",
  "importExport",
] as const;

export type EditorTabKey = (typeof EDITOR_TAB_KEYS)[number];

export type EditorPlace = { tab: EditorTabKey; protocol?: Protocol; view?: ProtocolView };

export const TAB_INDEX = Object.fromEntries(
  EDITOR_TAB_KEYS.map((key, index) => [key, index]),
) as Record<EditorTabKey, number>;

export function editorPlace(tab: string | null | undefined): EditorPlace | null {
  if (tab === "tcp" || tab === "udp") return { tab: "strategy", protocol: tab, view: "settings" };
  if (tab === "packets") return { tab: "strategy", view: "drawing" };
  const key = EDITOR_TAB_KEYS.find((k) => k === tab);
  return key ? { tab: key } : null;
}

export const PROTOCOL_GROUPS: { key: Protocol; labelKey: string; prefixes: string[] }[] = [
  { key: "tcp", labelKey: "sets.editor.tabs.tcp", prefixes: ["tcp", "fragmentation", "faking", "mss_clamp"] },
  { key: "udp", labelKey: "sets.editor.tabs.udp", prefixes: ["udp"] },
];

export const touches = (paths: Iterable<string>, prefixes: readonly string[]) =>
  [...paths].some((path) => prefixes.some((prefix) => path === prefix || path.startsWith(`${prefix}.`)));
