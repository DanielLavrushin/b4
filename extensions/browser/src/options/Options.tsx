import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import {
  Alert,
  Box,
  Button,
  Chip,
  Divider,
  IconButton,
  List,
  ListItem,
  ListItemButton,
  ListItemIcon,
  ListItemText,
  Stack,
  TextField,
  Typography,
  type AlertColor,
} from "@mui/material";
import {
  Add as AddIcon,
  Check as CheckIcon,
  Close as CloseIcon,
  DeleteOutline as RemoveIcon,
  Edit as RenameIcon,
  Link as ConnectIcon,
  Logout as LogoutIcon,
} from "@mui/icons-material";
import { B4Card, colors } from "@design";
import {
  access,
  Access,
  addProfile,
  address,
  call,
  derive,
  labelClash,
  logout,
  normalizeAddress,
  Profile,
  profileLabel,
  PROFILE_KEYS,
  Profiles,
  removeProfile,
  renameProfile,
  saveAddress,
  Stored,
  switched,
  switchProfile,
  unhide,
} from "@/api";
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

const readProfiles = async (): Promise<Profiles> => derive(await chrome.storage.local.get<Stored>(PROFILE_KEYS));

const WRAP = { sx: { overflowWrap: "anywhere" } } as const;

function ProfileRow({ p, active, profiles }: Readonly<{ p: Profile; active: boolean; profiles: Profile[] }>) {
  const [name, setName] = useState<string | null>(null);
  const taken = name === null ? "" : labelClash(profiles, p.id, name.trim(), p.b4);

  const rename = (e: FormEvent) => {
    e.preventDefault();
    if (taken) return;
    void renameProfile(p.id, name?.trim() ?? "");
    setName(null);
  };

  if (name !== null) {
    return (
      <ListItem disableGutters>
        <Stack component="form" direction="row" spacing={1} alignItems="flex-start" onSubmit={rename} sx={{ width: "100%" }}>
          <TextField
            size="small"
            fullWidth
            autoFocus
            label={t("profileName")}
            placeholder={new URL(p.b4).host}
            value={name}
            onChange={(e) => setName(e.target.value)}
            onKeyDown={(e) => e.key === "Escape" && setName(null)}
            error={!!taken}
            helperText={taken && t("labelTaken", [taken])}
            slotProps={{ inputLabel: { shrink: true } }}
            sx={fieldSx}
          />
          <Stack direction="row" spacing={1} alignItems="center" sx={{ height: CONTROL_HEIGHT }}>
            <IconButton type="submit" size="small" disabled={!!taken} aria-label={t("save")} title={t("save")}>
              <CheckIcon fontSize="small" />
            </IconButton>
            <IconButton size="small" onClick={() => setName(null)} aria-label={t("cancel")} title={t("cancel")}>
              <CloseIcon fontSize="small" />
            </IconButton>
          </Stack>
        </Stack>
      </ListItem>
    );
  }

  return (
    <ListItem
      disablePadding
      sx={{ "& > .MuiListItemButton-root": { pr: 10 } }}
      secondaryAction={
        <Stack direction="row">
          <IconButton size="small" onClick={() => setName(p.name)} aria-label={t("rename")} title={t("rename")}>
            <RenameIcon fontSize="small" />
          </IconButton>
          <IconButton
            size="small"
            onClick={() => void removeProfile(p.id)}
            aria-label={t("remove")}
            title={t("remove")}
          >
            <RemoveIcon fontSize="small" />
          </IconButton>
        </Stack>
      }
    >
      <ListItemButton selected={active} onClick={() => void switchProfile(p.id)}>
        <ListItemIcon sx={{ minWidth: 32 }}>{active && <CheckIcon fontSize="small" />}</ListItemIcon>
        <ListItemText
          primary={profileLabel(p)}
          secondary={p.name ? p.b4 : undefined}
          slotProps={{ primary: WRAP, secondary: WRAP }}
        />
      </ListItemButton>
    </ListItem>
  );
}

function AddProfile({ onClose, profiles }: Readonly<{ onClose: () => void; profiles: Profile[] }>) {
  const [name, setName] = useState("");
  const [b4, setB4] = useState("");
  const [error, setError] = useState(false);
  const taken = labelClash(profiles, "", name.trim(), b4);

  const add = async (e: FormEvent) => {
    e.preventDefault();
    if (taken) return;
    let origin: string;
    try {
      origin = normalizeAddress(b4);
    } catch {
      setError(true);
      return;
    }
    await addProfile(name.trim(), origin);
    onClose();
  };

  return (
    <form onSubmit={(e) => void add(e)}>
      <Stack spacing={1.5}>
        {error && <Alert severity="error">{t("errAddress")}</Alert>}
        <TextField
          size="small"
          autoFocus
          label={t("profileName")}
          value={name}
          onChange={(e) => setName(e.target.value)}
          error={!!taken}
          helperText={taken && t("labelTaken", [taken])}
          slotProps={{ inputLabel: { shrink: true } }}
          sx={fieldSx}
        />
        <Stack direction="row" spacing={1} alignItems="flex-start">
          <TextField
            size="small"
            fullWidth
            label={t("addressLabel")}
            placeholder={t("addressPlaceholder")}
            value={b4}
            onChange={(e) => setB4(e.target.value)}
            slotProps={{ inputLabel: { shrink: true } }}
            sx={fieldSx}
          />
          <Button
            type="submit"
            variant="contained"
            startIcon={<AddIcon />}
            disabled={!b4.trim() || !!taken}
            sx={{ height: CONTROL_HEIGHT, flexShrink: 0 }}
          >
            {t("add")}
          </Button>
          <Button onClick={onClose} sx={{ height: CONTROL_HEIGHT, flexShrink: 0 }}>
            {t("cancel")}
          </Button>
        </Stack>
      </Stack>
    </form>
  );
}

export function Options() {
  const [draft, setDraft] = useState("");
  const [status, setStatus] = useState<Status | null>(null);
  const [hidden, setHidden] = useState<string[]>([]);
  const [saved, setSaved] = useState<Profiles | null>(null);
  const [adding, setAdding] = useState(false);
  const [firstRun, setFirstRun] = useState(false);
  const asked = useRef(0);

  const refresh = useCallback(async () => {
    const n = ++asked.current;
    const now = await readProfiles();
    if (n === 1) setFirstRun(!now.b4);
    setSaved(now);
    setDraft(now.b4);
    setHidden((await chrome.storage.local.get<{ hidden?: string[] }>("hidden")).hidden ?? []);
    const next = await check();
    if (next?.access === "token" || next?.access === "open") setFirstRun(false);
    if (n === asked.current) setStatus(next);
  }, []);

  useEffect(() => {
    document.title = t("optionsTitle");
    void refresh();
    const onChange = (changes: Record<string, chrome.storage.StorageChange>, area: string) => {
      if (area !== "local") return;
      if (changes.hidden) setHidden((changes.hidden.newValue as string[] | undefined) ?? []);
      if (switched(changes)) {
        setStatus(null);
        void refresh();
      } else if (changes.profiles) void readProfiles().then(setSaved);
    };
    chrome.storage.onChanged.addListener(onChange);
    return () => chrome.storage.onChanged.removeListener(onChange);
  }, [refresh]);

  const profiles = saved?.profiles ?? [];
  const activeName = profiles.find((p) => p.id === saved?.profile)?.name ?? "";
  const clash = labelClash(profiles, saved?.profile ?? "", activeName, draft);

  const connect = async (e: FormEvent) => {
    e.preventDefault();
    if (clash) return;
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
                  error={!!clash}
                  helperText={clash && t("labelTaken", [clash])}
                  slotProps={{ inputLabel: { shrink: true } }}
                  sx={fieldSx}
                />
                <Button
                  type="submit"
                  variant="contained"
                  startIcon={<ConnectIcon />}
                  disabled={!draft.trim() || !!clash}
                  sx={{ height: CONTROL_HEIGHT, flexShrink: 0 }}
                >
                  {t("connect")}
                </Button>
              </Stack>
            </form>
            {status && <Alert severity={status.severity}>{status.text}</Alert>}
            {status?.access === "login" && <LoginForm key={saved?.profile} onDone={() => void refresh()} />}
            {status?.access === "token" && (
              <Box>
                <Button variant="outlined" startIcon={<LogoutIcon />} onClick={() => void signOut()}>
                  {t("logOut")}
                </Button>
              </Box>
            )}
            {profiles.length > (firstRun ? 1 : 0) && (
              <>
                <Divider sx={{ borderColor: colors.border.light }} />
                {profiles.length > 1 && (
                  <>
                    <Typography component="h2" sx={type.section}>
                      {t("profilesTitle")}
                    </Typography>
                    <List dense disablePadding>
                      {profiles.map((p) => (
                        <ProfileRow key={p.id} p={p} active={p.id === saved?.profile} profiles={profiles} />
                      ))}
                    </List>
                  </>
                )}
                {adding ? (
                  <AddProfile onClose={() => setAdding(false)} profiles={profiles} />
                ) : (
                  <Box>
                    <Button startIcon={<AddIcon />} onClick={() => setAdding(true)}>
                      {t("addProfile")}
                    </Button>
                  </Box>
                )}
              </>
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
