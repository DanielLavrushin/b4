package nfq

import (
	"context"
	"errors"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/ctnl"
	"github.com/daniellavrushin/b4/dhcp"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/iphealth"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/metrics"
	"github.com/daniellavrushin/b4/netif"
	"github.com/daniellavrushin/b4/sni"
	"github.com/daniellavrushin/b4/tables"
	"github.com/daniellavrushin/b4/warmtuple"
)

func NewWorkerWithQueue(cfg *config.Config, qnum uint16) *Worker {
	ctx, cancel := context.WithCancel(context.Background())

	w := &Worker{
		qnum:     qnum,
		ctx:      ctx,
		cancel:   cancel,
		holdStop: make(chan struct{}),
	}

	w.cfg.Store(cfg)

	return w
}

func (p *Pool) EnableTUNSourceResolver(wanIP string) {
	if p.tunSrc == nil {
		r := newTunSrcResolver(wanIP)
		r.own = procLocalSockets()
		procErr := r.pickConntrackSource(len(p.Workers))
		p.tunSrc = r
		switch {
		case r.path != "":
			log.Infof("TUN: source attribution enabled (recovering LAN source from %s; uplink %s)", conntrackPath, wanIP)
		case r.finder != nil:
			log.Infof("TUN: source attribution enabled (recovering LAN source from conntrack netlink, since %s is not readable; uplink %s)", conntrackPath, wanIP)
		default:
			log.Warnf("TUN: per-device source attribution unavailable (%s not readable: %v, and conntrack netlink is unavailable). For traffic this device forwards, logs and device filters show the uplink address, b4 sends no TCP resets or ICMP rejects to the device, so a connection a set blocks or rejects times out instead of failing at once, and a DNS query that a set would answer passes unchanged to the server the device asked, or is dropped when the set blocks or fails closed", conntrackPath, procErr)
			p.tunSrcMissing.Store(true)
			if len(p.Workers) > 0 {
				warnUnattributedSourceSets(p.Workers[0].getConfig())
			}
		}
	} else {
		p.tunSrc.setWAN(wanIP)
	}
	for _, w := range p.Workers {
		w.srcResolver = p.tunSrc
	}
}

func (p *Pool) CarriesOwnTelegramFlow(packet []byte) bool {
	return p.state.telegram.carriesOn(packet)
}

func (p *Pool) SweepOwnTelegramFlows(now time.Time) {
	p.state.telegram.sweep(now)
}

func (p *Pool) SetTUNLocalOnly(localOnly bool) {
	for _, w := range p.Workers {
		w.tunLocalOnly.Store(localOnly)
	}
}

func (p *Pool) UpdateTUNSourceWAN(wanIP string) {
	if p.tunSrc == nil || wanIP == "" {
		return
	}
	p.tunSrc.setWAN(wanIP)
}

func NewPool(cfg *config.Config) *Pool {
	threads := cfg.Queue.Threads
	start := uint16(cfg.Queue.StartNum)
	if threads < 1 {
		threads = 1
	}

	view := cfg.WithCollectedIPs(nil)
	matcher := buildMatcher(view)

	dhcpMgr := dhcp.NewManager()
	if tables.KeeneticOS() {
		dhcpMgr.SetRouterNames(netif.KeeneticHostNames)
	}

	state := newRuntimeState()
	warmFlows := warmtuple.NewFlows()
	if !cfg.Queue.IsDiscovery {
		state.bans = newIPBans(iphealth.NewBanRegistry(iphealth.BanFilePath(cfg.ConfigPath)), state.goodIPs, nil)
		state.bans.applyConfig(cfg)
		if err := state.bans.reg.Load(); err != nil {
			log.Warnf("IP bans: could not read %s, starting with no bans: %v", state.bans.reg.Path(), err)
		}
	}
	ws := make([]*Worker, 0, threads)
	for i := 0; i < threads; i++ {
		w := NewWorkerWithQueue(view, start+uint16(i))
		w.matcher.Store(matcher)
		w.warmFlows = warmFlows
		w.ipToMac.Store(make(map[string]string))
		w.tlsCache = state.tlsCache
		w.wssize = state.wssize
		w.streams = state.streams
		w.connTracker = state.connState
		w.destState = state.destState
		w.pendingHello = state.pendingHello
		w.hostHints = state.hostHints
		w.quicFlows = state.quicFlows
		w.voiceFlows = state.voiceFlows
		w.udpTwins = state.udpTwins
		w.direction = state.direction
		w.flowDrops = state.flowDrops
		w.ipHealth = state.ipHealth
		w.pinHealth = state.pinHealth
		w.pinAliases = state.pinAliases
		w.goodIPs = state.goodIPs
		w.bans = state.bans
		w.telegramFlows = state.telegram
		w.injector = state.injector
		ws = append(ws, w)
	}

	pool := &Pool{warmFlows: warmFlows, Workers: ws, Dhcp: dhcpMgr, stopCleanup: make(chan struct{}), cleanupDone: make(chan struct{}), state: state}
	pool.collectedBase = cfg
	if view != cfg {
		pool.collectedViewBase, pool.collectedView = cfg, view
	}
	pool.collectedQuiet.Store(pool.collectedIdleLocked())
	pool.collectedEngineTUN = cfg.Queue.Mode == "tun"
	if !cfg.Queue.IsDiscovery {
		metrics.GetMetricsCollector().UpdateCollectedIPs(nil)
		metrics.GetMetricsCollector().UpdateCollectedRefused(0)
		metrics.GetMetricsCollector().UpdateCollectedUnowned(0)
	}
	pool.noteCollectedStatusLocked()
	pool.collectedCtx, pool.collectedCancel = context.WithCancel(context.Background())
	for _, w := range ws {
		w.pool = pool
	}
	pool.wireBans()
	if !cfg.Queue.IsDiscovery {
		pool.dnsCopy = newDNSCopyListener(ws[0])
		for _, w := range ws {
			w.dnsCopy = pool.dnsCopy
		}
		dnsCopyCurrent.Store(pool.dnsCopy)
		flowDropCurrent.Store(state.flowDrops)
	}
	pool.startDNSTCP()
	pool.publishDNSTCPReady()

	dhcpMgr.OnUpdate(func(ipToMAC map[string]string) {
		for _, w := range pool.Workers {
			w.ipToMac.Store(ipToMAC)
		}
		log.Infof("DHCP: updated %d IP->MAC mappings", len(ipToMAC))
	})

	dhcpMgr.SetManualDevices(cfg.Queue.Devices.ManualEntries())
	dhcpMgr.Start()

	initialMappings := dhcpMgr.GetAllMappings()
	for _, w := range pool.Workers {
		w.ipToMac.Store(initialMappings)
	}
	log.Infof("DHCP: initial load %d IP->MAC mappings", len(initialMappings))

	go func() {
		defer close(pool.cleanupDone)
		cleanupTicker := time.NewTicker(30 * time.Second)
		defer cleanupTicker.Stop()
		escalationTicker := time.NewTicker(2 * time.Second)
		defer escalationTicker.Stop()
		collectedTimer := time.NewTimer(time.Hour)
		defer collectedTimer.Stop()
		collectedWake := pool.state.destState.CollectedWake()
		pool.checkDNSPins(pool.GetFirstWorkerConfig())
		pool.learnPinAliases(pool.GetFirstWorkerConfig())
		for {
			collectedDue := pool.state.destState.resetCollectedTimer(collectedTimer)
			select {
			case <-collectedWake:
			case <-collectedDue:
				pool.collectedPass(time.Now())
			case <-cleanupTicker.C:
				retest := pool.retestInterval()
				pool.state.connState.Cleanup()
				pool.state.tlsCache.Cleanup()
				pool.state.wssize.cleanup(time.Now())
				pool.state.streams.Cleanup(time.Now())
				pool.state.destState.Cleanup(retest)
				pool.state.hostHints.Cleanup()
				pool.state.quicFlows.Cleanup()
				pool.state.voiceFlows.Cleanup()
				pool.state.udpTwins.Cleanup(time.Now())
				pool.state.ipHealth.Cleanup(retest)
				pool.state.goodIPs.Cleanup()
				if pool.state.pinHealth.due(retest) {
					pool.checkDNSPins(pool.GetFirstWorkerConfig())
				}
				if pool.state.pinAliases.due(retest) {
					pool.learnPinAliases(pool.GetFirstWorkerConfig())
				}
				pool.state.bans.tick(pool.GetFirstWorkerConfig())
			case <-escalationTicker.C:
				pool.escalationTick(time.Now())
			case <-pool.stopCleanup:
				return
			}
		}
	}()

	return pool
}

func (p *Pool) escalationTick(now time.Time) {
	p.state.pendingHello.Cleanup()
	p.state.wssize.cleanup(now)
	p.collectedPass(now)
	p.sweepSilentHellos(now)
	p.state.destState.cleanupCollectedHistory()
	p.publishEscalations()
	p.publishBans()
	p.reportQueueDirection(now)
}

func (p *Pool) Start() error {
	for _, w := range p.Workers {
		if err := w.Start(); err != nil {
			for _, x := range p.Workers {
				x.Stop()
			}
			return err
		}
	}
	if len(p.Workers) > 0 {
		p.dnsCopy.enable(uint32(p.Workers[0].getConfig().Queue.Mark))
	}
	if cfg := p.GetFirstWorkerConfig(); cfg != nil && !cfg.Queue.IsDiscovery && p.state != nil {
		p.startFlowDropPersistence()
	}
	return nil
}

func (p *Pool) startFlowDropPersistence() {
	if p.conntrack == nil {
		p.conntrack = ctnl.NewWorker()
		p.state.flowDrops.setDeleter(p.conntrack)
	}
	if p.dropSets == nil {
		p.dropSets = p.state.flowDrops.startWriter()
	}
}

func (p *Pool) stopFlowDropPersistence() {
	if p.dropSets != nil {
		p.state.flowDrops.stopWriter(p.dropSets)
		p.dropSets = nil
	}
	if p.conntrack != nil {
		p.state.flowDrops.setDeleter(nil)
		p.conntrack.Stop()
		p.conntrack = nil
	}
}

func (p *Pool) OpenDNSQueryCopy() (uint16, error) {
	if p == nil {
		return 0, errNoDNSCopyListener
	}
	return p.dnsCopy.open()
}

func (p *Pool) DNSQueryCopyAlive() bool {
	return p != nil && p.dnsCopy.alive()
}

func (p *Pool) SetDNSQueryCopyFamilies(v4, v6 bool) {
	if p != nil {
		p.dnsCopy.setFamilies(v4, v6)
	}
}

var DNSTCPReadyFunc func(v4, v6 bool)

func (p *Pool) publishDNSTCPReady() {
	if DNSTCPReadyFunc == nil || p.isDiscovery() {
		return
	}
	v4, v6 := p.DNSTCPReady()
	DNSTCPReadyFunc(v4, v6)
}

func (p *Pool) startDNSTCP() {
	if len(p.Workers) == 0 {
		return
	}
	cfg := p.Workers[0].getConfig()
	if cfg.Queue.IsDiscovery || !cfg.DNSTCPInterceptEnabled() {
		return
	}
	port := cfg.DNSTCPListenPort()
	srv := newDNSTCPServer(p.Workers[0], port)
	if err := srv.Start(); err != nil {
		log.Warnf("DNS: TCP listener could not bind port %d, DNS over TCP is left with the upstream resolver and no redirect rules are installed: %v", port, err)
		return
	}
	p.dnsTCP = srv
}

func (p *Pool) DNSTCPReady() (v4 bool, v6 bool) {
	if p.dnsTCP == nil {
		return false, false
	}
	return p.dnsTCP.ReadyV4(), p.dnsTCP.ReadyV6()
}

func (p *Pool) ReleaseHolds() {
	if p == nil {
		return
	}
	var wg sync.WaitGroup
	for _, w := range p.Workers {
		wg.Add(1)
		go func(w *Worker) {
			defer wg.Done()
			w.releaseHolds()
		}(w)
	}
	wg.Wait()
	if p.state != nil {
		p.state.pendingHello.ReleaseHolds()
	}
}

func (p *Pool) Stop() {
	if p.collectedCancel != nil {
		p.collectedCancel()
	}
	p.dnsCopy.disable()
	p.ReleaseHolds()
	p.dnsCopy.close()
	if p.dnsTCP != nil {
		p.dnsTCP.Stop()
		p.dnsTCP = nil
	}

	if p.Dhcp != nil {
		p.Dhcp.Stop()
	}

	// Stop the connState cleanup goroutine
	select {
	case <-p.stopCleanup:
		// already closed
	default:
		close(p.stopCleanup)
	}
	if p.cleanupDone != nil {
		<-p.cleanupDone
	}

	if p.state != nil {
		p.state.pinHealth.stop()
		p.state.pinAliases.stop()
		p.state.ipHealth.Stop()
		p.state.bans.stop()
	}

	var wg sync.WaitGroup
	for _, w := range p.Workers {
		wg.Add(1)
		worker := w
		go func() {
			defer wg.Done()
			worker.Stop()
		}()
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	timeout := 5 * time.Second

	select {
	case <-done:
		log.Infof("All NFQueue workers stopped")
	case <-time.After(timeout):
		log.Errorf("Timeout (%v) waiting for NFQueue workers to stop", timeout)
	}

	p.stopFlowDropPersistence()
	if p.tunSrc != nil {
		p.tunSrc.close()
	}
}

func (w *Worker) getConfig() *config.Config {
	return w.cfg.Load().(*config.Config)
}

func (w *Worker) getMatcher() *sni.SuffixSet {
	return w.matcher.Load().(*sni.SuffixSet)
}

func (w *Worker) UpdateConfig(newCfg *config.Config) {
	w.cfg.Store(newCfg)
}

func logDomainOverlaps(sets []*config.SetConfig) {
	overlaps := sni.FindDomainOverlaps(sets)
	if len(overlaps) == 0 {
		return
	}

	const maxReported = 10
	shown := overlaps
	if len(shown) > maxReported {
		shown = shown[:maxReported]
	}
	for _, o := range shown {
		log.Warnf("Domain %q is targeted by %d enabled sets (%s): b4 uses the most specific match; for the same entry a set limited to source devices or source IP addresses, the TLS or IP version filter and then the list order decide ('%s' is first in the list). Domains from GeoSite categories are not compared",
			o.Entry, len(o.SetNames), strings.Join(o.SetNames, ", "), o.SetNames[0])
	}
	if len(overlaps) > len(shown) {
		log.Warnf("... and %d more domain(s) targeted by several enabled sets", len(overlaps)-len(shown))
	}
}

func warnUnattributedSourceSets(cfg *config.Config) {
	if cfg == nil || cfg.Queue.Mode != "tun" {
		return
	}
	var names []string
	for _, set := range cfg.Sets {
		included := len(set.Targets.SourceDevices) > 0 && !set.Targets.SourceDevicesExclude
		if set.Enabled && (set.HasSourceIPs() || included) && config.ProducerSetID(set.Id) == set.Id {
			names = append(names, set.Name)
		}
	}
	if len(names) > 0 {
		log.Warnf("TUN: without source attribution the clients this device forwards reach b4 with its own address, so these sets limited to source IP addresses or source devices do not match them: %s", strings.Join(names, ", "))
	}
}

func buildMatcher(cfg *config.Config) *sni.SuffixSet {
	if len(cfg.Sets) > 0 {
		m := sni.NewSuffixSet(cfg.Sets)
		m.KeepNameSets(actsOnTCPHello)
		totalDomains := 0
		totalIPs := 0
		for _, set := range cfg.Sets {
			totalDomains += len(set.Targets.DomainsToMatch)
			totalIPs += len(set.Targets.IpsToMatch)
		}
		log.Infof("Built matcher with %d domains and %d IPs across %d sets",
			totalDomains, totalIPs, len(cfg.Sets))
		logDomainOverlaps(cfg.Sets)
		return m
	}
	log.Tracef("Built empty matcher")
	return sni.NewSuffixSet([]*config.SetConfig{})
}

func (p *Pool) UpdateConfig(newCfg *config.Config) {
	p.configMu.Lock()
	defer p.configMu.Unlock()
	p.collectedBase = newCfg
	p.noteCollectedStatusLocked()
	p.collectedEpoch.Add(1)
	p.collectedDirty = p.collectedRelevantLocked(newCfg)
	if !p.collectedIdleLocked() {
		p.collectedQuiet.Store(false)
	}
	p.collectedRetryWait, p.collectedRetryAt = 0, time.Time{}
	newCfg = p.CollectedConfig(newCfg)

	var oldMatcher *sni.SuffixSet
	reuse := false
	if len(p.Workers) > 0 {
		oldMatcher = p.Workers[0].getMatcher()
		if oldCfg := p.Workers[0].getConfig(); oldCfg != nil {
			reuse = reflect.DeepEqual(oldCfg.Sets, newCfg.Sets)
		}
	}

	matcher := oldMatcher
	if !reuse {
		matcher = buildMatcher(newCfg)
		if oldMatcher != nil {
			matcher.TransferLearnedIPs(oldMatcher)
		}
		if p.tunSrcMissing.Load() {
			warnUnattributedSourceSets(newCfg)
		}
	}

	for _, w := range p.Workers {
		w.cfg.Store(newCfg)
		w.matcher.Store(matcher)
	}

	if p.state != nil {
		p.state.wssize.reset()
	}

	if !reuse && p.state != nil && p.state.tlsCache != nil {
		p.state.tlsCache.ForgetDecisions(matcher)
	}

	if p.state != nil {
		p.state.bans.applyConfig(newCfg)
	}

	if !reuse && p.state != nil && p.state.destState != nil {
		p.state.destState.PruneEscalations(func(setId, reason string) bool {
			target := newCfg.GetSetById(setId)
			if routingBlocks(target) && (reason == escalateReasonDNS || reason == escalateReasonDeadIP) {
				return false
			}
			return target != nil && target.Enabled && !target.SelectsL7() && slices.ContainsFunc(newCfg.Sets, func(s *config.SetConfig) bool { return s != nil && s.Id != setId && s.Escalate.To == setId })
		})
		p.state.destState.ForgetRouteRefreshes()
		if n := p.state.destState.ResetBlocked(); n > 0 {
			log.Infof("IPBlockDetect: the sets changed, %d address(es) cached as blocked are tested again", n)
		}
	}

	if !reuse && len(p.Workers) > 0 {
		p.Workers[0].rematchHostHints(matcher, nil)
	}

	if p.Dhcp != nil {
		p.Dhcp.SetManualDevices(newCfg.Queue.Devices.ManualEntries())
	}

	p.reconcileDNSTCP(newCfg)
	p.checkDNSPins(newCfg)
	p.learnPinAliases(newCfg)
	if p.state != nil {
		p.state.direction.noteChange(time.Now())
		p.state.flowDrops.settingsChanged()
	}
}

func (p *Pool) reconcileDNSTCP(newCfg *config.Config) {
	wanted := !newCfg.Queue.IsDiscovery && newCfg.DNSTCPInterceptEnabled()

	if p.dnsTCP != nil {
		samePort := p.dnsTCP.port == newCfg.DNSTCPListenPort()
		sameFamilies := p.dnsTCP.wantV4 == newCfg.QueuesIPFamily(false) &&
			p.dnsTCP.wantV6 == newCfg.QueuesIPFamily(true)
		if wanted && samePort && sameFamilies {
			return
		}
		p.dnsTCP.Stop()
		p.dnsTCP = nil
	}

	if wanted {
		p.startDNSTCP()
	}
	p.publishDNSTCPReady()
}

func (p *Pool) GetIPBlockCache() IPBlockCache {
	return ipBlockView{dest: p.state.destState, bans: p.state.bans}
}

func (p *Pool) retestInterval() time.Duration {
	cfg := p.GetFirstWorkerConfig()
	if cfg == nil {
		return config.DefaultIPHealthRetestSec * time.Second
	}
	return cfg.System.IPHealth.RetestInterval()
}

func (p *Pool) GetEscalations() []metrics.EscalationEntry {
	if p.state == nil || p.state.destState == nil {
		return nil
	}
	cfg := p.GetFirstWorkerConfig()
	snaps := p.state.destState.ListEscalations()
	out := make([]metrics.EscalationEntry, 0, len(snaps))
	for _, s := range snaps {
		toName := s.SetId
		if cfg != nil {
			if set := cfg.GetSetById(s.SetId); set != nil && set.Name != "" {
				toName = set.Name
			}
		}
		out = append(out, metrics.EscalationEntry{
			Host:      s.Host,
			ToSet:     toName,
			Hops:      s.Hops,
			SetAt:     s.SetAt,
			ExpiresAt: s.ExpiresAt,
		})
	}
	return out
}

func (p *Pool) ClearEscalations() {
	if p.state != nil && p.state.destState != nil {
		p.state.destState.ResetEscalations()
	}
}

func (p *Pool) ClearEscalation(host string) {
	if p.state != nil && p.state.destState != nil {
		p.state.destState.ClearEscalation(host)
	}
}

func (p *Pool) GetMatcher() *sni.SuffixSet {
	if p == nil || len(p.Workers) == 0 {
		return nil
	}
	m, _ := p.Workers[0].matcher.Load().(*sni.SuffixSet)
	return m
}

var errNoDNSWorker = errors.New("no worker to send DNS from")

func (p *Pool) ForwardDNS(ctx context.Context, query []byte, target net.IP, fragment bool) ([]byte, error) {
	if len(p.Workers) == 0 {
		return nil, errNoDNSWorker
	}
	w := p.Workers[0]
	cfg := w.getConfig()
	return dns.ResolveUpstreamContext(ctx, query, target, dns.ForwardOptions{
		Sender:   w.lookupSender(),
		Fragment: fragment,
		Mark:     int(cfg.MainInjectedMark()),
		Timeout:  cfg.DNSQueryTimeout(),
	})
}

func (p *Pool) GetFirstWorkerConfig() *config.Config {
	if len(p.Workers) == 0 {
		return nil
	}
	return p.Workers[0].getConfig()
}

func (w *Worker) GetCacheStats() map[string]interface{} {
	matcher := w.getMatcher()
	return matcher.GetCacheStats()
}

func (p *Pool) WarmTupleFlows() *warmtuple.Flows { return p.warmFlows }
