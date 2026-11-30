// src/http/handler/config.go
package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns/endpoint"
	"github.com/daniellavrushin/b4/engine"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/metrics"
	"github.com/daniellavrushin/b4/mtproto"
	"github.com/daniellavrushin/b4/netif"
	"github.com/daniellavrushin/b4/nfq"
	"github.com/daniellavrushin/b4/tables"
	"github.com/daniellavrushin/b4/watchdog"
)

func (api *API) RegisterConfigApi() {

	api.mux.HandleFunc("/api/config", api.handleConfig)
	api.mux.HandleFunc("/api/config/reset", api.handleConfigReset)
	api.mux.HandleFunc("/api/config/download", api.handleConfigDownload)
}

// @Summary Download the configuration file
// @Description Returns the configuration b4 is running with, in the format of its b4.json file. With safe=true, passwords, tokens, user names, secrets, the user's own relay hosts and credentials in URLs are replaced with [redacted] and the web password is left empty; b4 refuses to load or save a configuration that still holds the [redacted] placeholder.
// @Tags Config
// @Produce json
// @Param safe query bool false "Mask secrets for sharing"
// @Success 200 {file} binary
// @Failure 400 {object} map[string]interface{}
// @Failure 500 {object} map[string]interface{}
// @Security BearerAuth
// @Router /config/download [get]
func (a *API) handleConfigDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	safe, ok := parseSafeQuery(r.URL.RawQuery)
	if !ok {
		writeJsonError(w, http.StatusBadRequest, "the only accepted parameter is safe, given once as true or false")
		return
	}

	cfg := a.getCfg()
	name := "b4-config"
	if safe {
		redacted, err := cfg.RedactedCopy()
		if err != nil {
			log.Errorf("Failed to redact config for download: %v", err)
			writeJsonError(w, http.StatusInternalServerError, "Failed to prepare the configuration")
			return
		}
		cfg = redacted
		name = "b4-config-safe"
	}

	data, err := cfg.FileBytes()
	if err != nil {
		log.Errorf("Failed to serialize config for download: %v", err)
		writeJsonError(w, http.StatusInternalServerError, "Failed to prepare the configuration")
		return
	}

	filename := fmt.Sprintf("%s-%s.json", name, time.Now().Format("20060102-150405"))
	setJsonHeader(w)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func parseSafeQuery(raw string) (bool, bool) {
	query, err := url.ParseQuery(raw)
	if err != nil {
		return false, false
	}
	for key := range query {
		if key != "safe" {
			return false, false
		}
	}
	values, present := query["safe"]
	if !present {
		return false, true
	}
	if len(values) != 1 {
		return false, false
	}
	switch values[0] {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

// @Summary Reset configuration to defaults
// @Description Resets configuration to defaults, preserving sets, web server settings and geo file paths.
// @Tags Config
// @Produce json
// @Success 200 {object} ConfigResponse
// @Security BearerAuth
// @Router /config/reset [post]
func (a *API) handleConfigReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	curCfg := a.getCfg()
	oldConfig := curCfg.Clone()

	newCfg := config.NewConfig()
	newCfg.ConfigPath = curCfg.ConfigPath
	newCfg.Sets = oldConfig.Sets
	newCfg.System.WebServer = curCfg.System.WebServer
	newCfg.System.Geo = curCfg.System.Geo

	a.applyRuntimeChanges(&newCfg, curCfg)

	if err := a.saveAndPushConfig(&newCfg); err != nil {
		a.undoRuntimeChanges(&newCfg, curCfg)
		log.Errorf("Failed to reset config: %v", err)
		writeAPIError(w, ErrInternal("Failed to reset config"))
		return
	}

	a.PerformSoftRestart(&newCfg, oldConfig)

	setJsonHeader(w)
	_ = json.NewEncoder(w).Encode(ConfigResponse{
		Success:  true,
		Message:  "Configuration reset to defaults",
		Config:   redactWebServerSecrets(&newCfg),
		Revision: watchdog.ConfigRevision(&newCfg),
	})
}

func (a *API) applyRuntimeChanges(newCfg, oldCfg *config.Config) {
	if newCfg.System.Logging.Level != log.ConfiguredLevel() {
		log.SetLevel(log.Level(newCfg.System.Logging.Level))
		log.Infof("Log level changed to %s", newCfg.System.Logging.Level)
	}

	if newCfg.System.Timezone != oldCfg.System.Timezone {
		config.ApplyTimezone(newCfg.System.Timezone)
		log.Infof("Timezone changed to %s", newCfg.System.Timezone)
	}

	a.geodataManager.UpdatePaths(newCfg.System.Geo.GeoSitePath, newCfg.System.Geo.GeoIpPath)
}

func (a *API) undoRuntimeChanges(applied, before *config.Config) {
	live := a.getCfg()
	if applied.System.Logging.Level != before.System.Logging.Level && log.ConfiguredLevel() == applied.System.Logging.Level {
		log.SetLevel(live.System.Logging.Level)
	}
	if applied.System.Timezone != before.System.Timezone {
		config.ApplyTimezone(live.System.Timezone)
	}
	if applied.System.Geo.GeoSitePath != before.System.Geo.GeoSitePath || applied.System.Geo.GeoIpPath != before.System.Geo.GeoIpPath {
		a.geodataManager.UpdatePaths(live.System.Geo.GeoSitePath, live.System.Geo.GeoIpPath)
	}
}

func redactWebServerSecrets(cfg *config.Config) *config.Config {
	clone := cfg.Clone()
	if clone.System.WebServer.Password != "" {
		clone.System.WebServer.PasswordSet = true
		clone.System.WebServer.Password = ""
	}
	return clone
}

func reconcileWebPassword(newCfg, curCfg *config.Config) error {
	ws := &newCfg.System.WebServer
	ws.PasswordSet = false
	if ws.Username == "" {
		ws.Password = ""
		return nil
	}
	if ws.Password == "" {
		ws.Password = curCfg.System.WebServer.Password
		return nil
	}
	if config.IsHashedPassword(ws.Password) {
		return nil
	}
	h, err := config.HashPassword(ws.Password)
	if err != nil {
		return err
	}
	ws.Password = h
	return nil
}

func (a *API) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.getConfig(w)
	case http.MethodPut:
		a.updateConfig(w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// @Summary Get full configuration with statistics
// @Tags Config
// @Produce json
// @Success 200 {object} ConfigResponse
// @Security BearerAuth
// @Router /config [get]
func (a *API) getConfig(w http.ResponseWriter) {
	setJsonHeader(w)

	// Calculate statistics for each set
	cfg := a.getCfg()
	setsWithStats := make([]ConfigSet, len(cfg.Sets))
	totalDomains := 0
	totalIPs := 0

	for i, set := range cfg.Sets {
		stats := a.setStatistics(set)
		totalDomains += stats.TotalDomains
		totalIPs += stats.TotalIPs

		setsWithStats[i] = ConfigSet{
			SetWithStats: SetWithStats{
				SetConfig: set,
				HubState:  hubStateOf(cfg, set),
				Stats:     stats,
			},
			Revision: watchdog.SetRevision(set),
		}
	}

	//get list of interfaces from system
	ifaces, details, err := getSystemInterfaces(isDockerEnvironment())
	if err != nil {
		log.Errorf("Failed to get system interfaces: %v", err)
	}

	tunnels := []string{}
	encapsulated := []string{}
	for _, iface := range ifaces {
		if netif.IsUserspaceTunnel(iface) {
			tunnels = append(tunnels, iface)
		}
		if netif.IsEncapsulated(iface) {
			encapsulated = append(encapsulated, iface)
		}
	}

	response := ConfigResponse{
		Config:              redactWebServerSecrets(cfg),
		Revision:            watchdog.ConfigRevision(cfg),
		Sets:                setsWithStats,
		AvailableInterfaces: ifaces,
		IfaceDetails:        details,
		TunnelInterfaces:    tunnels,
		EncapsulatedIfaces:  encapsulated,
		IfaceTraffic:        nfq.IfaceTraffic(),
		Success:             true,
		Message:             "Configuration retrieved successfully",
	}
	enc := json.NewEncoder(w)
	_ = enc.Encode(response)
}

func (a *API) setStatistics(set *config.SetConfig) SetStatistics {
	stats := SetStatistics{
		ManualDomains:            len(set.Targets.SNIDomains),
		ManualIPs:                len(set.Targets.IPs),
		GeositeCategoryBreakdown: make(map[string]int),
		GeoipCategoryBreakdown:   make(map[string]int),
	}

	if len(set.Targets.GeoSiteCategories) > 0 && a.geodataManager.IsGeositeConfigured() {
		if counts, err := a.geodataManager.GetGeositeCategoryCounts(set.Targets.GeoSiteCategories); err == nil {
			stats.GeositeCategoryBreakdown = counts
			for _, count := range counts {
				stats.GeositeDomains += count
			}
		}
	}

	if len(set.Targets.GeoIpCategories) > 0 && a.geodataManager.IsGeoipConfigured() {
		if counts, err := a.geodataManager.GetGeoipCategoryCounts(set.Targets.GeoIpCategories); err == nil {
			stats.GeoipCategoryBreakdown = counts
			for _, count := range counts {
				stats.GeoipIPs += count
			}
		}
	}

	stats.ASNIPs, stats.ASNBreakdown, stats.ASNUnresolved = asnTargetStats(set.Targets)

	stats.TotalDomains = stats.ManualDomains + stats.GeositeDomains
	stats.TotalIPs = stats.ManualIPs + stats.GeoipIPs + stats.ASNIPs
	return stats
}

var (
	systemInterfaces  = net.Interfaces
	interfaceHasAddrs = func(iface net.Interface) bool {
		addrs, _ := iface.Addrs()
		return len(addrs) > 0
	}
	interfaceLabels = func() map[string]string {
		if !tables.KeeneticOS() {
			return nil
		}
		return netif.KeeneticLabels()
	}
)

func getSystemInterfaces(inDocker bool) ([]string, map[string]IfaceDetail, error) {
	ifaceNames := []string{}
	details := map[string]IfaceDetail{}
	ifaces, err := systemInterfaces()
	if err != nil {
		return ifaceNames, details, err
	}

	// Known virtual/internal interface prefixes to exclude
	excludePrefixes := []string{
		"lo", "gre", "erspan", "ifb", "imq",
		"ip6_vti", "ip6gre", "ip6tnl", "ip_vti", "sit",
		"spu_", "bcmsw", "blog",
	}
	// Only exclude container-related interfaces when running on bare metal
	if !inDocker {
		excludePrefixes = append(excludePrefixes, "docker", "virbr")
	}

	labels := interfaceLabels()
	keep := func(iface net.Interface) {
		ifaceNames = append(ifaceNames, iface.Name)
		details[iface.Name] = IfaceDetail{Up: iface.Flags&net.FlagUp != 0, Label: labels[iface.Name]}
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}

		skip := false
		for _, prefix := range excludePrefixes {
			if strings.HasPrefix(iface.Name, prefix) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}

		if inDocker {
			if iface.Flags&net.FlagUp != 0 || interfaceHasAddrs(iface) {
				keep(iface)
			}
		} else {
			// On host, require IP or known useful prefix
			allowedWithoutIP := iface.Flags&net.FlagUp != 0 && (strings.HasPrefix(iface.Name, "br") ||
				strings.HasPrefix(iface.Name, "wl") ||
				strings.HasPrefix(iface.Name, "tun") ||
				strings.HasPrefix(iface.Name, "tap") ||
				strings.HasPrefix(iface.Name, "dummy"))

			if interfaceHasAddrs(iface) || allowedWithoutIP {
				keep(iface)
			}
		}
	}

	sort.Strings(ifaceNames)
	return ifaceNames, details, nil
}

// @Summary Update configuration
// @Description A field a set in "sets" leaves out takes its set default.
// @Tags Config
// @Accept json
// @Produce json
// @Param config body config.Config true "Updated configuration"
// @Success 200 {object} ConfigResponse
// @Security BearerAuth
// @Router /config [put]
func (a *API) updateConfig(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeAPIError(w, ErrInvalidJSON())
		return
	}
	var probe struct {
		Revision string `json:"revision"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		log.Errorf("Failed to decode config update: %v", err)
		writeAPIError(w, ErrInvalidJSON())
		return
	}
	revisionCheck := func(current *config.Config) error {
		if probe.Revision != "" && probe.Revision != watchdog.ConfigRevision(current) {
			return errConfigChanged()
		}
		return nil
	}
	if err := revisionCheck(a.getCfg()); err != nil {
		writeAPIError(w, err)
		return
	}

	var newConfig config.Config
	if err := newConfig.DecodeWithSetDefaults(body); err != nil {
		log.Errorf("Failed to decode config update: %v", err)
		writeAPIError(w, ErrInvalidJSON())
		return
	}
	template, err := config.NormalizeSetTemplate(newConfig.UI.NewSetTemplate)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	newConfig.UI.NewSetTemplate = template

	curCfg := a.getCfg()
	oldConfig := curCfg.Clone()
	newConfig.ConfigPath = curCfg.ConfigPath

	if err := reconcileWebPassword(&newConfig, curCfg); err != nil {
		log.Errorf("Failed to hash web server password: %v", err)
		writeAPIError(w, ErrInternal("Failed to process credentials"))
		return
	}

	a.applyRuntimeChanges(&newConfig, curCfg)

	// Calculate statistics for response
	setsWithStats := make([]ConfigSet, len(newConfig.Sets))
	allDomainsCount := 0
	allIpsCount := 0

	for i, set := range newConfig.Sets {
		a.loadTargetsForSetCached(set)
		stats := a.setStatistics(set)
		allDomainsCount += stats.TotalDomains
		allIpsCount += stats.TotalIPs

		setsWithStats[i] = ConfigSet{
			SetWithStats: SetWithStats{
				SetConfig: set,
				HubState:  hubStateOf(&newConfig, set),
				Stats:     stats,
			},
		}
	}

	if err := a.saveAndPushConfigIf(&newConfig, func(current *config.Config) error {
		if err := revisionCheck(current); err != nil {
			return err
		}
		oldConfig = current
		return nil
	}); err != nil {
		a.undoRuntimeChanges(&newConfig, curCfg)
		log.Errorf("Failed to update config: %v", err)
		writeAPIError(w, err)
		return
	}

	if a.PerformSoftRestart(&newConfig, oldConfig) {
		log.Infof("Soft restart completed successfully")
	}

	applied := fmt.Sprintf("Loaded %d domains and %d IPs across %d sets", allDomainsCount, allIpsCount, len(newConfig.Sets))
	metrics.GetMetricsCollector().Event(metrics.LevelInfo, metrics.EventSettingsApplied, map[string]string{
		"sets":    strconv.Itoa(len(newConfig.Sets)),
		"domains": strconv.Itoa(allDomainsCount),
		"ips":     strconv.Itoa(allIpsCount),
	}, applied)
	log.Infof("%s", applied)

	stored := &newConfig
	for i := range setsWithStats {
		setsWithStats[i].Revision = watchdog.SetRevision(stored.GetSetById(setsWithStats[i].Id))
	}

	response := ConfigResponse{
		Success:  true,
		Message:  "Configuration updated successfully",
		Config:   redactWebServerSecrets(&newConfig),
		Revision: watchdog.ConfigRevision(stored),
		Sets:     setsWithStats,
	}

	setJsonHeader(w)
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	_ = enc.Encode(response)
}

func errConfigChanged() *APIError {
	return &APIError{
		Status:  http.StatusConflict,
		Code:    "config_changed",
		Message: "the configuration changed since it was loaded; reload it and apply the change again",
	}
}

func (a *API) publishConfig(cfg *config.Config) {
	a.cfgPtr.Store(cfg)
	NoteTraceConfig()
}

func (a *API) saveAndPushConfig(newCfg *config.Config) error {
	return a.saveAndPushConfigIf(newCfg, nil)
}

func (a *API) saveAndPushConfigIf(newCfg *config.Config, check func(current *config.Config) error) error {
	return a.updateAndPushConfig(func(current *config.Config) (*config.Config, error) {
		if check != nil {
			if err := check(current); err != nil {
				return nil, err
			}
		}
		return newCfg, nil
	})
}

func (a *API) updateAndPushConfig(mutate func(current *config.Config) (*config.Config, error)) error {
	unlock := config.LockWrites()
	defer unlock()
	newCfg, err := mutate(a.getCfg())
	if err != nil {
		return err
	}
	for _, set := range newCfg.Sets {
		if set != nil && len(set.Targets.ASNs) > 0 {
			a.loadTargetsForSetCached(set)
		}
	}
	return a.pushConfigLocked(newCfg)
}

var errConfigUnchanged = errors.New("the configuration is already as requested")

func (a *API) editConfig(edit func(next *config.Config) error) (oldCfg, newCfg *config.Config, err error) {
	err = a.updateAndPushConfig(func(current *config.Config) (*config.Config, error) {
		next := current.Clone()
		if err := edit(next); err != nil {
			return nil, err
		}
		oldCfg, newCfg = current, next
		return next, nil
	})
	if err != nil {
		return nil, nil, err
	}
	return oldCfg, newCfg, nil
}

func (a *API) reloadRunningSets(affected func(running *config.Config) []string) ([]string, error) {
	unlock := config.LockWrites()
	defer unlock()
	running := a.getCfg()
	names := affected(running)
	if len(names) == 0 {
		return nil, nil
	}
	next := running.Clone()
	if err := next.Validate(); err != nil {
		return nil, fmt.Errorf("invalid configuration: %v", err)
	}
	if globalPool != nil {
		if err := globalPool.UpdateConfig(next); err != nil {
			return nil, fmt.Errorf("failed to update global pool config: %v", err)
		}
	}
	if globalTUNEngine != nil {
		globalTUNEngine.UpdateConfig(next)
	}
	a.publishConfig(next)
	if routingSyncFunc != nil {
		routingSyncFunc(next)
	}
	return names, nil
}

func (a *API) restoreConfigFile(path string) {
	if err := a.getCfg().Clone().SaveToFile(path); err != nil {
		log.Errorf("Failed to write the previous configuration back to %s after the packet workers refused the new one: %v", path, err)
	}
}

func isRefusal(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status < http.StatusInternalServerError
}

func (a *API) pushConfigLocked(newCfg *config.Config) error {
	if paths := newCfg.RedactedValuePaths(); len(paths) > 0 {
		fields := make([]FieldError, 0, len(paths))
		for _, path := range paths {
			fields = append(fields, FieldError{
				Path:    path,
				Code:    "redacted_placeholder",
				Message: path + " holds the " + config.RedactedMarker + " placeholder of a safe copy instead of a real value",
				Params:  map[string]any{"path": path},
			})
		}
		return ErrValidation("The configuration holds "+config.RedactedMarker+" placeholders from a safe copy", fields...)
	}

	newCfg.System.Checker.DNSServer = strings.TrimSpace(newCfg.System.Checker.DNSServer)
	if server := newCfg.System.Checker.DNSServer; server != "" {
		if _, err := endpoint.Parse(server); err != nil {
			return ErrValidation("The trusted DNS server is not valid", FieldError{
				Path:    "system.checker.dns_server",
				Code:    "invalid_dns_server",
				Message: err.Error(),
				Params:  map[string]any{"value": server},
			})
		}
	}

	for _, check := range []func() error{newCfg.Validate, newCfg.ValidateTLSFiles} {
		if err := check(); err != nil {
			var ve *config.ValidationError
			if errors.As(err, &ve) {
				log.Errorf("Invalid configuration: %v", err)
				return fromValidationError(ve)
			}
			return ErrInternal("Invalid configuration: " + err.Error())
		}
	}

	if s5 := newCfg.System.Socks5; (s5.Username == "") != (s5.Password == "") {
		return ErrValidation("SOCKS5 credentials are incomplete", FieldError{
			Path:    "system.socks5.password",
			Code:    "socks5_incomplete_credentials",
			Message: "username and password must both be set or both be empty",
		})
	}

	if err := queueMarkRefusal(a.getCfg(), newCfg); err != nil {
		return err
	}

	if err := exposureRefusal(a.getCfg(), newCfg); err != nil {
		return err
	}

	if fields := preflightConfig(newCfg, a.getCfg()); len(fields) > 0 {
		return ErrValidation("Some ports are unavailable", fields...)
	}

	setsChanged := !reflect.DeepEqual(a.getCfg().Sets, newCfg.Sets)

	if err := newCfg.SaveToFile(newCfg.ConfigPath); err != nil {
		return fmt.Errorf("failed to save config to file: %v", err)
	}

	if globalPool != nil {
		err := globalPool.UpdateConfig(newCfg)
		if err != nil {
			a.restoreConfigFile(newCfg.ConfigPath)
			return ErrInternal(fmt.Sprintf("failed to update global pool config: %v", err))
		}
	}

	if exposureShrinkFunc != nil {
		exposureShrinkFunc(newCfg)
	}

	if globalTUNEngine != nil {
		globalTUNEngine.UpdateConfig(newCfg)
	}

	if globalSocks5Server != nil {
		globalSocks5Server.UpdateConfig(newCfg)
	}

	if globalMTProtoBridge != nil {
		globalMTProtoBridge.UpdateConfig(newCfg)
	}

	oldMT := a.getCfg().System.MTProto
	newMT := newCfg.System.MTProto
	refreshBridgeList := newMT.Bridge.Enabled && (!oldMT.Bridge.Enabled || a.getCfg().System.Geo.GeoIpPath != newCfg.System.Geo.GeoIpPath)

	if a.getCfg().System.Logging.Directory != newCfg.System.Logging.Directory {
		if err := log.SetErrorFile(newCfg.System.Logging.ErrorFilePath()); err != nil {
			log.Errorf("Failed to switch error log to %q: %v", newCfg.System.Logging.Directory, err)
		} else {
			log.Infof("Error log directory changed to %q", newCfg.System.Logging.Directory)
		}
	}

	if ouiDB != nil {
		oldCfg := a.getCfg()
		if oldCfg.Queue.Devices.VendorLookup && !newCfg.Queue.Devices.VendorLookup {
			go ouiDB.Cleanup()
		} else if !oldCfg.Queue.Devices.VendorLookup && newCfg.Queue.Devices.VendorLookup {
			go ouiDB.ensureLoaded()
		}
	}

	loginWasOn := mcpAuthConfigured(a.getCfg())
	a.cfgPtr.Store(newCfg)
	if loginWasOn && !mcpAuthConfigured(newCfg) && loginDroppedFunc != nil {
		loginDroppedFunc()
	}
	NoteTraceConfig()
	if setsChanged && configHasUnresolvedASNs(newCfg) {
		config.RequestASNRefresh()
	}
	if routingSyncFunc != nil {
		routingSyncFunc(newCfg)
	}
	if globalMTProtoServer != nil {
		globalMTProtoServer.UpdateConfig(newCfg)
	}
	if exposureSyncFunc != nil {
		exposureSyncFunc(newCfg)
	}
	if refreshBridgeList {
		mtproto.TriggerTelegramCIDRRefresh()
	}
	mtproto.KickUpstreamRefresh()
	if globalAIManager != nil {
		globalAIManager.Update(newCfg.System.AI)
	}

	if setsChanged {
		a.retainGeoCaches(newCfg.Sets)
		go debug.FreeOSMemory()
	}

	return nil
}

func queueMarkRefusal(oldCfg, newCfg *config.Config) error {
	mark := newCfg.MainInjectedMark()
	if newCfg.Queue.Mode == "tun" || mark&engine.InjectedMarkBit == 0 {
		return nil
	}
	if oldCfg != nil && oldCfg.Queue.Mode != "tun" && oldCfg.MainInjectedMark() == mark {
		return nil
	}
	return ErrValidation("The packet mark has a bit b4 reserves", FieldError{
		Path:    "queue.mark",
		Code:    "mark_conflict",
		Message: fmt.Sprintf("mark value 0x%x has bit 0x%x, which b4 adds to the packets it sends into a client's connection; choose a mark without it", mark, uint(engine.InjectedMarkBit)),
		Params:  map[string]any{"mark": fmt.Sprintf("0x%x", mark)},
	})
}

func (a *API) PerformSoftRestart(newCfg *config.Config, oldCfg *config.Config) bool {

	oldUDPPorts := strings.Join(oldCfg.CollectUDPPorts(), ",")
	newUDPPorts := strings.Join(newCfg.CollectUDPPorts(), ",")
	oldTCPPorts := strings.Join(oldCfg.CollectTCPPorts(), ",")
	newTCPPorts := strings.Join(newCfg.CollectTCPPorts(), ",")
	shouldUpdate := config.FirewallRefreshNeeded(oldCfg, newCfg)

	if shouldUpdate {
		log.Infof("Core settings changed, performing soft system restart")
		if oldCfg.MSSClampFingerprint() != newCfg.MSSClampFingerprint() {
			log.Infof("MSS clamp settings changed, refreshing firewall rules")
		}
		if oldUDPPorts != newUDPPorts {
			log.Infof("UDP ports changed (%s -> %s), refreshing firewall rules", oldUDPPorts, newUDPPorts)
		}
		if oldTCPPorts != newTCPPorts {
			log.Infof("TCP ports changed (%s -> %s), refreshing firewall rules", oldTCPPorts, newTCPPorts)
		}
		if tablesRefreshFunc == nil {
			log.Errorf("Core settings changed but no firewall refresh is wired up; rules are now stale")
		} else if err := tablesRefreshFunc(); err != nil {
			log.Errorf("Failed to refresh tables: %v", err)
		}
	}

	return shouldUpdate
}
