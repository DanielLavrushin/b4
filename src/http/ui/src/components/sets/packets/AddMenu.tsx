import { useState } from "react";
import {
  Box,
  Divider,
  IconButton,
  Menu,
  MenuItem,
  Stack,
  Tooltip,
  Typography,
} from "@mui/material";
import { useTranslation } from "react-i18next";
import { AddIcon } from "@b4.icons";
import { colors } from "@design";
import type { AddItem, PanelTarget } from "./panelModel";

interface AddMenuProps {
  stage: string;
  items: AddItem[];
  label: (to: PanelTarget) => string;
  onAdd: (item: AddItem, el: HTMLElement) => void;
}

export const AddMenu = ({ stage, items, label, onAdd }: AddMenuProps) => {
  const { t } = useTranslation();
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  if (!items.length) return null;
  const name = t("sets.packets.add", { stage });
  return (
    <>
      <Tooltip title={name}>
        <IconButton
          size="small"
          aria-label={name}
          aria-haspopup="menu"
          aria-expanded={anchor ? true : undefined}
          onClick={(e) => setAnchor(e.currentTarget)}
          sx={{ ml: 0.5, p: 0.25, color: colors.text.secondary }}
        >
          <AddIcon fontSize="small" />
        </IconButton>
      </Tooltip>
      <Menu
        anchorEl={anchor}
        open={anchor !== null}
        onClose={() => setAnchor(null)}
      >
        {items.flatMap((item, i) => [
          ...(item.to === "duplicate" && i > 0
            ? [<Divider key="divider" />]
            : []),
          <MenuItem
            key={item.to}
            onClick={() => {
              setAnchor(null);
              if (anchor) onAdd(item, anchor);
            }}
            sx={{ whiteSpace: "normal", maxWidth: 380 }}
          >
            <Stack>
              <Box component="span">{label(item.to)}</Box>
              <Typography
                variant="caption"
                sx={{ color: colors.text.secondary }}
              >
                {t(`sets.packets.addNote.${item.note ?? item.to}`)}
              </Typography>
            </Stack>
          </MenuItem>,
        ])}
      </Menu>
    </>
  );
};
