package config

import (
	"net"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/geodat"
	"github.com/daniellavrushin/b4/log"
)

type Config struct {
	Version    int    `json:"version"`
	ConfigPath string `json:"-"`

	Queue  QueueConfig  `json:"queue"`
	System SystemConfig `json:"system"`
	Sets   []*SetConfig `json:"sets"`
	UI     UIConfig     `json:"ui"`

	tcpPortMap map[uint16]bool // pre-computed TCP port set for fast lookup in packet handler
	viewOf     *Config
	viewAt     *Config
	producers  map[string]string
}

var DefaultSetConfig = SetConfig{
	Id:      "",
	Name:    "",
	Enabled: true,

	UDP: UDPConfig{
		Mode:           "fake",
		FakeSeqLength:  6,
		FakeLen:        64,
		FakingStrategy: "none",
		DPortFilter:    "",
		FilterQUIC:     QUICFilterSNI,
		FilterSTUN:     true,
		ConnBytesLimit: 8,
		Seg2Delay:      0,
		FragmentOrder:  FragmentOrderStartFirst,
	},

	TCP: TCPConfig{
		WSSizeReuse:    WSSizeReuseConfig{MaxAgeSeconds: DefaultWSReuseMaxAgeSeconds},
		ConnBytesLimit: 19,
		Seg2Delay:      0,
		SynFake:        false,
		SynFakeLen:     0,
		SynTTL:         7,
		DPortFilter:    "",

		DropSACK: false,

		Win: WinConfig{
			Mode:   ConfigOff,
			Values: []int{0, 1460, 8192, 65535},
		},

		Desync: DesyncConfig{
			Mode:       ConfigOff,
			TTL:        7,
			Count:      3,
			PostDesync: false,
		},

		Incoming: IncomingConfig{
			Mode:      ConfigOff,
			Min:       14,
			Max:       14,
			FakeTTL:   7,
			FakeCount: 3,
			Strategy:  "badsum",
		},

		Duplicate: DuplicateConfig{
			Enabled: false,
			Count:   3,
		},

		IPBlockDetect: IPBlockDetectConfig{
			Action:              "block",
			Enabled:             false,
			RetransmitThreshold: 3,
			TimeoutMs:           3000,
			CacheBlockedIPs:     true,
			SynDetect:           true,
			SynThreshold:        DefaultIPBlockSynThreshold,
			HealDNS:             false,
			HealTTLSec:          DefaultIPBlockHealTTLSec,
		},

		RSTProtection: RSTProtectionConfig{
			Enabled:      false,
			TTLTolerance: 3,
		},
	},

	DNS: DNSConfig{
		Enabled:       false,
		FragmentQuery: false,
		FragmentOrder: FragmentOrderStartFirst,
		TargetDNS:     "",
		DoHURL:        "",
	},

	Routing: RoutingConfig{
		Enabled:          false,
		Mode:             RoutingModeInterface,
		EgressInterface:  "",
		Upstream:         UpstreamProxyConfig{UseDomain: true},
		FWMark:           0,
		Table:            0,
		SourceInterfaces: []string{},
		IPTTLSeconds:     3600,
		BlockAction:      BlockActionReject,
		RouterTraffic:    RouterTrafficAuto,
		KillSwitch:       false,
	},

	Fragmentation: FragmentationConfig{
		Strategy:             "combo", // "tcp", "ip", "tls", "oob", "none", "combo", "hybrid", "disorder",  "extsplit", "firstbyte"
		ReverseOrder:         true,
		StrategyPool:         []string{},
		MiddleSNI:            true,
		SNIPosition:          1,
		SNIPositionMax:       0,
		OOBPosition:          0,
		OOBPositionMax:       0,
		OOBChar:              'x',
		TLSRecordPosition:    0,
		TLSRecordPositionMax: 0,

		SeqOverlapBytes:   []byte{},
		SeqOverlapPattern: []string{},

		Combo: ComboFragConfig{
			FirstByteSplit:     true,
			ExtensionSplit:     true,
			ShuffleMode:        "full",
			FirstDelayMs:       30,
			JitterMaxUs:        1000,
			DecoyEnabled:       false,
			FakePerSegCount:    1,
			FakePerSegCountMax: 0,
		},

		Disorder: DisorderFragConfig{
			ShuffleMode:        "full",
			MinJitterUs:        1000,
			MaxJitterUs:        3000,
			FakePerSegCount:    1,
			FakePerSegCountMax: 0,
		},
	},

	Faking: FakingConfig{
		SNI:               true,
		TTL:               7,
		SNISeqLength:      1,
		SNIType:           FakePayloadDefault1,
		CustomPayload:     "",
		Strategy:          "pastseq",
		SeqOffset:         10000,
		PayloadFile:       "",
		PayloadDomain:     "",
		PayloadData:       []byte{},
		TLSMod:            []string{},
		TimestampDecrease: DefaultTimestampDecrease,
		TCPMD5:            false,

		SNIMutation: SNIMutationConfig{
			Mode:         ConfigOff, // "off", "random", "grease", "padding", "fakeext", "fakesni", "advanced"
			GreaseCount:  3,
			PaddingSize:  2048,
			FakeExtCount: 5,
			FakeSNIs:     []string{"ya.ru", "vk.com", "max.ru"},
		},
	},

	Targets: TargetsConfig{
		SNIDomains:        []string{},
		IPs:               []string{},
		GeoSiteCategories: []string{},
		GeoIpCategories:   []string{},
		ASNs:              []string{},
		SourceDevices:     []string{},
		SourceIPs:         []string{},
	},

	Escalate: EscalateConfig{
		To:             "",
		RstThreshold:   DefaultEscalateRstThreshold,
		RstWindowSec:   DefaultEscalateRstWindowSec,
		TtlSec:         DefaultEscalateTTLSec,
		StallThreshold: DefaultEscalateStallThreshold,
		StallTimeoutMs: DefaultEscalateStallTimeoutMs,
		DNSThreshold:   DefaultEscalateDNSThreshold,
	},

	Discovery: SetDiscoveryConfig{
		URLs: []string{},
	},
}

var DefaultConfig = Config{
	Version:    MinSupportedVersion,
	ConfigPath: "",

	Queue: QueueConfig{
		StartNum:          537,
		Mark:              1 << 15,
		Threads:           4,
		IPv4Enabled:       true,
		IPv6Enabled:       false,
		TCPConnBytesLimit: 19,
		UDPConnBytesLimit: 8,
		Interfaces:        []string{},
		Devices: DevicesConfig{
			Enabled:      false,
			VendorLookup: false,
			WhiteIsBlack: false,
			Devices:      []Device{},
		},
		MSSClamp: MSSClampConfig{
			Enabled: false,
			Size:    88,
		},
	},

	Sets: []*SetConfig{},

	System: SystemConfig{
		Geo: geodat.GeoDatConfig{
			GeoSitePath: "",
			GeoIpPath:   "",
			GeoSiteURL:  "",
			GeoIpURL:    "",
		},

		Tables: TablesConfig{
			MonitorInterval: 10,
			SkipSetup:       false,
			Engine:          "",
			Masquerade: MasqueradeConfig{
				Enabled:    false,
				Interfaces: []string{},
			},
			DSCP: DSCPConfig{
				Enabled:    false,
				Value:      0,
				Interfaces: []string{},
			},
		},

		WebServer: WebServerConfig{
			Port:        7000,
			BindAddress: "0.0.0.0",
			Language:    "en",
			MCP:         MCPConfig{Enabled: false, AllowWrites: false},
			IsEnabled:   true,
		},

		Socks5: Socks5Config{
			Enabled:        false,
			Port:           1080,
			BindAddress:    "0.0.0.0",
			UDPTimeout:     300,
			UDPReadTimeout: 5,
		},

		MTProto: MTProtoConfig{
			Enabled:           false,
			Port:              3128,
			BindAddress:       "0.0.0.0",
			FakeSNI:           TGFakeSNI,
			UpstreamMode:      "auto",
			CFProxyEnabled:    true,
			CFProxyURL:        TGCFProxyURL,
			DCFallbackEnabled: true,
			DCFallbackURL:     TGDCFallbackURL,
		},

		Logging: Logging{
			Level:      log.LevelInfo,
			Instaflush: true,
			Syslog:     false,
			Directory:  "/var/log/b4",
		},

		Checker: DiscoveryConfig{
			DiscoveryTimeoutSec: 5,
			ConfigPropagateMs:   1500,
			ValidationTries:     1,
			Watchdog: WatchdogConfig{
				Enabled:             false,
				Domains:             []string{},
				IntervalSec:         300,
				FailureInterval:     60,
				Cooldown:            900,
				TimeoutSec:          15,
				MaxRetries:          3,
				HealValidationTries: 3,
				VerifyTries:         2,
			},
		},
		API: ApiConfig{
			IPInfoToken: "",
		},

		DDNS: DDNSConfig{
			Provider: DDNSProviderDuckDNS,
		},

		AI: AIConfig{
			Enabled:     false,
			Provider:    "",
			Model:       "",
			Endpoint:    "",
			APIKeyRef:   "",
			MaxTokens:   4096,
			Temperature: 0.2,
			TimeoutSec:  120,
		},

		DNS: DNSSystemConfig{
			TCPPort:           DefaultDNSTCPPort,
			QueryTimeoutSec:   DefaultDNSQueryTimeoutSec,
			TCPIdleSec:        DefaultDNSTCPIdleSec,
			TCPIOSec:          DefaultDNSTCPIOSec,
			TCPDialSec:        DefaultDNSTCPDialSec,
			TrustedInterfaces: []string{},
		},

		IPHealth: IPHealthConfig{
			RetestIntervalSec: DefaultIPHealthRetestSec,
			BanTTLSec:         DefaultIPBanTTLSec,
			RepeatBanTTLSec:   DefaultIPRepeatBanTTLSec,
		},

		Timezone:    "",
		MemoryLimit: "",
	},
}

func NewSetConfig() SetConfig {
	cfg := DefaultSetConfig

	cfg.TCP.Win.Values = append(make([]int, 0), DefaultSetConfig.TCP.Win.Values...)
	cfg.Faking.SNIMutation.FakeSNIs = append(make([]string, 0), DefaultSetConfig.Faking.SNIMutation.FakeSNIs...)
	cfg.Targets.SNIDomains = append(make([]string, 0), DefaultSetConfig.Targets.SNIDomains...)
	cfg.Targets.IPs = append(make([]string, 0), DefaultSetConfig.Targets.IPs...)
	cfg.Targets.GeoSiteCategories = append(make([]string, 0), DefaultSetConfig.Targets.GeoSiteCategories...)
	cfg.Targets.GeoIpCategories = append(make([]string, 0), DefaultSetConfig.Targets.GeoIpCategories...)
	cfg.Targets.ASNs = append(make([]string, 0), DefaultSetConfig.Targets.ASNs...)
	cfg.Targets.SourceIPs = append(make([]string, 0), DefaultSetConfig.Targets.SourceIPs...)
	cfg.Targets.SourceDevices = append(make([]string, 0), DefaultSetConfig.Targets.SourceDevices...)
	cfg.Fragmentation.SeqOverlapPattern = append(make([]string, 0), DefaultSetConfig.Fragmentation.SeqOverlapPattern...)
	cfg.Fragmentation.StrategyPool = append(make([]string, 0), DefaultSetConfig.Fragmentation.StrategyPool...)
	cfg.Faking.TLSMod = append(make([]string, 0), DefaultSetConfig.Faking.TLSMod...)
	cfg.Routing.SourceInterfaces = append(make([]string, 0), DefaultSetConfig.Routing.SourceInterfaces...)
	cfg.Discovery.URLs = append(make([]string, 0), DefaultSetConfig.Discovery.URLs...)

	return cfg
}

func NewConfig() Config {
	cfg := DefaultConfig

	cfg.Sets = []*SetConfig{}

	return cfg
}

const (
	hostIPv6ProbeTTL       = 30 * time.Second
	ipv6BypassWarnCooldown = time.Minute
)

var (
	ipv6Now       = time.Now
	hostIPv6Probe = probeGlobalIPv6

	hostIPv6Mu      sync.Mutex
	hostIPv6Known   bool
	hostIPv6Present bool
	hostIPv6At      time.Time

	ipv6BypassMu     sync.Mutex
	ipv6BypassWarned bool
	ipv6BypassCause  string
	ipv6BypassAt     time.Time
)

func isGlobalRoutableIPv6(ip net.IP) bool {
	if ip == nil || ip.To4() != nil || !ip.IsGlobalUnicast() {
		return false
	}
	v6 := ip.To16()
	return v6 != nil && v6[0]&0xfe != 0xfc
}

func probeGlobalIPv6() bool {
	ifaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			if !isGlobalRoutableIPv6(ipNet.IP) {
				continue
			}
			return true
		}
	}
	return false
}

func HostHasGlobalIPv6() bool {
	hostIPv6Mu.Lock()
	defer hostIPv6Mu.Unlock()

	now := ipv6Now()
	if hostIPv6Known && now.Sub(hostIPv6At) < hostIPv6ProbeTTL {
		return hostIPv6Present
	}
	hostIPv6Present = hostIPv6Probe()
	hostIPv6Known = true
	hostIPv6At = now
	return hostIPv6Present
}

func IPv6BypassCause(c *Config) string {
	cause := ""
	switch {
	case c == nil:
		return ""
	case !c.Queue.IPv6Enabled:
		cause = IPv6BypassOff
	case c.IPv6CaptureFailed():
		cause = IPv6BypassUncaptured
	}
	if cause == "" || !HostHasGlobalIPv6() {
		return ""
	}
	return cause
}

func IPv6BypassesSets(c *Config) bool {
	return IPv6BypassCause(c) != ""
}

func WarnIPv6Bypass(c *Config) bool {
	cause := IPv6BypassCause(c)
	if cause == "" {
		ipv6BypassMu.Lock()
		ipv6BypassWarned = false
		ipv6BypassMu.Unlock()
		return false
	}

	ipv6BypassMu.Lock()
	now := ipv6Now()
	if ipv6BypassWarned && ipv6BypassCause == cause && now.Sub(ipv6BypassAt) < ipv6BypassWarnCooldown {
		ipv6BypassMu.Unlock()
		return false
	}
	ipv6BypassWarned = true
	ipv6BypassCause = cause
	ipv6BypassAt = now
	ipv6BypassMu.Unlock()

	if cause == IPv6BypassUncaptured {
		log.Warnf("This host has a working global IPv6 address but the firewall rules b4 has in place do not cover IPv6, so every site your sets match stays reachable over IPv6 and bypasses the set entirely. ip6tables is missing or lacks NFQUEUE or connbytes support. Install what is missing and restart the service.")
		return true
	}
	log.Warnf("This host has a working global IPv6 address but b4 is processing IPv4 only, so every site your sets match stays reachable over IPv6 and bypasses the set entirely. Enable IPv6 support in Settings and restart the service.")
	return true
}
