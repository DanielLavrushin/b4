package sni

import (
	"cmp"
	"net"
	"slices"
	"strings"

	"github.com/daniellavrushin/b4/config"
	"github.com/yl2chen/cidranger"
)

type Cover struct {
	Domains []string
	GeoSite []string
	GeoIP   []string
	ASNs    []string
	Idle    bool
}

func (c Cover) Empty() bool {
	return len(c.Domains) == 0 && len(c.GeoSite) == 0 && len(c.GeoIP) == 0 && len(c.ASNs) == 0 && !c.Idle
}

func (c Cover) Join(other Cover) Cover {
	return Cover{
		Domains: append(slices.Clone(c.Domains), outside(other.Domains, keySet(c.Domains, CanonicalDomainEntry), CanonicalDomainEntry)...),
		GeoSite: append(slices.Clone(c.GeoSite), outside(other.GeoSite, keySet(c.GeoSite, categoryKey), categoryKey)...),
		GeoIP:   append(slices.Clone(c.GeoIP), outside(other.GeoIP, keySet(c.GeoIP, categoryKey), categoryKey)...),
		ASNs:    append(slices.Clone(c.ASNs), outside(other.ASNs, keySet(c.ASNs, asnKey), asnKey)...),
		Idle:    c.Idle || other.Idle,
	}
}

func (c Cover) Since(before Cover) Cover {
	if before.Idle {
		return Cover{}
	}
	return Cover{
		Domains: outside(c.Domains, keySet(before.Domains, CanonicalDomainEntry), CanonicalDomainEntry),
		GeoSite: outside(c.GeoSite, keySet(before.GeoSite, categoryKey), categoryKey),
		GeoIP:   outside(c.GeoIP, keySet(before.GeoIP, categoryKey), categoryKey),
		ASNs:    outside(c.ASNs, keySet(before.ASNs, asnKey), asnKey),
		Idle:    c.Idle,
	}
}

type Ports struct {
	tcp []config.PortRange
	udp []config.PortRange
}

func CapturedPorts(cfg *config.Config) Ports {
	return Ports{
		tcp: config.ParsePortRanges(strings.Join(cfg.CollectTCPPorts(), ",")),
		udp: config.ParsePortRanges(strings.Join(cfg.CollectUDPPorts(), ",")),
	}
}

func (p Ports) Covered(owner, set *config.SetConfig) bool {
	return !actsByAddress(set) && !p.left(owner, set) && fitsVersionsOf(owner, set)
}

func (p Ports) left(owner *config.SetConfig, takers ...*config.SetConfig) bool {
	return anyPort(p.tcp, func(port uint16) bool {
		return !owner.MatchesTCPDPort(port) &&
			!slices.ContainsFunc(takers, func(set *config.SetConfig) bool { return !set.MatchesTCPDPort(port) })
	}) || anyPort(p.udp, func(port uint16) bool {
		return port != config.DNSPort && !owner.MatchesUDPDPort(port) &&
			!slices.ContainsFunc(takers, func(set *config.SetConfig) bool { return !set.MatchesUDPDPort(port) })
	})
}

func anyPort(ranges []config.PortRange, holds func(uint16) bool) bool {
	for _, r := range ranges {
		for port := int(r.Min); port <= int(r.Max); port++ {
			if holds(uint16(port)) {
				return true
			}
		}
	}
	return false
}

type Coverage struct {
	owner    *config.SetConfig
	ports    Ports
	manual   map[string]bool
	geosite  map[string]bool
	geoip    map[string]bool
	asns     map[string]bool
	domains  map[string]bool
	networks map[string]bool
	ranges   cidranger.Ranger
}

var noCoverage = &Coverage{}

func CoverageOf(owner *config.SetConfig, captured Ports) *Coverage {
	if owner == nil || !owner.Enabled || owner.HasSourceFilter() || owner.BlockRoutingScoped() {
		return &Coverage{}
	}
	return &Coverage{
		owner:   owner,
		ports:   captured,
		manual:  keySet(owner.Targets.SNIDomains, CanonicalDomainEntry),
		geosite: keySet(owner.Targets.GeoSiteCategories, categoryKey),
		geoip:   keySet(owner.Targets.GeoIpCategories, categoryKey),
		asns:    keySet(owner.Targets.ASNs, asnKey),
	}
}

func (c *Coverage) Of(set *config.SetConfig) Cover {
	var out Cover
	if set == nil || !set.Enabled {
		return out
	}
	taken := noCoverage
	if c.outranks(set) {
		out.Domains = inside(set.Targets.SNIDomains, c.manual, CanonicalDomainEntry)
	}
	if c.takesFrom(set) {
		taken = c
		out.GeoSite = inside(set.Targets.GeoSiteCategories, c.geosite, categoryKey)
		out.GeoIP = inside(set.Targets.GeoIpCategories, c.geoip, categoryKey)
		out.ASNs = inside(set.Targets.ASNs, c.asns, asnKey)
	}
	out.Idle = !taken.leaves(set)
	return out
}

func (c *Coverage) Before(set, next *config.SetConfig) Cover {
	out := c.Of(set)
	if len(out.Domains) == 0 {
		return out
	}
	own, other, later := &c.owner.Targets, &set.Targets, &next.Targets
	if c.ports.left(c.owner, set, next) ||
		!filterIncludes(own.TLSVersion, cmp.Or(later.TLSVersion, other.TLSVersion)) ||
		!filterIncludes(own.IPVersion, cmp.Or(later.IPVersion, other.IPVersion)) {
		out.Domains = nil
	}
	return out
}

func (c *Coverage) YieldsTo(set *config.SetConfig) bool {
	if set == nil || !set.Enabled || !c.outranks(set) {
		return false
	}
	own, other := &c.owner.Targets, &set.Targets
	if len(own.DomainsToMatch) > 0 {
		if set.IPPriorityApplies() && set.HasTargetIPs() {
			return true
		}
		if len(other.DomainsToMatch) > 0 && (anyPattern(own.SNIDomains) || anyPattern(other.SNIDomains)) {
			return true
		}
	}
	return anyInside(set.Targets.DomainsToMatch, c.domainKeys(), CanonicalDomainEntry) ||
		anyInside(set.TargetIPs(), c.networkKeys(), networkKey) ||
		anyInside(set.Targets.ASNs, c.asns, asnKey)
}

func (c *Coverage) outranks(set *config.SetConfig) bool {
	return c != nil && c.owner != nil && set.Id != c.owner.Id && !set.HasSourceFilter()
}

func (c *Coverage) takesFrom(set *config.SetConfig) bool {
	return c.outranks(set) && fitsVersionsOf(c.owner, set)
}

func fitsVersionsOf(owner, set *config.SetConfig) bool {
	own, other := &owner.Targets, &set.Targets
	return filterIncludes(own.TLSVersion, other.TLSVersion) && filterIncludes(own.IPVersion, other.IPVersion)
}

func filterIncludes(owner, other string) bool {
	return owner == "" || owner == other
}

func actsByAddress(set *config.SetConfig) bool {
	if !set.HasIPOrDomainTargets() {
		return false
	}
	if _, stamps := set.DSCPStamp(); stamps || set.Routing.Enabled || set.TCP.WSSizeReuse.Enabled {
		return true
	}
	return set.MSSClamp.Enabled && set.MSSClamp.Size > 0 && len(set.TargetIPs()) > 0
}

func (c *Coverage) leaves(set *config.SetConfig) bool {
	if set.SelectsL7() || set.Targets.UseCollectedIPs || actsByAddress(set) {
		return true
	}
	t := &set.Targets
	if anyOutside(t.ASNs, c.asns, asnKey) ||
		anyOutside(t.DomainsToMatch, c.domainKeys(), CanonicalDomainEntry) ||
		c.keepsNetwork(t.IpsToMatch) ||
		c.owner != nil && len(t.DomainsToMatch) > 0 && c.ports.left(c.owner, set) {
		return true
	}
	if set.DeclaresDestinationTargets() {
		return false
	}
	return set.HasPortFilter()
}

func (c *Coverage) domainKeys() map[string]bool {
	if c.owner != nil && c.domains == nil {
		c.domains = keySet(c.owner.Targets.DomainsToMatch, CanonicalDomainEntry)
	}
	return c.domains
}

func (c *Coverage) networkKeys() map[string]bool {
	if c.owner != nil && c.networks == nil {
		c.networks = keySet(c.owner.TargetIPs(), networkKey)
	}
	return c.networks
}

func (c *Coverage) networkRanges() cidranger.Ranger {
	if c.owner != nil && c.ranges == nil {
		c.ranges = cidranger.NewPCTrieRanger()
		for _, entry := range c.owner.TargetIPs() {
			if network := parseTargetNetwork(entry); network != nil {
				_ = c.ranges.Insert(cidranger.NewBasicRangerEntry(*network))
			}
		}
	}
	return c.ranges
}

func (c *Coverage) keepsNetwork(entries []string) bool {
	for _, entry := range entries {
		if network := parseTargetNetwork(entry); network != nil && !c.exhausts(network) {
			return true
		}
	}
	return false
}

func (c *Coverage) exhausts(network *net.IPNet) bool {
	if c.networkKeys()[network.String()] {
		return true
	}
	ones, bits := network.Mask.Size()
	if ones >= bits || !c.listsWithin(network) {
		return false
	}
	low, high := halves(network, ones, bits)
	return c.exhausts(low) && c.exhausts(high)
}

func (c *Coverage) listsWithin(network *net.IPNet) bool {
	ranges := c.networkRanges()
	if ranges == nil {
		return false
	}
	listed, err := ranges.CoveredNetworks(*network)
	return err == nil && len(listed) > 0
}

func halves(network *net.IPNet, ones, bits int) (*net.IPNet, *net.IPNet) {
	mask := net.CIDRMask(ones+1, bits)
	low := &net.IPNet{IP: slices.Clone(network.IP), Mask: mask}
	high := &net.IPNet{IP: slices.Clone(network.IP), Mask: mask}
	high.IP[ones/8] |= 0x80 >> (ones % 8)
	return low, high
}

func categoryKey(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func asnKey(raw string) string {
	id, ok := config.NormalizeASN(raw)
	if !ok {
		return ""
	}
	return id
}

func networkKey(raw string) string {
	network := parseTargetNetwork(raw)
	if network == nil {
		return ""
	}
	return network.String()
}

func keySet(entries []string, key func(string) string) map[string]bool {
	keys := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if k := key(entry); k != "" {
			keys[k] = true
		}
	}
	return keys
}

func anyOutside(entries []string, keys map[string]bool, key func(string) string) bool {
	for _, entry := range entries {
		if k := key(entry); k != "" && !keys[k] {
			return true
		}
	}
	return false
}

func anyPattern(entries []string) bool {
	return slices.ContainsFunc(entries, func(entry string) bool {
		_, isRegex := ParseDomainEntry(entry)
		return isRegex
	})
}

func anyInside(entries []string, keys map[string]bool, key func(string) string) bool {
	return slices.ContainsFunc(entries, func(entry string) bool { return keys[key(entry)] })
}

func inside(entries []string, keys map[string]bool, key func(string) string) []string {
	return pick(entries, keys, key, true)
}

func outside(entries []string, keys map[string]bool, key func(string) string) []string {
	return pick(entries, keys, key, false)
}

func pick(entries []string, keys map[string]bool, key func(string) string, listed bool) []string {
	var out []string
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		k := key(entry)
		if k == "" || seen[k] || keys[k] != listed {
			continue
		}
		seen[k] = true
		out = append(out, strings.TrimSpace(entry))
	}
	return out
}
