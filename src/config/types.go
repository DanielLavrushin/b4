package config

import (
	"fmt"
	"math"
	"math/rand"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/daniellavrushin/b4/geodat"
	"github.com/daniellavrushin/b4/log"
)

const (
	ConfigOff  = "off"
	ConfigNone = "none"
)

const (
	CreateSetSentinel = "00000000-0000-0000-0000-000000000000"
)

const (
	TGDCFallbackURL  = "https://proxy.b4core.app/telegram/getProxyConfig"
	TGCFProxyURL     = "https://raw.githubusercontent.com/Flowseal/tg-ws-proxy/main/.github/cfproxy-domains.txt"
	TGFakeSNI        = "storage.googleapis.com"
	TGWSEndpointHost = "149.154.167.220"
)

const FakePayloadAutoQUIC = "@quic_initial"
const FakePayloadAutoSTUN = "@stun"

const DefaultTimestampDecrease = 600000

const (
	RoutingModeInterface = "interface"
	RoutingModeProxy     = "proxy"
	RoutingModeMTProtoWS = "mtproto-ws"
	RoutingModeBlock     = "block"
	RoutingModeWSReuse   = "wssize-reuse"
)

const (
	BlockActionDrop   = "drop"
	BlockActionReject = "reject"
)

const (
	RouterTrafficAuto    = "auto"
	RouterTrafficInclude = "include"
	RouterTrafficExclude = "exclude"
)

const (
	QUICFilterSNI = "sni"
	QUICFilterAll = "all"
)

const (
	UDPModeFake     = "fake"
	UDPModeDrop     = "drop"
	UDPModeReject   = "reject"
	UDPModeCoalesce = "coalesce"
)

const (
	FragmentOrderStartFirst = "start_first"
	FragmentOrderEndFirst   = "end_first"
)

const (
	UDPL7Discord = "discord"
	UDPL7STUN    = "stun"
)

var UDPL7Classes = []string{UDPL7Discord, UDPL7STUN}

const (
	DefaultIPBlockSynThreshold = 3
	DefaultIPBlockHealTTLSec   = 60
	DefaultIPHealthRetestSec   = 300
	DefaultIPBanTTLSec         = 86400
	DefaultIPRepeatBanTTLSec   = 604800
	MinIPBanTTLSec             = 600
	MaxIPBanTTLSec             = 2592000
	MaxIPRepeatBanTTLSec       = 7776000
)

const (
	DefaultDNSTCPPort         = 5453
	DefaultDNSQueryTimeoutSec = 5
	DefaultDNSTCPIdleSec      = 30
	DefaultDNSTCPIOSec        = 10
	DefaultDNSTCPDialSec      = 5
)

const DNSQueryCopyPrefix = "b4dns"

func RoutingUsesTProxy(mode string) bool {
	return mode == RoutingModeProxy || mode == RoutingModeMTProtoWS || mode == RoutingModeWSReuse
}

func RoutingIsBlock(mode string) bool {
	return mode == RoutingModeBlock
}

func NormalizeBlockAction(action string) string {
	if action == BlockActionDrop {
		return BlockActionDrop
	}
	// Default (and any legacy value such as "reject-tcp-reset") -> fast reject:
	// TCP RST, ICMP unreachable for UDP/QUIC.
	return BlockActionReject
}

func NormalizeQUICFilter(filter string) string {
	if filter == QUICFilterAll {
		return QUICFilterAll
	}
	return QUICFilterSNI
}

func NormalizeL7Filter(classes []string) []string {
	if len(classes) == 0 {
		return nil
	}
	out := make([]string, 0, len(classes))
	seen := make(map[string]bool, len(classes))
	for _, c := range classes {
		c = strings.ToLower(strings.TrimSpace(c))
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func SelectsKnownL7(classes []string) bool {
	return slices.ContainsFunc(classes, func(c string) bool { return slices.Contains(UDPL7Classes, c) })
}

const MaxUDPFakeLen = 1500 - 20 - 8

const MaxTCPFakeLenInOnePacket = 1500 - 20 - 32

const MaxImportedPayloadBytes = 16 * 1024

const MaxCapturePayloadBytes = 64 * 1024

const maxSTUNFakeLen = MaxUDPFakeLen &^ 3

func NormalizeSTUNFakeLen(size int) int {
	switch {
	case size <= 20:
		return 20
	case size < 24:
		return 24
	case size > maxSTUNFakeLen:
		return maxSTUNFakeLen
	}
	return size - size%4
}

func NormalizeUDPMode(mode string) string {
	switch mode {
	case ConfigOff, UDPModeFake, UDPModeDrop, UDPModeReject, UDPModeCoalesce:
		return mode
	}
	return DefaultSetConfig.UDP.Mode
}

const (
	FakePayloadRandom = iota
	FakePayloadCustom
	FakePayloadDefault1
	FakePayloadDefault2
	FakePayloadCapture
	FakePayloadZero     // All-zero payload (0x00000000)
	FakePayloadInverted // Bitwise-inverted original TLS payload
	FakePayloadDomain
	FakePayloadSTUN
)

var FakePayloadNames = [FakePayloadSTUN + 1]string{
	FakePayloadRandom:   "random",
	FakePayloadCustom:   "custom",
	FakePayloadDefault1: "google",
	FakePayloadDefault2: "vk",
	FakePayloadCapture:  "capture",
	FakePayloadZero:     "zero",
	FakePayloadInverted: "inverted",
	FakePayloadDomain:   "domain",
	FakePayloadSTUN:     "stun",
}

type ApiConfig struct {
	IPInfoToken string `json:"ipinfo_token"`
}

// SelfDialMark is the SO_MARK on every connection b4 opens itself. Bit 18 is
// clear of the per-set marks (bits 0-14 and 17), of the queue mark's bit 15, of
// the 0x10000 XrayUI uses and of the engine's bits 28-30.
const SelfDialMark = uint32(0x40000)

const SelfDialNoDPIBit = uint32(0x200000)

const SelfDialRelayMark = SelfDialMark | SelfDialNoDPIBit

const TelegramSetBit = uint32(0x4000000)

const TelegramSetDialMark = SelfDialMark | TelegramSetBit

func IsTelegramSetMark(m uint32) bool {
	return m&TelegramSetDialMark == TelegramSetDialMark
}

const PerSetRouteMarkBits = uint32(0x27FFF)

const RouterOwnProxyMarkBit = uint32(0x1000000)

const SelfDialSkipTransitBits = PerSetRouteMarkBits | RouterOwnProxyMarkBit | uint32(0x70000000)

const SelfDialSkipMatchMask = ^SelfDialSkipTransitBits

func IsSelfDialSkipMark(m uint32) bool {
	return m&^SelfDialSkipTransitBits == SelfDialRelayMark
}

func SelfDialSkipMarkMatch() string {
	return fmt.Sprintf("0x%x/0x%x", SelfDialRelayMark, SelfDialSkipMatchMask)
}

type QueueConfig struct {
	Mode              string         `json:"mode"`
	StartNum          int            `json:"start_num"`
	Threads           int            `json:"threads"`
	Mark              uint           `json:"mark"` // Main injected packets mark
	IPv4Enabled       bool           `json:"ipv4"`
	IPv6Enabled       bool           `json:"ipv6"`
	TCPConnBytesLimit int            `json:"tcp_conn_bytes_limit"`
	UDPConnBytesLimit int            `json:"udp_conn_bytes_limit"`
	Interfaces        []string       `json:"interfaces"`
	Devices           DevicesConfig  `json:"devices"`
	MSSClamp          MSSClampConfig `json:"mss_clamp"`
	TUN               TUNConfig      `json:"tun"`
	IsDiscovery       bool           `json:"-"`
}

type TUNConfig struct {
	DeviceName   string `json:"device_name"`
	Address      string `json:"address"`
	AddressV6    string `json:"address_v6"`
	OutInterface string `json:"out_interface"`
	OutGateway   string `json:"out_gateway"`
	RouteTable   int    `json:"route_table"`
}

func (t TUNConfig) FollowsDefaultRoute() bool {
	return t.OutInterface == "" || t.OutInterface == "auto"
}

const DefaultTUNDeviceName = "b4tun0"

func (t TUNConfig) Device() string {
	if t.DeviceName == "" {
		return DefaultTUNDeviceName
	}
	return t.DeviceName
}

type DevicesConfig struct {
	Enabled      bool     `json:"enabled"`
	VendorLookup bool     `json:"vendor_lookup"`
	WhiteIsBlack bool     `json:"wisb"`
	Devices      []Device `json:"devices"`
}

type Device struct {
	MAC      string `json:"mac"`
	IP       string `json:"ip,omitempty"`
	Name     string `json:"name,omitempty"`
	MSSClamp int    `json:"mss_clamp,omitempty"`
	Selected bool   `json:"selected"`
	IsManual bool   `json:"is_manual,omitempty"`
}

const (
	WSSizeCutoffFirstData = "first_data"
	MaxWSSizeWindow       = 65535
	MaxWSSizeScale        = 14
)

const MaxDisorderSplitPosition = 1460

const MaxSeqOverlapLength = 1460

const MaxDuplicateCount = 10

const maxMutationExtensions = 1460 / 8

const (
	DefaultWSReuseMaxAgeSeconds = 300
	MaxWSReuseMaxAgeSeconds     = 300
)

type WSSizeReuseConfig struct {
	Enabled       bool `json:"enabled"`
	MaxAgeSeconds int  `json:"max_age_seconds"`
}

type WSSizeConfig struct {
	Cutoff     string `json:"cutoff"`
	Enabled    bool   `json:"enabled"`
	Window     int    `json:"window"`
	Scale      int    `json:"scale"`
	StripScale bool   `json:"strip_scale"`
}

func NormalizeWSSizeCutoff(cutoff string) string {
	if cutoff == WSSizeCutoffFirstData {
		return WSSizeCutoffFirstData
	}
	return ""
}

func (w WSSizeConfig) Rewrites() bool {
	return w.Enabled && (w.Window > 0 || w.Scale > 0 || w.StripScale)
}

func (w WSSizeConfig) StopsAtFirstData() bool {
	return w.Cutoff == WSSizeCutoffFirstData
}

func (w WSSizeConfig) Effective() WSSizeConfig {
	if !w.Rewrites() {
		return WSSizeConfig{}
	}
	w.Cutoff = NormalizeWSSizeCutoff(w.Cutoff)
	if w.Window <= 0 {
		w.Cutoff = ""
	}
	if w.StripScale {
		w.Scale = 0
	}
	return w
}

func (w WSSizeConfig) Summary() string {
	if !w.Enabled {
		return ""
	}
	number := func(n int) string {
		if n == 0 {
			return "-"
		}
		return strconv.Itoa(n)
	}
	scale := number(w.Scale)
	if w.StripScale {
		scale = "none"
	}
	summary := number(w.Window) + ":" + scale
	if w.Cutoff != "" {
		summary += ":" + w.Cutoff
	}
	return summary
}

type TCPConfig struct {
	ConnBytesLimit int    `json:"conn_bytes_limit"`
	Seg2Delay      int    `json:"seg2delay"`
	Seg2DelayMax   int    `json:"seg2delay_max"`
	SynFake        bool   `json:"syn_fake"`
	SynFakeLen     int    `json:"syn_fake_len"`
	SynTTL         uint8  `json:"syn_ttl"`
	DropSACK       bool   `json:"drop_sack"`
	HTTPMethodEOL  bool   `json:"http_methodeol"`
	DPortFilter    string `json:"dport_filter"` // comma separated list of ports and port ranges, e.g. "80,443,5222"

	WSSizeReuse   WSSizeReuseConfig   `json:"wssize_reuse" mcp:"deny"`
	WSSize        WSSizeConfig        `json:"wssize"`
	Incoming      IncomingConfig      `json:"incoming"`
	Desync        DesyncConfig        `json:"desync"`
	Win           WinConfig           `json:"win"`
	Duplicate     DuplicateConfig     `json:"duplicate"`
	IPBlockDetect IPBlockDetectConfig `json:"ip_block_detect"`
	RSTProtection RSTProtectionConfig `json:"rst_protection"`
}

type IPBlockDetectConfig struct {
	Action              string `json:"action"`
	Enabled             bool   `json:"enabled"`
	RetransmitThreshold int    `json:"retransmit_threshold"`
	TimeoutMs           int    `json:"timeout_ms"`
	CacheBlockedIPs     bool   `json:"cache_blocked_ips"`
	SynDetect           bool   `json:"syn_detect"`
	SynThreshold        int    `json:"syn_threshold"`
	HealDNS             bool   `json:"heal_dns"`
	HealTTLSec          int    `json:"heal_ttl_sec"`
}

type IPHealthConfig struct {
	RetestIntervalSec int  `json:"retest_interval_sec"`
	BansOff           bool `json:"bans_off"`
	BanTTLSec         int  `json:"ban_ttl_sec"`
	RepeatBanTTLSec   int  `json:"repeat_ban_ttl_sec"`
}

func (c *IPHealthConfig) RetestInterval() time.Duration {
	if c == nil || c.RetestIntervalSec <= 0 {
		return DefaultIPHealthRetestSec * time.Second
	}
	return time.Duration(c.RetestIntervalSec) * time.Second
}

func (c *IPHealthConfig) BansEnabled() bool {
	return c == nil || !c.BansOff
}

func (c *IPHealthConfig) BanTTL() time.Duration {
	sec := 0
	if c != nil {
		sec = c.BanTTLSec
	}
	return time.Duration(clampBanSec(sec, DefaultIPBanTTLSec, MaxIPBanTTLSec)) * time.Second
}

func (c *IPHealthConfig) RepeatBanTTL() time.Duration {
	sec := 0
	if c != nil {
		sec = c.RepeatBanTTLSec
	}
	return time.Duration(clampBanSec(sec, DefaultIPRepeatBanTTLSec, MaxIPRepeatBanTTLSec)) * time.Second
}

func clampBanSec(sec, def, max int) int {
	switch {
	case sec <= 0:
		return def
	case sec < MinIPBanTTLSec:
		return MinIPBanTTLSec
	case sec > max:
		return max
	}
	return sec
}

func (c *IPBlockDetectConfig) ResolvedSynThreshold() int {
	if c == nil || c.SynThreshold <= 0 {
		return DefaultIPBlockSynThreshold
	}
	return c.SynThreshold
}

func (c *IPBlockDetectConfig) ResolvedHealTTL() uint32 {
	if c == nil || c.HealTTLSec <= 0 {
		return DefaultIPBlockHealTTLSec
	}
	return uint32(c.HealTTLSec)
}

type RSTProtectionConfig struct {
	Enabled      bool `json:"enabled"`
	TTLTolerance int  `json:"ttl_tolerance"`
}

type WinConfig struct {
	Mode   string `json:"mode"`   // "off", "oscillate", "zero", "random", "escalate"
	Values []int  `json:"values"` // Custom window values
}

type DesyncConfig struct {
	Mode       string `json:"mode"`        // "off" "rst", "fin", "ack", "combo", "full"
	TTL        uint8  `json:"ttl"`         // TTL for desync packets
	Count      int    `json:"count"`       // Number of desync packets
	PostDesync bool   `json:"post_desync"` // Send fake RST after ClientHello
}

type IncomingConfig struct {
	Mode      string `json:"mode"` // "off", "fake", "reset", "fin", "desync"
	Min       int    `json:"min"`  // threshold min (KB)
	Max       int    `json:"max"`  // threshold max (KB), if 0 or eq MinKB -> uses MinKB
	FakeTTL   uint8  `json:"fake_ttl"`
	FakeCount int    `json:"fake_count"`
	Strategy  string `json:"strategy"` // "badsum", "badseq", "badack",  "rand", "all"
}

type UDPConfig struct {
	Mode            string   `json:"mode"`
	FakeSeqLength   int      `json:"fake_seq_length"`
	FakeLen         int      `json:"fake_len"`
	FakingStrategy  string   `json:"faking_strategy"`
	FakePayloadFile string   `json:"fake_payload_file"`
	FakePayloadData []byte   `json:"-"`
	DPortFilter     string   `json:"dport_filter"` // can be a comma separated list of ports and port ranges, e.g. "80,443,1000-2000"
	FilterQUIC      string   `json:"filter_quic"`
	FilterSTUN      bool     `json:"filter_stun"`
	FilterL7        []string `json:"filter_l7,omitempty"`
	ConnBytesLimit  int      `json:"conn_bytes_limit"`
	Seg2Delay       int      `json:"seg2delay"`
	Seg2DelayMax    int      `json:"seg2delay_max"`
	FragmentOrder   string   `json:"fragment_order"`
}

type FragmentationConfig struct {
	Strategy     string   `json:"strategy"` // Values: "tcp", "ip", "oob", "tls", "disorder",  "extsplit", "firstbyte", "combo", "none"
	ReverseOrder bool     `json:"reverse_order"`
	StrategyPool []string `json:"strategy_pool"`

	TLSRecordPosition    int `json:"tlsrec_pos"`     // where to split TLS record
	TLSRecordPositionMax int `json:"tlsrec_pos_max"` // max for randomization (0 = use fixed)

	MiddleSNI      bool `json:"middle_sni"`
	SNIPosition    int  `json:"sni_position"`
	SNIPositionMax int  `json:"sni_position_max"` // max for randomization (0 = use fixed)

	OOBPosition    int  `json:"oob_position"`     // Position for OOB (0=disabled)
	OOBPositionMax int  `json:"oob_position_max"` // max for randomization (0 = use fixed)
	OOBChar        byte `json:"oob_char"`         // Character for OOB data

	SeqOverlapPattern []string `json:"seq_overlap_pattern"`
	SeqOverlapBytes   []byte   `json:"-"`
	SeqOverlapLength  int      `json:"seq_overlap_length"`

	Combo    ComboFragConfig    `json:"combo"`
	Disorder DisorderFragConfig `json:"disorder"`
}

type FakingConfig struct {
	SNI               bool     `json:"sni"`
	TTL               uint8    `json:"ttl"`
	Strategy          string   `json:"strategy"`
	SeqOffset         int32    `json:"seq_offset"`
	SNISeqLength      int      `json:"sni_seq_length"`
	SNIType           int      `json:"sni_type"`
	CustomPayload     string   `json:"custom_payload"`
	PayloadFile       string   `json:"payload_file"`
	PayloadDomain     string   `json:"payload_domain"`
	PayloadData       []byte   `json:"-"`
	TLSMod            []string `json:"tls_mod"`            // e.g. ["rnd", "dupsid"]
	TimestampDecrease uint32   `json:"timestamp_decrease"` // Amount to decrease TCP timestamp option

	SNIMutation SNIMutationConfig `json:"sni_mutation"`
	TCPMD5      bool              `json:"tcp_md5"` // Enable TCP MD5 option insertion

	ApplyTTL    bool   `json:"apply_ttl"`     // Apply TTL to the fake regardless of Strategy
	MD5OnFake   bool   `json:"md5_on_fake"`   // Put the TCP MD5 option on the fake ClientHello itself
	FakeLenMode string `json:"fake_len_mode"` // "" = keep the payload's own length, "match" = size the fake to the real TLS payload
}

type SNIMutationConfig struct {
	Mode         string   `json:"mode"` // "off", "duplicate", "grease", "padding", "reorder", "full"
	GreaseCount  int      `json:"grease_count"`
	PaddingSize  int      `json:"padding_size"`
	FakeExtCount int      `json:"fake_ext_count"`
	FakeSNIs     []string `json:"fake_snis"` // Additional SNIs to inject
}

type TargetsConfig struct {
	UseCollectedIPs      bool     `json:"use_collected_ips"`
	CollectedIPs         []string `json:"-"`
	SNIDomains           []string `json:"sni_domains"`
	IPs                  []string `json:"ip"`
	GeoSiteCategories    []string `json:"geosite_categories"`
	GeoIpCategories      []string `json:"geoip_categories"`
	ASNs                 []string `json:"asns"`
	SourceIPs            []string `json:"source_ips" mcp:"deny"`
	sourceIPPrefixes     []netip.Prefix
	SourceDevices        []string `json:"source_devices"`
	SourceDevicesExclude bool     `json:"source_devices_exclude"`
	DomainOnly           bool     `json:"domain_only"`
	IPPriority           bool     `json:"ip_priority"`
	TLSVersion           string   `json:"tls"`        // "1.2", "1.3", or "" (match any)
	IPVersion            string   `json:"ip_version"` // "4", "6", or "" (match any)
	DomainsToMatch       []string `json:"-"`
	IpsToMatch           []string `json:"-"`
}

type SystemConfig struct {
	Tables      TablesConfig        `json:"tables"`
	Logging     Logging             `json:"logging"`
	WebServer   WebServerConfig     `json:"web_server"`
	Socks5      Socks5Config        `json:"socks5"`
	MTProto     MTProtoConfig       `json:"mtproto"`
	Checker     DiscoveryConfig     `json:"checker"`
	Geo         geodat.GeoDatConfig `json:"geo"`
	API         ApiConfig           `json:"api"`
	AI          AIConfig            `json:"ai"`
	DNS         DNSSystemConfig     `json:"dns"`
	IPHealth    IPHealthConfig      `json:"ip_health"`
	Update      UpdateConfig        `json:"update"`
	Hub         HubConfig           `json:"hub"`
	DDNS        DDNSConfig          `json:"ddns"`
	Timezone    string              `json:"timezone"`
	MemoryLimit string              `json:"memory_limit,omitempty"`
	Pprof       bool                `json:"pprof,omitempty"`
}

type UpdateConfig struct {
	Mirrors []string `json:"mirrors,omitempty"`
}

type HubConfig struct {
	Enabled   bool     `json:"enabled"`
	URLs      []string `json:"urls,omitempty"`
	PublicKey string   `json:"public_key,omitempty"`
}

const DDNSProviderDuckDNS = "duckdns"

type DDNSConfig struct {
	Enabled     bool   `json:"enabled"`
	Provider    string `json:"provider"`
	Domain      string `json:"domain"`
	Token       string `json:"token"`
	Certificate bool   `json:"certificate"`
}

func (d DDNSConfig) Host() string {
	return d.Domain + duckDNSSuffix
}

type MCPConfig struct {
	Enabled           bool     `json:"enabled"`
	AllowWrites       bool     `json:"allow_writes"`
	AllowActiveProbes bool     `json:"allow_active_probes"`
	Token             string   `json:"token,omitempty"`
	AllowedOrigins    []string `json:"allowed_origins,omitempty"`
}

type AIConfig struct {
	Enabled     bool    `json:"enabled"`
	Provider    string  `json:"provider"`
	Model       string  `json:"model"`
	Endpoint    string  `json:"endpoint"`
	APIKeyRef   string  `json:"api_key_ref"`
	MaxTokens   int     `json:"max_tokens"`
	Temperature float64 `json:"temperature"`
	TimeoutSec  int     `json:"timeout_sec"`
	UpstreamSet string  `json:"upstream_set"`
}

type MTProtoConfig struct {
	Enabled           bool            `json:"enabled"`
	Port              int             `json:"port"`
	BindAddress       string          `json:"bind_address"`
	Expose            bool            `json:"expose" mcp:"deny"`
	PublicHost        string          `json:"public_host"`
	PublicPort        int             `json:"public_port"`
	MaxConnections    int             `json:"max_connections"` // max concurrent client connections; 0 = default (2048)
	TCPUserTimeoutSec int             `json:"tcp_user_timeout_sec"`
	IdleTimeoutSec    int             `json:"idle_timeout_sec"`
	BridgeWaitSec     int             `json:"bridge_wait_sec"`
	Secrets           []MTProtoSecret `json:"secrets,omitempty" mcp:"deny"`
	FakeSNI           string          `json:"fake_sni"`
	ServerFirst       bool            `json:"server_first"`
	DCRelay           string          `json:"dc_relay"`
	UpstreamMode      string          `json:"upstream_mode"`
	WSCustomDomain    string          `json:"ws_custom_domain"`
	WSEndpointHost    string          `json:"ws_endpoint_host"`
	WSFrontSNI        string          `json:"ws_front_sni"`
	CFProxyEnabled    bool            `json:"cfproxy_enabled"`        // enable Cloudflare-proxied fallback WS domains (rescues DCs the network blocks)
	CFProxyURL        string          `json:"cfproxy_url" mcp:"deny"` // URL to refresh CF-proxy domain list; empty = built-in default
	CFWorkerDomain    string          `json:"cfworker_domain"`        // user's Cloudflare Worker domain(s) (workers.dev), comma-separated; free per-user WS relay tried before the shared CF pool
	UpstreamSet       string          `json:"upstream_set"`

	DCFallbackEnabled bool   `json:"dc_fallback_enabled"`        // fetch the DC IP list from DCFallbackURL when Telegram's official endpoint is blocked
	DCFallbackURL     string `json:"dc_fallback_url" mcp:"deny"` // fallback source for the Telegram DC list; empty = built-in default

	WebProxy MTProtoWebProxyConfig `json:"web_proxy"`

	Bridge MTProtoBridgeConfig `json:"bridge"`

	BridgeSkipNativeEdge bool `json:"-"`
}

type MTProtoBridgeConfig struct {
	Enabled bool `json:"enabled"`
}

type MTProtoWebProxyConfig struct {
	Enabled  bool   `json:"enabled"`
	Hostname string `json:"hostname"`
	Port     int    `json:"port"`
	Expose   bool   `json:"expose" mcp:"deny"`
	TLSCert  string `json:"tls_cert"`
	TLSKey   string `json:"tls_key"`
}

type Socks5Config struct {
	Enabled        bool     `json:"enabled"`
	Port           int      `json:"port"`
	BindAddress    string   `json:"bind_address"`
	Expose         bool     `json:"expose" mcp:"deny"`
	Username       string   `json:"username" mcp:"deny"`
	Password       string   `json:"password" mcp:"deny"`
	AllowedSources []string `json:"allowed_sources,omitempty" mcp:"deny"`
	UDPTimeout     int      `json:"udp_timeout"`
	UDPReadTimeout int      `json:"udp_read_timeout"`
}

type TablesConfig struct {
	MonitorInterval int              `json:"monitor_interval"`
	SkipSetup       bool             `json:"skip_setup"`
	Engine          string           `json:"engine"`
	Masquerade      MasqueradeConfig `json:"masquerade"`
	DSCP            DSCPConfig       `json:"dscp"`
}

type MasqueradeConfig struct {
	Enabled    bool     `json:"enabled"`
	Interfaces []string `json:"interfaces"`
}

const MaxDSCPValue = 63

type DSCPConfig struct {
	Enabled    bool     `json:"enabled"`
	Value      int      `json:"value"`
	Interfaces []string `json:"interfaces"`
}

type WebServerConfig struct {
	Port        int       `json:"port"`
	BindAddress string    `json:"bind_address"`
	Expose      bool      `json:"expose" mcp:"deny"`
	TLSCert     string    `json:"tls_cert"`
	TLSKey      string    `json:"tls_key"`
	Username    string    `json:"username"`
	Password    string    `json:"password"`
	PasswordSet bool      `json:"password_set,omitempty"`
	Language    string    `json:"language"`
	MCP         MCPConfig `json:"mcp"`
	IsEnabled   bool      `json:"-"`
}

type DiscoveryConfig struct {
	DiscoveryTimeoutSec   int            `json:"discovery_timeout"`
	ConfigPropagateMs     int            `json:"config_propagate_ms"`
	DNSServer             string         `json:"dns_server"`
	ValidationTries       int            `json:"validation_tries"`
	DiscoveryFlowMark     uint           `json:"discovery_flow_mark"`
	DiscoveryInjectedMark uint           `json:"discovery_injected_mark"`
	Watchdog              WatchdogConfig `json:"watchdog"`
}

type WatchdogConfig struct {
	Enabled             bool     `json:"enabled"`
	Domains             []string `json:"domains"`
	IntervalSec         int      `json:"interval_sec"`
	FailureInterval     int      `json:"failure_interval"`
	Cooldown            int      `json:"cooldown_sec"`
	TimeoutSec          int      `json:"timeout_sec"`
	MaxRetries          int      `json:"max_retries"`
	HealValidationTries int      `json:"heal_validation_tries"`
	VerifyTries         int      `json:"verify_tries"`
}

type Logging struct {
	Level      log.Level `json:"level"`
	Instaflush bool      `json:"instaflush"`
	Syslog     bool      `json:"syslog"`
	// Directory is the base folder for all b4 log files (errors.log, update.log, ...).
	// Empty disables file logging entirely.
	Directory string `json:"directory" mcp:"deny"`
}

// ErrorFilePath returns the path to the runtime error log, or "" when file
// logging is disabled (empty Directory).
func (l Logging) ErrorFilePath() string {
	if l.Directory == "" {
		return ""
	}
	return filepath.Join(l.Directory, "errors.log")
}

// UpdateLogPath returns the path to the web-UI update log, or "" when file
// logging is disabled (empty Directory).
func (l Logging) UpdateLogPath() string {
	if l.Directory == "" {
		return ""
	}
	return filepath.Join(l.Directory, "update.log")
}

type SetConfig struct {
	Id             string              `json:"id" mcp:"deny"`
	Name           string              `json:"name"`
	Group          string              `json:"group" mcp:"deny"`
	TCP            TCPConfig           `json:"tcp"`
	UDP            UDPConfig           `json:"udp"`
	Fragmentation  FragmentationConfig `json:"fragmentation"`
	Faking         FakingConfig        `json:"faking"`
	Targets        TargetsConfig       `json:"targets"`
	Enabled        bool                `json:"enabled"`
	DNS            DNSConfig           `json:"dns"`
	TCPPortRanges  []PortRange         `json:"-"`
	UDPPortRanges  []PortRange         `json:"-"`
	UDPL7OnlyPorts []PortRange         `json:"-"`
	EscalatedTo    bool                `json:"-"`
	Routing        RoutingConfig       `json:"routing"`
	Escalate       EscalateConfig      `json:"escalate"`
	MSSClamp       MSSClampConfig      `json:"mss_clamp"`
	DSCP           SetDSCPConfig       `json:"dscp" mcp:"deny"`
	Discovery      SetDiscoveryConfig  `json:"discovery" mcp:"deny"`
	Hub            *HubOrigin          `json:"hub,omitempty" mcp:"deny"`
}

type SetDiscoveryConfig struct {
	URLs     []string `json:"urls"`
	Watchdog bool     `json:"watchdog"`
}

type HubOrigin struct {
	ID           string `json:"id,omitempty"`
	Version      int    `json:"version,omitempty"`
	Hash         string `json:"hash,omitempty"`
	AppliedAt    string `json:"applied_at,omitempty"`
	Vote         string `json:"vote,omitempty"`
	VotedAt      string `json:"voted_at,omitempty"`
	GroupID      string `json:"group_id,omitempty"`
	GroupVersion int    `json:"group_version,omitempty"`
	GroupVote    string `json:"group_vote,omitempty"`
	GroupVotedAt string `json:"group_voted_at,omitempty"`
}

type EscalateConfig struct {
	To             string `json:"to"`               // ID of next set to use after this set is detected as blocked for a destination
	RstThreshold   int    `json:"rst_threshold"`    // 0 -> 3
	RstWindowSec   int    `json:"rst_window_sec"`   // 0 -> 30
	TtlSec         int    `json:"ttl_sec"`          // 0 -> 3600
	StallThreshold int    `json:"stall_threshold"`  // 0 -> 3
	StallTimeoutMs int    `json:"stall_timeout_ms"` // 0 -> 3000
	DNSThreshold   int    `json:"dns_threshold"`    // 0 -> 2
}

const (
	DefaultEscalateRstThreshold   = 3
	DefaultEscalateRstWindowSec   = 30
	DefaultEscalateTTLSec         = 3600
	DefaultEscalateStallThreshold = 3
	DefaultEscalateStallTimeoutMs = 3000
	DefaultEscalateDNSThreshold   = 2
)

func (c *EscalateConfig) Active() bool {
	return c != nil && c.To != ""
}

func (c *EscalateConfig) ResolvedRstThreshold() int {
	if c == nil || c.RstThreshold <= 0 {
		return DefaultEscalateRstThreshold
	}
	return c.RstThreshold
}

func (c *EscalateConfig) ResolvedRstWindow() time.Duration {
	if c == nil || c.RstWindowSec <= 0 {
		return DefaultEscalateRstWindowSec * time.Second
	}
	return time.Duration(c.RstWindowSec) * time.Second
}

func (c *EscalateConfig) ResolvedTTL() time.Duration {
	if c == nil || c.TtlSec <= 0 {
		return DefaultEscalateTTLSec * time.Second
	}
	return time.Duration(c.TtlSec) * time.Second
}

func (c *EscalateConfig) ResolvedStallThreshold() int {
	if c == nil || c.StallThreshold <= 0 {
		return DefaultEscalateStallThreshold
	}
	return c.StallThreshold
}

func (c *EscalateConfig) ResolvedStallTimeout() time.Duration {
	if c == nil || c.StallTimeoutMs <= 0 {
		return DefaultEscalateStallTimeoutMs * time.Millisecond
	}
	return time.Duration(c.StallTimeoutMs) * time.Millisecond
}

func (c *EscalateConfig) ResolvedDNSThreshold() int {
	if c == nil || c.DNSThreshold <= 0 {
		return DefaultEscalateDNSThreshold
	}
	return c.DNSThreshold
}

type ComboFragConfig struct {
	FirstByteSplit     bool   `json:"first_byte_split"`
	ExtensionSplit     bool   `json:"extension_split"`
	LabelSplit         bool   `json:"label_split"`
	ShuffleMode        string `json:"shuffle_mode"` // "middle", "full", "reverse"
	FirstDelayMs       int    `json:"first_delay_ms"`
	FirstDelayMsMax    int    `json:"first_delay_ms_max"`
	JitterMaxUs        int    `json:"jitter_max_us"`
	JitterMaxUsMax     int    `json:"jitter_max_us_max"`
	DecoyEnabled       bool   `json:"decoy_enabled"`
	FakePerSegment     bool   `json:"fake_per_segment"`
	FakePerSegCount    int    `json:"fake_per_seg_count"`     // Number of fake packets per segment (default 1)
	FakePerSegCountMax int    `json:"fake_per_seg_count_max"` // Max for randomization (0 = use fixed)
}

type DisorderFragConfig struct {
	ShuffleMode        string `json:"shuffle_mode"` // "full", "reverse"
	MinJitterUs        int    `json:"min_jitter_us"`
	MaxJitterUs        int    `json:"max_jitter_us"`
	FakePerSegment     bool   `json:"fake_per_segment"`
	FakePerSegCount    int    `json:"fake_per_seg_count"`     // Number of fake packets per segment (default 1)
	FakePerSegCountMax int    `json:"fake_per_seg_count_max"` // Max for randomization (0 = use fixed)
	SplitPosition      int    `json:"split_position"`
}

// ResolveRange returns a random value between min and max (inclusive).
// If max <= min (or max is 0), returns min as a single fixed value.
func ResolveRange(min, max int) int {
	if max <= min {
		return min
	}
	span := max - min
	if span < 0 || span == math.MaxInt {
		return min
	}
	return min + rand.Intn(span+1)
}

// ResolveSeg2Delay is an alias for ResolveRange for backward compatibility.
func ResolveSeg2Delay(min, max int) int {
	return ResolveRange(min, max)
}

// ResolveStrategyPool picks a random strategy from the pool.
// If pool is empty, returns the fallback.
func ResolveStrategyPool(pool []string, fallback string) string {
	if len(pool) == 0 {
		return fallback
	}
	return pool[rand.Intn(len(pool))]
}

type DNSConfig struct {
	Enabled       bool                `json:"enabled"`
	TargetDNS     string              `json:"target_dns"`
	DoHURL        string              `json:"doh_url"`
	Upstreams     []string            `json:"upstreams,omitempty"`
	FragmentQuery bool                `json:"fragment_query"`
	FragmentOrder string              `json:"fragment_order"`
	Strict        bool                `json:"strict"`
	Pins          map[string][]string `json:"pins,omitempty"`
	StripECH      bool                `json:"strip_ech"`
	StripAAAA     bool                `json:"strip_aaaa"`
}

type DNSSystemConfig struct {
	TCPDisabled       bool     `json:"tcp_disabled"`
	TCPPort           int      `json:"tcp_port"`
	QueryTimeoutSec   int      `json:"query_timeout_sec"`
	TCPIdleSec        int      `json:"tcp_idle_sec"`
	TCPIOSec          int      `json:"tcp_io_sec"`
	TCPDialSec        int      `json:"tcp_dial_sec"`
	KeepIPv6Answers   bool     `json:"keep_ipv6_answers"`
	TrustedInterfaces []string `json:"trusted_interfaces"`
}

type DuplicateConfig struct {
	Enabled bool `json:"enabled"`
	Count   int  `json:"count"` // Number of packet copies to send (original is dropped)
}

type MSSClampConfig struct {
	Enabled bool `json:"enabled"`
	Size    int  `json:"size"` // MSS value in bytes (e.g., 88)
}

type SetDSCPConfig struct {
	Enabled bool `json:"enabled"`
	Value   int  `json:"value"`
}

type RoutingConfig struct {
	Enabled          bool                `json:"enabled"`
	Mode             string              `json:"mode"`
	EgressInterface  string              `json:"egress_interface"`
	EgressIP         string              `json:"egress_ip"`
	EgressGateway    string              `json:"egress_gateway"`
	Upstream         UpstreamProxyConfig `json:"upstream"`
	FWMark           uint32              `json:"fwmark" mcp:"deny"`
	Table            int                 `json:"table" mcp:"deny"`
	SourceInterfaces []string            `json:"source_interfaces"`
	IPTTLSeconds     int                 `json:"ip_ttl_seconds"`
	BlockAction      string              `json:"block_action"`
	RouterTraffic    string              `json:"router_traffic"`
	KillSwitch       bool                `json:"kill_switch"`
}

type UpstreamProxyConfig struct {
	Host      string `json:"host" mcp:"deny"`
	Port      int    `json:"port" mcp:"deny"`
	Username  string `json:"username,omitempty" mcp:"deny"`
	Password  string `json:"password,omitempty" mcp:"deny"`
	FailOpen  bool   `json:"fail_open"`
	UseDomain bool   `json:"use_domain"`
	UDP       bool   `json:"udp"`
}

type SetMSSClampEntry struct {
	SetID        string
	SetIdx       int
	Size         int
	IPv4         []string
	IPv6         []string
	Sources      []DeviceMatch
	ExcludedMACs []string
	Collected    bool
}
