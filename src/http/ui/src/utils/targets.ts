import type { TargetsConfig } from "@models/config";
import { normalizeAsn } from "@models/asn";
import { cidrCovers } from "./asn";

type IpTargets = Partial<
  Pick<TargetsConfig, "use_collected_ips" | "ip" | "geoip_categories" | "asns">
>;

const listed = (values?: string[]) => (values?.length ?? 0) > 0;

export const declaresIpTargets = (targets?: IpTargets): boolean =>
  !!targets?.use_collected_ips ||
  listed(targets?.ip) ||
  listed(targets?.geoip_categories) ||
  listed(targets?.asns);

export const setsHoldingAddress = <S extends { targets: IpTargets }>(
  sets: readonly S[],
  ip: string,
  asn?: string,
): S[] =>
  sets.filter(
    ({ targets }) =>
      (targets.ip ?? []).some((entry) => cidrCovers(entry, ip)) ||
      (!!asn && (targets.asns ?? []).some((entry) => normalizeAsn(entry) === asn)),
  );

export const mssClampIpScope = (
  targets?: IpTargets & Partial<Pick<TargetsConfig, "source_ips">>,
): boolean =>
  declaresIpTargets(targets) ||
  (targets?.source_ips ?? []).some((entry) => entry.trim() !== "");
