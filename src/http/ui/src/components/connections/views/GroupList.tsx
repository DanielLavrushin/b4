import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { Box, Stack, TableSortLabel, Typography } from "@mui/material";
import { colors } from "@design";
import { SortDirection } from "@common/SortableTableCell";
import { GroupRow, ROW_HEIGHT } from "./GroupRow";
import type { EnrichedGroup } from "@hooks/useConnectionGroups";
import { useTranslation } from "react-i18next";
import { ColumnResizer, useColumnWidths } from "../ColumnResizer";
import {
  GROUP_COLUMN_GAP,
  GroupColumnKey,
  RESIZABLE_GROUP_COLUMNS,
  groupCellSx,
  groupColumnVars,
  groupRowMinWidth,
  groupRowSx,
  nextScrollLeft,
} from "./groupColumns";

export type AggSortColumn = GroupColumnKey;

interface Props {
  groups: EnrichedGroup[];
  now: number;
  selectedKey: string | null;
  onSelect: (key: string) => void;
  onAddDomain: (domain: string) => void;
  onAddIp: (ip: string) => void;
  onEnrichAsn: (ip: string) => void;
  enrichingIps: Set<string>;
  sortColumn: AggSortColumn | null;
  sortDirection: SortDirection;
  onSort: (column: AggSortColumn) => void;
}

const OVERSCAN = 6;
const HEADER_HEIGHT = 32;

const SortHeader = ({
  column,
  label,
  sortColumn,
  sortDirection,
  onSort,
}: {
  column: AggSortColumn;
  label: string;
  sortColumn: AggSortColumn | null;
  sortDirection: SortDirection;
  onSort: (column: AggSortColumn) => void;
}) => {
  const active = sortColumn === column;
  return (
    <Box sx={{ display: "flex", alignItems: "center", minWidth: 0, overflow: "hidden" }}>
      <TableSortLabel
        active={active}
        direction={active && sortDirection ? sortDirection : "asc"}
        onClick={() => onSort(column)}
        sx={{
          minWidth: 0,
          maxWidth: "100%",
          userSelect: "none",
          color: `${colors.secondary} !important`,
          "&:hover": { color: `${colors.primary} !important` },
          "&.Mui-active": {
            color: `${colors.primary} !important`,
            "& .MuiTableSortLabel-icon": { color: `${colors.primary} !important` },
          },
        }}
      >
        <Typography noWrap sx={{ color: "inherit", fontWeight: 600, fontSize: 14, minWidth: 0 }}>
          {label}
        </Typography>
      </TableSortLabel>
    </Box>
  );
};

export const GroupList = ({
  groups,
  now,
  selectedKey,
  onSelect,
  onAddDomain,
  onAddIp,
  onEnrichAsn,
  enrichingIps,
  sortColumn,
  sortDirection,
  onSort,
}: Props) => {
  const { t } = useTranslation();
  const containerRef = useRef<HTMLDivElement>(null);
  const [scrollTop, setScrollTop] = useState(0);
  const [containerHeight, setContainerHeight] = useState(600);
  const { widths, setWidths } = useColumnWidths(
    "b4_connections_agg_columns",
    RESIZABLE_GROUP_COLUMNS,
  );
  const rowMinWidth = groupRowMinWidth(widths);
  const resized = useRef<{
    edge?: "left" | "right";
    left?: number;
    from: number;
  }>({ from: rowMinWidth });
  useLayoutEffect(() => {
    const box = containerRef.current;
    const { edge, left, from } = resized.current;
    resized.current = { from: rowMinWidth };
    if (box && left !== undefined) {
      box.scrollLeft = nextScrollLeft(edge, left, from, rowMinWidth, box.clientWidth);
    }
  }, [rowMinWidth]);
  const columns: {
    key: GroupColumnKey;
    label: string;
    edge?: "left" | "right";
  }[] = [
    { key: "protocol", label: t("connections.table.protocol"), edge: "right" },
    { key: "domain", label: t("connections.table.domain"), edge: "right" },
    { key: "destination", label: t("connections.table.destination") },
    { key: "set", label: t("connections.table.set"), edge: "left" },
    { key: "source", label: t("connections.table.source"), edge: "left" },
    {
      key: "activity",
      label: t("connections.aggregated.activity"),
      edge: "left",
    },
  ];

  const startIndex = Math.max(0, Math.floor(scrollTop / ROW_HEIGHT) - OVERSCAN);
  const visibleCount = Math.ceil(containerHeight / ROW_HEIGHT) + OVERSCAN * 2;
  const endIndex = Math.min(groups.length, startIndex + visibleCount);
  const visible = useMemo(() => groups.slice(startIndex, endIndex), [groups, startIndex, endIndex]);

  const handleScroll = useCallback((e: React.UIEvent<HTMLDivElement>) => {
    setScrollTop(e.currentTarget.scrollTop);
  }, []);

  useEffect(() => {
    const c = containerRef.current;
    if (!c) return;
    const obs = new ResizeObserver((entries) => {
      for (const e of entries) setContainerHeight(e.contentRect.height);
    });
    obs.observe(c);
    setContainerHeight(c.clientHeight);
    return () => obs.disconnect();
  }, []);

  return (
    <Box
      style={groupColumnVars(widths)}
      sx={{
        flex: 1,
        minWidth: 0,
        display: "flex",
        flexDirection: "column",
        overflow: "hidden",
      }}
    >
      <Box
        ref={containerRef}
        onScroll={handleScroll}
        sx={{
          flex: 1,
          minWidth: 0,
          overflow: "auto",
          bgcolor: colors.background.dark,
        }}
      >
        <Box sx={{ minWidth: rowMinWidth }}>
          <Box
            sx={{
              ...groupRowSx,
              height: HEADER_HEIGHT,
              borderBottom: `2px solid ${colors.border.default}`,
              bgcolor: colors.background.paper,
              color: colors.secondary,
              fontWeight: 600,
              position: "sticky",
              top: 0,
              zIndex: 1,
            }}
          >
            {columns.map(({ key, label, edge }) => (
              <Box
                key={key}
                sx={{ ...groupCellSx(key), position: "relative", overflow: "visible" }}
              >
                <SortHeader
                  column={key}
                  label={label}
                  sortColumn={sortColumn}
                  sortDirection={sortDirection}
                  onSort={onSort}
                />
                {edge && (
                  <ColumnResizer
                    edge={edge}
                    outset={GROUP_COLUMN_GAP}
                    label={t("connections.table.resizeColumn", { column: label })}
                    onResize={(width, save) => {
                      resized.current.edge = edge;
                      resized.current.left = containerRef.current?.scrollLeft;
                      setWidths({ [key]: width }, save);
                    }}
                  />
                )}
              </Box>
            ))}
          </Box>
          {groups.length > 0 && (
            <>
              <Box style={{ height: startIndex * ROW_HEIGHT }} />
              {visible.map((g) => (
                <GroupRow
                  key={g.key}
                  group={g}
                  now={now}
                  selected={selectedKey === g.key}
                  onSelect={onSelect}
                  onAddDomain={onAddDomain}
                  onAddIp={onAddIp}
                  onEnrichAsn={onEnrichAsn}
                  enrichingIps={enrichingIps}
                />
              ))}
              <Box
                style={{ height: Math.max(0, (groups.length - endIndex) * ROW_HEIGHT) }}
              />
            </>
          )}
        </Box>
        {groups.length === 0 && (
          <Stack sx={{ py: 6, alignItems: "center", color: colors.text.disabled }}>
            <Typography sx={{ fontStyle: "italic" }}>
              {t("connections.table.waitingForPackets")}
            </Typography>
          </Stack>
        )}
      </Box>
    </Box>
  );
};
