import { useMemo, useState } from "react";
import { Box, Button, Link, Menu, MenuItem, Typography } from "@mui/material";
import { Link as RouterLink } from "react-router";
import { Trans, useTranslation } from "react-i18next";
import { ConnectionIcon, DeviceIcon } from "@b4.icons";
import {
  B4ChipList,
  B4FieldMessage,
  B4FormGroup,
  B4FormRow,
  B4PlusButton,
  B4SecretField,
  B4Section,
  B4Switch,
  B4TextField,
} from "@b4.elements";
import { useDevices } from "@b4.devices";
import { B4Config } from "@models/config";
import { SettingsPropHandlerType } from "@models/settings";
import { ListenerFields } from "./ListenerFields";

interface Socks5SettingsProps {
  config: B4Config;
  onChange: (field: string, value: SettingsPropHandlerType) => void;
}

type SourceIssue = "invalid" | "all" | null;

const IPV4_RE =
  /^(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])(\.(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])){3}$/;

const isIPv4 = (host: string) => IPV4_RE.test(host);

const isIPv6 = (host: string) =>
  host.includes(":") && /^[0-9a-fA-F:.]+$/.test(host);

const sourceIssue = (raw: string): SourceIssue => {
  const value = raw.trim();
  if (!value) return "invalid";
  const parts = value.split("/");
  if (parts.length > 2) return "invalid";
  const v4 = isIPv4(parts[0]);
  const v6 = !v4 && isIPv6(parts[0]);
  if (!v4 && !v6) return "invalid";
  if (parts.length === 1) return null;
  if (!/^[0-9]{1,3}$/.test(parts[1])) return "invalid";
  const bits = Number(parts[1]);
  if (bits > (v4 ? 32 : 128)) return "invalid";
  return bits === 0 ? "all" : null;
};

export const Socks5Settings = ({ config, onChange }: Socks5SettingsProps) => {
  const { t } = useTranslation();
  const [draft, setDraft] = useState("");
  const [deviceAnchor, setDeviceAnchor] = useState<HTMLElement | null>(null);
  const { devices, loading: devicesLoading, loadDevices } = useDevices();

  const socks5 = config.system.socks5;
  const enabled = socks5?.enabled ?? false;
  const username = socks5?.username || "";
  const password = socks5?.password || "";
  const sources = useMemo(
    () => socks5?.allowed_sources ?? [],
    [socks5?.allowed_sources],
  );

  const draftIssue: SourceIssue = draft.trim() ? sourceIssue(draft) : null;

  const deviceEntries = useMemo(
    () =>
      devices
        .filter((d) => isIPv4(d.ip))
        .map((d) => ({
          ip: d.ip,
          label: d.alias || d.hostname || d.ip,
          entry: `${d.ip}/32`,
        }))
        .filter((d) => !sources.includes(d.entry)),
    [devices, sources],
  );

  const setSources = (next: string[]) =>
    onChange("system.socks5.allowed_sources", next);

  const addSource = (raw: string) => {
    const value = raw.trim();
    if (!value || sourceIssue(value)) return;
    if (!sources.includes(value)) setSources([...sources, value]);
    setDraft("");
  };

  const removeSource = (value: string) =>
    setSources(sources.filter((s) => s !== value));

  const openDevices = (e: React.MouseEvent<HTMLElement>) => {
    setDeviceAnchor(e.currentTarget);
    loadDevices().catch(() => {});
  };

  const pickDevice = (entry: string) => {
    setDeviceAnchor(null);
    if (!sources.includes(entry)) setSources([...sources, entry]);
  };

  const deviceMenuItems = () => {
    if (devicesLoading) {
      return <MenuItem disabled>{t("core.loading")}</MenuItem>;
    }
    if (deviceEntries.length === 0) {
      return <MenuItem disabled>{t("settings.Socks5.noDevices")}</MenuItem>;
    }
    return deviceEntries.map((d) => (
      <MenuItem key={d.ip} onClick={() => pickDevice(d.entry)}>
        {d.label} - {d.entry}
      </MenuItem>
    ));
  };

  const openRelay = enabled && sources.length === 0 && !username && !password;
  const exposed = socks5?.expose ?? false;
  const guarded = (!!username && !!password) || sources.length > 0;
  const webServer = config.system.web_server;
  const webProtected =
    !!webServer?.username &&
    (!!webServer?.password || !!webServer?.password_set);

  let exposeBlocked: string | undefined;
  if (!guarded) {
    exposeBlocked = t("settings.Socks5.exposeNeedsAuth");
  } else if (!webProtected) {
    exposeBlocked = t("settings.Socks5.exposeNeedsWebAuth");
  }

  return (
    <B4Section
      title={t("settings.Socks5.title")}
      icon={<ConnectionIcon />}
      learnMore="settings/core#socks5-proxy"
    >
      <B4FormGroup columns={2}>
        <B4FormRow>
          <B4Switch
            checked={enabled}
            path="system.socks5.enabled"
            onChange={(checked: boolean) =>
              onChange("system.socks5.enabled", checked)
            }
            description={t("settings.Socks5.enableDesc")}
          />
        </B4FormRow>
        <B4FormRow>
          <ListenerFields
            path="system.socks5"
            listener={socks5}
            defaultPort={1080}
            skipSetup={config.system.tables.skip_setup}
            onChange={onChange}
            exposeBlocked={exposeBlocked}
            exposeNote={t("settings.Socks5.exposeNote")}
            disabled={!enabled}
          />
        </B4FormRow>
        <B4TextField
          value={username}
          path="system.socks5.username"
          onChange={(e) => onChange("system.socks5.username", e.target.value)}
          disabled={!enabled}
          helperText={t("settings.Socks5.usernameHelp")}
          autoComplete="new-password"
        />
        <B4SecretField
          value={password}
          path="system.socks5.password"
          onChange={(value) => onChange("system.socks5.password", value)}
          copyable={false}
          disabled={!enabled}
          autoComplete="new-password"
        />
      </B4FormGroup>

      <B4FormGroup
        label={t("settings.Socks5.sources")}
        description={t("settings.Socks5.sourcesDesc")}
        info={t("settings.Socks5.sourcesNote")}
        learnMore="settings/core#allowed-sources"
        columns={1}
      >
        <Box
          sx={{
            display: "flex",
            flexWrap: "wrap",
            gap: 1,
            alignItems: "flex-start",
          }}
        >
          <Box sx={{ flex: "1 1 220px", minWidth: 0 }}>
            <B4TextField
              label={t("settings.Socks5.addSource")}
              value={draft}
              onChange={(e) => setDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  addSource(draft);
                }
              }}
              placeholder={t("settings.Socks5.addSourcePlaceholder")}
              disabled={!enabled}
              error={!!draftIssue}
              helperText={t(
                draftIssue === "invalid"
                  ? "settings.Socks5.sourceInvalid"
                  : draftIssue === "all"
                    ? "settings.Socks5.sourceAll"
                    : "settings.Socks5.addSourceHelp",
              )}
              info={t("settings.Socks5.addSourceInfo")}
            />
          </Box>
          <B4PlusButton
            onClick={() => addSource(draft)}
            disabled={!enabled || !draft.trim() || !!draftIssue}
          />
          <Button
            size="small"
            startIcon={<DeviceIcon />}
            onClick={openDevices}
            disabled={!enabled}
            sx={{ mt: 0.75, whiteSpace: "nowrap" }}
          >
            {t("settings.Socks5.fromDevice")}
          </Button>
        </Box>

        {sources.length > 0 ? (
          <B4ChipList
            items={sources}
            getKey={(s) => s}
            getLabel={(s) => s}
            onDelete={enabled ? removeSource : undefined}
            title={t("settings.Socks5.activeSources")}
            collapsedMax={20}
          />
        ) : (
          <Typography variant="body2" color="text.secondary">
            {t("settings.Socks5.sourcesEmpty")}
          </Typography>
        )}

        {enabled && exposed && guarded && !webProtected && (
          <B4FieldMessage severity="error">
            <Trans
              i18nKey="settings.Socks5.exposeWebAuthMissing"
              components={{
                a: <Link component={RouterLink} to="/settings/system/web" />,
              }}
            />
          </B4FieldMessage>
        )}

        {openRelay && (
          <B4FieldMessage severity={exposed ? "error" : "warning"}>
            {t(
              exposed
                ? "settings.Socks5.exposeOpenRelay"
                : "settings.Socks5.openRelayWarning",
            )}
          </B4FieldMessage>
        )}
      </B4FormGroup>

      <Menu
        anchorEl={deviceAnchor}
        open={!!deviceAnchor}
        onClose={() => setDeviceAnchor(null)}
      >
        {deviceMenuItems()}
      </Menu>
    </B4Section>
  );
};
