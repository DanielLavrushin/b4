package nfq

import (
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/log"
)

var RoutingHandleDNSFunc func(cfg *config.Config, set *config.SetConfig, ips []net.IP)

var RoutingLearnIPFunc func(cfg *config.Config, set *config.SetConfig, ip net.IP)

var RoutingLearnHostFunc func(cfg *config.Config, set *config.SetConfig, host string)

var RoutingHandleDNSAsyncFunc func(cfg *config.Config, set *config.SetConfig, ips []net.IP)

var RoutingHandleDNSAwaitFunc func(cfg *config.Config, set *config.SetConfig, ips []net.IP) []<-chan struct{}

var RoutingLearnIPAsyncFunc func(cfg *config.Config, set *config.SetConfig, ip net.IP)

var RoutingLearnHostAsyncFunc func(cfg *config.Config, set *config.SetConfig, host string)

var DNSNames *dns.NameCache

const dnsNameQueryTTL = 30 * time.Second

var dnsNameQueries sync.Map

func observeDNSNames(client net.IP, name string, ips []net.IP) {
	DNSNames.Observe(client, name, ips)
}

func noteDNSNameQuery(key string) {
	startDNSRouteCleanup()
	dnsNameQueries.Store(key, time.Now().Add(dnsNameQueryTTL))
}

func consumeDNSNameQuery(key string) bool {
	v, ok := dnsNameQueries.LoadAndDelete(key)
	if !ok {
		return false
	}
	expires, ok := v.(time.Time)
	return ok && time.Now().Before(expires)
}

func routingHandleDNSAsync(cfg *config.Config, set *config.SetConfig, ips []net.IP) {
	if RoutingHandleDNSAsyncFunc != nil {
		RoutingHandleDNSAsyncFunc(cfg, set, ips)
		return
	}
	if RoutingHandleDNSFunc != nil {
		RoutingHandleDNSFunc(cfg, set, ips)
	}
}

func routingHandleDNSAwait(cfg *config.Config, set *config.SetConfig, ips []net.IP) []<-chan struct{} {
	if RoutingHandleDNSAwaitFunc != nil {
		return RoutingHandleDNSAwaitFunc(cfg, set, ips)
	}
	routingHandleDNSAsync(cfg, set, ips)
	return nil
}

func routingHandleDNSAvailable() bool {
	return RoutingHandleDNSAwaitFunc != nil || RoutingHandleDNSAsyncFunc != nil || RoutingHandleDNSFunc != nil
}

func registerEscalatedRoute(cfg *config.Config, escSet *config.SetConfig, ips []net.IP) {
	if cfg == nil || escSet == nil || len(ips) == 0 || escSet.Targets.DomainOnly || cfg.Queue.IsDiscovery {
		return
	}
	dscpLearnAsync(cfg, escSet, ips, false)
	if !escSet.Routing.Enabled || config.RoutingIsBlock(escSet.Routing.Mode) || !routingHandleDNSAvailable() {
		return
	}
	log.Tracef("registerEscalatedRoute: adding %d address(es) to %s ipset (mode=%s)", len(ips), escSet.Name, escSet.Routing.Mode)
	routingHandleDNSAsync(cfg, escSet, ips)
}

func registerLearnedRoute(cfg *config.Config, set *config.SetConfig, dst net.IP, host string) {
	if cfg == nil || set == nil || dst == nil || set.Targets.DomainOnly || cfg.Queue.IsDiscovery {
		return
	}
	if set.DSCP.Enabled {
		dscpLearnAsync(cfg, set, []net.IP{dst}, true)
	}
	if !set.Routing.Enabled {
		return
	}
	if RoutingLearnIPAsyncFunc != nil {
		RoutingLearnIPAsyncFunc(cfg, set, dst)
	} else if RoutingLearnIPFunc != nil {
		RoutingLearnIPFunc(cfg, set, dst)
	}
	if host != "" {
		if RoutingLearnHostAsyncFunc != nil {
			RoutingLearnHostAsyncFunc(cfg, set, host)
		} else if RoutingLearnHostFunc != nil {
			RoutingLearnHostFunc(cfg, set, host)
		}
	}
}

type pendingDNSRoute struct {
	setID   string
	expires time.Time
	lookups int
}

var (
	dnsRoutePending   sync.Map
	dnsRouteCleanMu   sync.Mutex
	dnsRouteCleanStop chan struct{}
	dnsSharedRouteMu  sync.Mutex
)

func dnsRouteKeyRequest(
	ipVersion byte,
	clientIP net.IP,
	clientPort uint16,
	dnsServerIP net.IP,
	dnsServerPort uint16,
	txid uint16,
	domain string,
) string {
	return fmt.Sprintf(
		"%d|%s|%d|%s|%d|%d|%s",
		ipVersion,
		clientIP.String(),
		clientPort,
		dnsServerIP.String(),
		dnsServerPort,
		txid,
		domain,
	)
}

func dnsRouteKeyResponse(
	ipVersion byte,
	clientIP net.IP,
	clientPort uint16,
	dnsServerIP net.IP,
	dnsServerPort uint16,
	txid uint16,
	domain string,
) string {
	return dnsRouteKeyRequest(ipVersion, clientIP, clientPort, dnsServerIP, dnsServerPort, txid, domain)
}

func dnsPendingRouteKey(ipVersion byte, dnsServerIP net.IP, dnsServerPort uint16, txid uint16, domain string) string {
	return fmt.Sprintf("%d|%s|%d|%d|%s", ipVersion, dnsServerIP.String(), dnsServerPort, txid, domain)
}

func startDNSRouteCleanup() {
	dnsRouteCleanMu.Lock()
	defer dnsRouteCleanMu.Unlock()
	if dnsRouteCleanStop != nil {
		return
	}
	stopCh := make(chan struct{})
	dnsRouteCleanStop = stopCh
	go func(ch <-chan struct{}) {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				cleanupDNSPendingRoutes(time.Now())
			case <-ch:
				return
			}
		}
	}(stopCh)
}

func stopDNSRouteCleanup() {
	dnsRouteCleanMu.Lock()
	defer dnsRouteCleanMu.Unlock()
	if dnsRouteCleanStop != nil {
		close(dnsRouteCleanStop)
		dnsRouteCleanStop = nil
	}
}

func ShutdownDNSRouteRuntime() {
	stopDNSRouteCleanup()
}

func storeDNSPendingRoute(key string, setID string) {
	startDNSRouteCleanup()
	dnsRoutePending.Store(key, pendingDNSRoute{setID: setID, expires: time.Now().Add(2 * time.Minute)})
}

func consumeDNSPendingRoute(key string) (string, bool) {
	v, ok := dnsRoutePending.LoadAndDelete(key)
	if !ok {
		return "", false
	}
	r, ok2 := v.(pendingDNSRoute)
	if !ok2 {
		return "", false
	}
	if time.Now().After(r.expires) {
		return "", false
	}
	return r.setID, true
}

func storeDNSSharedRoute(key string, setID string) {
	startDNSRouteCleanup()
	dnsSharedRouteMu.Lock()
	defer dnsSharedRouteMu.Unlock()
	r := pendingDNSRoute{setID: setID, expires: time.Now().Add(2 * time.Minute), lookups: 1}
	if v, ok := dnsRoutePending.Load(key); ok {
		if prev, ok := v.(pendingDNSRoute); ok && time.Now().Before(prev.expires) {
			r.lookups += prev.lookups
		}
	}
	dnsRoutePending.Store(key, r)
}

func consumeDNSSharedRoute(key string) (string, bool) {
	dnsSharedRouteMu.Lock()
	defer dnsSharedRouteMu.Unlock()
	v, ok := dnsRoutePending.LoadAndDelete(key)
	r, isRoute := v.(pendingDNSRoute)
	if !ok || !isRoute || time.Now().After(r.expires) {
		return "", false
	}
	if r.lookups > 1 {
		r.lookups--
		dnsRoutePending.Store(key, r)
	}
	return r.setID, true
}

func cleanupDNSPendingRoutes(now time.Time) int {
	removed := 0
	dnsNameQueries.Range(func(key, value any) bool {
		if expires, ok := value.(time.Time); !ok || now.After(expires) {
			dnsNameQueries.Delete(key)
		}
		return true
	})
	dnsRoutePending.Range(func(key, value any) bool {
		r, ok := value.(pendingDNSRoute)
		if !ok {
			dnsRoutePending.Delete(key)
			removed++
			return true
		}
		if now.After(r.expires) {
			dnsRoutePending.Delete(key)
			removed++
		}
		return true
	})

	if removed > 0 {
		log.Tracef("cleanupDNSPendingRoutes: removed %d expired entries", removed)
	}
	return removed
}
