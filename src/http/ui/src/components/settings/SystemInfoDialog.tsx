import { useState, useEffect, Fragment } from "react";
import {
  Button,
  Box,
  Typography,
  CircularProgress,
  Stack,
  Chip,
} from "@mui/material";
import { useTranslation } from "react-i18next";
import i18n from "@/i18n";
import {
  InfoIcon,
  CheckIcon,
  ErrorIcon,
  WarningIcon,
  CopyIcon,
} from "@b4.icons";
import { colors, spacing } from "@design";
import { B4Dialog } from "@common/B4Dialog";
import { useSnackbar } from "@context/SnackbarProvider";
import { capabilityHints, copyText } from "@utils";
import { formatByteSize, formatInteger } from "@common/charts";
import {
  Diagnostics,
  DiagRouting,
  SystemInfoDialogProps,
} from "@models/sysinfo";

const known = (value: number | undefined): value is number =>
  typeof value === "number" && Number.isFinite(value);

export const SystemInfoDialog = ({ open, onClose }: SystemInfoDialogProps) => {
  const { t } = useTranslation();
  const { showSuccess } = useSnackbar();
  const [data, setData] = useState<Diagnostics | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const copyJson = async () => {
    if (!data) return;
    const ok = await copyText(JSON.stringify(data, null, 2));
    if (ok) showSuccess(t("settings.SystemInfo.copied"));
    else setError(t("settings.SystemInfo.copyFailed"));
  };

  useEffect(() => {
    if (!open) return;
    setData(null);
    setLoading(true);
    setError(null);
    fetch("/api/system/diagnostics")
      .then((r) => r.json())
      .then((json: { success: boolean; data: Diagnostics }) => {
        if (json.success) setData(json.data);
        else setError(i18n.t("settings.SystemInfo.loadFailed"));
      })
      .catch(() => setError(i18n.t("settings.SystemInfo.connectFailed")))
      .finally(() => setLoading(false));
  }, [open]);

  const moduleStatusLabels: Record<string, string> = {
    loaded: t("settings.SystemInfo.moduleLoaded"),
    "built-in": t("settings.SystemInfo.moduleBuiltIn"),
    "not loaded": t("settings.SystemInfo.moduleNotLoaded"),
    "not found as a module": t("settings.SystemInfo.moduleNotFound"),
  };

  const statusChip = (status: string) => {
    const isOk = status === "loaded" || status === "built-in";
    return (
      <Chip
        size="small"
        label={moduleStatusLabels[status] ?? status}
        icon={isOk ? <CheckIcon /> : <WarningIcon />}
        sx={{
          bgcolor: isOk ? `${colors.secondary}22` : `${colors.quaternary}22`,
          color: isOk ? colors.secondary : colors.quaternary,
          fontSize: "0.7rem",
          height: 22,
        }}
      />
    );
  };

  const flowOffloadText = (fw: Diagnostics["firewall"]) => {
    if (fw.flow_offload === "off")
      return t("settings.SystemInfo.flowOffloadOff");
    const mode = fw.flow_offload === "hardware" ? "Hw" : "Sw";
    const guard = fw.flow_offload_guard ?? 0;
    if (guard <= 0) return t(`settings.SystemInfo.flowOffload${mode}`);
    const verdict = fw.flow_offload_safe ? "Guarded" : "GuardedUnsafe";
    return t(`settings.SystemInfo.flowOffload${mode}${verdict}`, {
      packets: guard,
    });
  };

  const bridgeNetfilterText = (fw: Diagnostics["firewall"]) => {
    const bridges = fw.bridge_netfilter ?? [];
    if (bridges.length === 0)
      return t("settings.SystemInfo.bridgeNetfilterOff");
    const key = fw.bridge_netfilter_safe
      ? "bridgeNetfilterOn"
      : "bridgeNetfilterUnsafe";
    return t(`settings.SystemInfo.${key}`, { bridges: bridges.join(", ") });
  };

  const bridgeNetfilterHint = (fw: Diagnostics["firewall"]) => {
    const sysctls = fw.bridge_netfilter_sysctls ?? [];
    const attrs = fw.bridge_netfilter_attrs ?? [];
    return [
      t("settings.SystemInfo.bridgeNetfilterHint"),
      ...sysctls.map((key) =>
        t("settings.SystemInfo.bridgeNetfilterFixSysctl", { key }),
      ),
      ...attrs.map((attr) =>
        t("settings.SystemInfo.bridgeNetfilterFixAttr", { attr }),
      ),
    ].join(" ");
  };

  const bytesValue = (value: number | undefined) =>
    known(value) ? formatByteSize(value, i18n.language) : "-";

  const countValue = (value: number | undefined, positive = false) =>
    known(value) && (!positive || value > 0)
      ? formatInteger(value, i18n.language)
      : "-";

  const formatRestoreTime = (iso?: string) =>
    iso ? new Date(iso).toLocaleString(i18n.language) : "";

  const boolChip = (ok: boolean, yesLabel: string, noLabel: string) => (
    <Chip
      size="small"
      label={ok ? yesLabel : noLabel}
      icon={ok ? <CheckIcon /> : <ErrorIcon />}
      sx={{
        bgcolor: ok ? `${colors.secondary}22` : `${colors.quaternary}22`,
        color: ok ? colors.secondary : colors.quaternary,
        fontSize: "0.7rem",
        height: 22,
      }}
    />
  );

  const row = (label: string, value: React.ReactNode) => (
    <Stack
      direction="row"
      justifyContent="space-between"
      alignItems="center"
      sx={{
        py: 0.5,
        px: 1,
        "&:nth-of-type(odd)": { bgcolor: `${colors.background.dark}88` },
        borderRadius: 1,
      }}
    >
      <Typography
        variant="caption"
        sx={{ color: colors.text.secondary, minWidth: 140 }}
      >
        {label}
      </Typography>
      <Typography
        variant="caption"
        sx={{
          color: colors.text.primary,
          textAlign: "right",
          wordBreak: "break-all",
        }}
      >
        {value}
      </Typography>
    </Stack>
  );

  const monoRow = (label: string, value: string) => (
    <Stack
      direction="row"
      justifyContent="space-between"
      alignItems="center"
      sx={{
        py: 0.5,
        px: 1,
        "&:nth-of-type(odd)": { bgcolor: `${colors.background.dark}88` },
        borderRadius: 1,
      }}
    >
      <Typography
        variant="caption"
        sx={{ color: colors.text.secondary, minWidth: 100 }}
      >
        {label}
      </Typography>
      <Typography
        variant="caption"
        sx={{
          color: colors.text.primary,
          fontFamily: "monospace",
          fontSize: "0.7rem",
          textAlign: "right",
          wordBreak: "break-all",
        }}
      >
        {value}
      </Typography>
    </Stack>
  );

  const sectionTitle = (title: string) => (
    <Typography
      variant="subtitle2"
      sx={{
        color: colors.secondary,
        mt: 2,
        mb: 0.5,
        fontWeight: 600,
        textTransform: "uppercase",
        fontSize: "0.7rem",
        letterSpacing: 1,
      }}
    >
      {title}
    </Typography>
  );

  const listRow = (name: string, right: React.ReactNode, version?: string) => (
    <Stack
      direction="row"
      justifyContent="space-between"
      alignItems="center"
      spacing={spacing.sm}
      sx={{ py: 0.3, px: 1 }}
    >
      <Stack
        direction={{ xs: "column", sm: "row" }}
        spacing={{ xs: 0, sm: spacing.sm }}
        alignItems={{ xs: "flex-start", sm: "baseline" }}
        sx={{ minWidth: 0 }}
      >
        <Typography
          variant="caption"
          sx={{
            color: colors.text.primary,
            fontFamily: "monospace",
            flexShrink: 0,
          }}
        >
          {name}
        </Typography>
        {version && (
          <Typography
            variant="caption"
            noWrap
            title={version}
            sx={{
              color: colors.text.secondary,
              fontFamily: "monospace",
              fontSize: "0.65rem",
              minWidth: 0,
              maxWidth: "100%",
            }}
          >
            {version}
          </Typography>
        )}
      </Stack>
      {right}
    </Stack>
  );

  const errorText = (text: string) => (
    <Box component="span" sx={{ color: colors.quaternary }}>
      {text}
    </Box>
  );

  const routingRows = (r: DiagRouting) => {
    const failing = !!r.error || (r.set_errors?.length ?? 0) > 0;
    const counts = r.backend
      ? t("settings.SystemInfo.routingInstalledVia", {
          installed: r.installed,
          sets: r.sets,
          backend: r.backend,
        })
      : t("settings.SystemInfo.routingInstalled", {
          installed: r.installed,
          sets: r.sets,
        });
    const hint = failing
      ? [
          r.next_retry ? t("settings.SystemInfo.routingRetryHint") : "",
          r.missing_tool && r.backend
            ? t("settings.SystemInfo.routingMissingTool", {
                tool: r.missing_tool,
                backend: r.backend,
              })
            : "",
        ]
          .filter(Boolean)
          .join(" ")
      : "";
    return (
      <>
        {row(
          t("settings.SystemInfo.routing"),
          boolChip(!failing && r.installed >= r.sets, counts, counts),
        )}
        {r.error &&
          row(t("settings.SystemInfo.routingError"), errorText(r.error))}
        {r.set_errors?.map((e) => (
          <Fragment key={e.id}>
            {row(
              t("settings.SystemInfo.routingSetError", { set: e.set }),
              errorText(e.error),
            )}
          </Fragment>
        ))}
        {failing &&
          r.failing_since &&
          row(
            t("settings.SystemInfo.routingFailingSince"),
            formatRestoreTime(r.failing_since),
          )}
        {failing &&
          row(
            t("settings.SystemInfo.routingNextRetry"),
            r.next_retry
              ? formatRestoreTime(r.next_retry)
              : t("settings.SystemInfo.routingNoRetry"),
          )}
        {hint && (
          <Typography
            variant="caption"
            sx={{
              display: "block",
              px: 1,
              color: colors.text.secondary,
              fontSize: "0.7rem",
            }}
          >
            {hint}
          </Typography>
        )}
      </>
    );
  };

  return (
    <B4Dialog
      title={t("settings.SystemInfo.title")}
      subtitle={t("settings.SystemInfo.subtitle")}
      icon={<InfoIcon />}
      open={open}
      onClose={onClose}
      maxWidth="md"
      fullWidth
      actions={
        <>
          {data && (
            <Button
              size="small"
              startIcon={<CopyIcon />}
              onClick={() => void copyJson()}
            >
              {t("settings.SystemInfo.copyJson")}
            </Button>
          )}
          <Box sx={{ flex: 1 }} />
          <Button onClick={onClose} variant="contained">
            {t("core.close")}
          </Button>
        </>
      }
    >
      {loading && (
        <Stack alignItems="center" sx={{ py: 4 }}>
          <CircularProgress size={32} sx={{ color: colors.secondary }} />
        </Stack>
      )}

      {error && (
        <Typography sx={{ color: colors.quaternary, py: 2 }}>
          {error}
        </Typography>
      )}

      {data && !loading && (
        <Box sx={{ mt: 1 }}>
          {sectionTitle(t("settings.SystemInfo.system"))}
          {row(t("settings.SystemInfo.hostname"), data.system.hostname)}
          {data.system.distro &&
            row(t("settings.SystemInfo.distro"), data.system.distro)}
          {row(
            t("settings.SystemInfo.os"),
            `${data.system.os} / ${data.system.arch}`,
          )}
          {row(t("settings.SystemInfo.kernel"), data.system.kernel)}
          {row(
            t("settings.SystemInfo.cpu"),
            `${data.system.cpu_cores} ${t("settings.SystemInfo.cores")}`,
          )}
          {row(
            t("settings.SystemInfo.memory"),
            `${data.system.mem_avail_mb} / ${data.system.mem_total_mb} MB`,
          )}
          {data.system.is_docker &&
            row(t("settings.SystemInfo.container"), "Docker")}

          {sectionTitle("B4")}
          {row(
            t("settings.SystemInfo.version"),
            `${data.b4.version} (${data.b4.commit.substring(0, 7)})`,
          )}
          {row(t("settings.SystemInfo.buildDate"), data.b4.build_date)}
          {row(
            t("settings.SystemInfo.serviceManager"),
            data.b4.service_manager,
          )}
          {!!data.b4.pid && row("PID", data.b4.pid)}
          {data.b4.memory_mb &&
            row(t("settings.SystemInfo.memUsage"), `${data.b4.memory_mb} MB`)}
          {data.b4.uptime &&
            row(t("settings.SystemInfo.uptime"), data.b4.uptime)}

          {sectionTitle(t("settings.SystemInfo.process"))}
          {row(t("settings.SystemInfo.heapInuse"), bytesValue(data.b4.heap_inuse))}
          {row(t("settings.SystemInfo.heapSys"), bytesValue(data.b4.heap_sys))}
          {row(t("settings.SystemInfo.goroutines"), countValue(data.b4.goroutines, true))}
          {row(t("settings.SystemInfo.osThreads"), countValue(data.b4.os_threads, true))}
          {row(t("settings.SystemInfo.openFds"), countValue(data.b4.open_fds, true))}
          {row(t("settings.SystemInfo.gcCycles"), countValue(data.b4.num_gc))}

          {sectionTitle(t("settings.SystemInfo.paths"))}
          {monoRow(t("settings.SystemInfo.binary"), data.paths.binary)}
          {monoRow(t("settings.SystemInfo.config"), data.paths.config)}
          {data.paths.data_dir &&
            monoRow(t("settings.SystemInfo.dataDir"), data.paths.data_dir)}
          {data.paths.error_log &&
            monoRow(t("settings.SystemInfo.errorLog"), data.paths.error_log)}
          {data.paths.geosite && monoRow("geosite.dat", data.paths.geosite)}
          {data.paths.geoip && monoRow("geoip.dat", data.paths.geoip)}

          {sectionTitle(t("settings.SystemInfo.geodata"))}
          {row(
            "geosite.dat",
            data.geodata.geosite_configured
              ? `${data.geodata.geosite_size}`
              : t("settings.SystemInfo.notConfigured"),
          )}
          {row(
            "geoip.dat",
            data.geodata.geoip_configured
              ? `${data.geodata.geoip_size}`
              : t("settings.SystemInfo.notConfigured"),
          )}
          {row(
            t("settings.SystemInfo.totalDomains"),
            data.geodata.total_domains.toLocaleString(),
          )}
          {row(
            t("settings.SystemInfo.totalIPs"),
            data.geodata.total_ips.toLocaleString(),
          )}
          {data.geodata.asn &&
            row(
              t("settings.SystemInfo.asnCache"),
              t("settings.SystemInfo.asnCacheValue", {
                cached: data.geodata.asn.cached,
                used: data.geodata.asn.referenced?.length ?? 0,
              }),
            )}
          {(data.geodata.asn?.unresolved?.length ?? 0) > 0 &&
            row(
              t("settings.SystemInfo.asnUnresolved"),
              (data.geodata.asn?.unresolved ?? [])
                .map((id) => `AS${id}`)
                .join(", "),
            )}

          {sectionTitle(t("settings.SystemInfo.engine"))}
          {row(
            t("settings.SystemInfo.engineMode"),
            <Chip
              size="small"
              label={
                data.engine.mode === "tun"
                  ? t("settings.SystemInfo.engineTun")
                  : t("settings.SystemInfo.engineNfqueue")
              }
              sx={{
                bgcolor: `${colors.secondary}22`,
                color: colors.secondary,
                fontSize: "0.7rem",
                height: 22,
              }}
            />,
          )}
          {data.engine.start_error &&
            row(
              t("settings.SystemInfo.engineStartError"),
              <Box component="span" sx={{ color: colors.quaternary }}>
                {data.engine.start_error}
              </Box>,
            )}

          {data.engine.mode === "tun" && data.engine.tun && (
            <>
              {row(
                t("settings.SystemInfo.tunDevice"),
                <Stack
                  direction="row"
                  spacing={spacing.sm}
                  alignItems="center"
                  justifyContent="flex-end"
                >
                  <Typography
                    variant="caption"
                    sx={{
                      color: colors.text.primary,
                      fontFamily: "monospace",
                    }}
                  >
                    {data.engine.tun.device_name}
                  </Typography>
                  {boolChip(
                    data.engine.tun.device_up,
                    "UP",
                    data.engine.tun.running
                      ? "DOWN"
                      : t("settings.SystemInfo.tunStopped"),
                  )}
                </Stack>,
              )}
              {data.engine.tun.address &&
                row(
                  t("settings.SystemInfo.tunAddress"),
                  data.engine.tun.address,
                )}
              {data.engine.tun.mtu ? row("MTU", data.engine.tun.mtu) : null}
              {row(
                t("settings.SystemInfo.tunEgress"),
                data.engine.tun.out_interface || "auto",
              )}
              {data.engine.tun.out_gateway &&
                row(
                  t("settings.SystemInfo.tunGateway"),
                  data.engine.tun.out_gateway,
                )}
              {data.engine.tun.resolved_src &&
                row(
                  t("settings.SystemInfo.tunSource"),
                  data.engine.tun.resolved_src,
                )}
              {data.engine.tun.capture &&
                row(
                  t("settings.SystemInfo.tunCapture"),
                  data.engine.tun.capture,
                )}
              {data.engine.tun.local_only &&
                row(
                  t("settings.SystemInfo.tunScope"),
                  boolChip(false, "", t("settings.SystemInfo.tunScopeLocal")),
                )}
              {!!data.engine.tun.route_table &&
                row(
                  t("settings.SystemInfo.tunRouteTable"),
                  data.engine.tun.route_table,
                )}
              {data.engine.tun.running && (
                <>
                  {row(
                    t("settings.SystemInfo.tunForwarded"),
                    data.engine.tun.packets_forwarded.toLocaleString(),
                  )}
                  {row(
                    t("settings.SystemInfo.tunForwardErrors"),
                    boolChip(
                      data.engine.tun.forward_errors === 0,
                      "0",
                      String(data.engine.tun.forward_errors),
                    ),
                  )}
                  {data.engine.tun.ipv6_dropped > 0 &&
                    row(
                      t("settings.SystemInfo.tunIpv6Dropped"),
                      data.engine.tun.ipv6_dropped.toLocaleString(),
                    )}
                  {data.engine.tun.capture_rules !== undefined &&
                    row(
                      t("settings.SystemInfo.tunCaptureRules"),
                      boolChip(
                        data.engine.tun.capture_rules > 0 &&
                          data.engine.tun.capture_rules >=
                            (data.engine.tun.capture_rules_expected ?? 0),
                        t("settings.SystemInfo.tunCaptureRulesValue", {
                          present: data.engine.tun.capture_rules,
                          expected: data.engine.tun.capture_rules_expected ?? 0,
                        }),
                        t("settings.SystemInfo.tunCaptureRulesValue", {
                          present: data.engine.tun.capture_rules,
                          expected: data.engine.tun.capture_rules_expected ?? 0,
                        }),
                      ),
                    )}
                  {!!data.engine.tun.capture_restores &&
                    row(
                      t("settings.SystemInfo.tunCaptureRestores"),
                      t("settings.SystemInfo.restoresValue", {
                        count: data.engine.tun.capture_restores,
                        time: formatRestoreTime(
                          data.engine.tun.last_capture_restore,
                        ),
                      }),
                    )}
                  {data.engine.tun.capture === "ports" &&
                    !data.engine.tun.local_only &&
                    row(
                      t("settings.SystemInfo.tunSteerConflicts"),
                      data.engine.tun.steer_conflicts?.length
                        ? boolChip(
                            false,
                            "",
                            t("settings.SystemInfo.tunSteerConflictsValue", {
                              list: data.engine.tun.steer_conflicts.join("; "),
                            }),
                          )
                        : boolChip(
                            true,
                            t("settings.SystemInfo.tunSteerOk"),
                            "",
                          ),
                    )}
                </>
              )}
            </>
          )}

          {sectionTitle(t("settings.SystemInfo.firewall"))}
          {row(t("settings.SystemInfo.fwBackend"), data.firewall.backend)}
          {data.engine.mode !== "tun" &&
            row(
              "NFQUEUE",
              data.firewall.nfqueue_taken_by
                ? boolChip(
                    false,
                    "",
                    t("settings.SystemInfo.nfqueueTakenBy", {
                      module: data.firewall.nfqueue_taken_by,
                    }),
                  )
                : boolChip(data.firewall.nfqueue_works, "OK", "FAIL"),
            )}
          {data.firewall.routing && routingRows(data.firewall.routing)}
          {row(
            t("settings.SystemInfo.flowOffload"),
            boolChip(
              data.firewall.flow_offload_safe,
              flowOffloadText(data.firewall),
              flowOffloadText(data.firewall),
            ),
          )}
          {row(
            t("settings.SystemInfo.bridgeNetfilter"),
            boolChip(
              data.firewall.bridge_netfilter_safe,
              bridgeNetfilterText(data.firewall),
              bridgeNetfilterText(data.firewall),
            ),
          )}
          {!data.firewall.bridge_netfilter_safe && (
            <Typography
              variant="caption"
              sx={{
                display: "block",
                px: 1,
                color: colors.text.secondary,
                fontSize: "0.7rem",
              }}
            >
              {bridgeNetfilterHint(data.firewall)}
            </Typography>
          )}
          {!!data.firewall.rules_restores &&
            row(
              t("settings.SystemInfo.fwRulesRestores"),
              t("settings.SystemInfo.restoresValue", {
                count: data.firewall.rules_restores,
                time: formatRestoreTime(data.firewall.last_rules_restore),
              }),
            )}
          {data.firewall.rule_groups &&
            data.firewall.rule_groups.length > 0 && (
              <Box
                sx={{
                  mt: 0.5,
                  px: 1,
                  py: 0.5,
                  bgcolor: `${colors.background.dark}88`,
                  borderRadius: 1,
                  maxHeight: 240,
                  overflow: "auto",
                }}
              >
                {data.firewall.rule_groups.map((group) => (
                  <Box key={group.title} sx={{ mb: 0.5 }}>
                    <Typography
                      variant="caption"
                      sx={{
                        color: colors.secondary,
                        fontFamily: "monospace",
                        fontSize: "0.65rem",
                        fontWeight: 600,
                        display: "block",
                        lineHeight: 1.8,
                      }}
                    >
                      {group.title}
                    </Typography>
                    {group.rules.map((rule, i) => (
                      <Typography
                        key={`${group.title}-${i}`}
                        variant="caption"
                        sx={{
                          color: colors.text.secondary,
                          fontFamily: "monospace",
                          fontSize: "0.65rem",
                          display: "block",
                          lineHeight: 1.5,
                          whiteSpace: "pre",
                        }}
                      >
                        {rule}
                      </Typography>
                    ))}
                  </Box>
                ))}
              </Box>
            )}

          {sectionTitle(t("settings.SystemInfo.network"))}
          {data.network.interfaces?.map((iface) => (
            <Stack key={iface.name} sx={{ py: 0.3, px: 1 }}>
              <Stack
                direction="row"
                justifyContent="space-between"
                alignItems="center"
              >
                <Stack direction="row" spacing={spacing.sm} alignItems="center">
                  <Typography
                    variant="caption"
                    sx={{
                      color: colors.text.primary,
                      fontFamily: "monospace",
                      fontWeight: 600,
                    }}
                  >
                    {iface.name}
                  </Typography>
                  <Chip
                    size="small"
                    label={iface.up ? "UP" : "DOWN"}
                    sx={{
                      bgcolor: iface.up
                        ? `${colors.secondary}22`
                        : `${colors.quaternary}22`,
                      color: iface.up ? colors.secondary : colors.quaternary,
                      fontSize: "0.65rem",
                      height: 18,
                    }}
                  />
                </Stack>
                <Typography
                  variant="caption"
                  sx={{ color: colors.text.secondary, fontSize: "0.65rem" }}
                >
                  {iface.mac && `${iface.mac} · `}MTU {iface.mtu}
                </Typography>
              </Stack>
              {iface.addrs && iface.addrs.length > 0 && (
                <Typography
                  variant="caption"
                  sx={{
                    color: colors.text.secondary,
                    fontFamily: "monospace",
                    fontSize: "0.65rem",
                    pl: 1,
                  }}
                >
                  {iface.addrs.join(", ")}
                </Typography>
              )}
            </Stack>
          ))}

          {sectionTitle(t("settings.SystemInfo.kernelModules"))}
          {data.kernel.modules.map((m) =>
            listRow(m.name, statusChip(m.status)),
          )}

          {data.kernel.capabilities && data.kernel.capabilities.length > 0 && (
            <>
              {sectionTitle(t("settings.SystemInfo.kernelCapabilities"))}
              {data.kernel.capabilities.map((cap) => {
                const label =
                  cap.name === "packet_queue"
                    ? t("settings.SystemInfo.capPacketQueue")
                    : cap.name === "transparent_proxy"
                      ? t("settings.SystemInfo.capTransparentProxy")
                      : cap.name === "reply_side_bypass"
                        ? t("settings.SystemInfo.capReplySideBypass")
                        : cap.name === "dns_before_conntrack"
                          ? t("settings.SystemInfo.capDnsBeforeConntrack")
                          : cap.name === "dns_query_copy"
                            ? t("settings.SystemInfo.capDnsQueryCopy")
                            : cap.name === "quic_drop_persistence"
                              ? t("settings.SystemInfo.capQuicDropPersistence")
                              : cap.name;
                const hints = capabilityHints(cap, data.engine.mode);
                return (
                  <Stack key={cap.name} spacing={0.3} sx={{ py: 0.3, px: 1 }}>
                    <Stack
                      direction="row"
                      justifyContent="space-between"
                      alignItems="center"
                    >
                      <Typography
                        variant="caption"
                        sx={{
                          color: colors.text.primary,
                          fontFamily: "monospace",
                        }}
                      >
                        {label}
                      </Typography>
                      {boolChip(
                        cap.available,
                        t("settings.SystemInfo.capAvailable"),
                        t("settings.SystemInfo.capUnavailable"),
                      )}
                    </Stack>
                    {hints.notNeeded && (
                      <Typography
                        variant="caption"
                        sx={{
                          color: colors.text.secondary,
                          fontSize: "0.7rem",
                        }}
                      >
                        {t("settings.SystemInfo.capPacketQueueNotNeeded")}
                      </Typography>
                    )}
                    {hints.install && (
                      <Typography
                        variant="caption"
                        sx={{
                          color: colors.text.secondary,
                          fontSize: "0.7rem",
                        }}
                      >
                        {t("settings.SystemInfo.capInstallHint", {
                          packages: (cap.packages ?? []).join(" "),
                        })}
                      </Typography>
                    )}
                    {hints.keenetic && (
                      <Typography
                        variant="caption"
                        sx={{
                          color: colors.text.secondary,
                          fontSize: "0.7rem",
                        }}
                      >
                        {t("settings.SystemInfo.capHintKeeneticNetfilter")}
                      </Typography>
                    )}
                    {!cap.available &&
                      cap.reasons &&
                      cap.reasons.map((reason) => (
                        <Typography
                          key={reason}
                          variant="caption"
                          sx={{
                            color: colors.text.secondary,
                            fontSize: "0.7rem",
                            fontFamily: "monospace",
                            wordBreak: "break-word",
                          }}
                        >
                          {reason}
                        </Typography>
                      ))}
                  </Stack>
                );
              })}
            </>
          )}

          {sectionTitle(t("settings.SystemInfo.firewallTools"))}
          {data.tools.firewall.map((tool) =>
            listRow(
              tool.name,
              <Stack direction="row" spacing={spacing.sm} alignItems="center">
                {tool.found && tool.detail && (
                  <Typography
                    variant="caption"
                    sx={{ color: colors.text.secondary, fontSize: "0.65rem" }}
                  >
                    {tool.detail}
                  </Typography>
                )}
                {boolChip(tool.found, "found", "-")}
              </Stack>,
              tool.version,
            ),
          )}

          {sectionTitle(t("settings.SystemInfo.requiredTools"))}
          {data.tools.required.map((tool) =>
            listRow(
              tool.name,
              <Stack direction="row" spacing={spacing.sm} alignItems="center">
                {!tool.found && tool.detail && (
                  <Typography
                    variant="caption"
                    sx={{ color: colors.text.secondary, fontSize: "0.65rem" }}
                  >
                    {tool.detail}
                  </Typography>
                )}
                {boolChip(tool.found, "found", "missing")}
              </Stack>,
              tool.version,
            ),
          )}

          {sectionTitle(t("settings.SystemInfo.optionalTools"))}
          {data.tools.optional.map((tool) =>
            listRow(
              tool.name,
              <Stack direction="row" spacing={spacing.sm} alignItems="center">
                {!tool.found && tool.detail && (
                  <Typography
                    variant="caption"
                    sx={{ color: colors.text.secondary, fontSize: "0.65rem" }}
                  >
                    {tool.detail}
                  </Typography>
                )}
                {boolChip(tool.found, "found", "missing")}
              </Stack>,
              tool.version,
            ),
          )}

          {data.storage.length > 0 && (
            <>
              {sectionTitle(t("settings.SystemInfo.storage"))}
              {data.storage.map((m) =>
                listRow(
                  m.path,
                  <Stack
                    direction="row"
                    spacing={spacing.sm}
                    alignItems="center"
                  >
                    <Typography
                      variant="caption"
                      sx={{ color: colors.text.secondary }}
                    >
                      {m.available}
                    </Typography>
                    <Chip
                      size="small"
                      label={m.writable ? "rw" : "ro"}
                      sx={{
                        bgcolor: m.writable
                          ? `${colors.secondary}22`
                          : `${colors.quaternary}22`,
                        color: m.writable
                          ? colors.secondary
                          : colors.quaternary,
                        fontSize: "0.7rem",
                        height: 22,
                      }}
                    />
                  </Stack>,
                ),
              )}
            </>
          )}
        </Box>
      )}
    </B4Dialog>
  );
};
