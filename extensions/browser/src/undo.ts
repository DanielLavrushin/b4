import type { HubOffer, Moved } from "./api";

export interface UndoSet {
  id: string;
  name: string;
  revision?: string;
}

export interface Undo {
  kind: "delete" | "off";
  id: string;
  name: string;
  revision?: string;
  moved?: Moved[];
  hub?: string;
  next?: HubOffer[];
  preset?: string;
  sets?: UndoSet[];
}

export const keptKey = (tabId: number) => `kept:${tabId}`;

export const inScope = (
  kept: { page: string; address?: string; profile?: string },
  address: string,
  page: string,
  profile: string,
): boolean => kept.page === page && kept.address === address && kept.profile === profile;

export const aside = (kept: { page: string; profile?: string }, page: string, profile: string): boolean =>
  kept.page === page && kept.profile !== profile;

export const returned = (moved: Moved[] | undefined, sets: ReadonlySet<string>): Moved[] =>
  (moved ?? []).filter((m) => !!m.set_id && sets.has(m.set_id));

export const undoSets = (undo: Undo): UndoSet[] =>
  undo.sets ?? [{ id: undo.id, name: undo.name, revision: undo.revision }];

export const changedSet = (undo: Undo, revisions: Readonly<Record<string, string | undefined>>): UndoSet | undefined =>
  undo.kind === "delete" ? undoSets(undo).find((s) => !s.revision || s.revision !== revisions[s.id]) : undefined;

export function undoRequest(
  undo: Undo,
  revisions: Readonly<Record<string, string | undefined>> = {},
): { path: string; body: unknown } | null {
  if (undo.kind === "off") return { path: "/api/sets/batch-set-enabled", body: { ids: [undo.id], enabled: false } };
  if (changedSet(undo, revisions)) return null;
  return { path: "/api/sets/batch-delete", body: { ids: undoSets(undo).map((s) => s.id), restore: undo.moved ?? [] } };
}
