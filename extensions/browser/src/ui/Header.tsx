import { useState, type MouseEvent } from "react";
import {
  Box,
  Chip,
  CircularProgress,
  Divider,
  IconButton,
  ListItemIcon,
  ListItemText,
  Menu,
  MenuItem,
  Stack,
} from "@mui/material";
import {
  Check as CheckIcon,
  FiberManualRecord as DotIcon,
  OpenInNew as KeepOpenIcon,
  Settings as SettingsIcon,
} from "@mui/icons-material";
import { colors, gradients, Logo } from "@design";
import { profileLabel, type Access, type Profile } from "@/api";
import { t } from "@/i18n";

const ACCESS_DOT = { token: colors.state.success, open: colors.state.success, login: colors.state.warning };

interface Props {
  access?: Access;
  address?: string;
  profile?: string;
  profiles?: Profile[];
  waiting?: boolean;
  onSettings?: () => void;
  onOpen?: () => void;
  onKeepOpen?: () => void;
  onSwitch?: (id: string) => void;
}

export function Header({
  access,
  address,
  profile,
  profiles = [],
  waiting,
  onSettings,
  onOpen,
  onKeepOpen,
  onSwitch,
}: Readonly<Props>) {
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  const many = !!onSwitch && profiles.length > 1;
  const active = profiles.find((p) => p.id === profile);
  const link = {
    href: address,
    target: "_blank",
    rel: "noreferrer",
    onClick: (e: MouseEvent) => {
      setAnchor(null);
      if (!onOpen) return;
      e.preventDefault();
      onOpen();
    },
  };
  const chip = {
    clickable: true,
    size: "small",
    variant: "outlined",
    icon: waiting ? <CircularProgress size={10} color="inherit" /> : <DotIcon />,
    label: many && active ? profileLabel(active) : address && new URL(address).host,
    title: access && t(`badge_${access}`),
    sx: { maxWidth: 220, minWidth: 0, "& .MuiChip-icon": { fontSize: 10, ml: 1, color: access && ACCESS_DOT[access] } },
  } as const;
  const pick = (id: string) => {
    setAnchor(null);
    if (id !== profile) onSwitch?.(id);
  };

  return (
    <Box component="header">
      <Box sx={{ height: 3, background: gradients.appBar }} />
      <Stack
        direction="row"
        alignItems="center"
        spacing={1}
        sx={{ px: 2, py: 1.25, borderBottom: `1px solid ${colors.border.light}` }}
      >
        <Logo subtitle="Companion" />
        <Box sx={{ flex: 1 }} />
        {address && many && (
          <>
            <Chip
              {...chip}
              onClick={(e) => setAnchor(e.currentTarget)}
              aria-haspopup="menu"
              aria-expanded={!!anchor}
            />
            <Menu
              anchorEl={anchor}
              open={!!anchor}
              onClose={() => setAnchor(null)}
              slotProps={{ paper: { sx: { maxHeight: "calc(100% - 32px)" } } }}
            >
              {profiles.map((p) => (
                <MenuItem
                  key={p.id}
                  dense
                  selected={p.id === profile}
                  onClick={() => pick(p.id)}
                  title={p.name ? `${p.name}\n${p.b4}` : p.b4}
                >
                  <ListItemIcon>{p.id === profile && <CheckIcon fontSize="small" />}</ListItemIcon>
                  <ListItemText slotProps={{ primary: { noWrap: true } }}>{profileLabel(p)}</ListItemText>
                </MenuItem>
              ))}
              <Divider />
              <MenuItem dense component="a" {...link}>
                <ListItemIcon />
                <ListItemText>{t("openInB4")}</ListItemText>
              </MenuItem>
            </Menu>
          </>
        )}
        {address && !many && (access || waiting) && <Chip {...chip} component="a" {...link} />}
        {onKeepOpen && (
          <IconButton size="small" onClick={onKeepOpen} aria-label={t("keepOpen")} title={t("keepOpen")}>
            <KeepOpenIcon fontSize="small" />
          </IconButton>
        )}
        {onSettings && (
          <IconButton size="small" onClick={onSettings} aria-label={t("settings")} title={t("settings")}>
            <SettingsIcon fontSize="small" />
          </IconButton>
        )}
      </Stack>
    </Box>
  );
}
