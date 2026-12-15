import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";
import {
  Box,
  ButtonBase,
  Card,
  CardActionArea,
  CardContent,
  Checkbox,
  Divider,
  IconButton,
  LinearProgress,
  ListItemIcon,
  ListItemText,
  Menu,
  MenuItem,
  Stack,
  Switch,
  Tooltip,
  Typography,
} from "@mui/material";
import {
  AddIcon,
  CategoryIcon,
  ClearIcon,
  CloseIcon,
  CommunityIcon,
  CompareIcon,
  CopyIcon,
  DiscoveryIcon,
  DownloadIcon,
  DragIcon,
  EditIcon,
  EscalateInIcon,
  EscalateOutIcon,
  SetsIcon,
  ShareIcon,
  TelegramIcon,
  WarningIcon,
  WatchdogIcon,
} from "@b4.icons";
import MoreVertIcon from "@mui/icons-material/MoreVert";
import { B4Badge } from "@b4.elements";
import { colors, facets as facetColors, radius, spacing, typography } from "@design";
import { B4SetConfig } from "@models/config";
import { HubVoteKind } from "@models/hub";
import { SetWatchStatus, setWatchBlock, setWatchTone } from "@models/watchdog";
import { formatAsn } from "@models/asn";
import {
  TelegramSetProblem,
  telegramSetProblemText,
} from "@models/telegramSet";
import { useTranslation } from "react-i18next";
import { ApiError } from "@api/apiClient";
import { useSnackbar } from "@context/SnackbarProvider";
import { useHubStatus, useHubVote } from "@hooks/useHub";
import { describeApiError, dscpRefusalText } from "@utils";
import { SetStats } from "./Manager";
import { VoteThumbs } from "./VoteThumbs";
import {
  EditorSection,
  FacetKey,
  SetFacet,
  buildRouteSummary,
  buildSetFacets,
  buildTargetSummary,
  routesViaPins,
} from "./facets";
import { FacetDrawer, SignalRail } from "./SignalRail";
import {
  SET_CELL_PADDING,
  SET_MARK_SIZE,
  SET_NAME_LINE,
  SET_ROW_MIN_HEIGHT,
  SetColumnKey,
  setCellSx,
  setRowGridSx,
  whileColumnHiddenSx,
} from "./tableColumns";

const ROUTE_ICON = 14;
const MENU_GROUPS = 6;

interface EscalationLink {
  id: string;
  name: string;
  blocks?: boolean;
}

interface SetCardProps {
  set: B4SetConfig;
  stats?: SetStats;
  index: number;
  onEdit: (section?: EditorSection) => void;
  onDuplicate: () => void;
  onCompare: () => void;
  onExport: () => void;
  onShare?: () => void;
  onUseForNewSets: () => void;
  onDelete: () => void;
  groups?: string[];
  onMoveToGroup?: (group: string) => void;
  onNewGroup?: () => void;
  onRemoveFromGroup?: () => void;
  onToggleEnabled: (enabled: boolean) => void;
  syncing?: boolean;
  dragHandleProps?: React.HTMLAttributes<HTMLDivElement>;
  selectionMode?: boolean;
  selected?: boolean;
  onSelect?: () => void;
  escalatesTo?: EscalationLink;
  escalatedFrom?: EscalationLink[];
  highlighted?: boolean;
  onEscalationHover?: (setId: string | null) => void;
  onEscalationClick?: (setId: string) => void;
  activeFacet?: FacetKey | null;
  onFacetSelect?: (key: FacetKey) => void;
  onVoted?: () => void;
  watchStatus?: SetWatchStatus;
  watchdogOn?: boolean;
  deviceFilter?: boolean;
  telegramSet?: { problem: TelegramSetProblem | null };
  ratedByGroup?: boolean;
  layout?: "card" | "row";
  grouped?: boolean;
}

const cellTextSx = {
  ...typography.recipes.monoSmall,
  fontSize: typography.sizes.sm,
};

const FacetTip = ({ facet }: { facet: SetFacet }) => (
  <Box sx={{ ...typography.recipes.monoSmall, py: 0.25 }}>
    <Box sx={{ fontWeight: typography.weights.bold, mb: 0.25 }}>
      {facet.label}
    </Box>
    {facet.rows.map((row) => (
      <Box
        key={row.label}
        sx={{
          whiteSpace: "nowrap",
          overflow: "hidden",
          textOverflow: "ellipsis",
        }}
      >
        {row.label}: {row.value}
        {row.muted ? ` (${row.muted})` : ""}
      </Box>
    ))}
  </Box>
);

interface RowCellProps {
  column: SetColumnKey;
  tip?: React.ReactNode;
  onClick?: (e: React.MouseEvent) => void;
  sx?: object;
  children: React.ReactNode;
}

const RowCell = ({ column, tip, onClick, sx, children }: RowCellProps) => {
  const cell = (
    <Box
      role="cell"
      onClick={onClick}
      sx={{
        ...setCellSx(column),
        alignItems: "center",
        gap: 0.75,
        minWidth: 0,
        px: `${SET_CELL_PADDING}px`,
        alignSelf: "stretch",
        ...sx,
      }}
    >
      {children}
    </Box>
  );
  return tip ? (
    <Tooltip title={tip} placement="bottom-start" enterDelay={400}>
      {cell}
    </Tooltip>
  ) : (
    cell
  );
};

export const SetCard = ({
  set,
  stats,
  index,
  onEdit,
  onDuplicate,
  onCompare,
  onExport,
  onShare,
  onUseForNewSets,
  onDelete,
  groups = [],
  onMoveToGroup,
  onNewGroup,
  onRemoveFromGroup,
  onToggleEnabled,
  syncing,
  dragHandleProps,
  selectionMode,
  selected,
  onSelect,
  escalatesTo,
  escalatedFrom,
  highlighted,
  onEscalationHover,
  onEscalationClick,
  activeFacet = null,
  onFacetSelect,
  onVoted,
  watchStatus,
  watchdogOn = true,
  deviceFilter = false,
  telegramSet,
  ratedByGroup = false,
  layout = "card",
  grouped = false,
}: SetCardProps) => {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { showSuccess, showError } = useSnackbar();
  const [menuAnchor, setMenuAnchor] = useState<null | HTMLElement>(null);
  const [railExpanded, setRailExpanded] = useState(false);
  const railTimer = useRef<number | null>(null);
  const hubId = set.hub?.id ?? "";
  const hubStatus = useHubStatus(Boolean(hubId));
  const vote = useHubVote();
  const canVote =
    Boolean(hubId) &&
    !ratedByGroup &&
    set.hub_state === "unmodified" &&
    Boolean(hubStatus.data?.enabled && hubStatus.data?.configured);
  const publishedAsIs = Boolean(hubId) && set.hub_state === "unmodified";

  const castVote = async (kind: HubVoteKind) => {
    try {
      const res = await vote.mutateAsync({ id: hubId, kind });
      showSuccess(res.sent ? t("hub.vote.sent") : t("hub.vote.queued"));
      onVoted?.();
    } catch (e) {
      const code = e instanceof ApiError ? e.code : undefined;
      if (code === "not_applied") showError(t("hub.vote.notApplied"));
      else if (code === "modified") showError(t("hub.vote.modified"));
      else showError(t("hub.vote.failed", { error: describeApiError(e) }));
    }
  };

  const cancelRailRelease = () => {
    if (railTimer.current !== null) {
      window.clearTimeout(railTimer.current);
      railTimer.current = null;
    }
  };

  const holdRail = () => {
    cancelRailRelease();
    setRailExpanded(true);
  };

  const releaseRail = () => {
    cancelRailRelease();
    railTimer.current = window.setTimeout(() => {
      railTimer.current = null;
      setRailExpanded(false);
    }, 260);
  };

  useEffect(() => cancelRailRelease, []);

  const isSelected = !!(selectionMode && selected);
  const borderColor =
    highlighted || isSelected ? colors.secondary : colors.border.default;

  const dscpRefusal = dscpRefusalText(set, deviceFilter, t);
  const facets = buildSetFacets(set, stats, t, escalatesTo?.name, {
    dscpRefusal,
    escalatesToBlocks: escalatesTo?.blocks,
  });
  const openFacet = facets.find((f) => f.key === activeFacet);
  const telegramProblem = telegramSet?.problem ?? null;
  const telegramPorts = [
    set.tcp?.dport_filter?.trim() && `TCP ${set.tcp.dport_filter.trim()}`,
    set.udp?.dport_filter?.trim() && `UDP ${set.udp.dport_filter.trim()}`,
  ]
    .filter(Boolean)
    .join(", ");
  const targetSummary = buildTargetSummary(
    set,
    stats,
    t,
    telegramSet && !telegramProblem
      ? {
          noTargetsText: telegramPorts
            ? t("sets.card.telegramTargetsPorts", { ports: telegramPorts })
            : t("sets.card.telegramTargets"),
        }
      : undefined,
  );
  const telegramLabel = telegramProblem
    ? t(`sets.card.telegramSetProblem.${telegramProblem.kind}`)
    : t("sets.card.telegramSet");
  const telegramName = telegramProblem
    ? `${t("sets.card.telegramSet")}: ${telegramLabel}`
    : telegramLabel;
  const route = buildRouteSummary(set, t, { dscpRefusal });
  const unresolvedAsns = stats?.asn_unresolved ?? [];
  const watched = !!set.discovery?.watchdog;
  const watchBlock = watched ? setWatchBlock(set) : null;
  let watchTooltip = t("sets.card.watchdogPending");
  if (!watchdogOn) watchTooltip = t("sets.card.watchdogGlobalOff");
  else if (watchBlock) {
    watchTooltip = t("sets.discovery.watchdog.paused", {
      reason: t(`watchdog.errors.${watchBlock}`),
    });
  } else if (watchStatus) {
    const statusText = t(`watchdog.setStatus.${watchStatus.status}`, {
      defaultValue: watchStatus.status,
    });
    const reasonText = watchStatus.reason
      ? t(`watchdog.reason.${watchStatus.reason}`, {
          defaultValue: watchStatus.reason,
        })
      : "";
    watchTooltip = [
      t("sets.card.watchdogStatus", { status: statusText }),
      reasonText,
    ]
      .filter(Boolean)
      .join(" ");
  }

  const handleMenuOpen = (e: React.MouseEvent<HTMLElement>) => {
    e.stopPropagation();
    setMenuAnchor(e.currentTarget);
  };

  const handleMenuClose = () => setMenuAnchor(null);

  const handleAction = (action: () => void) => {
    handleMenuClose();
    action();
  };

  const menu = (
    <Menu
      anchorEl={menuAnchor}
      open={Boolean(menuAnchor)}
      onClose={handleMenuClose}
      transformOrigin={{ horizontal: "right", vertical: "top" }}
      anchorOrigin={{ horizontal: "right", vertical: "bottom" }}
    >
      <MenuItem onClick={() => handleAction(() => onEdit())}>
        <ListItemIcon>
          <EditIcon fontSize="small" />
        </ListItemIcon>
        <ListItemText>{t("core.edit")}</ListItemText>
      </MenuItem>
      <MenuItem onClick={() => handleAction(onDuplicate)}>
        <ListItemIcon>
          <CopyIcon fontSize="small" />
        </ListItemIcon>
        <ListItemText>{t("core.duplicate")}</ListItemText>
      </MenuItem>
      <MenuItem onClick={() => handleAction(onCompare)}>
        <ListItemIcon>
          <CompareIcon fontSize="small" />
        </ListItemIcon>
        <ListItemText>{t("core.compare")}</ListItemText>
      </MenuItem>
      <MenuItem onClick={() => handleAction(onUseForNewSets)}>
        <ListItemIcon>
          <SetsIcon fontSize="small" />
        </ListItemIcon>
        <ListItemText>{t("sets.card.useForNewSets")}</ListItemText>
      </MenuItem>
      {!set.routing?.enabled && (
        <MenuItem
          onClick={() =>
            handleAction(() => {
              navigate("/discovery", {
                state: { setId: set.id },
              })?.catch(() => {});
            })
          }
        >
          <ListItemIcon>
            <DiscoveryIcon fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("sets.card.findStrategy")}</ListItemText>
        </MenuItem>
      )}
      <Divider />
      <MenuItem onClick={() => handleAction(onExport)}>
        <ListItemIcon>
          <DownloadIcon fontSize="small" />
        </ListItemIcon>
        <ListItemText>{t("sets.export.menu")}</ListItemText>
      </MenuItem>
      {hubId && (
        <MenuItem
          onClick={() =>
            handleAction(() => {
              navigate(`/hub?set=${encodeURIComponent(hubId)}`)?.catch(
                () => {},
              );
            })
          }
        >
          <ListItemIcon>
            <CommunityIcon fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("sets.share.openHub")}</ListItemText>
        </MenuItem>
      )}
      {onShare && (
        <MenuItem onClick={() => handleAction(onShare)}>
          <ListItemIcon>
            <ShareIcon fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("sets.share.menu")}</ListItemText>
        </MenuItem>
      )}
      {onNewGroup && <Divider />}
      {onMoveToGroup &&
        groups
          .filter((group) => group !== set.group)
          .slice(0, MENU_GROUPS)
          .map((group) => (
            <MenuItem
              key={group}
              onClick={() => handleAction(() => onMoveToGroup(group))}
            >
              <ListItemIcon>
                <CategoryIcon fontSize="small" />
              </ListItemIcon>
              <ListItemText
                sx={{ maxWidth: 260 }}
                slotProps={{ primary: { noWrap: true } }}
              >
                {t(set.group ? "sets.groups.moveTo" : "sets.groups.addTo", {
                  group,
                })}
              </ListItemText>
            </MenuItem>
          ))}
      {onNewGroup && (
        <MenuItem onClick={() => handleAction(onNewGroup)}>
          <ListItemIcon>
            <AddIcon fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("sets.groups.newGroup")}</ListItemText>
        </MenuItem>
      )}
      {set.group && onRemoveFromGroup && (
        <MenuItem onClick={() => handleAction(onRemoveFromGroup)}>
          <ListItemIcon>
            <CloseIcon fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("sets.groups.removeFromGroup")}</ListItemText>
        </MenuItem>
      )}
      <Divider />
      <MenuItem
        onClick={() => handleAction(onDelete)}
        sx={{ color: colors.secondary }}
      >
        <ListItemIcon>
          <ClearIcon fontSize="small" sx={{ color: colors.secondary }} />
        </ListItemIcon>
        <ListItemText>{t("core.delete")}</ListItemText>
      </MenuItem>
    </Menu>
  );

  if (layout === "row") {
    const facetOf = (key: FacetKey) => facets.find((f) => f.key === key);
    const stop = (e: React.MouseEvent) => e.stopPropagation();
    const editAt = (facet: SetFacet | undefined) =>
      selectionMode || !facet
        ? undefined
        : (e: React.MouseEvent) => {
            e.stopPropagation();
            onEdit(facet.section);
          };
    const target = facetOf("target");
    const split = facetOf("split");
    const fake = facetOf("fake");
    const routeFacet = facetOf("route");
    const dns = facetOf("dns");
    const plainRoute =
      !set.routing?.enabled &&
      !routesViaPins(set) &&
      !(set.dscp?.enabled && !dscpRefusal);
    const refusedDscp = plainRoute && set.dscp?.enabled ? set.dscp : undefined;
    const plainRouteText = refusedDscp ? `DSCP ${refusedDscp.value}` : "-";
    const fade = set.enabled ? null : { opacity: 0.5 };
    const watchTone =
      watchdogOn && watchStatus ? setWatchTone(watchStatus.status) : "default";

    const marks: {
      key: string;
      label: string;
      tip: React.ReactNode;
      icon: React.ReactNode;
      color: string;
      hoverId?: string;
      onClick: () => void;
    }[] = [];
    if (telegramSet) {
      marks.push({
        key: "telegram",
        label: telegramName,
        tip: telegramProblem
          ? telegramSetProblemText(t, telegramProblem)
          : t("sets.card.telegramSetTooltip"),
        icon: <TelegramIcon />,
        color: telegramProblem ? colors.state.warning : colors.secondary,
        onClick: () => {
          navigate("/settings/mtproto")?.catch(() => {});
        },
      });
    }
    if (dns?.active) {
      marks.push({
        key: "dns",
        label: dns.label,
        tip: <FacetTip facet={dns} />,
        icon: dns.icon,
        color: dns.color,
        onClick: () => onEdit(dns.section),
      });
    }
    if (escalatesTo) {
      const label = `${t("sets.card.escalatesTo")}: ${escalatesTo.name}`;
      marks.push({
        key: "escalatesTo",
        label,
        tip: label,
        icon: <EscalateOutIcon />,
        color: facetColors.escalate,
        hoverId: escalatesTo.id,
        onClick: () => onEscalationClick?.(escalatesTo.id),
      });
    }
    for (const link of escalatedFrom ?? []) {
      const label = `${t("sets.card.escalatedFrom")}: ${link.name}`;
      marks.push({
        key: `escalatedFrom-${link.id}`,
        label,
        tip: label,
        icon: <EscalateInIcon />,
        color: facetColors.escalate,
        hoverId: link.id,
        onClick: () => onEscalationClick?.(link.id),
      });
    }
    if (unresolvedAsns.length > 0) {
      marks.push({
        key: "asn",
        label: t("sets.card.asnUnresolved", { count: unresolvedAsns.length }),
        tip: t("sets.card.asnUnresolvedTooltip", {
          asns: unresolvedAsns.map(formatAsn).join(", "),
        }),
        icon: <WarningIcon />,
        color: colors.state.warning,
        onClick: () => onEdit({ tab: "targets", sub: "asns" }),
      });
    }
    if (watched) {
      marks.push({
        key: "watchdog",
        label: t("sets.card.watchdog"),
        tip: watchTooltip,
        icon: <WatchdogIcon />,
        color:
          watchTone === "default"
            ? colors.text.disabled
            : colors.state[watchTone],
        onClick: () => {
          navigate("/watchdog")?.catch(() => {});
        },
      });
    }

    return (
      <Box
        role="row"
        onClick={selectionMode ? onSelect : () => onEdit()}
        sx={{
          ...setRowGridSx,
          position: "relative",
          minHeight: SET_ROW_MIN_HEIGHT,
          cursor: "pointer",
          borderTop: `1px solid ${colors.border.light}`,
          bgcolor: grouped ? colors.background.dark : "transparent",
          boxShadow:
            [
              (highlighted || isSelected) && `inset 0 0 0 1px ${colors.secondary}`,
              grouped && `inset 3px 0 0 ${colors.secondary}`,
            ]
              .filter(Boolean)
              .join(", ") || undefined,
          "&:hover": { bgcolor: colors.accent.primary },
        }}
      >
        <RowCell
          column="handle"
          onClick={stop}
          sx={{ px: 0, justifyContent: "center" }}
        >
          {selectionMode ? (
            <Checkbox
              size="small"
              checked={selected}
              onChange={() => onSelect?.()}
              sx={{
                color: colors.text.secondary,
                "&.Mui-checked": { color: colors.secondary },
                p: spacing.xs,
              }}
            />
          ) : (
            <Box
              {...dragHandleProps}
              sx={{
                cursor: "grab",
                touchAction: "none",
                color: colors.text.secondary,
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                minWidth: 32,
                minHeight: 32,
                "&:hover": { color: colors.secondary },
              }}
            >
              <DragIcon fontSize="small" />
            </Box>
          )}
          {syncing && (
            <LinearProgress
              sx={{
                position: "absolute",
                left: 0,
                right: 0,
                bottom: 0,
                height: 2,
                bgcolor: "transparent",
                "& .MuiLinearProgress-bar": { bgcolor: colors.secondary },
              }}
            />
          )}
        </RowCell>

        <RowCell column="index" sx={{ px: 0, justifyContent: "center", ...fade }}>
          <Typography
            sx={{
              ...typography.recipes.monoSmall,
              fontWeight: typography.weights.bold,
              color: colors.background.dark,
              bgcolor: colors.secondary,
              borderRadius: "999px",
              px: spacing.xs,
              lineHeight: 1.6,
            }}
          >
            {index + 1}
          </Typography>
        </RowCell>

        <RowCell column="enabled" onClick={stop} sx={{ px: 0 }}>
          <Tooltip title={set.enabled ? t("core.disable") : t("core.enable")}>
            <Switch
              size="small"
              checked={set.enabled}
              disabled={syncing}
              onChange={(e) => onToggleEnabled(e.target.checked)}
            />
          </Tooltip>
        </RowCell>

        <RowCell
          column="name"
          sx={{
            flexDirection: "column",
            alignItems: "flex-start",
            justifyContent: "center",
            gap: 0,
            ...fade,
          }}
        >
          <ButtonBase
            sx={{
              maxWidth: "100%",
              flexDirection: "column",
              alignItems: "flex-start",
              textAlign: "left",
            }}
          >
            <Typography
              noWrap
              title={set.name}
              sx={{
                maxWidth: "100%",
                fontSize: typography.sizes.md,
                lineHeight: `${SET_NAME_LINE}px`,
                fontWeight: typography.weights.semibold,
                textTransform: "uppercase",
                color: set.enabled ? colors.text.primary : colors.text.secondary,
              }}
            >
              {set.name}
            </Typography>
            <Typography
              noWrap
              sx={{
                ...typography.recipes.monoSmall,
                ...whileColumnHiddenSx("target"),
                maxWidth: "100%",
                color: colors.text.secondary,
              }}
            >
              {targetSummary}
            </Typography>
          </ButtonBase>
          {marks.length > 0 && (
            <Box
              onClick={stop}
              sx={{
                display: "flex",
                flexWrap: "wrap",
                ml: "-2px",
              }}
            >
              {marks.map((mark) => (
                <Tooltip key={mark.key} title={mark.tip}>
                  <IconButton
                    size="small"
                    aria-label={mark.label}
                    onClick={mark.onClick}
                    {...(mark.hoverId
                      ? {
                          onMouseEnter: () => onEscalationHover?.(mark.hoverId ?? null),
                          onMouseLeave: () => onEscalationHover?.(null),
                          onFocus: () => onEscalationHover?.(mark.hoverId ?? null),
                          onBlur: () => onEscalationHover?.(null),
                        }
                      : null)}
                    sx={{
                      p: 0,
                      width: SET_MARK_SIZE,
                      height: SET_MARK_SIZE,
                      color: mark.color,
                      "& svg": { fontSize: 16 },
                    }}
                  >
                    {mark.icon}
                  </IconButton>
                </Tooltip>
              ))}
            </Box>
          )}
        </RowCell>

        <RowCell
          column="target"
          tip={target && <FacetTip facet={target} />}
          onClick={editAt(target)}
          sx={fade ?? undefined}
        >
          <Typography
            noWrap
            sx={{ ...cellTextSx, color: colors.text.secondary }}
          >
            {targetSummary}
          </Typography>
        </RowCell>

        <RowCell
          column="split"
          tip={split?.active && <FacetTip facet={split} />}
          onClick={editAt(split)}
          sx={fade ?? undefined}
        >
          <Typography
            noWrap
            sx={{
              ...cellTextSx,
              color: split?.active ? colors.text.primary : colors.text.disabled,
            }}
          >
            {split?.active ? split.rows[0]?.value : "-"}
          </Typography>
        </RowCell>

        <RowCell
          column="fake"
          tip={fake?.active && <FacetTip facet={fake} />}
          onClick={editAt(fake)}
          sx={fade ?? undefined}
        >
          <Typography
            noWrap
            sx={{
              ...cellTextSx,
              color: fake?.active ? colors.text.primary : colors.text.disabled,
            }}
          >
            {fake?.active
              ? fake.rows
                  .slice(0, 2)
                  .map((row) => row.value)
                  .join(" · ")
              : "-"}
          </Typography>
        </RowCell>

        <RowCell
          column="route"
          tip={routeFacet?.active && <FacetTip facet={routeFacet} />}
          onClick={editAt(routeFacet)}
          sx={{
            color: plainRoute ? colors.text.disabled : route.color,
            "& svg": { fontSize: ROUTE_ICON },
            ...fade,
          }}
        >
          {!plainRoute && route.icon}
          <Typography noWrap sx={cellTextSx}>
            {plainRoute ? plainRouteText : route.text}
          </Typography>
        </RowCell>

        <RowCell
          column="actions"
          onClick={stop}
          sx={{ px: 0.5, gap: 0, justifyContent: "flex-end" }}
        >
          {!selectionMode && canVote && (
            <VoteThumbs
              applied={set.hub}
              busy={vote.isPending}
              onVote={(kind) => void castVote(kind)}
            />
          )}
          {!selectionMode && onShare && !publishedAsIs && !canVote && (
            <Tooltip title={t("sets.share.sectionTitle")}>
              <IconButton
                size="small"
                aria-label={t("sets.share.sectionTitle")}
                onClick={onShare}
              >
                <ShareIcon fontSize="small" />
              </IconButton>
            </Tooltip>
          )}
          {!selectionMode && (
            <IconButton size="small" onClick={handleMenuOpen}>
              <MoreVertIcon fontSize="small" />
            </IconButton>
          )}
          {menu}
        </RowCell>
      </Box>
    );
  }

  return (
    <Card
      elevation={1}
      onMouseEnter={cancelRailRelease}
      onMouseLeave={releaseRail}
      sx={{
        position: "relative",
        overflow: "hidden",
        height: "100%",
        display: "flex",
        flexDirection: "column",
        opacity: set.enabled ? 1 : 0.5,
        transition: "border-color 0.2s ease, box-shadow 0.2s ease",
        border: `1px solid ${borderColor}`,
        borderRadius: radius.md,
        bgcolor: set.enabled ? colors.background.paper : colors.background.dark,
        boxShadow: highlighted
          ? `0 0 0 2px ${colors.secondary}, 0 8px 24px ${colors.accent.primary}`
          : undefined,
        "&:hover": {
          borderColor: colors.secondary,
          boxShadow: `0 8px 24px ${colors.accent.primary}`,
        },
      }}
    >
      <SignalRail
        facets={facets}
        activeKey={activeFacet}
        onSelect={(key) => onFacetSelect?.(key)}
        onPointerEnter={holdRail}
        expanded={railExpanded}
        syncing={syncing}
      />

      <Box
        sx={{
          display: "flex",
          alignItems: "center",
          gap: 1,
          px: spacing.md,
          pt: spacing.xs / 2,
          pb: spacing.xs,
        }}
      >
        {selectionMode ? (
          <Checkbox
            size="small"
            checked={selected}
            onChange={(e) => {
              e.stopPropagation();
              onSelect?.();
            }}
            onClick={(e) => e.stopPropagation()}
            sx={{
              color: colors.text.secondary,
              "&.Mui-checked": { color: colors.secondary },
              p: spacing.xs,
            }}
          />
        ) : (
          <Box
            {...dragHandleProps}
            sx={{
              cursor: "grab",
              touchAction: "none",
              color: colors.text.secondary,
              display: "flex",
              alignItems: "center",
              justifyContent: "center",
              minWidth: 32,
              minHeight: 32,
              ml: "-6px",
              "&:hover": { color: colors.secondary },
            }}
          >
            <DragIcon fontSize="small" />
          </Box>
        )}

        <Tooltip title={set.enabled ? t("core.disable") : t("core.enable")}>
          <Switch
            size="small"
            checked={set.enabled}
            disabled={syncing}
            onChange={(e) => {
              e.stopPropagation();
              onToggleEnabled(e.target.checked);
            }}
            onClick={(e) => e.stopPropagation()}
          />
        </Tooltip>

        <Typography
          sx={{
            ...typography.recipes.monoSmall,
            fontWeight: typography.weights.bold,
            color: colors.background.dark,
            bgcolor: colors.secondary,
            borderRadius: "999px",
            px: spacing.xs,
            lineHeight: 1.6,
          }}
        >
          {index + 1}
        </Typography>

        <Box sx={{ flex: 1 }} />

        {!selectionMode && canVote && (
          <VoteThumbs
            applied={set.hub}
            busy={vote.isPending}
            onVote={(kind) => void castVote(kind)}
          />
        )}

        {!selectionMode && onShare && !publishedAsIs && (
          <Tooltip title={t("sets.share.sectionTitle")}>
            <IconButton
              size="small"
              aria-label={t("sets.share.sectionTitle")}
              onClick={(e) => {
                e.stopPropagation();
                onShare();
              }}
            >
              <ShareIcon fontSize="small" />
            </IconButton>
          </Tooltip>
        )}

        {!selectionMode && (
          <IconButton size="small" onClick={handleMenuOpen}>
            <MoreVertIcon fontSize="small" />
          </IconButton>
        )}

        {menu}
      </Box>

      <CardActionArea
        onClick={selectionMode ? onSelect : () => onEdit()}
        sx={{
          borderRadius: 0,
          flexGrow: 1,
          display: "flex",
          flexDirection: "column",
          alignItems: "stretch",
          justifyContent: "flex-start",
          "& .MuiCardActionArea-focusHighlight": { display: "none" },
        }}
      >
        <CardContent
          sx={{
            pt: 0,
            px: spacing.md,
            pb: spacing.sm,
            "&:last-child": { pb: spacing.sm },
          }}
        >
          <Typography
            variant="h6"
            noWrap
            sx={{
              fontWeight: typography.weights.semibold,
              textTransform: "uppercase",
              color: set.enabled ? colors.text.primary : colors.text.secondary,
            }}
          >
            {set.name}
          </Typography>

          <Tooltip title={targetSummary}>
            <Stack
              direction="row"
              alignItems="center"
              spacing={spacing.xs}
              sx={{ mt: spacing.xs / 2 }}
            >
              <Box
                sx={{
                  width: 7,
                  height: 7,
                  borderRadius: "50%",
                  flexShrink: 0,
                  border: `2px solid ${facetColors.target}`,
                }}
              />
              <Typography
                noWrap
                sx={{
                  ...typography.recipes.monoSmall,
                  color: colors.text.secondary,
                }}
              >
                {targetSummary}
              </Typography>
            </Stack>
          </Tooltip>

          <Stack
            direction="row"
            alignItems="center"
            spacing={spacing.xs}
            sx={{
              mt: spacing.sm,
              pt: spacing.sm,
              borderTop: `1px solid ${colors.border.light}`,
              color: route.color,
              minWidth: 0,
            }}
          >
            <Box sx={{ display: "flex", "& svg": { fontSize: ROUTE_ICON } }}>
              {route.icon}
            </Box>
            <Tooltip title={route.text}>
              <Typography
                noWrap
                sx={{
                  ...typography.recipes.monoSmall,
                  fontSize: typography.sizes.sm,
                  fontWeight: typography.weights.medium,
                }}
              >
                {route.text}
              </Typography>
            </Tooltip>
          </Stack>
        </CardContent>
      </CardActionArea>

      {(telegramSet ||
        escalatesTo ||
        (escalatedFrom && escalatedFrom.length > 0) ||
        watched ||
        unresolvedAsns.length > 0) && (
        <Box
          sx={{
            display: "flex",
            flexWrap: "wrap",
            alignItems: "center",
            gap: spacing.xs,
            px: spacing.md,
            pt: spacing.sm,
            pb: spacing.sm,
            borderTop: `1px solid ${colors.border.light}`,
          }}
        >
          {telegramSet && (
            <Tooltip
              title={
                telegramProblem
                  ? telegramSetProblemText(t, telegramProblem)
                  : t("sets.card.telegramSetTooltip")
              }
            >
              <B4Badge
                icon={<TelegramIcon sx={{ fontSize: ESCALATION_ICON }} />}
                label={telegramLabel}
                aria-label={telegramName}
                size="small"
                color={telegramProblem ? "warning" : "secondary"}
                variant="outlined"
                clickable
                onClick={(e) => {
                  e.stopPropagation();
                  navigate("/settings/mtproto")?.catch(() => {});
                }}
              />
            </Tooltip>
          )}
          {escalatesTo && (
            <EscalationChip
              icon={<EscalateOutIcon sx={{ fontSize: ESCALATION_ICON }} />}
              prefix={t("sets.card.escalatesTo")}
              link={escalatesTo}
              onHover={onEscalationHover}
              onClick={onEscalationClick}
            />
          )}
          {unresolvedAsns.length > 0 && (
            <Tooltip
              title={t("sets.card.asnUnresolvedTooltip", {
                asns: unresolvedAsns.map(formatAsn).join(", "),
              })}
            >
              <B4Badge
                icon={<WarningIcon sx={{ fontSize: ESCALATION_ICON }} />}
                label={t("sets.card.asnUnresolved", {
                  count: unresolvedAsns.length,
                })}
                size="small"
                color="warning"
                variant="outlined"
                clickable
                onClick={(e) => {
                  e.stopPropagation();
                  onEdit({ tab: "targets", sub: "asns" });
                }}
              />
            </Tooltip>
          )}
          {watched && (
            <Tooltip title={watchTooltip}>
              <B4Badge
                icon={<WatchdogIcon sx={{ fontSize: ESCALATION_ICON }} />}
                label={t("sets.card.watchdog")}
                size="small"
                color={
                  watchdogOn && watchStatus
                    ? setWatchTone(watchStatus.status)
                    : "default"
                }
                variant="outlined"
                clickable
                onClick={(e) => {
                  e.stopPropagation();
                  navigate("/watchdog")?.catch(() => {});
                }}
              />
            </Tooltip>
          )}
          {escalatedFrom?.map((link) => (
            <EscalationChip
              key={link.id}
              icon={<EscalateInIcon sx={{ fontSize: ESCALATION_ICON }} />}
              prefix={t("sets.card.escalatedFrom")}
              link={link}
              onHover={onEscalationHover}
              onClick={onEscalationClick}
              variant="outlined"
            />
          ))}
        </Box>
      )}

      {openFacet && (
        <FacetDrawer
          facet={openFacet}
          onEdit={() => onEdit(openFacet.section)}
        />
      )}
    </Card>
  );
};

interface EscalationChipProps {
  icon: React.ReactNode;
  prefix: string;
  link: { id: string; name: string };
  variant?: "filled" | "outlined";
  onHover?: (setId: string | null) => void;
  onClick?: (setId: string) => void;
}

const ESCALATION_ICON = 12;

const EscalationChip = ({
  icon,
  prefix,
  link,
  variant,
  onHover,
  onClick,
}: EscalationChipProps) => (
  <Tooltip title={`${prefix}: ${link.name}`}>
    <B4Badge
      icon={icon as React.ReactElement}
      label={link.name}
      size="small"
      color="secondary"
      variant={variant}
      clickable
      onMouseEnter={() => onHover?.(link.id)}
      onMouseLeave={() => onHover?.(null)}
      onFocus={() => onHover?.(link.id)}
      onBlur={() => onHover?.(null)}
      onClick={(e) => {
        e.stopPropagation();
        onClick?.(link.id);
      }}
      sx={{
        maxWidth: "100%",
        cursor: "pointer",
        "& .MuiChip-label": {
          overflow: "hidden",
          textOverflow: "ellipsis",
          maxWidth: 110,
        },
      }}
    />
  </Tooltip>
);
