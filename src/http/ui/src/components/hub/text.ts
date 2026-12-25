import type { TFunction } from "i18next";
import {
  HubApplied,
  HubDisplayed,
  HubSet,
  HubTargets,
  HubVoteKind,
  HubWarning,
  formatWarningParam,
} from "@models/hub";
import { formatAsn } from "@models/asn";
import type { CoveredSet } from "@models/sets";
import { udpL7Label } from "@components/sets/udpL7";
import { COVERING } from "../../utils/pageHosts";

const PREVIEW_DOMAINS = 3;
const AUTHOR_PREVIEW = 12;
const HOST_NAME = /^[\p{L}\p{N}_-]+(?:\.[\p{L}\p{N}_-]+)+$/u;

export function searchText(raw: string): string {
  return raw
    .trim()
    .toLowerCase()
    .replace(/^https?:\/\//, "")
    .replace(/^([^\s/:]+\.[^\s/:]+)[/:].*$/, "$1")
    .replace(/^[*%.]+|[*%.]+$/g, "");
}

export function reportsText(t: TFunction, display: HubDisplayed): string {
  const count = Math.round(display.n);
  switch (display.bucket) {
    case "asn":
      return t("hub.card.reports.asn", { count });
    case "country":
      return t("hub.card.reports.country", { count });
    case "global":
      return t("hub.card.reports.global", { count });
    default:
      return t("hub.card.reports.none");
  }
}

export function scorePercent(display: HubDisplayed): number | null {
  if (display.bucket === "none") return null;
  return Math.round(Math.max(0, Math.min(1, display.score)) * 100);
}

function categoryParts(
  t: TFunction,
  targets: Pick<HubTargets, "geosite" | "geoip" | "asns">,
): string[] {
  const parts: string[] = [];
  if ((targets.geosite ?? []).length > 0) {
    parts.push(t("hub.card.geosite", { list: targets.geosite.join(", ") }));
  }
  if ((targets.geoip ?? []).length > 0) {
    parts.push(t("hub.card.geoip", { list: targets.geoip.join(", ") }));
  }
  if ((targets.asns ?? []).length > 0) {
    parts.push(
      t("hub.card.asns", { list: targets.asns.map(formatAsn).join(", ") }),
    );
  }
  return parts;
}

export function lostTargets(t: TFunction, covered: CoveredSet): string {
  return [(covered.domains ?? []).join(", "), ...categoryParts(t, covered)]
    .filter(Boolean)
    .join(" · ");
}

export function targetsSummary(t: TFunction, targets: HubTargets): string {
  const parts: string[] = [];
  const domains = targets.domains ?? [];
  if (domains.length > 0) {
    const preview = domains.slice(0, PREVIEW_DOMAINS).join(", ");
    const rest = domains.length - PREVIEW_DOMAINS;
    parts.push(rest > 0 ? `${preview} +${rest}` : preview);
  }
  parts.push(...categoryParts(t, targets));
  if (domains.length > PREVIEW_DOMAINS) {
    parts.push(t("hub.card.domainCount", { count: domains.length }));
  }
  if (targets.ip_count > 0) {
    parts.push(t("hub.card.ipCount", { count: targets.ip_count }));
  }
  if ((targets.udp_l7 ?? []).length > 0) {
    parts.push(
      t("hub.card.udpL7", {
        list: targets.udp_l7.map((value) => udpL7Label(t, value)).join(", "),
      }),
    );
  }
  return parts.length > 0 ? parts.join(" · ") : t("hub.card.noTargets");
}

export function shortAuthor(author: string): string {
  return author.length > AUTHOR_PREVIEW
    ? `${author.slice(0, AUTHOR_PREVIEW)}…`
    : author;
}

export function flagLabel(t: TFunction, flag: string): string {
  return t(`hub.flags.${flag}`, { defaultValue: flag });
}

export function warningText(
  t: TFunction,
  prefix: string,
  warning: HubWarning,
): string {
  return t(`${prefix}.${warning.code}`, {
    defaultValue: warning.code,
    ...Object.fromEntries(
      Object.entries(warning.params ?? {}).map(([k, v]) => [
        k,
        formatWarningParam(v),
      ]),
    ),
  });
}

function coversOnlySubdomain(set: HubSet): boolean {
  return set.match?.relation === "covers";
}

export function matchText(t: TFunction, set: HubSet): string {
  if (!set.match || set.match.via === "title") return "";
  if (coversOnlySubdomain(set))
    return t("hub.card.match.subdomain", { entry: set.match.entry });
  return set.match.via === "category"
    ? t("hub.card.match.category", { entry: set.match.entry })
    : t("hub.card.match.domain", { entry: set.match.entry });
}

export function coveredDomain(set: HubSet, searched: string): string | undefined {
  return COVERING.has(set.match?.relation ?? "") && HOST_NAME.test(searched)
    ? searched
    : undefined;
}

export function defaultTestDomain(set: HubSet, searched: string): string {
  const covered = coveredDomain(set, searched);
  if (covered) return covered;
  const own = coversOnlySubdomain(set)
    ? set.match?.entry
    : set.targets.domains?.[0];
  return (own ?? "").replace(/^\*\./, "");
}

export function formatDate(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString();
}

export type HubAppliedAction = "apply" | "applied" | "update" | "reapply";

export function appliedAction(set: HubSet): HubAppliedAction {
  const applied = set.applied;
  if (!applied) return "apply";
  if (applied.version < set.version) return "update";
  if (applied.hub_state === "modified") return "reapply";
  return "applied";
}

export function voteTooltip(
  t: TFunction,
  applied: Pick<HubApplied, "vote" | "voted_at"> | null | undefined,
  kind: HubVoteKind,
): string {
  if (applied?.vote === kind && applied.voted_at) {
    return t(kind === "works" ? "hub.card.votedWorks" : "hub.card.votedBroken", {
      date: formatDate(applied.voted_at),
    });
  }
  return t(kind === "works" ? "hub.card.works" : "hub.card.broken");
}
