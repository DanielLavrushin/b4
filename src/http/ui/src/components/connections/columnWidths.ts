export type ColumnWidths = Record<string, number>;

export const MIN_COLUMN_WIDTH = 40;
export const MAX_COLUMN_WIDTH = 4000;

export const DRAG_THRESHOLD = 4;
export const KEY_STEP = 16;

export const isDrag = (travel: number): boolean =>
  Math.abs(travel) >= DRAG_THRESHOLD;

export interface ColumnDrag {
  x: number;
  width: number;
  last: number;
  held: boolean;
  moved: boolean;
}

export function beginDrag(
  button: number,
  x: number,
  width: number,
): ColumnDrag | null {
  if (button !== 0) return null;
  return { x, width, last: width, held: true, moved: false };
}

export function trackDrag(drag: ColumnDrag, x: number, grows: 1 | -1): boolean {
  if (!drag.held) return false;
  if (isDrag(x - drag.x)) drag.moved = true;
  if (drag.moved) drag.last = drag.width + grows * (x - drag.x);
  return drag.moved;
}

export function endDrag(drag: ColumnDrag): number | null {
  const width = drag.held && drag.moved ? drag.last : null;
  drag.held = false;
  return width;
}

export function keyWidth(
  key: string,
  width: number,
  grows: 1 | -1,
): number | null | undefined {
  if (key === "Enter") return null;
  if (key === "ArrowRight") return width + grows * KEY_STEP;
  if (key === "ArrowLeft") return width - grows * KEY_STEP;
  return undefined;
}

export const clampWidth = (width: number): number =>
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
