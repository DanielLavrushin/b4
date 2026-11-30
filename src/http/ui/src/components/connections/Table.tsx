import { useRef, useState, useEffect, useCallback, useMemo, memo } from "react";
import {
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  Typography,
  Stack,
  Box,
  Tooltip,
  CircularProgress,
} from "@mui/material";
import { AddIcon, NetworkIcon } from "@b4.icons";
import { SortableTableCell, SortDirection } from "@common/SortableTableCell";
import { ProtocolChip } from "@common/ProtocolChip";
import { colors } from "@design";
import { B4Badge } from "@common/B4Badge";
import { AsnLabels, stripPort } from "@utils";
import { ParsedLog } from "@b4.connections";
import { useTranslation } from "react-i18next";
import { ColumnResizer, useColumnWidths } from "./ColumnResizer";
import type { ColumnWidths } from "./columnWidths";
import {
  COLUMN_WIDTHS,
  RAW_COLUMNS,
  RESIZABLE_RAW_COLUMNS,
  ROW_HEIGHT,
  columnsToMeasure,
  resizeRawColumn,
  sameRow,
  tableMinWidth,
  visibleRange,
} from "./rawTable";

export type SortColumn =
  | "timestamp"
  | "set"
  | "protocol"
  | "domain"
  | "source"
  | "destination";

interface DomainsTableProps {
  data: ParsedLog[];
  sortColumn: SortColumn | null;
  sortDirection: SortDirection;
  onSort: (column: SortColumn) => void;
  onDomainClick: (domain: string) => void;
  onIpClick: (ip: string) => void;
  onEnrichIp: (ip: string) => Promise<void>;
  onDeleteAsn: (asnId: string) => void;
  enrichingIps: Set<string>;
  asnLabels: AsnLabels;
  onScrollStateChange: (isAtBottom: boolean) => void;
}


const TableRowMemo = memo<{
  log: ParsedLog;
  onDomainClick: (domain: string) => void;
  onIpClick: (ip: string) => void;
  onEnrichIp: (ip: string) => Promise<void>;
  onDeleteAsn: (asnId: string) => void;
  enrichingIps: Set<string>;
  asnLabels: AsnLabels;
}>(
  ({
    log,
    onDomainClick,
    onIpClick,
    onEnrichIp,
    onDeleteAsn,
    enrichingIps,
    asnLabels,
  }) => {
    const { t } = useTranslation();
    const asnInfo = useMemo(
      () => (log.destination ? asnLabels.find(log.destination) : null),
      [log.destination, asnLabels],
    );

    const isEnriching = enrichingIps.has(stripPort(log.destination));

    return (
      <TableRow
        sx={{
          height: ROW_HEIGHT,
          "&:hover": {
            bgcolor: colors.accent.primaryStrong,
          },
        }}
      >
        <TableCell
          sx={{
            color: "text.secondary",
            fontFamily: "monospace",
            fontSize: 12,
            borderBottom: `1px solid ${colors.border.light}`,
            py: 1,
          }}
        >
          {log.timestamp.split(" ")[1]}
        </TableCell>
        <TableCell
          sx={{
            borderBottom: `1px solid ${colors.border.light}`,
            py: 1,
          }}
        >
          <ProtocolChip protocol={log.protocol} flags={log.flags} />
        </TableCell>
        <TableCell
          sx={{
            borderBottom: `1px solid ${colors.border.light}`,
            py: 1,
          }}
        >
          {(log.ipSet || log.hostSet) && (
            <Tooltip title={log.ipSet || log.hostSet} placement="top" arrow>
              <B4Badge color="secondary" label={log.ipSet || log.hostSet} />
            </Tooltip>
          )}
        </TableCell>
        <TableCell
          sx={{
            color: "text.primary",
            borderBottom: `1px solid ${colors.border.light}`,
            cursor: log.domain && !log.hostSet ? "pointer" : "default",
            py: 1,
            "&:hover":
              log.domain && !log.hostSet
                ? {
                    bgcolor: colors.accent.primary,
                    color: colors.secondary,
                  }
                : {},
          }}
          onClick={() =>
            log.domain && !log.hostSet && onDomainClick(log.domain)
          }
        >
          <Stack direction="row" spacing={1} alignItems="center">
            {log.tls && (
              <B4Badge
                variant="outlined"
                color="primary"
                label={log.tls}
                sx={{ flexShrink: 0 }}
              />
            )}
            {log.domain && (
              <Tooltip title={log.domain} placement="top" arrow>
                <Typography noWrap>{log.domain}</Typography>
              </Tooltip>
            )}
            <Box sx={{ flex: 1 }} />
            {log.domain && !log.hostSet && (
              <AddIcon
                sx={{
                  fontSize: 16,
                  bgcolor: `${colors.secondary}88`,
                  color: colors.background.default,
                  borderRadius: "50%",
                  cursor: "pointer",
                  "&:hover": {
                    bgcolor: colors.secondary,
                  },
                }}
              />
            )}
          </Stack>
        </TableCell>
        <TableCell
          sx={{
            color: "text.secondary",
            fontFamily: "monospace",
            fontSize: 12,
            borderBottom: `1px solid ${colors.border.light}`,
            py: 1,
          }}
        >
          <Tooltip
            title={
              log.deviceName ? `${log.deviceName} (${log.source})` : log.source
            }
            placement="top"
            arrow
          >
            {log.deviceName ? (
              <B4Badge label={log.deviceName} color="primary" />
            ) : (
              <span>{log.source}</span>
            )}
          </Tooltip>
        </TableCell>
        <TableCell
          sx={{
            color: "text.primary",
            borderBottom: `1px solid ${colors.border.light}`,
            py: 1,
          }}
        >
          <Stack direction="row" spacing={1} alignItems="center">
            <Box
              sx={{
                flexShrink: 0,
                cursor: log.ipSet ? "default" : "pointer",
                "&:hover": log.ipSet
                  ? {}
                  : {
                      bgcolor: colors.accent.primary,
                      color: colors.secondary,
                    },
              }}
              onClick={() =>
                log.destination && !log.ipSet && onIpClick(log.destination)
              }
            >
              {log.destination}
            </Box>
            {asnInfo ? (
              <Tooltip title={asnInfo.name} placement="top" arrow>
                <B4Badge
                  variant="outlined"
                  color="primary"
                  label={asnInfo.name}
                  onDelete={() => onDeleteAsn(asnInfo.id)}
                />
              </Tooltip>
            ) : (
              log.destination && (
                <Tooltip
                  title={t("connections.table.enrichAsn")}
                  placement="top"
                  arrow
                >
                  {isEnriching ? (
                    <CircularProgress
                      size={14}
                      sx={{ color: colors.secondary }}
                    />
                  ) : (
                    <NetworkIcon
                      onClick={(e) => {
                        e.stopPropagation();
                        void onEnrichIp(log.destination);
                      }}
                      sx={{
                        fontSize: 16,
                        color: `${colors.secondary}88`,
                        cursor: "pointer",
                        "&:hover": {
                          color: colors.secondary,
                        },
                      }}
                    />
                  )}
                </Tooltip>
              )
            )}
            <Box sx={{ flex: 1 }} />
            {!log.ipSet && (
              <AddIcon
                onClick={() => onIpClick(log.destination)}
                sx={{
                  fontSize: 16,
                  bgcolor: `${colors.secondary}88`,
                  color: colors.background.default,
                  borderRadius: "50%",
                  cursor: "pointer",
                  "&:hover": {
                    bgcolor: colors.secondary,
                  },
                }}
              />
            )}
          </Stack>
        </TableCell>
      </TableRow>
    );
  },
  sameRow,
);

TableRowMemo.displayName = "TableRowMemo";

export const DomainsTable = ({
  data,
  sortColumn,
  sortDirection,
  onSort,
  onDomainClick,
  onIpClick,
  onEnrichIp,
  onDeleteAsn,
  enrichingIps,
  asnLabels,
  onScrollStateChange,
}: DomainsTableProps) => {
  const { t } = useTranslation();
  const containerRef = useRef<HTMLDivElement>(null);
  const [scrollTop, setScrollTop] = useState(0);
  const [containerHeight, setContainerHeight] = useState(600);
  const headRow = useRef<HTMLTableRowElement>(null);
  const dragged = useColumnWidths(
    "b4_connections_raw_columns",
    RESIZABLE_RAW_COLUMNS,
  );
  const pinned = useColumnWidths(
    "b4_connections_raw_pins",
    RESIZABLE_RAW_COLUMNS,
  );
  const widths = { ...pinned.widths, ...dragged.widths };
  const resize = (column: string, width: number | null, save: boolean) => {
    const measured: ColumnWidths = {};
    for (const key of columnsToMeasure(dragged.widths, pinned.widths, column, width)) {
      const cell = headRow.current?.children[RAW_COLUMNS.indexOf(key)];
      if (cell) measured[key] = cell.getBoundingClientRect().width;
    }
    const next = resizeRawColumn(
      dragged.widths,
      pinned.widths,
      column,
      width,
      measured,
    );
    dragged.setWidths(next.dragged, save);
    pinned.setWidths(next.pinned, save);
  };
  const headers: [SortColumn, string][] = [
    ["timestamp", t("connections.table.time")],
    ["protocol", t("connections.table.protocol")],
    ["set", t("connections.table.set")],
    ["domain", t("connections.table.domain")],
    ["source", t("connections.table.source")],
    ["destination", t("connections.table.destination")],
  ];

  const { start: startIndex, end: endIndex } = visibleRange(
    scrollTop,
    containerHeight,
    data.length,
  );

  const visibleData = useMemo(
    () => data.slice(startIndex, endIndex),
    [data, startIndex, endIndex],
  );

  const handleScroll = useCallback(
    (e: React.UIEvent<HTMLDivElement>) => {
      const target = e.currentTarget;
      setScrollTop(target.scrollTop);

      const isAtBottom =
        target.scrollHeight - target.scrollTop - target.clientHeight < 50;
      onScrollStateChange(isAtBottom);
    },
    [onScrollStateChange],
  );

  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;

    const observer = new ResizeObserver((entries) => {
      for (const entry of entries) {
        setContainerHeight(entry.contentRect.height);
      }
    });

    observer.observe(container);
    setContainerHeight(container.clientHeight);

    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;

    requestAnimationFrame(() => {
      const isAtBottom =
        container.scrollHeight - container.scrollTop - container.clientHeight <
        100;
      if (isAtBottom) {
        container.scrollTop = container.scrollHeight;
        setScrollTop(container.scrollTop);
      }
    });
  }, [data.length]);

  return (
    <TableContainer
      ref={containerRef}
      onScroll={handleScroll}
      sx={{
        flex: 1,
        backgroundColor: colors.background.dark,
        overflow: "auto",
      }}
    >
      <Table
        stickyHeader
        size="small"
        sx={{
          tableLayout: "fixed",
          minWidth: tableMinWidth(widths),
          "& .MuiTableCell-root": {
            whiteSpace: "nowrap",
            overflow: "hidden",
            textOverflow: "ellipsis",
          },
          "& td .MuiChip-root, & td .MuiStack-root": { minWidth: 0 },
        }}
      >
        <colgroup>
          {RAW_COLUMNS.map((column, i) => (
            <col
              key={column}
              style={{ width: widths[column] ?? COLUMN_WIDTHS[i] }}
            />
          ))}
        </colgroup>
        <TableHead>
          <TableRow ref={headRow}>
            {headers.map(([column, label], i) => (
              <SortableTableCell
                key={column}
                label={label}
                active={sortColumn === column}
                direction={sortColumn === column ? sortDirection : null}
                onSort={() => onSort(column)}
              >
                {i < RESIZABLE_RAW_COLUMNS.length && (
                  <ColumnResizer
                    label={t("connections.table.resizeColumn", {
                      column: label,
                    })}
                    onResize={(width, save) => resize(column, width, save)}
                  />
                )}
              </SortableTableCell>
            ))}
          </TableRow>
        </TableHead>
        <TableBody>
          {startIndex > 0 && (
            <TableRow>
              <TableCell
                colSpan={6}
                style={{ height: startIndex * ROW_HEIGHT }}
                sx={{ p: 0, border: "none" }}
              />
            </TableRow>
          )}

          {visibleData.map((log) => (
            <TableRowMemo
              key={log.raw}
              log={log}
              onDomainClick={onDomainClick}
              onIpClick={onIpClick}
              onEnrichIp={onEnrichIp}
              onDeleteAsn={onDeleteAsn}
              enrichingIps={enrichingIps}
              asnLabels={asnLabels}
            />
          ))}

          {endIndex < data.length && (
            <TableRow>
              <TableCell
                colSpan={6}
                style={{ height: (data.length - endIndex) * ROW_HEIGHT }}
                sx={{ p: 0, border: "none" }}
              />
            </TableRow>
          )}
        </TableBody>
      </Table>
      {data.length === 0 && (
        <Typography
          variant="body2"
          sx={{
            position: "sticky",
            left: 0,
            py: 4,
            textAlign: "center",
            color: "text.secondary",
            fontStyle: "italic",
          }}
        >
          {t("connections.table.waitingForPackets")}
        </Typography>
      )}
    </TableContainer>
  );
};
