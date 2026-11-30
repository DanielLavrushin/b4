import type { ParsedLog } from "../../hooks/useDomainActions";
import type { AsnLabels } from "../../utils/asn";
import type { ColumnWidths, WidthChanges } from "./columnWidths";

export const ROW_HEIGHT = 41;
const OVERSCAN = 5;
export const COLUMN_WIDTHS: (number | string | undefined)[] = [
  110,
  "12%",
  "12%",
  "32%",
  "10%",
  undefined,
];
export const TABLE_MIN_WIDTH = { xs: 1420, lg: 980 };
export const RAW_COLUMNS = [
  "timestamp",
  "protocol",
  "set",
  "domain",
  "source",
  "destination",
] as const;
export const RESIZABLE_RAW_COLUMNS = RAW_COLUMNS.slice(0, -1);
export const LAST_COLUMN_MIN_WIDTH = 200;

export function columnsToMeasure(
  dragged: ColumnWidths,
  pinned: ColumnWidths,
  column: string,
  width: number | null,
): (typeof RESIZABLE_RAW_COLUMNS)[number][] {
  if (width === null) return [];
  return RESIZABLE_RAW_COLUMNS.filter(
    (key) =>
      key !== column &&
      dragged[key] === undefined &&
      pinned[key] === undefined,
  );
}

export function resizeRawColumn(
  dragged: ColumnWidths,
  pinned: ColumnWidths,
  column: string,
  width: number | null,
  measured: ColumnWidths,
): { dragged: WidthChanges; pinned: WidthChanges } {
  if (width === null) {
    const othersDragged = Object.keys(dragged).some((key) => key !== column);
    const released = othersDragged ? [column] : Object.keys(pinned);
    return {
      dragged: { [column]: null },
      pinned: Object.fromEntries(released.map((key) => [key, null])),
    };
  }
  const pins: WidthChanges = { [column]: null };
  for (const [key, current] of Object.entries(measured)) {
    const free = dragged[key] === undefined && pinned[key] === undefined;
    if (key !== column && free) pins[key] = current;
  }
  return { dragged: { [column]: width }, pinned: pins };
}

export function tableMinWidth(widths: ColumnWidths): { xs: number; lg: number } {
  let fixed = LAST_COLUMN_MIN_WIDTH;
  let share = 0;
  COLUMN_WIDTHS.forEach((standard, i) => {
    const width = widths[RAW_COLUMNS[i]] ?? standard;
    if (typeof width === "number") fixed += width;
    else if (width) share += parseFloat(width) / 100;
  });
  const needed = Math.ceil(fixed / (1 - share));
  return {
    xs: Math.max(TABLE_MIN_WIDTH.xs, needed),
    lg: Math.max(TABLE_MIN_WIDTH.lg, needed),
  };
}

interface RowInputs {
  log: ParsedLog;
  enrichingIps: Set<string>;
  asnLabels: AsnLabels;
}

export const sameRow = (prev: RowInputs, next: RowInputs): boolean =>
  prev.log.raw === next.log.raw &&
  prev.log.deviceName === next.log.deviceName &&
  prev.enrichingIps === next.enrichingIps &&
  prev.asnLabels === next.asnLabels;

export function visibleRange(
  scrollTop: number,
  viewportHeight: number,
  count: number,
): { start: number; end: number } {
  const size = Math.ceil(viewportHeight / ROW_HEIGHT) + OVERSCAN * 2;
  const start = Math.max(
    0,
    Math.min(Math.floor(scrollTop / ROW_HEIGHT) - OVERSCAN, count - size),
  );
  return { start, end: Math.min(count, start + size) };
}
