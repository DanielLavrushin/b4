import type { TargetsConfig } from "@models/config";
import { normalizeAsn } from "@models/asn";
import { parseAddress, parseCidr, rangeCovers, type CidrRange } from "./asn";

type IpTargets = Partial<
  Pick<TargetsConfig, "use_collected_ips" | "ip" | "geoip_categories" | "asns">
>;

const listed = (values?: string[]) => (values?.length ?? 0) > 0;

export const declaresIpTargets = (targets?: IpTargets): boolean =>
  !!targets?.use_collected_ips ||
  listed(targets?.ip) ||
  listed(targets?.geoip_categories) ||
  listed(targets?.asns);

export const addressHolders = <S extends { enabled: boolean; targets: IpTargets }>(
  sets: readonly S[],
) => {
  const parsed = sets
    .filter((set) => set.enabled)
    .map((set) => ({
      set,
      ranges: (set.targets.ip ?? []).map(parseCidr).filter((range): range is CidrRange => range !== null),
      asns: new Set((set.targets.asns ?? []).map(normalizeAsn)),
    }));
  return (ip: string, asn?: string): S[] => {
    const addr = parseAddress(ip);
    return parsed
      .filter(({ ranges, asns }) => (!!addr && ranges.some((range) => rangeCovers(range, addr))) || (!!asn && asns.has(asn)))
      .map(({ set }) => set);
  };
};

export const mssClampIpScope = (
  targets?: IpTargets & Partial<Pick<TargetsConfig, "source_ips">>,
): boolean =>
  declaresIpTargets(targets) ||
  (targets?.source_ips ?? []).some((entry) => entry.trim() !== "");
