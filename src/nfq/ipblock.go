package nfq

import (
	"net"
	"slices"
	"strconv"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/sni"
)

const (
	dnsTypeA      = 1
	dnsTypeCNAME  = 5
	dnsTypeAAAA   = 28
	dnsTypeDS     = 43
	dnsTypeDNSKEY = 48
	dnsTypeSVCB   = 64
	dnsTypeHTTPS  = 65
	dnsTypeIXFR   = 251
	dnsTypeAXFR   = 252
	dnsTypeANY    = 255
)

func pinnedNameLeaksThrough(qtype uint16) bool {
	switch qtype {
	case dnsTypeCNAME, dnsTypeSVCB, dnsTypeHTTPS, dnsTypeANY:
		return true
	}
	return false
}

func (w *Worker) pinnedAnswer(set *config.SetConfig, query []byte, domain string) []byte {
	if set == nil || len(query) == 0 {
		return nil
	}
	key, pins := set.DNS.PinnedEntry(domain)
	if asked := config.NormalizePinDomain(domain); key != "" && key != asked {
		w.pinAliases.noteName(asked)
	}
	if len(pins) == 0 && len(set.DNS.Pins) > 0 {
		var merged []string
		for _, name := range w.pinAliases.pinsFor(domain) {
			if named := set.DNS.PinnedAddresses(name); len(named) > 0 {
				log.Tracef("DNS pin: %s is an alias of %s, answering it from that pin (set: %s)", dns.SafeName(domain), dns.SafeName(name), set.Name)
				merged = append(merged, named...)
			}
		}
		pins = merged
	}
	if len(pins) == 0 {
		return nil
	}

	qtype, ok := dns.QuestionType(query)
	if !ok {
		return nil
	}
	if qtype != dnsTypeA && qtype != dnsTypeAAAA {
		if pinnedNameLeaksThrough(qtype) {
			return w.emptyPinnedAnswer(set, query, domain, qtype)
		}
		return nil
	}
	want6 := qtype == dnsTypeAAAA

	family := make([]net.IP, 0, len(pins))
	unblocked := make([]net.IP, 0, len(pins))
	live := make([]net.IP, 0, len(pins))
	for _, pin := range pins {
		ip := net.ParseIP(pin)
		if ip == nil {
			continue
		}
		if (ip.To4() == nil) != want6 || slices.ContainsFunc(family, ip.Equal) {
			continue
		}
		family = append(family, ip)
		key := ip.String()
		if (synDetectEnabled(set) && w.ipHealth != nil && w.ipHealth.IsDead(key)) || w.bans.bannedIP(ip) {
			continue
		}
		unblocked = append(unblocked, ip)
		if !set.Routing.Enabled && w.pinHealth != nil && w.pinHealth.isDead(key) {
			continue
		}
		live = append(live, ip)
	}
	if len(family) == 0 {
		if want6 {
			return w.emptyPinnedAnswer(set, query, domain, qtype)
		}
		return nil
	}
	if len(unblocked) == 0 {
		log.Warnf("DNS pin: every pinned address for %s is unreachable or banned, passing the query through (set: %s)", domain, set.Name)
		return nil
	}
	if len(live) == 0 {
		log.Tracef("DNS pin: every pinned address for %s failed the reachability check, answering with them anyway (set: %s)", domain, set.Name)
		live = unblocked
	}

	return dns.BuildAnswerFromIPs(query, config.DefaultDNSPinTTLSec, live)
}

func (w *Worker) emptyPinnedAnswer(set *config.SetConfig, query []byte, domain string, qtype uint16) []byte {
	empty := dns.BuildEmptyAnswer(query)
	if empty == nil {
		return nil
	}
	log.Tracef("DNS pin: answering the %s query for %s empty, the pin list is authoritative for the name (set: %s)", dnsTypeName(qtype), domain, set.Name)
	return empty
}

func (w *Worker) unaliasPinnedAnswer(cfg *config.Config, set *config.SetConfig, attributed bool, domain, clientMac string, resp []byte, overTCP bool, from ...*ingressScope) ([]byte, *config.SetConfig) {
	if set == nil || len(resp) == 0 {
		return nil, nil
	}
	pins := set
	if !attributed {
		if esc := w.escalatedSetFor(cfg, set, domain, clientMac, scopeFrom(from).filter()); esc != nil {
			pins = esc
		}
	}
	if len(pins.DNS.Pins) == 0 {
		return nil, nil
	}
	if !attributed && clientMac == "" && len(pins.Targets.SourceDevices) > 0 {
		return nil, nil
	}
	maxSize := 0
	if overTCP {
		maxSize = dns.MaxTCPMessageSize
	}
	out := dns.WithoutPinnedAlias(resp, func(name string) bool {
		pin, _ := pins.DNS.PinnedEntry(name)
		return pin != ""
	}, config.DefaultDNSPinTTLSec, maxSize)
	if out == nil {
		return nil, nil
	}
	log.Tracef("DNS pin: removed the alias of %s from the resolver's answer, so a resolver on the network cannot cache it and bypass the pin (set: %s)", dns.SafeName(domain), pins.Name)
	return out, pins
}

func dnsTypeName(qtype uint16) string {
	switch qtype {
	case dnsTypeA:
		return "A"
	case dnsTypeCNAME:
		return "CNAME"
	case dnsTypeAAAA:
		return "AAAA"
	case dnsTypeSVCB:
		return "SVCB"
	case dnsTypeHTTPS:
		return "HTTPS"
	case dnsTypeANY:
		return "ANY"
	}
	return "type " + strconv.Itoa(int(qtype))
}

func (w *Worker) applyPinnedAnswer(cfg *config.Config, set *config.SetConfig, clientIP net.IP, domain string, pinned []byte) string {
	action, _ := w.applyPinnedAnswerAwait(cfg, set, clientIP, domain, pinned, true)
	return action
}

func (w *Worker) applyPinnedAnswerAwait(cfg *config.Config, set *config.SetConfig, clientIP net.IP, domain string, pinned []byte, learn bool) (string, []<-chan struct{}) {
	ips := dns.ParseResponseIPs(pinned)
	if len(ips) == 0 {
		return dnsActionPinEmpty, nil
	}
	w.storeHostHints(clientIP, set, domain, ips)
	var routeWaits []<-chan struct{}
	if learn {
		routeWaits, _ = learnAnswerAwait(cfg, set, ips)
	}
	log.Infof("DNS pin: answering %s with %s (set: %s)", domain, ips[0], set.Name)
	return dnsActionPin, routeWaits
}

func synDetectEnabled(set *config.SetConfig) bool {
	return set != nil && set.TCP.IPBlockDetect.Enabled && !set.TCP.IPBlockDetect.Collects() && set.TCP.IPBlockDetect.SynDetect
}

func synTrackingEnabled(set *config.SetConfig) bool {
	if set == nil {
		return false
	}
	return synDetectEnabled(set) || set.Escalate.Active()
}

func (w *Worker) handleSynBan(vc *verdictCtx, pkt *pktInfo, cfg *config.Config, set *config.SetConfig, sport, dport uint16) bool {
	if w == nil || cfg == nil || cfg.Queue.IsDiscovery || !banEnforced(set) || !w.bans.banned(pkt.dst, dport) {
		return false
	}

	host, _, _ := w.hostForDest(cfg, pkt.srcStr, pkt.dstStr, pkt.srcMac, dport, vc.scope.filter())
	log.LogConnection("TCP", set.Name, host, pkt.srcStr, sport, "", pkt.dstStr, dport, pkt.srcMac, "", "ipblock-ban")

	observeFlow(cfg, pkt, sport, dport, set, host)

	w.resetClientSyn(pkt)
	vc.drop()
	return true
}

func (w *Worker) handleSynHealth(vc *verdictCtx, pkt *pktInfo, cfg *config.Config, set *config.SetConfig, sport, dport uint16) bool {
	if w == nil || w.ipHealth == nil || cfg == nil || cfg.Queue.IsDiscovery || !synTrackingEnabled(set) {
		return false
	}

	ibd := &set.TCP.IPBlockDetect

	if !w.ipHealth.IsDead(pkt.dstStr) {
		timeout := time.Duration(ibd.TimeoutMs) * time.Millisecond
		if timeout <= 0 {
			timeout = 3000 * time.Millisecond
		}
		w.ipHealth.RecordSyn(pkt.dstStr, dport, int(cfg.MainInjectedMark()), ibd.ResolvedSynThreshold(), timeout)
		return false
	}

	host, hostTLS, hostIP := w.hostForDest(cfg, pkt.srcStr, pkt.dstStr, pkt.srcMac, dport, vc.scope.filter())

	if set.Escalate.Active() && host != "" && !routingBlocks(cfg.GetSetById(set.Escalate.To)) {
		if next := w.tryEscalate(cfg, set, host, pkt.srcMac, pkt.dst, escalateReasonDeadIP, hostTLS, hostIP, vc.scope); next != nil {
			log.LogConnection("TCP", set.Name, host, pkt.srcStr, sport, "", pkt.dstStr, dport, pkt.srcMac, "", "escalate->"+next.Name)
		}
	}

	if !synDetectEnabled(set) {
		return false
	}

	log.LogConnection("TCP", set.Name, host, pkt.srcStr, sport, "", pkt.dstStr, dport, pkt.srcMac, "", "ipblock-syn")

	observeFlow(cfg, pkt, sport, dport, set, host)

	w.resetClientSyn(pkt)
	vc.drop()
	return true
}

func (w *Worker) hostForDest(cfg *config.Config, clientIP, destIP, srcMac string, dport uint16, keep ...sni.SetFilter) (string, uint16, uint8) {
	if w == nil {
		return "", 0, 0
	}
	_, host, tlsVersion, ipVersion := w.lookupHostHint(cfg, clientIP, destIP, srcMac, dport, keep...)
	return host, tlsVersion, ipVersion
}

func (w *Worker) recordDestAlive(serverIP, clientIP string, isSynAck bool) {
	if w == nil || w.ipHealth == nil {
		return
	}
	if !isSynAck {
		w.ipHealth.RecordResponse(serverIP)
		return
	}
	w.ipHealth.RecordHandshake(serverIP)

	if w.goodIPs == nil || clientIP == "" {
		return
	}
	if _, host, ok := w.hostHints.Lookup(clientIP, serverIP); ok && host != "" {
		ip := net.ParseIP(serverIP)
		if w.bans.bannedIP(ip) {
			return
		}
		w.goodIPs.Remember(host, ip)
	}
}

func (w *Worker) healingSet(cfg *config.Config, set *config.SetConfig) bool {
	if cfg == nil || set == nil || cfg.Queue.IsDiscovery {
		return false
	}
	ibd := &set.TCP.IPBlockDetect
	return ibd.Enabled && !ibd.Collects() && ibd.HealDNS
}

func (w *Worker) filterDNSAnswer(cfg *config.Config, set *config.SetConfig, domain, clientMac string, resp []byte, overTCP bool, from ...*ingressScope) ([]byte, string, *config.SetConfig) {
	return w.filterDNSAnswerFor(cfg, set, set, true, domain, clientMac, resp, overTCP, from...)
}

func (w *Worker) filterDNSAnswerFor(cfg *config.Config, set, pinSet *config.SetConfig, attributed bool, domain, clientMac string, resp []byte, overTCP bool, from ...*ingressScope) ([]byte, string, *config.SetConfig) {
	if w == nil || len(resp) == 0 {
		return nil, "", nil
	}
	out := resp
	var unaliasedBy *config.SetConfig
	if unaliased, actor := w.unaliasPinnedAnswer(cfg, pinSet, attributed, domain, clientMac, resp, overTCP, from...); unaliased != nil {
		out = unaliased
		unaliasedBy = actor
	} else if echless, actor := w.stripECHKeys(cfg, set, domain, clientMac, resp, overTCP, false, from...); echless != nil {
		return echless, dnsActionECHStripped, actor
	}

	healed := false
	stripped := false
	if curated := w.healDeadAddresses(cfg, set, domain, out, overTCP); curated != nil {
		out = curated
		healed = true
	}
	if ipv4Only := w.stripIPv6Addresses(cfg, set, domain, out, overTCP); ipv4Only != nil {
		out = ipv4Only
		stripped = true
	}

	switch {
	case healed && stripped:
		return out, dnsActionHealStripped, set
	case healed:
		return out, dnsActionHeal, set
	case stripped:
		return out, dnsActionIPv6Stripped, set
	case unaliasedBy != nil:
		return out, dnsActionAliasStripped, unaliasedBy
	}
	return nil, "", nil
}

func addedAnswerIPs(before, after []byte) []net.IP {
	had := dns.ParseResponseIPs(before)
	var added []net.IP
	for _, ip := range dns.ParseResponseIPs(after) {
		if !slices.ContainsFunc(had, ip.Equal) {
			added = append(added, ip)
		}
	}
	return added
}

func ipv6AnswersKept(cfg *config.Config, set *config.SetConfig) bool {
	if cfg == nil || set == nil {
		return true
	}
	if cfg.Queue.IsDiscovery {
		return true
	}
	if set.DNS.StripAAAA && set.Targets.IPVersion != "6" {
		return false
	}
	if cfg.System.DNS.KeepIPv6Answers || cfg.Queue.IPv6Enabled && !cfg.IPv6Uncaptured() {
		return true
	}
	return set.Targets.IPVersion == "6"
}

func (w *Worker) stripIPv6Addresses(cfg *config.Config, set *config.SetConfig, domain string, resp []byte, overTCP bool) []byte {
	if len(resp) == 0 || ipv6AnswersKept(cfg, set) {
		return nil
	}

	maxSize := 0
	if overTCP {
		maxSize = dns.MaxTCPMessageSize
	}

	out, verdict := dns.FilterAnswerIPs(resp, 0, maxSize, func(ip net.IP) bool {
		return ip.To4() == nil
	})

	switch verdict {
	case dns.FilterRewritten:
		log.Tracef("DNS IPv4 fallback: dropped the IPv6 addresses from the answer for %s, so the client connects over IPv4 (set: %s)", domain, set.Name)
		return out
	case dns.FilterAllDropped:
		empty := dns.BuildEmptyAnswer(resp)
		if empty == nil {
			log.Warnf("DNS IPv4 fallback: could not rebuild the answer for %s without its IPv6 addresses, passing the original through (set: %s)", domain, set.Name)
			return nil
		}
		log.Tracef("DNS IPv4 fallback: the answer for %s carries IPv6 addresses only, answering empty so the client asks for IPv4 (set: %s)", domain, set.Name)
		return empty
	case dns.FilterTooLarge:
		log.Warnf("DNS IPv4 fallback: the IPv4-only answer for %s would not fit the response size the client allows, passing the original through (set: %s)", domain, set.Name)
	}
	return nil
}

func (w *Worker) healDeadAddresses(cfg *config.Config, set *config.SetConfig, domain string, resp []byte, overTCP bool) []byte {
	if w == nil || len(resp) == 0 || cfg == nil || set == nil || cfg.Queue.IsDiscovery {
		return nil
	}
	healDead := w.ipHealth != nil && w.healingSet(cfg, set)
	dropBanned := w.bans.any()
	if !healDead && !dropBanned {
		return nil
	}

	maxSize := 0
	if overTCP {
		maxSize = dns.MaxTCPMessageSize
	}

	dead := func(ip net.IP) bool { return healDead && w.ipHealth.IsDead(ip.String()) }
	banned := func(ip net.IP) bool { return dropBanned && w.bans.bannedIP(ip) }
	sawDead, sawBanned := false, false

	ttlCap := set.TCP.IPBlockDetect.ResolvedHealTTL()
	out, verdict := dns.FilterAnswerIPs(resp, ttlCap, maxSize, func(ip net.IP) bool {
		if dead(ip) {
			sawDead = true
			return true
		}
		if banned(ip) {
			sawBanned = true
			return true
		}
		return false
	})
	what := healedKind(sawDead, sawBanned)

	switch verdict {
	case dns.FilterTooLarge:
		log.Warnf("DNS heal: the curated answer for %s would not fit the response size the client allows, passing the original through (set: %s)", domain, set.Name)
	case dns.FilterRewritten:
		log.Infof("DNS heal: dropped %s addresses from the answer for %s (set: %s)", what, domain, set.Name)
		return out
	case dns.FilterAllDropped:
		qtype, ok := dns.QuestionType(resp)
		if !ok {
			return nil
		}
		live := make([]net.IP, 0, 4)
		for _, ip := range w.goodIPs.Lookup(domain, qtype == dnsTypeAAAA) {
			if !dead(ip) && !w.bans.bannedIP(ip) {
				live = append(live, ip)
			}
		}
		if len(live) > 0 {
			if built := dns.BuildAnswerFromIPs(resp, ttlCap, live); built != nil {
				log.Warnf("DNS heal: every address the answer for %s carries is %s, answering with %s instead (set: %s)", domain, what, live[0], set.Name)
				return built
			}
		}
		log.Warnf("DNS heal: every address for %s is %s and no usable one has been seen for it, passing the answer through unchanged (set: %s)", domain, what, set.Name)
	}
	return nil
}

func healedKind(dead, banned bool) string {
	switch {
	case dead && banned:
		return "unreachable or banned"
	case banned:
		return "banned"
	}
	return "unreachable"
}
