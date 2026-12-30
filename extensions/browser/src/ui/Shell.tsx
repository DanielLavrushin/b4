import type { ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { CssBaseline, ThemeProvider } from "@mui/material";
import { theme } from "@design";
import { t } from "@/i18n";

export function mount(page: ReactNode) {
  document.documentElement.lang = t("lang");
  createRoot(document.getElementById("root")!).render(
    <ThemeProvider theme={theme}>
      <CssBaseline enableColorScheme />
      {page}
    </ThemeProvider>,
  );
}
