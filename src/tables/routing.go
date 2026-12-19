package tables

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"maps"
	"net"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/netif"
	"golang.org/x/sys/unix"
)

const hostRouteCTMark = uint32(0x40000000)

const routeRouterTrafficRate = 200

const routePolicyRuleBase = 10000

const routeRouterRulePriority = 1000

const routeSetMarkMask = config.PerSetRouteMarkBits

const routeProxyMarkMask = routeSetMarkMask | config.RouterOwnProxyMarkBit

const routeChainPrefix = "b4r_"

const captureChainPre = "B4_PREROUTING"

const routeNftBasePriority = nftBaseChainPriority - 1

var routeNftBasePriorityStr = strconv.Itoa(routeNftBasePriority)

// SelfDialMark is carried by connections b4 opens on its own behalf - the
// MTProto upstream, an upstream SOCKS5, a fail-open direct dial.
const SelfDialMark = config.SelfDialMark

type routeState struct {
	collected   bool
	setID       string
	domainOnly  bool
	mode        string
	mark        uint32
	bypass      uint32
	table       int
	iface       string
	egressIP    string
	egressGW    string
	gwV4        string
	gwV6        string
	gwPeersV4   []string
	tproxyPort  int
	diverts     bool
	tproxied    bool
	reuseV4     bool
	reuseV6     bool
	upstreamKey string
	udpPorts    string
	sourcesKey  string
	sources     []string
	deviceKey   string
	sourceIPKey string
	blockAction string
	quicReject  bool
	srcScoped   bool
	routerOut   bool
	killSwitch  bool
	tunnel      bool
	tunnelPort  uint16
	ipv4        bool
	ipv6        bool
	setV4       string
	setV6       string
	chainPre    string
	chainOut    string
	chainSNAT   string
	chainQUIC   string
	chainQOut   string
	set         *config.SetConfig
}

type routeBackend interface {
	name() string
	available() bool
	ensureBase() error
	ensureIPSet(name string, v6 bool) error
	addElements(setName string, ips []string, ttlSec int) []string
	delElements(setName string, ips []string) []string
	ensureChain(chain string, isMangle bool) error
	flushChain(chain string, isMangle bool)
	deleteChain(chain string, isMangle bool)
	snapshotChainRules(chain string, isMangle bool) routeChainSnapshot
	dropChainRules(snap routeChainSnapshot)
	revertChainRules(snap routeChainSnapshot)
	addBypassRule(chain string, mark uint32)
	addClaimedBypassRule(chain string, own uint32)
	addRouterTrafficGuard(chain string, v6 bool, setName string, mark uint32) bool
	addMarkRule(chain string, v6 bool, setName string, mark uint32, sourceIface string, tagHostConntrack bool)
	addMarkRestoreRule(chain string, v6 bool, sourceIface string, mark uint32)
	sharesFamilies() bool
	learnedSharesStatic() bool
	addMarkFallbackRule(chain string, v6 bool, setName string, mark uint32, sourceIface string)
	addEgressLoopGuard(chain, iface string, ipv4, ipv6 bool) bool
	addGatewayEgressGuard(chain, iface string, gateways []string, ipv6 bool) bool
	addRedirectDrop(chain, iface string)
	addTunnelPortGuard(chain string, port uint16, ipv4, ipv6 bool) bool
	addInjectedMarkRule(chain string, v6 bool, setName string, mark, queueMark uint32, sources []config.DeviceMatch)
	ensureJumpRule(baseChain, targetChain string, isMangle bool, atTop bool)
	jumpPrepends(atTop bool) bool
	deleteJumpRules(baseChain, targetChain string, isMangle bool)
	addMasqueradeRule(chain string, mark uint32, iface string, v6 bool)
	addSNATRule(chain, setName, iface, srcIP string, mark uint32, v6 bool)
	flushIPSet(name string)
	destroyIPSet(name string)
	hasIPSet(name string) bool
	clearAll()
}

type routeChainSnapshot struct {
	chain    string
	isMangle bool
	listed   bool
	counts   map[string]int
	handles  []string
}

const routeMaxLearnedHosts = 256

type routeStaticEntries struct {
	v4    []string
	v6    []string
	hosts map[string]struct{}
}

var (
	routeMu             sync.Mutex
	routePhaseMu        sync.Mutex
	routeSyncedCfg      *config.Config
	routeSyncRetry      *config.Config
	routeSyncRetryTimer *time.Timer
	routeSyncRetryDelay time.Duration
	routeSyncRetryOwn   bool
	routeSyncRetryAt    time.Time
	routeSyncRetryBase  = 10 * time.Second
	routeSyncRetryMax   = 10 * time.Minute
	routeRouterRuleHeld map[string]routePolicyRuleKey
	routeSyncOutcome    routeSyncReport
	routeRuleCache      = make(map[string]routeState)
	routeIfaceAuto      = make(map[string]routeState)
	routeEngine         routeBackend
	routeEngineMissing  string
	routeLastReResolve  = make(map[string]time.Time)
	routeLearnLast      = make(map[string]time.Time)
	routeRefreshedAt    = make(map[string]time.Time)
	routeLearnedHosts   = make(map[string]map[string]time.Time)
	routeHostResolvedAt = make(map[string]time.Time)
	routeOwnedAddrs     = make(map[string]bool)
	routeStaticApplied  = make(map[string]routeStaticEntries)
	routeJumpOrderKey   string
	routeMarksByIface   atomic.Pointer[map[string][]uint32]
	routeSetRoutes      atomic.Pointer[map[string]SetRoute]
)

type SetRoute struct {
	Mode        string
	Mark        uint32
	IPv4        bool
	IPv6        bool
	RuleMissing bool
}

func routePublishMarksLocked() {
	marks := make(map[string][]uint32)
	routes := make(map[string]SetRoute, len(routeRuleCache))
	for id, st := range routeRuleCache {
		if st.mode == config.RoutingModeInterface && st.iface != "" && st.mark != 0 {
			marks[st.iface] = append(marks[st.iface], st.mark)
		}
		routes[id] = SetRoute{Mode: st.mode, Mark: st.mark, IPv4: st.ipv4, IPv6: st.ipv6, RuleMissing: st.mode == config.RoutingModeInterface && !routeIfaceHasRule(st)}
	}
	routeMarksByIface.Store(&marks)
	routeSetRoutes.Store(&routes)
	routePublishWSReuseDivertsLocked()
	routePublishCollectedRoutesLocked()
}

func RoutingSetRoute(setID string) (SetRoute, bool) {
	p := routeSetRoutes.Load()
	if p == nil {
		return SetRoute{}, false
	}
	route, ok := (*p)[setID]
	return route, ok
}

func RoutedIfaceMarks(iface string) []uint32 {
	if p := routeMarksByIface.Load(); p != nil {
		return (*p)[iface]
	}
	return nil
}

func getRouteBackend(cfg *config.Config) routeBackend {
	if routeEngine != nil {
		return routeEngine
	}
	be := detectFirewallBackend(cfg)
	nft := &routeNftBackend{}
	ipt := &routeIptBackend{legacy: be == backendIPTablesLegacy}
	routeEngineMissing = ""
	switch be {
	case backendNFTables:
		if nft.available() {
			routeEngine = nft
		}
	default:
		if ipt.available() {
			routeEngine = ipt
		}
	}
	if routeEngine == nil && nft.available() {
		routeEngine = nft
		routeEngineMissing = ipt.missingTool()
	} else if routeEngine == nil && ipt.available() {
		routeEngine = ipt
	}
	return routeEngine
}

func RoutingHandleDNS(cfg *config.Config, set *config.SetConfig, ips []net.IP) {
	routeHandleDNS(cfg, set, keepLearnedIPs(cfg, set, ips), nil)
}

func routeHandleDNS(cfg *config.Config, set *config.SetConfig, ips []net.IP, stale func() bool) {
	if cfg == nil || set == nil || !set.Routing.Enabled || len(ips) == 0 || routeIPSetBlocked.Load() {
		return
	}
	if set.Targets.DomainOnly {
		return
	}
	mode := set.Routing.Mode
	if mode == "" {
		mode = config.RoutingModeInterface
	}
	if mode == config.RoutingModeInterface && set.Routing.EgressInterface == "" {
		return
	}
	if !hasBinary("ip") {
		log.Tracef("Routing: ip binary is missing, skipping")
		return
	}

	routeMu.Lock()
	defer routeMu.Unlock()
	defer routePublishMarksLocked()

	if stale != nil && stale() {
		routeAddToInstalledSet(set, ips)
		return
	}
	if st, ok := routeRuleCache[set.Id]; ok && st.bypass != 0 && routeSyncedCfg != nil && routeQueueBypassMark(cfg) != routeQueueBypassMark(routeSyncedCfg) {
		if be := routeEngine; be != nil && !st.domainOnly {
			failed := routeAddIPsToSets(be, st, routeSetTTL(set), ips, st.ipv4, st.ipv6)
			routeAsyncStampExcept(set, ips, failed)
		}
		return
	}

	be := getRouteBackend(cfg)
	if be == nil {
		log.Tracef("Routing: no firewall backend available (need nft or iptables+ipset)")
		return
	}

	cur := buildRouteState(cfg, set)
	cur.set = set
	if old, ok := routeRuleCache[set.Id]; ok && routeStateSameConfig(old, cur) {
		routeNoteInstalled(set.Id)
		failed := routeAddIPsToSets(be, cur, routeSetTTL(set), ips, cur.ipv4, cur.ipv6)
		routeAsyncStampExcept(set, ips, failed)
		return
	}
	if mode == config.RoutingModeProxy {
		if !cfg.WantsProxyListener(set) {
			log.Tracef("Routing: no proxy listener serves set '%s', so %d address(es) are not routed through it", set.Name, len(ips))
			return
		}
	} else if !config.RoutingIsBlock(cur.mode) && !set.DeclaresDestinationTargets() && !routeSetHasDestination(cfg, set) && !(set.EscalatedTo && mode == config.RoutingModeInterface) {
		log.Tracef("Routing: set '%s' has no target and routes nothing, so %d address(es) are not routed through it", set.Name, len(ips))
		return
	}
	if routeInstallFailedRecently(set.Id) {
		log.Tracef("Routing: set '%s' failed to install less than %v ago, so this answer does not try again", set.Name, routeInstallFailureMemo)
		return
	}
	routeResolveGateways(cfg, set, &cur, newRouteGatewayProbe())
	routeResolveTunnelPort(&cur)

	if err := be.ensureBase(); err != nil {
		routeNoteInstallFailed(set.Id)
		log.Errorf("Routing: failed to ensure base (%s): %v", be.name(), err)
		return
	}

	if !config.RoutingIsBlock(cur.mode) && (cur.mark == 0 || cur.table <= 0) {
		routeNoteInstallFailed(set.Id)
		routeWarnIncomplete(set, "b4 could not take a routing table of its own for it")
		return
	}
	sources := routeNormalizedSources(set.Routing.SourceInterfaces)

	retireOld := func() {}
	previous := routeState{}
	hadPrevious := false
	if old, ok := routeRuleCache[set.Id]; ok {
		if !routeStateEqual(old, cur) {
			previous, hadPrevious = old, true
			if routeRebuildRemovesOldAtOnce(old, cur) {
				previous = previous.withoutReuseDiversion()
			}
			retireOld = routeCleanupForRebuild(be, old, cur)
			delete(routeRuleCache, set.Id)
			routeForgetSetLearnState(set.Id)
		}
	}

	if _, ok := routeRuleCache[set.Id]; !ok {
		routeProbeCollectedConnmark(be, map[string]*config.SetConfig{set.Id: set})
		sourcesBefore := routeSourceIPSnapshot(set.Id)
		err := routePrepareCollected(be, cfg, set, cur)
		if err == nil {
			if config.RoutingIsBlock(cur.mode) {
				err = routeEnsureBlockRule(be, cfg, set, cur, sources)
			} else if config.RoutingUsesTProxy(cur.mode) {
				err = routeEnsureProxyRule(be, cfg, set, cur, sources)
			} else {
				err = routeEnsureRule(be, cfg, set, cur, sources)
			}
		}
		if err != nil {
			restored := routeRestoreSourceIPs(be, set.Id, sourcesBefore)
			if hadPrevious {
				if !restored {
					previous.sourceIPKey += routeSourceIPUnrestored
				}
				routeRuleCache[set.Id] = previous
			}
			routeNoteInstallFailed(set.Id)
			log.Errorf("Routing: failed to ensure rule for set '%s': %v", set.Name, err)
			return
		}
		routeRuleCache[set.Id] = cur
		routeNoteInstalled(set.Id)
		routeNoteSetRecovered(set.Id)
		routeHurrySyncRetry()
		retireOld()
		routeRetireSourceIPSets(be, cfg, set)
		routeRestoreStaticEntries(be, set, cur)
		switch cur.mode {
		case config.RoutingModeMTProtoWS:
			log.Infof("Routing [%s]: enabled MTProto-WS set '%s' mark=0x%x port=%d", be.name(), set.Name, cur.mark, cur.tproxyPort)
		case config.RoutingModeProxy:
			log.Infof("Routing [%s]: enabled proxy set '%s' -> %s:%d mark=0x%x port=%d", be.name(), set.Name, set.Routing.Upstream.Host, set.Routing.Upstream.Port, cur.mark, cur.tproxyPort)
		case config.RoutingModeBlock:
			log.Infof("Routing [%s]: enabled block set '%s' action=%s", be.name(), set.Name, cur.blockAction)
		default:
			gw := ""
			if cur.egressGW != "" {
				gw = " gw=" + cur.egressGW
			}
			log.Infof("Routing [%s]: enabled set '%s' -> iface=%s%s mark=0x%x table=%d", be.name(), set.Name, set.Routing.EgressInterface, gw, cur.mark, cur.table)
		}
		routeReestablishJumpOrder(be, cfg, true)
	}

	failed := routeAddIPsToSets(be, cur, routeSetTTL(set), ips, cur.ipv4, cur.ipv6)
	routeAsyncStampExcept(set, ips, failed)
}

func routeSetTTL(set *config.SetConfig) int {
	if set.Routing.IPTTLSeconds > 0 {
		return set.Routing.IPTTLSeconds
	}
	return 3600
}

func RoutingLearnIP(cfg *config.Config, set *config.SetConfig, ip net.IP) {
	if cfg == nil || set == nil || ip == nil || !set.Routing.Enabled {
		return
	}
	if config.RoutingIsBlock(set.Routing.Mode) || !keepLearned(cfg, set, ip) {
		return
	}
	routeLearnIP(cfg, set, ip)
}

func routeLearnIP(cfg *config.Config, set *config.SetConfig, ip net.IP) {
	routeMu.Lock()
	defer routeMu.Unlock()

	st, ok := routeRuleCache[set.Id]
	if !ok {
		return
	}
	be := routeEngine
	if be == nil {
		return
	}

	ttl := set.Routing.IPTTLSeconds
	if ttl <= 0 {
		ttl = 3600
	}

	now := time.Now()
	refresh := time.Duration(ttl) * time.Second / 2
	key := set.Id + "|" + ip.String()
	if last, seen := routeLearnLast[key]; seen && now.Sub(last) < refresh {
		return
	}
	routePruneStamps(routeLearnLast, routeLearnLastMax, now, refresh)
	routeLearnLast[key] = now

	routeAddIPsToSets(be, st, ttl, []net.IP{ip}, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
}

func RoutingLearnHost(cfg *config.Config, set *config.SetConfig, host string) {
	if cfg == nil || set == nil || !set.Routing.Enabled {
		return
	}
	if config.RoutingIsBlock(set.Routing.Mode) || set.Targets.DomainOnly {
		return
	}

	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" || net.ParseIP(host) != nil {
		return
	}
	for _, d := range set.Targets.SNIDomains {
		if strings.ToLower(strings.TrimSpace(d)) == host {
			return
		}
	}

	ttl := set.Routing.IPTTLSeconds
	if ttl <= 0 {
		ttl = 3600
	}

	routeMu.Lock()
	if _, ok := routeRuleCache[set.Id]; !ok {
		routeMu.Unlock()
		return
	}

	now := time.Now()
	refresh := time.Duration(ttl) * time.Second / 2
	key := set.Id + "|" + host
	if last, seen := routeHostResolvedAt[key]; seen && now.Sub(last) < refresh {
		routeMu.Unlock()
		return
	}
	routeHostResolvedAt[key] = now

	hosts := routeLearnedHosts[set.Id]
	if hosts == nil {
		hosts = make(map[string]time.Time)
		routeLearnedHosts[set.Id] = hosts
	}
	hosts[host] = now
	if len(hosts) > routeMaxLearnedHosts {
		oldest, oldestAt := "", now
		for h, t := range hosts {
			if !t.After(oldestAt) {
				oldest, oldestAt = h, t
			}
		}
		if oldest != "" {
			delete(hosts, oldest)
			delete(routeHostResolvedAt, set.Id+"|"+oldest)
		}
	}
	routeMu.Unlock()

	cfgSnapshot := *cfg
	go func(c *config.Config, s *config.SetConfig, h string) {
		ips := routeResolveHost(c, s, h)
		if len(ips) == 0 {
			return
		}
		log.Tracef("Routing: learned host %s -> %d IPs (set: %s)", h, len(ips), s.Name)
		if !routeAddResolvedIPs(c, s, ips) {
			routeMu.Lock()
			delete(routeHostResolvedAt, s.Id+"|"+h)
			routeMu.Unlock()
		}
	}(&cfgSnapshot, set, host)
}

func routeSameResolveTargets(a, b *config.SetConfig) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Targets.DomainOnly != b.Targets.DomainOnly || len(a.Targets.SNIDomains) != len(b.Targets.SNIDomains) {
		return false
	}
	if !a.DNS.SameRoutingResolver(&b.DNS) {
		return false
	}
	counts := make(map[string]int, len(a.Targets.SNIDomains))
	for _, domain := range a.Targets.SNIDomains {
		counts[strings.ToLower(strings.TrimSpace(domain))]++
	}
	for _, domain := range b.Targets.SNIDomains {
		key := strings.ToLower(strings.TrimSpace(domain))
		if counts[key] == 0 {
			return false
		}
		counts[key]--
	}
	return true
}

func routeAddResolvedIPs(cfg *config.Config, set *config.SetConfig, ips []net.IP) bool {
	if cfg == nil || set == nil || len(ips) == 0 {
		return true
	}
	ips = keepLearnedIPs(cfg, set, ips)

	routeMu.Lock()
	defer routeMu.Unlock()

	st, ok := routeRuleCache[set.Id]
	if !ok {
		return false
	}
	if st.set != nil && st.set != set {
		if !routeSameResolveTargets(st.set, set) {
			log.Tracef("Routing: dropping %d resolved IPs for set %s, its targets changed while they were being resolved", len(ips), set.Name)
			return false
		}
		set = st.set
	}
	if config.RoutingIsBlock(st.mode) || set.Targets.DomainOnly {
		return true
	}
	be := routeEngine
	if be == nil {
		return true
	}

	ttl := set.Routing.IPTTLSeconds
	if ttl <= 0 {
		ttl = 3600
	}
	routeAddIPsToSets(be, st, ttl, ips, st.ipv4, st.ipv6)
	return true
}

func routeAddToInstalledSet(set *config.SetConfig, ips []net.IP) {
	st, ok := routeRuleCache[set.Id]
	if !ok {
		log.Tracef("Routing: dropping %d queued IPs for set %s, its rules were removed while they waited", len(ips), set.Name)
		return
	}
	if st.set != nil && st.set != set {
		if !routeQueuedTargetsKept(set, st.set) {
			log.Tracef("Routing: dropping %d queued IPs for set %s, its targets changed while they waited", len(ips), set.Name)
			return
		}
		set = st.set
	}
	be := routeEngine
	if be == nil || set.Targets.DomainOnly {
		return
	}
	failed := routeAddIPsToSets(be, st, routeSetTTL(set), ips, st.ipv4, st.ipv6)
	routeAsyncStampExcept(set, ips, failed)
}

func routeQueuedTargetsKept(was, now *config.SetConfig) bool {
	if was == nil || now == nil {
		return was == now
	}
	if was.Targets.DomainOnly != now.Targets.DomainOnly {
		return false
	}
	if !was.DNS.SameRoutingResolver(&now.DNS) {
		return false
	}
	return routeNamesCovered(was.Targets.SNIDomains, now.Targets.SNIDomains) &&
		routeNamesCovered(was.Targets.GeoSiteCategories, now.Targets.GeoSiteCategories) &&
		routeNamesCovered(was.Targets.DomainsToMatch, now.Targets.DomainsToMatch)
}

func routeNamesCovered(was, now []string) bool {
	if slices.Equal(was, now) {
		return true
	}
	have := make(map[string]struct{}, len(now))
	for _, name := range now {
		have[strings.ToLower(strings.TrimSpace(name))] = struct{}{}
	}
	for _, name := range was {
		if _, ok := have[strings.ToLower(strings.TrimSpace(name))]; !ok {
			return false
		}
	}
	return true
}

var DNSNames *dns.NameCache

var routeSetLookup dns.LookupFunc = dns.LookupIPs

func routeResolveHost(cfg *config.Config, set *config.SetConfig, host string) []net.IP {
	return routeResolveHostContext(context.Background(), context.Background(), cfg, set, host)
}

func routeResolveHostContext(parent, life context.Context, cfg *config.Config, set *config.SetConfig, host string) []net.IP {
	var servers []dns.Server
	useSet, strict := false, false
	if set != nil {
		servers, useSet = dns.SetServers(set.DNS.Enabled, set.DNS.TargetDNS, set.DNS.DoHURL, set.DNS.Upstreams)
		strict = set.DNS.Strict
	}
	for i := range servers {
		servers[i].Mark, servers[i].Timeout = int(cfg.MainInjectedMark()), cfg.DNSQueryTimeout()
	}
	if useSet && strict && dns.AllSourcesCooling(servers) {
		if len(servers) == 1 {
			log.Tracef("Routing: set '%s' skips resolving %s, its resolver %s is cooling down after repeated failures", set.Name, host, dns.SourceLabel(servers[0].Source))
		} else {
			log.Tracef("Routing: set '%s' skips resolving %s, every resolver of the set is cooling down after repeated failures", set.Name, host)
		}
		return nil
	}

	ctx, cancel := context.WithTimeout(parent, dns.ServersBudget(servers, cfg.DNSQueryTimeout())+time.Second)
	defer cancel()

	ips, err := dns.LookupWithFallback(ctx, routeSetLookup, servers, dns.Options{Life: life, Strict: strict, Background: true}, useSet, host, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
	if err != nil {
		log.Tracef("Routing: resolve %s failed: %v", host, err)
		return nil
	}
	DNSNames.Observe(nil, host, ips)
	return ips
}

func buildRouteState(cfg *config.Config, set *config.SetConfig) routeState {
	mode := set.Routing.Mode
	if mode == "" {
		mode = config.RoutingModeInterface
	}
	sources := routeNormalizedSources(set.Routing.SourceInterfaces)
	sourcesKey := strings.Join(sources, ",")
	setV4, setV6 := routeBuildSetNames(set.Id)
	chainPre, chainOut, chainSNAT := routeBuildChainNames(set.Id)

	st := routeState{
		collected:   set.Targets.UseCollectedIPs,
		setID:       set.Id,
		domainOnly:  set.Targets.DomainOnly,
		mode:        mode,
		sourcesKey:  sourcesKey,
		sources:     sources,
		deviceKey:   routeSetDeviceGate(cfg, set).key(),
		sourceIPKey: routeSourceIPKey(set),
		srcScoped:   routeSetIsSourceScoped(set),
		ipv4:        cfg.Queue.IPv4Enabled,
		ipv6:        cfg.Queue.IPv6Enabled,
		setV4:       setV4, setV6: setV6,
		chainPre: chainPre, chainOut: chainOut, chainSNAT: chainSNAT,
		chainQUIC: routeBuildQUICChainName(set.Id),
		chainQOut: routeBuildQUICOutChainName(set.Id),
	}

	if config.RoutingIsBlock(mode) {
		st.blockAction = config.NormalizeBlockAction(set.Routing.BlockAction)
	} else if config.RoutingUsesTProxy(mode) {
		mark, port := proxyMarkAndPort(cfg, set)
		st.mark = mark
		st.table = proxyTable(cfg)
		st.tproxyPort = port
		st.upstreamKey = fmt.Sprintf("%s:%d|%s|udp=%t", set.Routing.Upstream.Host, set.Routing.Upstream.Port, set.Routing.Upstream.Username, set.Routing.Upstream.UDP)
		st.udpPorts = set.RoutedUDPPortSpec()
		st.quicReject = mode == config.RoutingModeProxy && st.udpPorts == "" && (!set.Routing.Upstream.UDP || set.BlocksQUIC())
		if mode == config.RoutingModeWSReuse {
			st.reuseV4, st.reuseV6 = set.MatchesIPVersion(4), set.MatchesIPVersion(6)
		}
	} else {
		mark, table := routeResolveIDs(cfg, set)
		st.mark = mark
		st.table = table
		st.iface = set.Routing.EgressInterface
		st.egressIP = set.Routing.EgressIP
		st.egressGW = set.Routing.EgressGateway
		st.routerOut = set.RoutingIncludesRouterTraffic()
		st.killSwitch = set.Routing.KillSwitch
	}
	if !config.RoutingIsBlock(mode) {
		st.bypass = routeQueueBypassMark(cfg)
	}
	return st
}

func routeStateEqual(a, b routeState) bool {
	return routeStateSameConfig(a, b) &&
		a.gwV4 == b.gwV4 &&
		a.gwV6 == b.gwV6 &&
		slices.Equal(a.gwPeersV4, b.gwPeersV4) &&
		a.tunnel == b.tunnel &&
		a.tunnelPort == b.tunnelPort
}

func routeStateSameConfig(a, b routeState) bool {
	return a.collected == b.collected && a.mode == b.mode &&
		a.domainOnly == b.domainOnly &&
		a.mark == b.mark &&
		a.bypass == b.bypass &&
		a.table == b.table &&
		a.iface == b.iface &&
		a.egressGW == b.egressGW &&
		a.egressIP == b.egressIP &&
		a.tproxyPort == b.tproxyPort &&
		a.upstreamKey == b.upstreamKey &&
		a.udpPorts == b.udpPorts &&
		a.blockAction == b.blockAction &&
		a.quicReject == b.quicReject &&
		a.reuseV4 == b.reuseV4 &&
		a.reuseV6 == b.reuseV6 &&
		a.sourcesKey == b.sourcesKey &&
		a.deviceKey == b.deviceKey &&
		a.sourceIPKey == b.sourceIPKey &&
		a.srcScoped == b.srcScoped &&
		a.routerOut == b.routerOut &&
		a.killSwitch == b.killSwitch &&
		a.ipv4 == b.ipv4 &&
		a.ipv6 == b.ipv6
}

func routeCleanupAny(be routeBackend, st routeState) {
	routeCleanupAnyKeeping(be, st, false)
}

func routeCleanupAnyKeeping(be routeBackend, st routeState, keepSets bool) {
	if config.RoutingIsBlock(st.mode) {
		routeCleanupBlockRule(be, st, keepSets)
		return
	}
	if config.RoutingUsesTProxy(st.mode) {
		routeCleanupProxyRule(be, st, keepSets)
		return
	}
	routeCleanupRule(be, st, keepSets)
}

func routeDropSets(be routeBackend, st routeState, keepSets bool) {
	if keepSets {
		return
	}
	delete(routeStaticApplied, st.setID)
	guards := slices.Sorted(maps.Keys(routeCollectedApplied[st.setID]))
	for _, name := range guards {
		routeDropCollectedSet(be, name, true)
	}
	delete(routeCollectedApplied, st.setID)
	routeDropSourceIPSets(be, st.setID)
	if st.ipv4 || be.hasIPSet(st.setV4) {
		be.flushIPSet(st.setV4)
		be.destroyIPSet(st.setV4)
	}
	if st.ipv6 || be.hasIPSet(st.setV6) {
		be.flushIPSet(st.setV6)
		be.destroyIPSet(st.setV6)
	}
}

func routeRebuildRemovesOldAtOnce(old, cur routeState) bool {
	sameShape := config.RoutingIsBlock(old.mode) == config.RoutingIsBlock(cur.mode) &&
		config.RoutingUsesTProxy(old.mode) == config.RoutingUsesTProxy(cur.mode)
	sameFamilies := old.ipv4 == cur.ipv4 && old.ipv6 == cur.ipv6
	if config.RoutingUsesTProxy(old.mode) {
		return !sameShape || !sameFamilies
	}
	return !sameShape || !sameFamilies || config.RoutingIsBlock(old.mode)
}

func routeCleanupForRebuild(be routeBackend, old, cur routeState) func() {
	sameShape := config.RoutingIsBlock(old.mode) == config.RoutingIsBlock(cur.mode) &&
		config.RoutingUsesTProxy(old.mode) == config.RoutingUsesTProxy(cur.mode)
	keepSets := sameShape && old.setV4 == cur.setV4 && old.setV6 == cur.setV6

	sameFamilies := old.ipv4 == cur.ipv4 && old.ipv6 == cur.ipv6

	if sameShape && sameFamilies && config.RoutingUsesTProxy(old.mode) {
		return func() {
			if !cur.quicReject {
				routeCleanupQUICReject(be, old)
			} else if routeQUICOutChain(cur) == "" {
				routeDropQUICChain(be, routeQUICOutChain(old), routeNftBlockOut, "OUTPUT")
			}
			if old.mark == cur.mark && old.table == cur.table {
				return
			}
			removeProxyInputAccept(be, old.mark)
			if hasBinary("ip") && old.table > 0 {
				routeDelRuleAllForms(old.mark, fmt.Sprintf("%d", old.table))
				if old.mark != cur.mark {
					routeDelSourceCheckRules(old.mark)
				}
			}
		}
	}

	if routeRebuildRemovesOldAtOnce(old, cur) {
		routeCleanupAnyKeeping(be, old, keepSets)
		if config.RoutingUsesTProxy(cur.mode) {
			proxyTableHold(cur.table)
		}
		return func() {}
	}

	if old.iface != cur.iface || old.egressIP != cur.egressIP {
		routeReleaseEgressAddress(old.iface, old.egressIP)
	}
	if old.iface != cur.iface {
		routeReleaseRPFilter(old.iface, old.setID)
	}

	return func() {
		if !hasBinary("ip") {
			return
		}
		tableStr := fmt.Sprintf("%d", old.table)
		if (old.mark != cur.mark || old.table != cur.table) && routeMarkTableUsers(old.mark, old.table) == 0 {
			routeDelRuleAllForms(old.mark, tableStr)
		}
		if old.table != cur.table {
			v4, v6 := routeTableFamilyUsers(old.table)
			routeDeleteOwnRoutes(old.iface, tableStr, old.ipv4 && v4 == 0, old.ipv6 && v6 == 0)
		}
	}
}

func routeAddIPsToSets(be routeBackend, st routeState, ttl int, ips []net.IP, ipv4Enabled, ipv6Enabled bool) []string {
	v4 := make([]string, 0, len(ips))
	v6 := make([]string, 0, len(ips))
	seen4 := make(map[string]struct{}, len(ips))
	seen6 := make(map[string]struct{}, len(ips))
	var static map[string]struct{}
	if ttl > 0 && be.learnedSharesStatic() {
		static = routeStaticApplied[st.setID].hosts
	}
	now := time.Now()
	take := func(s string) bool {
		if _, listed := static[s]; listed {
			return false
		}
		return ttl <= 0 || routeRefreshDue(st.setID+"|"+s, ttl, now)
	}

	for _, ip := range ips {
		if ip4 := ip.To4(); ip4 != nil {
			if !ipv4Enabled {
				continue
			}
			s := ip4.String()
			if _, ok := seen4[s]; ok {
				continue
			}
			seen4[s] = struct{}{}
			if take(s) {
				v4 = append(v4, s)
			}
			continue
		}
		if ip6 := ip.To16(); ip6 != nil {
			if !ipv6Enabled {
				continue
			}
			s := ip6.String()
			if _, ok := seen6[s]; ok {
				continue
			}
			seen6[s] = struct{}{}
			if take(s) {
				v6 = append(v6, s)
			}
		}
	}

	var failed []string
	if len(v4) > 0 {
		failed = append(failed, be.addElements(st.setV4, v4, ttl)...)
	}
	if len(v6) > 0 {
		failed = append(failed, be.addElements(st.setV6, v6, ttl)...)
	}
	if ttl > 0 && len(failed) > 0 {
		routeForgetLearnedEntries(st.setID, failed)
	}
	return failed
}

func routeCollectEntries(set *config.SetConfig) (v4, v6 []string) {
	if set == nil || len(set.TargetIPs()) == 0 {
		return nil, nil
	}

	seen := make(map[string]struct{}, len(set.TargetIPs()))

	for _, raw := range set.TargetIPs() {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}

		var entry string
		var isV6 bool

		if strings.Contains(raw, "/") {
			ip, ipNet, err := net.ParseCIDR(raw)
			if err != nil || ip == nil || ipNet == nil {
				continue
			}
			entry = ipNet.String()
			isV6 = ip.To4() == nil
		} else {
			ip := net.ParseIP(raw)
			if ip == nil {
				continue
			}
			entry = ip.String()
			isV6 = ip.To4() == nil
		}

		if _, ok := seen[entry]; ok {
			continue
		}
		seen[entry] = struct{}{}

		if isV6 {
			v6 = append(v6, entry)
		} else {
			v4 = append(v4, entry)
		}
	}

	return v4, v6
}

func RoutingClearAll() {
	routePhaseMu.Lock()
	defer routePhaseMu.Unlock()
	routeMu.Lock()
	defer routeMu.Unlock()
	defer routePublishMarksLocked()
	routeAsyncForgetAll()
	routeInstallFailedAt.Range(func(setID, _ any) bool {
		routeInstallFailedAt.Delete(setID)
		return true
	})

	be := routeEngine
	if be == nil {
		nft := &routeNftBackend{}
		if nft.available() {
			nft.clearAll()
		}
		for _, legacy := range []bool{false, true} {
			ipt := &routeIptBackend{legacy: legacy}
			if hasBinary(ipt.ipt4()) || hasBinary(ipt.ipt6()) {
				ipt.clearAll()
			}
		}
		routeSweepOwnRules()
	} else {
		for id, st := range routeRuleCache {
			routeCleanupAny(be, st)
			delete(routeRuleCache, id)
		}
		be.clearAll()
	}
	routeRuleCache = make(map[string]routeState)
	routeIfaceAuto = make(map[string]routeState)
	routeEngine = nil
	routeEngineMissing = ""
	routeSyncedCfg = nil
	routeClearSyncRetry()
	routeSyncOutcome = routeSyncReport{}
	proxyTableForget()
	routeForgetRtTableNames()
	routeForgetRPFilterState()
	routeIfaceSeen = make(map[string]bool)
	routeForgetCTMarkVerdict()
	routeLastReResolve = make(map[string]time.Time)
	routeLearnLast = make(map[string]time.Time)
	routeRefreshedAt = make(map[string]time.Time)
	routeLearnedHosts = make(map[string]map[string]time.Time)
	routeHostResolvedAt = make(map[string]time.Time)
	routeOwnedAddrs = make(map[string]bool)
	routeStaticApplied = make(map[string]routeStaticEntries)
	routeCollectedApplied = make(map[string]map[string][]string)
	routeSourceIPApplied = make(map[string]map[string][]string)
	routeForgetCollectedConnmark()
	routeEgressLoopWarned = sync.Map{}
	routeGatewayWarned = sync.Map{}
	routeLocalGuardForgetLists()
}

func RoutingActiveIPSetNames(ipv4, ipv6 bool) []string {
	routeMu.Lock()
	defer routeMu.Unlock()

	seen := make(map[string]bool)
	var names []string
	add := func(n string) {
		if n == "" || seen[n] {
			return
		}
		seen[n] = true
		names = append(names, n)
	}
	for _, st := range routeRuleCache {
		if config.RoutingIsBlock(st.mode) {
			continue
		}
		if ipv4 {
			add(st.setV4)
		}
		if ipv6 {
			add(st.setV6)
		}
	}
	sort.Strings(names)
	return names
}

func RoutingRulesPresent(cfg *config.Config) bool {
	if cfg == nil {
		return true
	}

	routeMu.Lock()
	defer routeMu.Unlock()

	if len(routeRuleCache) == 0 {
		return true
	}

	be := getRouteBackend(cfg)
	if be == nil {
		return true
	}

	if !routeCollectedGuardsPresent(be, cfg) {
		return false
	}

	switch eng := be.(type) {
	case *routeNftBackend:
		return routeNftRulesPresent(cfg)
	case *routeIptBackend:
		held := routeCTMarkIsHeld()
		if !routeIptRulesPresent(eng, cfg) {
			return false
		}
		return held == routeCTMarkIsHeld()
	}
	return true
}

// parseNftRouteChains scans `nft list table inet b4_route` into the set of
// chains that exist and, per chain, the marks it returns on. Kept separate from
// the command so the brace handling can be tested against real output: a set's
// element list closes with a brace too, and mistaking that for the end of a
// chain would lose the rules that follow.
func parseNftRouteChains(out string) (present map[string]bool, bypass map[string]map[uint32]bool) {
	present = make(map[string]bool)
	bypass = make(map[string]map[uint32]bool)
	chain := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "chain "):
			chain = strings.TrimSpace(strings.TrimSuffix(line[len("chain "):], "{"))
			present[chain] = true
			continue
		case line == "}":
			chain = ""
			continue
		case chain == "":
			continue
		}
		if m, verb, ok := nftParseMarkRule(line); ok && verb == "return" {
			if bypass[chain] == nil {
				bypass[chain] = make(map[uint32]bool)
			}
			bypass[chain][m] = true
		}
	}
	return present, bypass
}

// routeNftTerse tracks whether this nft understands the terse listing. A full dump
// prints every address a set has learned, so on a router doing its job it grows
// without limit and is re-read on every monitor tick, while nothing the checks below
// read comes from those elements.
var routeNftTerse atomic.Bool

func init() {
	routeNftTerse.Store(true)
}

func routeNftListRouteTable() (string, error) {
	if routeNftTerse.Load() {
		out, err := run("nft", "-t", "list", "table", "inet", routeNftTable)
		if err == nil {
			return out, nil
		}
		routeNftTerse.Store(false)
	}
	return run("nft", "list", "table", "inet", routeNftTable)
}

func routeNftRulesPresent(cfg *config.Config) bool {
	out, err := routeNftListRouteTable()
	if err != nil || strings.TrimSpace(out) == "" {
		return false
	}

	present, bypass := parseNftRouteChains(out)
	var rules map[string]map[string]bool
	listedRules := func() map[string]map[string]bool {
		if rules == nil {
			rules = routeNftChainRules(out)
		}
		return rules
	}

	for _, st := range routeRuleCache {
		if !routeNftSourceGuardsPresent(cfg, st, listedRules) {
			return false
		}
		for _, c := range routeStateChains(st) {
			if !present[c.chain] {
				return false
			}
			if !c.wantBypass {
				continue
			}
			for _, m := range routeBypassMarks(cfg) {
				if !bypass[c.chain][m] {
					log.Tracef("Routing: chain %s lost its bypass on mark 0x%x", c.chain, m)
					return false
				}
			}
		}
	}
	return true
}

type routeChainRef struct {
	chain, table string
	wantBypass   bool
	parent       string
}

func routeWantsOutputJump(st routeState) bool {
	if config.RoutingUsesTProxy(st.mode) {
		return !st.srcScoped
	}
	return true
}

func routeStateChains(st routeState) []routeChainRef {
	switch {
	case config.RoutingIsBlock(st.mode):
		return []routeChainRef{{st.chainPre, "filter", false, "FORWARD"}}
	case config.RoutingUsesTProxy(st.mode):
		refs := []routeChainRef{{st.chainPre, "mangle", true, "PREROUTING"}}
		if routeWantsOutputJump(st) {
			refs = append(refs, routeChainRef{st.chainOut, "mangle", true, "OUTPUT"})
		}
		if st.quicReject && st.chainQUIC != "" {
			refs = append(refs, routeChainRef{st.chainQUIC, "filter", true, "FORWARD"})
			if out := routeQUICOutChain(st); out != "" {
				refs = append(refs, routeChainRef{out, "filter", true, "OUTPUT"})
			}
		}
		return refs
	default:
		refs := []routeChainRef{
			{st.chainPre, "mangle", true, "PREROUTING"},
			{st.chainOut, "mangle", true, "OUTPUT"},
		}
		return append(refs, routeChainRef{st.chainSNAT, "nat", false, "POSTROUTING"})
	}
}

// routeBypassMarks lists the marks a diverting chain must return on.
func routeBypassMarks(cfg *config.Config) []uint32 {
	return []uint32{routeQueueBypassMark(cfg), SelfDialMark}
}

func routeIptRulesPresent(be *routeIptBackend, cfg *config.Config) bool {
	needed := make(map[string]map[string]bool)
	jumps := make(map[string]string)
	for _, st := range routeRuleCache {
		for _, c := range routeStateChains(st) {
			if needed[c.table] == nil {
				needed[c.table] = make(map[string]bool)
			}
			needed[c.table][c.chain] = needed[c.table][c.chain] || c.wantBypass
			if c.parent != "" {
				jumps[c.table+"|"+c.chain] = c.parent
			}
		}
	}
	if len(needed) == 0 {
		return true
	}

	for _, v6 := range []bool{false, true} {
		if v6 && !cfg.Queue.IPv6Enabled {
			continue
		}
		if !v6 && !cfg.Queue.IPv4Enabled {
			continue
		}
		cmd := be.iptFor(v6)
		if !hasBinary(cmd) {
			continue
		}
		jumpless := make(map[string]bool)
		for _, st := range routeRuleCache {
			for _, chain := range routeJumplessGatedChains(cfg, st, v6) {
				jumpless[chain] = true
			}
		}
		for table, wantChains := range needed {
			out, err := run(cmd, "-w", "-t", table, "-L", "-n", "-v", "-x")
			if err != nil {
				return false
			}
			chains := parseIptDump(out)
			for _, st := range routeRuleCache {
				if !routeIptSourceGuardsPresent(cfg, st, table, v6, chains) {
					return false
				}
			}
			if !v6 && table == "mangle" {
				routeCheckCTMarkFromDump(chains)
			}
			for chain, wantBypass := range wantChains {
				if _, ok := chains[chain]; !ok {
					return false
				}
				if parent := jumps[table+"|"+chain]; parent != "" && !jumpless[chain] && !iptDumpJumpsTo(chains, parent, chain) {
					log.Infof("Routing: %s still exists but nothing in %s %s jumps to it any more, so no packet reaches it; the router's own firewall was rebuilt under b4 and its rules are being put back", chain, table, parent)
					return false
				}
				if !wantBypass {
					continue
				}
				for _, m := range routeBypassMarks(cfg) {
					if !iptDumpReturnsOn(chains, chain, m) {
						log.Tracef("Routing: chain %s lost its bypass on mark 0x%x", chain, m)
						return false
					}
				}
			}
		}
	}
	return true
}

func RoutingForceResync(cfg *config.Config) {
	routePhaseMu.Lock()
	defer routePhaseMu.Unlock()
	routingForceResync(cfg)
}

func routingForceResync(cfg *config.Config) {
	if cfg == nil {
		return
	}

	routeMu.Lock()
	defer routeMu.Unlock()
	defer routePublishMarksLocked()
	for id, st := range routeRuleCache {
		if st.routerOut && routeRouterRuleWanted(st) {
			if routeRouterRuleHeld == nil {
				routeRouterRuleHeld = make(map[string]routePolicyRuleKey)
			}
			routeRouterRuleHeld[id] = routePolicyRuleKey{mark: st.mark, table: st.table, prio: routeRouterRulePriority}
		}
	}
	routeRuleCache = make(map[string]routeState)
	routeIfaceAuto = make(map[string]routeState)
	routeLastReResolve = make(map[string]time.Time)
	routeLearnLast = make(map[string]time.Time)
	routeRefreshedAt = make(map[string]time.Time)
	routeHostResolvedAt = make(map[string]time.Time)
	routeLocalGuardForgetLists()
	routingSyncConfigLocked(cfg)
}

func routingSyncedConfig() *config.Config {
	routeMu.Lock()
	defer routeMu.Unlock()
	return routeSyncedCfg
}

func routingSyncRetryConfig() *config.Config {
	routeMu.Lock()
	defer routeMu.Unlock()
	return routeSyncRetry
}

func routeQueueSyncRetry(cfg *config.Config) {
	if routeSyncRetry == cfg && routeSyncRetryOwn && routeSyncRetryDelay > 0 {
		next := routeSyncRetryDelay * 2
		if next >= routeSyncRetryMax {
			if routeSyncRetryDelay < routeSyncRetryMax {
				log.Warnf("Routing: the routing sync keeps failing; b4 retries it every %v until it succeeds and logs these retries at trace level only. System Info shows the last error and the time of the next attempt under Firewall", routeSyncRetryMax)
			}
			next = routeSyncRetryMax
		}
		routeSyncRetryDelay = next
	} else if routeSyncRetry != cfg || routeSyncRetryDelay == 0 {
		routeSyncRetryDelay = routeSyncRetryBase
	}
	routeSyncRetryOwn = false
	routeSyncRetry = cfg
	if routeSyncRetryTimer != nil {
		routeSyncRetryTimer.Stop()
	}
	delay := routeSyncRetryDelay
	routeSyncRetryAt = time.Now().Add(delay)
	routeSyncRetryTimer = time.AfterFunc(delay, func() { routeRetrySync(cfg) })
	log.Tracef("Routing: the routing sync will be retried in %v", delay)
}

func routeClearSyncRetry() {
	if routeSyncRetryTimer != nil {
		routeSyncRetryTimer.Stop()
		routeSyncRetryTimer = nil
	}
	routeSyncRetry = nil
	routeRouterRuleHeld = nil
	routeSyncRetryDelay = 0
	routeSyncRetryOwn = false
	routeSyncRetryAt = time.Time{}
}

type routeSyncReport struct {
	err      string
	ipsetGap string
	setErrs  map[string]RoutingSetError
	since    time.Time
	attempt  time.Time
}

func routeNoteSyncFailed(attempt time.Time, err string, setErrs map[string]RoutingSetError) {
	since := routeSyncOutcome.since
	if since.IsZero() {
		since = attempt
	}
	routeSyncOutcome = routeSyncReport{err: err, setErrs: setErrs, since: since, attempt: attempt}
}

func routeNoteSyncDone(attempt time.Time) {
	routeSyncOutcome = routeSyncReport{attempt: attempt}
}

func routeNoteSetRecovered(setID string) {
	delete(routeSyncOutcome.setErrs, setID)
	if len(routeSyncOutcome.setErrs) == 0 && routeSyncOutcome.err == "" {
		routeSyncOutcome.since = time.Time{}
	}
}

func routeHurrySyncRetry() {
	if routeSyncRetry == nil || routeSyncRetryTimer == nil || !routeSyncRetryTimer.Stop() {
		return
	}
	cfg := routeSyncRetry
	routeSyncRetryAt = time.Now()
	routeSyncRetryTimer = time.AfterFunc(0, func() { routeRetrySync(cfg) })
	log.Tracef("Routing: a set installed from a DNS answer, so the routing sync that failed is retried now")
}

func RoutingSetsWanted(cfg *config.Config) int {
	n := 0
	for _, set := range cfg.RoutingSets() {
		if set != nil && set.Enabled && set.Routing.Enabled {
			n++
		}
	}
	return n
}

type RoutingSetError struct {
	ID    string
	Set   string
	Error string
}

type RoutingState struct {
	Backend       string
	MissingTool   string
	Installed     int
	Error         string
	IPSetUnusable string
	SetErrors     []RoutingSetError
	FailingSince  time.Time
	LastAttempt   time.Time
	NextRetry     time.Time
}

func RoutingStatus() RoutingState {
	routeMu.Lock()
	defer routeMu.Unlock()
	st := RoutingState{
		Installed:     len(routeRuleCache),
		Error:         routeSyncOutcome.err,
		IPSetUnusable: routeSyncOutcome.ipsetGap,
		FailingSince:  routeSyncOutcome.since,
		LastAttempt:   routeSyncOutcome.attempt,
		NextRetry:     routeSyncRetryAt,
	}
	if routeEngine != nil {
		st.Backend = routeEngine.name()
		st.MissingTool = routeEngineMissing
	}
	for _, e := range routeSyncOutcome.setErrs {
		st.SetErrors = append(st.SetErrors, e)
	}
	sort.Slice(st.SetErrors, func(i, j int) bool {
		a, b := st.SetErrors[i], st.SetErrors[j]
		if a.Set != b.Set {
			return a.Set < b.Set
		}
		return a.ID < b.ID
	})
	return st
}

func routeRetrySync(cfg *config.Config) {
	routePhaseMu.Lock()
	defer routePhaseMu.Unlock()
	routeMu.Lock()
	pending := routeSyncRetry == cfg
	routeSyncRetryOwn = pending
	routeMu.Unlock()
	if !pending {
		return
	}
	log.Tracef("Routing: retrying the routing sync that failed")
	routingSyncConfig(cfg)
	if routingSyncRetryConfig() == nil && !routeIPSetBlocked.Load() {
		log.Infof("Routing: the routing sync that failed has been retried successfully")
	}
}

func RoutingSyncConfig(cfg *config.Config) {
	routePhaseMu.Lock()
	defer routePhaseMu.Unlock()
	routingSyncConfig(cfg)
}

func routingSyncConfig(cfg *config.Config) {
	if cfg == nil {
		return
	}

	routeMu.Lock()
	defer routeMu.Unlock()
	routingSyncConfigLocked(cfg)
}

func routingSyncConfigLocked(cfg *config.Config) {
	defer routePublishMarksLocked()
	routeAsyncForgetAll()
	IPTablesLockBudgetReset()
	routeLoadCTMarkVerdict(cfg)

	if len(routeRuleCache) == 0 && RoutingSetsWanted(cfg) == 0 {
		log.Tracef("Routing: no set has routing turned on, nothing to install")
		routeSyncedCfg = cfg
		routeClearSyncRetry()
		routeSyncOutcome = routeSyncReport{}
		routeIPSetBlocked.Store(false)
		return
	}
	attempt := time.Now()

	be := getRouteBackend(cfg)
	if be == nil {
		log.Warnf("Routing: no firewall tool can install the routing rules, which need nft, or iptables with ipset, so the sets with routing turned on route nothing")
		routeRuleCache = make(map[string]routeState)
		routeIfaceAuto = make(map[string]routeState)
		routeSyncedCfg = cfg
		routeClearSyncRetry()
		routeNoteSyncFailed(attempt, "no firewall tool for routing: it needs nft, or iptables with ipset", nil)
		return
	}

	if !hasBinary("ip") {
		log.Warnf("Routing: the ip command (iproute2) is missing, so the sets with routing turned on route nothing")
		routeRuleCache = make(map[string]routeState)
		routeIfaceAuto = make(map[string]routeState)
		routeSyncedCfg = cfg
		routeClearSyncRetry()
		routeNoteSyncFailed(attempt, "the ip command (iproute2) is missing", nil)
		return
	}

	if err := be.ensureBase(); err != nil {
		if routeSyncRetry == cfg {
			log.Tracef("Routing: base still cannot be ensured during the retried sync (%s): %v", be.name(), err)
		} else {
			log.Errorf("Routing: failed to ensure base during sync (%s): %v, it will be retried", be.name(), err)
		}
		routeNoteSyncFailed(attempt, err.Error(), nil)
		routeQueueSyncRetry(cfg)
		return
	}
	retrying := routeSyncRetry == cfg
	failed := false
	setErrs := make(map[string]RoutingSetError)

	if be.name() == backendNFTables {
		routeNftSweepBaseOutputBypasses()
	}

	routingSets := cfg.RoutingSets()
	desired := make(map[string]*config.SetConfig, len(routingSets))
	for _, set := range routingSets {
		if set == nil || !set.Enabled || !set.Routing.Enabled {
			continue
		}
		if config.IsTelegramBridgeSet(set) && (!telegramBridgeListenerUp() || !telegramBridgeTProxyUsable(be)) {
			continue
		}
		mode := set.Routing.Mode
		if mode == "" {
			mode = config.RoutingModeInterface
		}
		if mode == config.RoutingModeInterface && set.Routing.EgressInterface == "" {
			routeWarnIncomplete(set, "routing mode is 'interface' but no output interface is chosen")
			continue
		}
		if mode == config.RoutingModeProxy && set.Routing.Upstream.Port < 1 {
			routeWarnIncomplete(set, "routing mode is 'proxy' but the upstream port is not set")
			continue
		}
		if !routeSetHasDestination(cfg, set) {
			routeWarnNoDestination(cfg, set)
			continue
		}
		routeForgetNoDestinationWarning(set.Id)
		routeForgetIncompleteWarning(set.Id)
		desired[set.Id] = set
	}

	for setID, st := range routeRuleCache {
		if _, ok := desired[setID]; !ok {
			routeCleanupAny(be, st)
			delete(routeRuleCache, setID)
			routeNoteInstalled(setID)
			routeForgetSetLearnState(setID)
			routeForgetEgressLoopWarning(setID)
			routeForgetCollectedConnmarkWarning(setID)
			routeForgetGatewayWarning(setID)
			for host := range routeLearnedHosts[setID] {
				delete(routeHostResolvedAt, setID+"|"+host)
			}
			delete(routeLearnedHosts, setID)
		}
	}
	routeProbeCollectedConnmark(be, desired)
	reuseDiverts := routeProbeWSReuseDiversion(be, desired)
	ipsetGap := routeIPSetGapKnown(be, cfg)
	ipsetChecked := ipsetGap != ""

	var newRoutingSets []*config.SetConfig
	var retargetedSets []*config.SetConfig
	probe := newRouteGatewayProbe()
	for _, set := range routingSets {
		if set == nil {
			continue
		}
		if _, ok := desired[set.Id]; !ok {
			continue
		}

		cur := buildRouteState(cfg, set)
		cur.set = set
		cur.diverts = cur.mode == config.RoutingModeWSReuse && reuseDiverts
		if config.IsTelegramBridgeSet(set) {
			v4, v6 := telegramBridgeListenerFamilies()
			cur.ipv4 = cur.ipv4 && v4
			cur.ipv6 = cur.ipv6 && v6
		}
		routeResolveGateways(cfg, set, &cur, probe)
		routeResolveTunnelPort(&cur)
		if !config.RoutingIsBlock(cur.mode) && (cur.mark == 0 || cur.table <= 0) {
			routeNoteInstallFailed(set.Id)
			routeWarnIncomplete(set, "b4 could not take a routing table of its own for it")
			continue
		}
		sources := routeNormalizedSources(set.Routing.SourceInterfaces)

		retireOld := func() {}
		previous := routeState{}
		hadPrevious := false
		if old, ok := routeRuleCache[set.Id]; ok {
			if !routeStateEqual(old, cur) || old.diverts != cur.diverts {
				previous, hadPrevious = old, true
				if routeRebuildRemovesOldAtOnce(old, cur) {
					previous = previous.withoutReuseDiversion()
				}
				retireOld = routeCleanupForRebuild(be, old, cur)
				delete(routeRuleCache, set.Id)
				routeForgetSetLearnState(set.Id)
			} else {
				if old.set != set && !routeSameResolveTargets(old.set, set) {
					retargetedSets = append(retargetedSets, set)
				}
				old.set = set
				routeRuleCache[set.Id] = old
			}
		}

		if _, ok := routeRuleCache[set.Id]; !ok {
			if ipsetGap != "" {
				if hadPrevious {
					routeRuleCache[set.Id] = previous
				}
				routeNoteInstallFailed(set.Id)
				continue
			}
			sourcesBefore := routeSourceIPSnapshot(set.Id)
			err := routePrepareCollected(be, cfg, set, cur)
			if err == nil {
				if config.RoutingIsBlock(cur.mode) {
					err = routeEnsureBlockRule(be, cfg, set, cur, sources)
				} else if config.RoutingUsesTProxy(cur.mode) {
					err = routeInstallProxyRule(be, cfg, set, cur, sources, &cur.tproxied)
				} else {
					err = routeEnsureRule(be, cfg, set, cur, sources)
				}
			}
			if err != nil {
				restored := routeRestoreSourceIPs(be, set.Id, sourcesBefore)
				if hadPrevious {
					if !restored {
						previous.sourceIPKey += routeSourceIPUnrestored
					}
					routeRuleCache[set.Id] = previous
				}
				routeNoteInstallFailed(set.Id)
				if !ipsetChecked {
					ipsetChecked = true
					ipsetGap = routeIPSetGapAfterFailure(be, cfg)
				}
				if ipsetGap != "" {
					continue
				}
				failed = true
				setErrs[set.Id] = RoutingSetError{ID: set.Id, Set: set.Name, Error: err.Error()}
				if retrying {
					log.Tracef("Routing: set '%s' still cannot be installed during the retried sync: %v", set.Name, err)
				} else {
					log.Errorf("Routing: failed to ensure rule for set '%s' during sync: %v, it will be retried", set.Name, err)
				}
				continue
			}
			routeRuleCache[set.Id] = cur
			routeWarnRefusedWSReuseTProxy(set, cur)
			retireOld()
			routeRetireSourceIPSets(be, cfg, set)
			newRoutingSets = append(newRoutingSets, set)
		} else if err := routePrepareCollected(be, cfg, set, cur); err != nil {
			failed = true
			setErrs[set.Id] = RoutingSetError{ID: set.Id, Set: set.Name, Error: err.Error()}
			continue
		}
		routeNoteInstalled(set.Id)

		routeApplyStaticEntries(be, set, cur)
	}
	for id := range routeRouterRuleHeld {
		if _, cached := routeRuleCache[id]; cached || desired[id] == nil {
			delete(routeRouterRuleHeld, id)
		}
	}

	routeIfaceAuto = make(map[string]routeState)
	for _, st := range routeRuleCache {
		if config.RoutingUsesTProxy(st.mode) || st.iface == "" || routeMarkMatchesOwn(cfg, st.mark) {
			continue
		}
		key := routeIfaceAutoKey(st.iface, st.egressIP, st.egressGW, st.killSwitch)
		if _, ok := routeIfaceAuto[key]; !ok {
			routeIfaceAuto[key] = routeState{mark: st.mark, table: st.table}
		}
	}

	routeSyncedCfg = cfg
	switch {
	case ipsetGap != "":
		routeNoteIPSetGap(be, attempt, ipsetGap)
	case failed:
		routeForgetIPSetGap()
		routeNoteSyncFailed(attempt, "", setErrs)
		routeQueueSyncRetry(cfg)
	default:
		routeForgetIPSetGap()
		routeNoteSyncDone(attempt)
		routeClearSyncRetry()
	}

	routeReconcileKillSwitches(cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
	routeReconcilePolicyRules(cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
	routeReestablishJumpOrder(be, cfg, len(newRoutingSets) > 0)
	routeEnsurePreJumpPrecedence(be, cfg)
	routeNoteBridgeNetfilter(routeTProxyFamiliesLocked())

	toResolve := append(newRoutingSets, retargetedSets...)
	if len(toResolve) > 0 {
		cfgSnapshot := *cfg
		go routePreResolveDomains(&cfgSnapshot, toResolve)
	}
}

func RoutingEnsureJumpPrecedence(cfg *config.Config) {
	if cfg == nil {
		return
	}
	routeMu.Lock()
	defer routeMu.Unlock()
	if len(routeRuleCache) == 0 {
		return
	}
	be := getRouteBackend(cfg)
	if be == nil {
		return
	}
	routeEnsurePreJumpPrecedence(be, cfg)
	routeEnsureOutJumpPrecedence(be, cfg)
}

func RoutingPeriodicReResolve(cfg *config.Config) {
	if cfg == nil {
		return
	}

	routeMu.Lock()
	if len(routeRuleCache) == 0 {
		routeMu.Unlock()
		return
	}

	var setsToResolve []*config.SetConfig
	for _, set := range cfg.RoutingSets() {
		if set == nil || !set.Enabled || !set.Routing.Enabled {
			continue
		}
		mode := set.Routing.Mode
		if mode == "" {
			mode = config.RoutingModeInterface
		}
		if mode == config.RoutingModeInterface && set.Routing.EgressInterface == "" {
			continue
		}
		if _, ok := routeRuleCache[set.Id]; !ok {
			continue
		}
		if len(set.Targets.SNIDomains) == 0 {
			continue
		}
		ttl := set.Routing.IPTTLSeconds
		if ttl <= 0 {
			ttl = 3600
		}
		interval := time.Duration(ttl) * time.Second / 2
		if interval < 5*time.Minute {
			interval = 5 * time.Minute
		}
		last := routeLastReResolve[set.Id]
		if time.Since(last) < interval {
			continue
		}
		setsToResolve = append(setsToResolve, set)
	}
	if len(setsToResolve) == 0 {
		routeMu.Unlock()
		return
	}
	now := time.Now()
	for _, set := range setsToResolve {
		routeLastReResolve[set.Id] = now
	}
	routeMu.Unlock()

	cfgSnapshot := *cfg
	go routePreResolveDomains(&cfgSnapshot, setsToResolve)
}

func routePreResolveDomains(cfg *config.Config, sets []*config.SetConfig) {
	for _, set := range sets {
		if config.RoutingIsBlock(set.Routing.Mode) {
			continue
		}
		for _, domain := range routeResolveTargets(set) {
			resolved := routeResolveHost(cfg, set, domain)
			if len(resolved) == 0 {
				continue
			}
			if !routeAddResolvedIPs(cfg, set, resolved) {
				routeMu.Lock()
				delete(routeLastReResolve, set.Id)
				routeMu.Unlock()
				break
			}
			log.Tracef("Routing: pre-resolved %s -> %d IPs", domain, len(resolved))
		}
	}
}

func routeResolveTargets(set *config.SetConfig) []string {
	seen := make(map[string]struct{})
	targets := make([]string, 0, len(set.Targets.SNIDomains))

	for _, domain := range set.Targets.SNIDomains {
		domain = strings.ToLower(strings.TrimSpace(domain))
		if domain == "" {
			continue
		}
		if _, ok := seen[domain]; ok {
			continue
		}
		seen[domain] = struct{}{}
		targets = append(targets, domain)
	}

	routeMu.Lock()
	for host := range routeLearnedHosts[set.Id] {
		if _, ok := seen[host]; ok {
			continue
		}
		seen[host] = struct{}{}
		targets = append(targets, host)
	}
	routeMu.Unlock()

	return targets
}

func routeEnsureRule(be routeBackend, cfg *config.Config, set *config.SetConfig, st routeState, sources []string) error {
	if st.mark == 0 || st.table <= 0 {
		return fmt.Errorf("no routing mark and table of its own (mark 0x%x, table %d)", st.mark, st.table)
	}
	if err := be.ensureChain(st.chainPre, true); err != nil {
		return err
	}
	if err := be.ensureChain(st.chainOut, true); err != nil {
		return err
	}
	if err := be.ensureChain(st.chainSNAT, false); err != nil {
		return err
	}
	if _, known := routeMarkFallbackWanted(be); !known {
		return fmt.Errorf("the firewall did not answer whether it has the connmark match and the CONNMARK target, which decide whether every packet of a connection needs the set's mark")
	}

	superseded := []routeChainSnapshot{
		be.snapshotChainRules(st.chainPre, true),
		be.snapshotChainRules(st.chainOut, true),
		be.snapshotChainRules(st.chainSNAT, false),
	}
	listed := routeLocalGuardSwapLists(st.chainPre, nil)
	rebuilt := false
	appended := false
	defer func() {
		if !rebuilt {
			routeLocalGuardSwapLists(st.chainPre, listed)
		}
		for _, snap := range superseded {
			switch {
			case rebuilt:
				be.dropChainRules(snap)
			case appended:
				be.revertChainRules(snap)
			}
		}
	}()

	if cfg.Queue.IPv4Enabled {
		if err := be.ensureIPSet(st.setV4, false); err != nil {
			return err
		}
	}
	if cfg.Queue.IPv6Enabled {
		if err := be.ensureIPSet(st.setV6, true); err != nil {
			return err
		}
	}
	if err := routePrepareSourceIPs(be, cfg, set); err != nil {
		return err
	}

	appended = true
	gate := routeSetDeviceGate(cfg, set)
	routeWarnDeviceGate(set.Name, gate)
	routeSelfDialBypass(be, cfg, st.chainPre)
	be.addClaimedBypassRule(st.chainPre, 0)

	if err := routeSourceIPGuard(be, cfg, set, st.chainPre, "mangle"); err != nil {
		return err
	}
	routeAddBlacklistGate(be, "mangle", st.chainPre, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled, gate)
	if !routeAddEgressGuard(be, cfg, st) && len(sources) == 0 {
		return fmt.Errorf("the guard on traffic arriving from %s did not install, and without it every packet %s hands back for a destination in this set is marked again and sent straight back to it", st.iface, st.iface)
	}

	routeAddMarkRestoreRules(be, st.chainPre, sources, st.mark, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
	if err := routeCollectedGuard(be, cfg, set, st, st.chainPre); err != nil {
		return err
	}
	if cfg.Queue.IPv4Enabled {
		routeAddMarkRules(be, st.chainPre, false, st.setV4, st.mark, sources, true)
		routeAddMarkFallbackRules(be, st.chainPre, false, st.setV4, st.mark, sources)
	}
	if cfg.Queue.IPv6Enabled {
		routeAddMarkRules(be, st.chainPre, true, st.setV6, st.mark, sources, true)
		routeAddMarkFallbackRules(be, st.chainPre, true, st.setV6, st.mark, sources)
	}

	if err := routeCollectedGuard(be, cfg, set, st, st.chainOut); err != nil {
		return err
	}
	if err := routeAddOutChainRules(be, cfg, set, st, gate); err != nil {
		return err
	}
	routeEnsureChainJumps(be, st, gate)

	routeWarnEgressLoopRisk(set, st)
	routeEnsureEgressAddress(st.iface, st.egressIP)
	routeAddEgressRules(be, st, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
	routeEnsurePolicyRouting(st, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
	rebuilt = true
	return nil
}

func routeGuardNarrowed(st routeState) bool {
	return len(st.gwPeersV4) > 0
}

func routeAddEgressGuard(be routeBackend, cfg *config.Config, st routeState) bool {
	if !routeGuardNarrowed(st) {
		return be.addEgressLoopGuard(st.chainPre, st.iface, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
	}
	routeAddLocalDestinationGuard(be, st.chainPre, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
	return be.addGatewayEgressGuard(st.chainPre, st.iface, st.gwPeersV4, cfg.Queue.IPv6Enabled)
}

var routeEgressLoopWarned sync.Map

func routeWarnEgressLoopRisk(set *config.SetConfig, st routeState) {
	if st.iface == "" {
		return
	}

	state := "off"
	if st.routerOut {
		state = "on"
	}
	kind := netif.Of(st.iface)
	key := fmt.Sprintf("%s|%s|%d", st.iface, state, kind)
	if prev, ok := routeEgressLoopWarned.Load(set.Id); ok && prev == key {
		return
	}
	routeEgressLoopWarned.Store(set.Id, key)

	if kind != netif.KindUserspaceTunnel {
		return
	}

	if st.routerOut {
		log.Warnf("Routing: set '%s' sends the router's own traffic into %s, which is %s. If that program answers a connection by opening its own to the same address, b4 marks it and routes it straight back in, and the loop will exhaust the box's memory. Set routing.router_traffic to %q, or pick a source interface or source device for this set.",
			set.Name, st.iface, netif.Describe(st.iface), config.RouterTrafficExclude)
		return
	}
	if st.srcScoped {
		return
	}
	log.Infof("Routing: set '%s' leaves the router's own traffic on the normal route because %s is %s and routing it back in would loop; set routing.router_traffic to %q to override",
		set.Name, st.iface, netif.Describe(st.iface), config.RouterTrafficInclude)
}

func routeForgetEgressLoopWarning(setID string) {
	routeEgressLoopWarned.Delete(setID)
	routeTunnelPortWarned.Delete(setID)
}

func routeMarkFallbackWanted(be routeBackend) (want, known bool) {
	if !routeCTMarkIsHeld() {
		return true, true
	}
	ipt, ok := be.(*routeIptBackend)
	if !ok {
		return false, true
	}
	missing, probed := routeCollectedConnmarkMissing(ipt.legacy)
	return len(missing) > 0, probed
}

func routeAddMarkFallbackRules(be routeBackend, chain string, v6 bool, setName string, mark uint32, sources []string) {
	if want, _ := routeMarkFallbackWanted(be); !want {
		return
	}
	if len(sources) == 0 {
		be.addMarkFallbackRule(chain, v6, setName, mark, "")
		return
	}
	for _, src := range sources {
		be.addMarkFallbackRule(chain, v6, setName, mark, src)
	}
}

// routeAddMarkRestoreRules emits the restore once per family the backend needs it
// for. The rule carries no address match, so a backend with one table for both
// families needs a single copy; asking for it per family would duplicate it, and
// asking for it only on IPv4 would leave an IPv6-only router without one at all.
func routeAddMarkRestoreRules(be routeBackend, chain string, sources []string, mark uint32, ipv4, ipv6 bool) {
	var families []bool
	if be.sharesFamilies() {
		families = []bool{false}
	} else {
		if ipv4 {
			families = append(families, false)
		}
		if ipv6 {
			families = append(families, true)
		}
	}
	for _, v6 := range families {
		if len(sources) == 0 {
			be.addMarkRestoreRule(chain, v6, "", mark)
			continue
		}
		for _, src := range sources {
			be.addMarkRestoreRule(chain, v6, src, mark)
		}
	}
}

func routeAddMarkRules(be routeBackend, chain string, v6 bool, setName string, mark uint32, sources []string, tagHostCT bool) {
	if len(sources) == 0 {
		be.addMarkRule(chain, v6, setName, mark, "", tagHostCT)
		return
	}
	for _, src := range sources {
		be.addMarkRule(chain, v6, setName, mark, src, tagHostCT)
	}
}

func routeAddOutChainRules(be routeBackend, cfg *config.Config, set *config.SetConfig, st routeState, gate routeDeviceGate) error {
	queueMark := routeQueueBypassMark(cfg)
	var injectSources []config.DeviceMatch
	if !st.routerOut {
		injectSources = routeInjectedSourceMatches(gate)
	}
	if routeGuardNarrowed(st) {
		be.addRedirectDrop(st.chainOut, st.iface)
	}
	if err := routeSourceIPGuard(be, cfg, set, st.chainOut, "mangle"); err != nil {
		return err
	}
	be.addBypassRule(st.chainOut, SelfDialMark)
	be.addClaimedBypassRule(st.chainOut, 0)
	if st.tunnelPort != 0 && !be.addTunnelPortGuard(st.chainOut, st.tunnelPort, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled) {
		return fmt.Errorf("the guard that keeps %s's own packets on UDP port %d out of this set did not install, and without it they can be marked and routed back into %s", st.iface, st.tunnelPort, st.iface)
	}
	if cfg.Queue.IPv4Enabled {
		be.addInjectedMarkRule(st.chainOut, false, st.setV4, st.mark, queueMark, injectSources)
	}
	if cfg.Queue.IPv6Enabled {
		be.addInjectedMarkRule(st.chainOut, true, st.setV6, st.mark, queueMark, injectSources)
	}

	routeSelfDialBypass(be, cfg, st.chainOut)

	if st.srcScoped || !st.routerOut {
		return nil
	}

	if routeEgressCanRedial(st.iface) {
		guarded := true
		if cfg.Queue.IPv4Enabled && !be.addRouterTrafficGuard(st.chainOut, false, st.setV4, st.mark) {
			guarded = false
		}
		if cfg.Queue.IPv6Enabled && !be.addRouterTrafficGuard(st.chainOut, true, st.setV6, st.mark) {
			guarded = false
		}
		if !guarded {
			log.Warnf("Routing: %s took no rate guard on the router's own traffic, so a routing loop through %s would grow unchecked; on nftables this needs a kernel with rule limits, on iptables the xt_hashlimit module", st.chainOut, st.iface)
		}
	}

	routeAddMarkRestoreRules(be, st.chainOut, nil, st.mark, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
	if cfg.Queue.IPv4Enabled {
		routeAddMarkRules(be, st.chainOut, false, st.setV4, st.mark, nil, true)
		routeAddMarkFallbackRules(be, st.chainOut, false, st.setV4, st.mark, nil)
	}
	if cfg.Queue.IPv6Enabled {
		routeAddMarkRules(be, st.chainOut, true, st.setV6, st.mark, nil, true)
		routeAddMarkFallbackRules(be, st.chainOut, true, st.setV6, st.mark, nil)
	}
	return nil
}

func routeEgressCanRedial(iface string) bool {
	switch netif.Of(iface) {
	case netif.KindOther, netif.KindWireGuard, netif.KindAmneziaWG:
		return false
	}
	return true
}

func routeSetScopeRank(cfg *config.Config, set *config.SetConfig) int {
	gate := routeSetDeviceGate(cfg, set)
	switch {
	case gate.isWhitelist(), set.HasSourceIPs():
		return 0
	case len(routeNormalizedSources(set.Routing.SourceInterfaces)) > 0:
		return 1
	case gate.isBlacklist():
		return 2
	default:
		return 3
	}
}

func routeOrderedRoutingSets(cfg *config.Config) []*config.SetConfig {
	var ordered []*config.SetConfig
	for _, set := range cfg.RoutingSets() {
		if set == nil {
			continue
		}
		st, ok := routeRuleCache[set.Id]
		if !ok || config.RoutingIsBlock(st.mode) {
			continue
		}
		ordered = append(ordered, set)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		return routeSetScopeRank(cfg, ordered[i]) < routeSetScopeRank(cfg, ordered[j])
	})
	return ordered
}

func routeReestablishJumpOrder(be routeBackend, cfg *config.Config, rebuilt bool) {
	ordered := routeOrderedRoutingSets(cfg)
	if len(ordered) < 2 {
		routeJumpOrderKey = ""
		return
	}

	key := make([]string, 0, len(ordered))
	for _, set := range ordered {
		key = append(key, set.Id)
	}
	orderKey := strings.Join(key, "|")
	if !rebuilt && orderKey == routeJumpOrderKey {
		return
	}
	routeJumpOrderKey = orderKey

	if !routePreJumpsAlreadyOrdered(be, ordered) {
		for _, set := range ordered {
			st := routeRuleCache[set.Id]
			gate := routeSetDeviceGate(cfg, set)
			routeEnsureGatedPreJump(be, st.chainPre, gate, routePreLoopMark(st, gate))
		}
	}

	out := ordered
	if be.jumpPrepends(true) {
		out = make([]*config.SetConfig, len(ordered))
		for i, set := range ordered {
			out[len(ordered)-1-i] = set
		}
	}
	for _, set := range out {
		st := routeRuleCache[set.Id]
		if !routeWantsOutputJump(st) {
			continue
		}
		be.ensureJumpRule("OUTPUT", st.chainOut, true, true)
	}
}

func routeEnsureChainJumps(be routeBackend, st routeState, gate routeDeviceGate) {
	routeEnsureGatedPreJump(be, st.chainPre, gate, routePreLoopMark(st, gate))
	be.ensureJumpRule("OUTPUT", st.chainOut, true, true)
	be.ensureJumpRule("POSTROUTING", st.chainSNAT, false, st.egressIP != "")
}

func routeAddrForFamily(egress string, v6 bool) string {
	if egress == "" {
		return ""
	}
	parsed := net.ParseIP(egress)
	if parsed == nil {
		return ""
	}
	if (parsed.To4() != nil) == v6 {
		return ""
	}
	return parsed.String()
}

var routeEgressIPOnIface = routeEgressIPOnIfaceReal

func routeEgressIPOnIfaceReal(iface, egressIP string) bool {
	want := net.ParseIP(egressIP)
	if iface == "" || want == nil {
		return false
	}
	ifaceObj, err := net.InterfaceByName(iface)
	if err != nil {
		return false
	}
	addrs, err := ifaceObj.Addrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if ok && ipNet.IP != nil && ipNet.IP.Equal(want) {
			return true
		}
	}
	return false
}

func routeSetMarkRule(mark uint32) string {
	return fmt.Sprintf("0x%x/0x%x", mark, routeSetMarkMask)
}

func routeStaleMarkRules(mark uint32) []string {
	return []string{
		fmt.Sprintf("0x%x/0x%x", mark, routeLegacyMarkMask),
		fmt.Sprintf("0x%x/0x%x", mark, mark),
		routeSetMarkRule(mark),
	}
}

// routeDelStaleRuleForms removes the rule shapes older versions of b4 used for
// this mark and leaves the one in use alone. Deleting that one first and adding it
// back, which is what a rebuild used to do, leaves a window with the packet marked
// and nothing pointing it at the set's table, so it takes the main table and leaves
// by the ordinary uplink.
func routeDelStaleRuleForms(mark uint32, table string) {
	for _, m := range routeStaleMarkRules(mark) {
		if m == routeSetMarkRule(mark) {
			continue
		}
		routeDelRuleLoop(false, m, table)
		routeDelRuleLoop(true, m, table)
	}
}

func routeDelRuleAllForms(mark uint32, table string) {
	for _, m := range routeStaleMarkRules(mark) {
		routeDelRuleLoop(false, m, table)
		routeDelRuleLoop(true, m, table)
	}
}

func routeEgressAddrKey(iface, ip string) string { return iface + "|" + ip }

func routeIfaceAutoKey(iface, egressIP, egressGW string, killSwitch bool) string {
	key := iface + "|" + egressIP
	if egressGW != "" {
		key += "|gw=" + egressGW
	}
	if killSwitch {
		return key + "|ks"
	}
	return key
}

func routeEgressAddrPrefix(ip net.IP) string {
	if ip.To4() != nil {
		return "/32"
	}
	return "/128"
}

func routeAddressAnsweredElsewhere(iface, ip string) bool {
	if !hasBinary("arping") {
		log.Warnf("Routing: arping is missing, so b4 cannot tell whether %s already belongs to another host before claiming it on %s", ip, iface)
		return false
	}
	_, err := run("arping", "-D", "-c", "2", "-w", "2", "-I", iface, ip)
	return err != nil
}

func routeEnsureEgressAddress(iface, egressIP string) bool {
	if iface == "" || egressIP == "" {
		return false
	}
	if routeEgressIPOnIface(iface, egressIP) {
		return true
	}
	parsed := net.ParseIP(egressIP)
	if parsed == nil || !hasBinary("ip") {
		return false
	}
	if parsed.To4() != nil && routeAddressAnsweredElsewhere(iface, egressIP) {
		log.Warnf("Routing: another host on %s already answers for %s, so claiming it would break that host; masquerading this set instead", iface, egressIP)
		return false
	}
	if _, err := run("ip", "addr", "add", egressIP+routeEgressAddrPrefix(parsed), "dev", iface); err != nil {
		log.Warnf("Routing: could not put egress IP %s on %s (%v); masquerading this set instead", egressIP, iface, err)
		return false
	}
	routeOwnedAddrs[routeEgressAddrKey(iface, egressIP)] = true
	log.Infof("Routing: egress IP %s added to %s; b4 keeps it there while a set uses it and removes it afterwards", egressIP, iface)
	return true
}

func egressAddrShareCount(iface, egressIP string) int {
	n := 0
	for _, st := range routeRuleCache {
		if st.iface == iface && st.egressIP == egressIP {
			n++
		}
	}
	return n
}

func routeReleaseEgressAddress(iface, egressIP string) {
	key := routeEgressAddrKey(iface, egressIP)
	if !routeOwnedAddrs[key] {
		return
	}
	if egressAddrShareCount(iface, egressIP) > 1 {
		return
	}
	delete(routeOwnedAddrs, key)
	parsed := net.ParseIP(egressIP)
	if parsed == nil || !hasBinary("ip") {
		return
	}
	runLogged("routing: remove egress IP "+egressIP, "ip", "addr", "del", egressIP+routeEgressAddrPrefix(parsed), "dev", iface)
}

func routeUsableEgressIP(st routeState, iface string, v6 bool) string {
	src := routeAddrForFamily(st.egressIP, v6)
	if src == "" || !routeEgressIPOnIface(iface, src) {
		return ""
	}
	return src
}

func routeAddEgressRules(be routeBackend, st routeState, ipv4, ipv6 bool) {
	emit := func(v6 bool, setName string) {
		src := routeAddrForFamily(st.egressIP, v6)
		if src == "" {
			be.addMasqueradeRule(st.chainSNAT, st.mark, st.iface, v6)
			return
		}
		if !routeEgressIPOnIface(st.iface, src) {
			log.Warnf("Routing: egress IP %s is not on %s, so nothing would answer for the rewritten source and every reply would be lost; masquerading this set instead", src, st.iface)
			be.addMasqueradeRule(st.chainSNAT, st.mark, st.iface, v6)
			return
		}
		be.addSNATRule(st.chainSNAT, setName, st.iface, src, st.mark, v6)
	}
	if ipv4 {
		emit(false, st.setV4)
	}
	if ipv6 {
		emit(true, st.setV6)
	}
}

func routeHashlimitName(chain string, v6 bool) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(chain))
	if v6 {
		return fmt.Sprintf("b4rl6%08x", h.Sum32())
	}
	return fmt.Sprintf("b4rl%08x", h.Sum32())
}

func routeDeleteOwnRoutes(iface, table string, ipv4, ipv6 bool) {
	if routeTableArgUnset(table) {
		return
	}
	for _, fam := range routeFamilyArgs(ipv4, ipv6) {
		base := append([]string{"ip"}, fam.flag...)
		for _, dev := range routeOwnDefaultDevs(fam, iface, table) {
			args := append(append([]string{}, base...), "route", "del", "default", "dev", dev)
			if len(fam.flag) > 0 {
				args = append(args, "metric", routeIPv6DefaultMetric)
			}
			args = append(args, routeProtoArgs()...)
			args = append(args, "table", table)
			runLogged("routing: remove route "+fam.name, args...)
		}
		args := append(append([]string{}, base...), "route", "del", "blackhole", "default", "metric", routeKillSwitchMetric, "table", table)
		runLogged("routing: remove kill switch "+fam.name, args...)
	}
}

func routeOwnDefaultDevs(fam routeFamily, iface, table string) []string {
	if routeIPSupportsProto() {
		show := append(append([]string{"ip"}, fam.flag...), "route", "show", "table", table, "proto", routeProtoID)
		if out, err := run(show...); err == nil {
			var devs []string
			for _, line := range strings.Split(out, "\n") {
				dev := routeRuleField(line, "dev")
				if strings.HasPrefix(line, "default ") && dev != "" {
					devs = append(devs, dev)
				}
			}
			return devs
		}
	}
	if iface == "" {
		return nil
	}
	return []string{iface}
}

func routeMarkTableUsers(mark uint32, table int) int {
	n := 0
	for _, st := range routeRuleCache {
		if !config.RoutingUsesTProxy(st.mode) && st.mark == mark && st.table == table {
			n++
		}
	}
	return n
}

func routeTableFamilyUsers(table int) (v4, v6 int) {
	for _, st := range routeRuleCache {
		if config.RoutingUsesTProxy(st.mode) || st.table != table {
			continue
		}
		if st.ipv4 {
			v4++
		}
		if st.ipv6 {
			v6++
		}
	}
	return v4, v6
}

func routeCleanupRule(be routeBackend, st routeState, keepSets bool) {
	routeReleaseEgressAddress(st.iface, st.egressIP)
	routeReleaseRPFilter(st.iface, st.setID)
	tableStr := fmt.Sprintf("%d", st.table)
	if hasBinary("ip") {
		if routeMarkTableUsers(st.mark, st.table) <= 1 {
			routeDelRuleAllForms(st.mark, tableStr)
		}
		v4, v6 := routeTableFamilyUsers(st.table)
		routeDeleteOwnRoutes(st.iface, tableStr, st.ipv4 && v4 <= 1, st.ipv6 && v6 <= 1)
	}

	be.deleteJumpRules("PREROUTING", st.chainPre, true)
	be.deleteJumpRules("OUTPUT", st.chainOut, true)
	be.deleteJumpRules("POSTROUTING", st.chainSNAT, false)

	be.flushChain(st.chainPre, true)
	be.deleteChain(st.chainPre, true)
	routeLocalGuardSwapLists(st.chainPre, nil)
	be.flushChain(st.chainOut, true)
	be.deleteChain(st.chainOut, true)
	be.flushChain(st.chainSNAT, false)
	be.deleteChain(st.chainSNAT, false)

	routeDropSets(be, st, keepSets)
}

func routeEnsurePolicyRouting(st routeState, ipv4, ipv6 bool) {
	iface, mark, table := st.iface, st.mark, st.table
	prio := routePolicyRuleBase + table
	markStrMask := routeSetMarkRule(mark)
	tableStr := fmt.Sprintf("%d", table)
	prioStr := fmt.Sprintf("%d", prio)

	addRules := func() {
		router := routeRouterRuleWanted(st)
		for _, fam := range routeFamilyArgs(ipv4, ipv6) {
			lines, read := routeRuleLines(fam)
			if !read || !routeRuleInstalledAt(lines, mark, table, prio) {
				args := append([]string{"ip"}, fam.flag...)
				args = append(args, "rule", "add", "fwmark", markStrMask, "lookup", tableStr, "priority", prioStr)
				runLogged("routing: add ip rule "+fam.name, args...)
			}
			if router && !(read && routeRouterRuleInstalled(lines, mark, table)) {
				runLogged("routing: add router-traffic ip rule "+fam.name, routeRouterRuleArgs(fam, "add", mark, table)...)
			}
		}
		routeDelStaleRuleForms(mark, tableStr)
	}

	if _, err := net.InterfaceByName(iface); err != nil {
		killSwitch := routeTableWantsKillSwitch(st)
		if !routeIfaceWasSeen(iface) {
			if killSwitch {
				routeApplyKillSwitch(st, true, ipv4, ipv6)
				addRules()
				dropped := "the set's traffic"
				if !st.routerOut {
					dropped = "the set's traffic from other devices"
				}
				log.Warnf("Routing: set '%s' routes to %s, which has not appeared on this router yet (%v); the kill switch drops %s until it appears", routeStateSetName(st), iface, err, dropped)
				return
			}
			routeDelRuleAllForms(mark, tableStr)
			routeApplyKillSwitch(st, false, ipv4, ipv6)
			log.Warnf("Routing: set '%s' routes to %s, which has never appeared on this router (%v), so b4 installs no rule for it and the set's traffic leaves by the ordinary uplink until it appears. A blackhole ends a route lookup instead of falling through, so without the kill switch b4 arms none for an interface that was never there", routeStateSetName(st), iface, err)
			return
		}
		addRules()
		routeApplyKillSwitch(st, killSwitch, ipv4, ipv6)
		if killSwitch {
			log.Warnf("Routing: set '%s' routes to %s, which has gone away (%v); the kill switch drops the set's traffic until the interface returns", routeStateSetName(st), iface, err)
		} else {
			log.Warnf("Routing: set '%s' routes to %s, which has gone away (%v); without a kill switch the set's traffic leaves by the ordinary uplink until the interface returns, and goes through %s again once b4 sees it come back", routeStateSetName(st), iface, err, iface)
		}
		return
	}

	routeIfaceMarkSeen(iface)
	routeLoosenRPFilter(iface, st.setID)

	ifaceV4 := routeGetIfaceAddr(iface, false)
	ifaceV6 := routeGetIfaceAddr(iface, true)
	if src := routeUsableEgressIP(st, iface, false); src != "" {
		ifaceV4 = src
	}
	if src := routeUsableEgressIP(st, iface, true); src != "" {
		ifaceV6 = src
	}
	if ipv4 {
		routeNoteNextHop(st, iface, ifaceV4, routeReplaceDefaultRoute(iface, ifaceV4, st.gwV4, tableStr, false), false, true)
	}
	if ipv6 {
		routeNoteNextHop(st, iface, ifaceV6, routeReplaceDefaultRoute(iface, ifaceV6, st.gwV6, tableStr, true), true, true)
	}

	addRules()
	routeApplyKillSwitch(st, routeTableWantsKillSwitch(st), ipv4, ipv6)
}

func routeStateSetName(st routeState) string {
	if st.set != nil && st.set.Name != "" {
		return st.set.Name
	}
	return st.setID
}

var routeIfaceSeen = make(map[string]bool)

func routeIfaceMarkSeen(iface string) {
	if iface != "" {
		routeIfaceSeen[iface] = true
	}
}

func routeIfaceHasRule(st routeState) bool {
	return st.iface != "" && (routeIfaceSeen[st.iface] || routeTableWantsKillSwitch(st))
}

func routeIfaceWasSeen(iface string) bool {
	if routeIfaceSeen[iface] {
		return true
	}
	switch netif.Of(iface) {
	case netif.KindMissing, netif.KindUnknown:
		return false
	}
	routeIfaceSeen[iface] = true
	return true
}

const routeKillSwitchMetric = "4096"

const routeProtoID = "155"

const routeLegacyMarkMask = uint32(0xffffffff)

var (
	routeProtoOnce sync.Once
	routeProtoOK   bool
)

var routeIPSupportsProto = routeIPSupportsProtoExec

func routeIPSupportsProtoExec() bool {
	routeProtoOnce.Do(func() {
		if !hasBinary("ip") {
			return
		}
		if version, err := run("ip", "-V"); err != nil || !strings.Contains(version, "iproute2") {
			log.Infof("Routing: the ip command here is not iproute2 and cannot list a route's protocol, so b4 does not mark the routes it owns; a routing table another service already uses is recognised by its interface alone")
			return
		}
		if _, err := run("ip", "route", "show", "table", "main", "proto", routeProtoID); err != nil {
			log.Infof("Routing: this iproute2 does not understand route protocols, so b4 cannot mark the routes it owns; a routing table another service already uses is recognised by its interface alone")
			return
		}
		routeProtoOK = true
	})
	return routeProtoOK
}

func routeProtoArgs() []string {
	if !routeIPSupportsProto() {
		return nil
	}
	return []string{"proto", routeProtoID}
}

func routeTableWantsKillSwitch(st routeState) bool {
	if st.killSwitch {
		return true
	}
	for _, other := range routeRuleCache {
		if config.RoutingUsesTProxy(other.mode) || other.iface == "" {
			continue
		}
		if other.table == st.table && other.killSwitch {
			return true
		}
	}
	return false
}

func routeReconcileKillSwitches(ipv4, ipv6 bool) {
	if !hasBinary("ip") {
		return
	}
	seen := make(map[string]struct{}, len(routeRuleCache))
	for _, st := range routeRuleCache {
		if config.RoutingUsesTProxy(st.mode) || st.iface == "" || st.table <= 0 {
			continue
		}
		key := fmt.Sprintf("%d", st.table)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		v4, v6 := routeTableFamilyUsers(st.table)
		routeApplyKillSwitch(st, routeTableWantsKillSwitch(st), ipv4 && v4 > 0, ipv6 && v6 > 0)
	}
}

func routeApplyKillSwitch(st routeState, want bool, ipv4, ipv6 bool) {
	tableStr := fmt.Sprintf("%d", st.table)
	for _, fam := range routeFamilyArgs(ipv4, ipv6) {
		args := append([]string{"ip"}, fam.flag...)
		if want {
			args = append(args, "route", "replace", "blackhole", "default", "metric", routeKillSwitchMetric)
			args = append(args, routeProtoArgs()...)
			args = append(args, "table", tableStr)
			runLogged("routing: add kill switch "+fam.name, args...)
			continue
		}
		args = append(args, "route", "del", "blackhole", "default", "metric", routeKillSwitchMetric, "table", tableStr)
		runLogged("routing: remove kill switch "+fam.name, args...)
	}
}

type routeFamily struct {
	name string
	flag []string
}

func routeFamilyArgs(ipv4, ipv6 bool) []routeFamily {
	var out []routeFamily
	if ipv4 {
		out = append(out, routeFamily{name: "v4"})
	}
	if ipv6 {
		out = append(out, routeFamily{name: "v6", flag: []string{"-6"}})
	}
	return out
}

var routeRuleLines = routeRuleLinesExec

func routeRuleLinesExec(fam routeFamily) ([]string, bool) {
	args := append([]string{"ip"}, fam.flag...)
	args = append(args, "rule", "show")
	out, err := run(args...)
	if err != nil {
		return nil, false
	}
	return strings.Split(out, "\n"), true
}

func routePolicyRuleInstalled(lines []string, mark uint32, table int) bool {
	return routeRuleInstalledAt(lines, mark, table, routePolicyRuleBase+table)
}

func routeRuleInstalledAt(lines []string, mark uint32, table, prio int) bool {
	want := routeSetMarkRule(mark)
	tableStr := fmt.Sprintf("%d", table)
	for _, line := range lines {
		if routeRuleField(line, "fwmark") != want {
			continue
		}
		if !RouteLookupMatchesTable(routeRuleField(line, "lookup"), tableStr) {
			continue
		}
		if got, ok := routeRulePriority(line); ok && got == prio {
			return true
		}
	}
	return false
}

type routePolicyRuleKey struct {
	mark  uint32
	table int
	prio  int
}

func (k routePolicyRuleKey) proxy() bool { return k.prio == proxyRulePriority }

func (k routePolicyRuleKey) router() bool { return k.prio == routeRouterRulePriority }

var routePolicyRuleGone = make(map[string]bool)

func routePolicyRulesWanted() map[routePolicyRuleKey]struct{} {
	wanted := make(map[routePolicyRuleKey]struct{})
	for _, st := range routeRuleCache {
		if st.mark == 0 || st.table <= 0 {
			continue
		}
		if config.RoutingUsesTProxy(st.mode) {
			wanted[routePolicyRuleKey{mark: st.mark, table: st.table, prio: proxyRulePriority}] = struct{}{}
			continue
		}
		if st.iface == "" || !routeTableWantsKillSwitch(st) && !routeIfaceWasSeen(st.iface) {
			continue
		}
		wanted[routePolicyRuleKey{mark: st.mark, table: st.table, prio: routePolicyRuleBase + st.table}] = struct{}{}
		if routeRouterRuleWanted(st) {
			wanted[routePolicyRuleKey{mark: st.mark, table: st.table, prio: routeRouterRulePriority}] = struct{}{}
		}
	}
	return wanted
}

func routeReconcilePolicyRules(ipv4, ipv6 bool) {
	if !hasBinary("ip") {
		return
	}
	wanted := routePolicyRulesWanted()
	if len(wanted) == 0 {
		routePolicyRuleGone = make(map[string]bool)
		return
	}
	live := make(map[string]bool, len(wanted))
	for _, fam := range routeFamilyArgs(ipv4, ipv6) {
		lines, ok := routeRuleLines(fam)
		if ok {
			routeDropUnwantedRouterRules(fam, lines, wanted)
		}
		for key := range wanted {
			tableStr := fmt.Sprintf("%d", key.table)
			markStrMask := routeSetMarkRule(key.mark)
			seen := fam.name + "|" + markStrMask + "|" + tableStr
			if key.router() {
				seen += "|router"
			}
			live[seen] = true
			if !ok {
				continue
			}
			if key.proxy() && len(fam.flag) == 0 {
				check := fam.name + "|" + routeSourceCheckMarkRule(key.mark) + "|main"
				live[check] = true
				if routeSourceCheckInstalled(lines, key.mark) {
					delete(routePolicyRuleGone, check)
				} else {
					if !routePolicyRuleGone[check] {
						routePolicyRuleGone[check] = true
						log.Infof("Routing: the rule that sends the source check for mark %s to the main table is not there, putting it back", routeSourceCheckMarkRule(key.mark))
					}
					routeAddSourceCheckRule(key.mark)
				}
			}
			installed := routeRuleInstalledAt(lines, key.mark, key.table, key.prio)
			if key.router() {
				installed = routeRouterRuleInstalled(lines, key.mark, key.table)
			}
			if installed {
				if routePolicyRuleGone[seen] {
					delete(routePolicyRuleGone, seen)
					log.Infof("Routing: the %s rule sending mark %s to table %s is back", fam.name, markStrMask, tableStr)
				}
				continue
			}
			first := !routePolicyRuleGone[seen]
			if first {
				routePolicyRuleGone[seen] = true
				switch {
				case key.router():
					log.Warnf("Routing: no %s rule sends the router's own connections with mark %s to table %s ahead of KeeneticOS's rules for its WAN addresses, so they leave by the WAN whose address they took; putting the rule back", fam.name, markStrMask, tableStr)
				case key.proxy():
					log.Warnf("Routing: no %s rule sends mark %s to table %s, so nothing the transparent-proxy set on that mark diverts reaches b4: a device's connection is dropped and the router's own leaves by the ordinary uplink; putting the rule back", fam.name, markStrMask, tableStr)
				default:
					log.Warnf("Routing: no %s rule sends mark %s to table %s, so every address the sets on that table match is marked, finds nothing pointing at their table and leaves by the ordinary uplink; putting the rule back", fam.name, markStrMask, tableStr)
				}
			}
			args := append([]string{"ip"}, fam.flag...)
			args = append(args, "rule", "add", "fwmark", markStrMask, "lookup", tableStr,
				"priority", fmt.Sprintf("%d", key.prio))
			if key.router() {
				args = routeRouterRuleArgs(fam, "add", key.mark, key.table)
			}
			if first {
				runLogged("routing: restore ip rule "+fam.name, args...)
				continue
			}
			_, _ = run(args...)
		}
	}
	for seen := range routePolicyRuleGone {
		if !live[seen] {
			delete(routePolicyRuleGone, seen)
		}
	}
}

func RoutingReconcilePolicyRules(cfg *config.Config) {
	if cfg == nil {
		return
	}
	routeMu.Lock()
	defer routeMu.Unlock()
	if len(routeRuleCache) == 0 {
		return
	}
	defer routePublishMarksLocked()
	routeReconcilePolicyRules(cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
	routeRetryNextHops(cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
}

func RoutingPolicyRuleLines() []string {
	if !hasBinary("ip") {
		return nil
	}
	var out []string
	for _, fam := range routeFamilyArgs(true, true) {
		lines, ok := routeRuleLines(fam)
		if !ok {
			continue
		}
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			out = append(out, fam.name+" "+line)
		}
	}
	return out
}

func RoutingProxyTableLines() (int, []string) {
	table := proxyTableIfChosen()
	if table <= 0 || !hasBinary("ip") {
		return 0, nil
	}
	var out []string
	for _, fam := range routeFamilyArgs(true, true) {
		args := append([]string{"ip"}, fam.flag...)
		args = append(args, "route", "show", "table", strconv.Itoa(table))
		res, err := run(args...)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(res, "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				out = append(out, fam.name+" "+line)
			}
		}
	}
	return table, out
}

func RoutingReinstallForInterface(cfg *config.Config, iface string) {
	routeReinstallForInterface(cfg, iface, func() bool { return false })
}

func routeReinstallForInterface(cfg *config.Config, iface string, stopped func() bool) {
	if cfg == nil || iface == "" || !hasBinary("ip") {
		return
	}
	if _, err := net.InterfaceByName(iface); err != nil {
		log.Tracef("Routing: interface %s no longer present; skipping reinstall", iface)
		return
	}
	netif.ForgetIface(iface)

	routeMu.Lock()
	ipv4 := cfg.Queue.IPv4Enabled
	ipv6 := cfg.Queue.IPv6Enabled
	count := 0
	kindChanged := false
	gatewayChanged := false
	portChanged := false
	probe := newRouteGatewayProbe()
	for _, set := range cfg.Sets {
		if set == nil {
			continue
		}
		st, ok := routeRuleCache[set.Id]
		if !ok || config.RoutingUsesTProxy(st.mode) || st.iface != iface {
			continue
		}
		if st.routerOut != set.RoutingIncludesRouterTraffic() {
			kindChanged = true
			continue
		}
		if routeGatewaysMoved(cfg, set, st, probe) {
			gatewayChanged = true
			continue
		}
		if routeTunnelPortMoved(st) {
			portChanged = true
			continue
		}
		routeEnsurePolicyRouting(st, ipv4 && st.ipv4, ipv6 && st.ipv6)
		routeWarnEgressLoopRisk(set, st)
		count++
	}
	routePublishMarksLocked()
	routeMu.Unlock()

	if count > 0 {
		log.Infof("Routing: reinstalled policy routes for interface %s (%d set(s))", iface, count)
	}
	if !kindChanged && !gatewayChanged && !portChanged {
		return
	}
	if stopped() {
		log.Tracef("Routing: the link watcher stopped, so the sets on %s are not rebuilt", iface)
		return
	}
	if kindChanged {
		log.Infof("Routing: %s came back as %s, which changes whether the router's own traffic follows the sets on it; rebuilding their rules", iface, netif.Describe(iface))
	}
	if gatewayChanged {
		log.Infof("Routing: %s came back with a change in which of its sets' gateways b4 can use or in its link type; rebuilding their rules", iface)
	}
	if portChanged {
		log.Infof("Routing: %s came back as a WireGuard or AmneziaWG link, or with another listen port, and its sets' rules were not built for that; rebuilding them", iface)
	}
	RoutingSyncConfig(cfg)
}

func routeReplaceDefaultRoute(iface, src, gw, table string, ipv6 bool) routeNextHop {
	family := "v4"
	ipCmd := []string{"ip"}
	tail := routeProtoArgs()
	if ipv6 {
		family = "v6"
		ipCmd = append(ipCmd, "-6")
		tail = append([]string{"metric", routeIPv6DefaultMetric}, tail...)
	}
	tail = append(tail, "table", table)

	viaArgs := func(gw string) []string {
		args := append([]string{}, ipCmd...)
		args = append(args, "route", "replace", "default", "via", gw, "dev", iface)
		if src != "" {
			args = append(args, "src", src)
		}
		return append(args, tail...)
	}

	if gw != "" && runLogged("routing: add ip route "+family+" (via set gateway)", viaArgs(gw)...) {
		return routeNextHopVia
	}

	found, nextHop := routeDefaultGatewayForIface(iface, table, ipv6)
	if found != "" && runLogged("routing: add ip route "+family+" (via gw)", viaArgs(found)...) {
		return routeNextHopVia
	}

	args := append([]string{}, ipCmd...)
	args = append(args, "route", "replace", "default", "dev", iface)
	if src != "" {
		args = append(args, "src", src)
	}
	args = append(args, tail...)
	if !runLogged("routing: add ip route "+family+" (direct)", args...) {
		return routeNextHopFailed
	}
	if nextHop {
		return routeNextHopMissing
	}
	return routeNextHopNone
}

func routeDefaultGatewayForIface(iface, table string, ipv6 bool) (string, bool) {
	args := []string{"ip"}
	if ipv6 {
		args = append(args, "-6")
	} else {
		args = append(args, "-4")
	}
	args = append(args, "route", "show", "default", "dev", iface)
	out, err := run(args...)
	if err != nil {
		log.Tracef("Routing: gateway lookup failed for %s: %v", iface, err)
	} else {
		for _, line := range strings.Split(out, "\n") {
			fields := strings.Fields(line)
			for i := 0; i+1 < len(fields); i++ {
				if fields[i] == "via" {
					return fields[i+1], true
				}
			}
		}
	}

	if gw := routeMainDefaultGateway(ipv6); gw != "" && !net.ParseIP(gw).IsLinkLocalUnicast() && ifaceReachesIP(iface, gw) {
		return gw, true
	}
	if typ, ok := routeLinkType(iface); !ok || typ != routeArphrdEther {
		return "", false
	}
	return routeForeignDefaultGateway(iface, table, ipv6), true
}

func routeMainDefaultGateway(ipv6 bool) string {
	args := []string{"ip"}
	if ipv6 {
		args = append(args, "-6")
	} else {
		args = append(args, "-4")
	}
	args = append(args, "route", "show", "default")
	out, err := run(args...)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "via" {
				return fields[i+1]
			}
		}
	}
	return ""
}

func ifaceReachesIP(iface, ip string) bool {
	target := net.ParseIP(ip)
	if target == nil {
		return false
	}
	ifaceObj, err := net.InterfaceByName(iface)
	if err != nil {
		return false
	}
	addrs, err := ifaceObj.Addrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet == nil {
			continue
		}
		if ipNet.Contains(target) {
			return true
		}
	}
	return false
}

func routeGetIfaceAddr(iface string, wantV6 bool) string {
	ifaceObj, err := net.InterfaceByName(iface)
	if err != nil {
		return ""
	}
	addrs, err := ifaceObj.Addrs()
	if err != nil {
		return ""
	}
	best := ""
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP == nil {
			continue
		}
		ip := ipNet.IP
		if wantV6 {
			if ip.To4() != nil {
				continue
			}

			if !ip.IsGlobalUnicast() {
				continue
			}
			return ip.String()
		} else {
			ip4 := ip.To4()
			if ip4 == nil {
				continue
			}
			if ip4.IsGlobalUnicast() {
				return ip4.String()
			}
			if best == "" {
				best = ip4.String()
			}
		}
	}
	return best
}

type routeHostIface struct {
	up       bool
	addrs    []net.IPNet
	unrouted []net.IPNet
}

var routeHostIfaces = routeHostIfacesExec

func routeHostIfacesExec() (map[string]routeHostIface, error) {
	links, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	out := make(map[string]routeHostIface, len(links))
	names := make(map[uint32]string, len(links))
	for _, link := range links {
		out[link.Name] = routeHostIface{up: link.Flags&net.FlagUp != 0 && link.Flags&net.FlagRunning != 0}
		names[uint32(link.Index)] = link.Name
	}
	rib, err := syscall.NetlinkRIB(syscall.RTM_GETADDR, syscall.AF_UNSPEC)
	if err != nil {
		return out, err
	}
	msgs, err := syscall.ParseNetlinkMessage(rib)
	if err != nil {
		return out, err
	}
	for i := range msgs {
		msg := &msgs[i]
		if msg.Header.Type != syscall.RTM_NEWADDR || len(msg.Data) < syscall.SizeofIfAddrmsg {
			continue
		}
		name, ok := names[binary.NativeEndian.Uint32(msg.Data[4:8])]
		if !ok {
			continue
		}
		attrs, err := syscall.ParseNetlinkRouteAttr(msg)
		if err != nil {
			continue
		}
		if addr, prefixRoute, ok := routeIfAddr(msg.Data[0], int(msg.Data[1]), attrs); ok {
			ifc := out[name]
			ifc.addrs = append(ifc.addrs, addr)
			if !prefixRoute {
				ifc.unrouted = append(ifc.unrouted, addr)
			}
			out[name] = ifc
		}
	}
	return out, nil
}

func routeIfAddr(family byte, ones int, attrs []syscall.NetlinkRouteAttr) (net.IPNet, bool, bool) {
	var addr, local []byte
	prefixRoute := true
	for _, a := range attrs {
		switch a.Attr.Type {
		case syscall.IFA_ADDRESS:
			addr = a.Value
		case syscall.IFA_LOCAL:
			local = a.Value
		case unix.IFA_FLAGS:
			if len(a.Value) >= 4 && binary.NativeEndian.Uint32(a.Value)&unix.IFA_F_NOPREFIXROUTE != 0 {
				prefixRoute = false
			}
		}
	}
	if local != nil {
		addr = local
	}
	switch {
	case family == syscall.AF_INET && len(addr) >= net.IPv4len:
		return net.IPNet{IP: net.IPv4(addr[0], addr[1], addr[2], addr[3]).To4(), Mask: net.CIDRMask(ones, 8*net.IPv4len)}, prefixRoute, true
	case family == syscall.AF_INET6 && len(addr) >= net.IPv6len:
		return net.IPNet{IP: append(net.IP(nil), addr[:net.IPv6len]...), Mask: net.CIDRMask(ones, 8*net.IPv6len)}, prefixRoute, true
	}
	return net.IPNet{}, false, false
}

const routeArphrdEther = 1

var routeLinkType = routeLinkTypeSysfs

func routeLinkTypeSysfs(iface string) (int, bool) {
	raw, err := os.ReadFile(netif.Root + iface + "/type")
	if err != nil {
		return 0, false
	}
	typ, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return 0, false
	}
	return typ, true
}

type routeGatewayVerdict struct {
	usable bool
	reason string
}

type routeGatewayProbe struct {
	read     bool
	ifaces   map[string]routeHostIface
	routes   map[bool][]string
	verdicts map[string]routeGatewayVerdict
	ether    map[string]bool
}

func newRouteGatewayProbe() *routeGatewayProbe {
	return &routeGatewayProbe{
		routes:   make(map[bool][]string),
		verdicts: make(map[string]routeGatewayVerdict),
		ether:    make(map[string]bool),
	}
}

func (p *routeGatewayProbe) ethernet(iface string) bool {
	if ether, ok := p.ether[iface]; ok {
		return ether
	}
	typ, ok := routeLinkType(iface)
	ether := ok && typ == routeArphrdEther
	p.ether[iface] = ether
	return ether
}

func routeGatewayUsable(iface, gw string) (bool, string) {
	return newRouteGatewayProbe().usable(iface, gw)
}

func (p *routeGatewayProbe) hostIfaces() map[string]routeHostIface {
	if !p.read {
		p.read = true
		ifaces, err := routeHostIfaces()
		if err != nil {
			log.Tracef("Routing: reading this router's addresses failed: %v", err)
		}
		p.ifaces = ifaces
	}
	return p.ifaces
}

func (p *routeGatewayProbe) up(iface string) bool {
	return p.hostIfaces()[iface].up
}

func (p *routeGatewayProbe) mainRoutes(v6 bool) []string {
	if lines, ok := p.routes[v6]; ok {
		return lines
	}
	args := []string{"ip"}
	if v6 {
		args = append(args, "-6")
	}
	args = append(args, "route", "show", "table", "main")
	var lines []string
	if out, err := run(args...); err == nil {
		lines = strings.Split(out, "\n")
	}
	p.routes[v6] = lines
	return lines
}

func (p *routeGatewayProbe) usable(iface, gw string) (bool, string) {
	key := iface + "|" + gw
	if v, ok := p.verdicts[key]; ok {
		return v.usable, v.reason
	}
	usable, reason := p.check(iface, gw)
	p.verdicts[key] = routeGatewayVerdict{usable: usable, reason: reason}
	return usable, reason
}

func (p *routeGatewayProbe) check(iface, gw string) (bool, string) {
	target := net.ParseIP(gw)
	if target == nil {
		return false, "is not an IP address"
	}
	if v4 := target.To4(); v4 != nil {
		target = v4
	}
	ifaces := p.hostIfaces()
	if routeGatewayIsLocal(ifaces, iface, target) {
		return false, "is one of this router's own addresses"
	}
	prefix, onLink := routeGatewayOnLinkAddr(ifaces[iface], target)
	if !onLink {
		prefix, onLink = routeGatewayOnLinkRoute(p.mainRoutes(target.To4() == nil), iface, target)
	}
	if !onLink {
		return false, "is not on a network " + iface + " reaches directly"
	}
	if reason := routeGatewayEdgeAddress(prefix, target); reason != "" {
		return false, reason
	}
	return true, ""
}

func routeGatewayIsLocal(ifaces map[string]routeHostIface, egress string, target net.IP) bool {
	for name, ifc := range ifaces {
		if target.IsLinkLocalUnicast() && name != egress {
			continue
		}
		for _, addr := range ifc.addrs {
			if addr.IP.Equal(target) {
				return true
			}
		}
	}
	return false
}

func routeGatewayOnLinkAddr(ifc routeHostIface, target net.IP) (net.IPNet, bool) {
	v6 := target.To4() == nil
	linkLocal := false
	for _, addr := range ifc.addrs {
		if (addr.IP.To4() == nil) != v6 {
			continue
		}
		routed := !slices.ContainsFunc(ifc.unrouted, func(u net.IPNet) bool { return u.IP.Equal(addr.IP) })
		if routed && addr.Contains(target) {
			return net.IPNet{IP: addr.IP.Mask(addr.Mask), Mask: addr.Mask}, true
		}
		linkLocal = linkLocal || addr.IP.IsLinkLocalUnicast()
	}
	if v6 && linkLocal && target.IsLinkLocalUnicast() {
		return net.IPNet{IP: net.ParseIP("fe80::"), Mask: net.CIDRMask(10, 8*net.IPv6len)}, true
	}
	return net.IPNet{}, false
}

func routeGatewayOnLinkRoute(lines []string, iface string, target net.IP) (net.IPNet, bool) {
	v6 := target.To4() == nil
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == "unicast" {
			fields = fields[1:]
		}
		if len(fields) == 0 {
			continue
		}
		prefix, ok := routeParsePrefix(fields[0], v6)
		if !ok || !prefix.Contains(target) {
			continue
		}
		if routeRuleField(line, "dev") != iface || routeRuleField(line, "via") != "" {
			continue
		}
		return prefix, true
	}
	return net.IPNet{}, false
}

func routeParsePrefix(s string, v6 bool) (net.IPNet, bool) {
	if s == "default" {
		if v6 {
			return net.IPNet{IP: net.IPv6zero, Mask: net.CIDRMask(0, 8*net.IPv6len)}, true
		}
		return net.IPNet{IP: net.IPv4zero.To4(), Mask: net.CIDRMask(0, 8*net.IPv4len)}, true
	}
	if _, prefix, err := net.ParseCIDR(s); err == nil {
		return *prefix, true
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return net.IPNet{}, false
	}
	if v4 := ip.To4(); v4 != nil {
		return net.IPNet{IP: v4, Mask: net.CIDRMask(8*net.IPv4len, 8*net.IPv4len)}, true
	}
	return net.IPNet{IP: ip, Mask: net.CIDRMask(8*net.IPv6len, 8*net.IPv6len)}, true
}

func routeGatewayEdgeAddress(prefix net.IPNet, target net.IP) string {
	ones, bits := prefix.Mask.Size()
	network := target.Mask(prefix.Mask)
	switch {
	case bits == 8*net.IPv4len && ones <= 30:
		if network.Equal(target) {
			return "is the network address of " + prefix.String()
		}
		broadcast := make(net.IP, net.IPv4len)
		for i := range broadcast {
			broadcast[i] = network[i] | ^prefix.Mask[i]
		}
		if broadcast.Equal(target) {
			return "is the broadcast address of " + prefix.String()
		}
	case bits == 8*net.IPv6len && ones < 127 && network.Equal(target):
		return "is the network address of " + prefix.String()
	}
	return ""
}

func routeResolveGateways(cfg *config.Config, set *config.SetConfig, st *routeState, probe *routeGatewayProbe) {
	st.gwV4, st.gwV6, st.gwPeersV4 = "", "", nil
	if st.egressGW == "" || st.iface == "" {
		return
	}
	for _, v6 := range []bool{false, true} {
		gw := routeAddrForFamily(st.egressGW, v6)
		if gw == "" || (v6 && !st.ipv6) || (!v6 && !st.ipv4) {
			continue
		}
		usable, reason := probe.usable(st.iface, gw)
		if !usable {
			if probe.up(st.iface) {
				routeWarnUnusableGateway(set, st.iface, gw, reason, v6)
			}
			continue
		}
		if _, warned := routeGatewayWarned.LoadAndDelete(set.Id); warned {
			log.Infof("Routing: set '%s' now uses %s as its gateway on %s", set.Name, gw, st.iface)
		}
		if v6 {
			st.gwV6 = gw
		} else {
			st.gwV4 = gw
		}
	}
	if st.gwV4 != "" && probe.ethernet(st.iface) {
		st.gwPeersV4 = routeEgressGatewaysV4(cfg, st.iface, st.gwV4, probe)
	}
}

func routeEgressGatewaysV4(cfg *config.Config, iface, own string, probe *routeGatewayProbe) []string {
	gateways := []string{own}
	for _, set := range cfg.Sets {
		if set == nil || !set.Enabled || !set.Routing.Enabled || set.Routing.EgressInterface != iface {
			continue
		}
		if set.Routing.Mode != "" && set.Routing.Mode != config.RoutingModeInterface {
			continue
		}
		gw := routeAddrForFamily(set.Routing.EgressGateway, false)
		if gw == "" || slices.Contains(gateways, gw) {
			continue
		}
		if usable, _ := probe.usable(iface, gw); usable {
			gateways = append(gateways, gw)
		}
	}
	slices.SortFunc(gateways, func(a, b string) int {
		return bytes.Compare(net.ParseIP(a).To4(), net.ParseIP(b).To4())
	})
	return gateways
}

func routeGatewaysMoved(cfg *config.Config, set *config.SetConfig, st routeState, probe *routeGatewayProbe) bool {
	if st.egressGW == "" {
		return false
	}
	fresh := st
	routeResolveGateways(cfg, set, &fresh, probe)
	return !routeStateEqual(st, fresh)
}

var routeGatewayWarned sync.Map

func routeWarnUnusableGateway(set *config.SetConfig, iface, gw, reason string, v6 bool) {
	key := gw + "|" + reason
	if prev, ok := routeGatewayWarned.Load(set.Id); ok && prev == key {
		return
	}
	routeGatewayWarned.Store(set.Id, key)
	family := "IPv4"
	if v6 {
		family = "IPv6"
	}
	log.Warnf("Routing: set '%s' names %s as its gateway on %s, but %s %s, so b4 does not use it: the set's %s traffic leaves by %s's own route, as it would without a gateway", set.Name, gw, iface, gw, reason, family, iface)
}

func routeForgetGatewayWarning(setID string) {
	routeGatewayWarned.Delete(setID)
	routeGatewayWarned.Delete(setID + "|nexthop|IPv4")
	routeGatewayWarned.Delete(setID + "|nexthop|IPv6")
}

func routeMarkMatchesOwn(cfg *config.Config, mark uint32) bool {
	if bits := routeQueueBypassMark(cfg) & routeSetMarkMask; bits != 0 && mark == bits {
		return true
	}
	if cfg.RouteMarkReserved(mark) {
		return true
	}
	return markOverlaps(mark, map[uint32]struct{}{SelfDialMark: {}})
}

func markOverlaps(mark uint32, used map[uint32]struct{}) bool {
	for u := range used {
		if mark&u == u || u&mark == mark {
			return true
		}
	}
	return false
}

func routeResolveIDs(cfg *config.Config, set *config.SetConfig) (uint32, int) {
	if set.Routing.FWMark > 0 && set.Routing.Table > 0 {
		q := routeQueueBypassMark(cfg)
		switch {
		case config.IsReservedRouteTable(set.Routing.Table):
			log.Warnf("Routing: set '%s' asks for routing table %d, which is the kernel's default, main or local table; b4 would install its default route into it and delete it on cleanup, so a mark and a table are assigned instead",
				set.Name, set.Routing.Table)
		case set.Routing.FWMark&q == q:
			log.Warnf("Routing: set '%s' asks for fwmark 0x%x, which carries every bit of the queue mark 0x%x; b4 cannot tell such a packet from one it injected itself, so a mark is assigned instead",
				set.Name, set.Routing.FWMark, q)
		case set.Routing.FWMark == q&routeSetMarkMask:
			log.Warnf("Routing: set '%s' asks for fwmark 0x%x, which equals the bits of the queue mark 0x%x under the routing mark mask 0x%x, so every packet b4 injects would follow the set's ip rule; a mark is assigned instead",
				set.Name, set.Routing.FWMark, q, routeSetMarkMask)
		case cfg.RouteMarkReserved(set.Routing.FWMark):
			log.Warnf("Routing: set '%s' asks for fwmark 0x%x, which equals the bits of a Discovery mark under the routing mark mask 0x%x, so Discovery's probes or the packets it sends would follow the set's ip rule; a mark is assigned instead",
				set.Name, set.Routing.FWMark, routeSetMarkMask)
		case set.Routing.FWMark&^routeSetMarkMask != 0:
			log.Warnf("Routing: set '%s' asks for fwmark 0x%x, which has bits outside the routing mark mask 0x%x that b4 cannot carry through its firewall rules, so a mark is assigned instead",
				set.Name, set.Routing.FWMark, routeSetMarkMask)
		case set.Routing.Table == proxyTableIfChosen():
			log.Warnf("Routing: set '%s' asks for routing table %d, which transparent proxying already uses for its local-delivery route; the two would replace each other's routes there, so a mark and table are assigned instead",
				set.Name, set.Routing.Table)
		default:
			return set.Routing.FWMark, set.Routing.Table
		}
	}
	autoKey := routeIfaceAutoKey(set.Routing.EgressInterface, set.Routing.EgressIP, set.Routing.EgressGateway, set.Routing.KillSwitch)
	if st, ok := routeIfaceAuto[autoKey]; ok && st.mark > 0 && st.table > 0 && !routeMarkMatchesOwn(cfg, st.mark) {
		return st.mark, st.table
	}

	usedMarks := map[uint32]struct{}{}
	usedTables := map[int]struct{}{}
	if cfg != nil {
		usedMarks[SelfDialMark] = struct{}{}
	}
	for _, st := range routeRuleCache {
		if st.mark > 0 {
			usedMarks[st.mark] = struct{}{}
		}
		if st.table > 0 {
			usedTables[st.table] = struct{}{}
		}
	}
	for _, st := range routeIfaceAuto {
		if st.mark > 0 {
			usedMarks[st.mark] = struct{}{}
		}
		if st.table > 0 {
			usedTables[st.table] = struct{}{}
		}
	}

	h := fnv.New32a()
	_, _ = h.Write([]byte(autoKey))
	base := h.Sum32()

	refs := routeRuleLookupTargets()

	var firstTaken int
	for attempt := uint32(0); attempt < 4096; attempt++ {
		table := 100 + int((base+attempt)%150)
		mark := uint32(0x100 + (base+attempt)%0x7E00)
		if routeMarkMatchesOwn(cfg, mark) || markOverlaps(mark, usedMarks) {
			continue
		}
		if _, ok := usedTables[table]; ok {
			continue
		}
		if routeTableTakenByOthers(table, set.Routing.EgressInterface, refs) {
			usedTables[table] = struct{}{}
			if firstTaken == 0 {
				firstTaken = table
			}
			continue
		}
		if firstTaken != 0 {
			log.Infof("Routing: routing table %d already holds routes b4 did not add (see /etc/iproute2/rt_tables), so %s uses table %d instead", firstTaken, autoKey, table)
		}
		routeIfaceAuto[autoKey] = routeState{mark: mark, table: table}
		return mark, table
	}

	mark := uint32(0x66)
	table := 100
	for i := 0; i < 4096; i++ {
		_, tableUsed := usedTables[table]
		if !routeMarkMatchesOwn(cfg, mark) && !markOverlaps(mark, usedMarks) && !tableUsed && !routeTableTakenByOthers(table, set.Routing.EgressInterface, refs) {
			routeIfaceAuto[autoKey] = routeState{mark: mark, table: table}
			return mark, table
		}
		mark++
		table++
		if table > 249 {
			table = 100
		}
	}

	log.Errorf("Routing: every routing table between 100 and 249 already carries routes or rules b4 did not add, so there is none left for %s. Taking one anyway would put b4's routes in a table another program is steering traffic with", autoKey)
	return 0, 0
}

var routeTableForeignRoutes = routeTableForeignRoutesExec

func routeTableForeignRoutesExec(table int, iface string) bool {
	for _, v6 := range []bool{false, true} {
		args := []string{"ip"}
		if v6 {
			args = append(args, "-6")
		}
		args = append(args, "route", "show", "table", fmt.Sprintf("%d", table))
		out, err := run(args...)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(out, "\n") {
			if line = strings.TrimSpace(line); line == "" {
				continue
			}
			if !routeLineBelongsToIface(line, iface) {
				log.Tracef("Routing: table %d holds a route b4 did not add: %s", table, line)
				return true
			}
		}
	}
	return false
}

func routeLineBelongsToIface(line, iface string) bool {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return true
	}
	if routeIPSupportsProto() {
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "proto" {
				return fields[i+1] == routeProtoID
			}
		}
		return false
	}
	switch fields[0] {
	case "blackhole":
		if len(fields) < 2 || fields[1] != "default" {
			return false
		}
		for i := 0; i+1 < len(fields); i++ {
			if fields[i] == "metric" {
				return fields[i+1] == routeKillSwitchMetric
			}
		}
		return false
	case "default":
	default:
		return false
	}
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] == "dev" {
			return fields[i+1] == iface
		}
	}
	return false
}

func routeTableTakenByOthers(table int, iface string, refs map[string][]string) bool {
	if !hasBinary("ip") {
		return false
	}
	if name, named := routeTableName(table); named {
		log.Tracef("Routing: table %d is named %q in %s, treating it as taken", table, name, rtTablesFile)
		return true
	}
	if foreign := routeRuleRefsIn(refs, table); len(foreign) > 0 {
		log.Tracef("Routing: table %d is the target of a routing rule b4 did not add (%s), treating it as taken", table, foreign[0])
		return true
	}
	if iface == "" {
		return false
	}
	return routeTableForeignRoutes(table, iface)
}

var routeDelRuleLoop = routeDelRuleLoopExec

func routeTableArgUnset(table string) bool {
	t := strings.TrimSpace(table)
	return t == "" || t == "0" || t == "unspec"
}

func routeMarkArgZero(mark string) bool {
	value, _, _ := strings.Cut(strings.TrimSpace(mark), "/")
	v, err := strconv.ParseUint(value, 0, 32)
	return err == nil && v == 0
}

func routeDelRuleLoopExec(ipv6 bool, mark, table string) {
	if routeTableArgUnset(table) || routeMarkArgZero(mark) {
		return
	}
	for i := 0; i < 100; i++ {
		var err error
		if ipv6 {
			_, err = run("ip", "-6", "rule", "del", "fwmark", mark, "lookup", table)
		} else {
			_, err = run("ip", "rule", "del", "fwmark", mark, "lookup", table)
		}
		if err != nil {
			return
		}
	}
}

func routeNormalizedSources(sources []string) []string {
	if len(sources) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	out := make([]string, 0, len(sources))
	for _, s := range sources {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

const (
	routeMaxChainNameLen = 28
	routeMaxIPSetNameLen = 31
)

func routeBuildSetNames(setID string) (string, string) {
	s := routeSanitizeSetID(setID)
	return "b4r_" + s + "_v4", "b4r_" + s + "_v6"
}

func routeBuildChainNames(setID string) (string, string, string) {
	s := routeSanitizeSetID(setID)
	return "b4r_" + s + "_pre", "b4r_" + s + "_out", "b4r_" + s + "_nat"
}

func routeBuildQUICChainName(setID string) string {
	return "b4r_" + routeSanitizeSetID(setID) + "_q"
}

func routeBuildQUICOutChainName(setID string) string {
	return "b4r_" + routeSanitizeSetID(setID) + "_qo"
}

func routeSanitizeSetID(setID string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(setID) {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' {
			b.WriteRune(c)
		}
	}
	s := b.String()
	if s == "" {
		s = "default"
	}

	h := fnv.New32a()
	_, _ = h.Write([]byte(setID))
	suffix := fmt.Sprintf("_%x", h.Sum32()%0xFFFF)
	maxPrefix := 20 - len(suffix)
	if len(s) > maxPrefix {
		s = s[:maxPrefix]
	}
	return s + suffix
}

func routeQueueBypassMark(cfg *config.Config) uint32 {
	if cfg == nil || cfg.Queue.Mark == 0 {
		return 0x8000
	}
	return uint32(cfg.Queue.Mark)
}

// routeSelfDialBypass emits the two RETURNs a routing chain needs on b4's own
// traffic: the queue mark, and the self-dial mark.
//
// They cannot be one value. The queue mark is also what the packet engine puts
// on everything it reinjects, so the mangle chains accept it to keep reinjected
// packets from being queued again - which means a connection b4 opens itself,
// marked to keep it out of its own TPROXY, skips b4's own DPI bypass as well and
// leaves the machine naked at a censored destination. Proven against a Telegram
// data center from a censored network: mark 0x0 connected in 114 ms, mark 0x8000
// timed out. The self-dial mark is returned by the routing chains and by nothing
// else, so those connections stay out of the TPROXY loop and still get
// fragmentation, fake packets and desync applied.
func routeSelfDialBypass(be routeBackend, cfg *config.Config, chain string) {
	be.addBypassRule(chain, routeQueueBypassMark(cfg))
	be.addBypassRule(chain, SelfDialMark)
}

func routeForgetSetLearnState(setID string) {
	if setID == "" {
		return
	}
	routeAsyncForgetSet(setID)
	prefix := setID + "|"
	for k := range routeLearnLast {
		if strings.HasPrefix(k, prefix) {
			delete(routeLearnLast, k)
		}
	}
	for k := range routeRefreshedAt {
		if strings.HasPrefix(k, prefix) {
			delete(routeRefreshedAt, k)
		}
	}
	for k := range routeHostResolvedAt {
		if strings.HasPrefix(k, prefix) {
			delete(routeHostResolvedAt, k)
		}
	}
}

func routeRestoreStaticEntries(be routeBackend, set *config.SetConfig, st routeState) {
	routeApplyStaticEntries(be, set, st)
}

func routeEntriesGone(prev, cur []string) []string {
	if len(prev) == 0 {
		return nil
	}
	keep := make(map[string]struct{}, len(cur))
	for _, entry := range cur {
		keep[entry] = struct{}{}
	}
	var gone []string
	for _, entry := range prev {
		if _, ok := keep[entry]; !ok {
			gone = append(gone, entry)
		}
	}
	return gone
}

func routeApplyStaticEntries(be routeBackend, set *config.SetConfig, st routeState) {
	staticV4, staticV6 := routeCollectEntries(set)
	if !st.ipv4 {
		staticV4 = nil
	}
	if !st.ipv6 {
		staticV6 = nil
	}
	prev := routeStaticApplied[st.setID]
	cur := routeStaticEntries{v4: expandZeroPrefix(staticV4), v6: expandZeroPrefix(staticV6)}
	cur.hosts = routeStaticHosts(cur.v4, cur.v6)
	routeReconcileStaticFamily(be, st.setID, st.setV4, prev.v4, cur.v4, staticV4)
	routeReconcileStaticFamily(be, st.setID, st.setV6, prev.v6, cur.v6, staticV6)
	routeStaticApplied[st.setID] = cur
}

const (
	routeRefreshedMax = 8192
	routeLearnLastMax = 4096
)

func routeRefreshDue(key string, ttl int, now time.Time) bool {
	window := time.Duration(ttl) * time.Second / 4
	if last, ok := routeRefreshedAt[key]; ok && now.Sub(last) < window {
		return false
	}
	routePruneStamps(routeRefreshedAt, routeRefreshedMax, now, window)
	routeRefreshedAt[key] = now
	return true
}

func routePruneStamps(stamps map[string]time.Time, limit int, now time.Time, stale time.Duration) {
	if len(stamps) < limit {
		return
	}
	for k, t := range stamps {
		if now.Sub(t) >= stale {
			delete(stamps, k)
		}
	}
	keep := limit * 3 / 4
	for k := range stamps {
		if len(stamps) <= keep {
			return
		}
		delete(stamps, k)
	}
}

func routeStaticHost(entry string) (string, bool) {
	entry = strings.TrimSpace(entry)
	if ip := net.ParseIP(entry); ip != nil {
		return ip.String(), true
	}
	if _, n, err := net.ParseCIDR(entry); err == nil {
		if ones, bits := n.Mask.Size(); ones == bits {
			return n.IP.String(), true
		}
	}
	return "", false
}

func routeStaticHosts(families ...[]string) map[string]struct{} {
	hosts := make(map[string]struct{})
	for _, entries := range families {
		for _, entry := range entries {
			if host, ok := routeStaticHost(entry); ok {
				hosts[host] = struct{}{}
			}
		}
	}
	return hosts
}

func routeForgetLearnedEntries(setID string, entries []string) {
	keys := make([]string, 0, 2*len(entries))
	for _, entry := range entries {
		keys = append(keys, setID+"|"+entry)
		if host, ok := routeStaticHost(entry); ok {
			keys = append(keys, setID+"|"+host)
		}
	}
	for _, k := range keys {
		delete(routeLearnLast, k)
		delete(routeRefreshedAt, k)
	}
	routeAsyncForgetKeys(keys)
}

func routeReconcileStaticFamily(be routeBackend, setID, setName string, prev, cur, raw []string) {
	if gone := routeEntriesGone(prev, cur); len(gone) > 0 {
		be.delElements(setName, gone)
		routeForgetLearnedEntries(setID, gone)
	}
	if len(raw) > 0 {
		be.addElements(setName, raw, 0)
	}
}
