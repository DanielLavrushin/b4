import { apiDelete, apiFetch, apiPost, apiPut } from "./apiClient";
import { B4SetConfig } from "@b4.sets";
import { DSCPPath } from "@models/discovery";
import { DomainReassignment, SetDomainMatch } from "@models/sets";
import { SetGroupDocument } from "@models/setGroups";
import { SetPreview, UdpSample } from "@models/setPreview";

export type { SetDomainMatch } from "@models/sets";

export interface AddDomainsResult {
  success: boolean;
  moved?: DomainReassignment[];
}

export const setsApi = {
  getSets: () => apiFetch<B4SetConfig[]>("/api/sets"),
  createSet: (set: Omit<B4SetConfig, "id">, after?: string) =>
    apiPost<B4SetConfig>(
      after ? `/api/sets?after=${encodeURIComponent(after)}` : `/api/sets`,
      set,
    ),
  updateSet: (id: string, set: B4SetConfig) =>
    apiPut<B4SetConfig>(`/api/sets/${id}`, { ...set, id }),
  deleteSet: (id: string) => apiDelete(`/api/sets/${id}`),
  reorderSets: (set_ids: string[], groups?: Record<string, string>) =>
    apiPost<void>("/api/sets/reorder", { set_ids, groups }),
  addDomainToSet: (setId: string, domain: string) =>
    apiPost<B4SetConfig>(`/api/sets/${setId}/add-domain`, { domain }),
  addDomainsToSet: (
    setId: string,
    domains: string[],
    pins?: Record<string, string[]>,
    tested?: B4SetConfig,
    dscpPath?: DSCPPath,
  ) =>
    apiPost<AddDomainsResult>(`/api/sets/${setId}/add-domain`, {
      domains,
      pins,
      tested,
      dscp_path: dscpPath,
    }),
  deleteSets: (ids: string[], restore?: DomainReassignment[]) =>
    apiPost<void>("/api/sets/batch-delete", {
      ids,
      ...(restore?.length ? { restore } : {}),
    }),
  setEnabledForSets: (ids: string[], enabled: boolean) =>
    apiPost<void>("/api/sets/batch-set-enabled", { ids, enabled }),
  setGroupForSets: (ids: string[], group: string) =>
    apiPost<void>("/api/sets/batch-set-group", { ids, group }),
  importSetGroup: (doc: SetGroupDocument) =>
    apiPost<{ group?: string; sets: B4SetConfig[] }>("/api/sets/import", doc),
  preview: (
    set: B4SetConfig,
    addressKnown: boolean,
    host: string,
    udpSample: UdpSample | null,
    seed: number,
    signal?: AbortSignal,
  ) =>
    apiFetch<SetPreview>("/api/sets/preview", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        set,
        address_known: addressKnown,
        host,
        seed,
        ...(udpSample ? { udp_sample: udpSample } : {}),
      }),
      signal,
    }),
  checkDomain: (domain: string) =>
    apiFetch<SetDomainMatch[]>(
      `/api/sets/check-domain?domain=${encodeURIComponent(domain)}`,
    ),
};
