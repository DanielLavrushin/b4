import { B4SetConfig } from "@models/config";

export type StrategyFamily =
  | "none"
  | "tcp_frag"
  | "tls_record"
  | "oob"
  | "ip_frag"
  | "fake_sni"
  | "sack"
  | "syn_fake"
  | "desync"
  | "delay"
  | "disorder"
  | "overlap"
  | "extsplit"
  | "firstbyte"
  | "combo"
  | "hybrid"
  | "window"
  | "mutation"
  | "incoming"
  | "tcpmd5"
  | "alt_address"
  | "dns_redirect"
  | "ech_strip"
  | "current"
  | "set";

export type DiscoveryPhase =
  | "baseline"
  | "cached"
  | "strategy_detection"
  | "optimization"
  | "dns_detection"
  | "combination"
  | "confirmation"
  | "page_hosts";

export type IPFamily = "ipv4" | "ipv6";

export type HostContext =
  | "redirect"
  | "base"
  | "stylesheet"
  | "script"
  | "image"
  | "media"
  | "frame"
  | "css"
  | "preload"
  | "icon"
  | "preconnect"
  | "inline";

export type HostVerdict =
  | "needed"
  | "not_fixed"
  | "unreachable"
  | "loads_without"
  | "unresolved"
  | "covered"
  | "untested";

export type PageHostsSkip = "stopped" | "budget" | "page" | "not_html";

export interface PageHost {
  host: string;
  source?: string;
  context?: HostContext;
  blocking?: boolean;
  tracker?: boolean;
  verdict: HostVerdict;
  service?: string;
  url?: string;
  bytes_read?: number;
  small?: boolean;
  error?: string;
}

export interface PageHosts {
  preset: string;
  hosts?: PageHost[];
  skipped?: PageHostsSkip;
  truncated?: boolean;
}

export type DiscoveryOutcome =
  | "found"
  | "works_without_bypass"
  | "address_blocked"
  | "gateway_intercepted"
  | "unresolved"
  | "bad_link"
  | "not_found";

export type DiscoverySource = "web" | "watchdog" | "mcp";

export type DiscoveryStatus =
  | "pending"
  | "running"
  | "complete"
  | "failed"
  | "canceled";

export interface DomainPresetResult {
  preset_name: string;
  family?: StrategyFamily;
  phase?: DiscoveryPhase;
  priority?: number;
  status: "complete" | "failed";
  duration: number;
  speed: number;
  bytes_read: number;
  error?: string;
  status_code: number;
  confirmed?: number;
  confirm_tries?: number;
  set?: B4SetConfig;
}

export interface BackendStrategyGroup {
  winner_preset: string;
  family: StrategyFamily;
  domains: string[];
  set?: B4SetConfig;
  median_speed?: number;
  alternates?: string[];
}

export interface AltScanSummary {
  resolver: string;
  regions: number;
  answered: number;
  addresses: number;
  reachable: number;
}

export interface DNSDiscoveryResult {
  is_poisoned: boolean;
  transport_blocked?: boolean;
  expected_ips?: string[];
  best_server?: string;
  best_doh_url?: string;
  needs_fragment: boolean;
  alternative_ips?: string[];
  gateway_ips?: string[];
  alt_scan?: AltScanSummary;
  nxdomain?: boolean;
  no_address_family?: IPFamily;
  reference?: string;
  reference_error?: string;
  pinned?: boolean;
  forgeable_answer?: boolean;
  unverified?: boolean;
  system_serves_with_strategy?: boolean;
}

export interface DiscoveryResult {
  domain: string;
  url?: string;
  best_preset: string;
  best_speed: number;
  best_success: boolean;
  results: Record<string, DomainPresetResult>;
  baseline_speed?: number;
  baseline_works?: boolean;
  confirmed?: number;
  confirm_tries?: number;
  final_host?: string;
  dns_result?: DNSDiscoveryResult;
  page_hosts?: PageHosts;
  unresolved?: boolean;
  missing_family?: IPFamily;
  link_status?: number;
  outcome?: DiscoveryOutcome;
  unconfirmed?: boolean;
  ech_cover_name?: string;
  ech_only_block?: boolean;
  alternates?: string[];
  addresses?: ProbeAddress[];
}

export interface ProbeAddress {
  ip: string;
  loaded?: boolean;
}

export const MAX_DISCOVERY_NOTE = 200;

export interface DSCPPath {
  ipv4?: number;
  ipv6?: number;
  interfaces?: string[];
}

export interface DiscoverySuite {
  id: string;
  status: DiscoveryStatus;
  start_time: string;
  end_time: string;
  total_checks: number;
  completed_checks: number;
  skipped_checks?: number;
  current_phase?: DiscoveryPhase;
  current_domain?: string;
  domains?: { domain: string; check_url: string }[];
  domain_discovery_results?: Record<string, DiscoveryResult>;
  strategy_groups?: BackendStrategyGroup[];
  source?: DiscoverySource;
  note?: string;
  stopped_early?: boolean;
  stopped_phase?: DiscoveryPhase;
  runtime_active?: boolean;
  set_id?: string;
  dscp?: number;
  dscp_path?: DSCPPath;
  set_verdict?: SetVerdict;
  stopped_covered?: boolean;
  rules_changed?: boolean;
  hosts_total?: number;
  hosts_done?: number;
  hosts_skipped?: boolean;
}

export type SetVerdictStatus =
  | "covered"
  | "current_works"
  | "partial"
  | "not_needed"
  | "none"
  | "incomplete";

export interface SetVerdict {
  status: SetVerdictStatus;
  winner_preset?: string;
  family?: StrategyFamily;
  set?: B4SetConfig;
  covered?: string[];
  uncovered?: string[];
  unresolved?: string[];
  bad_links?: string[];
  no_bypass?: string[];
  confirmed?: boolean;
}

export interface SetRunRecord {
  set_id: string;
  suite_id: string;
  start_time: string;
  end_time: string;
  urls?: string[];
  note?: string;
  dscp?: number;
  dscp_path?: DSCPPath;
  verdict: SetVerdict;
}

export interface DiscoveryRuntimeState {
  runtime_active?: boolean;
  last_run?: string;
}

export type DiscoveryCurrent = DiscoverySuite | DiscoveryRuntimeState | null;

export const isSuite = (
  current: DiscoveryCurrent,
): current is DiscoverySuite => !!current && "id" in current;

export interface DiscoveryResponse {
  id: string;
  estimated_tests: number;
  message: string;
  domain: string;
  domains?: string[];
  check_url: string;
  set_id?: string;
}

export interface AppliedMark {
  set_id?: string;
  at: string;
}

export interface HistoryEntry {
  domain: string;
  url: string;
  best_preset: string;
  best_speed: number;
  best_success: boolean;
  best_family?: StrategyFamily;
  status: "complete" | "failed" | "canceled";
  start_time: string;
  end_time: string;
  results?: Record<string, DomainPresetResult>;
  dns_result?: DNSDiscoveryResult;
  page_hosts?: PageHosts;
  baseline_speed?: number;
  baseline_works?: boolean;
  confirmed?: number;
  confirm_tries?: number;
  final_host?: string;
  suite_id?: string;
  source?: DiscoverySource;
  note?: string;
  addresses?: ProbeAddress[];
  set?: B4SetConfig;
  outcome?: DiscoveryOutcome;
  missing_family?: IPFamily;
  link_status?: number;
  unconfirmed?: boolean;
  ech_cover_name?: string;
  ech_only_block?: boolean;
  stopped_early?: boolean;
  rules_changed?: boolean;
  order?: number;
  applied?: Record<string, AppliedMark>;
  size_bytes?: number;
  set_id?: string;
  dscp?: number;
  dscp_path?: DSCPPath;
  alternates?: string[];
}

export interface SimilarSet {
  id: string;
  name: string;
  domains: string[];
}

export type ProbeSuggestionSource =
  | "stored"
  | "history"
  | "detector"
  | "domain"
  | "service";

export interface ProbeSuggestion {
  url: string;
  host: string;
  source: ProbeSuggestionSource;
  owner_set_id?: string;
  owner_set_name?: string;
}

export interface ProbeSuggestions {
  set_id: string;
  urls: ProbeSuggestion[] | null;
}
