import type { ReactElement, ReactNode } from "react";
import { Chip } from "@mui/material";
import { colors, type B4ResultStatus } from "@design";
import { CheckIcon, ErrorIcon, InfoIcon, WarningIcon } from "@b4.icons";

const look: Record<
  B4ResultStatus,
  { color: string; tint: string; icon: ReactElement }
> = {
  ok: {
    color: colors.state.success,
    tint: `${colors.state.success}22`,
    icon: <CheckIcon />,
  },
  warning: {
    color: colors.state.warning,
    tint: `${colors.state.warning}22`,
    icon: <WarningIcon />,
  },
  error: {
    color: "error.light",
    tint: `${colors.state.error}22`,
    icon: <ErrorIcon />,
  },
  neutral: {
    color: colors.text.secondary,
    tint: `${colors.text.secondary}22`,
    icon: <InfoIcon />,
  },
};

interface B4StatusBadgeProps {
  status: B4ResultStatus;
  label: ReactNode;
  icon?: ReactElement | false;
  dense?: boolean;
}

export const B4StatusBadge = ({
  status,
  label,
  icon,
  dense = false,
}: B4StatusBadgeProps) => (
  <Chip
    size="small"
    label={label}
    icon={icon === false ? undefined : (icon ?? look[status].icon)}
    sx={{
      bgcolor: look[status].tint,
      color: look[status].color,
      "& .MuiChip-icon": { color: "inherit" },
      fontSize: dense ? "0.65rem" : "0.7rem",
      height: dense ? 18 : 22,
    }}
  />
);
