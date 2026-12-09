import { useState, useEffect } from "react";
import {
  Box,
  Stack,
  Typography,
  Collapse,
  Autocomplete,
  ToggleButtonGroup,
  ToggleButton,
  Button,
  Checkbox,
} from "@mui/material";
import { useTranslation } from "react-i18next";
import { Link as RouterLink } from "react-router";
import { CoreIcon, ExpandIcon, CollapseIcon } from "@b4.icons";
import { B4Badge, B4Slider, B4Switch, B4TextField } from "@b4.elements";
import { colors } from "@design";
import { Capture } from "@b4.capture";
import { MAX_RUN_PINS, dnsEndpointError, parsePins, pinsProblem } from "@utils";

export type TLSVersion = "auto" | "tls12" | "tls13";
export type IPVersion = "auto" | "ipv4" | "ipv6";

export interface DiscoveryOptions {
  checkDns: boolean;
  useCache: boolean;
  useCommunity: boolean;
  useSets: boolean;
  payloadFiles: string[];
  validationTries: number;
  tlsVersion: TLSVersion;
  ipVersion: IPVersion;
  stopWhenCovered: boolean;
  dnsServer: string;
  pinsText: string;
}

export const runIpVersion = (choice: IPVersion, tunEngine: boolean): IPVersion =>
  tunEngine && choice === "ipv6" ? "auto" : choice;

export const optionsInvalid = (options: DiscoveryOptions) =>
  (options.checkDns && dnsEndpointError(options.dnsServer) !== null) ||
  pinsProblem(options.pinsText) !== null;

const STORAGE_KEY = "b4_discovery_options";
const EXPANDED_KEY = "b4_discovery_options_expanded";
const SELECT_ALL_PAYLOADS = "__b4_select_all_payloads__";

export const defaultOptions: DiscoveryOptions = {
  checkDns: true,
  useCache: true,
  useCommunity: true,
  useSets: true,
  payloadFiles: [],
  validationTries: 1,
  tlsVersion: "auto",
  ipVersion: "auto",
  stopWhenCovered: true,
  dnsServer: "",
  pinsText: "",
};

const LEGACY_KEYS = {
  skipDns: "b4_discovery_skipdns",
  skipCache: "b4_discovery_skipcache",
  tries: "b4_discovery_validation_tries",
  tls: "b4_discovery_tls_version",
  ip: "b4_discovery_ip_version",
} as const;

function loadLegacyOptions(): DiscoveryOptions | null {
  const read = (key: string) => localStorage.getItem(key);
  if (Object.values(LEGACY_KEYS).every((key) => read(key) === null)) {
    return null;
  }
  const tries = Number(read(LEGACY_KEYS.tries));
  const tls = read(LEGACY_KEYS.tls);
  const ip = read(LEGACY_KEYS.ip);
  const options: DiscoveryOptions = {
    ...defaultOptions,
    checkDns: read(LEGACY_KEYS.skipDns) !== "true",
    useCache: read(LEGACY_KEYS.skipCache) !== "true",
    validationTries: tries >= 1 && tries <= 5 ? tries : 1,
    tlsVersion:
      tls === "tls12" || tls === "tls13" ? (tls) : "auto",
    ipVersion: ip === "ipv4" || ip === "ipv6" ? (ip) : "auto",
  };
  Object.values(LEGACY_KEYS).forEach((key) => localStorage.removeItem(key));
  return options;
}

export function loadOptions(): DiscoveryOptions {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) {
      const legacy = loadLegacyOptions();
      if (legacy) saveOptions(legacy);
      return legacy ?? defaultOptions;
    }
    const parsed = JSON.parse(raw) as Partial<DiscoveryOptions>;
    return { ...defaultOptions, ...parsed, payloadFiles: [] };
  } catch {
    return defaultOptions;
  }
}

export function saveOptions(options: DiscoveryOptions) {
  try {
    localStorage.setItem(
      STORAGE_KEY,
      JSON.stringify({ ...options, payloadFiles: [] }),
    );
  } catch {
    return;
  }
}

interface DiscoveryOptionsPanelProps {
  options: DiscoveryOptions;
  onChange: (options: DiscoveryOptions) => void;
  onClearCache: () => void;
  captures: Capture[];
  disabled?: boolean;
  ipVersionEnabled?: boolean;
  tunEngine?: boolean;
  communityEnabled?: boolean;
  setPicked?: boolean;
  settingsDnsServer?: string;
}

const toggleSx = {
  "& .MuiToggleButton-root": {
    color: colors.text.secondary,
    borderColor: colors.border.default,
    textTransform: "none",
    px: 2,
    "&.Mui-selected": {
      bgcolor: colors.accent.secondary,
      color: colors.secondary,
      borderColor: colors.secondary,
      "&:hover": { bgcolor: colors.accent.secondary },
    },
  },
};

export const DiscoveryOptionsPanel = ({
  options,
  onChange,
  onClearCache,
  captures,
  disabled = false,
  ipVersionEnabled = true,
  tunEngine = false,
  communityEnabled = false,
  setPicked = false,
  settingsDnsServer = "",
}: DiscoveryOptionsPanelProps) => {
  const { t } = useTranslation();
  const [expanded, setExpanded] = useState(
    () => localStorage.getItem(EXPANDED_KEY) === "true",
  );

  useEffect(() => {
    localStorage.setItem(EXPANDED_KEY, String(expanded));
  }, [expanded]);

  const tlsCaptures = captures.filter(
    (c) => c.protocol === "tls" && !c.missing,
  );
  const allPayloadDomains = tlsCaptures.map((c) => c.domain);
  const allPayloadsSelected =
    allPayloadDomains.length > 0 &&
    options.payloadFiles.length === allPayloadDomains.length;
  const payloadSelectionLabel = allPayloadsSelected
    ? t("discovery.options.clearAllPayloads")
    : t("discovery.options.selectAllPayloads", {
        count: allPayloadDomains.length,
      });
  const dnsServerError = dnsEndpointError(options.dnsServer);
  const pinsIssue = pinsProblem(options.pinsText);
  const invalid = optionsInvalid(options);
  const ipVersion = runIpVersion(options.ipVersion, tunEngine);
  const summary = summarize(
    { ...options, ipVersion },
    t,
    ipVersionEnabled,
    setPicked,
  );

  return (
    <Box
      sx={{
        border: `1px solid ${colors.border.default}`,
        borderRadius: 1,
        overflow: "hidden",
      }}
    >
      <Box
        onClick={() => setExpanded((e) => !e)}
        sx={{
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          p: 1.5,
          cursor: "pointer",
          bgcolor: colors.background.dark,
          "&:hover": { bgcolor: colors.accent.primary },
        }}
      >
        <Stack direction="row" alignItems="center" spacing={1}>
          <CoreIcon sx={{ fontSize: 18, color: colors.text.secondary }} />
          <Typography variant="body2" sx={{ color: colors.text.secondary }}>
            {t("discovery.options.title")}
          </Typography>
          {!expanded && (
            <B4Badge
              label={
                invalid
                  ? t("discovery.options.summaryInvalid")
                  : summary || t("discovery.options.defaults")
              }
              sx={{
                height: 20,
                fontSize: "0.7rem",
                bgcolor: invalid
                  ? `${colors.state.error}26`
                  : summary
                    ? colors.accent.secondary
                    : colors.background.paper,
                color: invalid
                  ? colors.state.error
                  : summary
                    ? colors.secondary
                    : colors.text.disabled,
              }}
            />
          )}
        </Stack>
        {expanded ? (
          <CollapseIcon sx={{ fontSize: 18, color: colors.text.secondary }} />
        ) : (
          <ExpandIcon sx={{ fontSize: 18, color: colors.text.secondary }} />
        )}
      </Box>

      <Collapse in={expanded}>
        <Box
          sx={{
            p: 3,
            display: "grid",
            gridTemplateColumns: { xs: "1fr", md: "1fr 1fr" },
            gap: 3,
          }}
        >
          <B4Switch
            label={t("discovery.options.checkDns")}
            description={t("discovery.options.checkDnsHint")}
            info={t("discovery.options.checkDnsInfo")}
            checked={options.checkDns}
            onChange={(checked) => onChange({ ...options, checkDns: checked })}
            disabled={disabled}
          />

          <B4TextField
            label={t("discovery.options.trustedDns")}
            value={options.dnsServer}
            onChange={(e) =>
              onChange({ ...options, dnsServer: e.target.value.trim() })
            }
            placeholder={
              settingsDnsServer
                ? t("discovery.options.trustedDnsFromSettings", {
                    server: settingsDnsServer,
                  })
                : t("discovery.options.trustedDnsBuiltin")
            }
            disabled={disabled || !options.checkDns}
            slotProps={{ inputLabel: { shrink: true } }}
            error={options.checkDns && dnsServerError !== null}
            helperText={
              options.checkDns && dnsServerError
                ? t(`settings.Checker.trustedDnsError.${dnsServerError}`)
                : t("discovery.options.trustedDnsHint")
            }
          />

          <B4TextField
            label={t("discovery.options.pins")}
            value={options.pinsText}
            onChange={(e) => onChange({ ...options, pinsText: e.target.value })}
            placeholder="130.255.77.28 ntc.party"
            multiline
            minRows={2}
            disabled={disabled}
            slotProps={{ inputLabel: { shrink: true } }}
            error={pinsIssue !== null}
            helperText={
              pinsIssue
                ? t(`discovery.options.pinsError.${pinsIssue.kind}`, {
                    value: pinsIssue.value,
                    max: MAX_RUN_PINS,
                  })
                : t("discovery.options.pinsHint")
            }
            info={t("discovery.options.pinsInfo")}
          />

          {setPicked && (
            <B4Switch
              label={t("discovery.options.stopWhenCovered")}
              description={t("discovery.options.stopWhenCoveredHint")}
              info={t("discovery.options.stopWhenCoveredInfo")}
              checked={options.stopWhenCovered}
              onChange={(checked) =>
                onChange({ ...options, stopWhenCovered: checked })
              }
              disabled={disabled}
            />
          )}

          <B4Switch
            label={t("discovery.options.useSets")}
            description={t("discovery.options.useSetsHint")}
            checked={options.useSets}
            onChange={(checked) => onChange({ ...options, useSets: checked })}
            disabled={disabled}
          />

          {communityEnabled && (
            <B4Switch
              label={t("discovery.options.useCommunity")}
              description={t("discovery.options.useCommunityHint")}
              info={t("discovery.options.useCommunityInfo")}
              checked={options.useCommunity}
              onChange={(checked) =>
                onChange({ ...options, useCommunity: checked })
              }
              disabled={disabled}
            />
          )}

          <Box>
            <B4Switch
              label={t("discovery.options.useCache")}
              description={t("discovery.options.useCacheHint")}
              checked={options.useCache}
              onChange={(checked) =>
                onChange({ ...options, useCache: checked })
              }
              disabled={disabled}
            />
            <Button
              size="small"
              onClick={onClearCache}
              disabled={disabled}
              sx={{ textTransform: "none", ml: "50px", mt: 0.5 }}
            >
              {t("discovery.options.forget")}
            </Button>
          </Box>

          <B4Slider
            label={t("discovery.options.validationTries")}
            value={options.validationTries}
            onChange={(value: number) =>
              onChange({ ...options, validationTries: value })
            }
            min={1}
            max={5}
            step={1}
            disabled={disabled}
            helperText={t("discovery.options.validationTriesHint")}
          />

          <Box>
            <Typography variant="body1" sx={{ mb: 0.5 }}>
              {t("discovery.options.tlsVersion")}
            </Typography>
            <ToggleButtonGroup
              value={options.tlsVersion}
              exclusive
              onChange={(_, value) => {
                if (value !== null) {
                  onChange({ ...options, tlsVersion: value as TLSVersion });
                }
              }}
              disabled={disabled}
              size="small"
              sx={toggleSx}
            >
              <ToggleButton value="auto">Auto</ToggleButton>
              <ToggleButton value="tls12">TLS 1.2</ToggleButton>
              <ToggleButton value="tls13">TLS 1.3</ToggleButton>
            </ToggleButtonGroup>
            <Typography
              variant="caption"
              color="text.secondary"
              sx={{ mt: 0.75, display: "block" }}
            >
              {t("discovery.options.tlsVersionHint")}
            </Typography>
          </Box>

          {ipVersionEnabled && (
            <Box>
              <Typography variant="body1" sx={{ mb: 0.5 }}>
                {t("discovery.options.ipVersion")}
              </Typography>
              <ToggleButtonGroup
                value={ipVersion}
                exclusive
                onChange={(_, value) => {
                  if (value !== null) {
                    onChange({ ...options, ipVersion: value as IPVersion });
                  }
                }}
                disabled={disabled}
                size="small"
                sx={toggleSx}
              >
                <ToggleButton value="auto">Auto</ToggleButton>
                <ToggleButton value="ipv4">IPv4</ToggleButton>
                <ToggleButton value="ipv6" disabled={tunEngine}>
                  IPv6
                </ToggleButton>
              </ToggleButtonGroup>
              <Typography
                variant="caption"
                color="text.secondary"
                sx={{ mt: 0.75, display: "block" }}
              >
                {tunEngine
                  ? t("discovery.options.ipVersionTunHint")
                  : t("discovery.options.ipVersionHint")}
              </Typography>
            </Box>
          )}

          <Box>
            <Typography variant="body1" sx={{ mb: 0.5 }}>
              {t("discovery.options.payloads")}
            </Typography>
            {tlsCaptures.length > 0 ? (
              <>
                <Autocomplete
                  multiple
                  disableCloseOnSelect
                  size="small"
                  options={[SELECT_ALL_PAYLOADS, ...allPayloadDomains]}
                  value={options.payloadFiles}
                  onChange={(_, value) => {
                    if (value.includes(SELECT_ALL_PAYLOADS)) {
                      onChange({
                        ...options,
                        payloadFiles: allPayloadsSelected ? [] : allPayloadDomains,
                      });
                      return;
                    }
                    onChange({ ...options, payloadFiles: value });
                  }}
                  filterOptions={(list, state) => {
                    const needle = state.inputValue.trim().toLowerCase();
                    return list.filter((option) =>
                      option === SELECT_ALL_PAYLOADS
                        ? needle === ""
                        : option.toLowerCase().includes(needle),
                    );
                  }}
                  getOptionLabel={(option) =>
                    option === SELECT_ALL_PAYLOADS
                      ? payloadSelectionLabel
                      : option
                  }
                  renderOption={(props, option, state) => {
                    const selectAll = option === SELECT_ALL_PAYLOADS;
                    return (
                      <li {...props} key={option}>
                        <Stack
                          direction="row"
                          alignItems="center"
                          spacing={1}
                          sx={{ width: "100%" }}
                        >
                          <Checkbox
                            size="small"
                            color="secondary"
                            checked={selectAll ? allPayloadsSelected : state.selected}
                            sx={{ p: 0.5, pointerEvents: "none" }}
                          />
                          <Typography
                            variant="body2"
                            sx={{
                              fontWeight: selectAll ? 600 : 400,
                              overflowWrap: "anywhere",
                            }}
                          >
                            {selectAll ? payloadSelectionLabel : option}
                          </Typography>
                        </Stack>
                      </li>
                    );
                  }}
                  disabled={disabled}
                  renderInput={(params) => (
                    <B4TextField
                      {...params}
                      placeholder={
                        options.payloadFiles.length === 0
                          ? t("discovery.options.selectPayloads")
                          : ""
                      }
                      size="small"
                    />
                  )}
                  renderValue={(value, getTagProps) =>
                    value.map((domain, index) => (
                      <B4Badge
                        {...getTagProps({ index })}
                        key={domain}
                        label={domain}
                        size="small"
                        sx={{
                          bgcolor: colors.accent.secondary,
                          border: `1px solid ${colors.secondary}`,
                        }}
                      />
                    ))
                  }
                />
                <Typography
                  variant="caption"
                  color="text.secondary"
                  sx={{ mt: 0.75, display: "block" }}
                >
                  {t("discovery.options.payloadsHint")}
                </Typography>
              </>
            ) : (
              <Typography variant="caption" color="text.secondary">
                {t("discovery.options.noPayloads")}{" "}
                <RouterLink
                  to="/settings/payloads"
                  style={{ color: colors.secondary }}
                >
                  {t("core.nav.settings")}
                </RouterLink>
              </Typography>
            )}
          </Box>
        </Box>
      </Collapse>
    </Box>
  );
};

function summarize(
  options: DiscoveryOptions,
  t: (key: string, opts?: Record<string, unknown>) => string,
  ipVersionEnabled: boolean,
  setPicked: boolean,
): string {
  const parts: string[] = [];
  if (setPicked && !options.stopWhenCovered) {
    parts.push(t("discovery.options.summaryFullSearch"));
  }
  if (!options.checkDns) parts.push(t("discovery.options.summaryNoDns"));
  if (options.checkDns && options.dnsServer) {
    parts.push(
      t("discovery.options.summaryDns", { server: options.dnsServer }),
    );
  }
  const pinned = Object.keys(parsePins(options.pinsText)).length;
  if (pinned > 0) {
    parts.push(t("discovery.options.summaryPins", { count: pinned }));
  }
  if (!options.useSets) parts.push(t("discovery.options.summaryNoSets"));
  if (!options.useCache) parts.push(t("discovery.options.summaryNoCache"));
  if (options.tlsVersion === "tls12") parts.push("TLS 1.2");
  if (options.tlsVersion === "tls13") parts.push("TLS 1.3");
  if (ipVersionEnabled && options.ipVersion === "ipv4") parts.push("IPv4");
  if (ipVersionEnabled && options.ipVersion === "ipv6") parts.push("IPv6");
  if (options.validationTries > 1) {
    parts.push(
      t("discovery.options.tries", { count: options.validationTries }),
    );
  }
  if (options.payloadFiles.length > 0) {
    parts.push(
      t("discovery.options.summaryPayloads", {
        count: options.payloadFiles.length,
      }),
    );
  }
  return parts.join(", ");
}
