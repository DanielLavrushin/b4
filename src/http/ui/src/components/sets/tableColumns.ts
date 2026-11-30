import type { FacetKey } from "./facets";

export type SetColumnKey =
  | "handle"
  | "index"
  | "enabled"
  | "name"
  | "target"
  | "split"
  | "fake"
  | "route"
  | "actions";

interface SetColumn {
  key: SetColumnKey;
  width: string;
  from?: number;
  label?: string;
  facet?: FacetKey;
}

export const TABLE_BAND_ROOM = 30;
export const SET_ROW_MIN_HEIGHT = 44;
export const SET_MARK_SIZE = 21;
export const SET_NAME_LINE = 21;
export const SET_CELL_PADDING = 8;

export const SET_COLUMNS: SetColumn[] = [
  { key: "handle", width: "36px" },
  { key: "index", width: "34px", from: 480 },
  { key: "enabled", width: "48px" },
  {
    key: "name",
    width: "minmax(90px, 1.6fr)",
    label: "sets.manager.columnName",
  },
  {
    key: "target",
    width: "minmax(150px, 2fr)",
    from: 480,
    label: "sets.card.f.target",
    facet: "target",
  },
  {
    key: "split",
    width: "116px",
    from: 760,
    label: "sets.card.f.split",
    facet: "split",
  },
  {
    key: "fake",
    width: "minmax(155px, 1.1fr)",
    from: 850,
    label: "sets.card.f.fake",
    facet: "fake",
  },
  {
    key: "route",
    width: "minmax(130px, 2fr)",
    from: 640,
    label: "sets.card.f.route",
    facet: "route",
  },
  { key: "actions", width: "84px" },
];

const wider = (from: number) => `@container (min-width: ${from}px)`;

const templateAt = (width: number): string =>
  SET_COLUMNS.filter((column) => (column.from ?? 0) <= width)
    .map((column) => column.width)
    .join(" ");

const steps = [
  ...new Set(SET_COLUMNS.flatMap((column) => column.from ?? [])),
].sort((a, b) => a - b);

export const setTableSx = { containerType: "inline-size" };

export const setRowGridSx = {
  display: "grid",
  alignItems: "center",
  gridTemplateColumns: templateAt(0),
  ...Object.fromEntries(
    steps.map((from) => [wider(from), { gridTemplateColumns: templateAt(from) }]),
  ),
};

const fromOf = (key: SetColumnKey): number | undefined =>
  SET_COLUMNS.find((column) => column.key === key)?.from;

export const setColumnWidth = (key: SetColumnKey): string =>
  SET_COLUMNS.find((column) => column.key === key)?.width ?? "auto";

export const setCellSx = (key: SetColumnKey) => {
  const from = fromOf(key);
  return from
    ? { display: "none", [wider(from)]: { display: "flex" } }
    : { display: "flex" };
};

export const whileColumnHiddenSx = (key: SetColumnKey) => {
  const from = fromOf(key);
  return from
    ? { display: "block", [wider(from)]: { display: "none" } }
    : { display: "none" };
};
