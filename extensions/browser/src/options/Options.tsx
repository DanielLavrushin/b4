import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Alert, Box, Button, Chip, Divider, Stack, TextField, Typography, type AlertColor } from "@mui/material";
import { Link as ConnectIcon, Logout as LogoutIcon } from "@mui/icons-material";
import { B4Card, colors } from "@design";
import { access, Access, address, call, logout, normalizeAddress, saveAddress, unhide } from "@/api";
import { describeError, t } from "@/i18n";
import { Header } from "@/ui/Header";
import { LoginForm } from "@/ui/LoginForm";
import { CONTROL_HEIGHT, fieldSx, type } from "@/ui/styles";

interface Status {
  severity: AlertColor;
  text: string;
  access?: Access;
  address?: string;
}

async function check(): Promise<Status | null> {
  const b4 = await address();
  if (!b4) return null;
  try {
    const { version } = await call<{ version: string }>("/api/version");
    return { severity: "info", text: t("connected", [version]), access: await access(), address: b4 };
  } catch (e) {
    return { severity: "error", text: describeError(e) };
  }
}

export function Options() {
  const [draft, setDraft] = useState("");
  const [status, setStatus] = useState<Status | null>(null);
  const [hidden, setHidden] = useState<string[]>([]);

  const refresh = useCallback(async () => {
    setDraft(await address());
    setHidden((await chrome.storage.local.get<{ hidden?: string[] }>("hidden")).hidden ?? []);
    setStatus(await check());
  }, []);

  useEffect(() => {
    document.title = t("optionsTitle");
    void refresh();
    const onChange = (changes: Record<string, chrome.storage.StorageChange>, area: string) => {
      if (area === "local" && changes.hidden) setHidden((changes.hidden.newValue as string[] | undefined) ?? []);
    };
    chrome.storage.onChanged.addListener(onChange);
    return () => chrome.storage.onChanged.removeListener(onChange);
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
      <Box component="main" sx={{ maxWidth: 560, mx: "auto", px: 2, py: 4 }}>
        <B4Card sx={{ p: 3 }}>
          <Stack spacing={2}>
            <Typography component="h1" sx={{ fontSize: 18, fontWeight: 600, lineHeight: 1.3 }}>
              {t("optionsTitle")}
            </Typography>
            <Divider sx={{ borderColor: colors.border.light }} />
            <form onSubmit={(e) => void connect(e)}>
              <Stack direction="row" spacing={1} alignItems="flex-start">
                <TextField
                  size="small"
                  fullWidth
                  label={t("addressLabel")}
                  placeholder={t("addressPlaceholder")}
                  value={draft}
                  onChange={(e) => setDraft(e.target.value)}
                  slotProps={{ inputLabel: { shrink: true } }}
                  sx={fieldSx}
                />
                <Button
                  type="submit"
                  variant="contained"
                  startIcon={<ConnectIcon />}
                  disabled={!draft.trim()}
                  sx={{ height: CONTROL_HEIGHT, flexShrink: 0 }}
                >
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
            {hidden.length > 0 && (
              <>
                <Divider sx={{ borderColor: colors.border.light }} />
                <Typography component="h2" sx={type.section}>
                  {t("hiddenTitle")}
                </Typography>
                <Stack direction="row" useFlexGap flexWrap="wrap" sx={{ gap: 0.75 }}>
                  {hidden.map((site) => (
                    <Chip key={site} size="small" variant="outlined" label={site} onDelete={() => void unhide(site)} />
                  ))}
                </Stack>
              </>
            )}
          </Stack>
        </B4Card>
      </Box>
    </Box>
  );
}
