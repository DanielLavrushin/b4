import { useState } from "react";
import { Alert, Box, Button, LinearProgress, Stack, Typography } from "@mui/material";
import { CheckCircle as SuccessIcon, OpenInNew as OpenInNewIcon, Stop as StopIcon } from "@mui/icons-material";
import { colors, fonts } from "@design";
import {
  canReplace,
  CURRENT_PRESET,
  ended,
  groupSites,
  setPresetName,
  SiteOutcome,
  siteOutcomes,
  stopAction,
  stopKey,
  StrategyGroup,
  Suite,
  toneOf,
  unappliedNote,
} from "@/discovery";
import { t } from "@/i18n";
import { ResultCard } from "@/ui/ResultCard";

interface Props {
  suite: Suite | null;
  error: string;
  created: Record<string, string>;
  busy: boolean;
  setName?: string;
  onStop: (now: boolean) => Promise<boolean>;
  onCreate: (group: StrategyGroup) => void;
  onReplace: () => void;
  onOpen: () => void;
  onClose: () => void;
}

const mono = { fontFamily: fonts.mono, fontSize: "0.8rem", wordBreak: "break-all" } as const;

function PresetName({ preset }: Readonly<{ preset: string }>) {
  if (preset === CURRENT_PRESET) return <>{t("presetCurrent")}</>;
  const set = setPresetName(preset);
  if (set !== undefined) {
    return (
      <Box component="span" sx={{ overflowWrap: "anywhere" }}>
        {t("presetSet", set)}
      </Box>
    );
  }
  return (
    <Box component="span" sx={mono}>
      {preset}
    </Box>
  );
}

function Done({ text }: Readonly<{ text: string }>) {
  return (
    <Stack direction="row" spacing={0.5} alignItems="center">
      <SuccessIcon sx={{ fontSize: 15, color: colors.state.success }} />
      <Typography variant="caption" color="text.secondary">
        {text}
      </Typography>
    </Stack>
  );
}

function OutcomeText({ o }: Readonly<{ o: SiteOutcome }>) {
  if (!o.outcome) return null;
  if (o.outcome !== "found") {
    return <>{t(`outcome_${o.outcome}`, [String(o.linkStatus)])}</>;
  }
  return (
    <>
      <PresetName preset={o.preset} />
      {o.unconfirmed && `, ${t("notConfirmed")}`}
    </>
  );
}

export function DiscoveryPanel({
  suite,
  error,
  created,
  busy,
  setName,
  onStop,
  onCreate,
  onReplace,
  onOpen,
  onClose,
}: Readonly<Props>) {
  const [asked, setAsked] = useState("");
  if (!suite) {
    return error ? (
      <Alert severity="warning" onClose={onClose}>
        {error}
      </Alert>
    ) : (
      <LinearProgress />
    );
  }
  const done = ended(suite);
  const failed = suite.status === "failed";
  const groups = done && !suite.set_id ? (suite.strategy_groups ?? []).filter((g) => g.set) : [];
  const verdict = done && suite.set_id ? suite.set_verdict : undefined;
  const winner = verdict?.winner_preset ?? "";
  const replace = !!verdict && !!setName && canReplace(suite);
  const rows = siteOutcomes(suite);
  const sameAsRow = rows.length === 1 && (verdict?.status === "not_needed" || verdict?.status === "none");
  const note = unappliedNote(suite);
  const action = stopAction(suite);
  const key = stopKey(suite);
  const stop = () => {
    setAsked(key);
    void onStop(action.now).then((ok) => ok || setAsked(""));
  };
  let title = t("discoveryProgress", [String(suite.completed_checks), String(suite.total_checks)]);
  if (done) title = failed ? t("discoveryFailed") : t("discovery");

  return (
    <ResultCard status={toneOf(suite)} title={title} onClose={done ? onClose : undefined}>
      {!done && (
        <LinearProgress
          variant={suite.total_checks ? "determinate" : "indeterminate"}
          value={suite.total_checks ? (100 * suite.completed_checks) / suite.total_checks : 0}
          sx={{ mb: 1 }}
        />
      )}
      {error && <Typography variant="body2">{error}</Typography>}
      {rows.map((o, i) => (
        <Box key={`${o.site}-${i}`} sx={{ mt: 0.5, fontSize: "0.875rem", color: colors.text.secondary }}>
          <Box component="span" sx={{ ...mono, color: colors.text.primary }}>
            {o.site}
          </Box>{" "}
          <OutcomeText o={o} />
        </Box>
      ))}
      {note && (
        <Typography variant="body2" sx={{ mt: 1 }}>
          {t(note)}
        </Typography>
      )}
      {groups.map((g) => {
        const name = created[g.winner_preset];
        return (
          <Stack key={g.winner_preset} direction="row" spacing={1} alignItems="center" sx={{ mt: 1 }}>
            {groups.length > 1 && <Box sx={{ ...mono, flex: 1, minWidth: 0 }}>{groupSites(g).join(", ")}</Box>}
            {name ? (
              <Done text={name} />
            ) : (
              <Button
                size="small"
                variant="contained"
                disabled={busy}
                sx={{ whiteSpace: "nowrap", flexShrink: 0 }}
                onClick={() => onCreate(g)}
              >
                {t("createSet")}
              </Button>
            )}
          </Stack>
        );
      })}
      {verdict && !sameAsRow && (
        <Typography variant="body2" sx={{ fontWeight: 600, mt: 1 }}>
          {t(`setVerdict_${verdict.status}`)}
        </Typography>
      )}
      {replace && (
        <Stack direction="row" spacing={1} alignItems="center" useFlexGap flexWrap="wrap" sx={{ mt: 1 }}>
          <PresetName preset={winner} />
          {created[winner] ? (
            <Done text={created[winner]} />
          ) : (
            <Button size="small" variant="contained" disabled={busy} sx={{ flexShrink: 0 }} onClick={onReplace}>
              {t("applyTo", [setName ?? ""])}
            </Button>
          )}
        </Stack>
      )}
      <Stack direction="row" spacing={1} sx={{ mt: 1 }}>
        {!done && (
          <Button
            size="small"
            variant="outlined"
            color="inherit"
            startIcon={<StopIcon />}
            disabled={asked === key}
            onClick={stop}
          >
            {t(action.label)}
          </Button>
        )}
        <Button size="small" color="inherit" startIcon={<OpenInNewIcon />} onClick={onOpen}>
          {t("openInB4")}
        </Button>
      </Stack>
    </ResultCard>
  );
}
