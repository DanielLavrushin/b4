import { useLayoutEffect, useRef, useState } from "react";
import { Box } from "@mui/material";
import { colors } from "@design";
import {
  ColumnWidths,
  ColumnDrag,
  MAX_COLUMN_WIDTH,
  MIN_COLUMN_WIDTH,
  WidthChanges,
  beginDrag,
  endDrag,
  keyWidth,
  parseWidths,
  trackDrag,
  withWidths,
} from "./columnWidths";

const HANDLE_WIDTH = 12;
const DOUBLE_TAP_MS = 400;

export function useColumnWidths(storageKey: string, keys: readonly string[]) {
  const [widths, keep] = useState<ColumnWidths>(() => {
    try {
      return parseWidths(localStorage.getItem(storageKey), keys);
    } catch {
      return {};
    }
  });

  const setWidths = (changes: WidthChanges, save: boolean) => {
    const next = withWidths(widths, changes);
    keep(next);
    if (!save) return;
    try {
      localStorage.setItem(storageKey, JSON.stringify(next));
    } catch {
      return;
    }
  };

  return { widths, setWidths };
}

interface ColumnResizerProps {
  label: string;
  edge?: "left" | "right";
  outset?: number;
  onResize: (width: number | null, save: boolean) => void;
}

export const ColumnResizer = ({
  label,
  edge = "right",
  outset = 0,
  onResize,
}: ColumnResizerProps) => {
  const drag = useRef<ColumnDrag | null>(null);
  const lastTap = useRef(0);
  const handle = useRef<HTMLDivElement>(null);
  const grows = edge === "right" ? 1 : -1;

  const columnWidth = (el: HTMLElement): number =>
    el.parentElement?.getBoundingClientRect().width ?? 0;

  const announce = () => {
    const el = handle.current;
    if (el) el.setAttribute("aria-valuenow", String(Math.round(columnWidth(el))));
  };

  useLayoutEffect(announce, []);

  const finish = () => {
    const width = drag.current ? endDrag(drag.current) : null;
    if (width === null) return;
    onResize(width, true);
    requestAnimationFrame(announce);
  };

  return (
    <Box
      ref={handle}
      role="separator"
      aria-orientation="vertical"
      aria-valuemin={MIN_COLUMN_WIDTH}
      aria-valuemax={MAX_COLUMN_WIDTH}
      aria-label={label}
      title={label}
      tabIndex={0}
      onClick={(e) => {
        e.stopPropagation();
        if (drag.current?.moved) return;
        const again = e.timeStamp - lastTap.current < DOUBLE_TAP_MS;
        lastTap.current = again ? 0 : e.timeStamp;
        if (!again) return;
        onResize(null, true);
        requestAnimationFrame(announce);
      }}
      onPointerDown={(e) => {
        const started = beginDrag(
          e.button,
          e.clientX,
          columnWidth(e.currentTarget),
        );
        if (!started) return;
        e.preventDefault();
        e.currentTarget.setPointerCapture(e.pointerId);
        drag.current = started;
      }}
      onPointerMove={(e) => {
        const held = drag.current;
        if (held && trackDrag(held, e.clientX, grows)) {
          onResize(held.last, false);
        }
      }}
      onPointerUp={(e) => {
        if (drag.current) trackDrag(drag.current, e.clientX, grows);
        finish();
      }}
      onPointerCancel={finish}
      onLostPointerCapture={finish}
      onKeyDown={(e) => {
        const width = keyWidth(e.key, columnWidth(e.currentTarget), grows);
        if (width === undefined) return;
        e.preventDefault();
        onResize(width, true);
        requestAnimationFrame(announce);
      }}
      onFocus={announce}
      sx={{
        position: "absolute",
        top: 0,
        bottom: 0,
        [edge]: -outset,
        width: HANDLE_WIDTH,
        cursor: "col-resize",
        touchAction: "none",
        zIndex: 1,
        outline: "none",
        "&::after": {
          content: '""',
          position: "absolute",
          top: 6,
          bottom: 6,
          [edge]: outset ? HANDLE_WIDTH / 2 - 1 : 0,
          width: 2,
          bgcolor: colors.border.default,
          transition: "background-color 120ms ease",
        },
        "&:hover::after, &:active::after, &:focus-visible::after": {
          bgcolor: colors.secondary,
        },
      }}
    />
  );
};
