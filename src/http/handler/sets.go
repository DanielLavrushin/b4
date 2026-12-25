package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/sni"
	"github.com/daniellavrushin/b4/utils"
	"github.com/daniellavrushin/b4/watchdog"
	"github.com/google/uuid"
)

type SetWithRevision struct {
	*config.SetConfig
	Revision string `json:"revision,omitempty"`
}

func withRevision(set *config.SetConfig) SetWithRevision {
	return SetWithRevision{SetConfig: set, Revision: watchdog.SetRevision(set)}
}

func (api *API) RegisterSetsApi() {
	api.mux.HandleFunc("/api/sets", api.handleSets)
	api.mux.HandleFunc("/api/sets/targeted-domains", api.handleTargetedDomains)
	api.mux.HandleFunc("/api/sets/check-domain", api.handleCheckDomain)
	api.mux.HandleFunc("/api/sets/preview", api.handleSetPreview)
	api.mux.HandleFunc("/api/sets/{id}", api.handleSetById)
	api.mux.HandleFunc("/api/sets/reorder", api.handleReorderSets)
	api.mux.HandleFunc("/api/sets/{id}/add-domain", api.handleSetDomains)
	api.mux.HandleFunc("/api/sets/batch-delete", api.handleBatchDeleteSets)
	api.mux.HandleFunc("/api/sets/batch-set-enabled", api.handleBatchSetEnabled)
	api.mux.HandleFunc("/api/sets/batch-set-group", api.handleBatchSetGroup)
	api.mux.HandleFunc("/api/sets/import", api.handleImportSets)
}

// @Summary List all targeted domains from enabled sets
// @Tags Sets
// @Produce json
// @Success 200 {array} string
// @Security BearerAuth
// @Router /sets/targeted-domains [get]
func (api *API) handleTargetedDomains(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	domains := make(map[string]bool)
	for _, set := range api.getCfg().Sets {
		if !set.Enabled {
			continue
		}
		for _, d := range set.Targets.DomainsToMatch {
			domains[d] = true
		}
	}

	result := make([]string, 0, len(domains))
	for d := range domains {
		result = append(result, d)
	}

	setJsonHeader(w)
	json.NewEncoder(w).Encode(result)
}

type SetDomainMatch struct {
	Domain   string `json:"domain"`
	SetName  string `json:"set_name"`
	SetId    string `json:"set_id"`
	Via      string `json:"via"`
	Relation string `json:"relation"`
	Entry    string `json:"entry"`
	Enabled  bool   `json:"enabled"`
	Handles  bool   `json:"handles,omitempty"`
}

type DomainReassignment struct {
	Domain  string `json:"domain"`
	SetName string `json:"set_name"`
	SetId   string `json:"set_id"`
}

func canonicalDomainSet(domains []string) map[string]bool {
	claimed := make(map[string]bool, len(domains))
	for _, domain := range domains {
		if canonical := sni.CanonicalDomainEntry(domain); canonical != "" {
			claimed[canonical] = true
		}
	}
	return claimed
}

func splitClaimedDomains(set *config.SetConfig, claimed map[string]bool) (kept, removed []string) {
	kept = make([]string, 0, len(set.Targets.SNIDomains))
	for _, entry := range set.Targets.SNIDomains {
		canonical := sni.CanonicalDomainEntry(entry)
		if canonical != "" && claimed[canonical] {
			removed = append(removed, canonical)
			continue
		}
		kept = append(kept, entry)
	}
	return kept, removed
}

func domainsHeldByEnabledSets(sets []*config.SetConfig, domains []string) []DomainReassignment {
	claimed := canonicalDomainSet(domains)
	if len(claimed) == 0 {
		return nil
	}
	var held []DomainReassignment
	for _, set := range sets {
		if set == nil || !set.Enabled {
			continue
		}
		_, removed := splitClaimedDomains(set, claimed)
		for _, domain := range removed {
			held = append(held, DomainReassignment{Domain: domain, SetName: set.Name, SetId: set.Id})
		}
	}
	return held
}

func setsGivingWay(cfg *config.Config, set *config.SetConfig, domains []string) ([]*config.SetConfig, []string) {
	if !set.HasPortFilter() {
		return cfg.Sets, domains
	}
	index := slices.Index(cfg.Sets, set)
	if index < 0 || !set.Enabled || set.HasSourceFilter() || set.Routing.Enabled && set.RoutingSourceScoped() {
		return nil, nil
	}
	ports := sni.CapturedPorts(cfg)
	var giving []*config.SetConfig
	kept := make(map[string]bool)
	for _, higher := range cfg.Sets[:index] {
		if higher == nil || !higher.Enabled || higher.HasSourceFilter() {
			continue
		}
		if higher.IPPriorityApplies() && higher.HasTargetIPs() || slices.ContainsFunc(higher.Targets.SNIDomains, isDomainPattern) {
			return nil, nil
		}
		listed := make(map[string]int)
		for _, entry := range higher.Targets.DomainsToMatch {
			listed[sni.CanonicalDomainEntry(entry)]++
			if !isDomainPattern(entry) {
				continue
			}
			for _, domain := range domains {
				if relation, _ := sni.MatchDomainEntry(entry, domain); relation != sni.RelationNone {
					kept[sni.CanonicalDomainEntry(domain)] = true
				}
			}
		}
		if ports.Covered(set, higher) {
			giving = append(giving, higher)
			for _, entry := range higher.Targets.SNIDomains {
				listed[sni.CanonicalDomainEntry(entry)]--
			}
		}
		for domain, times := range listed {
			if times > 0 {
				kept[domain] = true
			}
		}
	}
	return giving, slices.DeleteFunc(slices.Clone(domains), func(domain string) bool { return kept[sni.CanonicalDomainEntry(domain)] })
}

func isDomainPattern(entry string) bool {
	_, isRegex := sni.ParseDomainEntry(entry)
	return isRegex
}

func (api *API) claimDomains(cfg *config.Config, set *config.SetConfig, domains []string) []DomainReassignment {
	giving, given := setsGivingWay(cfg, set, domains)
	return api.releaseDomainsFromOtherSets(giving, set.Id, given)
}

func (api *API) releaseDomainsFromOtherSets(sets []*config.SetConfig, keepSetId string, domains []string) []DomainReassignment {
	claimed := canonicalDomainSet(domains)
	if len(claimed) == 0 {
		return nil
	}

	var moved []DomainReassignment
	for _, set := range sets {
		if set == nil || set.Id == keepSetId || !set.Enabled {
			continue
		}

		kept, removed := splitClaimedDomains(set, claimed)
		if len(removed) == 0 {
			continue
		}

		set.Targets.SNIDomains = kept
		api.loadTargetsForSetCached(set)

		for _, domain := range removed {
			moved = append(moved, DomainReassignment{Domain: domain, SetName: set.Name, SetId: set.Id})
		}
		log.Infof("Set '%s': released %v to the set being applied (a domain listed in several enabled sets resolves by config order)", set.Name, removed)

		if len(set.Targets.DomainsToMatch) == 0 && len(set.Targets.IpsToMatch) == 0 {
			log.Warnf("Set '%s' no longer targets any domain or IP", set.Name)
		}
	}

	return moved
}

type CoveredSet struct {
	SetId       string   `json:"set_id"`
	SetName     string   `json:"set_name"`
	Domains     []string `json:"domains"`
	GeoSite     []string `json:"geosite"`
	GeoIP       []string `json:"geoip"`
	ASNs        []string `json:"asns"`
	Idle        bool     `json:"idle"`
	Replaceable bool     `json:"replaceable"`
}

func setsInOtherUse(cfg *config.Config) map[string]bool {
	used := make(map[string]bool)
	for _, set := range []*config.SetConfig{cfg.TelegramUpstreamSet(), cfg.AIUpstreamSet()} {
		if set != nil {
			used[set.Id] = true
		}
	}
	for _, set := range cfg.Sets {
		if set != nil && set.Enabled && set.Escalate.Active() && set.Escalate.To != set.Id {
			used[set.Escalate.To] = true
		}
	}
	return used
}

type formerOwner struct {
	coverage *sni.Coverage
	place    int
}

type coverScope struct {
	sets  []*config.SetConfig
	ports sni.Ports
	used  map[string]bool
}

func coverScopeOf(cfg *config.Config) coverScope {
	return coverScope{sets: cfg.Sets, ports: sni.CapturedPorts(cfg), used: setsInOtherUse(cfg)}
}

func setsCoveredBy(before, after coverScope, ownerId string, formerIds ...string) []CoveredSet {
	covered := []CoveredSet{}
	index := slices.IndexFunc(after.sets, func(set *config.SetConfig) bool { return set != nil && set.Id == ownerId })
	if index < 0 {
		return covered
	}
	previous := make(map[string]*config.SetConfig, len(before.sets))
	place := make(map[string]int, len(before.sets))
	for i, set := range before.sets {
		if set != nil {
			previous[set.Id] = set
			place[set.Id] = i
		}
	}
	var formers []formerOwner
	for _, id := range formerIds {
		if set := previous[id]; id != "" && set != nil {
			formers = append(formers, formerOwner{coverage: sni.CoverageOf(set, before.ports), place: place[id]})
		}
	}
	owner := after.sets[index]
	now, alone := sni.CoverageOf(owner, after.ports), sni.CoverageOf(nil, before.ports)
	below := after.sets[index+1:]
	for i, set := range below {
		if set == nil {
			continue
		}
		earlier := previous[set.Id]
		was := alone.Of(earlier)
		for _, former := range formers {
			if earlier != nil && former.place < place[set.Id] {
				was = was.Join(former.coverage.Before(earlier, owner))
			}
		}
		taken := now.Of(set)
		was.Idle = was.Idle && !before.used[set.Id]
		taken.Idle = taken.Idle && !after.used[set.Id]
		cover := taken.Since(was)
		if cover.Empty() {
			continue
		}
		covered = append(covered, CoveredSet{
			SetId:       set.Id,
			SetName:     set.Name,
			Domains:     append([]string{}, cover.Domains...),
			GeoSite:     append([]string{}, cover.GeoSite...),
			GeoIP:       append([]string{}, cover.GeoIP...),
			ASNs:        append([]string{}, cover.ASNs...),
			Idle:        cover.Idle,
			Replaceable: cover.Idle && !slices.ContainsFunc(below[:i], now.YieldsTo),
		})
		if len(cover.Domains)+len(cover.GeoSite)+len(cover.GeoIP)+len(cover.ASNs) > 0 {
			log.Infof("Set '%s': set '%s' is earlier in the list and now matches its domains %v, geosite %v, geoip %v, ASNs %v", set.Name, owner.Name, cover.Domains, cover.GeoSite, cover.GeoIP, cover.ASNs)
		}
		if cover.Idle {
			log.Warnf("Set '%s' no longer matches any connection: set '%s' is earlier in the list and lists every target it has", set.Name, owner.Name)
		}
	}
	return covered
}

const (
	maxCheckDomains      = 32
	maxCheckDomainLength = 253
)

func checkDomainHost(field string) string {
	field = strings.ToLower(strings.TrimSpace(strings.Trim(strings.TrimSpace(field), "\"'`")))
	if i := strings.Index(field, "://"); i > 0 && !strings.ContainsAny(field[:i], "/?#:") {
		u, err := url.Parse(field)
		if err != nil {
			return ""
		}
		return u.Hostname()
	}
	if host := strings.Trim(field, "[]"); net.ParseIP(host) != nil {
		return host
	}
	if host, _, err := net.SplitHostPort(field); err == nil && net.ParseIP(host) != nil {
		return host
	}
	if i := strings.IndexAny(field, "/:?#"); i >= 0 {
		return field[:i]
	}
	return field
}

// parseCheckDomains normalises and de-duplicates the requested domains, capped
// at maxCheckDomains. The second return value reports whether the cap dropped
// anything, so callers can say so instead of answering for a shorter list than
// they were given.
func parseCheckDomains(raw string) ([]string, bool) {
	fields := utils.SplitKeepingURLs(raw, func(r rune) bool {
		return r == ',' || r == '|' || r == ';' || unicode.IsSpace(r)
	})

	seen := make(map[string]bool, len(fields))
	domains := make([]string, 0, len(fields))
	truncated := false
	for _, field := range fields {
		domain := sni.NormalizeDomain(checkDomainHost(field))
		if domain == "" || len(domain) > maxCheckDomainLength || seen[domain] {
			continue
		}
		seen[domain] = true
		if len(domains) >= maxCheckDomains {
			truncated = true
			break
		}
		domains = append(domains, domain)
	}

	return domains, truncated
}

// @Summary Check which sets match a domain
// @Tags Sets
// @Produce json
// @Param domain query string true "Domain to check, several separated by comma or whitespace"
// @Param exclude query string false "Set ID to exclude"
// @Success 200 {array} SetDomainMatch
// @Security BearerAuth
// @Router /sets/check-domain [get]
func (api *API) handleCheckDomain(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	domains, _ := parseCheckDomains(r.URL.Query().Get("domain"))
	excludeId := r.URL.Query().Get("exclude")

	if len(domains) == 0 {
		writeJsonError(w, http.StatusBadRequest, "domain parameter required")
		return
	}

	setJsonHeader(w)
	json.NewEncoder(w).Encode(api.matchDomainsToSets(domains, excludeId))
}

func (api *API) matchDomainsToSets(domains []string, excludeId string) []SetDomainMatch {
	byDomain := make(map[string][]SetDomainMatch, len(domains))
	exactRank := sni.RelationExact.Priority()
	normalized := make([]string, len(domains))
	for i, domain := range domains {
		normalized[i] = sni.NormalizeDomain(domain)
	}

	for _, set := range api.getCfg().Sets {
		if excludeId != "" && set.Id == excludeId {
			continue
		}

		best := make(map[string]SetDomainMatch, len(domains))
		ranks := make(map[string]int, len(domains))

		consider := func(entry, via string) {
			value, isRegex := sni.ParseDomainEntry(entry)
			if value == "" {
				return
			}
			for i, domain := range domains {
				if ranks[domain] == exactRank {
					continue
				}
				relation, matched := sni.MatchParsedEntry(value, isRegex, normalized[i])
				rank := relation.Priority()
				if rank <= ranks[domain] {
					continue
				}
				ranks[domain] = rank
				best[domain] = SetDomainMatch{
					Domain:   domain,
					SetName:  set.Name,
					SetId:    set.Id,
					Via:      via,
					Relation: string(relation),
					Entry:    matched,
					Enabled:  set.Enabled,
				}
			}
		}

		manual := make(map[string]bool, len(set.Targets.SNIDomains))
		for _, entry := range set.Targets.SNIDomains {
			if canonical := sni.CanonicalDomainEntry(entry); canonical != "" {
				manual[canonical] = true
			}
			consider(entry, "manual")
		}

		for _, entry := range set.Targets.DomainsToMatch {
			canonical := sni.CanonicalDomainEntry(entry)
			if canonical == "" || manual[canonical] {
				continue
			}
			consider(entry, "geosite")
		}

		for _, domain := range domains {
			if ranks[domain] > 0 {
				byDomain[domain] = append(byDomain[domain], best[domain])
			}
		}
	}

	matcher := api.engineMatcher()
	matches := make([]SetDomainMatch, 0, len(domains))
	for _, domain := range domains {
		found := byDomain[domain]
		if owner := setMatchedBy(matcher, domain, 443); owner != nil {
			for i := range found {
				if found[i].SetId == owner.Id {
					found[i].Handles = true
					break
				}
			}
		}
		matches = append(matches, found...)
	}
	return matches
}

// @Summary Add domain to a set
// @Description The domains leave every other enabled set that lists them, and moved names them with those sets. With a port filter on the set, a domain leaves only sets higher in the list whose ports the filter covers, and only when no other set higher in the list would take it instead.
// @Tags Sets
// @Accept json
// @Produce json
// @Param id path string true "Set ID"
// @Param body body object true "domain or domains, optional pins. Discovery adds tested, the discovered set, and the dscp_path of its run: the set must still carry that strategy, and its traffic the path the run tested"
// @Success 200 {object} map[string]interface{}
// @Failure 404 {string} string
// @Failure 409 {object} APIError "code: similar_set_changed, fake_payload_missing, dscp_path_changed or dscp_rules_pending, when tested is given"
// @Security BearerAuth
// @Router /sets/{id}/add-domain [post]
func (api *API) handleSetDomains(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	setId := r.PathValue("id")

	var req struct {
		Domain   string              `json:"domain"`
		Domains  []string            `json:"domains"`
		Pins     map[string][]string `json:"pins"`
		Tested   *config.SetConfig   `json:"tested,omitempty"`
		DSCPPath *config.DSCPPath    `json:"dscp_path,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, ErrInvalidJSON())
		return
	}
	if !validDSCPPath(req.DSCPPath) {
		writeAPIError(w, ErrBadRequest(errDSCPPathRange.Error()))
		return
	}

	domains := make([]string, 0, len(req.Domains)+1)
	for _, raw := range append(append([]string{}, req.Domains...), req.Domain) {
		d := strings.TrimSpace(raw)
		if d != "" && !domainInList(domains, d) {
			domains = append(domains, d)
		}
	}
	if len(domains) == 0 {
		writeAPIError(w, ErrBadRequest("domain is required"))
		return
	}

	var moved []DomainReassignment
	oldCfg, newCfg, err := api.editConfig(func(next *config.Config) error {
		set := next.GetSetById(setId)
		if set == nil {
			return ErrNotFound("Set not found")
		}
		if req.Tested != nil {
			if !setsHaveSimilarConfig(set, req.Tested) {
				return errSimilarSetChanged(set.Name)
			}
			if err := fakePayloadRefusal(next, req.Tested); err != nil {
				return err
			}
			if err := dscpPathRefusal(next, set, req.Tested, req.DSCPPath); err != nil {
				return err
			}
		}
		addSNIDomains(set, domains)
		set.MergePins(req.Pins)
		moved = api.claimDomains(next, set, domains)
		return nil
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}

	if api.PerformSoftRestart(newCfg, oldCfg) {
		log.Infof("Soft restart completed successfully")
	}

	setJsonHeader(w)
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "moved": moved})
}

func addSNIDomains(set *config.SetConfig, domains []string) {
	for _, domain := range domains {
		if domainInList(set.Targets.SNIDomains, domain) {
			continue
		}
		set.Targets.SNIDomains = append(set.Targets.SNIDomains, domain)
		set.Targets.DomainsToMatch = append(set.Targets.DomainsToMatch, domain)
	}
}

func domainInList(list []string, domain string) bool {
	for _, existing := range list {
		if strings.EqualFold(strings.TrimSpace(existing), domain) {
			return true
		}
	}
	return false
}

// GET /api/sets - list all, POST /api/sets - create new
func (api *API) handleSets(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		api.listSets(w)
	case http.MethodPost:
		api.createSet(w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// GET/PUT/DELETE /api/sets/{id}
func (api *API) handleSetById(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeAPIError(w, ErrBadRequest("Set ID required"))
		return
	}

	switch r.Method {
	case http.MethodGet:
		api.getSet(w, id)
	case http.MethodPut:
		api.updateSet(w, r, id)
	case http.MethodDelete:
		api.deleteSet(w, id)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// @Summary List all sets
// @Description Each set carries a "revision": pass it back on PUT /sets/{id} to have a stale write refused with 409 set_changed.
// @Tags Sets
// @Produce json
// @Success 200 {array} SetWithRevision
// @Security BearerAuth
// @Router /sets [get]
func (api *API) listSets(w http.ResponseWriter) {
	setJsonHeader(w)
	sets := api.getCfg().Sets
	out := make([]SetWithRevision, 0, len(sets))
	for _, set := range sets {
		out = append(out, withRevision(set))
	}
	json.NewEncoder(w).Encode(out)
}

// @Summary Get a set by ID
// @Tags Sets
// @Produce json
// @Param id path string true "Set ID"
// @Success 200 {object} SetWithRevision
// @Failure 404 {string} string
// @Security BearerAuth
// @Router /sets/{id} [get]
func (api *API) getSet(w http.ResponseWriter, id string) {
	set := api.getCfg().GetSetById(id)
	if set == nil {
		writeAPIError(w, ErrNotFound("Set not found"))
		return
	}
	setJsonHeader(w)
	json.NewEncoder(w).Encode(withRevision(set))
}

// @Summary Create a new set
// @Description A field the body leaves out takes b4's set default, the value a config file or a set export means when it leaves the field out. The new set template (/ui/new-set-template) does not apply here: only the web interface's Create Set reads it. A set created without "enabled" is enabled. A "group" in the body is kept only when the new set lands next to a set of that group, or when no other set has it; otherwise the set starts without a group. A hub group stamp (hub.group_id, hub.group_version, hub.group_vote, hub.group_voted_at) in the body is dropped; the hub group endpoints write it.
// @Tags Sets
// @Accept json
// @Produce json
// @Param set body config.SetConfig true "Set configuration"
// @Param after query string false "ID of the set the new set goes right after; without it, or when no set has that ID, the new set goes first"
// @Success 201 {object} config.SetConfig
// @Security BearerAuth
// @Router /sets [post]
func (api *API) createSet(w http.ResponseWriter, r *http.Request) {
	set := config.NewSetConfig()
	if err := json.NewDecoder(r.Body).Decode(&set); err != nil {
		writeAPIError(w, ErrInvalidJSON())
		return
	}
	after := r.URL.Query().Get("after")

	set.Id = uuid.New().String()
	carryHubGroupStamp(&set, nil)
	log.Tracef("createSet: routing before defaults: enabled=%v, egress=%s, ttl=%d", set.Routing.Enabled, set.Routing.EgressInterface, set.Routing.IPTTLSeconds)
	api.initializeSetDefaults(&set)
	log.Tracef("createSet: routing after defaults: enabled=%v, egress=%s, ttl=%d", set.Routing.Enabled, set.Routing.EgressInterface, set.Routing.IPTTLSeconds)

	geoBefore := api.getCfg().System.Geo
	api.loadTargetsForSetCached(&set)

	oldCfg, newCfg, err := api.editConfig(func(next *config.Config) error {
		api.reloadTargetsIfGeoMoved(&set, geoBefore, next)
		next.Sets = insertSetAfter(next.Sets, &set, after)
		config.SettleSetGroup(next.Sets, slices.Index(next.Sets, &set))
		return nil
	})
	if err != nil {
		log.Errorf("Failed to save config after creating set: %v", err)
		writeAPIError(w, err)
		return
	}

	if api.PerformSoftRestart(newCfg, oldCfg) {
		log.Infof("Soft restart completed successfully")
	}

	log.Tracef("Created set '%s' (id: %s)", set.Name, set.Id)
	setJsonHeader(w)
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(set)
}

func insertSetAfter(sets []*config.SetConfig, set *config.SetConfig, afterID string) []*config.SetConfig {
	if afterID != "" {
		for i, s := range sets {
			if s != nil && s.Id == afterID {
				return slices.Insert(sets, i+1, set)
			}
		}
	}
	return append([]*config.SetConfig{set}, sets...)
}

func carryHubGroupStamp(set, stored *config.SetConfig) {
	if set.Hub == nil {
		return
	}
	from := &config.HubOrigin{}
	if stored != nil && stored.Hub != nil && stored.Hub.ID != "" && stored.Hub.ID == set.Hub.ID {
		from = stored.Hub
	}
	carryHubGroupOrigin(set.Hub, from)
}

func carryHubGroupOrigin(to, from *config.HubOrigin) {
	to.GroupID, to.GroupVersion, to.GroupVote, to.GroupVotedAt = from.GroupID, from.GroupVersion, from.GroupVote, from.GroupVotedAt
}

// @Summary Update a set
// @Description The body replaces the whole set. It must carry "name", "enabled" and "targets", otherwise the write is refused with 400 validation_failed and the set is left as it was. Any other field the body leaves out takes its set default, not the value the set had. When the body carries the "revision" the set was read with and the stored set has changed since, the write is refused with 409 set_changed. A body without a revision is accepted as before. The set keeps the group it is stored with whatever the body says, and a change of group does not change the revision: use POST /sets/batch-set-group to change it. The set keeps its hub group stamp (hub.group_id, hub.group_version, hub.group_vote, hub.group_voted_at) only while the body carries the hub id it is stored with, whatever stamp the body says; otherwise the stamp is dropped.
// @Tags Sets
// @Accept json
// @Produce json
// @Param id path string true "Set ID"
// @Param set body SetWithRevision true "Updated set configuration"
// @Success 200 {object} SetWithRevision
// @Failure 400 {object} APIError "code: validation_failed"
// @Failure 404 {string} string
// @Failure 409 {object} APIError "code: set_changed"
// @Security BearerAuth
// @Router /sets/{id} [put]
func (api *API) updateSet(w http.ResponseWriter, r *http.Request, id string) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeAPIError(w, ErrInvalidJSON())
		return
	}
	var probe struct {
		Revision string    `json:"revision"`
		Name     *string   `json:"name"`
		Enabled  *bool     `json:"enabled"`
		Targets  *struct{} `json:"targets"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		writeAPIError(w, ErrInvalidJSON())
		return
	}
	var missing []FieldError
	for _, key := range []struct {
		path    string
		present bool
	}{
		{"name", probe.Name != nil},
		{"enabled", probe.Enabled != nil},
		{"targets", probe.Targets != nil},
	} {
		if !key.present {
			missing = append(missing, FieldError{Path: key.path, Code: "required", Message: key.path + " is required"})
		}
	}
	if len(missing) > 0 {
		writeAPIError(w, ErrValidation("PUT replaces the whole set: send the full set, with its name, enabled and targets", missing...))
		return
	}
	revisionCheck := func(current *config.Config) error {
		if probe.Revision == "" {
			return nil
		}
		if set := current.GetSetById(id); set != nil && watchdog.SetRevision(set) != probe.Revision {
			return errSetChanged()
		}
		return nil
	}
	if err := revisionCheck(api.getCfg()); err != nil {
		writeAPIError(w, err)
		return
	}

	updated := config.NewSetConfig()
	if err := json.Unmarshal(body, &updated); err != nil {
		writeAPIError(w, ErrInvalidJSON())
		return
	}

	log.Tracef("updateSet: routing received: enabled=%v, egress=%s, ttl=%d", updated.Routing.Enabled, updated.Routing.EgressInterface, updated.Routing.IPTTLSeconds)

	updated.Id = id
	geoBefore := api.getCfg().System.Geo
	api.loadTargetsForSetCached(&updated)
	var oldCfg, newCfg *config.Config
	err = api.updateAndPushConfig(func(current *config.Config) (*config.Config, error) {
		if err := revisionCheck(current); err != nil {
			return nil, err
		}
		api.reloadTargetsIfGeoMoved(&updated, geoBefore, current)
		next := current.Clone()
		found := false
		for i, set := range next.Sets {
			if set.Id == id {
				updated.Group = set.Group
				carryHubGroupStamp(&updated, set)
				next.Sets[i] = &updated
				found = true
				break
			}
		}
		if !found {
			return nil, ErrNotFound("Set not found")
		}
		oldCfg, newCfg = current, next
		return next, nil
	})
	if err != nil {
		if !isRefusal(err) {
			log.Errorf("Failed to save config after updating set: %v", err)
		}
		writeAPIError(w, err)
		return
	}

	if api.PerformSoftRestart(newCfg, oldCfg) {
		log.Infof("Soft restart completed successfully")
	}

	log.Infof("Updated set '%s' (id: %s)", updated.Name, id)
	stored := newCfg.GetSetById(id)
	if stored == nil {
		stored = &updated
	}
	setJsonHeader(w)
	json.NewEncoder(w).Encode(withRevision(stored))
}

func errSetChanged() *APIError {
	return &APIError{
		Status:  http.StatusConflict,
		Code:    "set_changed",
		Message: "the set changed since it was loaded; reload it and apply the change again",
	}
}

// @Summary Delete a set
// @Tags Sets
// @Produce json
// @Param id path string true "Set ID"
// @Success 200 {object} map[string]interface{}
// @Failure 404 {string} string
// @Security BearerAuth
// @Router /sets/{id} [delete]
func (api *API) deleteSet(w http.ResponseWriter, id string) {
	oldCfg, newCfg, err := api.editConfig(func(next *config.Config) error {
		found := false
		filtered := make([]*config.SetConfig, 0, len(next.Sets))
		for _, set := range next.Sets {
			if set.Id == id {
				found = true
				continue
			}
			filtered = append(filtered, set)
		}
		if !found {
			return ErrNotFound("Set not found")
		}
		next.Sets = filtered
		return nil
	})
	if err != nil {
		if !isRefusal(err) {
			log.Errorf("Failed to save config after deleting set: %v", err)
		}
		writeAPIError(w, err)
		return
	}

	if api.PerformSoftRestart(newCfg, oldCfg) {
		log.Infof("Soft restart completed successfully")
	}

	log.Infof("Deleted set (id: %s)", id)
	setJsonHeader(w)
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
}

// @Summary Reorder sets
// @Description "set_ids" lists every set in its new place. "groups" is optional: it maps a set ID to that set's new group, an empty string for none, and is saved in the same write as the order. The sets of each group are then brought together at the place of the group's first set, so an order that would leave a group in two places is adjusted.
// @Tags Sets
// @Accept json
// @Produce json
// @Param body body object true "Ordered set IDs, and optionally new groups by set ID"
// @Success 200 {object} map[string]interface{}
// @Security BearerAuth
// @Router /sets/reorder [post]
func (api *API) handleReorderSets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		SetIds []string          `json:"set_ids"`
		Groups map[string]string `json:"groups"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, ErrInvalidJSON())
		return
	}

	oldCfg, newCfg, err := api.editConfig(func(next *config.Config) error {
		setMap := make(map[string]*config.SetConfig)
		for _, set := range next.Sets {
			setMap[set.Id] = set
		}
		reordered := make([]*config.SetConfig, 0, len(req.SetIds))
		listed := make(map[string]bool, len(req.SetIds))
		for _, id := range req.SetIds {
			set, ok := setMap[id]
			if !ok {
				continue
			}
			if listed[id] {
				return ErrBadRequest("Invalid set IDs")
			}
			listed[id] = true
			reordered = append(reordered, set)
		}
		if len(reordered) != len(next.Sets) {
			return ErrBadRequest("Invalid set IDs")
		}
		for id, group := range req.Groups {
			set, ok := setMap[id]
			if !ok {
				return ErrBadRequest("Invalid set IDs")
			}
			set.Group = config.NormalizeSetGroup(group)
		}
		next.Sets = config.GatherSetGroups(reordered)
		return nil
	})
	if err != nil {
		writeAPIError(w, err)
		return
	}

	if api.PerformSoftRestart(newCfg, oldCfg) {
		log.Infof("Soft restart completed successfully")
	}

	setJsonHeader(w)
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true})
}

func (api *API) initializeSetDefaults(set *config.SetConfig) {
	if set.Targets.IPs == nil {
		set.Targets.IPs = []string{}
	}
	if set.Targets.SNIDomains == nil {
		set.Targets.SNIDomains = []string{}
	}
	if set.Targets.GeoSiteCategories == nil {
		set.Targets.GeoSiteCategories = []string{}
	}
	if set.Targets.GeoIpCategories == nil {
		set.Targets.GeoIpCategories = []string{}
	}
	if set.Targets.ASNs == nil {
		set.Targets.ASNs = []string{}
	}
	if set.Targets.SourceIPs == nil {
		set.Targets.SourceIPs = []string{}
	}
	if set.Targets.SourceDevices == nil {
		set.Targets.SourceDevices = []string{}
	}
	if set.TCP.Win.Values == nil {
		set.TCP.Win.Values = []int{0, 1460, 8192, 65535}
	}
	if set.Faking.SNIMutation.FakeSNIs == nil {
		set.Faking.SNIMutation.FakeSNIs = []string{}
	}
	if set.Routing.SourceInterfaces == nil {
		set.Routing.SourceInterfaces = []string{}
	}
	if set.Discovery.URLs == nil {
		set.Discovery.URLs = []string{}
	}
	if set.Routing.IPTTLSeconds <= 0 {
		set.Routing.IPTTLSeconds = config.DefaultSetConfig.Routing.IPTTLSeconds
	}
}

func (api *API) retainGeoCaches(sets []*config.SetConfig) {
	if api.geodataManager == nil {
		return
	}

	geosite := []string{}
	geoip := []string{}
	for _, set := range sets {
		geosite = append(geosite, set.Targets.GeoSiteCategories...)
		geoip = append(geoip, set.Targets.GeoIpCategories...)
	}
	api.geodataManager.RetainCategories(geosite, geoip)
}

type targetExpansion struct {
	Domains        int
	IPs            int
	ASNIPs         int
	EmptyGeoSite   []string
	EmptyGeoIP     []string
	UnresolvedASNs []string
}

func (api *API) loadTargetsForSetCached(set *config.SetConfig) targetExpansion {
	domains := []string{}
	ips := []string{}
	var report targetExpansion

	for _, cat := range set.Targets.GeoSiteCategories {
		cached, err := api.geodataManager.LoadGeositeCategory(cat)
		if err != nil || len(cached) == 0 {
			report.EmptyGeoSite = append(report.EmptyGeoSite, cat)
			continue
		}
		domains = append(domains, cached...)
	}
	domains = append(domains, set.Targets.SNIDomains...)
	set.Targets.DomainsToMatch = domains

	for _, cat := range set.Targets.GeoIpCategories {
		cached, err := api.geodataManager.LoadGeoipCategory(cat)
		if err != nil || len(cached) == 0 {
			report.EmptyGeoIP = append(report.EmptyGeoIP, cat)
			continue
		}
		ips = append(ips, cached...)
	}

	if len(set.Targets.ASNs) > 0 {
		asnPrefixes, unresolved := config.ExpandASNs(set.Targets.ASNs, set.Targets.IPVersion)
		ips = append(ips, asnPrefixes...)
		report.ASNIPs = len(asnPrefixes)
		if len(unresolved) > 0 {
			report.UnresolvedASNs = unresolved
			log.Debugf("Set '%s': ASNs %v have no known prefixes yet, requesting a refresh", set.Name, unresolved)
			config.RequestASNRefresh()
		}
	}

	ips = append(ips, set.Targets.IPs...)
	set.Targets.IpsToMatch = ips

	report.Domains = len(domains)
	report.IPs = len(ips)
	return report
}

// @Summary Batch delete sets
// @Description restore is optional: domains to give back to the sets they were taken from, such as the moved list of a hub apply being undone, saved in the same write. A domain goes back to its set without being taken from any other set; an entry naming a set that is gone or being deleted is skipped.
// @Tags Sets
// @Accept json
// @Produce json
// @Param body body object true "Set IDs to delete, and optionally domains to restore"
// @Success 200 {object} map[string]interface{}
// @Security BearerAuth
// @Router /sets/batch-delete [post]
func (api *API) handleBatchDeleteSets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Ids     []string             `json:"ids"`
		Restore []DomainReassignment `json:"restore"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, ErrInvalidJSON())
		return
	}

	if len(req.Ids) == 0 {
		writeAPIError(w, ErrBadRequest("No set IDs provided"))
		return
	}

	toDelete := make(map[string]bool, len(req.Ids))
	for _, id := range req.Ids {
		toDelete[id] = true
	}

	deleted := 0
	oldCfg, newCfg, err := api.editConfig(func(next *config.Config) error {
		filtered := make([]*config.SetConfig, 0, len(next.Sets))
		for _, set := range next.Sets {
			if !toDelete[set.Id] {
				filtered = append(filtered, set)
			}
		}
		deleted = len(next.Sets) - len(filtered)
		if deleted == 0 {
			return ErrNotFound("No matching sets found")
		}
		next.Sets = filtered
		for _, back := range req.Restore {
			if set := next.GetSetById(back.SetId); set != nil && strings.TrimSpace(back.Domain) != "" {
				addSNIDomains(set, []string{strings.TrimSpace(back.Domain)})
			}
		}
		return nil
	})
	if err != nil {
		if !isRefusal(err) {
			log.Errorf("Failed to save config after batch deleting sets: %v", err)
		}
		writeAPIError(w, err)
		return
	}

	if api.PerformSoftRestart(newCfg, oldCfg) {
		log.Infof("Soft restart completed successfully")
	}

	log.Infof("Batch deleted %d sets", deleted)
	setJsonHeader(w)
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "deleted": deleted})
}

// @Summary Batch enable/disable sets
// @Tags Sets
// @Accept json
// @Produce json
// @Param body body object true "Set IDs and enabled flag"
// @Success 200 {object} map[string]interface{}
// @Security BearerAuth
// @Router /sets/batch-set-enabled [post]
func (api *API) handleBatchSetEnabled(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Ids     []string `json:"ids"`
		Enabled bool     `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, ErrInvalidJSON())
		return
	}

	if len(req.Ids) == 0 {
		writeAPIError(w, ErrBadRequest("No set IDs provided"))
		return
	}

	target := make(map[string]bool, len(req.Ids))
	for _, id := range req.Ids {
		target[id] = true
	}

	updated := 0
	oldCfg, newCfg, err := api.editConfig(func(next *config.Config) error {
		matched := 0
		updated = 0
		for _, set := range next.Sets {
			if target[set.Id] {
				matched++
				if set.Enabled != req.Enabled {
					set.Enabled = req.Enabled
					if req.Enabled {
						api.loadTargetsForSetCached(set)
					}
					updated++
				}
			}
		}
		if matched == 0 {
			return ErrNotFound("No matching sets found")
		}
		if updated == 0 {
			return errConfigUnchanged
		}
		return nil
	})
	switch {
	case errors.Is(err, errConfigUnchanged):
		setJsonHeader(w)
		json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "updated": 0})
		return
	case err != nil:
		if !isRefusal(err) {
			log.Errorf("Failed to save config after batch toggling sets: %v", err)
		}
		writeAPIError(w, err)
		return
	}

	if api.PerformSoftRestart(newCfg, oldCfg) {
		log.Infof("Soft restart completed successfully")
	}

	log.Infof("Batch set enabled=%v for %d sets", req.Enabled, updated)
	setJsonHeader(w)
	json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "updated": updated})
}
