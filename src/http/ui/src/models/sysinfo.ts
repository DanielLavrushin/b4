interface DiagSystem {
  hostname: string;
  distro?: string;
  os: string;
  arch: string;
  kernel: string;
  cpu_cores: number;
  mem_total_mb: number;
  mem_avail_mb: number;
  is_docker: boolean;
}

interface DiagB4 {
  version: string;
  commit: string;
  build_date: string;
  service_manager: string;
  config_path: string;
  running: boolean;
  pid?: number;
  memory_mb?: string;
  uptime?: string;
  binary_replaced?: boolean;
  heap_inuse?: number;
  heap_sys?: number;
  goroutines?: number;
  os_threads?: number;
  open_fds?: number;
  num_gc?: number;
}

interface DiagModule {
  name: string;
  status: string;
}

export interface DiagCapability {
  name: string;
  available: boolean;
  missing?: string[];
  packages?: string[];
  reasons?: string[];
  detail?: string;
  hint?: string;
}

interface DiagTool {
  name: string;
  found: boolean;
  detail?: string;
  version?: string;
}

interface DiagMount {
  path: string;
  available: string;
  writable: boolean;
}

interface DiagInterface {
  name: string;
  mac?: string;
  addrs?: string[];
  up: boolean;
  mtu: number;
}

interface DiagRuleGroup {
  title: string;
  rules: string[];
}

interface DiagRoutingError {
  id: string;
  set: string;
  error: string;
}

export interface DiagRouting {
  sets: number;
  installed: number;
  backend?: string;
  missing_tool?: string;
  ipset_unusable?: string;
  error?: string;
  set_errors?: DiagRoutingError[];
  failing_since?: string;
  last_attempt?: string;
  next_retry?: string;
}

interface DiagFirewall {
  backend: string;
  nfqueue_works: boolean;
  nfqueue_taken_by?: string;
  nfqueue_instances?: string[];
  flow_offload: string;
  flow_offload_guard?: number;
  flow_offload_safe: boolean;
  bridge_netfilter?: string[];
  bridge_netfilter_safe: boolean;
  bridge_netfilter_sysctls?: string[];
  bridge_netfilter_attrs?: string[];
  rule_groups?: DiagRuleGroup[];
  rules_restores?: number;
  last_rules_restore?: string;
  routing?: DiagRouting;
}

interface DiagTUN {
  running: boolean;
  device_name: string;
  device_up: boolean;
  mtu?: number;
  address?: string;
  address_v6?: string;
  out_interface?: string;
  out_gateway?: string;
  resolved_src?: string;
  capture?: string;
  local_only?: boolean;
  route_table?: number;
  reply_capture: boolean;
  packets_forwarded: number;
  forward_errors: number;
  ipv6_dropped: number;
  steer_conflicts?: string[];
  capture_rules?: number;
  capture_rules_expected?: number;
  capture_restores?: number;
  last_capture_restore?: string;
}

interface DiagEngine {
  mode: string;
  start_error?: string;
  tun?: DiagTUN;
}

interface DiagGeodata {
  geosite_configured: boolean;
  geosite_path?: string;
  geosite_size?: string;
  geoip_configured: boolean;
  geoip_path?: string;
  geoip_size?: string;
  total_domains: number;
  total_ips: number;
  asn?: DiagASN;
}

interface DiagASNTarget {
  id: string;
  name?: string;
  prefix_count: number;
  updated_at?: number;
  sets: string[];
  last_error?: string;
}

interface DiagASN {
  cache_path?: string;
  cached: number;
  referenced?: DiagASNTarget[];
  unresolved?: string[];
}

interface DiagPaths {
  binary: string;
  config: string;
  error_log?: string;
  geosite?: string;
  geoip?: string;
  data_dir?: string;
}

export interface SystemInfoDialogProps {
  open: boolean;
  onClose: () => void;
  engine?: string;
}

export interface Diagnostics {
  system: DiagSystem;
  b4: DiagB4;
  kernel: { modules: DiagModule[]; capabilities?: DiagCapability[] };
  tools: { firewall: DiagTool[]; required: DiagTool[]; optional: DiagTool[] };
  network: { interfaces: DiagInterface[] };
  engine: DiagEngine;
  firewall: DiagFirewall;
  geodata: DiagGeodata;
  storage: DiagMount[];
  paths: DiagPaths;
}
