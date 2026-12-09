import { useState, type FormEvent } from "react";
import { Alert, Button, Stack, TextField } from "@mui/material";
import { Login as LoginIcon } from "@mui/icons-material";
import { B4Error, login } from "@/api";
import { describeError, t } from "@/i18n";
import { CONTROL_HEIGHT, fieldSx } from "./styles";

export function LoginForm({ onDone }: Readonly<{ onDone: () => void }>) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await login(username, password);
      onDone();
    } catch (err) {
      setError(err instanceof B4Error && err.status === 401 ? t("errCredentials") : describeError(err));
    } finally {
      setPassword("");
      setBusy(false);
    }
  };

  return (
    <form onSubmit={(e) => void submit(e)}>
      <Stack spacing={1.5}>
        {error && <Alert severity="error">{error}</Alert>}
        <TextField
          size="small"
          label={t("username")}
          value={username}
          onChange={(e) => setUsername(e.target.value)}
          autoComplete="username"
          autoFocus
          sx={fieldSx}
        />
        <TextField
          size="small"
          type="password"
          label={t("password")}
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          autoComplete="current-password"
          sx={fieldSx}
        />
        <Button
          type="submit"
          variant="contained"
          startIcon={<LoginIcon />}
          disabled={busy || !username || !password}
          sx={{ height: CONTROL_HEIGHT }}
        >
          {t("logIn")}
        </Button>
      </Stack>
    </form>
  );
}
