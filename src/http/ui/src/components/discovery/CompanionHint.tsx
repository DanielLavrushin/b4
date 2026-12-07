import { useEffect, useState } from "react";
import { Button, IconButton, Link, Stack } from "@mui/material";
import { useQuery } from "@tanstack/react-query";
import { Trans, useTranslation } from "react-i18next";
import { CloseIcon } from "@b4.icons";
import { B4Alert } from "@b4.elements";
import { systemApi } from "@api/settings";
import { companionStore, docsUrl } from "@utils";

const HINT_KEY = "b4.companion.hint";

const readHidden = () => {
  try {
    return localStorage.getItem(HINT_KEY) !== null;
  } catch {
    return false;
  }
};

const rememberHidden = (reason: "seen" | "dismissed") => {
  try {
    localStorage.setItem(HINT_KEY, reason);
  } catch (e) {
    console.error("Failed to save the b4 Companion hint state:", e);
  }
};

export function CompanionHint() {
  const { t, i18n } = useTranslation();
  const [store] = useState(() => companionStore(navigator.userAgent));
  const [hidden, setHidden] = useState(readHidden);
  const { data } = useQuery({
    queryKey: ["system", "info"],
    queryFn: () => systemApi.info(),
    enabled: !!store && !hidden,
    retry: false,
  });
  const seen = data?.companion_seen === true;

  useEffect(() => {
    if (seen) rememberHidden("seen");
  }, [seen]);

  const dismiss = () => {
    rememberHidden("dismissed");
    setHidden(true);
  };

  if (!store || hidden || !data || seen) return null;

  return (
    <B4Alert
      noWrapper
      sx={{
        flexWrap: { xs: "wrap", sm: "nowrap" },
        "& .MuiAlert-message": { flex: { xs: "1 1 calc(100% - 40px)", sm: "0 1 auto" } },
        "& .MuiAlert-action": { ml: "auto" },
      }}
      action={
        <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
          <Button
            color="inherit"
            size="small"
            href={store}
            target="_blank"
            rel="noopener noreferrer"
          >
            {t("discovery.companion.install")}
          </Button>
          <IconButton
            color="inherit"
            size="small"
            aria-label={t("core.close")}
            onClick={dismiss}
          >
            <CloseIcon fontSize="small" />
          </IconButton>
        </Stack>
      }
    >
      <Trans
        i18nKey="discovery.companion.text"
        components={{
          guide: (
            <Link
              href={docsUrl("guides/companion", i18n.language)}
              target="_blank"
              rel="noopener noreferrer"
              color="inherit"
            />
          ),
        }}
      />
    </B4Alert>
  );
}
