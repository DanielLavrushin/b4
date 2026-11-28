package config

import (
	"fmt"
	"net/netip"
	"sync/atomic"
)

var runningEngineTUN atomic.Bool

func SetRunningEngineTUN(on bool) { runningEngineTUN.Store(on) }

func RunningEngineTUN() bool { return runningEngineTUN.Load() }

func (s *SetConfig) ReusesWSSize() bool {
	return s != nil && s.Enabled && s.TCP.WSSizeReuse.Enabled && !s.ReusesOwnCollected()
}

func (s *SetConfig) ReusesOwnCollected() bool {
	if s == nil || !s.Enabled || !s.TCP.IPBlockDetect.Collects() || !s.TCP.WSSizeReuse.Enabled {
		return false
	}
	t := &s.Targets
	return !t.UseCollectedIPs && !t.DomainOnly && (len(t.SNIDomains) > 0 || len(t.GeoSiteCategories) > 0)
}

func (c *Config) ReuseAwaitsCollectedIPs(s *SetConfig) bool {
	if s == nil || s.Routing.Mode != RoutingModeWSReuse || !s.Targets.UseCollectedIPs {
		return false
	}
	if t := &s.Targets; len(t.IPs) > 0 || len(t.GeoIpCategories) > 0 || len(t.ASNs) > 0 {
		return false
	}
	if ProducerSetID(s.Id) != s.Id {
		return true
	}
	for _, set := range c.Sets {
		if set != nil && set.Enabled && set.TCP.IPBlockDetect.Collects() && !set.Targets.UseCollectedIPs && !set.ReusesOwnCollected() {
			return true
		}
	}
	return false
}

func (c *Config) OwnReuseActive(set *SetConfig) bool {
	return c != nil && set.ReusesOwnCollected() && c.WSReuseInactiveReason() == ""
}

func (c *Config) WSReuseInactiveReason() string {
	switch {
	case c == nil:
		return ""
	case c.Queue.IsDiscovery:
		return "discovery"
	case c.Queue.Mode == "tun" || RunningEngineTUN():
		return "tun"
	case c.System.Tables.SkipSetup:
		return "skip_setup"
	case c.MainInjectedMark()&uint(SelfDialRelayMark) != 0:
		return "queue_mark"
	}
	return ""
}

func (c *Config) WSReuseActive(set *SetConfig) bool {
	return c != nil && set.ReusesWSSize() && c.WSReuseInactiveReason() == ""
}

func (c *Config) wsReuseInactiveCause(reason string) string {
	switch reason {
	case "tun":
		return "the engine is TUN"
	case "skip_setup":
		return "Skip IPTables/NFTables Setup is on"
	case "queue_mark":
		return fmt.Sprintf("the queue mark 0x%x shares bits with 0x%x, the mark of its relay connections", c.MainInjectedMark(), SelfDialRelayMark)
	}
	return ""
}

func (c *Config) reuseRoutingSets(sets []*SetConfig) []*SetConfig {
	var out []*SetConfig
	for i, set := range sets {
		if !c.WSReuseActive(set) {
			if out != nil {
				out = append(out, set)
			}
			continue
		}
		if out == nil {
			out = append(make([]*SetConfig, 0, len(sets)), sets[:i]...)
		}
		view := *set
		view.Routing = RoutingConfig{Enabled: true, Mode: RoutingModeWSReuse}
		view.Targets = set.Targets
		view.Targets.DomainsToMatch = nil
		view.Targets.IpsToMatch = nil
		for _, address := range set.Targets.IpsToMatch {
			prefix, err := netip.ParsePrefix(address)
			if err != nil {
				if ip, e := netip.ParseAddr(address); e == nil {
					prefix = netip.PrefixFrom(ip, ip.BitLen())
				}
			}
			if prefix.IsValid() && (set.Targets.IPVersion == "" || (set.Targets.IPVersion == "4") == prefix.Addr().Is4()) {
				view.Targets.IpsToMatch = append(view.Targets.IpsToMatch, address)
			}
		}
		out = append(out, &view)
	}
	if out == nil {
		return sets
	}
	return out
}

func (c *Config) validateWSReuse(v *validator) {
	for i, set := range c.Sets {
		refusals := len(v.fields)
		reuse := &set.TCP.WSSizeReuse
		if reuse.MaxAgeSeconds == 0 {
			reuse.MaxAgeSeconds = DefaultWSReuseMaxAgeSeconds
		}
		if reuse.MaxAgeSeconds < 1 || reuse.MaxAgeSeconds > MaxWSReuseMaxAgeSeconds {
			v.addf(fmt.Sprintf("sets[%d].tcp.wssize_reuse.max_age_seconds", i), "wssize_reuse_age_range", map[string]any{"set": set.Name, "value": reuse.MaxAgeSeconds, "min": 1, "max": MaxWSReuseMaxAgeSeconds}, "set %q: Reuse WSSIZE connection warm validity %d is outside 1-%d seconds", set.Name, reuse.MaxAgeSeconds, MaxWSReuseMaxAgeSeconds)
		}
		own := set.ReusesOwnCollected()
		if !own && !set.ReusesWSSize() {
			continue
		}
		if !set.TCP.WSSize.Rewrites() || set.TCP.WSSize.Window == 0 {
			v.addf(fmt.Sprintf("sets[%d].tcp.wssize.window", i), "wssize_reuse_window", map[string]any{"set": set.Name}, "set %q: Reuse WSSIZE connection needs tcp.wssize on with a window above 0", set.Name)
		}
		t := &set.Targets
		named := t.DomainOnly || len(t.SNIDomains) > 0 || len(t.GeoSiteCategories) > 0
		if !own && !named && !set.DeclaresIPTargets() {
			v.addf(fmt.Sprintf("sets[%d].targets.ip", i), "wssize_reuse_targets", map[string]any{"set": set.Name}, "set %q: Reuse WSSIZE connection needs IP targets: addresses, GeoIP categories, ASNs or collected IPs", set.Name)
		}
		if !own && named {
			v.addf(fmt.Sprintf("sets[%d].targets.sni_domains", i), "wssize_reuse_domains", map[string]any{"set": set.Name}, "set %q: Reuse WSSIZE connection works with domain targets only while the set collects detected IPs itself: turn on tcp.ip_block_detect with action collect and turn targets.domain_only and targets.use_collected_ips off, or remove the domains and GeoSite categories and turn targets.domain_only off", set.Name)
		}
		if set.Targets.TLSVersion != "" {
			v.addf(fmt.Sprintf("sets[%d].targets.tls", i), "wssize_reuse_tls", map[string]any{"set": set.Name}, "set %q: Reuse WSSIZE connection does not work with a TLS version filter", set.Name)
		}
		if !c.IsTCPPort(443) || !set.MatchesTCPDPort(443) {
			v.addf(fmt.Sprintf("sets[%d].tcp.dport_filter", i), "wssize_reuse_port", map[string]any{"set": set.Name}, "set %q: Reuse WSSIZE connection needs TCP port 443, which the port filter leaves out", set.Name)
		}
		if set.Routing.Enabled || set.TCP.Duplicate.Enabled || set.Escalate.To != "" {
			v.addf(fmt.Sprintf("sets[%d].tcp.wssize_reuse", i), "wssize_reuse_conflict", map[string]any{"set": set.Name}, "set %q: Reuse WSSIZE connection does not work together with routing, packet duplication or escalation in the same set", set.Name)
		}
		if len(v.fields) > refusals {
			continue
		}
		cause := c.wsReuseInactiveCause(c.WSReuseInactiveReason())
		switch {
		case cause == "":
		case own:
			warnEgressGatewayOnce("Set '%s': Reuse WSSIZE connection does nothing while %s, so the set collects nothing and its connections get its usual strategy without the real TCP window", set.Name, cause)
		default:
			warnEgressGatewayOnce("Set '%s': Reuse WSSIZE connection does nothing while %s; the set's connections get its usual strategy", set.Name, cause)
		}
	}
}

func wsReuseRoutingShape(c *Config) []string {
	var ids []string
	for _, set := range c.Sets {
		switch {
		case ProducerSetID(set.Id) != set.Id:
		case c.WSReuseActive(set):
			ids = append(ids, set.Id)
		case c.OwnReuseActive(set):
			ids = append(ids, CompanionSetID(set.Id))
		}
	}
	return ids
}
