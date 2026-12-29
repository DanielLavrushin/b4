import { IconButton, InputAdornment } from "@mui/material";
import { CloseIcon } from "@b4.icons";
import { useTranslation } from "react-i18next";

export const B4ClearAdornment = ({ onClear }: { onClear: () => void }) => {
  const { t } = useTranslation();
  return (
    <InputAdornment position="end">
      <IconButton
        size="small"
        onClick={onClear}
        aria-label={t("core.devices.clearFilter")}
      >
        <CloseIcon fontSize="small" />
      </IconButton>
    </InputAdornment>
  );
};
