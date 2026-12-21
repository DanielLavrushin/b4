package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"strings"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/discovery"
	"github.com/daniellavrushin/b4/dns/endpoint"
	"github.com/daniellavrushin/b4/hubwire"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/sni"
	"github.com/daniellavrushin/b4/tables"
	"github.com/daniellavrushin/b4/utils"
	"github.com/google/uuid"
	"golang.org/x/net/publicsuffix"
)

func (api *API) RegisterDiscoveryApi() {
	api.mux.HandleFunc("/api/discovery/start", api.handleStartDiscovery)
	api.mux.HandleFunc("/api/discovery/status/{id}", api.handleCheckStatus)
	api.mux.HandleFunc("/api/discovery/cancel/{id}", api.handleCancelCheck)
	api.mux.HandleFunc("/api/discovery/finish/{id}", api.handleFinishCheck)
	api.mux.HandleFunc("/api/discovery/add", api.handleAddPresetAsSet)
	api.mux.HandleFunc("/api/discovery/replace", api.handleReplaceStrategy)
	api.mux.HandleFunc("/api/discovery/similar", api.handleFindSimilarSets)
	api.mux.HandleFunc("/api/discovery/suggest", api.handleDiscoverySuggest)
	api.mux.HandleFunc("/api/discovery/set-runs", api.handleDiscoverySetRuns)
	api.mux.HandleFunc("/api/discovery/cache/clear", api.handleClearDiscoveryCache)
	api.mux.HandleFunc("/api/discovery/current", api.handleGetCurrentDiscovery)
	api.mux.HandleFunc("/api/discovery/history", api.handleDiscoveryHistory)
	api.mux.HandleFunc("/api/discovery/history/clear", api.handleClearDiscoveryHistory)
	api.mux.HandleFunc("/api/discovery/history/applied", api.handleMarkHistoryApplied)
	api.mux.HandleFunc("/api/discovery/history/{domain}", api.handleDeleteHistoryDomain)
	api.mux.HandleFunc("/api/discovery/log", api.handleDiscoveryLog)
}

// @Summary Get the log of the running or last discovery run
// @Tags Discovery
// @Produce plain
// @Param download query bool false "Send as an attachment"
// @Success 200 {string} string
// @Failure 404 {string} string
// @Security BearerAuth
// @Router /discovery/log [get]
func (api *API) handleDiscoveryLog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var body []byte
	if api.discoveryRT != nil && api.discoveryRT.IsActive() {
		body = []byte(strings.Join(log.GetDiscoveryHub().Snapshot(), "\n"))
	} else {
		saved, err := discovery.LoadLastRunLog(api.getCfg().ConfigPath)
		if err != nil {
			if live := log.GetDiscoveryHub().Snapshot(); len(live) > 0 {
				saved = []byte(strings.Join(live, "\n"))
			} else {
				http.Error(w, "no discovery run has been logged yet", http.StatusNotFound)
				return
			}
		}
		body = saved
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if r.URL.Query().Get("download") != "" {
		w.Header().Set("Content-Disposition", `attachment; filename="b4-discovery.log"`)
	}
	w.Write(body)
}

// @Summary Get discovery status
// @Tags Discovery
// @Produce json
// @Param id path string true "Suite ID"
// @Success 200 {object} object
// @Failure 404 {string} string
// @Security BearerAuth
// @Router /discovery/status/{id} [get]
func (api *API) handleCheckStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	testID := r.PathValue("id")
	if testID == "" {
		http.Error(w, "Check ID required", http.StatusBadRequest)
		return
	}

	suite, ok := discovery.GetCheckSuite(testID)
	if !ok {
		http.Error(w, "Check suite not found", http.StatusNotFound)
		return
	}

	api.writeSuite(w, suite)
}

func (api *API) writeSuite(w http.ResponseWriter, suite *discovery.CheckSuite) {
	data, err := json.Marshal(suite)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if api.discoveryRT != nil && api.discoveryRT.IsActive() && len(data) > 1 && data[len(data)-1] == '}' {
		data = append(data[:len(data)-1], []byte(`,"runtime_active":true}`)...)
	}
	setJsonHeader(w)
	w.Write(data)
}

// @Summary Cancel discovery
// @Tags Discovery
// @Produce json
// @Param id path string true "Suite ID"
// @Success 200 {object} map[string]interface{}
// @Failure 404 {string} string
// @Security BearerAuth
// @Router /discovery/cancel/{id} [delete]
func (api *API) handleCancelCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	testID := r.PathValue("id")
	if testID == "" {
		http.Error(w, "Check ID required", http.StatusBadRequest)
		return
	}

	if err := discovery.CancelCheckSuite(testID); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	log.Infof("Canceled test suite %s", testID)

	setJsonHeader(w)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Check suite canceled",
	})
}

// @Summary Stop the search and confirm what was found
// @Tags Discovery
// @Produce json
// @Param id path string true "Suite ID"
// @Success 200 {object} map[string]interface{}
// @Failure 404 {string} string
// @Security BearerAuth
// @Router /discovery/finish/{id} [post]
func (api *API) handleFinishCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	testID := r.PathValue("id")
	if testID == "" {
		http.Error(w, "Check ID required", http.StatusBadRequest)
		return
	}

	if err := discovery.FinishCheckSuite(testID); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	log.Infof("Finishing test suite %s early, confirming found strategies", testID)

	setJsonHeader(w)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Check suite finishing",
	})
}

// @Summary Start domain discovery
// @Description With set_id the run is for that set: the URLs come from check_urls, or from the set's discovery.urls when none are given, and are normalised; at most 5 are accepted. The set's current strategy is tested first, an empty or auto tls_version and ip_version follow the set's targets, and the finished run carries set_verdict. stop_when_covered ends the search as soon as one strategy passes every confirmation try on every address. note, up to 200 characters on one line, is kept with the run, its history entries and the set's last run record.
// @Tags Discovery
// @Accept json
// @Produce json
// @Param body body DiscoveryRequest true "Discovery request"
// @Success 202 {object} DiscoveryResponse
// @Failure 400 {object} APIError "routed_set, reserved_host, no_urls, too_many_urls, bad_dns_server, bad_pin or note_too_long"
// @Failure 404 {object} APIError "not_found"
// @Failure 409 {object} APIError "dscp_rules_pending while b4 is still applying its DSCP rules; under the TUN engine tun_carrier_unavailable while the engine cannot carry the probes, ipv6_unsupported_tun for a run that asks for IPv6, dscp_unsupported_tun for a set with its own DSCP value; another run in progress answers in plain text"
// @Security BearerAuth
// @Router /discovery/start [post]
func (api *API) handleStartDiscovery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var req DiscoveryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		log.Errorf("Failed to decode discovery request: %v", err)
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	// Normalize input: support both single and multi URL
	var urls []string
	if len(req.CheckURLs) > 0 {
		for _, u := range req.CheckURLs {
			u = strings.TrimSpace(u)
			if u != "" {
				urls = append(urls, u)
			}
		}
	} else if req.CheckURL != "" {
		urls = []string{req.CheckURL}
	}

	req.SetId = strings.TrimSpace(req.SetId)
	var runSet *config.SetConfig
	if req.SetId != "" {
		runSet = api.getCfg().GetSetById(req.SetId)
		if runSet == nil {
			writeAPIError(w, ErrNotFound("Set not found"))
			return
		}
		if runSet.Routing.Enabled {
			writeAPIError(w, &APIError{
				Status:  http.StatusBadRequest,
				Code:    "routed_set",
				Message: "The set routes its traffic to an interface or proxy, so it applies no bypass strategy to search for",
			})
			return
		}
		if len(urls) == 0 {
			urls = slices.Clone(runSet.Discovery.URLs)
		}
	}

	for _, u := range urls {
		if host := probeInputHost(u); utils.IsReservedHost(host) {
			writeAPIError(w, &APIError{
				Status:  http.StatusBadRequest,
				Code:    "reserved_host",
				Message: host + " is a private or local address: discovery probes sites on the internet, not the network b4 runs on",
			})
			return
		}
	}

	if req.SetId != "" {
		if len(urls) > utils.MaxProbeURLs {
			writeAPIError(w, &APIError{
				Status:  http.StatusBadRequest,
				Code:    "too_many_urls",
				Message: fmt.Sprintf("At most %d URLs can be probed for a set", utils.MaxProbeURLs),
			})
			return
		}
		urls = utils.SanitizeProbeURLs(urls, nil)
		if len(urls) == 0 {
			writeAPIError(w, &APIError{
				Status:  http.StatusBadRequest,
				Code:    "no_urls",
				Message: "No usable URL to probe for this set: pass check_urls or store discovery URLs on the set",
			})
			return
		}
	}

	if len(urls) == 0 {
		http.Error(w, "check_url or check_urls is required", http.StatusBadRequest)
		return
	}

	req.DNSServer = strings.TrimSpace(req.DNSServer)
	if req.DNSServer != "" {
		if _, err := endpoint.Parse(req.DNSServer); err != nil {
			writeAPIError(w, &APIError{
				Status:  http.StatusBadRequest,
				Code:    "bad_dns_server",
				Message: "Trusted DNS server: " + err.Error(),
			})
			return
		}
	}
	pins, err := runPins(req.Pins)
	if err != nil {
		writeAPIError(w, &APIError{
			Status:  http.StatusBadRequest,
			Code:    "bad_pin",
			Message: err.Error(),
		})
		return
	}
	note, ok := discovery.NormalizeNote(req.Note)
	if !ok {
		writeAPIError(w, &APIError{
			Status:  http.StatusBadRequest,
			Code:    "note_too_long",
			Message: fmt.Sprintf("The note is longer than %d characters", discovery.MaxNoteRunes),
		})
		return
	}

	// Use ValidationTries from request, or default to 1 if not provided
	validationTries := req.ValidationTries
	if validationTries < 1 {
		validationTries = 1
	}

	if api.discoveryRT == nil {
		http.Error(w, "discovery runtime is not configured", http.StatusInternalServerError)
		return
	}

	opts := discovery.StartSuiteOptions{
		SkipDNS:         req.SkipDNS,
		SkipCache:       req.SkipCache,
		PayloadFiles:    req.PayloadFiles,
		ValidationTries: validationTries,
		TLSVersion:      req.TLSVersion,
		IPVersion:       req.IPVersion,
		Source:          discovery.SourceWeb,
		SetId:           req.SetId,
		HubPresets:      func() []discovery.ConfigPreset { return api.communityPresets(urls, req.SkipCommunity, true) },
		TrySets:         !req.SkipSets,
		KeepPreset:      keepPresetWithItsGroup,
		DNSServer:       req.DNSServer,
		Pins:            pins,
		Note:            note,
	}
	if runSet != nil {
		opts.SetStrategy = discovery.SetRunStrategy(runSet)
		opts.DSCP = api.getCfg().ProbeDSCP(runSet)
		opts.StopWhenCovered = req.StopWhenCovered
		opts.TLSVersion, opts.IPVersion = discovery.SetRunVersions(runSet, req.TLSVersion, req.IPVersion)
	}

	suite, err := discoveryStartSuite(api.discoveryRT, api.getCfg(), urls, opts)
	if err != nil {
		switch {
		case errors.Is(err, discovery.ErrDiscoveryAlreadyRunning):
			http.Error(w, err.Error(), http.StatusConflict)
		case errors.Is(err, discovery.ErrDSCPRulesPending):
			writeAPIError(w, &APIError{Status: http.StatusConflict, Code: "dscp_rules_pending", Message: discovery.ErrDSCPRulesPending.Error()})
		case errors.Is(err, discovery.ErrTUNCarrierUnavailable):
			log.Errorf("Discovery could not start: %v", err)
			writeAPIError(w, &APIError{Status: http.StatusConflict, Code: "tun_carrier_unavailable", Message: err.Error()})
		case errors.Is(err, discovery.ErrIPv6UnsupportedTUN):
			log.Errorf("Discovery could not start: %v", err)
			writeAPIError(w, &APIError{Status: http.StatusConflict, Code: "ipv6_unsupported_tun", Message: err.Error()})
		case errors.Is(err, discovery.ErrDSCPUnsupportedTUN):
			log.Errorf("Discovery could not start: %v", err)
			writeAPIError(w, &APIError{Status: http.StatusConflict, Code: "dscp_unsupported_tun", Message: err.Error()})
		default:
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}

	phase1Count := len(discovery.GetPhase1Presets())

	var domainNames []string
	for _, di := range suite.Domains {
		domainNames = append(domainNames, di.Domain)
	}

	response := DiscoveryResponse{
		Id:             suite.Id,
		Domain:         suite.Domain,
		Domains:        domainNames,
		CheckURL:       suite.CheckURL,
		EstimatedTests: (phase1Count + 15) * len(suite.Domains),
		Message:        fmt.Sprintf("Discovery started for %d domains", len(urls)),
		SetId:          suite.SetId,
	}

	setJsonHeader(w)
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(response)
}

// @Summary Add discovery preset as a new set
// @Description A hub group stamp (hub.group_id, hub.group_version, hub.group_vote, hub.group_voted_at) in the set is dropped; the hub group endpoints write it.
// @Tags Discovery
// @Accept json
// @Produce json
// @Param body body DiscoveredSetRequest true "The discovered set, and the dscp_path of the run it comes from. A bare set configuration is accepted too"
// @Success 202 {object} map[string]interface{}
// @Failure 409 {object} APIError "code: dscp_path_changed when the strategy was tested on another DSCP path than the new set's traffic would take, dscp_rules_pending while b4 is still applying its DSCP rules, fake_payload_missing when the capture the strategy's fake names can no longer be loaded, hub_grouped when the strategy is a community set the hub offers only inside a set group"
// @Security BearerAuth
// @Router /discovery/add [post]
func (api *API) handleAddPresetAsSet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var set = config.NewSetConfig()

	path, rawHosts, err := decodeDiscoveredSet(r, &set)
	if err != nil {
		log.Errorf("Failed to decode config update: %v", err)
		writeDecodeError(w, err)
		return
	}
	if err := hubGroupedRefusal(&set); err != nil {
		writeAPIError(w, err)
		return
	}
	hosts, err := sanitizeExtraHosts(rawHosts)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	tested := set

	set.Id = uuid.New().String()
	carryHubGroupStamp(&set, nil)

	if len(set.Targets.SNIDomains) == 0 {
		log.Errorf("At least one SNI domain is required")
		http.Error(w, "At least one SNI domain is required", http.StatusBadRequest)
		return
	}
	if set.Name == "" {
		set.Name = set.Targets.SNIDomains[0]
	}

	set.Targets.GeoIpCategories, set.Targets.GeoSiteCategories = cdnCategoriesFor(set.Targets.SNIDomains)

	if len(set.Targets.SNIDomains) > 0 {
		baseName := extractDomainName(set.Targets.SNIDomains[0])
		if baseName != "" && api.geodataManager.IsGeositeConfigured() {
			// Check if category already exists in the set
			alreadyHasCategory := false
			for _, cat := range set.Targets.GeoSiteCategories {
				if cat == baseName {
					alreadyHasCategory = true
					break
				}
			}

			// Only add if not already present
			if !alreadyHasCategory {
				tags, err := api.geodataManager.ListCategories(api.geodataManager.GetGeositePath())
				if err == nil {
					for _, tag := range tags {
						if tag == baseName {
							set.Targets.GeoSiteCategories = append(set.Targets.GeoSiteCategories, baseName)
							log.Infof("Auto-added geosite category '%s' for domain %s", baseName, set.Targets.SNIDomains[0])
							break
						}
					}
				}
			}
		}
	}

	if len(set.Targets.GeoSiteCategories) > 0 && !api.geodataManager.IsGeositeConfigured() {
		log.Warnf("Set '%s': dropping geosite categories %v, no geosite database is installed", set.Name, set.Targets.GeoSiteCategories)
		set.Targets.GeoSiteCategories = []string{}
	}
	if len(set.Targets.GeoIpCategories) > 0 && !api.geodataManager.IsGeoipConfigured() {
		log.Warnf("Set '%s': dropping geoip categories %v, no geoip database is installed", set.Name, set.Targets.GeoIpCategories)
		set.Targets.GeoIpCategories = []string{}
	}

	set.Targets.IPs = nil
	set.Targets.ASNs = nil
	addSNIDomains(&set, hosts)

	geoBefore := api.getCfg().System.Geo
	api.loadTargetsForSetCached(&set)
	config.ApplySetDefaultsKeepingFakeType(&set)

	var moved []DomainReassignment
	oldCfg, newCfg, err := api.editConfig(func(next *config.Config) error {
		api.reloadTargetsIfGeoMoved(&set, geoBefore, next)
		if err := fakePayloadRefusal(next, &set); err != nil {
			return err
		}
		if err := dscpPathRefusal(next, &set, &tested, path); err != nil {
			return err
		}
		moved = api.releaseDomainsFromOtherSets(next.Sets, set.Id, set.Targets.SNIDomains)
		next.Sets = append([]*config.SetConfig{&set}, next.Sets...)
		config.SettleSetGroup(next.Sets, 0)
		return nil
	})
	if err != nil {
		if !isRefusal(err) {
			log.Errorf("Failed to save config: %v", err)
		}
		writeAPIError(w, err)
		return
	}

	if api.PerformSoftRestart(newCfg, oldCfg) {
		log.Infof("Soft restart completed successfully")
	}
	logAddedPageHosts(set.Name, hosts)

	setJsonHeader(w)
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": fmt.Sprintf("Added '%s' configuration", set.Name),
		"moved":   moved,
		"id":      set.Id,
		"name":    set.Name,
	})
}

// @Summary Replace the strategy of an existing set with a discovered one
// @Tags Discovery
// @Accept json
// @Produce json
// @Param body body DiscoveryReplaceRequest true "Target set, discovered strategy, domains and pins. strategy_only adopts only the TCP, fragmentation and faking strategy (and DNS when the discovered one is enabled); keep_targets leaves the set's domains and other sets alone and makes domains optional; probe_urls become the set's discovery URLs; dscp_path is the dscp_path of the run the strategy comes from: the DSCP value its probes carried over IPv4 and IPv6 and the interfaces b4 wrote DSCP values on"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} APIError
// @Failure 404 {object} APIError
// @Failure 409 {object} APIError "code: dscp_path_changed when the strategy was tested on another DSCP path than the set's traffic takes, dscp_rules_pending while b4 is still applying its DSCP rules, fake_payload_missing when the capture the strategy's fake names can no longer be loaded, hub_grouped when the strategy is a community set the hub offers only inside a set group"
// @Security BearerAuth
// @Router /discovery/replace [post]
func (api *API) handleReplaceStrategy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	req := DiscoveryReplaceRequest{Set: config.NewSetConfig()}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	domains := make([]string, 0, len(req.Domains))
	for _, raw := range req.Domains {
		if d := strings.TrimSpace(raw); d != "" && !domainInList(domains, d) {
			domains = append(domains, d)
		}
	}
	if req.SetId == "" || (len(domains) == 0 && !req.KeepTargets) {
		http.Error(w, "set_id and domains are required", http.StatusBadRequest)
		return
	}
	if err := hubGroupedRefusal(&req.Set); err != nil {
		writeAPIError(w, err)
		return
	}
	if !validDSCPPath(req.DSCPPath) {
		http.Error(w, "dscp_path holds a DSCP value outside 0-63", http.StatusBadRequest)
		return
	}
	hosts, err := sanitizeExtraHosts(req.Hosts)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	config.ApplySetDefaultsKeepingFakeType(&req.Set)

	var probeURLs []string
	if len(req.ProbeURLs) > 0 {
		probeURLs = utils.SanitizeProbeURLs(req.ProbeURLs, nil)
	}

	var moved []DomainReassignment
	var name string
	oldCfg, newCfg, err := api.editConfig(func(next *config.Config) error {
		var target *config.SetConfig
		for _, set := range next.Sets {
			if set != nil && set.Id == req.SetId {
				target = set
				break
			}
		}
		if target == nil {
			return ErrNotFound("Set not found")
		}
		if err := fakePayloadRefusal(next, &req.Set); err != nil {
			return err
		}

		if req.StrategyOnly {
			target.AdoptStrategy(&req.Set)
		} else {
			replaceStrategy(target, &req.Set)
		}

		moved = nil
		if req.KeepTargets {
			if len(req.Pins) > 0 {
				target.ReplacePins(config.PinDomains(req.Pins), req.Pins)
			}
		} else {
			target.ReplacePins(domains, req.Pins)
			addSNIDomains(target, domains)
			moved = api.releaseDomainsFromOtherSets(next.Sets, target.Id, domains)
		}
		if len(hosts) > 0 {
			addSNIDomains(target, hosts)
			moved = append(moved, api.releaseDomainsFromOtherSets(next.Sets, target.Id, hosts)...)
		}

		if len(probeURLs) > 0 {
			target.Discovery.URLs = slices.Clone(probeURLs)
		}
		if err := dscpPathRefusal(next, target, &req.Set, req.DSCPPath); err != nil {
			return err
		}
		name = target.Name
		return nil
	})
	if err != nil {
		if !isRefusal(err) {
			log.Errorf("Failed to save config: %v", err)
		}
		writeAPIError(w, err)
		return
	}
	if api.PerformSoftRestart(newCfg, oldCfg) {
		log.Infof("Soft restart completed successfully")
	}
	if len(domains) > 0 {
		log.Infof("Replaced the strategy of set '%s' with a discovered one for %s", name, strings.Join(domains, ", "))
	} else {
		log.Infof("Replaced the strategy of set '%s' with a discovered one", name)
	}
	logAddedPageHosts(name, hosts)

	setJsonHeader(w)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"moved":   moved,
		"id":      req.SetId,
		"name":    name,
	})
}

func replaceStrategy(dst, strategy *config.SetConfig) {
	dst.AdoptStrategy(strategy)

	udp := strategy.UDP
	udp.FakePayloadData = slices.Clone(strategy.UDP.FakePayloadData)
	udp.DPortFilter = dst.UDP.DPortFilter
	udp.FilterSTUN = dst.UDP.FilterSTUN
	udp.FilterL7 = slices.Clone(dst.UDP.FilterL7)
	if dst.SelectsL7() && (strategy.UDP.FakePayloadFile == "" || strategy.UDP.FakePayloadFile == config.FakePayloadAutoQUIC) {
		udp.FakePayloadFile = dst.UDP.FakePayloadFile
		udp.FakePayloadData = slices.Clone(dst.UDP.FakePayloadData)
	}
	dst.UDP = udp

	pins, strict, stripECH := dst.DNS.Pins, dst.DNS.Strict, dst.DNS.StripECH || strategy.DNS.StripECH
	stripAAAA := dst.DNS.StripAAAA
	upstreams := dst.DNS.Upstreams
	dst.DNS = strategy.DNS
	dst.DNS.Pins, dst.DNS.Strict, dst.DNS.StripECH = pins, strict, stripECH
	dst.DNS.StripAAAA = stripAAAA
	dst.DNS.Upstreams = upstreams

	if !dst.ReusesWSSize() && !dst.ReusesOwnCollected() {
		dst.Targets.TLSVersion = strategy.Targets.TLSVersion
		dst.Targets.IPVersion = strategy.Targets.IPVersion
	}
}

var (
	discoveryDSCPStamp  = tables.DiscoveryDSCPStamp
	discoveryStartSuite = (*discovery.Runtime).StartSuite
)

const errDSCPRulesPending = "b4 is still applying its DSCP rules, which decide the network path of the set's traffic; try again in a moment"

var errDSCPPathRange = errors.New("dscp_path holds a DSCP value outside 0-63")

func decodeDiscoveredSet(r *http.Request, set *config.SetConfig) (*config.DSCPPath, []string, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, nil, err
	}
	var req DiscoveredSetRequest
	raw := body
	var hosts []string
	if json.Unmarshal(body, &req) == nil && len(req.Set) > 0 {
		raw = req.Set
		hosts = req.Hosts
	}
	if err := json.Unmarshal(raw, set); err != nil {
		return nil, nil, err
	}
	if !validDSCPPath(req.DSCPPath) {
		return nil, nil, errDSCPPathRange
	}
	return req.DSCPPath, hosts, nil
}

const maxExtraHosts = 64

func sanitizeExtraHosts(raw []string) ([]string, error) {
	var hosts []string
	for _, entry := range raw {
		host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(entry)), ".")
		if host == "" {
			continue
		}
		if _, ok := discovery.PublicHostName(host); !ok {
			return nil, &APIError{
				Status:  http.StatusBadRequest,
				Code:    "bad_host",
				Message: fmt.Sprintf("%q is not a host name on the internet; a name outside ASCII goes in its xn-- form", entry),
			}
		}
		if slices.Contains(hosts, host) {
			continue
		}
		if len(hosts) == maxExtraHosts {
			return nil, &APIError{
				Status:  http.StatusBadRequest,
				Code:    "too_many_hosts",
				Message: fmt.Sprintf("At most %d hosts can be added at once", maxExtraHosts),
			}
		}
		hosts = append(hosts, host)
	}
	return hosts, nil
}

func logAddedPageHosts(setName string, hosts []string) {
	if len(hosts) > 0 {
		log.Infof("Set '%s': added the page hosts %s", setName, strings.Join(hosts, ", "))
	}
}

func writeDecodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, errDSCPPathRange) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Error(w, "Invalid JSON", http.StatusBadRequest)
}

func errSimilarSetChanged(name string) *APIError {
	msg := fmt.Sprintf("set %q no longer carries the strategy this result found, so its domains were not added", name)
	return &APIError{Status: http.StatusConflict, Code: "similar_set_changed", Message: msg,
		Fields: []FieldError{{Path: "set", Code: "similar_set_changed", Message: msg, Params: map[string]any{"set": name}}}}
}

func fakePayloadMissingText(file string) string {
	return fmt.Sprintf("this strategy was tested with the fake payload %s, which can no longer be loaded, so the set would send a different fake. Run Discovery again to test a strategy with the payloads there are now", file)
}

func fakePayloadRefusal(cfg *config.Config, tested *config.SetConfig) error {
	file, missing := cfg.MissingCaptureFake(tested)
	if !missing {
		return nil
	}
	msg := fakePayloadMissingText(file)
	return &APIError{Status: http.StatusConflict, Code: "fake_payload_missing", Message: "Nothing written: " + msg,
		Fields: []FieldError{{Path: "faking.payload_file", Code: "fake_payload_missing", Message: msg, Params: map[string]any{"file": file}}}}
}

func hubGroupedRefusal(tested *config.SetConfig) error {
	cs, grouped := hubGroupedSet(tested)
	if !grouped {
		return nil
	}
	return groupedSetRefusal(cs)
}

func groupedSetRefusal(cs *hubwire.CatalogueSet) error {
	msg := fmt.Sprintf("This strategy is community set %q, which the hub offers only inside a set group, together with the group's other sets. Apply the whole group from the Discovery results or the Community page.", cs.Title)
	return &APIError{Status: http.StatusConflict, Code: "hub_grouped", Message: "Nothing written: " + msg,
		Fields: []FieldError{{Path: "hub.id", Code: "hub_grouped", Message: msg, Params: map[string]any{"set": cs.Title}}}}
}

func validDSCPPath(path *config.DSCPPath) bool {
	if path == nil {
		return true
	}
	for _, v := range []*int{path.IPv4, path.IPv6} {
		if v != nil && (*v < 0 || *v > config.MaxDSCPValue) {
			return false
		}
	}
	return true
}

func dscpPathField(c *discovery.DSCPPathChange) FieldError {
	f := FieldError{Path: "dscp", Code: "dscp_path_changed", Message: c.Error(), Params: map[string]any{"set": c.Set}}
	switch {
	case c.Interfaces:
		f.Code = "dscp_path_interfaces"
		return f
	case c.Tested == nil:
		f.Code = "dscp_path_tested_without"
	case c.Now == nil:
		f.Code = "dscp_path_now_without"
	}
	if c.Family != "" {
		f.Code += "_family"
		f.Params["family"] = c.Family
	}
	if c.Tested != nil {
		f.Params["tested"] = *c.Tested
	}
	if c.Now != nil {
		f.Params["now"] = *c.Now
	}
	return f
}

func dscpPathRefusal(cfg *config.Config, set, tested *config.SetConfig, path *config.DSCPPath) error {
	change, err := discovery.DSCPPathChanged(cfg, set, tested, path, discoveryDSCPStamp)
	switch {
	case errors.Is(err, tables.ErrDiscoveryDSCPPending):
		return &APIError{Status: http.StatusConflict, Code: "dscp_rules_pending", Message: errDSCPRulesPending,
			Fields: []FieldError{{Path: "dscp", Code: "dscp_rules_pending", Message: errDSCPRulesPending}}}
	case err != nil:
		return err
	case change != nil:
		return &APIError{Status: http.StatusConflict, Code: "dscp_path_changed", Message: "Nothing written: " + change.Error() + ". Run Discovery for the set to test a strategy on that path",
			Fields: []FieldError{dscpPathField(change)}}
	}
	return nil
}

func probeInputHost(raw string) string {
	s := strings.TrimSpace(strings.Trim(strings.TrimSpace(raw), "\"'`"))
	if s == "" {
		return ""
	}
	authority := s
	if i := strings.Index(authority, "://"); i >= 0 {
		authority = authority[i+3:]
	}
	if i := strings.IndexAny(authority, "/?#"); i >= 0 {
		authority = authority[:i]
	}
	if i := strings.LastIndex(authority, "@"); i >= 0 {
		authority = authority[i+1:]
	}
	if !strings.HasPrefix(authority, "[") && strings.Count(authority, ":") > 1 {
		return authority
	}
	if host, _, err := net.SplitHostPort(authority); err == nil {
		return host
	}
	return strings.Trim(authority, "[]")
}

func cdnCategoriesFor(domains []string) (geoip, geosite []string) {
	for _, domain := range domains {
		ip, site := discovery.GetCDNCategories(domain)
		geoip = appendMissing(geoip, ip...)
		geosite = appendMissing(geosite, site...)
	}
	return geoip, geosite
}

func appendMissing(list []string, items ...string) []string {
	for _, item := range items {
		found := false
		for _, existing := range list {
			if existing == item {
				found = true
				break
			}
		}
		if !found {
			list = append(list, item)
		}
	}
	return list
}

// @Summary Find sets with similar configuration
// @Tags Discovery
// @Accept json
// @Produce json
// @Param body body DiscoveredSetRequest true "The discovered set, and the dscp_path of the run it comes from, which leaves out sets whose traffic takes another DSCP path. A bare set configuration is accepted too"
// @Success 200 {array} object
// @Security BearerAuth
// @Router /discovery/similar [post]
func (api *API) handleFindSimilarSets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var incoming config.SetConfig
	path, _, err := decodeDiscoveredSet(r, &incoming)
	if err != nil {
		writeDecodeError(w, err)
		return
	}

	type SimilarSet struct {
		Id      string   `json:"id"`
		Name    string   `json:"name"`
		Domains []string `json:"domains"`
	}

	var similar []SimilarSet

	cfg := api.getCfg()
	for _, set := range cfg.Sets {
		if !set.Enabled || !setsHaveSimilarConfig(set, &incoming) || !takesHTTPS(set) {
			continue
		}
		if change, err := discovery.DSCPPathChanged(cfg, set, &incoming, path, discoveryDSCPStamp); err == nil && change != nil {
			continue
		}
		similar = append(similar, SimilarSet{
			Id:      set.Id,
			Name:    set.Name,
			Domains: set.Targets.SNIDomains,
		})
	}

	setJsonHeader(w)
	json.NewEncoder(w).Encode(similar)
}

func (api *API) setCoveringDomainWith(domain string, strategy *config.SetConfig) *config.SetConfig {
	if strategy == nil || domain == "" {
		return nil
	}
	candidate := *strategy
	api.initializeSetDefaults(&candidate)

	for _, set := range api.getCfg().Sets {
		if set == nil || !set.Enabled || !setsHaveSimilarConfig(set, &candidate) {
			continue
		}
		if set.HasSourceIPs() || len(set.Targets.SourceDevices) > 0 && !set.Targets.SourceDevicesExclude {
			continue
		}
		if setCoversDomain(set, domain) {
			return set
		}
	}
	return nil
}

func setCoversDomain(set *config.SetConfig, domain string) bool {
	for _, entries := range [][]string{set.Targets.SNIDomains, set.Targets.DomainsToMatch} {
		for _, entry := range entries {
			switch relation, _ := sni.MatchDomainEntry(entry, domain); relation {
			case sni.RelationExact, sni.RelationCovered, sni.RelationRegexp:
				return true
			}
		}
	}
	return false
}

func takesHTTPS(set *config.SetConfig) bool {
	ranges := config.ParsePortRanges(set.TCP.DPortFilter)
	return len(ranges) == 0 || slices.ContainsFunc(ranges, func(r config.PortRange) bool { return r.Min <= 443 && r.Max >= 443 })
}

func setsHaveSimilarConfig(a, b *config.SetConfig) bool {
	return reflect.DeepEqual(strategyShape(a), strategyShape(b))
}

func strategyShape(set *config.SetConfig) config.SetConfig {
	shape := config.SetConfig{
		TCP:           set.TCP,
		UDP:           set.UDP,
		Fragmentation: set.Fragmentation,
		Faking:        set.Faking,
		DNS:           dnsShape(set.DNS),
		Routing: config.RoutingConfig{
			Enabled: set.Routing.Enabled,
			Mode:    set.Routing.Mode,
		},
	}
	shape.Targets.TLSVersion = set.Targets.TLSVersion
	shape.Targets.IPVersion = set.Targets.IPVersion
	if set.DSCP.Enabled {
		shape.DSCP = set.DSCP
	}
	shape.TCP.DPortFilter = ""
	shape.TCP.WSSize = shape.TCP.WSSize.Effective()
	shape.TCP.IPBlockDetect = config.IPBlockDetectConfig{}
	shape.TCP.RSTProtection = config.RSTProtectionConfig{}
	shape.UDP.DPortFilter = ""
	shape.UDP.FilterSTUN = false
	config.ApplySetDefaultsKeepingFakeType(&shape)
	shape.Faking.PayloadData = nil
	shape.UDP.FakePayloadData = nil
	return shape
}

func dnsShape(dns config.DNSConfig) config.DNSConfig {
	if !dns.Enabled {
		return config.DNSConfig{StripECH: dns.StripECH}
	}
	shape := config.DNSConfig{
		Enabled:       true,
		TargetDNS:     dns.TargetDNS,
		DoHURL:        dns.DoHURL,
		FragmentQuery: dns.FragmentQuery,
		FragmentOrder: dns.FragmentOrder,
		StripECH:      dns.StripECH,
	}
	if len(dns.Upstreams) == 0 || shape.HasUpstream() {
		return shape
	}
	list := dns.UpstreamList()
	if len(list) == 0 {
		return shape
	}
	shape.TargetDNS, shape.DoHURL = "", ""
	if config.IsDoHUpstream(list[0]) {
		shape.DoHURL = list[0]
	} else {
		shape.TargetDNS = list[0]
	}
	return shape
}

func extractDomainName(domain string) string {
	domain = strings.TrimPrefix(domain, "www.")

	registered, err := publicsuffix.EffectiveTLDPlusOne(domain)
	if err != nil {
		parts := strings.Split(domain, ".")
		if len(parts) > 0 {
			return strings.ToLower(parts[0])
		}
		return ""
	}

	parts := strings.Split(registered, ".")
	if len(parts) > 0 {
		return strings.ToLower(parts[0])
	}
	return ""
}

// @Summary Get current running discovery
// @Tags Discovery
// @Produce json
// @Success 200 {object} object
// @Security BearerAuth
// @Router /discovery/current [get]
func (api *API) handleGetCurrentDiscovery(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	suite, ok := discovery.GetCurrentSuite()
	if !ok {
		idle := map[string]any{}
		if api.discoveryRT != nil && api.discoveryRT.IsActive() {
			idle["runtime_active"] = true
		}
		if id := discovery.LastRun(); id != "" {
			idle["last_run"] = id
		}
		setJsonHeader(w)
		w.WriteHeader(http.StatusOK)
		if len(idle) == 0 {
			w.Write([]byte("null"))
			return
		}
		json.NewEncoder(w).Encode(idle)
		return
	}

	api.writeSuite(w, suite)
}

// @Summary List the last discovery run of each set
// @Description One record per set, the last run made for it with its set verdict, newest first. Records of sets that no longer exist are left out.
// @Tags Discovery
// @Produce json
// @Param set_id query string false "Only the record of this set"
// @Success 200 {array} discovery.SetRunRecord
// @Security BearerAuth
// @Router /discovery/set-runs [get]
func (api *API) handleDiscoverySetRuns(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	cfg := api.getCfg()
	only := strings.TrimSpace(r.URL.Query().Get("set_id"))
	runs := make([]discovery.SetRunRecord, 0)
	for _, run := range discovery.GetHistory(cfg.ConfigPath).SetRunsNewestFirst() {
		if only != "" && run.SetId != only {
			continue
		}
		if cfg.GetSetById(run.SetId) == nil {
			continue
		}
		runs = append(runs, run)
	}

	sendResponse(w, runs)
}

// @Summary Get discovery history
// @Tags Discovery
// @Produce json
// @Success 200 {array} object
// @Security BearerAuth
// @Router /discovery/history [get]
func (api *API) handleDiscoveryHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	history := discovery.GetHistory(api.getCfg().ConfigPath)
	views := make([]HistoryEntryView, 0, len(history.Entries))
	for _, entry := range history.Entries {
		views = append(views, HistoryEntryView{HistoryEntry: entry, SizeBytes: entry.StorageBytes()})
	}

	setJsonHeader(w)
	json.NewEncoder(w).Encode(views)
}

// @Summary Mark a discovered strategy as applied
// @Tags Discovery
// @Accept json
// @Produce json
// @Param body body HistoryAppliedRequest true "Domains and the preset that was installed"
// @Success 200 {object} map[string]interface{}
// @Security BearerAuth
// @Router /discovery/history/applied [post]
func (api *API) handleMarkHistoryApplied(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var req HistoryAppliedRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	if req.Preset == "" || len(req.Domains) == 0 {
		http.Error(w, "Domains and preset required", http.StatusBadRequest)
		return
	}

	if err := discovery.MarkAppliedInHistory(api.getCfg().ConfigPath, req.Domains, req.Preset, req.SetId); err != nil {
		log.Errorf("Failed to save discovery history: %v", err)
		http.Error(w, "Failed to save discovery history", http.StatusInternalServerError)
		return
	}

	setJsonHeader(w)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": fmt.Sprintf("Marked %s as applied", req.Preset),
	})
}

// @Summary Clear discovery history
// @Tags Discovery
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Security BearerAuth
// @Router /discovery/history/clear [post]
func (api *API) handleClearDiscoveryHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	err := discovery.UpdateHistory(api.getCfg().ConfigPath, func(history *discovery.DiscoveryHistory) bool {
		history.Clear()
		return true
	})
	if err != nil {
		log.Errorf("Failed to clear discovery history: %v", err)
		http.Error(w, "Failed to clear discovery history", http.StatusInternalServerError)
		return
	}

	setJsonHeader(w)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Discovery history cleared",
	})
}

// @Summary Delete discovery history entry
// @Tags Discovery
// @Produce json
// @Param domain path string true "Domain name"
// @Success 200 {object} map[string]interface{}
// @Security BearerAuth
// @Router /discovery/history/{domain} [delete]
func (api *API) handleDeleteHistoryDomain(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	domain := r.PathValue("domain")
	if domain == "" {
		http.Error(w, "Domain required", http.StatusBadRequest)
		return
	}

	err := discovery.UpdateHistory(api.getCfg().ConfigPath, func(history *discovery.DiscoveryHistory) bool {
		history.RemoveDomain(domain)
		return true
	})
	if err != nil {
		log.Errorf("Failed to save discovery history: %v", err)
		http.Error(w, "Failed to save discovery history", http.StatusInternalServerError)
		return
	}

	setJsonHeader(w)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": fmt.Sprintf("Removed history for %s", domain),
	})
}

// @Summary Clear discovery cache
// @Tags Discovery
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Security BearerAuth
// @Router /discovery/cache/clear [post]
func (api *API) handleClearDiscoveryCache(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	cache := discovery.LoadDiscoveryCache(api.getCfg().ConfigPath)
	cache.Entries = nil
	if err := cache.Save(api.getCfg().ConfigPath); err != nil {
		log.Errorf("Failed to clear discovery cache: %v", err)
		http.Error(w, "Failed to clear discovery cache", http.StatusInternalServerError)
		return
	}

	log.Infof("Discovery cache cleared")

	setJsonHeader(w)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Discovery cache cleared",
	})
}

const maxRunPins = 64

func pinnableName(name string) bool {
	if name == "" || len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

func runPins(raw map[string][]string) (map[string][]string, error) {
	var pins map[string][]string
	total := 0
	for rawDomain, ips := range raw {
		domain := config.NormalizePinDomain(rawDomain)
		if !pinnableName(domain) {
			return nil, fmt.Errorf("%q is not a domain name; a name outside ASCII goes in its xn-- form", rawDomain)
		}
		for _, rawIP := range ips {
			addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
			if err != nil {
				return nil, fmt.Errorf("%q pinned for %s is not an IP address", rawIP, domain)
			}
			addr = addr.Unmap()
			if utils.IsReservedAddr(addr) {
				return nil, fmt.Errorf("%s pinned for %s is a private or local address: discovery probes sites on the internet", addr, domain)
			}
			ip := addr.String()
			if slices.Contains(pins[domain], ip) {
				continue
			}
			total++
			if total > maxRunPins {
				return nil, fmt.Errorf("at most %d pinned addresses per run", maxRunPins)
			}
			if pins == nil {
				pins = map[string][]string{}
			}
			pins[domain] = append(pins[domain], ip)
		}
	}
	return pins, nil
}
