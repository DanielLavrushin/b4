import { Box, CircularProgress, Stack, Typography } from "@mui/material";
import { colors } from "@design";
import { t } from "@/i18n";
import { asnText, placeText } from "@/net";
import { type } from "@/ui/styles";
import { NetLookup } from "./net";

const caption = { ...type.note, display: "block", wordBreak: "break-word" } as const;

function Pending() {
  return <CircularProgress size={10} aria-label={t("netLoading")} sx={{ color: colors.text.secondary, mt: 0.5 }} />;
}

function AddressLine({ ip, lookup }: Readonly<{ ip: string; lookup?: NetLookup }>) {
  const asn = lookup?.asn ? asnText(lookup.asn) : "";
  const place = lookup?.place ? placeText(lookup.place) : "";
  return (
    <Box>
      <Typography sx={type.mono}>{ip}</Typography>
      {!lookup?.asn && !lookup?.error && <Pending />}
      {lookup?.error && (
        <Typography title={lookup.error} sx={caption}>
          {t("asnFailed")}
        </Typography>
      )}
      {asn && (
        <Typography sx={caption}>
          {asn}
        </Typography>
      )}
      {place && (
        <Typography sx={caption}>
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
    <Stack id={id} spacing={1} sx={{ pl: 1.25, borderLeft: `2px solid ${colors.border.default}` }}>
      {hosts.map((host) => {
        const ips = addresses(host);
        return (
          <Stack key={host} spacing={0.5}>
            {named && (
              <Typography sx={{ ...type.hosts, wordBreak: "break-all" }}>{host}</Typography>
            )}
            {ips === undefined && <Pending />}
            {ips?.length === 0 && (
              <Typography sx={caption}>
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
