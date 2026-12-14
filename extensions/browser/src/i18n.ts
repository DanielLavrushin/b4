import { B4Error } from "./api";

export const t = (key: string, subs?: string | string[]): string => chrome.i18n.getMessage(key, subs) || key;

export function describeError(e: unknown): string {
  if (!(e instanceof B4Error)) return String(e);
  if (e.message === "no-address") return t("errNoAddress");
  if (e.message === "unreachable") return t("errUnreachable");
  if (e.status === 401) return t("errLogin");
  if (e.status === 403) return t("errWriteRefused");
  if (e.status === 429) return t("errRateLimited");
  if (e.code === "hub_grouped") return t("errHubGrouped");
  if (e.code === "similar_set_changed") return t("errSetChanged");
  if (e.code === "hub_unreachable" || e.code === "payload_missing") return t("errHubUnreachable");
  return t("errB4", [String(e.status), e.message]);
}
