package handler

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/nfq"
	"github.com/daniellavrushin/b4/sni"
	"github.com/daniellavrushin/b4/tlsgen"
	"github.com/daniellavrushin/b4/utils"
)

const (
	setPreviewBodyLimit    = 8 << 20
	setPreviewSampleDomain = "www.example.com"
	previewHostInvalid     = "invalid"
)

var setPreviewSlot = make(chan struct{}, 1)

type SetPreviewRequest struct {
	Set          json.RawMessage `json:"set"`
	AddressKnown bool            `json:"address_known"`
	Host         string          `json:"host"`
	UDPSample    string          `json:"udp_sample,omitempty"`
	Seed         int64           `json:"seed,omitempty"`
}

type SetPreviewResponse struct {
	Domain        string `json:"domain"`
	HostMatch     string `json:"host_match,omitempty"`
	QUICHostMatch string `json:"quic_host_match,omitempty"`
	EscalatedFrom string `json:"escalated_from,omitempty"`
	TakenBy       string `json:"taken_by,omitempty"`
	QUICTakenBy   string `json:"quic_taken_by,omitempty"`
	*nfq.Preview
}

// @Summary Preview the packets a set sends
// @Description Runs b4's packet engine on a ClientHello that b4 generates for host, or for the set's first plain domain (www.example.com when it has none) when host is empty, and returns, without sending anything, every packet the engine would put on the wire for the SYN and for the ClientHello over TCP, and for a QUIC Initial to UDP port 443 that carries the same ClientHello, each with its cause, timing, TTL, checksum and position, plus the byte layout of the sample hello and of the Initial. A fake packet whose payload is a TLS ClientHello carries its own layout and sni. The set in the body may be unsaved. address_known draws a TCP connection whose address b4 already knows at the SYN, which turns on the SYN-stage settings for a set that matches by domain; syn_changes tells whether the set has settings that change these packets there, and without them a set that matches by domain is drawn as if the address were known. host_match tells how the set takes a host its domains miss: address when it lists addresses, so the drawing is of a connection to one of them; learned when it takes the host only at an address it learned for one of its domains; tls_filter when the TLS 1.3 sample is outside its TLS filter, so the drawing is of a connection to an address the set knows whose ClientHello goes out in one segment that only the window settings change; none when the set does not handle the host; escalated when the set that the engine picks for the host for at least one device and IP version, by domain, set order, source filters and IP version filters, escalates it to this set, directly or over a chain of up to 8 steps where every set is enabled, none before this one blocks, and the source filters of each set have a device or an address in common with those of the set before it and of the first one (another set limited to some devices that lists the same domain is not taken into account), so the drawing is of a connection escalated from that first set, with this set's settings whatever its own targets, TLS filter and Port Filters, and escalated_from names the first set; invalid when host is not a host name and the drawing is the one for an empty host. With an empty host, a set with no plain domain and no addresses draws the first plain domain for which the engine picks a set whose escalation reaches this one. quic_host_match tells the same for the QUIC Initial: quic_by_sni when filter_quic sni leaves it unchanged at learned addresses, quic_routed or quic_refused when Traffic Routing routes or refuses it there, escalated as for host_match. The draft's Port Filters are read the way saving writes them. port_filter marks a TCP drawing of a set whose TCP Port Filter leaves out 443 and that neither routes nor blocks by address: the set does not take the connection, both stages go out unchanged and host_match is left empty unless it is none or invalid. outside_tls_filter marks a TCP drawing whose TLS 1.3 sample is outside the set's TLS filter, so its ClientHello goes out in one segment that only the window settings change: with host_match tls_filter, or for any host when the set has no domains, takes connections by address or TCP port, and does not block, route or duplicate them. udp is drawn when the set has a UDP Port Filter or handles only calls (udp.filter_l7): one sample datagram that is not QUIC, game (64 bytes), stun (a STUN Binding Request) or discord (a Discord IP discovery packet), picked by udp_sample or, when it is empty or unknown, discord for a set that selects the discord class, stun for another set that handles only calls and game for any other set; sent to the first port of the UDP Port Filter other than 53 (port 0 when there is none, for a set that handles only calls, which then takes no datagram and draws none; without a usable port any other set gets no udp). It carries the sample, port, len and byte layout, the set's udp.mode, match (port, calls, address for a datagram to one of the set's addresses, learned for an address the set learned for one of its domains, none when domain-only matching takes no datagram), route (blocked, routed or refused, with no packets) or pass (calls_pass, calls_other, calls_no_ports without a UDP Port Filter, calls_dns_port when it lists only port 53, block_port) when the datagram is not changed, the packets b4 sends for it (fake datagrams first, then the datagram whole; nothing for drop and reject), truncated and fake_payload_len. taken_by is the name of the set that gets the drawn host's TCP connection to port 443 in place of this one, by domain, set order, TLS filter and IP version filter, with this set read as enabled and at its place in the list (first when it is not saved yet); quic_taken_by tells the same for QUIC to UDP port 443. Each is empty when the other set's Port Filter for that protocol leaves out 443. Both are empty for the www.example.com sample, when this set gets the host over an IP version b4 handles, when it gets it by escalation, when it lists addresses and ip_priority keeps them from the other set, and when the sets that list the host most specifically are limited to some devices or, for a block set, to some source interfaces. When one set takes the host over IPv4 and another over IPv6, the IPv4 one is named. sni in the TCP and QUIC drawings is the name that the bytes from sni_start to sni_end spell, as sni from sni_start on is in a fake packet, which ClientHello Mutation can change. Shuffled orders, random positions, delays, windows, sequence numbers and pool picks are one draw per call when seed is empty or 0; the same seed gives the same draw, so an edit changes only what it changes. Random names in fake packets are drawn on every call. Previews run one at a time.
// @Tags Sets
// @Accept json
// @Produce json
// @Param body body SetPreviewRequest true "The set to preview"
// @Success 200 {object} SetPreviewResponse
// @Security BearerAuth
// @Router /sets/preview [post]
func (api *API) handleSetPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, setPreviewBodyLimit)
	var req SetPreviewRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, ErrInvalidJSON())
		return
	}
	set := config.NewSetConfig()
	if len(req.Set) > 0 {
		if err := json.Unmarshal(req.Set, &set); err != nil {
			writeAPIError(w, ErrInvalidJSON())
			return
		}
	}
	set.Enabled = true
	api.initializeSetDefaults(&set)
	cfg := api.getCfg()
	set.TCP.DPortFilter, set.UDP.DPortFilter = utils.NormalizePorts(set.TCP.DPortFilter), utils.NormalizePorts(set.UDP.DPortFilter)
	previewTargets(&set)
	set.NormalizeStrategy()
	payloads := config.Config{ConfigPath: cfg.ConfigPath, Sets: []*config.SetConfig{&set}}
	payloads.LoadCapturePayloads()

	select {
	case setPreviewSlot <- struct{}{}:
		defer func() { <-setPreviewSlot }()
	case <-r.Context().Done():
		return
	}
	domain, hostMatch, quicHostMatch := setPreviewSampleDomain, "", ""
	typed := strings.TrimSpace(req.Host)
	host, drawn := previewHost(typed)
	invalid := typed != "" && !drawn
	if !drawn {
		host, drawn = previewDomain(&set)
	}
	if !drawn && !set.DeclaresIPTargets() {
		host, drawn = api.previewEscalatedSample(cfg, &set)
	}
	var from, quicTaker *config.SetConfig
	if drawn {
		domain = host
		hostMatch, quicHostMatch, from, quicTaker = api.previewHostMatch(cfg, &set, host)
	}
	hello, err := tlsgen.GenerateTLSClientHello(domain)
	if err != nil {
		writeJsonError(w, http.StatusInternalServerError, "could not build a sample ClientHello")
		return
	}
	set.EscalatedTo = from != nil
	addressKnown := req.AddressKnown || hostMatch == nfq.HostMatchAddress || hostMatch == nfq.HostMatchLearned || hostMatch == nfq.HostMatchTLSFilter
	p := nfq.RunPreview(&set, hello, nfq.PreviewOptions{AddressKnown: addressKnown, TUN: config.RunningEngineTUN(), HelloOutsideTLSFilter: hostMatch == nfq.HostMatchTLSFilter, EscalatedFrom: from, QUICTaker: quicTaker, UDPSample: req.UDPSample, Seed: req.Seed})
	switch {
	case invalid:
		hostMatch = previewHostInvalid
	case p.PortFilter && hostMatch != nfq.HostMatchNone:
		hostMatch = ""
	}
	resp := SetPreviewResponse{Domain: domain, HostMatch: hostMatch, QUICHostMatch: quicHostMatch, Preview: p}
	if drawn {
		resp.TakenBy, resp.QUICTakenBy = api.previewTakenBy(cfg, &set, domain)
	}
	if from != nil {
		resp.EscalatedFrom, resp.TakenBy = from.Name, ""
	}
	if nfq.PreviewEscalatesQUIC(quicTaker) {
		resp.QUICTakenBy = ""
	}
	setJsonHeader(w)
	_ = json.NewEncoder(w).Encode(resp)
}

func previewTargets(set *config.SetConfig) {
	t := &set.Targets
	t.DomainsToMatch = append(slices.Clone(t.SNIDomains), t.GeoSiteCategories...)
	t.IpsToMatch = append(append(slices.Clone(t.IPs), t.GeoIpCategories...), t.ASNs...)
	set.UDPPortRanges = config.ParsePortRanges(set.UDP.DPortFilter)
}

func previewDomain(set *config.SetConfig) (string, bool) {
	for _, entry := range set.Targets.SNIDomains {
		if host, ok := previewPlainDomain(entry); ok {
			return host, true
		}
	}
	return "", false
}

func previewPlainDomain(entry string) (string, bool) {
	value, isRegex := sni.ParseDomainEntry(entry)
	if isRegex {
		return "", false
	}
	return previewHost(strings.TrimPrefix(value, "*."))
}

func previewHost(raw string) (string, bool) {
	host, err := sni.HostToASCII(checkDomainHost(raw))
	if err != nil {
		return "", false
	}
	host = sni.NormalizeDomain(host)
	if len(host) > maxCheckDomainLength || !strings.Contains(host, ".") {
		return "", false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if label == "" || len(label) > 63 || strings.ContainsFunc(label, notHostNameByte) {
			return "", false
		}
	}
	if !strings.ContainsFunc(labels[len(labels)-1], notDigit) {
		return "", false
	}
	return host, true
}

func notDigit(r rune) bool {
	return r < '0' || r > '9'
}

func notHostNameByte(r rune) bool {
	return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_'
}

func (api *API) previewHostMatch(cfg *config.Config, set *config.SetConfig, host string) (tcp, quic string, from, quicTaker *config.SetConfig) {
	if t := &set.Targets; (len(t.SNIDomains) > 0 || len(t.GeoSiteCategories) > 0) && !api.previewListsHost(set, host) {
		tcp, quic = nfq.PreviewUnlistedHost(set)
	}
	from, quicTaker = api.previewEscalatedBy(cfg, set, host)
	if from == nil {
		return tcp, quic, nil, nil
	}
	if previewTakesHTTPS(from) {
		tcp = nfq.HostMatchEscalated
	}
	if nfq.PreviewEscalatesQUIC(quicTaker) {
		quic = nfq.HostMatchEscalated
	}
	return tcp, quic, from, quicTaker
}

func (api *API) previewListsHost(set *config.SetConfig, host string) bool {
	return previewDomainsMatch(set, set.Targets.SNIDomains, host) || previewDomainsMatch(set, api.previewMatchDomains(set), host)
}

func (api *API) previewMatchDomains(set *config.SetConfig) []string {
	domains := slices.Clone(set.Targets.SNIDomains)
	if api.geodataManager != nil && api.geodataManager.IsGeositeConfigured() {
		for _, category := range set.Targets.GeoSiteCategories {
			if found, err := api.geodataManager.LoadGeositeCategory(category); err == nil {
				domains = append(domains, found...)
			}
		}
	}
	return domains
}

func previewEscalators(cfg *config.Config, set *config.SetConfig) []*config.SetConfig {
	var from []*config.SetConfig
	for _, s := range cfg.Sets {
		if s == nil || !s.Enabled || set.Id == "" || s.Id == set.Id || !previewEscalationReaches(cfg, s, set) {
			continue
		}
		if tcp, quic := nfq.PreviewTakes443(s); tcp || quic {
			from = append(from, s)
		}
	}
	return from
}

func previewEscalationReaches(cfg *config.Config, from, set *config.SetConfig) bool {
	step := from
	for hop := 0; hop < nfq.MaxEscalationHops && step.Escalate.Active(); hop++ {
		next := set
		if step.Escalate.To != set.Id {
			next = cfg.GetSetById(step.Escalate.To)
		}
		if next == nil || !next.Enabled || step.Routing.Enabled && config.RoutingIsBlock(step.Routing.Mode) || !sni.SourcesOverlap(step, next) || !sni.SourcesOverlap(from, next) {
			return false
		}
		if next == set {
			return true
		}
		step = next
	}
	return false
}

func (api *API) previewEscalatedBy(cfg *config.Config, set *config.SetConfig, host string) (from, quicTaker *config.SetConfig) {
	for _, from := range previewEscalators(cfg, set) {
		if owners := api.previewOwners(cfg, set, from); owners.takes(from, host) {
			if quicTaker = owners.quicTaker(host); quicTaker != nil && quicTaker.Id == set.Id {
				quicTaker = nil
			}
			return from, quicTaker
		}
	}
	return nil, nil
}

type previewOwners struct {
	sets     *sni.SuffixSet
	limited  map[string]bool
	versions []uint8
}

func (o previewOwners) owner(host string, version uint8, takesPort sni.SetFilter) *config.SetConfig {
	_, owner := o.sets.MatchSNIWithSourceTLS(host, "", tls.VersionTLS13, version, func(s *config.SetConfig) bool { return !o.limited[s.Id] && takesPort.Keeps(s) })
	return owner
}

func previewTakesHTTPS(set *config.SetConfig) bool {
	tcp, _ := nfq.PreviewTakes443(set)
	return tcp
}

func previewTakesQUIC(set *config.SetConfig) bool {
	_, quic := nfq.PreviewTakes443(set)
	return quic
}

func (o previewOwners) takes(from *config.SetConfig, host string) bool {
	return slices.ContainsFunc(o.versions, func(version uint8) bool {
		first, https := o.owner(host, version, nil), o.owner(host, version, previewTakesHTTPS)
		return first != nil && first.Id == from.Id || https != nil && https.Id == from.Id
	})
}

func (o previewOwners) quicTaker(host string) *config.SetConfig {
	var taker *config.SetConfig
	for _, version := range o.versions {
		if owner := o.owner(host, version, previewTakesQUIC); owner != nil && !nfq.PreviewEscalatesQUIC(taker) {
			taker = owner
		}
	}
	return taker
}

func (api *API) previewOwners(cfg *config.Config, draft, from *config.SetConfig) previewOwners {
	var scoped, open []*config.SetConfig
	owners, placed := previewOwners{limited: map[string]bool{}}, false
	for _, s := range cfg.Sets {
		if s != nil && s.Id == draft.Id {
			s, placed = draft, true
		}
		if s == nil || !s.Enabled {
			continue
		}
		judged := s == draft || s.Id == from.Id
		owners.limited[s.Id] = !judged && (s.HasSourceFilter() || s.BlockRoutingScoped())
		if judged && s.HasSourceFilter() {
			scoped = append(scoped, api.previewOwnerProbe(s))
		} else {
			open = append(open, api.previewOwnerProbe(s))
		}
	}
	if !placed && draft.HasSourceFilter() {
		scoped = append(scoped, api.previewOwnerProbe(draft))
	} else if !placed {
		open = append(open, api.previewOwnerProbe(draft))
	}
	for _, version := range []uint8{4, 6} {
		if cfg.IPFamilyEnabled(version == 6) {
			owners.versions = append(owners.versions, version)
		}
	}
	owners.sets = sni.NewSuffixSet(append(scoped, open...))
	return owners
}

func (api *API) previewTakenBy(cfg *config.Config, draft *config.SetConfig, host string) (string, string) {
	live, listed, rivals := api.engineMatcher(), config.Config{Queue: cfg.Queue}, 0
	place := func(sets []*config.SetConfig, id string) int {
		return slices.IndexFunc(sets, func(s *config.SetConfig) bool { return s != nil && s.Id == id })
	}
	if place(cfg.Sets, draft.Id) < 0 {
		listed.Sets = append(listed.Sets, draft)
	}
	for _, s := range cfg.Sets {
		switch {
		case s == nil:
		case s.Id == draft.Id:
			listed.Sets = append(listed.Sets, s)
		case s.Enabled && live.SetHasDomain(s.Id, host):
			listed.Sets = append(listed.Sets, s)
			rivals++
		}
	}
	if rivals == 0 {
		return "", ""
	}
	owners := api.previewOwners(&listed, draft, draft)
	keepsAddresses := draft.DeclaresIPTargets() && draft.IPPriorityApplies()
	taker := func(takesPort sni.SetFilter) string {
		name := ""
		for _, version := range owners.versions {
			owner := owners.owner(host, version, func(s *config.SetConfig) bool { return s.Id == draft.Id || takesPort(s) })
			if owner == nil {
				continue
			}
			if owner.Id == draft.Id || keepsAddresses && (draft.HasSourceFilter() || place(listed.Sets, draft.Id) < place(listed.Sets, owner.Id)) {
				return ""
			}
			if name == "" {
				name = owner.Name
			}
		}
		return name
	}
	return taker(previewTakesHTTPS), taker(previewTakesQUIC)
}

func (api *API) previewOwnerProbe(set *config.SetConfig) *config.SetConfig {
	probe := *set
	probe.Targets.DomainsToMatch = api.previewMatchDomains(set)
	probe.Targets.IpsToMatch = nil
	probe.Targets.SourceDevices, probe.Targets.SourceIPs = nil, nil
	return &probe
}

func (api *API) previewEscalatedSample(cfg *config.Config, set *config.SetConfig) (string, bool) {
	for _, from := range previewEscalators(cfg, set) {
		owners := api.previewOwners(cfg, set, from)
		for _, entry := range api.previewMatchDomains(from) {
			if host, ok := previewPlainDomain(entry); ok && owners.takes(from, host) {
				return host, true
			}
		}
	}
	return "", false
}

func previewDomainsMatch(set *config.SetConfig, domains []string, host string) bool {
	probe := *set
	probe.Enabled = true
	probe.Targets.DomainsToMatch = domains
	return setMatchedBy(sni.NewSuffixSet([]*config.SetConfig{&probe}), host, 443) != nil
}
