import type { Moved } from "./api";

export interface Undo {
  kind: "delete" | "off";
  id: string;
  name: string;
  revision?: string;
  moved?: Moved[];
  hub?: string;
  preset?: string;
}

export const keptKey = (tabId: number) => `kept:${tabId}`;

export const returned = (moved: Moved[] | undefined, sets: ReadonlySet<string>): Moved[] =>
  (moved ?? []).filter((m) => !!m.set_id && sets.has(m.set_id));

export function undoRequest(undo: Undo, revision?: string): { path: string; body: unknown } | null {
  if (undo.kind === "off") return { path: "/api/sets/batch-set-enabled", body: { ids: [undo.id], enabled: false } };
  if (!undo.revision || undo.revision !== revision) return null;
  return { path: "/api/sets/batch-delete", body: { ids: [undo.id], restore: undo.moved ?? [] } };
}
