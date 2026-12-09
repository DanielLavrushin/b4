import { useState, useRef, useCallback, useEffect, useMemo } from "react";
import { Box, Button, CircularProgress, Stack, Typography } from "@mui/material";
import { useTranslation } from "react-i18next";
import { useLocation, useNavigate } from "react-router";
import {
  StartIcon,
  DiscoveryIcon,
  HistoryIcon,
  ClearIcon,
  LogsIcon,
} from "@b4.icons";
import { colors } from "@design";
import { B4SetConfig } from "@models/config";
import { MAX_DISCOVERY_NOTE, ProbeSuggestion } from "@models/discovery";
import { DomainReassignment, SetDomainMatch } from "@models/sets";
import {
  B4Alert,
  B4Section,
  B4TextField,
  B4ChipList,
  B4PlusButton,
  B4NotifyToggle,
} from "@b4.elements";
import { useSnackbar } from "@context/SnackbarProvider";
import { useDiscovery, useDiscoveryLogs } from "@hooks/useDiscovery";
import { useSets } from "@hooks/useSets";
import { useHubGroupApply } from "@hooks/useHub";
import {
  hubGroupAction,
  hubGroupCovered,
  hubGroupMoved,
  hubGroupWarnings,
} from "@models/hubGroups";
import { warningText } from "@components/hub/text";
import { useTunEngine } from "@hooks/useEngineMode";
import { useHostMatchesInvalidate } from "@hooks/useHostMatches";
import { useCaptures } from "@b4.capture";
import { configApi } from "@b4.settings";
import { discoveryApi } from "@api/discovery";
import { setsApi } from "@api/sets";
import {
  ApplyTarget,
  MAX_PROBE_URLS,
  ProbeUrl,
  buildResultEntries,
  describeApiError,
  describeHubGroupApplyError,
  normalizeProbeUrl,
  parsePins,
  probeUrlLabel,
  sanitizeProbeUrls,
} from "@utils";
import {
  DiscoveryOptionsPanel,
  DiscoveryOptions,
  optionsInvalid,
  loadOptions,
  runIpVersion,
  saveOptions,
} from "./Options";
import { RunPanel } from "./RunPanel";
import { ResultsPanel } from "./ResultsPanel";
import { HubGroupApplyDialog, HubGroupOffer } from "./HubGroupApplyDialog";
import { HistoryTable } from "./HistoryTable";
import { ApplyDialog, ReplaceOptions } from "./ApplyDialog";
import { DiscoveryLogDialog, DiscoveryLogLine } from "./LogPanel";
import { SetPicker, SetUrlHints } from "./SetPicker";
import { VerdictApply } from "./SetVerdictCard";
import { CompanionHint } from "./CompanionHint";

const URL_SEPARATORS = /\s+|,(?=\s|$)/;

interface DiscoveryLocationState {
  urls?: string[];
  setId?: string;
  runId?: string;
}

export const DiscoveryRunner = () => {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const location = useLocation();
  const { showSuccess, showError, showSnackbar } = useSnackbar();
  const [hubGroupOffer, setHubGroupOffer] = useState<HubGroupOffer | null>(
    null,
  );
  const hubGroupApply = useHubGroupApply();
  const [handedOver] = useState(() => {
    const state = location.state as DiscoveryLocationState | null;
    return !!state?.setId || !!state?.urls?.length;
  });
  const {
    running,
    finishing,
    stopping,
    suiteId,
    suite,
    otherRun,
    error,
    history,
    startDiscovery,
    openRun,
    showOtherRun,
    cancelDiscovery,
    finishDiscovery,
    finishRequested,
    resetDiscovery,
    addPresetAsSet,
    replaceStrategy,
    markApplied,
    clearCache,
    clearHistory,
    deleteHistoryDomain,
  } = useDiscovery({ restoreLast: !handedOver });
  const { logs, connected, clearLogs } = useDiscoveryLogs();
  const { addDomainsToSet } = useSets();
  const { captures, loadCaptures } = useCaptures();
  const tunEngine = useTunEngine();

  const [options, setOptions] = useState<DiscoveryOptions>(loadOptions);
  const [ipVersionEnabled, setIpVersionEnabled] = useState(true);
  const [communityEnabled, setCommunityEnabled] = useState(false);
  const [settingsDnsServer, setSettingsDnsServer] = useState("");
  const [checkUrls, setCheckUrls] = useState<string[]>([]);
  const [urlInput, setUrlInput] = useState("");
  const [note, setNote] = useState("");
  const [logOpen, setLogOpen] = useState(false);
  const [applyTarget, setApplyTarget] = useState<ApplyTarget | null>(null);
  const [applying, setApplying] = useState(false);
  const [refused, setRefused] = useState<string[]>([]);
  const [sets, setSets] = useState<B4SetConfig[]>([]);
  const [setsLoaded, setSetsLoaded] = useState(false);
  const [pickedSetId, setPickedSetId] = useState<string | null>(null);
  const [suggestions, setSuggestions] = useState<ProbeSuggestion[]>([]);
  const [suggestionsLoaded, setSuggestionsLoaded] = useState(false);
  const [owners, setOwners] = useState<SetDomainMatch[]>([]);
  const domainInputRef = useRef<HTMLInputElement | null>(null);
  const suggestFor = useRef<string | null>(null);
  const restoredSuite = useRef<string | null>(null);
  const invalidateHostMatches = useHostMatchesInvalidate();

  const loadSets = useCallback(async () => {
    try {
      const list = await setsApi.getSets();
      setSets(Array.isArray(list) ? list : []);
    } catch {
      setSets([]);
    } finally {
      setSetsLoaded(true);
    }
    void invalidateHostMatches();
  }, [invalidateHostMatches]);

  useEffect(() => {
    void loadSets();
  }, [loadSets]);

  const pickedSet = useMemo(
    () =>
      pickedSetId
        ? sets.find((s) => s.id === pickedSetId && !s.routing?.enabled)
        : undefined,
    [sets, pickedSetId],
  );

  useEffect(() => {
    saveOptions(options);
  }, [options]);

  useEffect(() => {
    void loadCaptures();
  }, [loadCaptures]);

  useEffect(() => {
    void configApi
      .get()
      .then((c) => {
        setIpVersionEnabled(!!c.queue?.ipv4 && !!c.queue?.ipv6);
        setCommunityEnabled(Boolean(c.system?.hub?.enabled));
        setSettingsDnsServer(c.system?.checker?.dns_server ?? "");
      })
      .catch(() => {});
  }, []);

  const effectiveIpVersion = ipVersionEnabled
    ? runIpVersion(options.ipVersion, tunEngine)
    : "auto";
  const isReconnecting = !!suiteId && running && !suite;
  const showRun = running && !!suite;
  const showResults = !!suite && !running;
  const busy = running || finishing || isReconnecting;

  const entries = useMemo(
    () => (suite && !running ? buildResultEntries(suite, true) : []),
    [suite, running],
  );

  const start = useCallback(
    (urls: string[], setId?: string | null, runNote?: string) => {
      void startDiscovery(urls, {
        skipDNS: !options.checkDns,
        skipCache: !options.useCache,
        skipCommunity: !communityEnabled || !options.useCommunity,
        skipSets: !options.useSets,
        payloadFiles: options.payloadFiles,
        validationTries: options.validationTries,
        tlsVersion: options.tlsVersion,
        ipVersion: effectiveIpVersion,
        setId: setId ?? undefined,
        stopWhenCovered: setId ? options.stopWhenCovered : undefined,
        dnsServer: options.checkDns ? options.dnsServer : undefined,
        pins: parsePins(options.pinsText),
        note: runNote,
      });
    },
    [startDiscovery, options, effectiveIpVersion, communityEnabled],
  );

  const appendUrls = useCallback((probes: ProbeUrl[]) => {
    setCheckUrls((prev) => {
      const hosts = new Set(prev.map((u) => normalizeProbeUrl(u)?.host ?? u));
      const next = [...prev];
      for (const probe of probes) {
        if (!hosts.has(probe.host)) {
          hosts.add(probe.host);
          next.push(probe.url);
        }
      }
      return next;
    });
  }, []);

  const addUrls = useCallback(
    (raw: string) => {
      const parts = raw
        .split(URL_SEPARATORS)
        .map((l) =>
          l
            .trim()
            .replace(/^["'`]+|["'`]+$/g, "")
            .trim(),
        )
        .filter((l) => l.length > 0);
      if (parts.length === 0) return;
      const bad: string[] = [];
      const good: ProbeUrl[] = [];
      for (const part of parts) {
        const probe = normalizeProbeUrl(part);
        if (probe) good.push(probe);
        else bad.push(part);
      }
      setRefused(bad);
      appendUrls(good);
      setUrlInput("");
    },
    [appendUrls],
  );

  const addSuggested = useCallback(
    (url: string) => {
      const probe = normalizeProbeUrl(url);
      if (probe) appendUrls([probe]);
    },
    [appendUrls],
  );

  const loadSuggestions = useCallback((setId: string, fill: boolean) => {
    suggestFor.current = setId;
    setSuggestions([]);
    setSuggestionsLoaded(false);
    discoveryApi
      .suggest(setId)
      .then((res) => {
        if (suggestFor.current !== setId) return;
        const list = res?.urls ?? [];
        setSuggestions(list);
        setSuggestionsLoaded(true);
        if (fill) {
          const first = sanitizeProbeUrls(list.map((s) => s.url));
          setCheckUrls((prev) => (prev.length === 0 ? first : prev));
        }
      })
      .catch(() => {
        if (suggestFor.current !== setId) return;
        setSuggestions([]);
        setSuggestionsLoaded(true);
      });
  }, []);

  const pickSet = useCallback(
    (setId: string | null, urls?: string[]) => {
      setRefused([]);
      setPickedSetId(setId);
      if (!setId) {
        suggestFor.current = null;
        setSuggestions([]);
        setSuggestionsLoaded(false);
        return;
      }
      const set = sets.find((s) => s.id === setId);
      const given = sanitizeProbeUrls(urls ?? []);
      const stored = sanitizeProbeUrls(set?.discovery?.urls ?? []);
      const initial = given.length > 0 ? given : stored;
      setCheckUrls(initial);
      loadSuggestions(setId, initial.length === 0);
    },
    [sets, loadSuggestions],
  );

  const hostsKey = useMemo(
    () =>
      checkUrls
        .map((u) => normalizeProbeUrl(u)?.host)
        .filter((h): h is string => !!h)
        .join(","),
    [checkUrls],
  );

  useEffect(() => {
    setOwners([]);
    if (!pickedSetId || !hostsKey) return;
    let active = true;
    setsApi
      .checkDomain(hostsKey)
      .then((found) => {
        if (active) setOwners(Array.isArray(found) ? found : []);
      })
      .catch(() => {
        if (active) setOwners([]);
      });
    return () => {
      active = false;
    };
  }, [pickedSetId, hostsKey]);

  useEffect(() => {
    if (!suite?.set_id || restoredSuite.current === suite.id) return;
    restoredSuite.current = suite.id;
    if (suite.set_id === pickedSetId) return;
    setPickedSetId(suite.set_id);
    const urls = sanitizeProbeUrls(
      (suite.domains ?? []).map((d) => d.check_url),
    );
    setCheckUrls(urls);
    loadSuggestions(suite.set_id, false);
  }, [suite, pickedSetId, loadSuggestions]);

  const handleUrlKeyDown = useCallback(
    (e: React.KeyboardEvent<HTMLInputElement>) => {
      if (e.key === "Enter" || e.key === "Tab") {
        if (urlInput.trim()) {
          e.preventDefault();
          addUrls(urlInput);
        }
      }
    },
    [urlInput, addUrls],
  );

  const handleUrlPaste = useCallback(
    (e: React.ClipboardEvent) => {
      const text = e.clipboardData.getData("text");
      if (URL_SEPARATORS.test(text)) {
        e.preventDefault();
        addUrls(text);
      }
    },
    [addUrls],
  );

  const removeUrl = useCallback((url: string) => {
    setCheckUrls((prev) => prev.filter((u) => u !== url));
  }, []);

  useEffect(() => {
    const state = location.state as DiscoveryLocationState | null;
    if (!state?.setId && !state?.urls?.length) return;
    if (state.setId && !setsLoaded) return;
    const target = state.setId
      ? sets.find((s) => s.id === state.setId && !s.routing?.enabled)
      : undefined;
    if (target) pickSet(target.id, state.urls);
    else if (state.urls?.length) addUrls(state.urls.join("\n"));
    navigate(
      { pathname: location.pathname, search: location.search, hash: location.hash },
      { replace: true, state: null },
    )?.catch(() => {});
  }, [
    location.pathname,
    location.search,
    location.hash,
    location.state,
    sets,
    setsLoaded,
    addUrls,
    pickSet,
    navigate,
  ]);

  useEffect(() => {
    const state = location.state as DiscoveryLocationState | null;
    if (!state?.runId) return;
    openRun(state.runId);
    navigate(
      { pathname: location.pathname, search: location.search, hash: location.hash },
      { replace: true, state: null },
    )?.catch(() => {});
  }, [
    location.pathname,
    location.search,
    location.hash,
    location.state,
    openRun,
    navigate,
  ]);

  const describeMoved = (moved?: DomainReassignment[]): string => {
    if (!moved || moved.length === 0) return "";
    return t("discovery.apply.moved", {
      domains: [...new Set(moved.map((m) => m.domain))].join(", "),
      sets: [...new Set(moved.map((m) => m.set_name))].join(", "),
    });
  };

  const handleCreate = async (set: B4SetConfig, hosts: string[]) => {
    const applied = applyTarget;
    setApplying(true);
    const res = await addPresetAsSet(set, applied?.dscpPath, hosts);
    setApplying(false);
    if (!res.success) {
      showError(
        [t("discovery.apply.createFailed"), res.error]
          .filter(Boolean)
          .join(" "),
      );
      return;
    }
    const id = res.data?.id;
    if (applied) await markApplied(applied.domains, applied.preset, id);
    void loadSets();
    showSuccess(
      [
        t("discovery.apply.created", { name: res.data?.name ?? set.name }),
        describeMoved(res.data?.moved),
      ]
        .filter(Boolean)
        .join(" "),
      id
        ? {
            label: t("discovery.apply.openSet"),
            onClick: () => {
              void navigate(`/sets/${id}`);
            },
          }
        : undefined,
    );
    setApplyTarget(null);
  };

  const handleApplyHubGroup = async ({ hubGroup }: HubGroupOffer) => {
    const replace = hubGroupAction(hubGroup) !== "apply";
    try {
      const res = await hubGroupApply.mutateAsync({ id: hubGroup.id, replace });
      setHubGroupOffer(null);
      void loadSets();
      const idle = hubGroupCovered(res).filter((c) => c.idle);
      showSuccess(
        [
          replace
            ? t("hub.group.apply.updated", { group: res.group })
            : t("hub.group.apply.done", {
                group: res.group,
                count: res.sets.length,
              }),
          describeMoved(hubGroupMoved(res)),
          idle.length > 0
            ? t("hub.group.apply.coveredIdle", {
                sets: idle.map((c) => c.set_name).join(", "),
              })
            : "",
        ]
          .filter(Boolean)
          .join(" "),
        {
          label: t("hub.group.apply.openSets"),
          onClick: () => {
            void navigate("/sets");
          },
        },
      );
      const warnings = hubGroupWarnings(res);
      if (warnings.length > 0) {
        showSnackbar(
          warnings
            .map(
              ({ name, warning }) =>
                `${name}: ${warningText(t, "sets.importExport.warnings", warning)}`,
            )
            .join(" "),
          "warning",
        );
      }
    } catch (e) {
      showError(describeHubGroupApplyError(e, t));
    }
  };

  const handleAddToExisting = async (
    setId: string,
    domains: string[],
    pins?: Record<string, string[]>,
  ) => {
    const applied = applyTarget;
    setApplying(true);
    const res = await addDomainsToSet(
      setId,
      domains,
      pins,
      applied?.set,
      applied?.dscpPath,
    );
    setApplying(false);
    if (!res.success) {
      showError(
        [t("discovery.apply.addFailed"), describeApiError(res.error)]
          .filter(Boolean)
          .join(" "),
      );
      return;
    }
    if (applied) await markApplied(applied.domains, applied.preset, setId);
    void loadSets();
    showSuccess(
      [t("discovery.apply.added"), describeMoved(res.data?.moved)]
        .filter(Boolean)
        .join(" "),
      {
        label: t("discovery.apply.openSet"),
        onClick: () => {
          void navigate(`/sets/${setId}`);
        },
      },
    );
    setApplyTarget(null);
  };

  const handleReplaceStrategy = async (
    setId: string,
    set: B4SetConfig,
    domains: string[],
    pins: Record<string, string[]> | undefined,
    opts: ReplaceOptions,
  ) => {
    const applied = applyTarget;
    setApplying(true);
    const res = await replaceStrategy(setId, set, domains, pins, {
      strategyOnly: true,
      keepTargets: opts.keepTargets,
      probeUrls: opts.probeUrls,
      dscpPath: applied?.dscpPath,
      hosts: opts.hosts,
    });
    setApplying(false);
    if (!res.success) {
      showError(
        [t("discovery.apply.replaceFailed"), res.error]
          .filter(Boolean)
          .join(" "),
      );
      return;
    }
    if (applied) await markApplied(applied.domains, applied.preset, setId);
    void loadSets();
    showSuccess(
      [
        t("discovery.apply.replaced", { name: res.data?.name ?? "" }),
        describeMoved(res.data?.moved),
      ]
        .filter(Boolean)
        .join(" "),
      {
        label: t("discovery.apply.openSet"),
        onClick: () => {
          void navigate(`/sets/${setId}`);
        },
      },
    );
    setApplyTarget(null);
  };

  const handleApplyVerdict = async (req: VerdictApply): Promise<boolean> => {
    setApplying(true);
    const res = await replaceStrategy(req.setId, req.set, req.domains, req.pins, {
      strategyOnly: true,
      keepTargets: true,
      probeUrls: req.probeUrls,
      dscpPath: req.dscpPath,
    });
    setApplying(false);
    if (!res.success) {
      showError(
        [t("discovery.apply.replaceFailed"), res.error]
          .filter(Boolean)
          .join(" "),
      );
      return false;
    }
    await markApplied(req.domains, req.preset, req.setId);
    void loadSets();
    const name =
      res.data?.name ?? sets.find((s) => s.id === req.setId)?.name ?? "";
    showSuccess(
      [t("discovery.apply.replaced", { name }), describeMoved(res.data?.moved)]
        .filter(Boolean)
        .join(" "),
      {
        label: t("discovery.apply.openSet"),
        onClick: () => {
          void navigate(`/sets/${req.setId}`);
        },
      },
    );
    return true;
  };

  const handleSaveSetUrls = async (
    setId: string,
    urls: string[],
    removed: string[],
    dropHosts: string[],
  ): Promise<void> => {
    let target: B4SetConfig | undefined;
    try {
      const fresh = await setsApi.getSets();
      target = (Array.isArray(fresh) ? fresh : []).find((s) => s.id === setId);
    } catch {
      target = sets.find((s) => s.id === setId);
    }
    if (!target) return;
    const drop = new Set(dropHosts);
    const stored = target.discovery?.urls ?? [];
    const kept =
      stored.length > 0
        ? stored.filter((u) => {
            const host = normalizeProbeUrl(u)?.host;
            return !host || !drop.has(host);
          })
        : urls;
    try {
      await setsApi.updateSet(target.id, {
        ...target,
        discovery: { ...target.discovery, urls: kept },
      });
      showSuccess(
        t("discovery.verdict.pruned", {
          domains: removed.join(", "),
          name: target.name,
        }),
      );
      await loadSets();
    } catch (e) {
      showError(
        [t("discovery.verdict.pruneFailed"), describeApiError(e)]
          .filter(Boolean)
          .join(" "),
      );
    }
  };

  const handleRerun = (url: string, setId?: string, rerunNote?: string) => {
    const known = setId
      ? sets.find((s) => s.id === setId && !s.routing?.enabled)
      : undefined;
    const stored = sanitizeProbeUrls(known?.discovery?.urls ?? []);
    const runSet = known && stored.length > 0 ? known.id : null;
    const urls = runSet ? stored : [url];
    setRefused([]);
    setPickedSetId(runSet);
    if (!runSet) {
      suggestFor.current = null;
      setSuggestions([]);
      setSuggestionsLoaded(false);
    }
    setCheckUrls(urls);
    setNote(rerunNote ?? "");
    resetDiscovery();
    start(urls, runSet, rerunNote);
  };

  const handleRemoveHistory = (domain: string) => {
    void (async () => {
      const res = await deleteHistoryDomain(domain);
      if (res.success) {
        showSuccess(t("discovery.history.removed", { domain }));
      }
    })();
  };

  const handleClearHistory = () => {
    void (async () => {
      const res = await clearHistory();
      if (res.success) showSuccess(t("discovery.history.cleared"));
      else showError(t("discovery.history.clearFailed"));
    })();
  };

  const handleClearCache = () => {
    void (async () => {
      const res = await clearCache();
      if (res.success) showSuccess(t("discovery.options.cacheCleared"));
      else showError(t("discovery.options.cacheClearFailed"));
    })();
  };

  const runSet = suite?.set_id
    ? sets.find((s) => s.id === suite.set_id)
    : undefined;
  const runSetName = runSet?.name;
  const setTooMany = !!pickedSet && checkUrls.length > MAX_PROBE_URLS;

  const logLine = (
    <DiscoveryLogLine
      logs={logs}
      connected={connected}
      onOpen={() => setLogOpen(true)}
    />
  );

  return (
    <Stack spacing={3}>
      <B4Section
        title={t("discovery.title")}
        description={t("discovery.description")}
        icon={<DiscoveryIcon />}
        action={<B4NotifyToggle hint={t("discovery.notify.hint")} />}
      >
        <CompanionHint />
        {tunEngine && (
          <B4Alert severity="info">{t("discovery.tunNote")}</B4Alert>
        )}
        {isReconnecting && (
          <Box sx={{ display: "flex", alignItems: "center", gap: 2 }}>
            <CircularProgress size={20} sx={{ color: colors.secondary }} />
            <Typography variant="body2" sx={{ color: colors.text.secondary }}>
              {t("discovery.reconnecting")}
            </Typography>
          </Box>
        )}

        {showRun && suite && (
          <RunPanel
            suite={suite}
            stopping={stopping}
            finishRequested={finishRequested}
            canStop={suite.source !== "watchdog"}
            onStop={() => void cancelDiscovery()}
            onFinish={() => void finishDiscovery()}
            logLine={logLine}
            setName={runSetName}
          />
        )}

        {showResults && suite && (
          <ResultsPanel
            suite={suite}
            entries={entries}
            history={history}
            applying={applying}
            canReset={!finishing}
            setName={runSetName}
            runSet={runSet}
            onApply={setApplyTarget}
            onApplyHubGroup={setHubGroupOffer}
            onApplyVerdict={handleApplyVerdict}
            onSaveSetUrls={handleSaveSetUrls}
            onShowLog={() => setLogOpen(true)}
            onNewSearch={resetDiscovery}
          />
        )}

        {showResults && otherRun && (
          <B4Alert
            severity="info"
            sx={{
              flexWrap: { xs: "wrap", sm: "nowrap" },
              "& .MuiAlert-message": { flex: { xs: "1 1 0", sm: "0 1 auto" } },
              "& .MuiAlert-action": {
                width: { xs: "100%", sm: "auto" },
                justifyContent: "flex-end",
                pl: { xs: 0, sm: 2 },
              },
            }}
            action={
              <Button
                color="inherit"
                size="small"
                sx={{ whiteSpace: "nowrap" }}
                onClick={showOtherRun}
              >
                {t("discovery.otherRun.show")}
              </Button>
            }
          >
            {t(`discovery.otherRun.${otherRun.source ?? "web"}`)}
          </B4Alert>
        )}

        {!showRun && !showResults && !isReconnecting && (
          <>
            {sets.length > 0 && (
              <SetPicker
                sets={sets}
                value={pickedSet ? pickedSet.id : null}
                disabled={busy}
                onChange={(id) => pickSet(id)}
              />
            )}
            <Box
              sx={{
                display: "flex",
                gap: 1,
                alignItems: "flex-start",
                flexWrap: "wrap",
                "& > .MuiFormControl-root": { flex: "1 1 220px", minWidth: 0 },
              }}
            >
              <B4TextField
                label={t("discovery.input.label")}
                value={urlInput}
                onChange={(e) => setUrlInput(e.target.value)}
                onKeyDown={handleUrlKeyDown}
                onPaste={handleUrlPaste}
                inputRef={domainInputRef}
                placeholder={t("discovery.input.placeholder")}
                disabled={busy}
                helperText={t("discovery.input.helper")}
              />
              <B4PlusButton
                onClick={() => addUrls(urlInput)}
                disabled={!urlInput.trim() || busy}
              />
              <Button
                startIcon={<StartIcon />}
                variant="contained"
                onClick={() => start(checkUrls, pickedSet?.id, note)}
                disabled={
                  checkUrls.length === 0 ||
                  busy ||
                  setTooMany ||
                  optionsInvalid(options)
                }
                sx={{ whiteSpace: "nowrap" }}
              >
                {t("discovery.start")}
              </Button>
            </Box>
            {refused.length > 0 && (
              <B4Alert severity="warning" onClose={() => setRefused([])}>
                {t("discovery.input.refused", { items: refused.join(", ") })}
              </B4Alert>
            )}
            <B4ChipList
              items={checkUrls}
              getKey={(url) => url}
              getLabel={(url) => probeUrlLabel(url)}
              onDelete={removeUrl}
              emptyMessage={t("discovery.input.empty")}
              showEmpty
            />
            <B4TextField
              label={t("discovery.note.label")}
              value={note}
              onChange={(e) =>
                setNote(
                  Array.from(e.target.value.replace(/\s+/g, " "))
                    .slice(0, MAX_DISCOVERY_NOTE)
                    .join(""),
                )
              }
              placeholder={t("discovery.note.placeholder")}
              disabled={busy}
              helperText={t("discovery.note.helper", {
                count: Array.from(note).length,
                max: MAX_DISCOVERY_NOTE,
              })}
            />
            {pickedSet && (
              <SetUrlHints
                set={pickedSet}
                urls={checkUrls}
                suggestions={suggestions}
                suggestionsLoaded={suggestionsLoaded}
                owners={owners}
                disabled={busy}
                onAdd={addSuggested}
              />
            )}
            <DiscoveryOptionsPanel
              options={options}
              ipVersionEnabled={ipVersionEnabled}
              tunEngine={tunEngine}
              communityEnabled={communityEnabled}
              setPicked={!!pickedSet}
              settingsDnsServer={settingsDnsServer}
              onChange={setOptions}
              onClearCache={handleClearCache}
              captures={captures}
              disabled={busy}
            />
          </>
        )}

        {finishing && !running && (
          <B4Alert severity="info">{t("discovery.finishing")}</B4Alert>
        )}
        {error && <B4Alert severity="error">{error}</B4Alert>}
      </B4Section>

      {history.length > 0 && (
        <B4Section
          title={t("discovery.history.title")}
          description={`${t("discovery.history.sites", { count: history.length })} · ${t("discovery.history.newestFirst")}`}
          icon={<HistoryIcon />}
          action={
            <Stack direction="row" flexWrap="wrap" useFlexGap spacing={1}>
              <Button
                size="small"
                startIcon={<LogsIcon />}
                onClick={() => setLogOpen(true)}
                sx={{ color: colors.text.secondary, textTransform: "none" }}
              >
                {t("discovery.history.lastLog")}
              </Button>
              <Button
                size="small"
                startIcon={<ClearIcon />}
                onClick={handleClearHistory}
                sx={{ color: colors.text.secondary, textTransform: "none" }}
              >
                {t("discovery.history.clear")}
              </Button>
            </Stack>
          }
        >
          <HistoryTable
            entries={history}
            sets={sets}
            busy={busy || applying}
            onApply={setApplyTarget}
            onRerun={handleRerun}
            onRemove={handleRemoveHistory}
          />
        </B4Section>
      )}

      <ApplyDialog
        open={applyTarget !== null}
        target={applyTarget}
        loading={applying}
        runSetId={applyTarget?.setId ?? null}
        sets={sets}
        onClose={() => setApplyTarget(null)}
        onCreate={(set, hosts) => void handleCreate(set, hosts)}
        onAddToExisting={(setId, domains, pins) =>
          void handleAddToExisting(setId, domains, pins)
        }
        onReplaceStrategy={(setId, set, domains, pins, opts) =>
          void handleReplaceStrategy(setId, set, domains, pins, opts)
        }
        onApplyHubGroup={(offer) => {
          setApplyTarget(null);
          setHubGroupOffer(offer);
        }}
      />

      <HubGroupApplyDialog
        offer={hubGroupOffer}
        loading={hubGroupApply.isPending}
        onConfirm={(offer) => void handleApplyHubGroup(offer)}
        onClose={() => setHubGroupOffer(null)}
      />

      <DiscoveryLogDialog
        open={logOpen}
        logs={logs}
        onClose={() => setLogOpen(false)}
        onClear={clearLogs}
      />
    </Stack>
  );
};
