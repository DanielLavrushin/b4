import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Alert, Box, Button, Paper, Stack, TextField, Typography, type AlertColor } from "@mui/material";
import { Link as ConnectIcon, Logout as LogoutIcon } from "@mui/icons-material";
import { access, Access, address, call, logout, normalizeAddress, saveAddress } from "@/api";
import { describeError, t } from "@/i18n";
import { Header } from "@/ui/Header";
import { LoginForm } from "@/ui/LoginForm";

interface Status {
  severity: AlertColor;
  text: string;
  access?: Access;
  address?: string;
}

const STATUS_SEVERITY: Record<Access, AlertColor> = { token: "info", open: "info", login: "warning" };

async function check(): Promise<Status | null> {
  const b4 = await address();
  if (!b4) return null;
  try {
    const { version } = await call<{ version: string }>("/api/version");
    const mode = await access();
    return {
      severity: STATUS_SEVERITY[mode],
      text: t("connected", [version]),
      access: mode,
      address: b4,
    };
  } catch (e) {
    return { severity: "error", text: describeError(e) };
  }
}

export function Options() {
  const [draft, setDraft] = useState("");
  const [status, setStatus] = useState<Status | null>(null);

  const refresh = useCallback(async () => {
    setDraft(await address());
    setStatus(await check());
  }, []);

  useEffect(() => {
    document.title = t("optionsTitle");
    void refresh();
  }, [refresh]);

  const connect = async (e: FormEvent) => {
    e.preventDefault();
    let b4: string;
    try {
      b4 = normalizeAddress(draft);
    } catch {
      setStatus({ severity: "error", text: t("errAddress") });
      return;
    }
    await saveAddress(b4);
    await refresh();
  };

  const signOut = async () => {
    await logout();
    await refresh();
  };

  return (
    <Box sx={{ minHeight: "100vh" }}>
      <Header access={status?.access} address={status?.address} />
      <Box sx={{ maxWidth: 600, mx: "auto", px: 2, py: 4 }}>
        <Paper variant="outlined" sx={{ p: 3 }}>
          <Stack spacing={2}>
            <Typography variant="h6">{t("addressLabel")}</Typography>
            <Typography variant="body2" color="text.secondary">
              {t("optionsIntro")}
            </Typography>
            <form onSubmit={(e) => void connect(e)}>
              <Stack direction="row" spacing={1} alignItems="flex-start">
                <TextField
                  size="small"
                  fullWidth
                  label={t("addressLabel")}
                  placeholder={t("addressPlaceholder")}
                  value={draft}
                  onChange={(e) => setDraft(e.target.value)}
                />
                <Button type="submit" variant="contained" startIcon={<ConnectIcon />} disabled={!draft.trim()}>
                  {t("connect")}
                </Button>
              </Stack>
            </form>
            {status && <Alert severity={status.severity}>{status.text}</Alert>}
            {status?.access === "login" && <LoginForm onDone={() => void refresh()} />}
            {status?.access === "token" && (
              <Box>
                <Button variant="outlined" startIcon={<LogoutIcon />} onClick={() => void signOut()}>
                  {t("logOut")}
                </Button>
              </Box>
            )}
          </Stack>
        </Paper>
      </Box>
    </Box>
  );
}
