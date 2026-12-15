import { useMemo } from "react";
import { Box, Grid, Stack, Typography } from "@mui/material";
import { EscalateIcon } from "@b4.icons";
import {
  B4FieldMessage,
  B4FormHeader,
  B4Help,
  B4Section,
  B4Select,
  B4Slider,
} from "@b4.elements";
import { B4SetConfig } from "@models/config";
import { useTranslation } from "react-i18next";
import { callsModeOf } from "./udpL7";

export const wouldCreateEscalationCycle = (
  candidate: B4SetConfig,
  currentId: string,
  byId: ReadonlyMap<string, B4SetConfig>,
): boolean => {
  const seen = new Set<string>();
  let cur: B4SetConfig | undefined = candidate;
  while (cur?.escalate?.to) {
    if (cur.escalate.to === currentId) return true;
    if (seen.has(cur.escalate.to)) return false;
    seen.add(cur.escalate.to);
    cur = byId.get(cur.escalate.to);
  }
  return false;
};

interface EscalationSettingsProps {
  config: B4SetConfig;
  allSets: B4SetConfig[];
  onChange: (
    field: string,
    value:
      | string
      | number
      | boolean
      | string[]
      | number[]
      | Record<string, string[]>
      | null
      | undefined,
  ) => void;
}

export const EscalationSettings = ({
  config,
  allSets,
  onChange,
}: EscalationSettingsProps) => {
  const { t } = useTranslation();
  const setsById = useMemo(
    () => new Map(allSets.map((s) => [s.id, s] as const)),
    [allSets],
  );
  const escalateOn = !!config.escalate?.to;
  const backupRouting = setsById.get(config.escalate?.to ?? "")?.routing;
  const backupBlocks =
    !!backupRouting?.enabled && backupRouting.mode === "block";
  const rstOn = config.tcp.rst_protection?.enabled === true;
  const showRstWarn = escalateOn && !rstOn;

  return (
    <Stack spacing={3}>
      <B4Section
        title={t("sets.escalation.sectionTitle")}
        description={t("sets.escalation.sectionDescription")}
        icon={<EscalateIcon />}
        learnMore="sets/escalation"
      >
        <B4FormHeader label={t("sets.escalation.target")} />
        <Grid container spacing={3}>
          <Grid size={{ xs: 12, md: 6 }}>
            <B4Select
              label={t("sets.escalation.escalateTo")}
              value={config.escalate?.to ?? ""}
              path="escalate.to"
              options={[
                { value: "", label: t("sets.escalation.escalateNone") },
                ...allSets
                  .filter(
                    (s) =>
                      s.id &&
                      s.id !== config.id &&
                      callsModeOf(s.udp) !== "only" &&
                      !wouldCreateEscalationCycle(s, config.id, setsById),
                  )
                  .map((s) => ({
                    label: s.enabled
                      ? s.name || s.id
                      : `${s.name || s.id} (${t("sets.escalation.targetDisabled")})`,
                    value: s.id,
                  })),
              ]}
              onChange={(e) => onChange("escalate.to", e.target.value)}
              helperText={t("sets.escalation.escalateHelper")}
              info={t("sets.escalation.escalateToInfo")}
              learnMore="sets/escalation"
              aiTopic="escalate.to"
            />
            {showRstWarn && (
              <B4FieldMessage severity="info">
                {t("sets.escalation.escalateNeedsRstProtection")}
              </B4FieldMessage>
            )}
          </Grid>
        </Grid>

        {escalateOn && (
          <>
            <B4FormHeader label={t("sets.escalation.triggers")} />
            <Box sx={{ display: "flex", alignItems: "center", gap: 0.5 }}>
              <Typography variant="body2" sx={{ color: "text.secondary" }}>
                {t("sets.escalation.triggersHelper")}
              </Typography>
              <B4Help
                label={t("sets.escalation.triggers")}
                info={t("sets.escalation.triggersInfo")}
                learnMore="sets/escalation"
              />
            </Box>
            <Grid container spacing={3}>
              <Grid size={{ xs: 12, md: 6 }}>
                <B4Slider
                  label={t("sets.escalation.stallThreshold")}
                  value={config.escalate?.stall_threshold || 3}
                  path="escalate.stall_threshold"
                  onChange={(value: number) =>
                    onChange("escalate.stall_threshold", value)
                  }
                  min={1}
                  max={20}
                  step={1}
                  helperText={t("sets.escalation.stallThresholdHelper")}
                  learnMore="sets/escalation"
                  aiTopic="escalate.stall_threshold"
                />
              </Grid>
              <Grid size={{ xs: 12, md: 6 }}>
                <B4Slider
                  value={config.escalate?.stall_timeout_ms || 3000}
                  path="escalate.stall_timeout_ms"
                  onChange={(value: number) =>
                    onChange("escalate.stall_timeout_ms", value)
                  }
                  min={500}
                  max={15000}
                  step={500}
                  valueSuffix={t("core.units.ms")}
                  helperText={t("sets.escalation.stallTimeoutHelper")}
                  learnMore="sets/escalation"
                  aiTopic="escalate.stall_timeout_ms"
                />
              </Grid>
              <Grid size={{ xs: 12, md: 6 }}>
                <B4Slider
                  value={config.escalate?.rst_threshold || 3}
                  path="escalate.rst_threshold"
                  onChange={(value: number) =>
                    onChange("escalate.rst_threshold", value)
                  }
                  min={1}
                  max={20}
                  step={1}
                  helperText={t("sets.escalation.rstThresholdHelper")}
                  learnMore="sets/escalation"
                  aiTopic="escalate.rst_threshold"
                />
              </Grid>
              <Grid size={{ xs: 12, md: 6 }}>
                <B4Slider
                  label={t("sets.escalation.rstWindowSec")}
                  value={config.escalate?.rst_window_sec || 30}
                  path="escalate.rst_window_sec"
                  onChange={(value: number) =>
                    onChange("escalate.rst_window_sec", value)
                  }
                  min={5}
                  max={600}
                  step={5}
                  valueSuffix={t("core.units.s")}
                  helperText={t("sets.escalation.rstWindowHelper")}
                  learnMore="sets/escalation"
                  aiTopic="escalate.rst_window_sec"
                />
              </Grid>
              {!backupBlocks && (
                <Grid size={{ xs: 12, md: 6 }}>
                  <B4Slider
                    value={config.escalate?.dns_threshold || 2}
                    path="escalate.dns_threshold"
                    onChange={(value: number) =>
                      onChange("escalate.dns_threshold", value)
                    }
                    min={1}
                    max={10}
                    step={1}
                    helperText={t("sets.escalation.dnsThresholdHelper")}
                    info={t("sets.escalation.dnsThresholdInfo")}
                    learnMore="sets/escalation"
                    aiTopic="escalate.dns_threshold"
                  />
                </Grid>
              )}
            </Grid>

            <B4FormHeader label={t("sets.escalation.tuning")} />
            <Grid container spacing={3}>
              <Grid size={{ xs: 12, md: 6 }}>
                <B4Slider
                  label={t("sets.escalation.ttlMin")}
                  value={Math.round((config.escalate?.ttl_sec || 3600) / 60)}
                  path="escalate.ttl_sec"
                  onChange={(value: number) =>
                    onChange("escalate.ttl_sec", value * 60)
                  }
                  min={5}
                  max={1440}
                  step={15}
                  valueSuffix={t("core.units.min")}
                  helperText={t("sets.escalation.ttlHelper")}
                  learnMore="sets/escalation"
                  aiTopic="escalate.ttl_sec"
                />
              </Grid>
            </Grid>
          </>
        )}
      </B4Section>
    </Stack>
  );
};
