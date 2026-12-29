import type { ReactNode } from "react";
import { Trans, useTranslation } from "react-i18next";
import { Grid, InputAdornment, Link, Typography } from "@mui/material";
import {
  B4Alert,
  B4IntegrationCard,
  B4SecretField,
  B4Select,
  B4Switch,
  B4TextField,
} from "@b4.elements";
import { DnsIcon } from "@b4.icons";
import { colors } from "@design";
import { formatDate } from "@components/hub/text";
import { useDdnsStatus } from "@hooks/useDdnsStatus";
import { useSystemAddresses } from "@hooks/useSystemAddresses";
import { B4Config, WebServerConfig } from "@models/config";
import { DdnsStatus } from "@models/settings";
import { formatTimeAgo } from "@utils";

interface DdnsCardProps {
  config: B4Config;
  onChange: (field: string, value: boolean | string) => void;
}

const SERVICES = [{ value: "duckdns", label: "DuckDNS" }];

export const DdnsCard = ({ config, onChange }: DdnsCardProps) => {
  const { t } = useTranslation();
  const ddns = config.system.ddns;
  const enabled = Boolean(ddns?.enabled);

  return (
    <B4IntegrationCard
      icon={<DnsIcon />}
      title={t("settings.Ddns.title")}
      description={t("settings.Ddns.description")}
      info={t("settings.Ddns.info")}
      learnMore="settings/integrations#dynamic-dns"
      aiTopic="system.ddns.enabled"
      enabled={enabled}
      onToggle={(checked) => onChange("system.ddns.enabled", checked)}
      toggleLabel={t("settings.Ddns.enabled")}
      togglePath="system.ddns.enabled"
    >
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, md: 3 }}>
          <B4Select
            value={ddns?.provider || SERVICES[0].value}
            path="system.ddns.provider"
            options={SERVICES}
            onChange={(e) =>
              onChange("system.ddns.provider", String(e.target.value))
            }
          />
        </Grid>
        <Grid size={{ xs: 12, md: 4 }}>
          <B4TextField
            value={ddns?.domain ?? ""}
            path="system.ddns.domain"
            onChange={(e) => onChange("system.ddns.domain", e.target.value)}
            autoComplete="off"
            slotProps={{
              input: {
                endAdornment: (
                  <InputAdornment position="end">.duckdns.org</InputAdornment>
                ),
              },
            }}
          />
        </Grid>
        <Grid size={{ xs: 12, md: 5 }}>
          <B4SecretField
            value={ddns?.token ?? ""}
            path="system.ddns.token"
            onChange={(value) => onChange("system.ddns.token", value)}
            helperText={
              <Trans
                i18nKey="settings.Ddns.tokenHelp"
                components={{
                  a: (
                    <Link
                      href="https://www.duckdns.org/domains"
                      target="_blank"
                      rel="noopener noreferrer"
                    />
                  ),
                }}
              />
            }
          />
        </Grid>
        <Grid size={12}>
          <B4Switch
            checked={Boolean(ddns?.certificate)}
            path="system.ddns.certificate"
            onChange={(checked) => onChange("system.ddns.certificate", checked)}
            description={t("settings.Ddns.certificateDesc")}
            info={
              <Trans
                i18nKey="settings.Ddns.certificateInfo"
                components={{
                  a: (
                    <Link
                      href="https://letsencrypt.org/repository/"
                      target="_blank"
                      rel="noopener noreferrer"
                    />
                  ),
                }}
              />
            }
            aiTopic="system.ddns.certificate"
          />
        </Grid>
      </Grid>
      <DdnsStatusLines webServer={config.system.web_server} />
      <WanNotice webPort={config.system.web_server.port} />
    </B4IntegrationCard>
  );
};

const DdnsStatusLines = ({ webServer }: { webServer: WebServerConfig }) => {
  const { data } = useDdnsStatus(true);
  if (!data) return null;
  const tls = Boolean(webServer.tls_cert || data.certificate.expires_at);
  return (
    <>
      <AddressStatus status={data} port={webServer.port} tls={tls} />
      {(data.state === "ok" || data.certificate.expires_at) && (
        <CertificateStatus certificate={data.certificate} />
      )}
    </>
  );
};

const StatusText = ({ children }: { children: ReactNode }) => (
  <Typography
    variant="body2"
    role="status"
    sx={{ color: colors.text.secondary, overflowWrap: "anywhere" }}
  >
    {children}
  </Typography>
);

const AddressStatus = ({
  status,
  port,
  tls,
}: {
  status: DdnsStatus;
  port: number;
  tls: boolean;
}) => {
  const { t } = useTranslation();
  const address =
    port === (tls ? 443 : 80) ? status.host : `${status.host}:${port}`;
  switch (status.state) {
    case "rejected":
      return (
        <B4Alert severity="error">{t("settings.Ddns.rejected")}</B4Alert>
      );
    case "failed":
      return (
        <B4Alert severity="warning">
          {t("settings.Ddns.failed", { error: status.error })}
        </B4Alert>
      );
    case "pending":
      return <StatusText>{t("settings.Ddns.pending")}</StatusText>;
    case "ok":
      return (
        <StatusText>
          <Trans
            i18nKey="settings.Ddns.ok"
            values={{
              host: address,
              address: status.address || "-",
              ago: formatTimeAgo(t, status.updated_at ?? ""),
            }}
            components={{
              a: (
                <Link
                  href={`${tls ? "https" : "http"}://${address}`}
                  target="_blank"
                  rel="noopener noreferrer"
                />
              ),
            }}
          />
        </StatusText>
      );
    default:
      return null;
  }
};

const CertificateStatus = ({
  certificate,
}: {
  certificate: DdnsStatus["certificate"];
}) => {
  const { t } = useTranslation();
  const date = formatDate(certificate.expires_at ?? "");
  switch (certificate.state) {
    case "failed":
      return (
        <B4Alert severity="warning" sx={{ overflowWrap: "anywhere" }}>
          {certificate.expires_at
            ? t("settings.Ddns.certificateNotRenewed", {
                date,
                error: certificate.error,
              })
            : t("settings.Ddns.certificateFailed", {
                error: certificate.error,
              })}
        </B4Alert>
      );
    case "pending":
      return <StatusText>{t("settings.Ddns.certificatePending")}</StatusText>;
    case "ok":
      return (
        <StatusText>{t("settings.Ddns.certificateOk", { date })}</StatusText>
      );
    default:
      return null;
  }
};

const WanNotice = ({ webPort }: { webPort: number }) => {
  const { t } = useTranslation();
  const wan = useSystemAddresses(true, false).data?.wan_v4;

  if (wan?.scope === "cgnat") {
    return (
      <B4Alert severity="warning">
        {t("settings.Ddns.cgnat", { ip: wan.ip })}
      </B4Alert>
    );
  }
  if (wan?.scope === "private") {
    return (
      <B4Alert severity="info">
        {t("settings.MTProto.shareWanPrivate", { ip: wan.ip, port: webPort })}
      </B4Alert>
    );
  }
  return null;
};
