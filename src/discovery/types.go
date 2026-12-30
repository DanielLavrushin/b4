package discovery

import (
	"context"
	"crypto/tls"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns/endpoint"
	"github.com/daniellavrushin/b4/nfq"
)

type CheckStatus string

const (
	CheckStatusPending  CheckStatus = "pending"
	CheckStatusRunning  CheckStatus = "running"
	CheckStatusComplete CheckStatus = "complete"
	CheckStatusFailed   CheckStatus = "failed"
	CheckStatusCanceled CheckStatus = "canceled"
)

type DiscoveryPhase string

const (
	PhaseBaseline    DiscoveryPhase = "baseline"
	PhaseStrategy    DiscoveryPhase = "strategy_detection"
	PhaseOptimize    DiscoveryPhase = "optimization"
	PhaseCombination DiscoveryPhase = "combination"
	PhaseDNS         DiscoveryPhase = "dns_detection"
	PhaseCached      DiscoveryPhase = "cached"
	PhaseConfirm     DiscoveryPhase = "confirmation"
	PhaseHosts       DiscoveryPhase = "page_hosts"
)

type StrategyFamily string

const (
	FamilyNone        StrategyFamily = "none"
	FamilyTCPFrag     StrategyFamily = "tcp_frag"
	FamilyTLSRec      StrategyFamily = "tls_record"
	FamilyOOB         StrategyFamily = "oob"
	FamilyIPFrag      StrategyFamily = "ip_frag"
	FamilyFakeSNI     StrategyFamily = "fake_sni"
	FamilySACK        StrategyFamily = "sack"
	FamilySynFake     StrategyFamily = "syn_fake"
	FamilyDesync      StrategyFamily = "desync"
	FamilyWindow      StrategyFamily = "window"
	FamilyDelay       StrategyFamily = "delay"
	FamilyMutation    StrategyFamily = "mutation"
	FamilyDisorder    StrategyFamily = "disorder"
	FamilyOverlap     StrategyFamily = "overlap"
	FamilyExtSplit    StrategyFamily = "extsplit"
	FamilyFirstByte   StrategyFamily = "firstbyte"
	FamilyCombo       StrategyFamily = "combo"
	FamilyHybrid      StrategyFamily = "hybrid"
	FamilyIncoming    StrategyFamily = "incoming"
	FamilyTCPMD5      StrategyFamily = "tcpmd5"
	FamilyAltAddress  StrategyFamily = "alt_address"
	FamilyDNSRedirect StrategyFamily = "dns_redirect"
	FamilyECHStrip    StrategyFamily = "ech_strip"
	FamilyCommunity   StrategyFamily = "community"
	FamilyCurrent     StrategyFamily = "current"
	FamilySet         StrategyFamily = "set"
)

type Outcome string

const (
	OutcomeFound              Outcome = "found"
	OutcomeWorksWithoutBypass Outcome = "works_without_bypass"
	OutcomeAddressBlocked     Outcome = "address_blocked"
	OutcomeGatewayIntercepted Outcome = "gateway_intercepted"
	OutcomeUnresolved         Outcome = "unresolved"
	OutcomeBadLink            Outcome = "bad_link"
	OutcomeNotFound           Outcome = "not_found"
)

type SetVerdictStatus string

const (
	SetVerdictCovered      SetVerdictStatus = "covered"
	SetVerdictCurrentWorks SetVerdictStatus = "current_works"
	SetVerdictPartial      SetVerdictStatus = "partial"
	SetVerdictNotNeeded    SetVerdictStatus = "not_needed"
	SetVerdictNone         SetVerdictStatus = "none"
	SetVerdictIncomplete   SetVerdictStatus = "incomplete"
)

type SetVerdict struct {
	Status       SetVerdictStatus  `json:"status"`
	WinnerPreset string            `json:"winner_preset,omitempty"`
	Family       StrategyFamily    `json:"family,omitempty"`
	Set          *config.SetConfig `json:"set,omitempty"`
	Covered      []string          `json:"covered,omitempty"`
	Uncovered    []string          `json:"uncovered,omitempty"`
	Unresolved   []string          `json:"unresolved,omitempty"`
	BadLinks     []string          `json:"bad_links,omitempty"`
	NoBypass     []string          `json:"no_bypass,omitempty"`
	Confirmed    bool              `json:"confirmed,omitempty"`
}

const (
	SourceWeb      = "web"
	SourceWatchdog = "watchdog"
	SourceMCP      = "mcp"
)

type CheckResult struct {
	ContentSize int64             `json:"content_size,omitempty"`
	Domain      string            `json:"domain"`
	Status      CheckStatus       `json:"status"`
	Duration    time.Duration     `json:"duration"`
	Speed       float64           `json:"speed"`
	BytesRead   int64             `json:"bytes_read"`
	Error       string            `json:"error,omitempty"`
	Timestamp   time.Time         `json:"timestamp"`
	StatusCode  int               `json:"status_code"`
	FinalHost   string            `json:"final_host,omitempty"`
	UsedIP      string            `json:"used_ip,omitempty"`
	Set         *config.SetConfig `json:"set"`
	dialedIP    string
	triedIPs    []string
	loadedIPs   []string
	lookup      nameLookup
	lookupHost  string
	untried     bool
	cutShort    bool
	finalHTTPS  bool
	firstTLS    *tls.ConnectionState
}

type nameLookup int

const (
	lookupOK nameLookup = iota
	lookupNotFound
	lookupFailed
)

type DomainInput struct {
	Domain     string `json:"domain"`
	CheckURL   string `json:"check_url"`
	plainTLS   bool
	smallHello bool
}

type CheckSuite struct {
	Id                     string                            `json:"id"`
	Status                 CheckStatus                       `json:"status"`
	StartTime              time.Time                         `json:"start_time"`
	EndTime                time.Time                         `json:"end_time"`
	TotalChecks            int                               `json:"total_checks"`
	CompletedChecks        int                               `json:"completed_checks"`
	SuccessfulChecks       int                               `json:"successful_checks"`
	FailedChecks           int                               `json:"failed_checks"`
	SkippedChecks          int                               `json:"skipped_checks,omitempty"`
	DomainDiscoveryResults map[string]*DomainDiscoveryResult `json:"domain_discovery_results,omitempty"`
	StrategyGroups         []StrategyGroup                   `json:"strategy_groups,omitempty"`
	CheckURL               string                            `json:"check_url"`
	Domain                 string                            `json:"domain"`
	Domains                []DomainInput                     `json:"domains,omitempty"`
	CurrentDomain          string                            `json:"current_domain,omitempty"`
	CurrentPhase           DiscoveryPhase                    `json:"current_phase,omitempty"`
	Source                 string                            `json:"source,omitempty"`
	Note                   string                            `json:"note,omitempty"`
	SetId                  string                            `json:"set_id,omitempty"`
	DSCP                   *int                              `json:"dscp,omitempty"`
	DSCPIPVersion          string                            `json:"dscp_ip_version,omitempty"`
	DSCPPath               *config.DSCPPath                  `json:"dscp_path,omitempty"`
	SetVerdict             *SetVerdict                       `json:"set_verdict,omitempty"`
	StoppedEarly           bool                              `json:"stopped_early,omitempty"`
	StoppedPhase           DiscoveryPhase                    `json:"stopped_phase,omitempty"`
	StoppedCovered         bool                              `json:"stopped_covered,omitempty"`
	RulesChanged           bool                              `json:"rules_changed,omitempty"`
	HostsTotal             int                               `json:"hosts_total,omitempty"`
	HostsDone              int                               `json:"hosts_done,omitempty"`
	HostsSkipped           bool                              `json:"hosts_skipped,omitempty"`
	mu                     sync.RWMutex                      `json:"-"`
	cancel                 chan struct{}                     `json:"-"`
	finish                 chan struct{}                     `json:"-"`
	hostsStop              chan struct{}                     `json:"-"`
}

type DomainPresetResult struct {
	PresetName   string            `json:"preset_name"`
	Family       StrategyFamily    `json:"family,omitempty"`
	Phase        DiscoveryPhase    `json:"phase,omitempty"`
	Priority     int               `json:"priority,omitempty"`
	Status       CheckStatus       `json:"status"`
	Duration     time.Duration     `json:"duration"`
	Speed        float64           `json:"speed"`
	BytesRead    int64             `json:"bytes_read"`
	Error        string            `json:"error,omitempty"`
	StatusCode   int               `json:"status_code"`
	Confirmed    int               `json:"confirmed,omitempty"`
	ConfirmTries int               `json:"confirm_tries,omitempty"`
	Set          *config.SetConfig `json:"set,omitempty"`
	cutShort     bool
	usedIP       string
}

type StrategyGroup struct {
	WinnerPreset string            `json:"winner_preset"`
	Family       StrategyFamily    `json:"family"`
	Domains      []string          `json:"domains"`
	Set          *config.SetConfig `json:"set,omitempty"`
	MedianSpeed  float64           `json:"median_speed,omitempty"`
	Alternates   []string          `json:"alternates,omitempty"`
}

type DomainDiscoveryResult struct {
	Domain        string                         `json:"domain"`
	Url           string                         `json:"url"`
	BestPreset    string                         `json:"best_preset"`
	BestSpeed     float64                        `json:"best_speed"`
	BestSuccess   bool                           `json:"best_success"`
	Results       map[string]*DomainPresetResult `json:"results"`
	BaselineSpeed float64                        `json:"baseline_speed,omitempty"`
	BaselineWorks bool                           `json:"baseline_works,omitempty"`
	Confirmed     int                            `json:"confirmed,omitempty"`
	ConfirmTries  int                            `json:"confirm_tries,omitempty"`
	FinalHost     string                         `json:"final_host,omitempty"`
	DNSResult     *DNSDiscoveryResult            `json:"dns_result,omitempty"`
	PageHosts     *HostCheck                     `json:"page_hosts,omitempty"`
	Unresolved    bool                           `json:"unresolved,omitempty"`
	MissingFamily string                         `json:"missing_family,omitempty"`
	LinkStatus    int                            `json:"link_status,omitempty"`
	Outcome       Outcome                        `json:"outcome,omitempty"`
	Unconfirmed   bool                           `json:"unconfirmed,omitempty"`
	ECHCoverName  string                         `json:"ech_cover_name,omitempty"`
	ECHOnlyBlock  bool                           `json:"ech_only_block,omitempty"`
	Alternates    []string                       `json:"alternates,omitempty"`
	Addresses     []ProbeAddress                 `json:"addresses,omitempty"`
}

type ProbeAddress struct {
	IP     string `json:"ip"`
	Loaded bool   `json:"loaded,omitempty"`
}

func (dr *DomainDiscoveryResult) noteAddresses(result CheckResult) {
	if result.untried {
		return
	}
	for _, ip := range append(slices.Clone(result.triedIPs), result.UsedIP) {
		if ip == "" {
			continue
		}
		loaded := (ip == result.UsedIP && result.Status == CheckStatusComplete) || slices.Contains(result.loadedIPs, ip)
		i := slices.IndexFunc(dr.Addresses, func(a ProbeAddress) bool { return a.IP == ip })
		if i < 0 {
			dr.Addresses = append(dr.Addresses, ProbeAddress{IP: ip, Loaded: loaded})
			continue
		}
		dr.Addresses[i].Loaded = dr.Addresses[i].Loaded || loaded
	}
}

func (r *CheckResult) carryAddresses(prev CheckResult) {
	r.triedIPs = append(append(slices.Clone(prev.triedIPs), prev.UsedIP), r.triedIPs...)
	r.loadedIPs = append(slices.Clone(prev.loadedIPs), r.loadedIPs...)
	if prev.Status == CheckStatusComplete && prev.UsedIP != "" {
		r.loadedIPs = append(r.loadedIPs, prev.UsedIP)
	}
}

func (dr *DomainDiscoveryResult) refreshOutcome(finished bool) {
	switch {
	case dr.Unresolved:
		dr.Outcome = OutcomeUnresolved
	case dr.LinkStatus != 0:
		dr.Outcome = OutcomeBadLink
	case dr.BaselineWorks:
		dr.Outcome = OutcomeWorksWithoutBypass
	case dr.BestSuccess && dr.BestPreset != "" && dr.BestPreset != presetNoBypass:
		dr.Outcome = OutcomeFound
	case dr.DNSResult.gatewayIntercepted():
		dr.Outcome = OutcomeGatewayIntercepted
	case dr.DNSResult.addressBlocked():
		dr.Outcome = OutcomeAddressBlocked
	case finished:
		dr.Outcome = OutcomeNotFound
	default:
		dr.Outcome = ""
	}
	dr.Unconfirmed = dr.Outcome == OutcomeFound && (dr.ConfirmTries == 0 || dr.Confirmed < dr.ConfirmTries)
}

type ConfigPreset struct {
	Name         string           `json:"name"`
	Description  string           `json:"description"`
	Family       StrategyFamily   `json:"family"`
	Phase        DiscoveryPhase   `json:"phase"`
	Config       config.SetConfig `json:"config"`
	Priority     int              `json:"priority"`
	FixedPayload bool             `json:"-"`
	Domains      []string         `json:"domains,omitempty"`
}

func (p ConfigPreset) covers(domain string) bool {
	if len(p.Domains) == 0 {
		return true
	}
	for _, d := range p.Domains {
		if strings.EqualFold(d, domain) {
			return true
		}
	}
	return false
}

type DNSProbeResult struct {
	Server     string        `json:"server"`
	Fragmented bool          `json:"fragmented"`
	ResolvedIP string        `json:"resolved_ip"`
	ExpectedIP string        `json:"expected_ip"`
	IsPoisoned bool          `json:"is_poisoned"`
	Works      bool          `json:"works"`
	Latency    time.Duration `json:"latency"`
}

type DNSDiscoveryResult struct {
	IsPoisoned       bool             `json:"is_poisoned"`
	TransportBlocked bool             `json:"transport_blocked,omitempty"`
	ExpectedIPs      []string         `json:"expected_ips,omitempty"`
	BestServer       string           `json:"best_server,omitempty"`
	BestDoHURL       string           `json:"best_doh_url,omitempty"`
	NeedsFragment    bool             `json:"needs_fragment"`
	ReferenceServes  bool             `json:"reference_serves,omitempty"`
	SystemServes     bool             `json:"system_serves,omitempty"`
	ProbeResults     []DNSProbeResult `json:"probe_results,omitempty"`
	AlternativeIPs   []string         `json:"alternative_ips,omitempty"`
	GatewayIPs       []string         `json:"gateway_ips,omitempty"`
	AltScan          *AltScanSummary  `json:"alt_scan,omitempty"`
	NXDomain         bool             `json:"nxdomain,omitempty"`
	NoAddressFamily  string           `json:"no_address_family,omitempty"`
	Reference        string           `json:"reference,omitempty"`
	ReferenceError   string           `json:"reference_error,omitempty"`
	Pinned           bool             `json:"pinned,omitempty"`
	ForgeableAnswer  bool             `json:"forgeable_answer,omitempty"`

	Unverified               bool `json:"unverified,omitempty"`
	SystemServesWithStrategy bool `json:"system_serves_with_strategy,omitempty"`

	referenceIPs     []string
	referenceTrusted bool
	setPinned        bool
	systemIPs        []string
	referencePinned  bool
	settledWith      string
	settledPins      []string
}

func (r *DNSDiscoveryResult) noAddress() bool {
	return r != nil && len(r.ExpectedIPs) == 0 && len(r.AlternativeIPs) == 0 && len(r.GatewayIPs) == 0
}

func (r *DNSDiscoveryResult) addressBlocked() bool {
	return r != nil && r.TransportBlocked && len(r.AlternativeIPs) == 0
}

func (r *DNSDiscoveryResult) gatewayIntercepted() bool {
	return r != nil && len(r.GatewayIPs) > 0 && len(r.ExpectedIPs) == 0 && len(r.AlternativeIPs) == 0
}

func (r *DNSDiscoveryResult) isGateway(ip string) bool {
	return r != nil && containsString(r.GatewayIPs, ip)
}

type PayloadTestResult struct {
	Speed   float64 `json:"speed"`
	Payload int     `json:"payload"`
	Works   bool    `json:"works"`
}

type DiscoverySuite struct {
	*CheckSuite
	optimalTTL uint8
	ttlProbed  bool

	ctx       context.Context
	ctxCancel context.CancelFunc

	pool          *nfq.Pool
	cfg           *config.Config
	domainResults map[string]*DomainDiscoveryResult

	workingPayloads []PayloadTestResult
	bestPayload     int
	bestPayloadFile string

	customPayloads []CustomPayload

	dnsResults      map[string]*DNSDiscoveryResult
	discoveredDNS   config.DNSConfig
	skipDNS         bool
	skipCache       bool
	validationTries int
	tlsVersion      string // "auto", "tls12", "tls13"
	ipVersion       string // "auto", "ipv4", "ipv6"
	flowMark        uint
	carrier         bool
	carrierSeeds    map[string][]string

	trusted           endpoint.Endpoint
	dnsServerOverride string
	runPins           map[string][]string
	givenPins         map[string][]string
	setPins           map[string][]string

	discoveryCache *DiscoveryCache
	cachedPresets  []ConfigPreset
	plainSets      map[string]*config.SetConfig
	hubPresets     []ConfigPreset
	hubPresetsFn   func() []ConfigPreset
	triedSets      []triedSet
	setPresets     []ConfigPreset
	keepPreset     func(ConfigPreset) bool

	setStrategy     *config.SetConfig
	stopWhenCovered bool
	coverTried      map[string]bool
	coverChecking   bool
	coverFailures   int
	jointTried      map[string]bool
	coverWinner     string
	coverStop       coverStopReason
	jointConfirmed  map[string]bool
	jointConfirmFn  func(presetName string, domains []string) (map[string]int, bool)
	dnsSettleFn     func(presetName string, set *config.SetConfig, inputs []DomainInput, addrs map[string][]string) (map[string]bool, bool)
	setVerdict      *SetVerdict

	hostProbeFn  func(ctx context.Context, rawURL, origin string, with bool) hostProbe
	hostConfigFn func(cfg *config.Config) error

	echMu sync.Mutex
	ech   map[string]echKey
}

type CustomPayload struct {
	Name     string `json:"name"`
	Filepath string `json:"filepath"`
	Data     []byte `json:"-"`
}
