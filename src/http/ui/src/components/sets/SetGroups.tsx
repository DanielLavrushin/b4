import { Fragment, useState } from "react";
import {
  Autocomplete,
  Box,
  Button,
  ButtonBase,
  Divider,
  IconButton,
  ListItemIcon,
  ListItemText,
  Menu,
  MenuItem,
  Switch,
  Tooltip,
  Typography,
} from "@mui/material";
import MoreVertIcon from "@mui/icons-material/MoreVert";
import { useTranslation } from "react-i18next";

import {
  CategoryIcon,
  ClearIcon,
  CloseIcon,
  DownloadIcon,
  DragIcon,
  EditIcon,
  ExpandIcon,
  ShareIcon,
} from "@b4.icons";
import { B4Dialog, B4TextField } from "@b4.elements";
import { colors, radius } from "@design";
import { HubApplied, HubVoteKind } from "@models/hub";
import { MAX_SET_GROUP_CHARS, normalizeSetGroup } from "@models/setGroups";
import {
  SET_CELL_PADDING,
  SetColumnKey,
  setCellSx,
  setColumnWidth,
  whileColumnHiddenSx,
} from "./tableColumns";
import { VoteThumbs } from "./VoteThumbs";

interface GroupMember {
  id: string;
  name: string;
  enabled: boolean;
}

const DISABLED_OPACITY = 0.5;

interface SetGroupHeaderProps {
  group: string;
  count: number;
  enabledCount: number;
  selectionMode: boolean;
  band?: number;
  collapsed?: boolean;
  highlighted?: boolean;
  members?: GroupMember[];
  handleProps?: React.HTMLAttributes<HTMLDivElement>;
  onToggleCollapsed?: () => void;
  onToggleEnabled: (enabled: boolean) => void;
  onRename: () => void;
  onExport: () => void;
  onShare?: () => void;
  vote?: {
    applied: Pick<HubApplied, "vote" | "voted_at">;
    busy: boolean;
    onVote: (kind: HubVoteKind) => void;
  };
  onUngroup: () => void;
  onDelete?: () => void;
}

export const SetGroupHeader = ({
  group,
  count,
  enabledCount,
  selectionMode,
  band,
  collapsed = false,
  highlighted = false,
  members,
  handleProps,
  onToggleCollapsed,
  onToggleEnabled,
  onRename,
  onExport,
  onShare,
  vote,
  onUngroup,
  onDelete,
}: SetGroupHeaderProps) => {
  const { t } = useTranslation();
  const [menuAnchor, setMenuAnchor] = useState<HTMLElement | null>(null);
  const anyEnabled = enabledCount > 0;
  const partly = anyEnabled && enabledCount < count;

  const run = (action: () => void) => {
    setMenuAnchor(null);
    action();
  };

  const handle = !selectionMode && (
    <Box
      {...handleProps}
      data-group-handle
      aria-label={t("sets.groups.dragGroup")}
      sx={{
        cursor: "grab",
        touchAction: "none",
        color: colors.text.secondary,
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        flexShrink: 0,
        width: 20,
        height: 24,
        mr: band ? 0 : "-4px",
        "&:hover": { color: colors.secondary },
      }}
    >
      <DragIcon sx={{ fontSize: 18 }} />
    </Box>
  );

  const lead = onToggleCollapsed ? (
    <Tooltip title={t(collapsed ? "sets.groups.expand" : "sets.groups.collapse")}>
      <IconButton
        size="small"
        aria-expanded={!collapsed}
        aria-label={t(collapsed ? "sets.groups.expand" : "sets.groups.collapse")}
        onClick={onToggleCollapsed}
        sx={{ p: "2px" }}
      >
        <ExpandIcon
          fontSize="small"
          sx={{
            transform: collapsed ? "none" : "rotate(180deg)",
            transition: "transform 0.2s ease",
            "@media (prefers-reduced-motion: reduce)": { transition: "none" },
          }}
        />
      </IconButton>
    </Tooltip>
  ) : (
    <CategoryIcon
      sx={{ fontSize: 16, mx: "4px", flexShrink: 0, color: colors.secondary }}
    />
  );

  const name = (
    <Typography
      variant="body2"
      fontWeight={600}
      noWrap
      title={group}
      sx={{ minWidth: 0 }}
    >
      {group}
    </Typography>
  );

  const toggle = !selectionMode && (
    <Tooltip
      title={anyEnabled ? t("sets.groups.disableAll") : t("sets.groups.enableAll")}
    >
      <Switch
        size="small"
        checked={anyEnabled}
        onChange={(_, checked) => onToggleEnabled(checked)}
        sx={partly ? { "& .MuiSwitch-track": { opacity: 0.25 } } : null}
      />
    </Tooltip>
  );

  const tight = band ? null : { p: "2px" };
  const actions = !selectionMode && (
    <>
      {vote && (
        <VoteThumbs applied={vote.applied} busy={vote.busy} onVote={vote.onVote} />
      )}
      {onShare && !vote && (
        <Tooltip title={t("sets.share.sectionTitle")}>
          <IconButton
            size="small"
            aria-label={t("sets.share.sectionTitle")}
            onClick={onShare}
            sx={tight}
          >
            <ShareIcon fontSize="small" />
          </IconButton>
        </Tooltip>
      )}
      <Tooltip title={t("sets.groups.actions")}>
        <IconButton
          size="small"
          aria-label={t("sets.groups.actions")}
          onClick={(e) => setMenuAnchor(e.currentTarget)}
          sx={band ? null : { p: "2px", ml: "-2px" }}
        >
          <MoreVertIcon fontSize="small" />
        </IconButton>
      </Tooltip>
      <Menu
        anchorEl={menuAnchor}
        open={menuAnchor !== null}
        onClose={() => setMenuAnchor(null)}
        transformOrigin={{ horizontal: "right", vertical: "top" }}
        anchorOrigin={{ horizontal: "right", vertical: "bottom" }}
      >
        <MenuItem onClick={() => run(onRename)}>
          <ListItemIcon>
            <EditIcon fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("sets.groups.rename")}</ListItemText>
        </MenuItem>
        <MenuItem onClick={() => run(onExport)}>
          <ListItemIcon>
            <DownloadIcon fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("sets.groups.export")}</ListItemText>
        </MenuItem>
        {onShare && (
          <MenuItem onClick={() => run(onShare)}>
            <ListItemIcon>
              <ShareIcon fontSize="small" />
            </ListItemIcon>
            <ListItemText>{t("sets.share.menu")}</ListItemText>
          </MenuItem>
        )}
        <MenuItem onClick={() => run(onUngroup)}>
          <ListItemIcon>
            <CloseIcon fontSize="small" />
          </ListItemIcon>
          <ListItemText>{t("sets.groups.ungroup")}</ListItemText>
        </MenuItem>
        {onDelete && <Divider />}
        {onDelete && (
          <MenuItem
            onClick={() => run(onDelete)}
            sx={{ color: colors.secondary }}
          >
            <ListItemIcon>
              <ClearIcon fontSize="small" sx={{ color: colors.secondary }} />
            </ListItemIcon>
            <ListItemText>{t("sets.groups.delete")}</ListItemText>
          </MenuItem>
        )}
      </Menu>
    </>
  );

  if (band) {
    const cell = (key: SetColumnKey, sx?: object) => ({
      ...setCellSx(key),
      flex: `0 0 ${setColumnWidth(key)}`,
      alignItems: "center",
      ...sx,
    });
    return (
      <Box
        role="row"
        sx={{
          position: collapsed ? "static" : "absolute",
          left: 0,
          right: 0,
          bottom: "100%",
          height: band,
          display: "flex",
          alignItems: "center",
          bgcolor: colors.background.dark,
          borderTop: `1px solid ${colors.border.light}`,
          boxShadow: highlighted
            ? `inset 0 0 0 1px ${colors.secondary}, inset 3px 0 0 ${colors.secondary}`
            : `inset 3px 0 0 ${colors.secondary}`,
        }}
      >
        <Box role="cell" sx={cell("handle", { justifyContent: "center" })}>
          {handle}
        </Box>
        <Box role="cell" sx={cell("index", { justifyContent: "center" })}>
          {lead}
        </Box>
        <Box role="cell" sx={cell("enabled")}>
          {toggle}
        </Box>
        <Box
          role="cell"
          sx={{
            display: "flex",
            alignItems: "center",
            gap: 1,
            flex: 1,
            minWidth: 0,
            px: `${SET_CELL_PADDING}px`,
          }}
        >
          <Box sx={{ ...whileColumnHiddenSx("index"), flexShrink: 0, ml: "-6px" }}>
            {lead}
          </Box>
          {name}
          {members && (
            <Typography
              variant="caption"
              color="text.secondary"
              noWrap
              title={members.map((set) => set.name).join(", ")}
              sx={{ flex: "1 1 0", minWidth: 0 }}
            >
              {members.map((set, position) => (
                <Fragment key={set.id}>
                  {position > 0 && ", "}
                  <Box
                    component="span"
                    sx={set.enabled ? null : { opacity: DISABLED_OPACITY }}
                  >
                    {set.name}
                  </Box>
                </Fragment>
              ))}
            </Typography>
          )}
        </Box>
        <Box
          role="cell"
          sx={cell("actions", { px: 0.5, justifyContent: "flex-end" })}
        >
          {actions}
        </Box>
      </Box>
    );
  }

  return (
    <Box
      sx={{
        position: "absolute",
        left: 0,
        right: 0,
        bottom: "100%",
        height: 24,
        mb: "3px",
        display: "flex",
        alignItems: "center",
        minWidth: 0,
      }}
    >
      {handle}
      {lead}
      <Box sx={{ minWidth: 0, ml: "1px", mr: "8px" }}>{name}</Box>
      {toggle}
      {actions}
    </Box>
  );
};

const COLLAPSED_LINES = 4;

interface SetGroupCollapsedProps {
  sets: GroupMember[];
  highlighted?: boolean;
  onExpand: () => void;
}

export const SetGroupCollapsed = ({
  sets,
  highlighted = false,
  onExpand,
}: SetGroupCollapsedProps) => {
  const named =
    sets.length > COLLAPSED_LINES ? sets.slice(0, COLLAPSED_LINES - 1) : sets;
  const rest = sets.length - named.length;

  return (
    <ButtonBase
      tabIndex={-1}
      aria-expanded={false}
      onClick={onExpand}
      sx={{
        display: "flex",
        flexDirection: "column",
        alignItems: "stretch",
        justifyContent: "flex-start",
        gap: 0.75,
        width: "100%",
        height: "100%",
        p: 2,
        textAlign: "left",
        bgcolor: colors.background.paper,
        border: `1px solid ${colors.border.default}`,
        borderRadius: radius.md,
        transition: "border-color 0.2s ease",
        boxShadow: highlighted
          ? `0 0 0 2px ${colors.secondary}, 0 8px 24px ${colors.accent.primary}`
          : undefined,
        "&:hover": { borderColor: colors.secondary },
      }}
    >
      {named.map((set) => (
        <Box
          key={set.id}
          sx={{
            display: "flex",
            alignItems: "center",
            gap: 1,
            minWidth: 0,
            opacity: set.enabled ? 1 : DISABLED_OPACITY,
          }}
        >
          <Box
            sx={{
              width: 6,
              height: 6,
              borderRadius: "50%",
              flexShrink: 0,
              bgcolor: set.enabled ? colors.secondary : colors.text.disabled,
            }}
          />
          <Typography variant="body2" noWrap>
            {set.name}
          </Typography>
        </Box>
      ))}
      {rest > 0 && (
        <Typography variant="caption" color="text.secondary">
          +{rest}
        </Typography>
      )}
    </ButtonBase>
  );
};

interface SetGroupNameDialogProps {
  title: string;
  subtitle?: string;
  initial: string;
  groups: string[];
  confirmLabel: string;
  onConfirm: (group: string) => void;
  onRemove?: () => void;
  onClose: () => void;
}

export const SetGroupNameDialog = ({
  title,
  subtitle,
  initial,
  groups,
  confirmLabel,
  onConfirm,
  onRemove,
  onClose,
}: SetGroupNameDialogProps) => {
  const { t } = useTranslation();
  const [value, setValue] = useState(initial);
  const name = normalizeSetGroup(value);

  return (
    <B4Dialog
      open
      title={title}
      subtitle={subtitle}
      icon={<CategoryIcon />}
      onClose={onClose}
      maxWidth="sm"
      fullWidth
      actions={
        <>
          <Button onClick={onClose}>{t("core.cancel")}</Button>
          <Box sx={{ flex: 1 }} />
          {onRemove && (
            <Button onClick={onRemove}>{t("sets.groups.removeFromGroup")}</Button>
          )}
          <Button
            variant="contained"
            disabled={name === ""}
            onClick={() => onConfirm(name)}
          >
            {confirmLabel}
          </Button>
        </>
      }
    >
      <Autocomplete
        freeSolo
        options={groups}
        inputValue={value}
        onInputChange={(_, next) => setValue(next)}
        onChange={(event, next) => {
          if (typeof next !== "string") return;
          setValue(next);
          const picked = normalizeSetGroup(next);
          if (event.type === "keydown" && picked !== "") onConfirm(picked);
        }}
        renderInput={(params) => (
          <B4TextField
            {...params}
            autoFocus
            slotProps={{
              htmlInput: {
                ...params.inputProps,
                maxLength: MAX_SET_GROUP_CHARS,
              },
            }}
            label={t("sets.groups.name")}
            helperText={t("sets.groups.nameHelp")}
          />
        )}
        sx={{ mt: 2 }}
      />
    </B4Dialog>
  );
};

