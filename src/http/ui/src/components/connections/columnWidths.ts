export type ColumnWidths = Record<string, number>;

export const MIN_COLUMN_WIDTH = 40;
export const MAX_COLUMN_WIDTH = 1200;

export const DRAG_THRESHOLD = 4;

export const isDrag = (travel: number): boolean =>
  Math.abs(travel) >= DRAG_THRESHOLD;

export const clampWidth =(width: number): number =>
  Math.round(Math.min(MAX_COLUMN_WIDTH, Math.max(MIN_COLUMN_WIDTH, width)));

export function parseWidths(
  stored: string | null,
  keys: readonly string[],
): ColumnWidths {
  let saved: unknown;
  try {
    saved = JSON.parse(stored ?? "null");
  } catch {
    return {};
  }
  if (typeof saved !== "object" || saved === null) return {};
  const widths: ColumnWidths = {};
  for (const key of keys) {
    const width = (saved as Record<string, unknown>)[key];
    if (typeof width === "number" && Number.isFinite(width)) {
      widths[key] = clampWidth(width);
    }
  }
  return widths;
}

export type WidthChanges = Record<string, number | null>;

export function withWidths(
  widths: ColumnWidths,
  changes: WidthChanges,
): ColumnWidths {
  return Object.fromEntries(
    Object.entries<number | null>({ ...widths, ...changes }).flatMap(
      ([key, width]) => (width === null ? [] : [[key, clampWidth(width)]]),
    ),
  );
}
