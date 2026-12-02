import { useTranslation } from "react-i18next";
import { Box, FormHelperText, Typography } from "@mui/material";
import { DnsIcon } from "@b4.icons";
import {
  B4FormGroup,
  B4Help,
  B4NumberField,
  B4Section,
  B4Switch,
  InterfaceChips,
} from "@b4.elements";
import { B4Config } from "@models/config";

interface DnsSettingsProps {
  config: B4Config;
  onChange: (
    field: string,
    value: number | boolean | string | string[],
  ) => void;
}

const DEFAULTS = {
  tcp_disabled: false,
  tcp_port: 5453,
  query_timeout_sec: 5,
  tcp_idle_sec: 30,
  tcp_io_sec: 10,
  tcp_dial_sec: 5,
  trusted_interfaces: [] as string[],
};

export const DnsSettings = ({ config, onChange }: DnsSettingsProps) => {
  const { t } = useTranslation();
  const dns = { ...DEFAULTS, ...(config.system.dns ?? {}) };
  const tcpOn = !dns.tcp_disabled;
  const trustedInterfaces = dns.trusted_interfaces;
  const availableTrustedInterfaces = (config.available_ifaces ?? []).filter(
    (iface) => /^[A-Za-z0-9._-]{1,15}$/.test(iface) && iface !== "." && iface !== "..",
  );

  return (
    <B4Section
      title={t("settings.Dns.title")}
      icon={<DnsIcon />}
      learnMore="settings/core#dns"
    >
      <Box sx={{ display: "flex", alignItems: "center", gap: 0.5 }}>
        <Typography variant="body2" sx={{ color: "text.secondary" }}>
          {t("settings.Dns.intro")}
        </Typography>
        <B4Help
          label={t("settings.Dns.title")}
          info={t("settings.Dns.info")}
          learnMore="dns#copied-requests"
        />
      </Box>

      <B4FormGroup
        label={t("settings.Dns.trustedInterfaces")}
        aiTopic="system.dns.trusted_interfaces"
        columns={1}
      >
        <Box>
          <InterfaceChips
            available={availableTrustedInterfaces}
            selected={trustedInterfaces}
            disabled={false}
            onToggle={(iface) =>
              onChange(
                "system.dns.trusted_interfaces",
                trustedInterfaces.includes(iface)
                  ? trustedInterfaces.filter((name) => name !== iface)
                  : [...trustedInterfaces, iface],
              )
            }
            path="system.dns.trusted_interfaces"
            details={config.iface_details}
          />
          <FormHelperText sx={{ color: "text.secondary", m: 0, mt: 0.75 }}>
            {t("settings.Dns.trustedInterfacesHelp")}
          </FormHelperText>
        </Box>
      </B4FormGroup>

      <B4FormGroup label={t("settings.Dns.tcpGroup")} columns={2}>
        <B4Switch
          label={t("settings.Dns.tcpEnable")}
          checked={tcpOn}
          path="system.dns.tcp_disabled"
          onChange={(checked: boolean) =>
            onChange("system.dns.tcp_disabled", !checked)
          }
          description={t("settings.Dns.tcpEnableDesc")}
        />
        {tcpOn && (
          <B4NumberField
            value={dns.tcp_port}
            path="system.dns.tcp_port"
            onChange={(value: number) => onChange("system.dns.tcp_port", value)}
            min={1}
            max={65535}
            helperText={t("settings.Dns.tcpPortHelp")}
          />
        )}
      </B4FormGroup>

      <B4FormGroup label={t("settings.Dns.timeoutGroup")} columns={2}>
        <B4NumberField
          label={t("settings.Dns.queryTimeout")}
          value={dns.query_timeout_sec}
          path="system.dns.query_timeout_sec"
          onChange={(value: number) =>
            onChange("system.dns.query_timeout_sec", value)
          }
          min={1}
          max={60}
          helperText={t("settings.Dns.queryTimeoutHelp")}
        />
        {tcpOn && (
          <B4NumberField
            value={dns.tcp_idle_sec}
            path="system.dns.tcp_idle_sec"
            onChange={(value: number) =>
              onChange("system.dns.tcp_idle_sec", value)
            }
            min={1}
            max={300}
            helperText={t("settings.Dns.tcpIdleHelp")}
          />
        )}
        {tcpOn && (
          <B4NumberField
            value={dns.tcp_io_sec}
            path="system.dns.tcp_io_sec"
            onChange={(value: number) =>
              onChange("system.dns.tcp_io_sec", value)
            }
            min={1}
            max={120}
            helperText={t("settings.Dns.tcpIoHelp")}
          />
        )}
        {tcpOn && (
          <B4NumberField
            value={dns.tcp_dial_sec}
            path="system.dns.tcp_dial_sec"
            onChange={(value: number) =>
              onChange("system.dns.tcp_dial_sec", value)
            }
            min={1}
            max={60}
            helperText={t("settings.Dns.tcpDialHelp")}
          />
        )}
      </B4FormGroup>
    </B4Section>
  );
};
