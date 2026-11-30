import type { ColumnWidths } from "../columnWidths";

export const GROUP_COLUMN_GAP = 12;
const GROUP_ROW_PADDING = 16;
const DOMAIN_MIN_WIDTH = 118;
const DESTINATION_MIN_WIDTH = 88;

export const GROUP_COLUMN_WIDTHS = {
  protocol: 96,
  set: 130,
  source: 100,
  activity: 120,
} as const;

export type GroupColumnKey =
  | keyof typeof GROUP_COLUMN_WIDTHS
  | "domain"
  | "destination";

export const RESIZABLE_GROUP_COLUMNS: GroupColumnKey[] = [
  "protocol",
  "domain",
  "set",
  "source",
  "activity",
];

const AGG_SORT_COLUMNS: GroupColumnKey[] = [
  "protocol",
  "domain",
  "destination",
  "set",
  "source",
  "activity",
];

export function savedSortColumn(column: string | null): GroupColumnKey | null {
  const current = column === "packets" ? "activity" : column;
  return AGG_SORT_COLUMNS.find((known) => known === current) ?? null;
}

export const groupRowSx = {
  display: "flex",
  alignItems: "center",
  gap: `${GROUP_COLUMN_GAP}px`,
  px: `${GROUP_ROW_PADDING}px`,
};

export const groupCellSx = (key: GroupColumnKey) => {
  if (key === "destination") return { flex: 1.5, minWidth: 0 };
  if (key === "domain") {
    return { flex: "var(--col-domain, 2 1 0%)", minWidth: 0 };
  }
  return {
    width: `var(--col-${key}, ${GROUP_COLUMN_WIDTHS[key]}px)`,
    flexShrink: 0,
    minWidth: 0,
    overflow: "hidden",
  };
};

export const groupColumnVars = (widths: ColumnWidths): Record<string, string> =>
  Object.fromEntries(
    Object.entries(widths).map(([key, width]) => [
      `--col-${key}`,
      key === "domain" ? `0 0 ${width}px` : `${width}px`,
    ]),
  );

export function nextScrollLeft(
  edge: "left" | "right" | undefined,
  left: number,
  before: number,
  after: number,
  viewport: number,
): number {
  if (edge !== "left") return left;
  return left + Math.max(0, after - viewport) - Math.max(0, before - viewport);
}

export function groupRowMinWidth(widths: ColumnWidths): number {
  const fixed = Object.entries(GROUP_COLUMN_WIDTHS).reduce(
    (sum, [key, standard]) => sum + (widths[key] ?? standard),
    0,
  );
  const gaps = (Object.keys(GROUP_COLUMN_WIDTHS).length + 1) * GROUP_COLUMN_GAP;
  return (
    fixed +
    (widths.domain ?? DOMAIN_MIN_WIDTH) +
    DESTINATION_MIN_WIDTH +
    gaps +
    2 * GROUP_ROW_PADDING
  );
}
