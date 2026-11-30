import { useRef, useState } from "react";
import { Box } from "@mui/material";
import { colors } from "@design";
import {
  ColumnWidths,
  WidthChanges,
  isDrag,
  parseWidths,
  withWidths,
} from "./columnWidths";

const HANDLE_WIDTH = 12;
const KEY_STEP = 16;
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
  const drag = useRef({ x: 0, width: 0, held: false, moved: false });
  const lastTap = useRef(0);
  const grows = edge === "right" ? 1 : -1;

  const columnWidth = (handle: HTMLElement): number =>
    handle.parentElement?.getBoundingClientRect().width ?? 0;

  const draggedWidth = (x: number): number | null => {
    const from = drag.current;
    if (!from.held) return null;
    if (isDrag(x - from.x)) from.moved = true;
    return from.moved ? from.width + grows * (x - from.x) : null;
  };

  return (
    <Box
      role="separator"
      aria-orientation="vertical"
      aria-label={label}
      title={label}
      tabIndex={0}
      onClick={(e) => {
        e.stopPropagation();
        if (drag.current.moved) return;
        const again = e.timeStamp - lastTap.current < DOUBLE_TAP_MS;
        lastTap.current = again ? 0 : e.timeStamp;
        if (again) onResize(null, true);
      }}
      onPointerDown={(e) => {
        e.preventDefault();
        e.currentTarget.setPointerCapture(e.pointerId);
        drag.current = {
          x: e.clientX,
          width: columnWidth(e.currentTarget),
          held: true,
          moved: false,
        };
      }}
      onPointerMove={(e) => {
        const width = draggedWidth(e.clientX);
        if (width !== null) onResize(width, false);
      }}
      onPointerUp={(e) => {
        const width = draggedWidth(e.clientX);
        drag.current.held = false;
        if (width !== null) onResize(width, true);
      }}
      onPointerCancel={() => {
        drag.current.held = false;
      }}
      onKeyDown={(e) => {
        if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
        e.preventDefault();
        const step = e.key === "ArrowRight" ? KEY_STEP : -KEY_STEP;
        onResize(columnWidth(e.currentTarget) + grows * step, true);
      }}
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
