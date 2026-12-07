import { Box, CircularProgress, Stack, Typography } from "@mui/material";
import { colors, fonts } from "@design";
import { t } from "@/i18n";
import { asnText, placeText } from "@/net";
import { NetLookup } from "./net";

const caption = { display: "block", fontSize: "0.7rem", wordBreak: "break-word" } as const;

function Pending() {
  return <CircularProgress size={10} aria-label={t("netLoading")} sx={{ color: colors.text.secondary, mt: 0.5 }} />;
}

function AddressLine({ ip, lookup }: Readonly<{ ip: string; lookup?: NetLookup }>) {
  const asn = lookup?.asn ? asnText(lookup.asn) : "";
  const place = lookup?.place ? placeText(lookup.place) : "";
  return (
    <Box>
      <Typography sx={{ fontFamily: fonts.mono, fontSize: "0.75rem", wordBreak: "break-all" }}>{ip}</Typography>
      {!lookup?.asn && !lookup?.error && <Pending />}
      {lookup?.error && (
        <Typography variant="caption" color="text.secondary" title={lookup.error} sx={caption}>
          {t("asnFailed")}
        </Typography>
      )}
      {asn && (
        <Typography variant="caption" color="text.secondary" sx={caption}>
          {asn}
        </Typography>
      )}
      {place && (
        <Typography variant="caption" color="text.secondary" sx={caption}>
          {place}
        </Typography>
      )}
    </Box>
  );
}

interface NetListProps {
  id: string;
  site: string;
  hosts: string[];
  addresses: (host: string) => string[] | undefined;
  lookups: Record<string, NetLookup>;
}

export function NetList({ id, site, hosts, addresses, lookups }: Readonly<NetListProps>) {
  const named = hosts.length > 1 || hosts[0] !== site;
  return (
    <Stack id={id} spacing={1} sx={{ mt: 1, pl: 1.25, borderLeft: `2px solid ${colors.border.light}` }}>
      {hosts.map((host) => {
        const ips = addresses(host);
        return (
          <Stack key={host} spacing={0.5}>
            {named && (
              <Typography
                variant="caption"
                color="text.secondary"
                sx={{ fontFamily: fonts.mono, fontSize: "0.7rem", wordBreak: "break-all" }}
              >
                {host}
              </Typography>
            )}
            {ips === undefined && <Pending />}
            {ips?.length === 0 && (
              <Typography variant="caption" color="text.secondary" sx={caption}>
                {t("netUnknown")}
              </Typography>
            )}
            {ips?.map((ip) => <AddressLine key={ip} ip={ip} lookup={lookups[ip]} />)}
          </Stack>
        );
      })}
    </Stack>
  );
}
