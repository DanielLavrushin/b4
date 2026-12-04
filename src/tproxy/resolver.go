package tproxy

import (
	"net"
	"sync/atomic"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/sni"
)

type NameSource interface {
	ObservedNames(client, dst net.IP) dns.NameMatches
	LearnedName(dst net.IP, setID string) string
	SetHasDomain(setID, host string) bool
	WantNames(wanted bool)
}

type SetMatcher interface {
	PassOnSet(host string, dst net.IP, dport uint16, srcMAC string, applies sni.SetFilter, takes func(set *config.SetConfig, byName bool) bool) (*config.SetConfig, bool)
}

type Resolver struct {
	matcher atomic.Pointer[sni.SuffixSet]
	names   *dns.NameCache
}

type NameAbove interface {
	NameListedAbove(setID, host, srcMAC string, tlsVersion uint16, client, dst net.IP, dport uint16) (*config.SetConfig, string)
}

var (
	_ SetMatcher = (*Resolver)(nil)
	_ NameAbove  = (*Resolver)(nil)
)

func NewResolver(names *dns.NameCache) *Resolver {
	return &Resolver{names: names}
}

func (r *Resolver) Set(m *sni.SuffixSet) {
	r.matcher.Store(m)
}

func (r *Resolver) ObservedNames(client, dst net.IP) dns.NameMatches {
	return r.names.Lookup(client, dst)
}

func (r *Resolver) LearnedName(dst net.IP, setID string) string {
	m := r.matcher.Load()
	if m == nil || dst == nil {
		return ""
	}
	matched, set, domain := m.MatchLearnedIP(dst)
	if !matched || set == nil || set.Id != setID {
		return ""
	}
	return domain
}

func (r *Resolver) SetHasDomain(setID, host string) bool {
	return r.matcher.Load().SetHasDomain(setID, host)
}

func (r *Resolver) NameListedAbove(setID, host, srcMAC string, tlsVersion uint16, client, dst net.IP, dport uint16) (*config.SetConfig, string) {
	m := r.matcher.Load()
	if m == nil || host == "" || dst == nil {
		return nil, ""
	}
	owner := m.DomainOwner(host, srcMAC, tlsVersion, ipVersionOf(dst), sni.SourceIPFilter(client))
	if owner == nil || config.ProducerSetID(owner.Id) == config.ProducerSetID(setID) || !m.ListedBefore(owner.Id, setID) ||
		!owner.MatchesTCPDPort(dport) || !passOnApplies(owner, srcMAC, isRouterClient(client)) {
		return nil, ""
	}
	listed, _, ones := m.MatchIPWithSourceDetail(dst, srcMAC, func(set *config.SetConfig) bool { return set.Id == setID })
	if !listed || ones < 0 {
		return owner, ""
	}
	bits := 128
	if v4 := dst.To4(); v4 != nil {
		dst, bits = v4, 32
	}
	mask := net.CIDRMask(ones, bits)
	return owner, (&net.IPNet{IP: dst.Mask(mask), Mask: mask}).String()
}

func (r *Resolver) PassOnSet(host string, dst net.IP, dport uint16, srcMAC string, applies sni.SetFilter, takes func(set *config.SetConfig, byName bool) bool) (*config.SetConfig, bool) {
	m := r.matcher.Load()
	if m == nil {
		return nil, false
	}
	if applies == nil {
		applies = sni.SourceIPFilter(nil)
	}
	if host != "" {
		if named, set := m.MatchSNIWithSource(host, srcMAC, applies); named {
			if holder := addressHolder(m, set, dst, dport, srcMAC, applies); holder != nil {
				if passOnEligible(holder, false) && takes(holder, false) {
					return holder, false
				}
				return nil, false
			}
			if takes(set, true) {
				return set, true
			}
		}
	}
	if dst == nil {
		return nil, false
	}
	eligible := func(set *config.SetConfig) bool { return applies(set) && passOnEligible(set, false) }
	if listed, set := m.MatchIPWithSource(dst, srcMAC, eligible); listed && takes(set, false) {
		return set, false
	}
	return nil, false
}

func addressHolder(m *sni.SuffixSet, nameSet *config.SetConfig, dst net.IP, dport uint16, srcMAC string, keep sni.SetFilter) *config.SetConfig {
	if dst == nil {
		return nil
	}
	listed, addrSet, prefix := m.MatchIPWithSourceDetail(dst, srcMAC, keep)
	if listed && m.AddressHolds(addrSet, prefix, nameSet, srcMAC) &&
		addrSet.MatchesTCPDPort(dport) && addrSet.MatchesIPVersion(ipVersionOf(dst)) {
		return addrSet
	}
	return nil
}

func ipVersionOf(ip net.IP) uint8 {
	if ip.To4() != nil {
		return 4
	}
	return 6
}

func (r *Resolver) WantNames(wanted bool) {
	r.names.SetWanted(wanted)
}
