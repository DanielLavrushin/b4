package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/daniellavrushin/b4/geodat"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/netif"
	"github.com/daniellavrushin/b4/tlsgen"
)

func (c *Config) FileBytes() ([]byte, error) {
	return MarshalSparse(stripCLIOverrides(c))
}

func (c *Config) SaveToFile(path string) error {
	if path == "" {
		log.Tracef("config path is not defined")
		return nil
	}

	c.Version = CurrentConfigVersion

	data, err := c.FileBytes()
	if err != nil {
		return log.Errorf("failed to marshal config: %v", err)
	}

	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return log.Errorf("failed to create config directory: %v", err)
		}
	}

	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, data) {
		warnRestrictFailure(path, restrictFileMode(path))
		return nil
	}

	if err := writeFileAtomic(path, data, ConfigFileMode); err != nil {
		return log.Errorf("failed to write config file: %v", err)
	}
	warnRestrictFailure(path, restrictFileMode(path))
	return nil
}

func (c *Config) LoadFromFile(path string) error {
	if path == "" {
		log.Tracef("config path is not defined")
		return nil
	}

	info, err := os.Stat(path)
	if err != nil {
		return log.Errorf("failed to stat config file: %v", err)
	}

	if info.IsDir() {
		return log.Errorf("config path is a directory, not a file: %s", path)
	}

	restrictConfigFiles(path)

	data, err := os.ReadFile(path)
	if err != nil {
		return log.Errorf("failed to read config file: %v", err)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return log.Errorf("failed to parse config file: %v", err)
	}

	rawSets := raw["sets"]
	delete(raw, "sets")

	withoutSets, _ := json.Marshal(raw)
	if err := json.Unmarshal(withoutSets, c); err != nil {
		return log.Errorf("failed to parse config file: %v", err)
	}

	if rawSets != nil {
		var setArray []json.RawMessage
		if err := json.Unmarshal(rawSets, &setArray); err != nil {
			return log.Errorf("failed to parse sets: %v", err)
		}
		c.Sets = make([]*SetConfig, 0, len(setArray))
		for _, rawSet := range setArray {
			set := NewSetConfig()
			if err := json.Unmarshal(rawSet, &set); err != nil {
				return log.Errorf("failed to parse set: %v", err)
			}
			c.Sets = append(c.Sets, &set)
		}
	}

	return nil
}

func (cfg *Config) ApplyLogLevel(level string) {
	switch level {
	case "debug":
		cfg.System.Logging.Level = log.LevelDebug
	case "trace":
		cfg.System.Logging.Level = log.LevelTrace
	case "info":
		cfg.System.Logging.Level = log.LevelInfo
	case "error":
		cfg.System.Logging.Level = log.LevelError
	case "silent":
		cfg.System.Logging.Level = -1
	default:
		cfg.System.Logging.Level = log.LevelInfo
	}
}

// SelfDialMark is the SO_MARK b4 puts on connections it opens itself. It is not
// the queue mark: that one also means "already handled by the engine", so a
// self-dial carrying it skipped b4's own DPI bypass and went out unprotected.
// Kept in sync with tables.SelfDialMark, which is the only thing that returns on
// it.
func (c *Config) SelfDialMark() uint32 {
	return SelfDialMark
}

func (c *Config) MainInjectedMark() uint {
	if c.Queue.Mark == 0 {
		return DefaultConfig.Queue.Mark
	}
	return c.Queue.Mark
}

func (c *Config) QueueRouteBits() uint32 {
	if c == nil {
		return 0
	}
	return uint32(c.MainInjectedMark()) & PerSetRouteMarkBits
}

func (c *Config) RoutingMarkPin(set *SetConfig) uint32 {
	pin := set.Routing.FWMark
	if c == nil || pin == 0 || pin == TelegramBridgeMark {
		return pin
	}
	if c.RouteMarkReserved(pin) {
		return 0
	}
	return pin
}

func (c *Config) RouteMarkReserved(mark uint32) bool {
	if c == nil || mark == 0 {
		return false
	}
	for _, own := range []uint32{
		c.QueueRouteBits(),
		uint32(c.DiscoveryFlowMark()) & PerSetRouteMarkBits,
		uint32(c.DiscoveryInjectedMark()) & PerSetRouteMarkBits,
	} {
		if own != 0 && mark == own {
			return true
		}
	}
	return false
}

func (c *Config) DiscoveryFlowMark() uint {
	if c.System.Checker.DiscoveryFlowMark != 0 {
		return c.System.Checker.DiscoveryFlowMark
	}
	return c.MainInjectedMark() + 1
}

func (c *Config) DiscoveryInjectedMark() uint {
	if c.System.Checker.DiscoveryInjectedMark != 0 {
		return c.System.Checker.DiscoveryInjectedMark
	}
	return c.MainInjectedMark() + 2
}

func (c *Config) LogString() string {
	return ""
}

func (c *Config) LoadTargets() ([]*SetConfig, int, int, []error) {
	var siteCategories, ipCategories []string
	for _, set := range c.Sets {
		if !set.Enabled {
			continue
		}
		siteCategories = append(siteCategories, set.Targets.GeoSiteCategories...)
		ipCategories = append(ipCategories, set.Targets.GeoIpCategories...)
	}

	var warnings []error
	geositeDomains := map[string][]string{}
	if len(siteCategories) > 0 && c.System.Geo.GeoSitePath != "" {
		found, err := geodat.LoadDomainsByCategory(c.System.Geo.GeoSitePath, siteCategories)
		geositeDomains = found
		if err != nil {
			warnings = append(warnings, c.geoLoadWarning("GeoSite", err, found, func(set *SetConfig) []string {
				return set.Targets.GeoSiteCategories
			}))
		}
	}
	geoipIPs := map[string][]string{}
	if len(ipCategories) > 0 && c.System.Geo.GeoIpPath != "" {
		found, err := geodat.LoadIpsByCategory(c.System.Geo.GeoIpPath, ipCategories)
		geoipIPs = found
		if err != nil {
			warnings = append(warnings, c.geoLoadWarning("GeoIP", err, found, func(set *SetConfig) []string {
				return set.Targets.GeoIpCategories
			}))
		}
	}

	result := make([]*SetConfig, 0, len(c.Sets))
	totalDomains := 0
	totalIps := 0
	for _, set := range c.Sets {
		if !set.Enabled {
			continue
		}
		domains, ips, _ := c.GetTargetsForSetWithCache(set, geositeDomains, geoipIPs)
		totalDomains += len(domains)
		totalIps += len(ips)
		result = append(result, set)
	}

	return result, totalDomains, totalIps, warnings
}

func (c *Config) geoLoadWarning(kind string, err error, found map[string][]string, categories func(*SetConfig) []string) error {
	var unread, sets []string
	seen := map[string]bool{}
	for _, set := range c.Sets {
		if !set.Enabled {
			continue
		}
		affected := false
		for _, category := range categories(set) {
			if _, ok := found[category]; ok {
				continue
			}
			affected = true
			if !seen[category] {
				seen[category] = true
				unread = append(unread, category)
			}
		}
		if affected {
			sets = append(sets, "'"+set.Name+"'")
		}
	}
	if len(unread) == 0 {
		return fmt.Errorf("%s database could not be read completely: %w", kind, err)
	}
	return fmt.Errorf("%s categories %s could not be read (%w); sets %s run without them and match only their other targets until the file is replaced",
		kind, strings.Join(unread, ", "), err, strings.Join(sets, ", "))
}

func (c *Config) GetTargetsForSet(set *SetConfig) ([]string, []string, error) {
	var errs []error
	geositeDomains := map[string][]string{}
	if len(set.Targets.GeoSiteCategories) > 0 && c.System.Geo.GeoSitePath != "" {
		found, err := geodat.LoadDomainsByCategory(c.System.Geo.GeoSitePath, set.Targets.GeoSiteCategories)
		geositeDomains = found
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to load geosite domains for set '%s': %w", set.Name, err))
		}
	}
	geoipIPs := map[string][]string{}
	if len(set.Targets.GeoIpCategories) > 0 && c.System.Geo.GeoIpPath != "" {
		found, err := geodat.LoadIpsByCategory(c.System.Geo.GeoIpPath, set.Targets.GeoIpCategories)
		geoipIPs = found
		if err != nil {
			errs = append(errs, fmt.Errorf("failed to load geoip for set '%s': %w", set.Name, err))
		}
	}
	domains, ips, _ := c.GetTargetsForSetWithCache(set, geositeDomains, geoipIPs)
	return domains, ips, errors.Join(errs...)
}

func (c *Config) GetTargetsForSetWithCache(set *SetConfig, geositeDomains, geoipIPs map[string][]string) ([]string, []string, error) {
	domains := []string{}
	ips := []string{}

	if len(set.Targets.GeoSiteCategories) > 0 && c.System.Geo.GeoSitePath != "" {
		for _, cat := range set.Targets.GeoSiteCategories {
			if cached, ok := geositeDomains[cat]; ok {
				domains = append(domains, cached...)
			}
		}
	}

	if len(set.Targets.SNIDomains) > 0 {
		domains = append(domains, set.Targets.SNIDomains...)
	}
	set.Targets.DomainsToMatch = domains

	if len(set.Targets.GeoIpCategories) > 0 && c.System.Geo.GeoIpPath != "" {
		for _, cat := range set.Targets.GeoIpCategories {
			if cached, ok := geoipIPs[cat]; ok {
				ips = append(ips, cached...)
			}
		}
	}

	if len(set.Targets.ASNs) > 0 {
		asnPrefixes, unresolved := ExpandASNs(set.Targets.ASNs, set.Targets.IPVersion)
		ips = append(ips, asnPrefixes...)
		if len(unresolved) > 0 {
			log.Debugf("Set '%s': ASNs %v have no known prefixes yet, requesting a refresh", set.Name, unresolved)
			RequestASNRefresh()
		}
	}

	if len(set.Targets.IPs) > 0 {
		ips = append(ips, set.Targets.IPs...)
	}

	set.Targets.IpsToMatch = ips
	return domains, ips, nil
}

func (c *Config) TelegramUpstreamSet() *SetConfig {
	if c == nil || c.System.MTProto.UpstreamSet == "" || c.TelegramSetMarkConflict() {
		return nil
	}
	set := c.GetSetById(c.System.MTProto.UpstreamSet)
	if set == nil || !set.Enabled || !CarriesTelegram(set) || set.RoutingIncomplete() {
		return nil
	}
	return set
}

func (c *Config) IsTelegramUpstreamSet(set *SetConfig) bool {
	chosen := c.TelegramUpstreamSet()
	return chosen != nil && set != nil && chosen.Id == set.Id
}

func (c *Config) AIUpstreamSet() *SetConfig {
	if c == nil || !c.System.AI.Enabled || c.System.AI.UpstreamSet == "" {
		return nil
	}
	set := c.GetSetById(c.System.AI.UpstreamSet)
	if set == nil || !set.Enabled || !set.Routing.Enabled || set.RoutingModeOrDefault() != RoutingModeProxy || set.RoutingIncomplete() {
		return nil
	}
	return set
}

func (c *Config) IsAIUpstreamSet(set *SetConfig) bool {
	chosen := c.AIUpstreamSet()
	return chosen != nil && set != nil && chosen.Id == set.Id
}

func (c *Config) WantsProxyListener(set *SetConfig) bool {
	if set == nil || !set.Enabled || !RoutingUsesTProxy(set.Routing.Mode) {
		return false
	}
	return set.RoutingDivertsPackets() || set.RoutesUDPByPort() || (set.Routing.Enabled && c.IsTelegramUpstreamSet(set)) || c.IsAIUpstreamSet(set)
}

func (set *SetConfig) RoutingIncomplete() bool {
	if set == nil || !set.Routing.Enabled {
		return false
	}
	switch set.RoutingModeOrDefault() {
	case RoutingModeInterface:
		return set.Routing.EgressInterface == ""
	case RoutingModeProxy:
		return set.Routing.Upstream.Port < 1
	}
	return false
}

func (set *SetConfig) TelegramRouteMode() string {
	if set == nil || !set.Routing.Enabled {
		return ""
	}
	return set.RoutingModeOrDefault()
}

func (c *Config) TelegramSetMarkConflict() bool {
	if q := uint32(c.Queue.Mark); q != 0 && q&^TelegramSetDialMark == 0 {
		return true
	}
	return IsTelegramSetMark(uint32(c.DiscoveryFlowMark())) || IsTelegramSetMark(uint32(c.DiscoveryInjectedMark()))
}

func CarriesTelegram(set *SetConfig) bool {
	if set == nil {
		return false
	}
	return !set.Routing.Enabled || (set.Routing.Mode != RoutingModeMTProtoWS && !RoutingIsBlock(set.Routing.Mode))
}

func (c *Config) GetSetById(id string) *SetConfig {
	for _, set := range c.Sets {
		if set.Id == id {
			return set
		}
	}
	return nil
}

func dnsSecondsOrDefault(v, def int) time.Duration {
	if v <= 0 {
		return time.Duration(def) * time.Second
	}
	return time.Duration(v) * time.Second
}

func (c *Config) DNSTCPListenPort() int {
	p := c.System.DNS.TCPPort
	if p < 1 || p > 65535 {
		return DefaultDNSTCPPort
	}
	return p
}

func validDNSTrustedInterface(name string) bool {
	return len(name) > 0 && len(name) < 16 && name != "." && name != ".." && sanitizeIfaceName(name) == name
}

func (c *Config) DNSTrustedInterfaces() []string {
	var interfaces []string
	for _, name := range c.System.DNS.TrustedInterfaces {
		if validDNSTrustedInterface(name) && !slices.Contains(interfaces, name) {
			interfaces = append(interfaces, name)
		}
	}
	return interfaces
}

func (c *Config) DNSQueryTimeout() time.Duration {
	return dnsSecondsOrDefault(c.System.DNS.QueryTimeoutSec, DefaultDNSQueryTimeoutSec)
}

func (c *Config) DNSTCPIdleTimeout() time.Duration {
	return dnsSecondsOrDefault(c.System.DNS.TCPIdleSec, DefaultDNSTCPIdleSec)
}

func (c *Config) DNSTCPIOTimeout() time.Duration {
	return dnsSecondsOrDefault(c.System.DNS.TCPIOSec, DefaultDNSTCPIOSec)
}

func (c *Config) DNSTCPDialTimeout() time.Duration {
	return dnsSecondsOrDefault(c.System.DNS.TCPDialSec, DefaultDNSTCPDialSec)
}

func (c *Config) DNSTCPInterceptEnabled() bool {
	return !c.System.DNS.TCPDisabled && (c.HasDNSRedirect() || c.HasECHStrip())
}

func (c *Config) HasECHStrip() bool {
	for _, set := range c.Sets {
		if set != nil && set.Enabled && set.DNS.StripECH {
			return true
		}
	}
	return false
}

func (c *Config) HasDNSPins() bool {
	for _, set := range c.Sets {
		if set != nil && set.Enabled && len(set.DNS.Pins) > 0 {
			return true
		}
	}
	return false
}

func (c *Config) IPFamilyEnabled(v6 bool) bool {
	if v6 {
		return c.Queue.IPv6Enabled
	}
	return c.Queue.IPv4Enabled
}

func (c *Config) HandledNetwork() string {
	v4, v6 := c.IPFamilyEnabled(false), c.IPFamilyEnabled(true)
	if bits := capturedFamilies.Load(); bits&capturedKnown != 0 {
		v4, v6 = v4 && bits&capturedIPv4 != 0, v6 && bits&capturedIPv6 != 0
	}
	switch {
	case RunningEngineTUN() || !v6:
		return "tcp4"
	case !v4:
		return "tcp6"
	}
	return ""
}

func (c *Config) ECHOnlyFamily(v6 bool) bool {
	return !c.IPFamilyEnabled(v6) && c.IPFamilyEnabled(!v6) && c.Queue.Mode != "tun" && !c.Queue.IsDiscovery && c.HasECHStrip()
}

func (c *Config) QueuesIPFamily(v6 bool) bool {
	return c.IPFamilyEnabled(v6) || c.ECHOnlyFamily(v6)
}

func (c *Config) HasDNSRedirect() bool {
	for _, set := range c.Sets {
		if set == nil || !set.Enabled || !set.DNS.Enabled {
			continue
		}
		if set.DNS.DoHURL != "" || set.DNS.TargetDNS != "" || set.DNS.HasUpstream() {
			return true
		}
	}
	return false
}

func (set *SetConfig) ResetToDefaults() {
	defaultSet := DefaultSetConfig

	id := set.Id
	name := set.Name
	group := set.Group
	targets := set.Targets
	discoveryURLs := append(make([]string, 0, len(set.Discovery.URLs)), set.Discovery.URLs...)
	discoveryWatchdog := set.Discovery.Watchdog

	*set = defaultSet

	set.Id = id
	set.Name = name
	set.Group = group
	set.Targets = targets
	set.Discovery = SetDiscoveryConfig{URLs: discoveryURLs, Watchdog: discoveryWatchdog}

	set.TCP.Win.Values = make([]int, len(defaultSet.TCP.Win.Values))
	copy(set.TCP.Win.Values, defaultSet.TCP.Win.Values)

	set.Faking.SNIMutation.FakeSNIs = make([]string, len(defaultSet.Faking.SNIMutation.FakeSNIs))
	copy(set.Faking.SNIMutation.FakeSNIs, defaultSet.Faking.SNIMutation.FakeSNIs)

	set.Fragmentation.SeqOverlapPattern = make([]string, len(defaultSet.Fragmentation.SeqOverlapPattern))
	copy(set.Fragmentation.SeqOverlapPattern, defaultSet.Fragmentation.SeqOverlapPattern)

	set.Faking.TLSMod = make([]string, len(defaultSet.Faking.TLSMod))
	copy(set.Faking.TLSMod, defaultSet.Faking.TLSMod)

	set.Routing.SourceInterfaces = make([]string, len(defaultSet.Routing.SourceInterfaces))
	copy(set.Routing.SourceInterfaces, defaultSet.Routing.SourceInterfaces)

}

func (t *TargetsConfig) AppendIP(ip []string) error {
	t.IPs = appendMissing(t.IPs, ip)
	t.IpsToMatch = appendMissing(t.IpsToMatch, ip)
	return nil
}

func (t *TargetsConfig) AppendASNs(raw []string) (added, invalid []string) {
	have := make(map[string]struct{}, len(t.ASNs)+len(raw))
	for _, existing := range t.ASNs {
		if id, ok := NormalizeASN(existing); ok {
			have[id] = struct{}{}
		}
	}
	for _, entry := range raw {
		id, ok := NormalizeASN(entry)
		if !ok {
			invalid = append(invalid, entry)
			continue
		}
		if _, dup := have[id]; dup {
			continue
		}
		have[id] = struct{}{}
		t.ASNs = append(t.ASNs, id)
		added = append(added, id)
	}
	if len(added) > 0 {
		prefixes, _ := ExpandASNs(added, t.IPVersion)
		t.IpsToMatch = appendMissing(t.IpsToMatch, prefixes)
	}
	return added, invalid
}

func appendMissing(dst, add []string) []string {
	if len(add) == 0 {
		return dst
	}
	seen := make(map[string]struct{}, len(dst)+len(add))
	for _, s := range dst {
		seen[s] = struct{}{}
	}
	for _, s := range add {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		dst = append(dst, s)
	}
	return dst
}
func (t *TargetsConfig) AppendSNI(sni string) error {

	for _, existingDomain := range t.SNIDomains {
		if existingDomain == sni {
			return log.Errorf("SNI '%s' already exists in the set", sni)
		}
	}
	t.SNIDomains = append(t.SNIDomains, sni)

	for _, existingDomain := range t.DomainsToMatch {
		if existingDomain == sni {
			return log.Errorf("SNI '%s' already exists in the set", sni)
		}
	}
	t.DomainsToMatch = append(t.DomainsToMatch, sni)
	return nil
}

func (cfg *Config) CollectUDPPorts() []string {
	portSet := make(map[string]bool)
	portSet["443"] = true

	for _, set := range cfg.Sets {
		if !set.Enabled || set.UDP.DPortFilter == "" || set.RoutesUDPByPort() {
			continue
		}
		for _, p := range strings.Split(set.UDP.DPortFilter, ",") {
			p = strings.TrimSpace(p)
			if p != "" {
				portSet[p] = true
			}
		}
	}

	ports := make([]string, 0, len(portSet))
	for p := range portSet {
		ports = append(ports, p)
	}
	sort.Strings(ports)
	ports = mergeAndNormalizePorts(ports)
	return ports
}

func (cfg *Config) CollectTCPPorts() []string {
	portSet := make(map[string]bool)
	portSet["443"] = true

	for _, set := range cfg.Sets {
		if !set.Enabled {
			continue
		}
		if set.TCP.HTTPMethodEOL {
			portSet["80"] = true
		}
		if set.TCP.DPortFilter == "" {
			continue
		}
		for _, p := range strings.Split(set.TCP.DPortFilter, ",") {
			p = strings.TrimSpace(p)
			if p != "" {
				portSet[p] = true
			}
		}
	}

	ports := make([]string, 0, len(portSet))
	for p := range portSet {
		ports = append(ports, p)
	}
	sort.Strings(ports)
	ports = mergeAndNormalizePorts(ports)
	return ports
}

// BuildTCPPortMap builds a fast lookup map of all configured TCP ports.
// Call this after CollectTCPPorts to pre-compute the set for packet handler use.
func (cfg *Config) BuildTCPPortMap() {
	cfg.tcpPortMap = make(map[uint16]bool)
	for _, p := range cfg.CollectTCPPorts() {
		p = strings.TrimSpace(p)
		if strings.Contains(p, "-") {
			parts := strings.Split(p, "-")
			if len(parts) == 2 {
				start, _ := strconv.Atoi(parts[0])
				end, _ := strconv.Atoi(parts[1])
				for i := start; i <= end; i++ {
					cfg.tcpPortMap[uint16(i)] = true
				}
			}
		} else {
			port, _ := strconv.Atoi(p)
			if port > 0 {
				cfg.tcpPortMap[uint16(port)] = true
			}
		}
	}
}

type PortRange struct {
	Min uint16
	Max uint16
}

// TLSVersionCode converts a TLS version filter string ("1.2", "1.3") to wire format.
// Returns 0 if the filter is empty (match any).
func TLSVersionCode(filter string) uint16 {
	switch filter {
	case "1.0":
		return 0x0301
	case "1.1":
		return 0x0302
	case "1.2":
		return 0x0303
	case "1.3":
		return 0x0304
	default:
		return 0
	}
}

// TLSVersionString converts a TLS wire version to a human-readable string.
func TLSVersionString(ver uint16) string {
	switch ver {
	case 0x0301:
		return "1.0"
	case 0x0302:
		return "1.1"
	case 0x0303:
		return "1.2"
	case 0x0304:
		return "1.3"
	default:
		return ""
	}
}

// MatchesTLSVersion checks if the client's max TLS version matches this set's filter.
// Returns true if no filter is configured or if tlsVersion is 0 (unknown).
func (set *SetConfig) MatchesTLSVersion(tlsVersion uint16) bool {
	if set.Targets.TLSVersion == "" {
		return true
	}
	filterVer := TLSVersionCode(set.Targets.TLSVersion)
	if filterVer == 0 {
		return false // invalid filter value — don't silently match everything
	}
	return tlsVersion == 0 || tlsVersion == filterVer
}

func (set *SetConfig) IPPriorityApplies() bool {
	return set.Targets.IPPriority && set.Targets.TLSVersion == ""
}

// MatchesIPVersion checks if the packet's IP version matches this set's filter.
// Returns true if no filter is configured or if version is 0 (unknown).
func (set *SetConfig) MatchesIPVersion(version uint8) bool {
	switch set.Targets.IPVersion {
	case "":
		return true
	case "4":
		return version == 0 || version == 4
	case "6":
		return version == 0 || version == 6
	default:
		return false // invalid filter value — don't silently match everything
	}
}

func (set *SetConfig) HasIPOrDomainTargets() bool {
	return set.HasTargetIPs() || len(set.Targets.DomainsToMatch) > 0
}

func (set *SetConfig) DeclaresDestinationTargets() bool {
	if set.HasIPOrDomainTargets() {
		return true
	}
	t := &set.Targets
	return t.UseCollectedIPs || len(t.SNIDomains) > 0 || len(t.IPs) > 0 || len(t.GeoSiteCategories) > 0 || len(t.GeoIpCategories) > 0 || len(t.ASNs) > 0
}

func (set *SetConfig) DeclaresIPTargets() bool {
	t := &set.Targets
	return t.UseCollectedIPs || len(t.IpsToMatch) > 0 || len(t.IPs) > 0 || len(t.GeoIpCategories) > 0 || len(t.ASNs) > 0
}

func (set *SetConfig) RoutingDivertsPackets() bool {
	return set.Routing.Enabled && (set.HasIPOrDomainTargets() || set.RoutesEscalations())
}

func (set *SetConfig) RoutesEscalations() bool {
	if !set.EscalatedTo || !set.Routing.Enabled || set.Targets.DomainOnly || set.DeclaresDestinationTargets() {
		return false
	}
	if set.TCP.DPortFilter != "" || set.UDP.DPortFilter != "" {
		return false
	}
	mode := set.RoutingModeOrDefault()
	return mode == RoutingModeProxy || mode == RoutingModeInterface
}

func (c *Config) EscalatesTo(id string) bool {
	if id == "" {
		return false
	}
	for _, s := range c.Sets {
		if s != nil && s.Enabled && s.Id != id && s.Escalate.To == id {
			return true
		}
	}
	return false
}

func (c *Config) MarkEscalationTargets() {
	for _, set := range c.Sets {
		if set != nil {
			set.EscalatedTo = c.EscalatesTo(set.Id)
		}
	}
}

func (set *SetConfig) RoutingModeOrDefault() string {
	if set.Routing.Mode == "" {
		return RoutingModeInterface
	}
	return set.Routing.Mode
}

func (set *SetConfig) RoutesToInterface() bool {
	return set.Routing.Enabled &&
		set.RoutingModeOrDefault() == RoutingModeInterface &&
		set.Routing.EgressInterface != ""
}

func (set *SetConfig) RoutingHandsOffPackets() bool {
	if !set.RoutingDivertsPackets() {
		return false
	}
	if RoutingUsesTProxy(set.RoutingModeOrDefault()) {
		return true
	}
	if !set.RoutesAddressesToInterface() {
		return false
	}
	return netif.EncapsulatedAndUp(set.Routing.EgressInterface)
}

func (set *SetConfig) RoutesAddressesToInterface() bool {
	return set.RoutingDivertsPackets() && set.RoutesToInterface() &&
		!(set.Targets.DomainOnly && !set.HasTargetIPs())
}

func (set *SetConfig) RoutingIncludesRouterTraffic() bool {
	if set.RoutingSourceScoped() {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(set.Routing.RouterTraffic)) {
	case RouterTrafficExclude:
		return false
	case RouterTrafficInclude:
		return true
	}
	if netif.Of(set.Routing.EgressInterface) == netif.KindMissing {
		return false
	}
	return !netif.IsUserspaceTunnel(set.Routing.EgressInterface)
}

func (set *SetConfig) RoutingSourceScoped() bool {
	if set.HasSourceIPs() {
		return true
	}
	for _, s := range set.Routing.SourceInterfaces {
		if strings.TrimSpace(s) != "" {
			return true
		}
	}
	if set.Targets.SourceDevicesExclude {
		return false
	}
	for _, m := range set.Targets.SourceDevices {
		if strings.TrimSpace(m) != "" {
			return true
		}
	}
	return false
}

func (set *SetConfig) BlockRoutingScoped() bool {
	return set.Routing.Enabled && RoutingIsBlock(set.Routing.Mode) && anyNonBlank(set.Routing.SourceInterfaces)
}

func (set *SetConfig) ListsSourceInterface(name string) bool {
	if name == "" {
		return false
	}
	for _, s := range set.Routing.SourceInterfaces {
		if strings.TrimSpace(s) == name {
			return true
		}
	}
	return false
}

func (set *SetConfig) HasPortFilter() bool {
	return strings.TrimSpace(set.TCP.DPortFilter) != "" || strings.TrimSpace(set.UDP.DPortFilter) != ""
}

func (set *SetConfig) MatchesTCPDPort(port uint16) bool {
	if len(set.TCPPortRanges) == 0 {
		return true
	}
	for _, r := range set.TCPPortRanges {
		if port >= r.Min && port <= r.Max {
			return true
		}
	}
	return false
}

func (set *SetConfig) MatchesUDPDPort(port uint16) bool {
	if len(set.UDPPortRanges) == 0 {
		return !portInRanges(set.UDPL7OnlyPorts, port)
	}
	return portInRanges(set.UDPPortRanges, port)
}

func portInRanges(ranges []PortRange, port uint16) bool {
	for _, r := range ranges {
		if port >= r.Min && port <= r.Max {
			return true
		}
	}
	return false
}

func (set *SetConfig) SelectsL7() bool {
	return len(set.UDP.FilterL7) > 0
}

func (set *SetConfig) SelectsL7Class(class string) bool {
	if class == "" {
		return false
	}
	for _, c := range set.UDP.FilterL7 {
		if c == class {
			return true
		}
	}
	return false
}

func (set *SetConfig) BlocksQUIC() bool {
	return set.UDP.Mode == UDPModeReject && set.UDP.FilterQUIC == QUICFilterAll
}

func (d *DesyncConfig) ClosesConntrackEntry() bool {
	return d.PostDesync || d.Mode != ConfigOff && d.Mode != "ack"
}

const DNSPort = 53

func (set *SetConfig) routedUDPPorts() []string {
	ranges := subtractPortRanges(ParsePortRanges(set.UDP.DPortFilter), []PortRange{{Min: DNSPort, Max: DNSPort}})
	parts := make([]string, 0, len(ranges))
	for _, r := range ranges {
		if r.Min == r.Max {
			parts = append(parts, strconv.Itoa(int(r.Min)))
			continue
		}
		parts = append(parts, strconv.Itoa(int(r.Min))+"-"+strconv.Itoa(int(r.Max)))
	}
	return mergeAndNormalizePorts(parts)
}

func (set *SetConfig) WantsUDPPortRouting() bool {
	return set.Routing.Enabled &&
		set.RoutingModeOrDefault() == RoutingModeProxy &&
		set.Routing.Upstream.UDP &&
		!set.DeclaresDestinationTargets() &&
		!set.SelectsL7() &&
		len(set.routedUDPPorts()) > 0
}

func (set *SetConfig) RoutesUDPByPort() bool {
	return set.WantsUDPPortRouting() && set.RoutingSourceScoped()
}

func (set *SetConfig) RoutedUDPPortSpec() string {
	if !set.RoutesUDPByPort() {
		return ""
	}
	return strings.Join(set.routedUDPPorts(), ",")
}

func (cfg *Config) BuildSetPortRanges() {
	var selected, listed []PortRange
	for _, set := range cfg.Sets {
		set.TCPPortRanges = ParsePortRanges(set.TCP.DPortFilter)
		set.UDPPortRanges = ParsePortRanges(set.UDP.DPortFilter)
		if !set.Enabled {
			continue
		}
		if set.SelectsL7() {
			selected = append(selected, set.UDPPortRanges...)
		} else if !set.RoutesUDPByPort() {
			listed = append(listed, set.UDPPortRanges...)
		}
	}
	l7Only := subtractPortRanges(selected, append(listed, PortRange{Min: 443, Max: 443}))
	for _, set := range cfg.Sets {
		set.UDPL7OnlyPorts = nil
		if !set.SelectsL7() && len(set.UDPPortRanges) == 0 {
			set.UDPL7OnlyPorts = l7Only
		}
	}
}

func subtractPortRanges(from, minus []PortRange) []PortRange {
	if len(from) == 0 {
		return nil
	}
	out := append([]PortRange(nil), from...)
	for _, m := range minus {
		var next []PortRange
		for _, r := range out {
			if m.Max < r.Min || m.Min > r.Max {
				next = append(next, r)
				continue
			}
			if r.Min < m.Min {
				next = append(next, PortRange{Min: r.Min, Max: m.Min - 1})
			}
			if r.Max > m.Max {
				next = append(next, PortRange{Min: m.Max + 1, Max: r.Max})
			}
		}
		out = next
	}
	return out
}

func ParsePortRanges(filter string) []PortRange {
	var out []PortRange
	for _, part := range strings.Split(filter, ",") {
		if pr, ok := parsePortRangeStr(part); ok {
			out = append(out, pr)
		}
	}
	return out
}

func parsePortRangeStr(part string) (PortRange, bool) {
	part = strings.TrimSpace(part)
	if part == "" {
		return PortRange{}, false
	}
	if strings.Contains(part, "-") {
		bounds := strings.SplitN(part, "-", 2)
		if len(bounds) == 2 {
			min, err1 := strconv.Atoi(bounds[0])
			max, err2 := strconv.Atoi(bounds[1])
			if err1 == nil && err2 == nil && min >= 1 && max >= 1 && min <= max && min <= 65535 && max <= 65535 {
				return PortRange{Min: uint16(min), Max: uint16(max)}, true
			}
		}
	} else {
		port, err := strconv.Atoi(part)
		if err == nil && port >= 1 && port <= 65535 {
			return PortRange{Min: uint16(port), Max: uint16(port)}, true
		}
	}
	return PortRange{}, false
}

// IsTCPPort checks if a port is in the configured TCP port set.
func (cfg *Config) IsTCPPort(port uint16) bool {
	if cfg.tcpPortMap == nil {
		return port == 443
	}
	return cfg.tcpPortMap[port]
}

var ephemeralPortRanges = []PortRange{{Min: 32768, Max: 60999}, {Min: 49152, Max: 65535}}

func (cfg *Config) TCPPortsOverlapEphemeral() (string, bool) {
	var overlap []string
	for _, part := range cfg.CollectTCPPorts() {
		ports, ok := parsePortRangeStr(part)
		if !ok {
			continue
		}
		for _, eph := range ephemeralPortRanges {
			if lo, hi := max(ports.Min, eph.Min), min(ports.Max, eph.Max); lo <= hi {
				overlap = append(overlap, fmt.Sprintf("%d-%d", lo, hi))
			}
		}
	}
	if len(overlap) == 0 {
		return "", false
	}
	return strings.Join(mergeAndNormalizePorts(overlap), ","), true
}

func (cfg *Config) CollectDeviceMSSClamps() map[int][]DeviceMatch {
	result := make(map[int][]DeviceMatch)
	seen := make(map[int]map[string]struct{})
	for i := range cfg.Queue.Devices.Devices {
		d := &cfg.Queue.Devices.Devices[i]
		if d.MSSClamp <= 0 {
			continue
		}
		m, ok := d.Match()
		if !ok {
			continue
		}
		if seen[d.MSSClamp] == nil {
			seen[d.MSSClamp] = make(map[string]struct{})
		}
		result[d.MSSClamp] = AppendDeviceMatch(result[d.MSSClamp], seen[d.MSSClamp], m)
	}
	for size, matches := range result {
		if len(matches) == 0 {
			delete(result, size)
		}
	}
	return result
}

func (cfg *Config) CollectSetMSSClamps() []SetMSSClampEntry {
	var entries []SetMSSClampEntry
	for i, set := range cfg.Sets {
		if set == nil || !set.Enabled || !set.MSSClamp.Enabled || set.MSSClamp.Size <= 0 {
			continue
		}
		entry := SetMSSClampEntry{SetID: set.Id, SetIdx: i, Size: set.MSSClamp.Size, Collected: set.Targets.UseCollectedIPs}
		seen4 := make(map[string]struct{})
		seen6 := make(map[string]struct{})
		for _, raw := range set.Targets.IpsToMatch {
			ipStr, ok := CanonicalIPTarget(raw)
			if !ok {
				continue
			}
			if strings.Contains(ipStr, ":") {
				if _, ok := seen6[ipStr]; !ok {
					seen6[ipStr] = struct{}{}
					entry.IPv6 = append(entry.IPv6, ipStr)
				}
			} else {
				if _, ok := seen4[ipStr]; !ok {
					seen4[ipStr] = struct{}{}
					entry.IPv4 = append(entry.IPv4, ipStr)
				}
			}
		}
		if !set.Targets.SourceDevicesExclude {
			seenSource := make(map[string]struct{})
			for _, raw := range set.Targets.SourceDevices {
				m, ok := cfg.Queue.Devices.MatchForMAC(raw)
				if !ok {
					continue
				}
				entry.Sources = AppendDeviceMatch(entry.Sources, seenSource, m)
			}
		}
		if set.HasSourceIPs() {
			entry.Sources, entry.ExcludedMACs = cfg.sourceIPMSSMatches(set, entry.Sources)
			if len(entry.Sources) == 0 {
				continue
			}
		}
		if len(entry.IPv4) == 0 && len(entry.IPv6) == 0 && len(entry.Sources) == 0 && !entry.Collected {
			continue
		}
		entries = append(entries, entry)
	}
	return entries
}

func (dc *DevicesConfig) FindByMAC(mac string) *Device {
	mac = strings.ToUpper(strings.TrimSpace(mac))
	for i := range dc.Devices {
		if strings.ToUpper(dc.Devices[i].MAC) == mac {
			return &dc.Devices[i]
		}
	}
	return nil
}

func (dc *DevicesConfig) ManualEntries() []Device {
	var result []Device
	for _, d := range dc.Devices {
		if d.IsManual {
			result = append(result, d)
		}
	}
	return result
}

func (cfg *Config) HasGlobalMSSClamp() (bool, int) {
	if cfg.Queue.MSSClamp.Enabled && cfg.Queue.MSSClamp.Size > 0 {
		return true, cfg.Queue.MSSClamp.Size
	}
	return false, 0
}

func (cfg *Config) DSCPStamp() (int, []string, bool) {
	d := cfg.System.Tables.DSCP
	if !d.Enabled || d.Value < 0 || d.Value > MaxDSCPValue {
		return 0, nil, false
	}
	return d.Value, cleanIfaceList(d.Interfaces), true
}

func (cfg *Config) DSCPInterfaces() []string {
	return cleanIfaceList(cfg.System.Tables.DSCP.Interfaces)
}

func cleanIfaceList(names []string) []string {
	out := make([]string, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		name = sanitizeIfaceName(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

const (
	SetDSCPLearnTTL    = time.Hour
	SetDSCPTLSLearnTTL = 10 * time.Minute
	maxDurationSeconds = math.MaxInt64 / int64(time.Second)
)

const (
	DSCPRefusedRoutingBlock     = "routing_block"
	DSCPRefusedRoutingProxy     = "routing_proxy"
	DSCPRefusedRoutingMTProtoWS = "routing_mtproto_ws"
	DSCPRefusedSourceIPs        = "source_ips"
	DSCPRefusedSourceDevices    = "source_devices"
	DSCPRefusedSourceInterfaces = "source_interfaces"
	DSCPRefusedDeviceFilter     = "device_filter"
	DSCPRefusedNoAddresses      = "no_addresses"
)

func (set *SetConfig) DSCPStamp() (int, bool) {
	d := set.DSCP
	if !d.Enabled || d.Value < 0 || d.Value > MaxDSCPValue {
		return 0, false
	}
	return d.Value, true
}

func (cfg *Config) AnySetDSCP() bool {
	for _, set := range cfg.Sets {
		if set != nil && set.Enabled && set.DSCP.Enabled {
			return true
		}
	}
	return false
}

func (cfg *Config) AnySetTCPIncoming() bool {
	for _, set := range cfg.Sets {
		if set != nil && set.Enabled && set.TCP.IPBlockDetect.Collects() {
			return true
		}
		if set != nil && set.Enabled && set.TCP.Incoming.Mode != "" && set.TCP.Incoming.Mode != ConfigOff {
			return true
		}
	}
	return false
}

func (cfg *Config) DSCPRefusal(set *SetConfig) string {
	if set.Routing.Enabled {
		switch set.RoutingModeOrDefault() {
		case RoutingModeBlock:
			return DSCPRefusedRoutingBlock
		case RoutingModeProxy:
			return DSCPRefusedRoutingProxy
		case RoutingModeMTProtoWS:
			return DSCPRefusedRoutingMTProtoWS
		}
	}
	switch {
	case set.HasSourceIPs():
		return DSCPRefusedSourceIPs
	case anyNonBlank(set.Targets.SourceDevices):
		return DSCPRefusedSourceDevices
	case set.Routing.Enabled && anyNonBlank(set.Routing.SourceInterfaces):
		return DSCPRefusedSourceInterfaces
	case cfg.Queue.Devices.Enabled && cfg.Queue.Devices.anySelected():
		return DSCPRefusedDeviceFilter
	case !set.DeclaresDestinationTargets(), set.Targets.DomainOnly && !set.DeclaresIPTargets():
		return DSCPRefusedNoAddresses
	}
	return ""
}

type DSCPProbe struct {
	Value int
	IPv4  bool
	IPv6  bool
}

type DSCPPath struct {
	IPv4       *int     `json:"ipv4,omitempty"`
	IPv6       *int     `json:"ipv6,omitempty"`
	Interfaces []string `json:"interfaces,omitempty"`
}

func (p *DSCPPath) Value(v6 bool) *int {
	if p == nil {
		return nil
	}
	v := p.IPv4
	if v6 {
		v = p.IPv6
	}
	if v == nil {
		return nil
	}
	value := *v
	return &value
}

func (cfg *Config) ProbeDSCP(set *SetConfig) *DSCPProbe {
	if cfg == nil || set == nil || cfg.System.Tables.SkipSetup || set.Targets.DomainOnly {
		return nil
	}
	value, on := set.DSCPStamp()
	if !on || cfg.DSCPRefusal(set) != "" {
		return nil
	}
	return &DSCPProbe{Value: value, IPv4: set.MatchesIPVersion(4), IPv6: set.MatchesIPVersion(6)}
}

func (set *SetConfig) DSCPLearnTTL(fromTLS bool) time.Duration {
	if fromTLS {
		return SetDSCPTLSLearnTTL
	}
	if set.Routing.Enabled && set.Routing.IPTTLSeconds > 0 {
		return time.Duration(min(int64(set.Routing.IPTTLSeconds), maxDurationSeconds)) * time.Second
	}
	return SetDSCPLearnTTL
}

func (dc *DevicesConfig) anySelected() bool {
	for i := range dc.Devices {
		if dc.Devices[i].Selected {
			return true
		}
	}
	return false
}

func anyNonBlank(values []string) bool {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

// MSSClampFingerprint returns a string representation of the MSS clamp configuration for comparison.
func (cfg *Config) MSSClampFingerprint() string {
	cfg = cfg.WithCollectedIPs(nil)
	parts := []string{}

	global, globalSize := cfg.HasGlobalMSSClamp()
	if global {
		parts = append(parts, fmt.Sprintf("global:%d", globalSize))
	}

	deviceClamps := cfg.CollectDeviceMSSClamps()
	for size, matches := range deviceClamps {
		parts = append(parts, fmt.Sprintf("dev:%d:%s", size, deviceMatchKeys(matches)))
	}

	for _, e := range cfg.CollectSetMSSClamps() {
		ipv4 := append([]string(nil), e.IPv4...)
		ipv6 := append([]string(nil), e.IPv6...)
		sort.Strings(ipv4)
		sort.Strings(ipv6)
		declared, collected := false, false
		if e.SetIdx >= 0 && e.SetIdx < len(cfg.Sets) && cfg.Sets[e.SetIdx] != nil {
			declared = cfg.Sets[e.SetIdx].DeclaresIPTargets()
			collected = cfg.Sets[e.SetIdx].Targets.UseCollectedIPs
		}
		parts = append(parts, fmt.Sprintf("set:%s:%d:v4=%s:v6=%s:src=%s;excluded=%s:declared=%t:collected=%t",
			e.SetID, e.Size,
			strings.Join(ipv4, ","),
			strings.Join(ipv6, ","),
			deviceMatchKeys(e.Sources),
			strings.Join(e.ExcludedMACs, ","),
			declared, collected))
	}

	sort.Strings(parts)
	return strings.Join(parts, ";")
}

// CollectDuplicateIPs returns IPv4 and IPv6 IPs/CIDRs from sets with duplication enabled.
// Used for firewall rules that queue packets without connbytes limit.
func (cfg *Config) CollectDuplicateIPs() (ipv4 []string, ipv6 []string) {
	seen4 := make(map[string]struct{})
	seen6 := make(map[string]struct{})
	for _, set := range cfg.Sets {
		if !set.Enabled || !set.TCP.Duplicate.Enabled {
			continue
		}
		for _, raw := range set.Targets.IpsToMatch {
			ipStr, ok := CanonicalIPTarget(raw)
			if !ok {
				continue
			}
			if strings.Contains(ipStr, ":") {
				if _, ok := seen6[ipStr]; !ok {
					seen6[ipStr] = struct{}{}
					ipv6 = append(ipv6, ipStr)
				}
			} else {
				if _, ok := seen4[ipStr]; !ok {
					seen4[ipStr] = struct{}{}
					ipv4 = append(ipv4, ipStr)
				}
			}
		}
	}
	return
}

func CanonicalIPTarget(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if strings.Contains(raw, "/") {
		_, ipNet, err := net.ParseCIDR(raw)
		if err != nil {
			return "", false
		}
		return ipNet.String(), true
	}
	ip := net.ParseIP(raw)
	if ip == nil {
		return "", false
	}
	return ip.String(), true
}

func (c *Config) Clone() *Config {
	data, _ := json.Marshal(c)
	var clone Config
	_ = json.Unmarshal(data, &clone)
	clone.ConfigPath = c.ConfigPath

	for _, set := range clone.Sets {
		for _, origSet := range c.Sets {
			if set.Id == origSet.Id {
				set.Targets.DomainsToMatch = make([]string, len(origSet.Targets.DomainsToMatch))
				copy(set.Targets.DomainsToMatch, origSet.Targets.DomainsToMatch)

				set.Targets.IpsToMatch = make([]string, len(origSet.Targets.IpsToMatch))
				copy(set.Targets.IpsToMatch, origSet.Targets.IpsToMatch)
				break
			}
		}
	}

	clone.Validate()
	return &clone
}

func safeCapturePath(configDir, name string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("empty path")
	}
	if filepath.IsAbs(name) {
		return "", fmt.Errorf("absolute path not allowed")
	}
	configAbs, err := filepath.Abs(configDir)
	if err != nil {
		return "", err
	}
	capturesAbs := filepath.Join(configAbs, "captures")
	candidate := filepath.Clean(filepath.Join(configAbs, name))
	rel, err := filepath.Rel(capturesAbs, candidate)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes captures directory")
	}
	if !strings.HasSuffix(strings.ToLower(candidate), ".bin") {
		return "", fmt.Errorf("only .bin files are allowed")
	}
	return candidate, nil
}

func (c *Config) CapturePayloadPath(name string) (path, file string, err error) {
	if c.ConfigPath == "" {
		return "", "", fmt.Errorf("config path is not set")
	}
	configDir := filepath.Dir(c.ConfigPath)
	path, err = safeCapturePath(configDir, name)
	if err != nil {
		return "", "", err
	}
	configAbs, err := filepath.Abs(configDir)
	if err != nil {
		return "", "", err
	}
	rel, err := filepath.Rel(configAbs, path)
	if err != nil {
		return "", "", err
	}
	return path, filepath.ToSlash(rel), nil
}

func (c *Config) ReadCapturePayload(name string) ([]byte, error) {
	if c.ConfigPath == "" {
		return nil, fmt.Errorf("config path is not set")
	}
	path, err := safeCapturePath(filepath.Dir(c.ConfigPath), name)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

func (f *FragmentationConfig) FillSeqOverlapBytes() {
	if len(f.SeqOverlapPattern) == 0 {
		return
	}
	f.SeqOverlapBytes = make([]byte, len(f.SeqOverlapPattern))
	for i, s := range f.SeqOverlapPattern {
		b, _ := strconv.ParseUint(strings.TrimPrefix(s, "0x"), 16, 8)
		f.SeqOverlapBytes[i] = byte(b)
	}
}

func (s *SetConfig) SendsFake() bool {
	return s.Faking.SNI || (s.TCP.SynFake && s.TCP.SynFakeLen > 0) || s.Fragmentation.Combo.DecoyEnabled
}

func (s *SetConfig) NamesCapture(file string) bool {
	file = filepath.Clean(file)
	return (s.Faking.SNIType == FakePayloadCapture && filepath.Clean(s.Faking.PayloadFile) == file) || filepath.Clean(s.UDP.FakePayloadFile) == file
}

func (c *Config) MissingCaptureFake(set *SetConfig) (string, bool) {
	if !set.SendsFake() || set.Faking.SNIType != FakePayloadCapture || set.Faking.PayloadFile == "" {
		return "", false
	}
	data, err := c.ReadCapturePayload(set.Faking.PayloadFile)
	return set.Faking.PayloadFile, err != nil || len(data) == 0 || len(data) > MaxCapturePayloadBytes
}

var errCaptureTooLarge = errors.New("larger than a payload may be")

func readCapturePayloadFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxCapturePayloadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxCapturePayloadBytes {
		return nil, errCaptureTooLarge
	}
	return data, nil
}

func (c *Config) LoadCapturePayloads() {
	capturesDir := ""
	if c.ConfigPath != "" {
		capturesDir = filepath.Dir(c.ConfigPath)
	}

	for _, set := range c.Sets {
		if !set.Enabled {
			continue
		}
		switch set.Faking.SNIType {
		case FakePayloadDefault1:
			set.Faking.PayloadData = FakeSNI1
		case FakePayloadDefault2:
			set.Faking.PayloadData = FakeSNI2
		case FakePayloadSTUN:
			set.Faking.PayloadData = FakeSTUN
		case FakePayloadCustom:
			set.Faking.PayloadData = []byte(set.Faking.CustomPayload)
		case FakePayloadCapture:
			if capturesDir == "" || set.Faking.PayloadFile == "" {
				set.Faking.PayloadData = nil
				break
			}
			capturePath, err := safeCapturePath(capturesDir, set.Faking.PayloadFile)
			if err != nil {
				log.Errorf("Rejected capture payload %q: %v", set.Faking.PayloadFile, err)
				set.Faking.PayloadData = nil
				break
			}
			data, err := readCapturePayloadFile(capturePath)
			if errors.Is(err, errCaptureTooLarge) {
				warnFakePayloadOnce("Set '%s': capture file %s is over %d bytes, the most a payload may have, so it is not loaded and the set's fakes carry the built-in google payload instead", set.Name, set.Faking.PayloadFile, MaxCapturePayloadBytes)
				set.Faking.PayloadData = nil
				break
			}
			if err != nil {
				log.Errorf("Failed to load capture file %s: %v", set.Faking.PayloadFile, err)
				set.Faking.PayloadData = nil
				break
			}
			if len(data) == 0 {
				log.Errorf("Failed to load capture file %s: the file is empty", set.Faking.PayloadFile)
				set.Faking.PayloadData = nil
				break
			}
			set.Faking.PayloadData = data
			log.Tracef("Loaded capture payload %s (%d bytes)", set.Faking.PayloadFile, len(data))
		case FakePayloadDomain:
			if set.Faking.PayloadDomain == "" {
				set.Faking.PayloadData = nil
				break
			}
			data, err := tlsgen.GenerateTLSClientHello(set.Faking.PayloadDomain)
			if err != nil {
				log.Errorf("Failed to generate domain payload for %s: %v", set.Faking.PayloadDomain, err)
				set.Faking.PayloadData = nil
				break
			}
			set.Faking.PayloadData = data
			log.Tracef("Generated domain payload for %s (%d bytes)", set.Faking.PayloadDomain, len(data))
		default:
			set.Faking.PayloadData = nil
		}

		set.UDP.FakePayloadData = nil
		switch set.UDP.FakePayloadFile {
		case "", FakePayloadAutoQUIC, FakePayloadAutoSTUN:
		case FakePayloadPreset1:
			set.UDP.FakePayloadData = FakeQUIC1
		case FakePayloadPreset2:
			set.UDP.FakePayloadData = FakeQUIC2
		default:
			if capturesDir != "" {
				payloadPath, err := safeCapturePath(capturesDir, set.UDP.FakePayloadFile)
				if err != nil {
					log.Errorf("Rejected UDP fake payload %q: %v", set.UDP.FakePayloadFile, err)
					break
				}
				data, err := os.ReadFile(payloadPath)
				if err != nil {
					log.Errorf("Failed to load UDP fake payload %s: %v", set.UDP.FakePayloadFile, err)
				} else if len(data) == 0 {
					log.Errorf("Failed to load UDP fake payload %s: the file is empty", set.UDP.FakePayloadFile)
				} else {
					set.UDP.FakePayloadData = data
					log.Tracef("Loaded UDP fake payload %s (%d bytes)", set.UDP.FakePayloadFile, len(data))
				}
			}
		}
	}
}

func mergeAndNormalizePorts(ports []string) []string {
	type portRange struct{ start, end int }
	var ranges []portRange

	for _, p := range ports {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		p = strings.ReplaceAll(p, ":", "-")
		if strings.Contains(p, "-") {
			parts := strings.Split(p, "-")
			if len(parts) == 2 {
				start, _ := strconv.Atoi(parts[0])
				end, _ := strconv.Atoi(parts[1])
				if start > 0 && end > 0 && start <= end {
					ranges = append(ranges, portRange{start, end})
				}
			}
		} else {
			port, _ := strconv.Atoi(p)
			if port > 0 {
				ranges = append(ranges, portRange{port, port})
			}
		}
	}

	if len(ranges) == 0 {
		return nil
	}

	sort.Slice(ranges, func(i, j int) bool { return ranges[i].start < ranges[j].start })

	merged := []portRange{ranges[0]}
	for i := 1; i < len(ranges); i++ {
		last := &merged[len(merged)-1]
		cur := ranges[i]
		if cur.start <= last.end+1 {
			if cur.end > last.end {
				last.end = cur.end
			}
		} else {
			merged = append(merged, cur)
		}
	}

	result := make([]string, len(merged))
	for i, r := range merged {
		if r.start == r.end {
			result[i] = strconv.Itoa(r.start)
		} else {
			result[i] = fmt.Sprintf("%d-%d", r.start, r.end)
		}
	}
	return result
}

func (c *Config) sanitizeEscalation() {
	byID := make(map[string]*SetConfig, len(c.Sets))
	for _, s := range c.Sets {
		if s.Id != "" {
			byID[s.Id] = s
		}
	}

	for _, s := range c.Sets {
		if s.Escalate.To == "" {
			continue
		}
		if s.Escalate.To == s.Id {
			log.Warnf("Set %q (id=%s): escalate.to references self, clearing", s.Name, s.Id)
			s.Escalate.To = ""
			continue
		}
		target, ok := byID[s.Escalate.To]
		if !ok {
			log.Warnf("Set %q (id=%s): escalate.to %q not found, clearing", s.Name, s.Id, s.Escalate.To)
			s.Escalate.To = ""
			continue
		}
		if len(NormalizeL7Filter(target.UDP.FilterL7)) > 0 {
			log.Warnf("Set %q (id=%s): escalate.to %q (id=%s) selects UDP protocols and cannot be an escalation target, clearing", s.Name, s.Id, target.Name, target.Id)
			s.Escalate.To = ""
			continue
		}
		if !target.Enabled {
			log.Tracef("Set %q (id=%s): escalate.to %q (id=%s) is disabled, the link is kept but stays idle until it is enabled again", s.Name, s.Id, target.Name, target.Id)
		}
	}

	for _, s := range c.Sets {
		if s.Escalate.To == "" {
			continue
		}
		seen := map[string]bool{s.Id: true}
		cur := s
		for cur.Escalate.To != "" {
			if seen[cur.Escalate.To] {
				log.Warnf("Set %q (id=%s): escalate.to chain has a cycle at %q (id=%s), breaking", s.Name, s.Id, cur.Name, cur.Id)
				cur.Escalate.To = ""
				break
			}
			seen[cur.Escalate.To] = true
			cur = byID[cur.Escalate.To]
			if cur == nil {
				break
			}
		}
	}
}

// sanitizeIfaceName strips any characters not valid in a Linux interface name.
func sanitizeIfaceName(name string) string {
	var b strings.Builder
	for _, c := range name {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func FirewallRefreshNeeded(oldCfg, newCfg *Config) bool {
	if oldCfg == nil || newCfg == nil {
		return oldCfg != newCfg
	}
	if oldCfg.System.Tables.SkipSetup != newCfg.System.Tables.SkipSetup {
		return true
	}
	if !newCfg.System.Tables.SkipSetup {
		if strings.Join(oldCfg.CollectUDPPorts(), ",") != strings.Join(newCfg.CollectUDPPorts(), ",") {
			return true
		}
		if strings.Join(oldCfg.CollectTCPPorts(), ",") != strings.Join(newCfg.CollectTCPPorts(), ",") {
			return true
		}
	}
	if oldCfg.Queue.TCPConnBytesLimit != newCfg.Queue.TCPConnBytesLimit || oldCfg.Queue.UDPConnBytesLimit != newCfg.Queue.UDPConnBytesLimit {
		return true
	}
	if oldCfg.AnySetTCPIncoming() != newCfg.AnySetTCPIncoming() {
		return true
	}
	if oldCfg.CollectsReplies() != newCfg.CollectsReplies() {
		return true
	}
	if oldCfg.System.DNS.TCPDisabled != newCfg.System.DNS.TCPDisabled || oldCfg.DNSTCPListenPort() != newCfg.DNSTCPListenPort() {
		return true
	}
	if !slices.Equal(oldCfg.DNSTrustedInterfaces(), newCfg.DNSTrustedInterfaces()) {
		return true
	}
	if oldCfg.DNSTCPInterceptEnabled() != newCfg.DNSTCPInterceptEnabled() {
		return true
	}
	if oldCfg.ECHOnlyFamily(false) != newCfg.ECHOnlyFamily(false) || oldCfg.ECHOnlyFamily(true) != newCfg.ECHOnlyFamily(true) {
		return true
	}
	if oldCfg.Queue.Mark != newCfg.Queue.Mark || oldCfg.Queue.IPv4Enabled != newCfg.Queue.IPv4Enabled || oldCfg.Queue.IPv6Enabled != newCfg.Queue.IPv6Enabled {
		return true
	}
	if oldCfg.Queue.Devices.GateKey() != newCfg.Queue.Devices.GateKey() {
		return true
	}
	if !oldCfg.System.Tables.Masquerade.Equal(newCfg.System.Tables.Masquerade) {
		return true
	}
	if !oldCfg.System.Tables.DSCP.Equal(newCfg.System.Tables.DSCP) {
		return true
	}
	if !reflect.DeepEqual(wsReuseRoutingShape(oldCfg), wsReuseRoutingShape(newCfg)) {
		return true
	}
	if !sameDuplicateIPs(oldCfg, newCfg) {
		return true
	}
	return oldCfg.MSSClampFingerprint() != newCfg.MSSClampFingerprint()
}

func sameDuplicateIPs(a, b *Config) bool {
	a4, a6 := a.CollectDuplicateIPs()
	b4, b6 := b.CollectDuplicateIPs()
	return sameStringSet(a4, b4) && sameStringSet(a6, b6) && sameStringSet(a.collectedDuplicateSetIDs(), b.collectedDuplicateSetIDs())
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	as := append(make([]string, 0, len(a)), a...)
	bs := append(make([]string, 0, len(b)), b...)
	sort.Strings(as)
	sort.Strings(bs)
	return sameStrings(as, bs)
}
