import type { MouseEvent } from "react";
import { Box, Chip, CircularProgress, IconButton, Stack } from "@mui/material";
import { FiberManualRecord as DotIcon, OpenInNew as KeepOpenIcon, Settings as SettingsIcon } from "@mui/icons-material";
import { colors, gradients, Logo } from "@design";
import type { Access } from "@/api";
import { t } from "@/i18n";

const ACCESS_DOT = { token: colors.state.success, open: colors.state.success, login: colors.state.warning };

interface Props {
  access?: Access;
  address?: string;
  waiting?: boolean;
  onSettings?: () => void;
  onOpen?: () => void;
  onKeepOpen?: () => void;
}

export function Header({ access, address, waiting, onSettings, onOpen, onKeepOpen }: Readonly<Props>) {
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
        {address && (access || waiting) && (
          <Chip
            component="a"
            href={address}
            target="_blank"
            rel="noreferrer"
            onClick={
              onOpen &&
              ((e: MouseEvent) => {
                e.preventDefault();
                onOpen();
              })
            }
            clickable
            size="small"
            variant="outlined"
            icon={waiting ? <CircularProgress size={10} color="inherit" /> : <DotIcon />}
            label={new URL(address).host}
            title={access && t(`badge_${access}`)}
            sx={{ maxWidth: 220, "& .MuiChip-icon": { fontSize: 10, ml: 1, color: access && ACCESS_DOT[access] } }}
          />
        )}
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
