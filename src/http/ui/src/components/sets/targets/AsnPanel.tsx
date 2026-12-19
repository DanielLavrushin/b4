import {
  memo,
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  Box,
  Button,
  CircularProgress,
  IconButton,
  Stack,
  Tooltip,
  Typography,
} from "@mui/material";
import {
  AddIcon,
  AsnIcon,
  ClearIcon,
  EyeIcon,
  RefreshIcon,
} from "@b4.icons";
import {
  B4Badge,
  B4FieldMessage,
  B4Help,
  B4PlusButton,
  B4TextField,
} from "@b4.elements";
import { colors, radius, typography } from "@design";
import { useTranslation } from "react-i18next";
import { ApiError } from "@api/apiClient";
import { asnApi } from "@api/asn";
import { useSnackbar } from "@context/SnackbarProvider";
import { useChangedFields } from "@context/ChangedFieldsContext";
import { useAsnCache, useAsnViews } from "@hooks/useAsn";
import { AsnFacts, AsnLargeNetworkAlert } from "@common/AsnFacts";
import {
  AsnLookup,
  AsnView,
  formatAsn,
  isAsnResolved,
  parseAsnInput,
} from "@models/asn";
import { B4SetConfig } from "@models/config";
import { localizeApiError } from "@utils";
import { SetStats } from "../Manager";
import { OtherSetsTargets, asnOverlapKey } from "./overlap";
import { AsnPrefixesDialog } from "./AsnPrefixesDialog";

interface AsnPanelProps {
  config: B4SetConfig;
  stats?: SetStats;
  otherSetsTargets?: OtherSetsTargets;
  scrollIntoView?: boolean;
  onChange: (field: string, value: string | string[] | boolean) => void;
}

interface ResolveFailure {
  id: string;
  message: string;
  retryable: boolean;
}

type RowState = "loading" | "resolved" | "unresolved" | "unknown";

export const AsnPanel = ({
  config,
  stats,
  otherSetsTargets,
  scrollIntoView,
  onChange,
}: AsnPanelProps) => {
  const { t, i18n } = useTranslation();
  const headingId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (!scrollIntoView) return;
    const heading = headingRef.current;
    if (!heading) return;
    heading.scrollIntoView({ block: "start" });
    heading.focus({ preventScroll: true });
  }, [scrollIntoView]);
  const { showSuccess, showError } = useSnackbar();
  const asns = useMemo(() => config.targets.asns ?? [], [config.targets.asns]);
  const asnsRef = useRef(asns);
  useEffect(() => {
    asnsRef.current = asns;
  }, [asns]);

  const viewsQuery = useAsnViews({ watchIds: asns });
  const views = viewsQuery.data;
  const { store, invalidate } = useAsnCache();

  const [input, setInput] = useState("");
  const [busy, setBusy] = useState(false);
  const [inputError, setInputError] = useState("");
  const [notice, setNotice] = useState("");
  const [failure, setFailure] = useState<ResolveFailure | null>(null);
  const [lookup, setLookup] = useState<AsnLookup | null>(null);
  const [refreshing, setRefreshing] = useState<Set<string>>(new Set());
  const [previewId, setPreviewId] = useState<string | null>(null);

  const parsed = input.trim() ? parseAsnInput(input) : null;
  const overlapSets =
    parsed?.kind === "asn"
      ? otherSetsTargets?.get(asnOverlapKey(parsed.id))
      : undefined;

  const clearFeedback = () => {
    setInputError("");
    setNotice("");
    setFailure(null);
    setLookup(null);
  };

  const handleInput = (value: string) => {
    setInput(value);
    clearFeedback();
  };

  const addIds = (ids: string[]) => {
    const current = asnsRef.current;
    const next = [...current];
    for (const id of ids) if (!next.includes(id)) next.push(id);
    if (next.length !== current.length) onChange("targets.asns", next);
  };

  const resolveAndAdd = async (id: string) => {
    if (asnsRef.current.includes(id)) {
      setNotice(t("sets.targets.asn.alreadyAdded", { asn: formatAsn(id) }));
      return;
    }
    setBusy(true);
    setFailure(null);
    setInputError("");
    try {
      const view = await asnApi.resolve(id);
      if (views) store(view);
      else void invalidate();
      addIds([id]);
      setInput("");
      setLookup(null);
      setNotice("");
    } catch (e) {
      setFailure({
        id,
        message: localizeApiError(e),
        retryable: !(e instanceof ApiError && e.code === "asn_invalid"),
      });
    } finally {
      setBusy(false);
    }
  };

  const lookupAddress = async (ip: string) => {
    setBusy(true);
    setLookup(null);
    try {
      setLookup(await asnApi.lookup(ip));
    } catch (e) {
      setInputError(localizeApiError(e));
    } finally {
      setBusy(false);
    }
  };

  const handleSubmit = () => {
    if (!parsed || busy) return;
    clearFeedback();
    switch (parsed.kind) {
      case "asn":
        void resolveAndAdd(parsed.id);
        return;
      case "ip":
        void lookupAddress(parsed.ip);
        return;
      case "reserved":
        setInputError(t("sets.targets.asn.reserved", { value: parsed.value }));
        return;
      default:
        setInputError(t("sets.targets.asn.invalid", { value: parsed.value }));
    }
  };

  const addAnyway = () => {
    if (!failure) return;
    addIds([failure.id]);
    setFailure(null);
    setInput("");
    setLookup(null);
  };

  const refresh = useCallback(
    (id: string) => {
      const run = async () => {
        setRefreshing((prev) => new Set(prev).add(id));
        try {
          const view = await asnApi.resolve(id, true);
          store(view);
          showSuccess(t("sets.targets.asn.refreshed", { asn: formatAsn(id) }));
        } catch (e) {
          showError(
            t("sets.targets.asn.refreshFailed", {
              asn: formatAsn(id),
              error: localizeApiError(e),
            }),
          );
          void invalidate();
        } finally {
          setRefreshing((prev) => {
            const next = new Set(prev);
            next.delete(id);
            return next;
          });
        }
      };
      void run();
    },
    [invalidate, showError, showSuccess, store, t],
  );

  const remove = useCallback(
    (id: string) =>
      onChange(
        "targets.asns",
        asnsRef.current.filter((a) => a !== id),
      ),
    [onChange],
  );

  const rowState = (id: string): RowState => {
    if (views) return isAsnResolved(views[id]) ? "resolved" : "unresolved";
    if (viewsQuery.isLoading) return "loading";
    if (stats?.asn_unresolved?.includes(id)) return "unresolved";
    return "unknown";
  };

  const previewView = previewId ? (views?.[previewId] ?? null) : null;

  return (
    <Box component="section" aria-labelledby={headingId}>
      <Box sx={{ maxWidth: 640 }}>
        <Typography
          variant="h6"
          component="h3"
          id={headingId}
          ref={headingRef}
          tabIndex={-1}
          sx={{
            display: "flex",
            alignItems: "center",
            gap: 1,
            mb: 0.5,
            scrollMarginTop: 16,
          }}
        >
          <AsnIcon /> {t("sets.targets.asn.title")}
          <B4Help
            label={t("sets.targets.asn.title")}
            info={t("sets.targets.asn.hint")}
            learnMore="sets/targets#asn"
            aiTopic="targets.asns"
          />
        </Typography>
        <Typography
          variant="caption"
          sx={{ display: "block", color: "text.secondary", mb: 2 }}
        >
          {t("sets.targets.asn.description")}
        </Typography>

        <Box sx={{ display: "flex", gap: 1, alignItems: "flex-start" }}>
          <B4TextField
            label={t("sets.targets.asn.inputLabel")}
            value={input}
            slotProps={{ htmlInput: { readOnly: busy } }}
            onChange={(e) => handleInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                handleSubmit();
              }
            }}
            helperText={t("sets.targets.asn.inputHelper")}
            placeholder={t("sets.targets.asn.inputPlaceholder")}
          />
          {busy ? (
            <Box sx={{ p: 1, display: "flex" }}>
              <CircularProgress size={24} sx={{ color: colors.secondary }} />
            </Box>
          ) : (
            <B4PlusButton onClick={handleSubmit} disabled={!parsed} />
          )}
        </Box>

        {overlapSets && overlapSets.length > 0 && (
          <B4FieldMessage severity="info">
            {t("sets.targets.asn.otherSets", {
              asn: parsed?.kind === "asn" ? formatAsn(parsed.id) : "",
              sets: overlapSets.join(", "),
            })}
          </B4FieldMessage>
        )}
        {notice && <B4FieldMessage severity="info">{notice}</B4FieldMessage>}
        {inputError && (
          <B4FieldMessage severity="error">{inputError}</B4FieldMessage>
        )}
        {failure && (
          <B4FieldMessage severity="error">
            <Stack spacing={1} alignItems="flex-start">
              <span>
                {t("sets.targets.asn.resolveFailed", {
                  asn: formatAsn(failure.id),
                  error: failure.message,
                })}
              </span>
              {failure.retryable && (
                <span>{t("sets.targets.asn.addAnywayHint")}</span>
              )}
              {failure.retryable && (
                <Button
                  color="inherit"
                  variant="outlined"
                  size="small"
                  onClick={addAnyway}
                >
                  {t("sets.targets.asn.addAnyway")}
                </Button>
              )}
            </Stack>
          </B4FieldMessage>
        )}
        {lookup && (
          <LookupResult
            lookup={lookup}
            busy={busy}
            inSet={(id) => asns.includes(id)}
            onAdd={(id) => void resolveAndAdd(id)}
          />
        )}
      </Box>

      {asns.length > 0 && (
        <Box sx={{ mt: 3 }}>
          <Box
            sx={{
              display: "flex",
              justifyContent: "space-between",
              alignItems: "center",
              gap: 1,
              mb: 1,
              flexWrap: "wrap",
            }}
          >
            <Box>
              <Typography variant="subtitle2">
                {t("sets.targets.asn.activeTitle")}
              </Typography>
              {!!stats?.asn_ips && (
                <Typography
                  variant="caption"
                  sx={{ color: colors.text.secondary }}
                >
                  {t("sets.targets.asn.savedTotal", {
                    value: stats.asn_ips.toLocaleString(i18n.language),
                  })}
                </Typography>
              )}
            </Box>
            <Button
              size="small"
              onClick={() => onChange("targets.asns", [])}
              startIcon={<ClearIcon />}
            >
              {t("core.clearAll")}
            </Button>
          </Box>

          {viewsQuery.isError && (
            <Box sx={{ mb: 1 }}>
              <B4FieldMessage>
                {t("sets.targets.asn.loadFailed", {
                  error: localizeApiError(viewsQuery.error),
                })}
              </B4FieldMessage>
            </Box>
          )}

          <Stack spacing={1}>
            {asns.map((id) => (
              <MemoAsnRow
                key={id}
                id={id}
                view={views?.[id]}
                state={rowState(id)}
                setName={config.name}
                ipVersion={config.targets.ip_version}
                refreshing={refreshing.has(id)}
                onRefresh={refresh}
                onPreview={setPreviewId}
                onRemove={remove}
              />
            ))}
          </Stack>
        </Box>
      )}

      <AsnPrefixesDialog view={previewView} onClose={() => setPreviewId(null)} />
    </Box>
  );
};

interface LookupResultProps {
  lookup: AsnLookup;
  busy: boolean;
  inSet: (id: string) => boolean;
  onAdd: (id: string) => void;
}

const LookupResult = ({ lookup, busy, inSet, onAdd }: LookupResultProps) => {
  const { t } = useTranslation();
  return (
    <Box
      sx={{
        mt: 1.5,
        p: 1.5,
        bgcolor: colors.background.paper,
        border: `1px solid ${colors.border.default}`,
        borderRadius: radius.sm,
      }}
    >
      <Typography variant="subtitle2">
        {t("sets.targets.asn.lookupTitle", { ip: lookup.ip })}
      </Typography>
      {lookup.prefix && (
        <Typography
          sx={{
            ...typography.recipes.monoSmall,
            color: colors.text.secondary,
          }}
        >
          {t("sets.targets.asn.lookupPrefix", { prefix: lookup.prefix })}
        </Typography>
      )}
      {lookup.asns.length === 0 ? (
        <Typography variant="body2" sx={{ mt: 1, color: colors.text.secondary }}>
          {t("sets.targets.asn.lookupNone", { ip: lookup.ip })}
        </Typography>
      ) : (
        <Stack spacing={0.75} sx={{ mt: 1 }}>
          {lookup.asns.map((origin) => {
            const present = inSet(origin.id);
            return (
              <Stack
                key={origin.id}
                direction="row"
                alignItems="center"
                justifyContent="space-between"
                gap={1}
              >
                <Box sx={{ minWidth: 0 }}>
                  <Typography
                    component="span"
                    sx={{
                      ...typography.recipes.monoSmall,
                      fontWeight: typography.weights.bold,
                      color: colors.secondary,
                      mr: 1,
                    }}
                  >
                    {formatAsn(origin.id)}
                  </Typography>
                  <Typography component="span" variant="body2">
                    {origin.name || t("sets.targets.asn.unnamed")}
                  </Typography>
                </Box>
                <Button
                  size="small"
                  startIcon={<AddIcon />}
                  disabled={busy || present}
                  onClick={() => onAdd(origin.id)}
                  sx={{ flexShrink: 0 }}
                >
                  {present
                    ? t("sets.targets.asn.inSet")
                    : t("sets.targets.asn.lookupAdd", {
                        asn: formatAsn(origin.id),
                      })}
                </Button>
              </Stack>
            );
          })}
        </Stack>
      )}
    </Box>
  );
};

interface AsnRowProps {
  id: string;
  view?: AsnView;
  state: RowState;
  setName: string;
  ipVersion?: string;
  refreshing: boolean;
  onRefresh: (id: string) => void;
  onPreview: (id: string) => void;
  onRemove: (id: string) => void;
}

const AsnRow = ({
  id,
  view,
  state,
  setName,
  ipVersion,
  refreshing,
  onRefresh,
  onPreview,
  onRemove,
}: AsnRowProps) => {
  const { t, i18n } = useTranslation();
  const { changedValues } = useChangedFields();
  const asnsLeaf = changedValues.get("targets.asns");
  const asnChanged =
    !!asnsLeaf &&
    Array.isArray(asnsLeaf.after) &&
    Array.isArray(asnsLeaf.before) &&
    (asnsLeaf.after as unknown[]).includes(id) !==
      (asnsLeaf.before as unknown[]).includes(id);
  const unresolved = state === "unresolved";
  const filtered =
    ipVersion === "4"
      ? view?.v4_count
      : ipVersion === "6"
        ? view?.v6_count
        : undefined;
  const accent = unresolved ? colors.state.warning : colors.border.default;
  const stripe =
    state === "resolved"
      ? colors.state.success
      : unresolved
        ? colors.state.warning
        : colors.secondary;
  const otherSets = (view?.used_by ?? []).filter((name) => name !== setName);
  const showFiltered =
    state === "resolved" &&
    filtered !== undefined &&
    !!view &&
    filtered !== view.prefix_count;

  return (
    <Box
      sx={{
        p: 1.5,
        bgcolor: colors.background.paper,
        border: `1px solid ${accent}`,
        borderLeft: `3px solid ${stripe}`,
        borderRadius: radius.sm,
      }}
    >
      <Stack direction="row" alignItems="flex-start" gap={1}>
        <Box sx={{ flex: 1, minWidth: 0 }}>
          <Stack direction="row" alignItems="center" gap={1} flexWrap="wrap">
            <Typography
              sx={{
                ...typography.recipes.monoSmall,
                fontSize: typography.sizes.md,
                fontWeight: typography.weights.bold,
                color: unresolved ? colors.state.warning : colors.secondary,
              }}
            >
              {formatAsn(id)}
            </Typography>
            <Typography
              variant="body2"
              noWrap
              sx={{ color: colors.text.primary, minWidth: 0 }}
            >
              {view?.name || (state === "loading" ? "" : t("sets.targets.asn.unnamed"))}
            </Typography>
            {asnChanged && (
              <Box
                sx={{
                  width: 6,
                  height: 6,
                  borderRadius: "50%",
                  bgcolor: colors.secondary,
                  flexShrink: 0,
                }}
              />
            )}
            {unresolved && (
              <B4Badge
                label={t("core.asn.pending")}
                color="warning"
                variant="outlined"
              />
            )}
          </Stack>

          {state === "loading" && (
            <Typography variant="caption" sx={{ color: colors.text.secondary }}>
              {t("core.loading")}
            </Typography>
          )}
          {state === "resolved" && view && <AsnFacts view={view} sx={{ mt: 0.5 }} />}
          {showFiltered && (
            <Typography
              variant="caption"
              component="div"
              sx={{ color: colors.text.secondary }}
            >
              {t("sets.targets.asn.filtered", {
                value: (filtered ?? 0).toLocaleString(i18n.language),
                version: ipVersion,
              })}
            </Typography>
          )}
          {unresolved && (
            <Typography
              variant="caption"
              component="div"
              sx={{ mt: 0.5, color: colors.state.warning }}
            >
              {t("core.asn.unresolved")}
            </Typography>
          )}
          {view?.last_error && (
            <Typography
              variant="caption"
              component="div"
              sx={{
                mt: 0.5,
                color: unresolved ? colors.state.warning : colors.text.secondary,
                overflowWrap: "anywhere",
              }}
            >
              {t("core.asn.lastError", { error: view.last_error })}
            </Typography>
          )}
          {otherSets.length > 0 && (
            <Typography
              variant="caption"
              component="div"
              sx={{ mt: 0.5, color: colors.text.secondary }}
            >
              {t("sets.targets.asn.usedByOthers", { sets: otherSets.join(", ") })}
            </Typography>
          )}
        </Box>

        <Stack direction="row" alignItems="center" sx={{ flexShrink: 0 }}>
          <Tooltip title={t("sets.targets.asn.refresh")}>
            <span>
              <IconButton
                size="small"
                aria-label={t("sets.targets.asn.refresh")}
                disabled={refreshing}
                onClick={() => onRefresh(id)}
                sx={{ "&:hover": { color: colors.secondary } }}
              >
                {refreshing ? <CircularProgress size={18} /> : <RefreshIcon fontSize="small" />}
              </IconButton>
            </span>
          </Tooltip>
          <Tooltip title={t("sets.targets.asn.showPrefixes")}>
            <span>
              <IconButton
                size="small"
                aria-label={t("sets.targets.asn.showPrefixes")}
                disabled={!view || view.prefixes.length === 0}
                onClick={() => onPreview(id)}
                sx={{ "&:hover": { color: colors.secondary } }}
              >
                <EyeIcon fontSize="small" />
              </IconButton>
            </span>
          </Tooltip>
          <Tooltip title={t("sets.targets.asn.remove")}>
            <IconButton
              size="small"
              onClick={() => onRemove(id)}
              sx={{ "&:hover": { color: colors.secondary } }}
            >
              <ClearIcon fontSize="small" />
            </IconButton>
          </Tooltip>
        </Stack>
      </Stack>

      {state === "resolved" && <AsnLargeNetworkAlert view={view} sx={{ mt: 1 }} />}
    </Box>
  );
};
const MemoAsnRow = memo(AsnRow);
