package nfq

import (
	"cmp"
	"context"
	"math/rand/v2"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/netprobe"
)

const (
	pinAliasMinKeep       = time.Hour
	pinAliasMaxKeep       = 24 * time.Hour
	pinAliasMaxTargets    = 512
	pinAliasMaxNames      = 64
	pinAliasNotedNames    = 16
	pinAliasPublicServers = 5
	pinAliasParallel      = 4
	pinAliasQuickRetries  = 10
)

type pinAliasExchange func(ctx context.Context, srv dns.Server, query []byte) ([]byte, error)

type pinAliasRound struct {
	names   []string
	servers []dns.Server
	cfg     *config.Config
	failed  map[string]pinAliasMiss
}

type pinAliasMiss struct {
	count int
	turn  int
}

type pinAliasLookup struct {
	txid   uint16
	name   string
	server string
}

type pinAliases struct {
	mu       sync.Mutex
	targets  map[string]map[string]time.Time
	keys     []string
	noted    []string
	retest   time.Duration
	lastRun  time.Time
	misses   int
	failed   map[string]pinAliasMiss
	turn     int
	running  bool
	queued   *pinAliasRound
	exchange pinAliasExchange
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup

	flightMu sync.Mutex
	flight   map[pinAliasLookup]int
	inflight atomic.Int32
}

func newPinAliases(exchange pinAliasExchange) *pinAliases {
	if exchange == nil {
		exchange = exchangePinAlias
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &pinAliases{
		targets:  map[string]map[string]time.Time{},
		flight:   map[pinAliasLookup]int{},
		exchange: exchange,
		ctx:      ctx,
		cancel:   cancel,
	}
}

func exchangePinAlias(ctx context.Context, srv dns.Server, query []byte) ([]byte, error) {
	if srv.DoHURL != "" {
		return dns.ResolveSetDoH(ctx, getDoHClient(srv.Mark, srv.Timeout), srv.DoHURL, query)
	}
	port := srv.Port
	if port == 0 {
		port = 53
	}
	r := netprobe.Resolver{Mark: srv.Mark, Timeout: srv.Timeout}
	return r.Exchange(ctx, net.JoinHostPort(srv.UDP.String(), strconv.Itoa(port)), query)
}

func (a *pinAliases) pinsFor(target string) []string {
	if a == nil {
		return nil
	}
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for name, expires := range a.targets[target] {
		if now.Before(expires) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func (a *pinAliases) noteName(name string) {
	if a == nil || name == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.Index(a.noted, name)
	if i == 0 {
		return
	}
	if i > 0 {
		a.noted = slices.Delete(a.noted, i, i+1)
	}
	a.noted = slices.Insert(a.noted, 0, name)
	if len(a.noted) > pinAliasNotedNames {
		a.noted = a.noted[:pinAliasNotedNames]
	}
}

func (a *pinAliases) ownLookup(txid uint16, name string, server net.IP, port uint16) bool {
	if a == nil || a.inflight.Load() == 0 {
		return false
	}
	lookup := pinAliasLookup{txid, strings.ToLower(name), pinAliasServerKey(dns.Server{UDP: server, Port: int(port)})}
	a.flightMu.Lock()
	defer a.flightMu.Unlock()
	return a.flight[lookup] > 0
}

func (a *pinAliases) begin(lookup pinAliasLookup) func() {
	a.flightMu.Lock()
	a.flight[lookup]++
	a.flightMu.Unlock()
	a.inflight.Add(1)
	return func() {
		a.flightMu.Lock()
		if a.flight[lookup]--; a.flight[lookup] <= 0 {
			delete(a.flight, lookup)
		}
		a.flightMu.Unlock()
		a.inflight.Add(-1)
	}
}

func (a *pinAliases) due(retest time.Duration) bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.running && time.Since(a.lastRun) > retest
}

func (a *pinAliases) check(cfg *config.Config) {
	if a == nil || cfg == nil {
		return
	}
	keys := pinnedHostnames(cfg)
	var servers []dns.Server
	if len(keys) > 0 {
		servers = pinAliasServers(cfg)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil {
		return
	}
	a.keys = keys
	a.retest = cfg.System.IPHealth.RetestInterval()
	a.prune(time.Now())
	if len(keys) == 0 || len(servers) == 0 {
		a.queued = nil
		a.lastRun = time.Now()
		return
	}
	names := slices.Clone(keys)
	for _, name := range a.noted {
		if a.covered(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	round := &pinAliasRound{names: names, servers: servers, cfg: cfg}
	if a.running {
		a.queued = round
		return
	}
	a.start(round)
}

func (a *pinAliases) start(round *pinAliasRound) {
	a.running = true
	round.failed = a.failed
	a.lastRun = time.Now()
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.runRound(round)
	}()
}

func (a *pinAliases) runRound(round *pinAliasRound) {
	names := round.names
	chains := make([][]dns.Alias, len(names)*len(round.servers))
	var answered atomic.Bool
	got := make([]int8, len(chains))
	own, _ := ownNetworks()
	only := pinAliasOnly(round.cfg, own, names)
	outside := slices.ContainsFunc(round.servers, func(srv dns.Server) bool {
		ip := serverAddress(srv)
		return ip != nil && outsideResolver(own, ip)
	})
	sem := make(chan struct{}, pinAliasParallel)
	var wg sync.WaitGroup
	for s, srv := range round.servers {
		if a.ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			ip := serverAddress(srv)
			relay := ip == nil && outside || ip != nil && !outsideResolver(own, ip)
			key := pinAliasServerKey(srv)
			order := make([]int, len(names))
			for n := range order {
				order[n] = n
			}
			slices.SortStableFunc(order, func(x, y int) int {
				mx, my := round.failed[key+" "+names[x]], round.failed[key+" "+names[y]]
				return cmp.Or(cmp.Compare(mx.count, my.count), cmp.Compare(mx.turn, my.turn))
			})
			for _, n := range order {
				name := names[n]
				if a.ctx.Err() != nil {
					return
				}
				if allowed := only[name]; allowed != nil && !allowed[key] {
					continue
				}
				txid := uint16(rand.Uint32())
				done := a.begin(pinAliasLookup{txid, name, key})
				resp, err := a.exchange(a.ctx, srv, dns.BuildQuery(name, txid, dnsTypeA))
				done()
				if err != nil {
					got[s*len(names)+n] = -1
					return
				}
				got[s*len(names)+n] = 1
				chain := dns.AliasChain(resp, name)
				if rcode, ok := dns.ResponseRcode(resp); ok && rcode != dns.RcodeServFail && (!relay || len(chain) > 0) {
					answered.Store(true)
				}
				chains[s*len(names)+n] = chain
			}
		}()
	}
	wg.Wait()

	a.mu.Lock()
	defer a.mu.Unlock()
	a.running = false
	if a.ctx.Err() != nil {
		return
	}
	if answered.Load() {
		a.misses = 0
	} else if a.misses++; a.misses <= pinAliasQuickRetries {
		a.lastRun = time.Time{}
	}
	a.turn++
	failed := map[string]pinAliasMiss{}
	for i, state := range got {
		key := pinAliasServerKey(round.servers[i/len(names)]) + " " + names[i%len(names)]
		switch miss, kept := a.failed[key]; {
		case state == -1:
			failed[key] = pinAliasMiss{count: miss.count + 1, turn: a.turn}
		case state == 0 && kept:
			failed[key] = miss
		}
	}
	a.failed = failed
	now := time.Now()
	for i, chain := range chains {
		for _, alias := range chain {
			a.learn(names[i%len(names)], alias, now)
		}
	}
	a.prune(now)
	if next := a.queued; next != nil {
		a.queued = nil
		a.start(next)
	}
}

func (a *pinAliases) covered(name string) bool {
	for _, key := range a.keys {
		if name == key || strings.HasSuffix(name, "."+key) {
			return true
		}
	}
	return false
}

func (a *pinAliases) learn(name string, alias dns.Alias, now time.Time) {
	if !a.covered(name) || alias.Name == name {
		return
	}
	names, known := a.targets[alias.Name]
	if !known {
		if len(a.targets) >= pinAliasMaxTargets {
			return
		}
		names = map[string]time.Time{}
		a.targets[alias.Name] = names
	}
	if _, had := names[name]; !had {
		if len(names) >= pinAliasMaxNames && !slices.Contains(a.keys, name) {
			return
		}
		log.Infof("DNS pin: %s is an alias of %s, answering it from the pin", dns.SafeName(alias.Name), dns.SafeName(name))
	}
	keep := min(max(time.Duration(alias.TTL)*time.Second, pinAliasMinKeep), pinAliasMaxKeep)
	if expires := now.Add(max(keep, 2*a.retest)); expires.After(names[name]) {
		names[name] = expires
	}
}

func (a *pinAliases) prune(now time.Time) {
	for target, names := range a.targets {
		for name, expires := range names {
			if !a.covered(name) {
				delete(names, name)
			} else if !now.Before(expires) {
				delete(names, name)
				log.Infof("DNS pin: %s is no longer an alias of %s", dns.SafeName(target), dns.SafeName(name))
			}
		}
		if len(names) == 0 {
			delete(a.targets, target)
		}
	}
}

func (a *pinAliases) stop() {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.cancel()
	a.mu.Unlock()
	a.wg.Wait()
}

func pinnedHostnames(cfg *config.Config) []string {
	seen := map[string]bool{}
	var out []string
	for _, set := range cfg.Sets {
		if set == nil || !set.Enabled || set.Routing.Enabled && config.RoutingIsBlock(set.Routing.Mode) {
			continue
		}
		for name := range set.DNS.Pins {
			if !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out
}

func pinAliasServerKey(srv dns.Server) string {
	if srv.UDP != nil {
		return net.JoinHostPort(srv.UDP.String(), strconv.Itoa(cmp.Or(srv.Port, 53)))
	}
	return srv.DoHURL
}

func learnsPinAliases(set *config.SetConfig) bool {
	return set != nil && set.Enabled && len(set.DNS.Pins) > 0 && !routingBlocks(set)
}

func pinAliasOnly(cfg *config.Config, own []net.Addr, names []string) map[string]map[string]bool {
	only := map[string]map[string]bool{}
	for _, name := range names {
		allowed := map[string]bool{}
		for _, set := range cfg.Sets {
			if !learnsPinAliases(set) {
				continue
			}
			if key, _ := set.DNS.PinnedEntry(name); key == "" {
				continue
			}
			servers := redirectServers(cfg, set)
			if !outsideDoHOnly(own, servers) {
				allowed = nil
				break
			}
			for _, srv := range servers {
				allowed[pinAliasServerKey(srv)] = true
			}
		}
		if len(allowed) > 0 {
			only[name] = allowed
		}
	}
	return only
}

func outsideDoHOnly(own []net.Addr, servers []dns.Server) bool {
	return len(servers) > 0 && !slices.ContainsFunc(servers, func(srv dns.Server) bool {
		ip := serverAddress(srv)
		return srv.DoHURL == "" || ip != nil && !outsideResolver(own, ip)
	})
}

func pinAliasServers(cfg *config.Config) []dns.Server {
	mark, timeout := int(cfg.MainInjectedMark()), cfg.DNSQueryTimeout()
	seen := map[string]bool{}
	var out []dns.Server
	add := func(srv dns.Server) {
		if key := pinAliasServerKey(srv); key != "" && !seen[key] {
			seen[key] = true
			out = append(out, srv)
		}
	}
	own, _ := ownNetworks()
	dohOnly := true
	for _, set := range cfg.Sets {
		if learnsPinAliases(set) {
			servers := redirectServers(cfg, set)
			dohOnly = dohOnly && outsideDoHOnly(own, servers)
			for _, srv := range servers {
				add(srv)
			}
		}
	}
	if dohOnly && len(out) > 0 {
		return out
	}
	for _, ip := range netprobe.DefaultUDPServers[:min(pinAliasPublicServers, len(netprobe.DefaultUDPServers))] {
		add(dns.Server{DoHURL: "https://" + ip + "/dns-query", Mark: mark, Timeout: timeout})
	}
	return out
}
