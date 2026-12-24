import {
  Box,
  Button,
  CircularProgress,
  Fab,
  Paper,
  Stack,
  Tooltip,
  Typography,
} from "@mui/material";
import { useCallback, useEffect, useMemo, useRef, useState, type ReactElement } from "react";
import { useLocation, useNavigate, useSearchParams, type BlockerFunction } from "react-router";
import { useSnackbar } from "@context/SnackbarProvider";

import {
  DiscoveryIcon,
  DomainIcon,
  EscalateIcon,
  ImportExportIcon,
  RoutingIcon,
  SaveIcon,
  TcpIcon,
} from "@b4.icons";
import ArrowBackIcon from "@mui/icons-material/ArrowBack";

import { B4Tab, B4TabPanel, B4Tabs, B4TextField } from "@b4.elements";

import { ONE_BYTE_PAYLOAD, colors } from "@design";
import { portFilterCovers, rebaseDraft, setByPath } from "@utils";
import { ChangedFieldsProvider } from "@context/ChangedFieldsContext";
import { useUnsavedChangesGuard } from "@hooks/useUnsavedChangesGuard";
import {
  UnsavedChangesDialog,
  type ChangeGroupDef,
} from "@common/UnsavedChangesDialog";
import {
  useChangeItems,
  useChangeTracker,
} from "@common/useChangeDialog";
import { B4Config, B4SetConfig, SystemConfig } from "@models/config";
import { dscpEnvironment } from "@utils";
import { presetOf, withTcpStrategy } from "@models/strategyPresets";
import { telegramSetId, telegramSetProblem } from "@models/telegramSet";
import { readChoice, writeChoice } from "@components/dashboard/panels/storage";
import { DiscoveryTab } from "./DiscoveryTab";
import {
  EDITOR_TAB_KEYS,
  PROTOCOL_GROUPS,
  PROTOCOL_VIEWS,
  TAB_INDEX,
  editorPlace,
  touches,
  type EditorPlace,
  type EditorTabKey,
  type ProtocolView,
} from "./editorTabs";
import { EscalationSettings } from "./Escalation";
import { ImportExportSettings } from "./ImportExport";
import { ProtocolBar, SETTINGS_VIEW_ID } from "./ProtocolBar";
import { StrategyPreset } from "./StrategyPreset";
import { SetStats } from "./Manager";
import { RoutingSettings, ROUTING_SUB_TABS } from "./Routing";
import { TargetSettings, TARGET_SUB_TABS } from "./Target";
import { TelegramSetNote } from "./targets/TelegramSetNote";
import { TcpTabContainer, TCP_SUB_TABS } from "./tcp/TcpTabContainer";
import { UdpSettings } from "./Udp";
import { PacketsTab, type PacketsInputs } from "./packets/PacketsTab";
import { FAKING_ACCORDIONS } from "./tcp/TcpFaking";
import { CallsSession } from "./udpL7";
import { useTranslation } from "react-i18next";

const VIEW_STORAGE_KEY = "b4_set_editor_view";

const ONE_BYTE_LABEL = new Map([[ONE_BYTE_PAYLOAD, "0x16"]]);

const EDITOR_TABS: Record<EditorTabKey, { labelKey: string; icon: ReactElement; prefixes: string[] }> = {
  targets: { labelKey: "sets.editor.tabs.targets", icon: <DomainIcon />, prefixes: ["targets"] },
  strategy: {
    labelKey: "sets.editor.tabs.strategy",
    icon: <TcpIcon />,
    prefixes: PROTOCOL_GROUPS.flatMap((g) => g.prefixes),
  },
  routing: { labelKey: "sets.editor.tabs.routing", icon: <RoutingIcon />, prefixes: ["routing", "dscp", "dns"] },
  escalation: { labelKey: "sets.editor.tabs.escalation", icon: <EscalateIcon />, prefixes: ["escalate"] },
  discovery: { labelKey: "sets.editor.tabs.discovery", icon: <DiscoveryIcon />, prefixes: ["discovery"] },
  importExport: { labelKey: "sets.editor.tabs.importExport", icon: <ImportExportIcon />, prefixes: [] },
};
const SET_EDITOR_DIFF_IGNORE = new Set(["id", "revision", "stats", "hub_state"]);
const SET_EDITOR_DIFF_OPTIONS = { ignoredRootKeys: SET_EDITOR_DIFF_IGNORE };
const SET_EDITOR_CHANGE_GROUPS: ChangeGroupDef[] = [
  { prefixes: ["name"], labelKey: "core.setName" },
  { prefixes: ["enabled"], labelKey: "core.enabled" },
  ...EDITOR_TAB_KEYS.flatMap((key): ChangeGroupDef[] =>
    key === "strategy" ? PROTOCOL_GROUPS : EDITOR_TABS[key].prefixes.length ? [EDITOR_TABS[key]] : [],
  ),
  { prefixes: ["hub"], labelKey: "core.nav.hub" },
];

export interface SetEditorPageProps {
  settings: SystemConfig;
  set: B4SetConfig;
  config: B4Config;
  stats?: SetStats;
  otherSetsTargets?: Map<string, string[]>;
  isNew: boolean;
  saving: boolean;
  onSave: (set: B4SetConfig) => Promise<B4SetConfig | undefined> | void;
  navigationBypassRef?: { current: boolean };
}
export const SetEditorPage = ({
  set: initialSet,
  config,
  isNew,
  settings,
  stats,
  otherSetsTargets,
  saving,
  onSave,
  navigationBypassRef,
}: SetEditorPageProps) => {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const location = useLocation();
  const [searchParams] = useSearchParams();
  const requestedTab = searchParams.get("tab");
  const requestedSub = searchParams.get("sub") ?? undefined;
  const [activeTab, setActiveTab] = useState<number>(TAB_INDEX[editorPlace(requestedTab)?.tab ?? "targets"]);
  const [protocolView, setProtocolView] = useState<ProtocolView>(
    () => editorPlace(requestedTab)?.view ?? readChoice(VIEW_STORAGE_KEY, PROTOCOL_VIEWS, "drawing"),
  );
  const [editedSet, setEditedSet] = useState<B4SetConfig | null>(initialSet);
  const [baseSet, setBaseSet] = useState(initialSet);
  const [saveInFlight, setSaveInFlight] = useState(false);
  const [ownStrategy, setOwnStrategy] = useState(() => (presetOf(initialSet) ? undefined : initialSet));
  if (!saveInFlight && baseSet !== initialSet) {
    setBaseSet(initialSet);
    setEditedSet((prev) =>
      prev ? rebaseDraft(prev, baseSet, initialSet, SET_EDITOR_DIFF_OPTIONS) : prev,
    );
  }
  const [callsSession, setCallsSession] = useState<CallsSession>({});
  const [packetsInputs, setPacketsInputs] = useState<PacketsInputs>(() => ({
    protocol: editorPlace(requestedTab)?.protocol,
  }));
  const [tabSub, setTabSub] = useState<string>();
  const contentRef = useRef<HTMLDivElement>(null);

  const goTo = useCallback(({ tab, protocol, view }: EditorPlace) => {
    setActiveTab(TAB_INDEX[tab]);
    if (protocol) setPacketsInputs((v) => ({ ...v, protocol }));
    if (view) setProtocolView(view);
  }, []);

  useEffect(() => {
    const place = editorPlace(requestedTab);
    setTabSub(undefined);
    if (place) goTo(place);
  }, [requestedTab, requestedSub, goTo]);

  const handleChange = (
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
  ) => {
    setEditedSet((prev) => (prev ? setByPath(prev, field, value) : prev));
  };

  const handlePreset = (from: B4SetConfig) => {
    if (!editedSet) return;
    if (!presetOf(editedSet)) setOwnStrategy(editedSet);
    setEditedSet(withTcpStrategy(editedSet, from));
  };

  const handleSave = () => {
    if (!editedSet) return;
    const snapshot = editedSet;
    setSaveInFlight(true);
    Promise.resolve(onSave(snapshot))
      .then((saved) => {
        setSaveInFlight(false);
        if (!saved) return;
        setBaseSet(saved);
        setEditedSet((prev) =>
          prev ? rebaseDraft(prev, snapshot, saved, SET_EDITOR_DIFF_OPTIONS) : prev,
        );
      })
      .catch(() => setSaveInFlight(false));
  };

  const handleApplyImport = (importedSet: B4SetConfig) => {
    setEditedSet(importedSet);
    setCallsSession({});
  };

  const handleBack = () => {
    navigate("/sets")?.catch(() => {});
  };
  const [showDiscardDialog, setShowDiscardDialog] = useState(false);
  const { showSuccess } = useSnackbar();
  const resetDraft = () => {
    setEditedSet(initialSet);
    setCallsSession({});
    setShowDiscardDialog(false);
    showSuccess(t("core.changesDiscarded"));
  };

  const draftForDiff = editedSet ?? initialSet;
  const dscp = useMemo(
    () => dscpEnvironment(config, initialSet.id),
    [config, initialSet.id],
  );
  const {
    changedLeaves,
    providerProps: changeProviderProps,
  } = useChangeTracker({
    draft: draftForDiff as unknown as Record<string, unknown>,
    baseline: initialSet as unknown as Record<string, unknown>,
    ignoredRootKeys: SET_EDITOR_DIFF_IGNORE,
    scope: `set:${(editedSet ?? initialSet).id}`,
  });
  const dirty = changedLeaves.length > 0;
  const changedTabs = useMemo(() => {
    const paths = changedLeaves.map((leaf) => leaf.path);
    return new Set(EDITOR_TAB_KEYS.filter((key) => touches(paths, EDITOR_TABS[key].prefixes)));
  }, [changedLeaves]);
  const hasUnsavedChanges = dirty;
  const shouldBlock = useCallback<BlockerFunction>(
    ({ nextLocation }) => {
      if (navigationBypassRef?.current) {
        navigationBypassRef.current = false;
        return false;
      }
      return hasUnsavedChanges && nextLocation.pathname !== location.pathname;
    },
    [hasUnsavedChanges, location.pathname, navigationBypassRef],
  );
  const blocker = useUnsavedChangesGuard(shouldBlock, hasUnsavedChanges);
  const editedId = editedSet?.id;
  const editedName = editedSet?.name;
  const setNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const item of config.sets ?? []) {
      const nested = item as unknown as { set?: B4SetConfig };
      const set = nested.set ?? item;
      if (set.id) map.set(set.id, set.name || set.id);
    }
    if (editedId) map.set(editedId, editedName || editedId);
    return map;
  }, [config.sets, editedId, editedName]);
  const escalatedFrom = (config.sets ?? [])
    .map((item) => (item as unknown as { set?: B4SetConfig }).set ?? item)
    .filter((set) => Boolean(editedId) && set.enabled && set.id !== editedId && set.escalate?.to === editedId);
  const escalationTarget = escalatedFrom.length > 0;
  const telegramId = telegramSetId(config);
  const telegramState = useMemo(() => {
    if (!editedSet || isNew || telegramId !== editedSet.id) return undefined;
    const sets = (config.sets ?? []).map((item) => {
      const nested = item as unknown as { set?: B4SetConfig };
      const set = nested.set ?? item;
      return set.id === editedSet.id ? editedSet : set;
    });
    return { problem: telegramSetProblem({ ...config, sets }) };
  }, [config, editedSet, isNew, telegramId]);
  const dialogsOpen = showDiscardDialog || blocker.state === "blocked";
  const tabSubDefs = useMemo(
    () => [
      ...TARGET_SUB_TABS.map((s) => ({ prefixes: s.prefixes, label: t(s.labelKey) })),
      ...TCP_SUB_TABS.map((s) => ({ prefixes: s.prefixes, label: t(s.labelKey) })),
      ...ROUTING_SUB_TABS.map((s) => ({ prefixes: s.prefixes, label: t(s.labelKey) })),
      ...FAKING_ACCORDIONS.map((s) => ({ prefixes: s.prefixes, label: t(s.labelKey) })),
    ],
    [t],
  );
  const { changeItems, changeGroups } = useChangeItems({
    changedLeaves,
    registry: changeProviderProps.registry,
    valueRegistry: changeProviderProps.valueRegistry,
    extraValueLabels: [
      ["escalate.to", setNameById],
      ["faking.custom_payload", ONE_BYTE_LABEL],
    ],
    groups: SET_EDITOR_CHANGE_GROUPS,
    subDefs: tabSubDefs,
    dialogsOpen,
  });

  if (!editedSet) return null;
  const protocol = packetsInputs.protocol ?? "tcp";
  let saveTooltip: string;
  if (saving) saveTooltip = t("core.saving");
  else if (isNew) saveTooltip = t("sets.editor.createSet");
  else saveTooltip = t("core.save");
  return (
    <ChangedFieldsProvider
      {...changeProviderProps}
    >
    <Box
      sx={{
        height: "100%",
        display: "flex",
        flexDirection: "column",
        overflow: "hidden",
      }}
    >
      {/* Header with tabs */}
      <Paper
        elevation={0}
        sx={{
          bgcolor: colors.background.paper,
          borderRadius: 2,
          border: `1px solid ${colors.border.default}`,
        }}
      >
        <Box sx={{ p: 2, pb: 0 }}>
          {/* Action bar */}
          <Stack
            direction="row"
            justifyContent="space-between"
            alignItems="center"
            flexWrap="wrap"
            useFlexGap
            spacing={1}
            sx={{ mb: 2 }}
          >
            <Stack
              direction="row"
              spacing={2}
              alignItems="center"
              flexWrap="wrap"
              useFlexGap
              sx={{ flex: 1, minWidth: 0 }}
            >
              <Button
                startIcon={<ArrowBackIcon />}
                onClick={handleBack}
                size="small"
              >
                {t("core.back")}
              </Button>
              <B4TextField
                value={editedSet.name}
                path="name"
                onChange={(e) => {
                  handleChange("name", e.target.value);
                }}
                placeholder={t("sets.editor.namePlaceholder")}
                required
                size="small"
                sx={{
                  flex: 1,
                  minWidth: { xs: 160, sm: 250 },
                  "& .MuiInputBase-input": {
                    fontSize: "1.1rem",
                    fontWeight: 600,
                  },
                }}
              />
              {isNew && (
                <Typography
                  variant="caption"
                  sx={{
                    color: colors.secondary,
                    fontWeight: 600,
                    textTransform: "uppercase",
                    whiteSpace: "nowrap",
                  }}
                >
                  {t("sets.editor.newSet")}
                </Typography>
              )}
            </Stack>

            <Stack
              direction="row"
              spacing={1}
              justifyContent="flex-end"
              flexWrap="wrap"
              useFlexGap
              sx={{ flex: { xs: "1 1 100%", sm: "0 1 auto" } }}
            >
              <Button
                size="small"
                variant="outlined"
                onClick={() => setShowDiscardDialog(true)}
                disabled={saving || !dirty}
              >
                {t("core.discard")}
              </Button>
              <Button
                size="small"
                variant="contained"
                startIcon={
                  saving ? <CircularProgress size={16} /> : <SaveIcon />
                }
                onClick={handleSave}
                disabled={!editedSet.name.trim() || saving || (!isNew && !dirty)}
                sx={{ minWidth: 140 }}
              >
                {saving && t("core.saving")}
                {!saving && isNew && t("sets.editor.createSet")}
                {!saving && !isNew && t("core.save")}
              </Button>
            </Stack>
          </Stack>

          {/* Tabs */}
          <B4Tabs
            value={activeTab}
            onChange={(_, v: number) => {
              setTabSub(undefined);
              setActiveTab(v);
            }}
          >
            {EDITOR_TAB_KEYS.map((key, index) => (
              <B4Tab
                key={key}
                icon={EDITOR_TABS[key].icon}
                label={t(EDITOR_TABS[key].labelKey)}
                inline
                hasChanges={changedTabs.has(key)}
                index={index}
                idPrefix="set-tab"
              />
            ))}
          </B4Tabs>
        </Box>
      </Paper>

      {/* Tab Content */}
      <Box ref={contentRef} sx={{ flex: 1, overflow: "auto", pb: 2, pr: 1, scrollbarGutter: "stable" }}>
        <B4TabPanel value={activeTab} index={TAB_INDEX.targets} idPrefix="set-tab" sx={{ pt: 3 }}>
          <Stack spacing={3}>
            {telegramState && (
              <TelegramSetNote set={editedSet} problem={telegramState.problem} />
            )}
            <TargetSettings
              initialSub={tabSub ?? requestedSub}
              geo={settings.geo}
              config={editedSet}
              stats={stats}
              otherSetsTargets={otherSetsTargets}
              ipv4={config.queue.ipv4}
              ipv6={config.queue.ipv6}
              queueMode={config.queue.mode}
              skipSetup={config.system.tables.skip_setup}
              queueMark={config.queue.mark}
              escalationTarget={escalationTarget}
              onChange={handleChange}
            />
          </Stack>
        </B4TabPanel>

        <B4TabPanel value={activeTab} index={TAB_INDEX.strategy} idPrefix="set-tab" sx={{ pt: 3 }}>
          <Stack spacing={2}>
            <ProtocolBar
              protocol={protocol}
              view={protocolView}
              onProtocol={(next) => setPacketsInputs((v) => ({ ...v, protocol: next }))}
              onView={(next) => {
                setProtocolView(next);
                writeChoice(VIEW_STORAGE_KEY, next);
              }}
            >
              {protocol === "tcp" && <StrategyPreset config={editedSet} own={ownStrategy} onPick={handlePreset} />}
            </ProtocolBar>
            {protocolView === "drawing" && (
              <PacketsTab
                config={editedSet}
                escalationDomains={escalatedFrom
                  .filter(
                    (set) =>
                      !(set.routing?.enabled && set.routing.mode === "block") &&
                      (portFilterCovers(set.tcp?.dport_filter, 443) || portFilterCovers(set.udp?.dport_filter, 443)),
                  )
                  .flatMap((set) => set.targets?.sni_domains ?? [])}
                usedWithoutTargets={escalationTarget || telegramState?.problem === null}
                queueMode={config.queue.mode}
                skipSetup={config.system.tables.skip_setup}
                queueMark={config.queue.mark}
                callsSession={callsSession}
                onCallsSessionChange={setCallsSession}
                inputs={packetsInputs}
                onInputsChange={setPacketsInputs}
                onChange={handleChange}
                onTab={(tab, sub) => {
                  const place = editorPlace(tab);
                  if (!place) return;
                  setTabSub((open) => sub ?? open);
                  goTo(place);
                  contentRef.current?.scrollTo({ top: 0 });
                  document
                    .getElementById(place.view ? SETTINGS_VIEW_ID : `set-tab-${TAB_INDEX[place.tab]}`)
                    ?.focus();
                }}
              />
            )}
            {protocolView === "settings" && protocol === "tcp" && (
              <TcpTabContainer
                initialSub={tabSub ?? requestedSub}
                onSubChange={setTabSub}
                config={editedSet}
                queueMode={config.queue.mode}
                skipSetup={config.system.tables.skip_setup}
                queueMark={config.queue.mark}
                onChange={handleChange}
              />
            )}
            {protocolView === "settings" && protocol === "udp" && (
              <UdpSettings
                config={editedSet}
                callsSession={callsSession}
                onCallsSessionChange={setCallsSession}
                onChange={handleChange}
              />
            )}
          </Stack>
        </B4TabPanel>

        <B4TabPanel value={activeTab} index={TAB_INDEX.routing} idPrefix="set-tab" sx={{ pt: 3 }}>
          <RoutingSettings
            initialSub={tabSub ?? requestedSub}
            set={editedSet}
            ipv6={config.queue.ipv6}
            availableIfaces={config.available_ifaces ?? []}
            ifaceDetails={config.iface_details}
            tunnelIfaces={config.tunnel_ifaces ?? []}
            encapsulatedIfaces={config.encapsulated_ifaces ?? []}
            dscp={dscp}
            escalationTarget={escalationTarget}
            onChange={handleChange}
          />
        </B4TabPanel>

        <B4TabPanel value={activeTab} index={TAB_INDEX.escalation} idPrefix="set-tab" sx={{ pt: 3 }}>
          <EscalationSettings
            config={editedSet}
            allSets={config.sets ?? []}
            onChange={handleChange}
          />
        </B4TabPanel>

        <B4TabPanel value={activeTab} index={TAB_INDEX.discovery} idPrefix="set-tab" sx={{ pt: 3 }}>
          <DiscoveryTab
            config={editedSet}
            isNew={isNew}
            dirty={dirty}
            savedWatchdog={!!initialSet.discovery?.watchdog}
            globalWatchdog={!!settings.checker?.watchdog?.enabled}
            dscpEnv={dscp}
            onChange={handleChange}
          />
        </B4TabPanel>

        <B4TabPanel value={activeTab} index={TAB_INDEX.importExport} idPrefix="set-tab" sx={{ pt: 3 }}>
          <ImportExportSettings
            config={editedSet}
            deviceFilter={dscp.deviceFilter}
            onImport={handleApplyImport}
          />
        </B4TabPanel>
      </Box>

      {(isNew || dirty) && (
        <Tooltip title={saveTooltip} placement="left">
          <span
            style={{ position: "fixed", bottom: 24, right: 24, zIndex: 1200 }}
          >
          <Fab
            size="medium"
            onClick={handleSave}
            disabled={!editedSet.name.trim() || saving || (!isNew && !dirty)}
            sx={{
              bgcolor: colors.secondary,
              color: colors.background.default,
              "&:hover": { bgcolor: colors.secondary },
              "&.Mui-disabled": {
                bgcolor: colors.border.strong,
                color: colors.background.default,
              },
            }}
          >
            {saving ? <CircularProgress size={20} /> : <SaveIcon />}
          </Fab>
        </span>
        </Tooltip>
      )}
    </Box>
      <UnsavedChangesDialog
        open={blocker.state === "blocked"}
        groups={changeGroups}
        total={changeItems.length}
        onStay={() => blocker.reset?.()}
        onLeave={() => blocker.proceed?.()}
      />
      <UnsavedChangesDialog
        open={showDiscardDialog}
        groups={changeGroups}
        total={changeItems.length}
        onStay={() => setShowDiscardDialog(false)}
        onLeave={resetDraft}
        title={t("core.discardChanges")}
        body={t("core.discardConfirm")}
        stayLabel={t("core.cancel")}
        leaveLabel={t("core.discard")}
      />
    </ChangedFieldsProvider>
  );
};
