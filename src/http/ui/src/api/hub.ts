import { apiGet, apiPost } from "./apiClient";
import { B4SetConfig } from "@models/config";
import {
  HubApplyResponse,
  HubEnvelope,
  HubEnvelopeResponse,
  HubGroupApplyResponse,
  HubGroupShareResponse,
  HubGroupsResponse,
  HubImportResponse,
  HubReportResponse,
  HubSet,
  HubSetsResponse,
  HubShareResponse,
  HubStatus,
  HubTestResponse,
  HubVoteKind,
  HubVoteResponse,
} from "@models/hub";

const setsUrl = (domain: string, limit?: number): string => {
  const params = new URLSearchParams();
  if (domain) {
    params.set("domain", domain);
    params.set("wide", "true");
  }
  if (limit) params.set("limit", String(limit));
  const query = params.toString();
  return `/api/hub/sets${query ? `?${query}` : ""}`;
};

export const hubApi = {
  buildEnvelope: (set: B4SetConfig) =>
    apiPost<HubEnvelopeResponse>("/api/hub/envelope", set),
  importEnvelope: (envelope: HubEnvelope) =>
    apiPost<HubImportResponse>("/api/hub/import", envelope),
  status: () => apiGet<HubStatus>("/api/hub/status"),
  sync: () => apiPost<HubStatus>("/api/hub/sync", {}),
  sets: (domain: string, limit?: number) =>
    apiGet<HubSetsResponse>(setsUrl(domain, limit)),
  set: (id: string) => apiGet<HubSet>(`/api/hub/sets/${encodeURIComponent(id)}`),
  apply: (id: string, replace?: string, discard?: string) =>
    apiPost<HubApplyResponse>(
      `/api/hub/sets/${encodeURIComponent(id)}/apply`,
      {
        ...(replace ? { replace } : {}),
        ...(replace && discard ? { discard } : {}),
      },
    ),
  vote: (id: string, kind: HubVoteKind, domain?: string) =>
    apiPost<HubVoteResponse>(`/api/hub/sets/${encodeURIComponent(id)}/vote`, {
      kind,
      ...(domain ? { domain } : {}),
    }),
  report: (id: string, reason: string) =>
    apiPost<HubReportResponse>(
      `/api/hub/sets/${encodeURIComponent(id)}/report`,
      { reason },
    ),
  test: (id: string, domain?: string) =>
    apiPost<HubTestResponse>(`/api/hub/sets/${encodeURIComponent(id)}/test`, {
      ...(domain ? { domain } : {}),
    }),
  groups: (setId?: string) =>
    apiGet<HubGroupsResponse>(
      `/api/hub/groups${setId ? `?set=${encodeURIComponent(setId)}` : ""}`,
    ),
  voteGroup: (id: string, kind: HubVoteKind, domain?: string) =>
    apiPost<HubVoteResponse>(`/api/hub/groups/${encodeURIComponent(id)}/vote`, {
      kind,
      ...(domain ? { domain } : {}),
    }),
  applyGroup: (id: string, replace?: boolean) =>
    apiPost<HubGroupApplyResponse>(
      `/api/hub/groups/${encodeURIComponent(id)}/apply`,
      replace ? { replace: true } : {},
    ),
  shareGroup: (group: string, description?: string) =>
    apiPost<HubGroupShareResponse>("/api/hub/groups/share", {
      group,
      ...(description ? { description } : {}),
    }),
  share: (setId: string, description?: string) =>
    apiPost<HubShareResponse>("/api/hub/share", {
      set_id: setId,
      ...(description ? { description } : {}),
    }),
  recoveryCode: () =>
    apiPost<{ code: string }>("/api/hub/identity/recovery", {}),
  restoreIdentity: (code: string) =>
    apiPost<{ key_id: string }>("/api/hub/identity/restore", { code }),
};
