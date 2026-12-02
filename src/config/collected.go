package config

import (
	"net/netip"
	"strings"
	"time"
)

const CollectedIPTTL = 6 * time.Hour

func (c *IPBlockDetectConfig) Collects() bool {
	return c.Enabled && c.Action == "collect"
}

func (s *SetConfig) TargetIPs() []string {
	if !s.Targets.UseCollectedIPs || len(s.Targets.CollectedIPs) == 0 {
		return s.Targets.IpsToMatch
	}
	ips := make([]string, 0, len(s.Targets.IpsToMatch)+len(s.Targets.CollectedIPs))
	ips = append(ips, s.Targets.IpsToMatch...)
	return append(ips, s.Targets.CollectedIPs...)
}

func (s *SetConfig) HasTargetIPs() bool {
	return len(s.Targets.IpsToMatch) > 0 || s.Targets.UseCollectedIPs && len(s.Targets.CollectedIPs) > 0
}

func (c *Config) CollectedIPsInUse() bool {
	for _, set := range c.Sets {
		if set != nil && set.Enabled && (set.TCP.IPBlockDetect.Collects() || set.Targets.UseCollectedIPs) {
			return true
		}
	}
	return false
}

func (c *Config) CollectsReplies() bool {
	if c.Queue.IsDiscovery || c.Queue.Mode == "tun" {
		return false
	}
	for _, set := range c.Sets {
		if set != nil && set.Enabled && set.TCP.IPBlockDetect.Collects() && !set.Targets.UseCollectedIPs {
			return true
		}
	}
	return false
}

func (c *Config) CollectedDuplicateIPs() (ipv4, ipv6 []string, used bool) {
	seen := make(map[netip.Addr]struct{})
	for _, set := range c.Sets {
		if set == nil || !set.Enabled || !set.TCP.Duplicate.Enabled || !set.Targets.UseCollectedIPs {
			continue
		}
		used = true
		for _, raw := range set.Targets.CollectedIPs {
			ip, err := netip.ParseAddr(raw)
			if err != nil {
				continue
			}
			ip = ip.Unmap()
			if _, dup := seen[ip]; dup {
				continue
			}
			seen[ip] = struct{}{}
			if ip.Is4() {
				ipv4 = append(ipv4, ip.String())
			} else {
				ipv6 = append(ipv6, ip.String())
			}
		}
	}
	return ipv4, ipv6, used
}

func (c *Config) collectedDuplicateSetIDs() []string {
	var ids []string
	for _, set := range c.Sets {
		if set != nil && set.Enabled && set.TCP.Duplicate.Enabled && set.Targets.UseCollectedIPs {
			ids = append(ids, set.Id)
		}
	}
	return ids
}

func (c *Config) CollectedViewNeeded() bool {
	for _, set := range c.Sets {
		if len(set.Targets.CollectedIPs) > 0 || (set.Enabled && set.Targets.UseCollectedIPs || set.ReusesOwnCollected()) && !c.Queue.IsDiscovery {
			return true
		}
	}
	return false
}

const companionSuffix = "~reuse"

func CompanionSetID(producerID string) string {
	return producerID + companionSuffix
}

func ProducerSetID(id string) string {
	if producer, companion := strings.CutSuffix(id, companionSuffix); companion && producer != "" {
		return producer
	}
	return id
}

func reuseCompanion(producer *SetConfig) *SetConfig {
	companion := *producer
	companion.Id = CompanionSetID(producer.Id)
	companion.Group = ""
	companion.Hub = nil
	companion.Routing = RoutingConfig{}
	companion.Escalate = EscalateConfig{}
	companion.DNS = DNSConfig{}
	companion.Discovery = SetDiscoveryConfig{}
	companion.TCP.IPBlockDetect.Enabled = false
	t := &producer.Targets
	companion.Targets = TargetsConfig{
		UseCollectedIPs:      true,
		IPs:                  t.IPs,
		IpsToMatch:           t.IpsToMatch,
		GeoIpCategories:      t.GeoIpCategories,
		ASNs:                 t.ASNs,
		SourceIPs:            t.SourceIPs,
		sourceIPPrefixes:     t.sourceIPPrefixes,
		sourceIPExclusions:   t.sourceIPExclusions,
		SourceDevices:        t.SourceDevices,
		SourceDevicesExclude: t.SourceDevicesExclude,
		IPPriority:           t.IPPriority,
		IPVersion:            t.IPVersion,
	}
	return &companion
}

func collectedOriginSets(sets []*SetConfig) []*SetConfig {
	companions := make(map[string]*SetConfig)
	for _, set := range sets {
		if producer := ProducerSetID(set.Id); producer != set.Id {
			companions[producer] = set
		}
	}
	if len(companions) == 0 {
		return sets
	}
	out := make([]*SetConfig, 0, len(sets)-len(companions))
	for _, set := range sets {
		if ProducerSetID(set.Id) != set.Id {
			continue
		}
		if companion := companions[set.Id]; companion != nil && set.ReusesOwnCollected() {
			restored := *set
			ct := &companion.Targets
			restored.Targets.IPs, restored.Targets.IpsToMatch, restored.Targets.GeoIpCategories, restored.Targets.ASNs = ct.IPs, ct.IpsToMatch, ct.GeoIpCategories, ct.ASNs
			restored.MSSClamp = companion.MSSClamp
			set = &restored
		}
		out = append(out, set)
	}
	return out
}

func (c *Config) Origin() *Config {
	if c != nil && c.viewOf != nil && c.viewAt == c {
		return c.viewOf
	}
	return c
}

func (c *Config) WithCollectedIPs(ips []string) *Config {
	return c.WithCollectedIPsFrom(ips, c.producers)
}

func (c *Config) WithCollectedIPsFrom(ips []string, producers map[string]string) *Config {
	if !c.CollectedViewNeeded() {
		return c
	}
	sets := c.Sets
	if c.viewOf != nil {
		sets = collectedOriginSets(sets)
	}
	view := *c
	view.viewOf, view.viewAt, view.producers = c.Origin(), &view, nil
	for _, raw := range ips {
		if producer := producers[raw]; producer != "" {
			if view.producers == nil {
				view.producers = make(map[string]string)
			}
			view.producers[raw] = producer
		}
	}
	own := make(map[string]bool)
	var companions []*SetConfig
	for _, set := range sets {
		if set.ReusesOwnCollected() {
			own[set.Id] = c.OwnReuseActive(set)
		}
	}
	view.Sets = make([]*SetConfig, len(sets), len(sets)+len(own))
	for i, set := range sets {
		copySet := *set
		copySet.Targets.CollectedIPs = nil
		if set.Enabled && set.Targets.UseCollectedIPs && !c.Queue.IsDiscovery {
			copySet.Targets.CollectedIPs = c.collectedFor(set, ips, func(raw string) bool {
				producer := producers[raw]
				_, scoped := own[producer]
				return !scoped && ProducerSetID(producer) == producer
			})
		}
		if set.ReusesOwnCollected() && own[set.Id] {
			companion := reuseCompanion(set)
			companion.Targets.CollectedIPs = c.collectedFor(companion, ips, func(raw string) bool { return ProducerSetID(producers[raw]) == set.Id })
			companions = append(companions, companion)
			if set.DeclaresIPTargets() {
				copySet.MSSClamp.Enabled = false
			}
			copySet.Targets.IPs, copySet.Targets.IpsToMatch, copySet.Targets.GeoIpCategories, copySet.Targets.ASNs = nil, nil, nil, nil
		}
		view.Sets[i] = &copySet
	}
	view.Sets = append(view.Sets, companions...)
	return &view
}

func (c *Config) collectedFor(set *SetConfig, ips []string, takes func(string) bool) []string {
	var out []string
	for _, raw := range ips {
		ip, err := netip.ParseAddr(raw)
		if err != nil || !takes(raw) {
			continue
		}
		version := uint8(4)
		if ip.Is6() {
			version = 6
		}
		if c.IPFamilyEnabled(ip.Is6()) && set.MatchesIPVersion(version) {
			out = append(out, raw)
		}
	}
	return out
}
