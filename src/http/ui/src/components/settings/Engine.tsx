import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { NetworkIcon, ToggleOnIcon } from "@b4.icons";
import { B4Config } from "@models/config";
import { systemApi } from "@api/settings";
import {
  B4FormGroup,
  B4Section,
  B4Switch,
  B4Select,
  B4Alert,
  B4FieldMessage,
  B4TextField,
  InterfaceChips,
  useIfaceLabel,
} from "@b4.elements";
import { Box, FormHelperText } from "@mui/material";
import {
  EngineFailure,
  SettingsPropHandlerType,
  SystemInfo,
} from "@models/settings";
import { useChangedFields } from "@context/ChangedFieldsContext";

interface EngineCardProps {
  config: B4Config;
  onChange: (field: string, value: SettingsPropHandlerType) => void;
}

const IPV6_BYPASS_DISMISS_KEY = "b4_ipv6_bypass_dismissed";
const ENGINE_FAILURE_RECHECK_MS = 15000;

export const useEngineStatus = () => {
  const [ipv6BypassCause, setIpv6BypassCause] =
    useState<SystemInfo["ipv6_bypass_cause"]>();
  const [ipv6Uncaptured, setIpv6Uncaptured] = useState(false);
  const [engineFailure, setEngineFailure] = useState<EngineFailure | null>(
    null,
  );

  useEffect(() => {
    systemApi
      .info()
      .then((info) => {
        setIpv6BypassCause(info?.ipv6_bypass_cause);
        setIpv6Uncaptured(info?.ipv6_uncaptured ?? false);
        setEngineFailure(info?.engine_failure ?? null);
      })
      .catch(() => setIpv6BypassCause(undefined));
  }, []);

  const engineFailed = engineFailure !== null;
  useEffect(() => {
    if (!engineFailed) return;
    const timer = setInterval(() => {
      systemApi
        .info()
        .then((info) => setEngineFailure(info?.engine_failure ?? null))
        .catch(() => {});
    }, ENGINE_FAILURE_RECHECK_MS);
    return () => clearInterval(timer);
  }, [engineFailed]);

  return { ipv6BypassCause, ipv6Uncaptured, engineFailure };
};

export const PacketEngineSettings = ({
  config,
  onChange,
  engineFailure,
}: EngineCardProps & { engineFailure: EngineFailure | null }) => {
  const { t } = useTranslation();
  const ifaceLabel = useIfaceLabel(config.iface_details);
  const { registerLabel } = useChangedFields();
  useEffect(() => {
    registerLabel("queue.interfaces", t("core.interfaces"));
  }, [registerLabel, t]);

  const ifaceTraffic = config.iface_traffic ?? {};
  const selectedIfaces = config.queue.interfaces ?? [];
  const leaving = (iface: string) => ifaceTraffic[iface]?.leaving ?? 0;
  const trafficTotal = Object.values(ifaceTraffic).reduce(
    (a, c) => a + c.leaving,
    0,
  );
  const trafficSelected = selectedIfaces.reduce(
    (a, iface) => a + leaving(iface),
    0,
  );
  const uncovered = Object.keys(ifaceTraffic)
    .filter((iface) => !selectedIfaces.includes(iface) && leaving(iface) >= 50)
    .sort((a, b) => leaving(b) - leaving(a));
  const uncoveredShare = Math.round(
    ((trafficTotal - trafficSelected) / Math.max(trafficTotal, 1)) * 100,
  );
  const ifaceFilterSeesNothing =
    selectedIfaces.length > 0 && uncovered.length > 0 && trafficSelected === 0;
  const ifaceFilterSeesLittle =
    selectedIfaces.length > 0 && uncovered.length > 0 && trafficSelected > 0;

  const handleInterfaceToggle = (iface: string) => {
    const current = config.queue.interfaces || [];
    const updated = current.includes(iface)
      ? current.filter((i) => i !== iface)
      : [...current, iface];
    onChange("queue.interfaces", updated);
  };

  const tunOutInterface = config.queue.tun?.out_interface;
  const tunFollowsDefault = !tunOutInterface || tunOutInterface === "auto";

  const tunSettings = (
    <B4FormGroup label={t("settings.Feature.tunSettings")} columns={2}>
      <B4Select
        label={t("settings.Feature.tunOutInterface")}
        value={tunFollowsDefault ? "" : tunOutInterface ?? ""}
        path="queue.tun.out_interface"
        onChange={(e) => onChange("queue.tun.out_interface", e.target.value)}
        options={[
          { value: "", label: t("settings.Feature.tunOutInterfaceAuto") },
          ...(config.available_ifaces ?? [])
            .filter((i) => i !== (config.queue.tun?.device_name || "b4tun0"))
            .map((i) => ({
              value: i,
              label: ifaceLabel(i),
            })),
        ]}
        helperText={t("settings.Feature.tunOutInterfaceDesc")}
        info={t("settings.Feature.tunOutInterfaceInfo")}
      />
      <B4TextField
        value={config.queue.tun?.out_gateway || ""}
        path="queue.tun.out_gateway"
        onChange={(e) => onChange("queue.tun.out_gateway", e.target.value)}
        placeholder={t("settings.Feature.tunOutGatewayPlaceholder")}
        disabled={tunFollowsDefault}
        helperText={t(
          tunFollowsDefault
            ? "settings.Feature.tunOutGatewayAuto"
            : "settings.Feature.tunOutGatewayHelp",
        )}
        selectOnFocus
      />
      <B4TextField
        value={config.queue.tun?.address || "10.255.0.1/30"}
        path="queue.tun.address"
        onChange={(e) => onChange("queue.tun.address", e.target.value)}
        helperText={t("settings.Feature.tunAddressHelp")}
        selectOnFocus
      />
      <B4TextField
        value={config.queue.tun?.device_name || "b4tun0"}
        path="queue.tun.device_name"
        onChange={(e) => onChange("queue.tun.device_name", e.target.value)}
        helperText={t("settings.Feature.tunDeviceNameHelp")}
        selectOnFocus
      />
    </B4FormGroup>
  );

  const captureInterfaces = (
    <B4FormGroup
      label={t("settings.Feature.networkInterfaces")}
      info={t("settings.Feature.networkInterfacesInfo")}
      learnMore="settings/core#network-interfaces"
      columns={1}
    >
      <Box>
        <InterfaceChips
          available={config.available_ifaces ?? []}
          selected={selectedIfaces}
          disabled={false}
          onToggle={handleInterfaceToggle}
          path="queue.interfaces"
          showMissing={false}
          details={config.iface_details}
        />
        {ifaceFilterSeesNothing ? (
          <B4FieldMessage>
            {t("settings.Feature.interfaceFilterSeesNothing", {
              selected: selectedIfaces.join(", "),
              seen: uncovered.join(", "),
            })}
          </B4FieldMessage>
        ) : ifaceFilterSeesLittle ? (
          <B4FieldMessage severity="info">
            {t("settings.Feature.interfaceFilterSeesLittle", {
              percent: Math.max(1, uncoveredShare),
              seen: uncovered.join(", "),
            })}
          </B4FieldMessage>
        ) : (
          <FormHelperText sx={{ color: "text.secondary", m: 0, mt: 0.75 }}>
            {t("settings.Feature.networkInterfacesDesc")}
          </FormHelperText>
        )}
      </Box>
    </B4FormGroup>
  );

  return (
    <B4Section
      title={t("settings.Feature.engineMode")}
      icon={<NetworkIcon />}
      learnMore="settings/core#packet-engine"
    >
      <B4Select
        value={config.queue.mode || "nfqueue"}
        path="queue.mode"
        onChange={(e) =>
          onChange(
            "queue.mode",
            e.target.value === "nfqueue" ? "" : e.target.value,
          )
        }
        options={[
          {
            value: "nfqueue",
            label: t("settings.Feature.engineModeNfqueue"),
          },
          { value: "tun", label: t("settings.Feature.engineModeTun") },
        ]}
        helperText={t("settings.Feature.engineModeHelp")}
        info={t("settings.Feature.engineModeInfo")}
      />
      {engineFailure && (
        <B4Alert severity="error" noWrapper>
          {t("settings.Feature.engineFailed", {
            engine: engineFailure.mode === "tun" ? "TUN" : "NFQUEUE",
            error: engineFailure.error,
          })}
        </B4Alert>
      )}
      {config.queue.mode === "tun" ? tunSettings : captureInterfaces}
    </B4Section>
  );
};

export const IpVersionSettings = ({
  config,
  onChange,
  ipv6BypassCause,
  ipv6Uncaptured,
}: EngineCardProps & {
  ipv6BypassCause: SystemInfo["ipv6_bypass_cause"];
  ipv6Uncaptured: boolean;
}) => {
  const { t } = useTranslation();
  const [ipv6BypassDismissed, setIpv6BypassDismissed] = useState(() => {
    try {
      return localStorage.getItem(IPV6_BYPASS_DISMISS_KEY) === "true";
    } catch {
      return false;
    }
  });

  const dismissIpv6Bypass = () => {
    try {
      localStorage.setItem(IPV6_BYPASS_DISMISS_KEY, "true");
    } catch (e) {
      console.error("Failed to save the IPv6 bypass notice dismissal:", e);
    }
    setIpv6BypassDismissed(true);
  };

  const showIpv6Bypass =
    ipv6BypassCause === "off" && !config.queue.ipv6 && !ipv6BypassDismissed;
  const showIpv6Uncaptured =
    ipv6BypassCause === "uncaptured" && config.queue.ipv6;
  const ipv4FallbackIdle = config.queue.ipv6 && !ipv6Uncaptured;
  const keepIpv6Answers = config.system.dns?.keep_ipv6_answers ?? false;

  return (
    <B4Section
      title={t("settings.Feature.protoFeatures")}
      icon={<ToggleOnIcon />}
      learnMore="settings/core#protocols"
    >
      <B4Switch
        checked={config.queue.ipv4}
        path="queue.ipv4"
        onChange={(checked: boolean) => onChange("queue.ipv4", checked)}
      />
      <B4Switch
        checked={config.queue.ipv6}
        path="queue.ipv6"
        onChange={(checked: boolean) => onChange("queue.ipv6", checked)}
        description={t("settings.Feature.enableIPv6Desc")}
        info={t("settings.Feature.enableIPv6Info")}
      />
      <B4Switch
        checked={!keepIpv6Answers}
        path="system.dns.keep_ipv6_answers"
        onChange={(checked: boolean) =>
          onChange("system.dns.keep_ipv6_answers", !checked)
        }
        disabled={ipv4FallbackIdle}
        description={t(
          ipv4FallbackIdle
            ? "settings.Dns.ipv4FallbackIdle"
            : "settings.Dns.ipv4FallbackDesc",
        )}
        info={t("settings.Dns.ipv4FallbackInfo")}
      />
      {showIpv6Bypass && (
        <B4Alert severity="warning" noWrapper onClose={dismissIpv6Bypass}>
          {t("settings.Feature.ipv6BypassWarning")}
        </B4Alert>
      )}
      {showIpv6Uncaptured && (
        <B4Alert severity="warning" noWrapper>
          {t("settings.Feature.ipv6UncapturedWarning")}
        </B4Alert>
      )}
    </B4Section>
  );
};
