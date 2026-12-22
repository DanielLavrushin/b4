export type PreviewStep =
  | "syn"
  | "syn_fake"
  | "syn_md5"
  | "hello"
  | "fake_hello"
  | "segment"
  | "decoy"
  | "shadow"
  | "oob"
  | "desync"
  | "window"
  | "post_desync"
  | "initial"
  | "fragment"
  | "udp_fake"
  | "coalesced"
  | "datagram";

export type SynMatch = "always" | "never" | "known";

export type QuicMatch =
  "domain" | "address" | "port" | "none" | "port_filter" | "calls";

export interface PreviewField {
  name: string;
  start: number;
  end: number;
}

export interface PreviewPacket {
  at_us: number;
  step: PreviewStep;
  fake: boolean;
  flags: string[] | null;
  seq: number;
  len: number;
  ttl: number;
  bad_checksum?: boolean;
  window: number;
  scale: number;
  md5?: boolean;
  sack?: boolean;
  ts_delta?: number;
  overlap?: number;
  fragment?: boolean;
  frag_offset?: number;
  sni?: string;
  sni_start?: number;
  layout?: PreviewField[] | null;
}

export interface PreviewQuic {
  len: number;
  sni_start: number;
  sni_end: number;
  sni?: string;
  layout: PreviewField[] | null;
  mode: string;
  match: QuicMatch;
  route?: "blocked" | "routed" | "refused";
  packets: PreviewPacket[] | null;
  truncated?: boolean;
  fake_payload_len?: number;
}

export type UdpSample = "game" | "stun" | "discord";

export interface PreviewUdp {
  sample: UdpSample;
  port: number;
  len: number;
  layout: PreviewField[] | null;
  mode: string;
  match: "port" | "calls" | "address" | "learned" | "none";
  route?: "blocked" | "routed" | "refused";
  pass?: "calls_pass" | "calls_other" | "calls_no_ports" | "calls_dns_port" | "block_port";
  packets: PreviewPacket[] | null;
  truncated?: boolean;
  fake_payload_len?: number;
}

export interface SetPreview {
  domain: string;
  host_match?:
    "address" | "learned" | "none" | "tls_filter" | "escalated" | "invalid";
  quic_host_match?:
    | "address"
    | "learned"
    | "none"
    | "quic_by_sni"
    | "quic_routed"
    | "quic_refused"
    | "escalated";
  escalated_from?: string;
  taken_by?: string;
  quic_taken_by?: string;
  hello_len: number;
  real_len: number;
  sni_start: number;
  sni_end: number;
  sni?: string;
  layout: PreviewField[] | null;
  strategy: string;
  syn_match: SynMatch;
  syn_matched: boolean;
  syn_changes?: boolean;
  routed?: boolean;
  blocked?: boolean;
  duplicate?: number;
  untouched?: boolean;
  outside_tls_filter?: boolean;
  port_filter?: boolean;
  wssize?: boolean;
  tun?: boolean;
  truncated?: boolean;
  syn: PreviewPacket[] | null;
  hello: PreviewPacket[] | null;
  quic?: PreviewQuic;
  udp?: PreviewUdp;
}
