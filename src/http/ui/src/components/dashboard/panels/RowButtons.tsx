import { IconButton, Tooltip } from "@mui/material";
import { colors, radiusPx } from "@design";
import { AddIcon, DeleteIcon } from "@b4.icons";

const addSx = {
  width: 20,
  height: 20,
  p: 0,
  flexShrink: 0,
  border: `1px dashed ${colors.border.default}`,
  borderRadius: `${radiusPx.lg}px`,
  color: colors.text.secondary,
  "& svg": { fontSize: 14 },
  "&:hover": {
    color: colors.secondary,
    borderColor: colors.border.strong,
    bgcolor: colors.accent.secondaryHover,
  },
  "&:focus-visible": {
    outline: `2px solid ${colors.border.strong}`,
    outlineOffset: "2px",
  },
} as const;

interface RowButtonProps {
  tip: string;
  label: string;
  onClick: () => void;
  disabled?: boolean;
}

export function AddButton({ tip, label, onClick }: RowButtonProps) {
  return (
    <Tooltip title={tip}>
      <IconButton aria-label={label} onClick={onClick} sx={addSx}>
        <AddIcon />
      </IconButton>
    </Tooltip>
  );
}

export function RemoveButton({ tip, label, onClick, disabled }: RowButtonProps) {
  return (
    <Tooltip title={tip} describeChild>
      <span>
        <IconButton size="small" aria-label={label} onClick={onClick} disabled={disabled}
          sx={{ flexShrink: 0, color: colors.text.secondary }}>
          <DeleteIcon fontSize="small" />
        </IconButton>
      </span>
    </Tooltip>
  );
}
