import { useCallback, useEffect, useMemo, useState } from "react";
import type { ChangeEvent } from "react";
import type { TFunction } from "i18next";
import {
  Box,
  Button,
  Chip,
  CircularProgress,
  Divider,
  LinearProgress,
  MenuItem,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableRow,
  Typography,
} from "@mui/material";
import { useTranslation } from "react-i18next";

import {
  B4Alert,
  B4Dialog,
  B4FieldMessage,
  B4Help,
  B4TextField,
} from "@b4.elements";
import { ImportExportIcon, UploadIcon } from "@b4.icons";
import { colors } from "@design";
import { useSnackbar } from "@context/SnackbarProvider";
import {
  CONVERT_STATUS_ORDER,
  ConvertNote,
  ConvertRequest,
  ConvertResult,
  ConvertSetPlan,
  ConvertStatus,
  ConvertToolInfo,
  ConvertUnresolved,
  convertApi,
} from "@api/convert";
import { hubApi } from "@api/hub";
import { setsApi } from "@api/sets";
import { HubWarning, formatWarningParam } from "@models/hub";
import { SetsImport, parseSetsImport } from "@models/setGroups";
import { captureApi } from "@api/capture";
import {
  convertLegacySetShape,
  mergeHubLink,
  missingPayloadRefs,
  reportSaveError,
  withAdoptedHubLink,
} from "@utils";
import { udpL7Label } from "./udpL7";

const AUTO = "auto";

const setName = (set: Record<string, unknown>): string =>
  typeof set.name === "string" && set.name !== "" ? set.name : "?";

const statusColor: Record<ConvertStatus, string> = {
  mapped: colors.state.success,
  approximated: colors.state.info,
  degenerate: colors.state.warning,
  unsupported: colors.state.warning,
  not_applicable: colors.text.secondary,
  unknown: colors.state.error,
  invalid: colors.state.error,
};

interface ImportToolDialogProps {
  open: boolean;
  onClose: () => void;
  onImported: () => void;
}

export function ImportToolDialog({
  open,
  onClose,
  onImported,
}: Readonly<ImportToolDialogProps>) {
  const { t } = useTranslation();
  const { showSuccess, showError, showSnackbar } = useSnackbar();

  const [tools, setTools] = useState<ConvertToolInfo[]>([]);
  const [text, setText] = useState("");
  const [domains, setDomains] = useState("");
  const [tool, setTool] = useState(AUTO);
  const [version, setVersion] = useState(AUTO);
  const [profileDomains, setProfileDomains] = useState<Record<string, string>>(
    {},
  );
  const [result, setResult] = useState<ConvertResult | null>(null);
  const [analyzing, setAnalyzing] = useState(false);
  const [applying, setApplying] = useState(false);
  const [importing, setImporting] = useState(false);
  const [error, setError] = useState("");
  const [collapsed, setCollapsed] = useState(false);
  const parsed = useMemo(() => parseSetsImport(text), [text]);
  const isCommand = parsed.kind === "command";
  const importCount =
    parsed.kind === "sets" ? parsed.sets.length : parsed.kind === "envelope" ? 1 : 0;

  useEffect(() => {
    if (!open) return;
    convertApi
      .getTools()
      .then(setTools)
      .catch(() => setTools([]));
  }, [open]);

  useEffect(() => {
    if (!open) {
      setText("");
      setDomains("");
      setProfileDomains({});
      setTool(AUTO);
      setVersion(AUTO);
      setResult(null);
      setError("");
      setCollapsed(false);
    }
  }, [open]);

  const versions = useMemo(
    () => tools.find((x) => x.tool === tool)?.versions ?? [],
    [tools, tool],
  );

  const request = useCallback((): ConvertRequest => {
    const perProfile: Record<string, string[]> = {};
    for (const [key, value] of Object.entries(profileDomains)) {
      perProfile[key] = splitDomains(value);
    }
    return {
      text,
      tool: tool === AUTO ? undefined : tool,
      version: version === AUTO ? undefined : version,
      domains: splitDomains(domains),
      profile_domains: perProfile,
    };
  }, [text, tool, version, domains, profileDomains]);

  const handleAnalyze = useCallback(async () => {
    setAnalyzing(true);
    setError("");
    try {
      setResult(await convertApi.analyze(request()));
      setCollapsed(true);
    } catch (e) {
      setResult(null);
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setAnalyzing(false);
    }
  }, [request]);

  useEffect(() => {
    if (!result) return;
    const id = setTimeout(() => {
      handleAnalyze().catch(() => {});
    }, 400);
    return () => clearTimeout(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [domains, profileDomains]);

  const handleApply = useCallback(async () => {
    setApplying(true);
    try {
      const applied = await convertApi.apply(request());
      showSuccess(
        t("sets.convert.applied", {
          count: applied.sets.length,
          tool: applied.tool_label,
        }),
      );
      const moved = applied.moved_from ?? [];
      if (moved.length > 0) {
        const domains = [...new Set(moved.map((m) => m.domain))];
        const shown = domains.slice(0, 5).join(", ");
        showSnackbar(
          t("sets.convert.movedFrom", {
            count: domains.length,
            domains: domains.length > 5 ? `${shown}, ...` : shown,
            sets: [...new Set(moved.map((m) => m.set_name))].join(", "),
          }),
          "warning",
        );
      }
      onImported();
      onClose();
    } catch (e) {
      showError(e instanceof Error ? e.message : String(e));
    } finally {
      setApplying(false);
    }
  }, [request, showSuccess, showError, showSnackbar, onImported, onClose, t]);

  const loadFile = (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;
    void file.text().then(
      (content) => {
        setText(content);
        setResult(null);
        setError("");
        setCollapsed(false);
      },
      () => showError(t("sets.convert.fileFailed")),
    );
  };

  const handleImport = useCallback(async () => {
    if (parsed.kind !== "sets" && parsed.kind !== "envelope") return;
    setImporting(true);
    try {
      let doc = { group: "", sets: [] as Record<string, unknown>[] };
      let warnings: HubWarning[] = [];
      if (parsed.kind === "envelope") {
        const opened = await hubApi.importEnvelope(parsed.envelope);
        warnings = opened.warnings ?? [];
        doc.sets = [
          {
            ...opened.set,
            name: opened.set.name || parsed.envelope.title,
            hub: mergeHubLink(undefined, opened.set.hub, true).hub,
          },
        ];
      } else {
        doc = {
          group: parsed.group,
          sets: parsed.sets.map((set) =>
            withAdoptedHubLink(convertLegacySetShape(set)),
          ),
        };
      }
      const created = await setsApi.importSetGroup(doc);
      showSuccess(
        created.group
          ? t("sets.convert.imported", {
              count: created.sets.length,
              group: created.group,
            })
          : t("sets.convert.importedNoGroup", { count: created.sets.length }),
      );
      if (warnings.length > 0) {
        showSnackbar(
          warnings
            .map((w) =>
              t(`sets.importExport.warnings.${w.code}`, {
                defaultValue: w.code,
                ...Object.fromEntries(
                  Object.entries(w.params ?? {}).map(([k, v]) => [
                    k,
                    formatWarningParam(v),
                  ]),
                ),
              }),
            )
            .join(" "),
          "warning",
        );
      }
      void captureApi.list().then(
        (files) => {
          const missing = missingPayloadRefs(
            created.sets,
            files.map((file) => file.filepath),
          );
          if (missing.length === 0) return;
          showSnackbar(
            t("sets.convert.missingPayloads", {
              count: missing.length,
              files: missing.join(", "),
            }),
            "warning",
          );
        },
        () => undefined,
      );
      onImported();
      onClose();
    } catch (e) {
      reportSaveError(e, showError, t, "sets.convert.importFailed");
    } finally {
      setImporting(false);
    }
  }, [parsed, showSuccess, showError, showSnackbar, onImported, onClose, t]);

  const grouped = useMemo(() => groupNotes(result), [result]);

  return (
    <B4Dialog
      open={open}
      onClose={onClose}
      maxWidth="lg"
      fullWidth
      icon={<ImportExportIcon />}
      title={t("sets.convert.title")}
      subtitle={t("sets.convert.subtitle")}
      actions={
        <>
          <Button onClick={onClose}>{t("core.cancel")}</Button>
          <Box sx={{ flex: 1 }} />
          <Button component="label" startIcon={<UploadIcon />}>
            {t("sets.convert.openFile")}
            <input hidden type="file" onChange={loadFile} />
          </Button>
          {isCommand && (
            <Button
              onClick={() => {
                handleAnalyze().catch(() => {});
              }}
              disabled={analyzing}
              variant="outlined"
              startIcon={analyzing ? <CircularProgress size={16} /> : undefined}
            >
              {t("sets.convert.analyze")}
            </Button>
          )}
          {isCommand ? (
            <Button
              onClick={() => {
                handleApply().catch(() => {});
              }}
              disabled={!result || !result.applicable || applying}
              variant="contained"
              startIcon={applying ? <CircularProgress size={16} /> : undefined}
            >
              {t("sets.convert.createSets", { count: result?.sets.length ?? 0 })}
            </Button>
          ) : (
            <Button
              onClick={() => {
                handleImport().catch(() => {});
              }}
              disabled={importCount === 0 || importing}
              variant="contained"
              startIcon={importing ? <CircularProgress size={16} /> : undefined}
            >
              {importCount === 0
                ? t("sets.convert.import")
                : t("sets.convert.importSets", { count: importCount })}
            </Button>
          )}
        </>
      }
    >
      <Stack gap={2} sx={{ pt: 2 }}>
        {isCommand && (
          <Box sx={{ display: "flex", alignItems: "center", gap: 0.5 }}>
            <Typography variant="body2" sx={{ color: "text.secondary" }}>
              {t("sets.convert.disclaimer")}
            </Typography>
            <B4Help
              label={t("sets.convert.title")}
              info={t("sets.convert.disclaimerInfo")}
              learnMore="sets/import"
            />
          </Box>
        )}

        {collapsed && isCommand ? (
          <Stack
            direction="row"
            gap={1.5}
            alignItems="center"
            sx={{
              border: `1px solid ${colors.border.default}`,
              borderRadius: 1,
              px: 1.5,
              py: 1,
            }}
          >
            <Typography
              variant="caption"
              sx={{
                flex: 1,
                fontFamily: "monospace",
                color: colors.text.secondary,
                overflow: "hidden",
                textOverflow: "ellipsis",
                whiteSpace: "nowrap",
              }}
            >
              {text.replace(/\s+/g, " ").trim()}
            </Typography>
            <Button size="small" onClick={() => setCollapsed(false)}>
              {t("sets.convert.editInput")}
            </Button>
          </Stack>
        ) : (
          <>
            <B4TextField
              label={t("sets.convert.inputLabel")}
              helperText={importHelper(t, parsed)}
              error={parsed.kind === "invalid"}
              info={t("sets.convert.inputInfo")}
              learnMore="sets/import"
              value={text}
              onChange={(e) => setText(e.target.value)}
              multiline
              minRows={4}
              maxRows={16}
              slotProps={{
                input: { sx: { fontFamily: "monospace", fontSize: 13 } },
              }}
            />

            {isCommand && (
            <Stack direction={{ xs: "column", sm: "row" }} gap={2}>
              <B4TextField
                select
                label={t("sets.convert.tool")}
                value={tool}
                onChange={(e) => {
                  setTool(e.target.value);
                  setVersion(AUTO);
                }}
              >
                <MenuItem value={AUTO}>{t("sets.convert.autoDetect")}</MenuItem>
                {tools.map((x) => (
                  <MenuItem key={x.tool} value={x.tool}>
                    {x.label}
                  </MenuItem>
                ))}
              </B4TextField>
              <B4TextField
                select
                label={t("sets.convert.version")}
                value={version}
                onChange={(e) => setVersion(e.target.value)}
                disabled={versions.length === 0}
              >
                <MenuItem value={AUTO}>{t("sets.convert.autoDetect")}</MenuItem>
                {versions.map((v) => (
                  <MenuItem key={v} value={v}>
                    {v}
                  </MenuItem>
                ))}
              </B4TextField>
              <Box sx={{ width: "100%", minWidth: 0 }}>
                <B4TextField
                  label={t("sets.convert.sharedDomainsLabel")}
                  helperText={t("sets.convert.domainsHelper")}
                  info={t("sets.convert.domainsInfo")}
                  learnMore="sets/import"
                  value={domains}
                  onChange={(e) => setDomains(e.target.value)}
                />
              </Box>
            </Stack>
            )}
          </>
        )}

        {error && isCommand && (
          <B4Alert severity="error" noWrapper>
            {error}
          </B4Alert>
        )}

        {result && isCommand && (
          <>
            <Divider />
            <Summary result={result} />

            {result.warnings.map((wrn) => (
              <B4Alert key={wrn.code} severity="warning" noWrapper>
                {t(`sets.convert.warning.${wrn.code}`, {
                  ...wrn.params,
                  defaultValue: wrn.code,
                })}
              </B4Alert>
            ))}

            {grouped.map(({ profile, name, notes }) => (
              <Box key={profile}>
                <ProfileHeader
                  plan={result.plan[profile]}
                  index={profile}
                  name={name}
                  unresolved={result.unresolved.filter(
                    (u) => u.profile === profile,
                  )}
                  value={
                    profileDomains[String(profile)] ??
                    (result.plan[profile]?.domains ?? []).join(", ")
                  }
                  usingShared={
                    profileDomains[String(profile)] === undefined &&
                    sameDomains(result.plan[profile]?.domains, splitDomains(domains))
                  }
                  onChange={(v) =>
                    setProfileDomains((prev) => ({ ...prev, [profile]: v }))
                  }
                />
                <Box sx={{ overflowX: "auto" }}>
                  <Table size="small">
                    <TableHead>
                      <TableRow>
                        <TableCell width="24%">
                          {t("sets.convert.columnOption")}
                        </TableCell>
                        <TableCell width="16%">
                          {t("sets.convert.columnStatus")}
                        </TableCell>
                        <TableCell>{t("sets.convert.columnEffect")}</TableCell>
                      </TableRow>
                    </TableHead>
                    <TableBody>
                      {notes.map((n, i) => (
                        <TableRow key={`${n.token}-${i}`}>
                          <TableCell
                            sx={{
                              fontFamily: "monospace",
                              fontSize: 12.5,
                              wordBreak: "break-all",
                              verticalAlign: "top",
                            }}
                          >
                            {n.token}
                          </TableCell>
                          <TableCell>
                            <Chip
                              size="small"
                              label={t(`sets.convert.status.${n.status}`)}
                              sx={{
                                bgcolor: "transparent",
                                border: `1px solid ${statusColor[n.status]}`,
                                color: statusColor[n.status],
                                height: 20,
                                fontSize: 11,
                              }}
                            />
                          </TableCell>
                          <TableCell>
                            <Typography variant="body2">
                              {t(`sets.convert.reason.${n.reason}`, {
                                ...n.params,
                                defaultValue: n.reason,
                              })}
                            </Typography>
                            {n.fields && n.fields.length > 0 && (
                              <Typography
                                variant="caption"
                                sx={{
                                  color: colors.text.secondary,
                                  fontFamily: "monospace",
                                }}
                              >
                                {n.fields.join("  ")}
                              </Typography>
                            )}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </Box>
              </Box>
            ))}
          </>
        )}
      </Stack>
    </B4Dialog>
  );
}

function importHelper(t: TFunction, parsed: SetsImport): string {
  switch (parsed.kind) {
    case "command":
      return t("sets.convert.foundCommand");
    case "envelope":
      return t("sets.convert.foundShared", {
        name: parsed.envelope.title || setName(parsed.envelope.set),
      });
    case "sets": {
      const names = parsed.sets.map(setName).join(", ");
      return parsed.group
        ? t("sets.convert.foundGroup", { group: parsed.group, names })
        : t("sets.convert.foundSets", { count: parsed.sets.length, names });
    }
    case "invalid":
      return t(`sets.convert.invalid.${parsed.reason}`);
    default:
      return t("sets.convert.inputHelper");
  }
}

function sameDomains(a: string[] | undefined, b: string[]): boolean {
  if (!a || a.length === 0 || a.length !== b.length) return false;
  return a.every((d, i) => d === b[i]);
}

function splitDomains(value: string): string[] {
  return value
    .split(/[\s,;]+/)
    .map((d) => d.trim())
    .filter(Boolean);
}

interface ProfileHeaderProps {
  plan?: ConvertSetPlan;
  index: number;
  name: string;
  unresolved: ConvertUnresolved[];
  value: string;
  usingShared: boolean;
  onChange: (value: string) => void;
}

function ProfileHeader({
  plan,
  index,
  name,
  unresolved,
  value,
  usingShared,
  onChange,
}: Readonly<ProfileHeaderProps>) {
  const { t } = useTranslation();
  const entry = plan?.role !== "fallback";
  const reached = entry || (plan?.fallback_for ?? -1) >= 0;
  const acceptsTargets = plan?.accepts_targets ?? true;
  const protocols = (plan?.filter_l7 ?? [])
    .map((p) => udpL7Label(t, p))
    .join(", ");

  return (
    <Stack gap={1} sx={{ mb: 1 }}>
      <Stack direction="row" gap={1} alignItems="center" flexWrap="wrap">
        <Typography variant="subtitle2">
          {t("sets.convert.profileHeading", { index: index + 1, name })}
        </Typography>
        {plan && reached && (
          <Chip
            size="small"
            label={t(`sets.convert.role.${plan.role}`, {
              index: plan.fallback_for + 1,
            })}
            sx={{
              height: 20,
              fontSize: 11,
              bgcolor: "transparent",
              border: `1px solid ${
                entry ? colors.state.success : colors.text.secondary
              }`,
              color: entry ? colors.state.success : colors.text.secondary,
            }}
          />
        )}
        {plan && (
          <Typography variant="caption" sx={{ color: colors.text.secondary }}>
            {plan.strategy}
            {plan.faking ? " + fake" : ""}
            {plan.enabled ? "" : ` - ${t("sets.convert.willBeDisabled")}`}
          </Typography>
        )}
      </Stack>

      {acceptsTargets ? (
        <B4TextField
          label={t("sets.convert.domainsLabel")}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          helperText={
            usingShared && value ? t("sets.convert.usingShared") : undefined
          }
          message={
            unresolved.length > 0 ? (
              <B4FieldMessage>
                {t("sets.convert.unresolvedForProfile", {
                  files: unresolved.map((u) => u.path).join(", "),
                })}
              </B4FieldMessage>
            ) : undefined
          }
        />
      ) : (
        <Typography variant="caption" sx={{ color: colors.text.secondary }}>
          {!reached
            ? t("sets.convert.fallbackUnreached")
            : !entry
              ? t("sets.convert.fallbackNoTargets", {
                  index: (plan?.fallback_for ?? 0) + 1,
                })
              : protocols
                ? t("sets.convert.l7NoTargets", { protocols })
                : t("sets.convert.l7NeedsPortsNoTargets")}
        </Typography>
      )}
    </Stack>
  );
}

function Summary({ result }: Readonly<{ result: ConvertResult }>) {
  const { t } = useTranslation();
  const counts = CONVERT_STATUS_ORDER.filter(
    (s) => countFor(result, s) > 0,
  ).map((s) => ({ status: s, count: countFor(result, s) }));

  return (
    <Stack gap={1}>
      <Stack direction="row" gap={1} alignItems="center" flexWrap="wrap">
        <Chip
          size="small"
          label={`${result.tool_label} ${result.version_label}`}
          color="primary"
        />
        {result.version_inferred && (
          <Chip
            size="small"
            variant="outlined"
            label={t("sets.convert.versionGuessed")}
          />
        )}
        <Typography variant="body2" sx={{ color: colors.text.secondary }}>
          {t("sets.convert.summary", {
            sets: result.sets.length,
            options: result.fidelity.total,
          })}
        </Typography>
      </Stack>

      <Box>
        <Stack
          direction="row"
          justifyContent="space-between"
          alignItems="center"
        >
          <Typography variant="caption" sx={{ color: colors.text.secondary }}>
            {t("sets.convert.fidelity")}
          </Typography>
          <Typography variant="caption">{result.fidelity.score}%</Typography>
        </Stack>
        <LinearProgress
          variant="determinate"
          value={result.fidelity.score}
          sx={{ height: 6, borderRadius: 3 }}
        />
      </Box>

      <Stack direction="row" gap={0.75} flexWrap="wrap">
        {counts.map(({ status, count }) => (
          <Chip
            key={status}
            size="small"
            label={`${t(`sets.convert.status.${status}`)}: ${count}`}
            sx={{
              bgcolor: "transparent",
              border: `1px solid ${statusColor[status]}`,
              color: statusColor[status],
              height: 22,
              fontSize: 11,
            }}
          />
        ))}
      </Stack>
    </Stack>
  );
}

function countFor(result: ConvertResult, status: ConvertStatus): number {
  const f = result.fidelity;
  switch (status) {
    case "mapped":
      return f.mapped;
    case "approximated":
      return f.approximated;
    case "unsupported":
      return f.unsupported;
    case "not_applicable":
      return f.not_applicable;
    case "degenerate":
      return f.degenerate;
    case "unknown":
      return f.unknown;
    case "invalid":
      return f.invalid;
    default:
      return 0;
  }
}

interface NoteGroup {
  profile: number;
  name: string;
  notes: ConvertNote[];
}

function groupNotes(result: ConvertResult | null): NoteGroup[] {
  if (!result) return [];
  const groups = new Map<number, ConvertNote[]>();
  for (const note of result.notes) {
    const list = groups.get(note.profile) ?? [];
    list.push(note);
    groups.set(note.profile, list);
  }
  return [...groups.entries()]
    .sort((a, b) => a[0] - b[0])
    .map(([profile, notes]) => ({
      profile,
      name: result.sets[profile]?.name ?? "",
      notes,
    }));
}
