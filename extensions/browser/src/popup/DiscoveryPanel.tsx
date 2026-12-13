import { Fragment, useState } from "react";
import { Alert, Box, Button, LinearProgress, Stack, Typography } from "@mui/material";
import { CheckCircle as SuccessIcon, OpenInNew as OpenInNewIcon, Stop as StopIcon } from "@mui/icons-material";
import { colors } from "@design";
import {
  canReplace,
  CURRENT_PRESET,
  ended,
  groupSites,
  progressOf,
  setPresetName,
  SimilarSet,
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
import { textAction, type } from "@/ui/styles";

interface Props {
  suite: Suite | null;
  error: string;
  created: Record<string, string>;
  busy: boolean;
  setName?: string;
  hosts?: Record<string, string[]>;
  joins?: Record<string, SimilarSet>;
  onStop: (now: boolean) => Promise<boolean>;
  onCreate: (group: StrategyGroup) => void;
  onJoin?: (group: StrategyGroup) => void;
  onAgain?: () => void;
  onReplace: () => void;
  onOpen: () => void;
  onClose: () => void;
}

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
    <Box component="span" sx={type.mono}>
      {preset}
    </Box>
  );
}

function Done({ text }: Readonly<{ text: string }>) {
  return (
    <Stack direction="row" spacing={0.5} alignItems="center">
      <SuccessIcon sx={{ fontSize: 16, color: colors.state.success }} />
      <Typography sx={type.note}>{text}</Typography>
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
  hosts = {},
  joins = {},
  onStop,
  onCreate,
  onJoin,
  onAgain,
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
      <LinearProgress color="secondary" />
    );
  }
  const done = ended(suite);
  const failed = suite.status === "failed";
  const groups = done && !suite.set_id ? (suite.strategy_groups ?? []).filter((g) => g.set) : [];
  const verdict = done && suite.set_id ? suite.set_verdict : undefined;
  const winner = verdict?.winner_preset ?? "";
  const replace = !!verdict && !!setName && canReplace(suite);
  const rows = siteOutcomes(suite);
  const single = groups.length === 1 ? groups[0] : undefined;
  const groupAction = (g: StrategyGroup) => {
    if (created[g.winner_preset]) return <Done text={created[g.winner_preset]} />;
    const join = joins[g.winner_preset];
    return (
      <Stack direction="row" useFlexGap flexWrap="wrap" justifyContent="flex-end" sx={{ gap: 1, minWidth: 0 }}>
        {join && onJoin && (
          <Button size="small" variant="outlined" color="secondary" disabled={busy} onClick={() => onJoin(g)}>
            {t("addToSet", [join.name])}
          </Button>
        )}
        <Button size="small" variant="contained" disabled={busy} sx={{ flexShrink: 0 }} onClick={() => onCreate(g)}>
          {t("createSet")}
        </Button>
      </Stack>
    );
  };
  const hostsLine = (preset: string) =>
    !created[preset] &&
    !!hosts[preset]?.length && (
      <Typography sx={{ ...type.note, mt: 0.5, textAlign: "right" }}>
        {t("pageHostsAlso", [String(hosts[preset].length)])}
      </Typography>
    );
  const sameAsRow = rows.length === 1 && (verdict?.status === "not_needed" || verdict?.status === "none");
  const note = unappliedNote(suite);
  const action = stopAction(suite);
  const key = stopKey(suite);
  const stop = () => {
    setAsked(key);
    void onStop(action.now).then((ok) => ok || setAsked(""));
  };
  const progress = done || asked === key ? null : progressOf(suite);
  let title = t("discovery");
  if (failed) title = t("discoveryFailed");
  if (progress) title = t("discoveryProgress", [String(progress.done), String(progress.total)]);

  return (
    <ResultCard status={toneOf(suite)} title={title} onClose={done ? onClose : undefined}>
      {!done && (
        <LinearProgress
          color="secondary"
          variant={progress ? "determinate" : "indeterminate"}
          value={progress ? (100 * progress.done) / progress.total : undefined}
          sx={{ mb: 1 }}
        />
      )}
      {error && <Typography variant="body2">{error}</Typography>}
      {rows.map((o, i) => (
        <Stack key={`${o.site}-${i}`} direction="row" spacing={1.5} justifyContent="space-between" sx={{ mt: 0.5 }}>
          <Box sx={{ ...type.mono, minWidth: 0 }}>{o.site}</Box>
          <Box sx={{ ...type.note, textAlign: "right" }}>
            <OutcomeText o={o} />
          </Box>
        </Stack>
      ))}
      {note && <Typography sx={{ ...type.note, mt: 1 }}>{t(note)}</Typography>}
      {!single &&
        groups.map((g) => (
          <Fragment key={g.winner_preset}>
            <Stack direction="row" alignItems="center" useFlexGap flexWrap="wrap" sx={{ mt: 1, gap: 1 }}>
              <Box sx={{ ...type.mono, flexShrink: 0, maxWidth: "100%" }}>{groupSites(g).join(", ")}</Box>
              <Box sx={{ ml: "auto", maxWidth: "100%" }}>{groupAction(g)}</Box>
            </Stack>
            {hostsLine(g.winner_preset)}
          </Fragment>
        ))}
      {verdict && !sameAsRow && (
        <Typography variant="body2" sx={{ fontWeight: 600, mt: 1 }}>
          {t(`setVerdict_${verdict.status}`)}
        </Typography>
      )}
      {replace && (
        <Stack
          direction="row"
          spacing={1}
          alignItems="center"
          justifyContent="space-between"
          useFlexGap
          flexWrap="wrap"
          sx={{ mt: 1 }}
        >
          {winner === CURRENT_PRESET ? t("presetCurrentDns") : <PresetName preset={winner} />}
          {created[winner] ? (
            <Done text={created[winner]} />
          ) : (
            <Button
              size="small"
              variant="contained"
              disabled={busy}
              sx={{ flexShrink: 0, maxWidth: "100%", ml: "auto" }}
              onClick={onReplace}
            >
              {t("applyTo", [setName ?? ""])}
            </Button>
          )}
        </Stack>
      )}
      {replace && hostsLine(winner)}
      <Stack
        direction="row"
        spacing={1}
        alignItems="center"
        justifyContent="space-between"
        useFlexGap
        flexWrap="wrap"
        sx={{ mt: 1.5 }}
      >
        <Button
          size="small"
          color="secondary"
          startIcon={<OpenInNewIcon />}
          sx={{ ...textAction, ml: -0.75 }}
          onClick={onOpen}
        >
          {t("openInB4")}
        </Button>
        {!done && (
          <Button
            size="small"
            variant="outlined"
            color="secondary"
            startIcon={<StopIcon />}
            disabled={asked === key || (suite.current_phase === "page_hosts" && !!suite.hosts_skipped)}
            onClick={stop}
          >
            {t(action.label)}
          </Button>
        )}
        {note && onAgain && (
          <Button size="small" variant="contained" disabled={busy} onClick={onAgain}>
            {t("runAgain")}
          </Button>
        )}
        {single && groupAction(single)}
      </Stack>
      {single && hostsLine(single.winner_preset)}
    </ResultCard>
  );
}
