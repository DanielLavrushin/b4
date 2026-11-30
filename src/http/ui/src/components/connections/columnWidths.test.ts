import { test } from "node:test";
import assert from "node:assert/strict";
import {
  ColumnWidths,
  MAX_COLUMN_WIDTH,
  MIN_COLUMN_WIDTH,
  beginDrag,
  endDrag,
  isDrag,
  keyWidth,
  parseWidths,
  trackDrag,
  withWidths,
} from "./columnWidths";
import {
  COLUMN_WIDTHS,
  LAST_COLUMN_MIN_WIDTH,
  RAW_COLUMNS,
  TABLE_MIN_WIDTH,
  columnsToMeasure,
  resizeRawColumn,
  tableMinWidth,
} from "./rawTable";
import {
  GROUP_COLUMN_WIDTHS,
  RESIZABLE_GROUP_COLUMNS,
  groupCellSx,
  groupColumnVars,
  groupRowMinWidth,
  savedSortColumn,
  nextScrollLeft,
} from "./views/groupColumns";

const KEYS = ["domain", "source"];

void test("a hand that shakes by a pixel or two during a click is not dragging", () => {
  assert.equal(isDrag(0), false);
  assert.equal(isDrag(1), false);
  assert.equal(isDrag(-3), false);
  assert.equal(isDrag(4), true);
  assert.equal(isDrag(-40), true);
});

void test("only the primary button starts a drag", () => {
  assert.equal(beginDrag(2, 100, 300), null);
  assert.equal(beginDrag(1, 100, 300), null);
  assert.deepEqual(beginDrag(0, 100, 300), {
    x: 100,
    width: 300,
    last: 300,
    held: true,
    moved: false,
  });
});

void test("a drag grows a column from its right edge and shrinks it from its left", () => {
  const right = beginDrag(0, 100, 300);
  const left = beginDrag(0, 100, 300);
  assert.ok(right && left);
  assert.equal(trackDrag(right, 150, 1), true);
  assert.equal(trackDrag(left, 150, -1), true);
  assert.equal(endDrag(right), 350);
  assert.equal(endDrag(left), 250);
});

void test("a drag that is cancelled or loses the pointer keeps the width on screen and stops", () => {
  const drag = beginDrag(0, 100, 300);
  assert.ok(drag);
  trackDrag(drag, 160, 1);
  assert.equal(endDrag(drag), 360);
  assert.equal(endDrag(drag), null);
  assert.equal(trackDrag(drag, 400, 1), false);
  assert.equal(drag.last, 360);
});

void test("a press released without a drag saves nothing", () => {
  const drag = beginDrag(0, 100, 300);
  assert.ok(drag);
  assert.equal(trackDrag(drag, 102, 1), false);
  assert.equal(endDrag(drag), null);
});

void test("the keyboard moves a column edge with the arrows and restores the width with Enter", () => {
  assert.equal(keyWidth("ArrowRight", 300, 1), 316);
  assert.equal(keyWidth("ArrowLeft", 300, 1), 284);
  assert.equal(keyWidth("ArrowRight", 300, -1), 284);
  assert.equal(keyWidth("ArrowLeft", 300, -1), 316);
  assert.equal(keyWidth("Enter", 300, 1), null);
  assert.equal(keyWidth("Tab", 300, 1), undefined);
});

void test("saved widths that are broken, unknown or not numbers are dropped", () => {
  assert.deepEqual(parseWidths(null, KEYS), {});
  assert.deepEqual(parseWidths("{not json", KEYS), {});
  assert.deepEqual(parseWidths("[300]", KEYS), {});
  assert.deepEqual(
    parseWidths('{"domain":320.4,"source":"90","other":500}', KEYS),
    { domain: 320 },
  );
});

void test("a saved or dragged width stays between the limits", () => {
  assert.deepEqual(parseWidths('{"domain":1,"source":99999}', KEYS), {
    domain: MIN_COLUMN_WIDTH,
    source: MAX_COLUMN_WIDTH,
  });
  assert.deepEqual(withWidths({}, { domain: -50 }), {
    domain: MIN_COLUMN_WIDTH,
  });
});

void test("a raw feed column measured on an 8K screen is pinned at its real width", () => {
  const table = 7680 - 290;
  const domain = Math.round(table * 0.32);
  assert.deepEqual(withWidths({}, { domain }), { domain });
});

void test("restoring a column removes only its width", () => {
  assert.deepEqual(withWidths({ domain: 300, source: 90 }, { domain: null }), {
    source: 90,
  });
});

void test("a drag that pins the other raw feed columns keeps them and adds no width of its own", () => {
  const pinned = withWidths(
    { set: 150 },
    { timestamp: 110, protocol: 144.2, source: 120, domain: 584 },
  );
  assert.deepEqual(pinned, {
    set: 150,
    timestamp: 110,
    protocol: 144,
    source: 120,
    domain: 584,
  });
  const sum = 110 + 144 + 150 + 584 + 120;
  assert.equal(tableMinWidth(pinned).xs, TABLE_MIN_WIDTH.xs);
  assert.equal(tableMinWidth(pinned).lg, sum + LAST_COLUMN_MIN_WIDTH);
});

const MEASURED = {
  timestamp: 110,
  protocol: 276,
  set: 276,
  domain: 736,
  source: 230,
};

const applied = (
  dragged: ColumnWidths,
  pinned: ColumnWidths,
  column: string,
  width: number | null,
) => {
  const next = resizeRawColumn(dragged, pinned, column, width, MEASURED);
  return {
    dragged: withWidths(dragged, next.dragged),
    pinned: withWidths(pinned, next.pinned),
  };
};

void test("dragging a raw feed column pins the others where they are, apart from the dragged one", () => {
  assert.deepEqual(applied({}, {}, "domain", 756), {
    dragged: { domain: 756 },
    pinned: { timestamp: 110, protocol: 276, set: 276, source: 230 },
  });
});

void test("restoring the only dragged raw feed column releases every pin", () => {
  const after = applied({}, {}, "domain", 756);
  assert.deepEqual(applied(after.dragged, after.pinned, "domain", null), {
    dragged: {},
    pinned: {},
  });
});

void test("restoring one of two dragged raw feed columns keeps the other and the pins", () => {
  const first = applied({}, {}, "domain", 756);
  const second = applied(first.dragged, first.pinned, "set", 200);
  assert.deepEqual(second, {
    dragged: { domain: 756, set: 200 },
    pinned: { timestamp: 110, protocol: 276, source: 230 },
  });
  assert.deepEqual(applied(second.dragged, second.pinned, "domain", null), {
    dragged: { set: 200 },
    pinned: { timestamp: 110, protocol: 276, source: 230 },
  });
});

void test("a pinned raw feed column keeps its pin when the window changes and another column is dragged", () => {
  const first = applied({}, {}, "domain", 756);
  const narrower = resizeRawColumn(first.dragged, first.pinned, "set", 200, {
    ...MEASURED,
    protocol: 150,
  });
  assert.deepEqual(narrower, {
    dragged: { set: 200 },
    pinned: { set: null },
  });
  assert.deepEqual(withWidths(first.pinned, narrower.pinned), {
    timestamp: 110,
    protocol: 276,
    source: 230,
  });
});

void test("a raw feed drag measures the other columns only on its first step", () => {
  assert.deepEqual(columnsToMeasure({}, {}, "domain", 756), [
    "timestamp",
    "protocol",
    "set",
    "source",
  ]);
  const first = applied({}, {}, "domain", 756);
  assert.deepEqual(columnsToMeasure(first.dragged, first.pinned, "domain", 760), []);
  assert.deepEqual(columnsToMeasure(first.dragged, first.pinned, "set", 200), []);
  assert.deepEqual(columnsToMeasure({}, {}, "domain", null), []);
});

void test("without dragged columns the raw feed keeps its usual minimum width", () => {
  assert.deepEqual(tableMinWidth({}), TABLE_MIN_WIDTH);
});

void test("a widened raw feed column scrolls the table instead of squeezing out the destination", () => {
  const widths: ColumnWidths = { domain: 900, set: 300 };
  const table = tableMinWidth(widths).lg;
  const taken = COLUMN_WIDTHS.reduce<number>((sum, standard, i) => {
    const width = widths[RAW_COLUMNS[i]] ?? standard;
    if (typeof width === "number") return sum + width;
    return width ? sum + (parseFloat(width) / 100) * table : sum;
  }, 0);
  assert.ok(table - taken >= LAST_COLUMN_MIN_WIDTH);
});

void test("the aggregated list reads a dragged width and falls back to the usual one", () => {
  assert.deepEqual(groupColumnVars({ set: 200, domain: 400 }), {
    "--col-set": "200px",
    "--col-domain": "0 0 400px",
  });
  assert.deepEqual(groupColumnVars({}), {});
});

void test("a column dragged by its left edge scrolls the list by what no longer fits, so the edge follows the pointer", () => {
  assert.equal(nextScrollLeft("left", 0, 876, 926, 836), 50);
  assert.equal(nextScrollLeft("left", 0, 876, 926, 896), 30);
  assert.equal(nextScrollLeft("left", 0, 876, 926, 1200), 0);
  assert.equal(nextScrollLeft("right", 20, 876, 926, 836), 20);
  assert.equal(nextScrollLeft(undefined, 20, 876, 926, 836), 20);
});

void test("restoring a column widened by its left edge at the scroll end keeps it in view", () => {
  const widened = nextScrollLeft("left", 790, 1626, 1926, 836);
  assert.equal(widened, 1090);
  assert.equal(nextScrollLeft("left", widened, 1926, 1626, 836), 790);
});

void test("an aggregated column narrowed below its content clips it instead of painting over the next column", () => {
  for (const key of ["protocol", "set", "source", "activity"] as const) {
    assert.equal(groupCellSx(key).overflow, "hidden", key);
    assert.equal(groupCellSx(key).minWidth, 0, key);
  }
});

void test("the Protocol header fits its column with the Russian label and the sort arrow", () => {
  const PROTOKOL_WITH_SORT_ARROW = 96;
  assert.ok(GROUP_COLUMN_WIDTHS.protocol >= PROTOKOL_WITH_SORT_ARROW);
});

void test("the aggregated list is as wide as its columns need, 744 px with the usual ones", () => {
  assert.equal(groupRowMinWidth({}), 744);
  assert.equal(groupRowMinWidth({ set: 180 }), 794);
  assert.equal(groupRowMinWidth({ set: 100, source: 80 }), 694);
  assert.equal(groupRowMinWidth({ domain: 1000 }), 744 - 118 + 1000);
});

void test("the aggregated list fits beside the menu and the device list on a 1366 px laptop", () => {
  const LIST_ON_A_1366_LAPTOP = 836;
  assert.ok(groupRowMinWidth({}) <= LIST_ON_A_1366_LAPTOP);
});

void test("a sort saved on a column that is gone falls back: Packets to Activity, Seen to the usual order", () => {
  assert.equal(savedSortColumn("packets"), "activity");
  assert.equal(savedSortColumn("seen"), null);
  assert.equal(savedSortColumn("domain"), "domain");
  assert.equal(savedSortColumn("activity"), "activity");
  assert.equal(savedSortColumn(null), null);
  assert.equal(savedSortColumn("constructor"), null);
});

void test("the widths saved for Packets and Seen are ignored", () => {
  assert.deepEqual(
    parseWidths('{"packets":90,"seen":70,"set":150}', RESIZABLE_GROUP_COLUMNS),
    { set: 150 },
  );
});
