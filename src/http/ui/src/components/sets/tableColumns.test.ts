import { test } from "node:test";
import assert from "node:assert/strict";
import {
  SET_CELL_PADDING,
  SET_COLUMNS,
  SET_MARK_SIZE,
  SET_MARKS_PER_LINE,
  SET_ROW_MIN_HEIGHT,
  setCellSx,
  setRowGridSx,
} from "./tableColumns";

const NARROWEST_TABLE = 268;
const MARK_KINDS = 6;
const ROW_BORDER = 1;

const narrowest = (width: string) => Number(/(\d+)px/.exec(width)?.[1]);

const steps = [
  NARROWEST_TABLE,
  ...SET_COLUMNS.flatMap((column) => column.from ?? []),
];

void test("a row fits its table at every width where a column appears", () => {
  for (const width of steps) {
    const needed = SET_COLUMNS.filter((column) => (column.from ?? 0) <= width)
      .map((column) => narrowest(column.width))
      .reduce((sum, px) => sum + px, 0);
    assert.ok(needed <= width, `${needed}px of columns in a ${width}px table`);
  }
});

void test("a column and its cells appear at the same table width", () => {
  const grid = setRowGridSx as Record<string, unknown>;
  for (const column of SET_COLUMNS) {
    const rule = `@container (min-width: ${column.from}px)`;
    const cell = setCellSx(column.key) as Record<string, unknown>;
    if (column.from === undefined) {
      assert.equal(cell.display, "flex", column.key);
      continue;
    }
    assert.equal(cell.display, "none", column.key);
    assert.deepEqual(cell[rule], { display: "flex" }, column.key);
    assert.ok(rule in grid, `${column.key} has no grid template at ${rule}`);
  }
});

void test("a full line of marks fits the narrowest name cell", () => {
  const name = SET_COLUMNS.find((column) => column.key === "name");
  const inside = narrowest(name?.width ?? "") - 2 * SET_CELL_PADDING;
  const line = SET_MARKS_PER_LINE * SET_MARK_SIZE;
  assert.ok(line <= inside, `${line}px of marks in ${inside}px`);
});

void test("one mark of every kind fits a row without making it taller", () => {
  const lines = Math.ceil(MARK_KINDS / SET_MARKS_PER_LINE);
  assert.ok(lines * SET_MARK_SIZE <= SET_ROW_MIN_HEIGHT - ROW_BORDER);
});
