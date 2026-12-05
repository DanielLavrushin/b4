import { ComponentProps } from "react";
import { IconButton } from "@mui/material";
import { Close as CloseIcon } from "@mui/icons-material";
import { B4ResultCard } from "@design";
import { t } from "@/i18n";

type Props = ComponentProps<typeof B4ResultCard> & { onClose?: () => void };

export function ResultCard({ onClose, badge, ...card }: Readonly<Props>) {
  const close = onClose && (
    <IconButton size="small" aria-label={t("close")} title={t("close")} onClick={onClose} sx={{ m: -0.5 }}>
      <CloseIcon fontSize="small" />
    </IconButton>
  );
  return (
    <B4ResultCard
      {...card}
      badge={
        close ? (
          <>
            {badge}
            {close}
          </>
        ) : (
          badge
        )
      }
    />
  );
}
