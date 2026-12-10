import { apiDelete, apiPost, apiGet } from "./apiClient";
import { B4SetConfig } from "@models/config";
import {
  DSCPPath,
  DiscoveryCurrent,
  DiscoveryResponse,
  DiscoverySuite,
  HistoryEntry,
  ProbeSuggestions,
  SetRunRecord,
  SimilarSet,
} from "@models/discovery";
import { DomainReassignment } from "@models/sets";

export interface AddPresetResult {
  success: boolean;
  message: string;
  moved?: DomainReassignment[];
  id?: string;
  name?: string;
}

export interface ReplaceStrategyResult {
  success: boolean;
  moved?: DomainReassignment[];
  id?: string;
  name?: string;
}

export interface DiscoveryStartOptions {
  skipDNS: boolean;
  skipCache: boolean;
  skipCommunity?: boolean;
  skipSets?: boolean;
  payloadFiles: string[];
  validationTries: number;
  tlsVersion: string;
  ipVersion: string;
  setId?: string;
  stopWhenCovered?: boolean;
  dnsServer?: string;
  pins?: Record<string, string[]>;
  note?: string;
}

export interface ReplaceStrategyOptions {
  strategyOnly?: boolean;
  keepTargets?: boolean;
  probeUrls?: string[];
  dscpPath?: DSCPPath;
  hosts?: string[];
}

const hostsField = (hosts?: string[]) =>
  hosts && hosts.length > 0 ? hosts : undefined;

export const discoveryApi = {
  start: (check_urls: string[], options: DiscoveryStartOptions) =>
    apiPost<DiscoveryResponse>("/api/discovery/start", {
      check_urls,
      skip_dns: options.skipDNS,
      skip_cache: options.skipCache,
      skip_community: options.skipCommunity ?? false,
      skip_sets: options.skipSets || undefined,
      payload_files: options.payloadFiles,
      validation_tries: options.validationTries,
      tls_version: options.tlsVersion,
      ip_version: options.ipVersion,
      set_id: options.setId || undefined,
      stop_when_covered: options.stopWhenCovered ?? false,
      dns_server: options.dnsServer || undefined,
      pins:
        options.pins && Object.keys(options.pins).length > 0
          ? options.pins
          : undefined,
      note: options.note?.trim() || undefined,
    }),
  status: (id: string) => apiGet<DiscoverySuite>(`/api/discovery/status/${id}`),
  cancel: (id: string) => apiDelete(`/api/discovery/cancel/${id}`),
  finish: (id: string) => apiPost(`/api/discovery/finish/${id}`, {}),
  addPresetAsSet: (
    preset: B4SetConfig,
    dscpPath?: DSCPPath,
    hosts?: string[],
  ) =>
    apiPost<AddPresetResult>("/api/discovery/add", {
      set: preset,
      dscp_path: dscpPath,
      hosts: hostsField(hosts),
    }),
  replaceStrategy: (
    setId: string,
    set: B4SetConfig,
    domains: string[],
    pins?: Record<string, string[]>,
    opts?: ReplaceStrategyOptions,
  ) =>
    apiPost<ReplaceStrategyResult>("/api/discovery/replace", {
      set_id: setId,
      set,
      domains,
      pins,
      strategy_only: opts?.strategyOnly ?? false,
      keep_targets: opts?.keepTargets ?? false,
      probe_urls:
        opts?.probeUrls && opts.probeUrls.length > 0
          ? opts.probeUrls
          : undefined,
      dscp_path: opts?.dscpPath,
      hosts: hostsField(opts?.hosts),
    }),
  suggest: (setId: string) =>
    apiGet<ProbeSuggestions>(
      `/api/discovery/suggest?set_id=${encodeURIComponent(setId)}`,
    ),
  setRuns: (setId?: string) =>
    apiGet<SetRunRecord[]>(
      setId
        ? `/api/discovery/set-runs?set_id=${encodeURIComponent(setId)}`
        : "/api/discovery/set-runs",
    ),
  similar: (set: B4SetConfig, dscpPath?: DSCPPath) =>
    apiPost<SimilarSet[]>("/api/discovery/similar", {
      set,
      dscp_path: dscpPath,
    }),
  clearCache: () => apiPost("/api/discovery/cache/clear", {}),
  current: () => apiGet<DiscoveryCurrent>("/api/discovery/current"),
  history: () => apiGet<HistoryEntry[]>("/api/discovery/history"),
  log: () => apiGet<string>("/api/discovery/log", "text"),
  clearHistory: () => apiPost("/api/discovery/history/clear", {}),
  markApplied: (domains: string[], preset: string, setId?: string) =>
    apiPost("/api/discovery/history/applied", {
      domains,
      preset,
      set_id: setId,
    }),
  deleteHistoryDomain: (domain: string) =>
    apiDelete(`/api/discovery/history/${encodeURIComponent(domain)}`),
};
