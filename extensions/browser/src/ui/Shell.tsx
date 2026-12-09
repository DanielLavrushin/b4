import type { ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { CssBaseline, ThemeProvider } from "@mui/material";
import { theme } from "@design";

export function mount(page: ReactNode) {
  createRoot(document.getElementById("root")!).render(
    <ThemeProvider theme={theme}>
      <CssBaseline enableColorScheme />
      {page}
    </ThemeProvider>,
  );
}
