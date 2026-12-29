export type FakingStrategy =
  | "ttl"
  | "pastseq"
  | "randseq"
  | "tcp_check"
  | "md5sum"
  | "timestamp";

export enum FakingPayloadType {
  RANDOM = 0,
  CUSTOM = 1,
  DEFAULT = 2,
  DEFAULT2 = 3,
  CAPTURE = 4,
  ZERO = 5,
  INVERTED = 6,
  DOMAIN = 7,
  STUN = 8,
}

export type MutationMode =
  | "off"
  | "random"
  | "grease"
  | "padding"
  | "fakeext"
  | "fakesni"
  | "advanced";
export interface SNIMutationConfig {
  mode: MutationMode;
  grease_count: number;
  padding_size: number;
  fake_ext_count: number;
  fake_snis: string[];
}

export interface FakingConfig {
  strategy: FakingStrategy;
  sni: boolean;
  ttl: number;
  seq_offset: number;
  sni_seq_length: number;
  sni_type: FakingPayloadType;
  custom_payload: string;
  sni_mutation: SNIMutationConfig;
  payload_file: string;
  payload_domain: string;
  tls_mod: string[];
  tcp_md5: boolean;
  timestamp_decrease: number;
  apply_ttl: boolean;
  md5_on_fake: boolean;
  fake_len_mode: FakeLenMode;
}

export type FakeLenMode = "" | "match";
export type FragmentationStrategy =
  | "tcp"
  | "ip"
  | "tls"
  | "oob"
  | "disorder"
  | "extsplit"
  | "firstbyte"
  | "combo"
  | "hybrid"
  | "none";
export interface FragmentationConfig {
  strategy: FragmentationStrategy;
  strategy_pool: FragmentationStrategy[];
  sni_position: number;
  sni_position_max: number;
  reverse_order: boolean;
  middle_sni: boolean;
  oob_position: number;
  oob_position_max: number;
  oob_char: number;

  tlsrec_pos: number;
  tlsrec_pos_max: number;

  seq_overlap_pattern: string[];
  seq_overlap_length: number;

  combo: ComboFragConfig;
  disorder: DisorderFragConfig;
}

export enum LogLevel {
  ERROR = 0,
  INFO = 1,
  TRACE = 2,
  DEBUG = 3,
}

export interface LoggingConfig {
  level: LogLevel;
  instaflush: boolean;
  syslog: boolean;
  directory: string;
}

export interface IfaceDetail {
  up: boolean;
  label?: string;
}

export interface TargetsConfig {
  use_collected_ips?: boolean;
  sni_domains: string[];
  ip: string[];
  geosite_categories: string[];
  geoip_categories: string[];
  asns: string[];
  source_ips?: string[];
  source_devices?: string[];
  source_devices_exclude?: boolean;
  domain_only?: boolean;
  ip_priority?: boolean;
  tls?: string;
  ip_version?: string;
}

export type UdpMode = "off" | "fake" | "drop" | "reject" | "coalesce";
export type UdpFilterQuicMode = "sni" | "all";
export type UdpFakingStrategy = "none" | "ttl" | "checksum";
export type FragmentOrder = "start_first" | "end_first";

export const UDP_FAKE_PAYLOAD_AUTO_QUIC = "@quic_initial";
export const UDP_FAKE_PAYLOAD_AUTO_STUN = "@stun";

export const UDP_L7_DISCORD = "discord";
export const UDP_L7_STUN = "stun";
export const UDP_FAKE_PAYLOAD_PRESET_1 = "@preset:quic1";
export const UDP_FAKE_PAYLOAD_PRESET_2 = "@preset:quic2";
export const UDP_FAKE_LEN_MAX = 1472;

export interface UdpConfig {
  mode: UdpMode;
  fake_seq_length: number;
  fake_len: number;
  faking_strategy: UdpFakingStrategy;
  fake_payload_file?: string;
  dport_filter: string;
  filter_quic: UdpFilterQuicMode;
  conn_bytes_limit: number;
  filter_stun: boolean;
  filter_l7?: string[];
  seg2delay: number;
  seg2delay_max: number;
  fragment_order: FragmentOrder;
}
export interface QueueConfig {
  mode?: string;
  start_num: number;
  threads: number;
  mark: number;
  ipv4: boolean;
  ipv6: boolean;
  tcp_conn_bytes_limit: number;
  udp_conn_bytes_limit: number;
  interfaces: string[];
  devices: DevicesConfig;
  mss_clamp: MSSClampConfig;
  tun?: TUNConfig;
}

export interface TUNConfig {
  device_name?: string;
  address?: string;
  address_v6?: string;
  out_interface?: string;
  out_gateway?: string;
  route_table?: number;
}

export interface Device {
  mac: string;
  ip?: string;
  name?: string;
  mss_clamp?: number;
  selected: boolean;
  is_manual?: boolean;
}

export interface DevicesConfig {
  enabled: boolean;
  vendor_lookup: boolean;
  wisb: boolean;
  devices: Device[];
}

export interface WatchdogConfig {
  enabled: boolean;
  domains: string[];
  interval_sec: number;
  failure_interval: number;
  cooldown_sec: number;
  timeout_sec: number;
  max_retries: number;
  heal_validation_tries?: number;
  verify_tries?: number;
}

export interface DiscoveryConfig {
  discovery_timeout: number;
  config_propagate_ms: number;
  dns_server?: string;
  validation_tries: number;
  discovery_flow_mark?: number;
  discovery_injected_mark?: number;
  watchdog: WatchdogConfig;
}

export type WindowMode = "off" | "oscillate" | "zero" | "random" | "escalate";
export type DesyncMode = "off" | "rst" | "fin" | "ack" | "combo" | "full";
export type IncomingMode = "off" | "fake" | "reset" | "fin" | "desync";
export type IncomingStrategy = "badsum" | "badseq" | "badack" | "rand" | "all";

export interface TcpConfig {
  conn_bytes_limit: number;
  seg2delay: number;
  seg2delay_max: number;
  syn_fake: boolean;
  syn_fake_len: number;
  syn_ttl: number;
  drop_sack: boolean;
  http_methodeol: boolean;
  dport_filter: string;

  desync: DesyncConfig;
  wssize?: WSSizeConfig;
  wssize_reuse?: { enabled: boolean; max_age_seconds: number };
  win: WinConfig;
  incoming: IncomingConfig;
  duplicate?: DuplicateConfig;
  ip_block_detect?: IPBlockDetectConfig;
  rst_protection?: RSTProtectionConfig;
}

export interface IncomingConfig {
  mode: IncomingMode;
  min: number;
  max: number;
  fake_ttl: number;
  fake_count: number;
  strategy: IncomingStrategy;
}

export interface WinConfig {
  mode: WindowMode;
  values: number[];
}

export interface DesyncConfig {
  mode: DesyncMode;
  ttl: number;
  count: number;
  post_desync: boolean;
}

export interface WebServerConfig {
  port: number;
  bind_address: string;
  expose?: boolean;
  tls_cert: string;
  tls_key: string;
  username: string;
  password: string;
  password_set?: boolean;
  language: string;
  mcp: MCPConfig;
}
export interface MasqueradeConfig {
  enabled: boolean;
  interfaces: string[];
}
export interface DSCPConfig {
  enabled: boolean;
  value: number;
  interfaces: string[];
}
export interface TableConfig {
  monitor_interval: number;
  skip_setup: boolean;
  engine: string;
  masquerade: MasqueradeConfig;
  dscp?: DSCPConfig;
}

export interface GeoConfig {
  sitedat_url: string;
  ipdat_url: string;
  sitedat_path: string;
  ipdat_path: string;
  auto_update: GeoAutoUpdateConfig;
}

export interface GeoAutoUpdateConfig {
  on_startup?: boolean;
  interval?: "" | "daily" | "weekly" | "monthly";
  last_run?: string;
}

export interface ApiConfig {
  ipinfo_token: string;
}

export type AIProvider =
  | ""
  | "openai"
  | "anthropic"
  | "ollama"
  | "openai-compatible";

export interface AIConfig {
  enabled: boolean;
  provider: AIProvider;
  model: string;
  endpoint: string;
  api_key_ref: string;
  max_tokens: number;
  temperature: number;
  timeout_sec: number;
  upstream_set?: string;
}

export interface MCPConfig {
  enabled: boolean;
  allow_writes: boolean;
  allow_active_probes: boolean;
  token?: string;
  allowed_origins?: string[];
}

export interface Socks5Config {
  enabled: boolean;
  port: number;
  bind_address: string;
  expose?: boolean;
  username: string;
  password: string;
  allowed_sources?: string[];
  udp_timeout: number;
  udp_read_timeout: number;
}

export interface MTProtoSecret {
  id: string;
  name: string;
  secret: string;
  enabled: boolean;
  max_networks?: number;
}

export interface MTProtoConfig {
  enabled: boolean;
  port: number;
  bind_address: string;
  expose?: boolean;
  public_host?: string;
  public_port?: number;
  max_connections: number;
  tcp_user_timeout_sec: number;
  idle_timeout_sec: number;
  bridge_wait_sec: number;
  secrets?: MTProtoSecret[];
  fake_sni: string;
  server_first?: boolean;
  dc_relay: string;
  upstream_mode: "tcp" | "ws" | "auto";
  ws_custom_domain: string;
  ws_endpoint_host: string;
  ws_front_sni: string;
  cfproxy_enabled: boolean;
  cfproxy_url: string;
  cfworker_domain: string;
  upstream_set?: string;
  dc_fallback_enabled: boolean;
  dc_fallback_url: string;
  web_proxy: MTProtoWebProxyConfig;
  bridge?: MTProtoBridgeConfig;
}

export interface MTProtoBridgeConfig {
  enabled?: boolean;
}

export interface MTProtoWebProxyConfig {
  enabled: boolean;
  hostname: string;
  port: number;
  expose?: boolean;
  tls_cert: string;
  tls_key: string;
}

export interface SystemConfig {
  logging: LoggingConfig;
  web_server: WebServerConfig;
  socks5: Socks5Config;
  mtproto: MTProtoConfig;
  tables: TableConfig;
  checker: DiscoveryConfig;
  geo: GeoConfig;
  api: ApiConfig;
  ai: AIConfig;
  dns: DnsSystemConfig;
  ip_health?: IPHealthConfig;
  update?: UpdateConfig;
  hub?: HubConfig;
  ddns?: DdnsConfig;
  timezone: string;
  memory_limit?: string;
  pprof?: boolean;
}

export interface UpdateConfig {
  mirrors?: string[];
}

export interface DdnsConfig {
  enabled: boolean;
  provider: string;
  domain: string;
  token: string;
  certificate: boolean;
}

export interface HubConfig {
  enabled: boolean;
  urls?: string[];
  public_key?: string;
}

export interface DnsSystemConfig {
  tcp_disabled: boolean;
  tcp_port: number;
  query_timeout_sec: number;
  tcp_idle_sec: number;
  tcp_io_sec: number;
  tcp_dial_sec: number;
  keep_ipv6_answers: boolean;
  trusted_interfaces: string[];
}

export type SetTemplate = Record<string, unknown>;

export interface UIConfig {
  dashboard?: unknown;
  new_set_template?: SetTemplate | null;
}

export interface B4Config {
  queue: QueueConfig;
  system: SystemConfig;
  sets: B4SetConfig[];
  ui?: UIConfig;
  available_ifaces: string[];
  iface_details?: Record<string, IfaceDetail>;
  tunnel_ifaces?: string[];
  encapsulated_ifaces?: string[];
  iface_traffic?: Record<string, IfaceCounts>;
  revision?: string;
}

export interface IfaceCounts {
  leaving: number;
  arriving: number;
}

export interface B4SetConfig {
  id: string;
  name: string;
  group?: string;
  enabled: boolean;

  tcp: TcpConfig;
  udp: UdpConfig;
  fragmentation: FragmentationConfig;
  faking: FakingConfig;
  targets: TargetsConfig;
  dns: DNSConfig;
  routing: RoutingConfig;
  escalate?: EscalateConfig;
  mss_clamp?: MSSClampConfig;
  dscp?: SetDSCPConfig;
  discovery?: SetDiscoveryConfig;
  hub?: B4HubOrigin;
  hub_state?: HubState;
  revision?: string;
}

export interface SetDiscoveryConfig {
  urls: string[];
  watchdog?: boolean;
}

export type HubState = "unmodified" | "modified";

export type HubVote = "works" | "broken";

export interface B4HubOrigin {
  id?: string;
  version?: number;
  hash?: string;
  group_id?: string;
  group_version?: number;
  applied_at?: string;
  vote?: HubVote;
  voted_at?: string;
}

export interface EscalateConfig {
  to?: string;
  rst_threshold?: number;
  rst_window_sec?: number;
  ttl_sec?: number;
  stall_threshold?: number;
  stall_timeout_ms?: number;
  dns_threshold?: number;
}

export type ComboShuffleMode = "middle" | "full" | "reverse";
export interface ComboFragConfig {
  first_byte_split: boolean;
  extension_split: boolean;
  label_split: boolean;
  shuffle_mode: ComboShuffleMode;
  first_delay_ms: number;
  first_delay_ms_max: number;
  jitter_max_us: number;
  jitter_max_us_max: number;
  decoy_enabled: boolean;
  fake_per_segment: boolean;
  fake_per_seg_count: number;
  fake_per_seg_count_max: number;
}

export type DisorderShuffleMode = "full" | "reverse" | "none";
export interface DisorderFragConfig {
  shuffle_mode: DisorderShuffleMode;
  min_jitter_us: number;
  max_jitter_us: number;
  fake_per_segment: boolean;
  fake_per_seg_count: number;
  fake_per_seg_count_max: number;
  split_position: number;
}

export interface DNSConfig {
  enabled: boolean;
  target_dns: string;
  doh_url: string;
  upstreams?: string[];
  fragment_query: boolean;
  fragment_order: FragmentOrder;
  strict: boolean;
  pins?: Record<string, string[]>;
  strip_ech?: boolean;
  strip_aaaa?: boolean;
}

export type RoutingMode = "interface" | "proxy" | "mtproto-ws" | "block";

export type BlockAction = "drop" | "reject";

export type RouterTraffic = "auto" | "include" | "exclude";

export interface UpstreamProxyConfig {
  host: string;
  port: number;
  username?: string;
  password?: string;
  fail_open: boolean;
  use_domain: boolean;
  udp: boolean;
}

export interface RoutingConfig {
  enabled: boolean;
  mode: RoutingMode;
  egress_interface: string;
  egress_ip: string;
  egress_gateway: string;
  upstream: UpstreamProxyConfig;
  fwmark: number;
  table: number;
  source_interfaces: string[];
  ip_ttl_seconds: number;
  block_action: BlockAction;
  router_traffic: RouterTraffic;
  kill_switch: boolean;
}

export interface DuplicateConfig {
  enabled: boolean;
  count: number;
}

export interface WSSizeConfig {
  enabled: boolean;
  window: number;
  scale: number;
  cutoff?: "" | "first_data";
  strip_scale?: boolean;
}

export interface IPHealthConfig {
  retest_interval_sec: number;
  bans_off?: boolean;
  ban_ttl_sec?: number;
  repeat_ban_ttl_sec?: number;
}

export interface IPBlockDetectConfig {
  action?: "block" | "collect";
  enabled: boolean;
  retransmit_threshold: number;
  timeout_ms: number;
  cache_blocked_ips: boolean;
  syn_detect: boolean;
  syn_threshold: number;
  heal_dns: boolean;
  heal_ttl_sec: number;
}

export interface RSTProtectionConfig {
  enabled: boolean;
  ttl_tolerance: number;
}

export interface MSSClampConfig {
  enabled: boolean;
  size: number;
}

export interface SetDSCPConfig {
  enabled: boolean;
  value: number;
}

export const CREATE_SET_SENTINEL = "00000000-0000-0000-0000-000000000000";
