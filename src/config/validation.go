package config

import (
	"crypto/tls"
	"encoding/pem"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/daniellavrushin/b4/engine"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/utils"
)

type ValidationField struct {
	Path    string         `json:"path"`
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Params  map[string]any `json:"params,omitempty"`
}

type ValidationError struct {
	Fields []ValidationField
}

func (e *ValidationError) Error() string {
	if e == nil || len(e.Fields) == 0 {
		return "validation failed"
	}
	parts := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		parts[i] = f.Path + ": " + f.Message
	}
	return strings.Join(parts, "; ")
}

type validator struct {
	fields []ValidationField
}

func (v *validator) add(path, code, message string, params map[string]any) {
	v.fields = append(v.fields, ValidationField{Path: path, Code: code, Message: message, Params: params})
}

func (v *validator) addf(path, code string, params map[string]any, format string, args ...any) {
	v.add(path, code, fmt.Sprintf(format, args...), params)
}

func (v *validator) hasErrors() bool {
	return len(v.fields) > 0
}

func (v *validator) result() error {
	if !v.hasErrors() {
		return nil
	}
	out := make([]ValidationField, len(v.fields))
	copy(out, v.fields)
	return &ValidationError{Fields: out}
}

func (c *Config) ValidateWebServerTLS() error {
	v := &validator{}
	checkTLSPair(v, "system.web_server", c.System.WebServer.TLSCert, c.System.WebServer.TLSKey)
	return v.result()
}

func (c *Config) ValidateTLSFiles() error {
	v := &validator{}
	checkTLSPair(v, "system.web_server", c.System.WebServer.TLSCert, c.System.WebServer.TLSKey)
	if c.System.MTProto.Enabled {
		wp := c.System.MTProto.WebProxy
		checkTLSPair(v, "system.mtproto.web_proxy", wp.TLSCert, wp.TLSKey)
	}
	return v.result()
}

func checkTLSPair(v *validator, prefix, certPath, keyPath string) {
	if (certPath != "") != (keyPath != "") {
		v.add(prefix+".tls_cert", "tls_pair_required", "both tls_cert and tls_key must be specified together", nil)
		return
	}
	if certPath == "" {
		return
	}
	if _, err := os.Stat(certPath); err != nil {
		v.addf(prefix+".tls_cert", "file_not_found", map[string]any{"path": certPath}, "TLS certificate file not found: %s", certPath)
		return
	}
	if _, err := os.Stat(keyPath); err != nil {
		v.addf(prefix+".tls_key", "file_not_found", map[string]any{"path": keyPath}, "TLS key file not found: %s", keyPath)
		return
	}
	if tlsKeyIsEncrypted(keyPath) {
		v.addf(prefix+".tls_key", "tls_key_encrypted", map[string]any{"path": keyPath}, "TLS key %s is passphrase-protected; an unencrypted PEM key is required", keyPath)
		return
	}
	if _, err := tls.LoadX509KeyPair(certPath, keyPath); err != nil {
		v.addf(prefix+".tls_cert", "tls_pair_unloadable", map[string]any{"error": err.Error()}, "TLS certificate/key pair does not load: %v", err)
	}
}

func tlsKeyIsEncrypted(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return false
		}
		if block.Type == "ENCRYPTED PRIVATE KEY" || strings.Contains(block.Headers["Proc-Type"], "ENCRYPTED") {
			return true
		}
	}
}

var (
	egressGatewayWarnMu   sync.Mutex
	egressGatewayWarned   = map[string]struct{}{}
	egressGatewayWarnSink = func(text string) { log.Warnf("%s", text) }
)

func warnEgressGatewayOnce(format string, a ...any) {
	text := fmt.Sprintf(format, a...)
	egressGatewayWarnMu.Lock()
	_, seen := egressGatewayWarned[text]
	if !seen {
		egressGatewayWarned[text] = struct{}{}
	}
	sink := egressGatewayWarnSink
	egressGatewayWarnMu.Unlock()
	if !seen {
		sink(text)
	}
}

func parseEgressGateway(raw, egressIface, egressIP string) (net.IP, string) {
	if strings.ContainsAny(raw, "[]") {
		return nil, "is written with brackets; enter the address without them"
	}
	if strings.Contains(raw, "/") {
		return nil, "carries a prefix length; enter the gateway's address alone"
	}
	host, zone, zoned := strings.Cut(raw, "%")
	ip := net.ParseIP(host)
	switch {
	case ip == nil:
		return nil, "is not an IP address"
	case zoned && !strings.Contains(host, ":"):
		return nil, "carries a zone, which only an IPv6 address can have"
	case zoned && zone != egressIface:
		return nil, fmt.Sprintf("names the zone %q, but the only zone it may name is the set's routing.egress_interface %q", zone, egressIface)
	case ip.IsUnspecified():
		return nil, "is the unspecified address, which cannot be a next hop"
	case ip.IsLoopback():
		return nil, "is a loopback address, which cannot be a next hop"
	case ip.IsMulticast():
		return nil, "is a multicast address, which cannot be a next hop"
	case ip.Equal(net.IPv4bcast):
		return nil, "is the broadcast address, which cannot be a next hop"
	case egressIP != "" && ip.Equal(net.ParseIP(egressIP)):
		return nil, "is the set's own routing.egress_ip; the gateway must be another device"
	}
	return ip, ""
}

func warnEgressGatewayFamilies(c *Config, set *SetConfig) {
	gw, egress := set.Routing.EgressGateway, set.Routing.EgressInterface
	if net.ParseIP(gw).To4() != nil {
		switch {
		case !c.Queue.IPv4Enabled:
			warnEgressGatewayOnce("Set '%s': routing.egress_gateway %q is IPv4 and is ignored while IPv4 support is off", set.Name, gw)
		case c.Queue.IPv6Enabled:
			warnEgressGatewayOnce("Set '%s': routing.egress_gateway %q is IPv4 and carries the set's IPv4 traffic only: the set's IPv6 traffic leaves through %s by that interface's own route, and IPv6 from devices on %s itself is not routed by the set", set.Name, gw, egress, egress)
		}
		return
	}
	switch {
	case !c.Queue.IPv6Enabled:
		warnEgressGatewayOnce("Set '%s': routing.egress_gateway %q is IPv6 and is ignored while IPv6 support is off", set.Name, gw)
	case c.Queue.IPv4Enabled:
		warnEgressGatewayOnce("Set '%s': routing.egress_gateway %q is IPv6 and carries the set's IPv6 traffic only: the set's IPv4 traffic leaves through %s by that interface's own route, and IPv4 from devices on %s itself is not routed by the set", set.Name, gw, egress, egress)
	}
}

func IsReservedRouteTable(t int) bool {
	return t >= 253 && t <= 255
}

type sharedTableRouteClash struct {
	names string
	table int
}

func findSharedTableRouteClashes(sets []*SetConfig) []sharedTableRouteClash {
	type route struct{ iface, gateway string }
	byTable := map[int]map[route][]string{}
	for _, set := range sets {
		if set == nil || !set.Enabled || !set.Routing.Enabled || set.Routing.Mode != RoutingModeInterface {
			continue
		}
		if set.Routing.FWMark == 0 || set.Routing.Table == 0 || set.Routing.EgressInterface == "" {
			continue
		}
		routes := byTable[set.Routing.Table]
		if routes == nil {
			routes = map[route][]string{}
			byTable[set.Routing.Table] = routes
		}
		r := route{set.Routing.EgressInterface, set.Routing.EgressGateway}
		routes[r] = append(routes[r], set.Name)
	}
	var out []sharedTableRouteClash
	for table, routes := range byTable {
		if len(routes) < 2 {
			continue
		}
		var names []string
		for _, ns := range routes {
			names = append(names, ns...)
		}
		sort.Strings(names)
		out = append(out, sharedTableRouteClash{names: strings.Join(names, ", "), table: table})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].table < out[j].table })
	return out
}

func (s *SetConfig) defaultEmptyModes() {
	d := &DefaultSetConfig
	for _, f := range []struct {
		value *string
		def   string
	}{
		{&s.TCP.Desync.Mode, d.TCP.Desync.Mode},
		{&s.TCP.Win.Mode, d.TCP.Win.Mode},
		{&s.TCP.Incoming.Mode, d.TCP.Incoming.Mode},
		{&s.TCP.Incoming.Strategy, d.TCP.Incoming.Strategy},
		{&s.Faking.SNIMutation.Mode, d.Faking.SNIMutation.Mode},
		{&s.Fragmentation.Strategy, d.Fragmentation.Strategy},
		{&s.UDP.FakingStrategy, d.UDP.FakingStrategy},
		{&s.Routing.BlockAction, d.Routing.BlockAction},
	} {
		if *f.value == "" {
			*f.value = f.def
		}
	}
}

const duckDNSSuffix = ".duckdns.org"

var duckDNSName = regexp.MustCompile(`^[a-z0-9-]{1,63}$`)

func (c *Config) checkDDNS(v *validator) {
	d := &c.System.DDNS
	d.Token = strings.TrimSpace(d.Token)
	d.Domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d.Domain)), duckDNSSuffix)
	if d.Provider == "" {
		d.Provider = DDNSProviderDuckDNS
	}
	if d.Provider != DDNSProviderDuckDNS {
		v.addf("system.ddns.provider", "invalid_enum", map[string]any{"value": d.Provider}, "unknown dynamic DNS provider %q", d.Provider)
	}
	if d.Domain != "" && !duckDNSName.MatchString(d.Domain) {
		v.addf("system.ddns.domain", "invalid_host", map[string]any{"value": d.Domain}, "the DuckDNS subdomain must be one name of letters, digits and hyphens (got %q)", d.Domain)
	}
}

func (c *Config) Validate() error {
	v := &validator{}
	for setIdx, set := range c.Sets {
		normalizeSourceIPs(v, setIdx, set)
	}
	c.System.WebServer.IsEnabled = c.System.WebServer.Port > 0 && c.System.WebServer.Port <= 65535
	c.releaseTelegramBridgeReservations()
	c.sanitizeTrustedDNSServer()

	if c.System.DNS.TrustedInterfaces == nil {
		c.System.DNS.TrustedInterfaces = []string{}
	}
	for _, name := range c.System.DNS.TrustedInterfaces {
		if !validDNSTrustedInterface(name) {
			v.addf("system.dns.trusted_interfaces", "invalid_dns_trusted_interface", map[string]any{"name": name}, "invalid trusted DNS interface %q", name)
		}
	}
	if !c.System.DNS.TCPDisabled && c.DNSTCPListenPort() == 53 && len(c.DNSTrustedInterfaces()) > 0 {
		v.add("system.dns.tcp_port", "dns_tcp_port_53_trusted", "the DNS over TCP listener port cannot be 53 while trusted DNS interfaces are selected", nil)
	}
	c.checkDDNS(v)
	c.checkPortCollisions(v)
	if v.hasErrors() {
		return v.result()
	}

	c.checkSocks5Sources(v)
	if v.hasErrors() {
		return v.result()
	}

	if _, err := ParseMemoryLimit(c.System.MemoryLimit); err != nil {
		v.addf("system.memory_limit", "invalid_value", map[string]any{"value": c.System.MemoryLimit}, "%v", err)
		return v.result()
	}

	if c.Queue.TCPConnBytesLimit < DefaultConfig.Queue.TCPConnBytesLimit {
		c.Queue.TCPConnBytesLimit = DefaultConfig.Queue.TCPConnBytesLimit
	} else if c.Queue.TCPConnBytesLimit > 100 {
		c.Queue.TCPConnBytesLimit = 100
	}
	if c.Queue.UDPConnBytesLimit < DefaultConfig.Queue.UDPConnBytesLimit {
		c.Queue.UDPConnBytesLimit = DefaultConfig.Queue.UDPConnBytesLimit
	} else if c.Queue.UDPConnBytesLimit > 30 {
		c.Queue.UDPConnBytesLimit = 30
	}

	if c.System.Geo.GeoSitePath != "" && !filepath.IsAbs(c.System.Geo.GeoSitePath) {
		v.addf("system.geo.sitedat_path", "must_be_absolute", map[string]any{"path": c.System.Geo.GeoSitePath}, "geosite path must be an absolute path (got: %q)", c.System.Geo.GeoSitePath)
		return v.result()
	}
	if c.System.Geo.GeoIpPath != "" && !filepath.IsAbs(c.System.Geo.GeoIpPath) {
		v.addf("system.geo.ipdat_path", "must_be_absolute", map[string]any{"path": c.System.Geo.GeoIpPath}, "geoip path must be an absolute path (got: %q)", c.System.Geo.GeoIpPath)
		return v.result()
	}

	if c.System.Logging.Directory != "" {
		if !filepath.IsAbs(c.System.Logging.Directory) {
			v.addf("system.logging.directory", "must_be_absolute", map[string]any{"path": c.System.Logging.Directory}, "log directory must be an absolute path (got: %q)", c.System.Logging.Directory)
			return v.result()
		}
		c.System.Logging.Directory = filepath.Clean(c.System.Logging.Directory)
	}

	if c.System.IPHealth.RetestIntervalSec <= 0 {
		c.System.IPHealth.RetestIntervalSec = DefaultIPHealthRetestSec
	}
	c.System.IPHealth.BanTTLSec = clampBanSec(c.System.IPHealth.BanTTLSec, DefaultIPBanTTLSec, MaxIPBanTTLSec)
	c.System.IPHealth.RepeatBanTTLSec = clampBanSec(c.System.IPHealth.RepeatBanTTLSec, DefaultIPRepeatBanTTLSec, MaxIPRepeatBanTTLSec)

	for setIdx, set := range c.Sets {
		set.Group = NormalizeSetGroup(set.Group)
		fakeLen := set.UDP.FakeLen
		set.NormalizeStrategy()
		if set.UDP.FakeLen != fakeLen {
			log.Warnf("Set '%s' sends a generated STUN fake payload: fake length %d adjusted to %d", set.Name, fakeLen, set.UDP.FakeLen)
		}
		ws := &set.TCP.WSSize
		if ws.Enabled {
			if ws.Window < 0 || ws.Window > MaxWSSizeWindow {
				v.addf(fmt.Sprintf("sets[%d].tcp.wssize.window", setIdx), "out_of_range",
					map[string]any{"set": set.Name, "value": ws.Window, "min": 0, "max": MaxWSSizeWindow},
					"set %q: tcp.wssize.window %d is outside 0-%d", set.Name, ws.Window, MaxWSSizeWindow)
				return v.result()
			}
			if ws.Scale < 0 || ws.Scale > MaxWSSizeScale {
				v.addf(fmt.Sprintf("sets[%d].tcp.wssize.scale", setIdx), "out_of_range",
					map[string]any{"set": set.Name, "value": ws.Scale, "min": 0, "max": MaxWSSizeScale},
					"set %q: tcp.wssize.scale %d is outside 0-%d", set.Name, ws.Scale, MaxWSSizeScale)
				return v.result()
			}
			if set.Enabled && (set.Routing.Enabled || set.TCP.Duplicate.Enabled) {
				v.addf(fmt.Sprintf("sets[%d].tcp.wssize", setIdx), "wssize_unsupported",
					map[string]any{"set": set.Name},
					"set %q: tcp.wssize does not work together with routing or packet duplication in the same set", set.Name)
				return v.result()
			}
			if set.Enabled && c.Queue.Mode == "tun" {
				warnEgressGatewayOnce("Set '%s': tcp.wssize is applied by the NFQUEUE engine only and does nothing while the engine is TUN", set.Name)
			}
		}
		ibd := &set.TCP.IPBlockDetect
		if ibd.Action == "" {
			ibd.Action = "block"
		}
		if ibd.Action != "block" && ibd.Action != "collect" {
			v.addf(fmt.Sprintf("sets[%d].tcp.ip_block_detect.action", setIdx), "invalid_enum", map[string]any{"value": ibd.Action}, "IP Block Detection action must be block or collect")
		}
		if ibd.Action == "collect" {
			if ibd.TimeoutMs == 0 {
				ibd.TimeoutMs = 3000
			}
			if ibd.TimeoutMs < 500 || ibd.TimeoutMs > 10000 {
				v.addf(fmt.Sprintf("sets[%d].tcp.ip_block_detect.timeout_ms", setIdx), "out_of_range", map[string]any{"value": ibd.TimeoutMs, "min": 500, "max": 10000}, "collection timeout must be between 500 and 10000 milliseconds")
			}
			if set.Enabled && ibd.Collects() && set.TCP.Desync.ClosesConntrackEntry() {
				warnEgressGatewayOnce("Set '%s': Collect detected IPs needs the connection's conntrack entry open at the Detection Timeout, and this set's desync fakes close it, so the set collects nothing", set.Name)
			}
		}
		if ibd.SynThreshold <= 0 {
			ibd.SynThreshold = DefaultIPBlockSynThreshold
		}
		if ibd.HealTTLSec <= 0 {
			ibd.HealTTLSec = DefaultIPBlockHealTTLSec
		}
		if set.Routing.Table < 0 {
			set.Routing.Table = 0
		}
		if IsReservedRouteTable(set.Routing.Table) {
			log.Warnf("Set '%s': routing.table %d is the kernel's default, main or local table, so b4 ignores the set's pinned routing.fwmark and routing.table and assigns both itself; 253, 254 and 255 are reserved", set.Name, set.Routing.Table)
			set.Routing.Table = 0
		}
		if set.Routing.IPTTLSeconds <= 0 {
			set.Routing.IPTTLSeconds = DefaultSetConfig.Routing.IPTTLSeconds
		}
		switch set.Routing.Mode {
		case "":
			set.Routing.Mode = RoutingModeInterface
		case RoutingModeProxy, RoutingModeInterface:
		case RoutingModeMTProtoWS:
			if set.Routing.Upstream.UDP {
				log.Warnf("Set '%s': routing mode 'mtproto-ws' carries TCP only; ignoring routing.upstream.udp (it would divert UDP to a port with no listener and drop it)", set.Name)
				set.Routing.Upstream.UDP = false
			}
		case RoutingModeBlock:
			set.Routing.BlockAction = NormalizeBlockAction(set.Routing.BlockAction)
		default:
			v.addf(fmt.Sprintf("sets[%d].routing.mode", setIdx), "invalid_routing_mode", map[string]any{"set": set.Name, "mode": set.Routing.Mode}, "set %q: unknown routing mode %q", set.Name, set.Routing.Mode)
			return v.result()
		}
		set.Routing.EgressInterface = sanitizeIfaceName(set.Routing.EgressInterface)
		for i, src := range set.Routing.SourceInterfaces {
			set.Routing.SourceInterfaces[i] = sanitizeIfaceName(src)
		}

		switch strings.ToLower(strings.TrimSpace(set.Routing.RouterTraffic)) {
		case "":
			set.Routing.RouterTraffic = RouterTrafficAuto
		case RouterTrafficAuto, RouterTrafficInclude, RouterTrafficExclude:
			set.Routing.RouterTraffic = strings.ToLower(strings.TrimSpace(set.Routing.RouterTraffic))
		default:
			v.addf(fmt.Sprintf("sets[%d].routing.router_traffic", setIdx), "invalid_router_traffic", map[string]any{"set": set.Name, "value": set.Routing.RouterTraffic}, "set %q: routing.router_traffic must be %q, %q or %q", set.Name, RouterTrafficAuto, RouterTrafficInclude, RouterTrafficExclude)
			return v.result()
		}

		if set.Routing.KillSwitch && set.Routing.Mode != RoutingModeInterface {
			log.Warnf("Set '%s': routing.kill_switch only applies to output-interface routing, where it holds the set's traffic when the interface goes away; routing mode %q has no interface to lose, so it is ignored", set.Name, set.Routing.Mode)
			set.Routing.KillSwitch = false
		}

		set.Routing.EgressIP = strings.TrimSpace(set.Routing.EgressIP)
		if set.Routing.EgressIP != "" {
			ip := net.ParseIP(set.Routing.EgressIP)
			switch {
			case ip == nil, ip.IsUnspecified(), ip.IsLoopback(), ip.IsMulticast():
				v.addf(fmt.Sprintf("sets[%d].routing.egress_ip", setIdx), "invalid_egress_ip", map[string]any{"set": set.Name, "ip": set.Routing.EgressIP}, "set %q: routing.egress_ip %q is not a usable source address", set.Name, set.Routing.EgressIP)
				return v.result()
			case set.Routing.Mode != RoutingModeInterface:
				log.Warnf("Set '%s': routing mode %q terminates the connection instead of forwarding it, so there is no packet whose source routing.egress_ip could rewrite; dropping it", set.Name, set.Routing.Mode)
				set.Routing.EgressIP = ""
			case set.Routing.EgressInterface == "":
				log.Warnf("Set '%s': routing.egress_ip is pinned to an output interface so a multi-WAN failover cannot carry the source onto another uplink, and no routing.egress_interface is set; dropping it", set.Name)
				set.Routing.EgressIP = ""
			default:
				set.Routing.EgressIP = ip.String()
			}
		}

		set.Routing.EgressGateway = strings.TrimSpace(set.Routing.EgressGateway)
		if set.Routing.EgressGateway != "" {
			ip, reason := parseEgressGateway(set.Routing.EgressGateway, set.Routing.EgressInterface, set.Routing.EgressIP)
			switch {
			case ip == nil:
				v.addf(fmt.Sprintf("sets[%d].routing.egress_gateway", setIdx), "invalid_egress_gateway", map[string]any{"set": set.Name, "ip": set.Routing.EgressGateway}, "set %q: routing.egress_gateway %q %s", set.Name, set.Routing.EgressGateway, reason)
				return v.result()
			case set.Routing.Mode != RoutingModeInterface:
				warnEgressGatewayOnce("Set '%s': routing mode %q never looks a default route up, so no packet reaches a gateway through it; dropping routing.egress_gateway", set.Name, set.Routing.Mode)
				set.Routing.EgressGateway = ""
			case set.Routing.EgressInterface == "":
				warnEgressGatewayOnce("Set '%s': routing.egress_gateway names the next hop on routing.egress_interface, and no routing.egress_interface is set; dropping it", set.Name)
				set.Routing.EgressGateway = ""
			default:
				set.Routing.EgressGateway = ip.String()
				if set.Enabled && set.Routing.Enabled {
					warnEgressGatewayFamilies(c, set)
				}
			}
		}
		if set.Routing.Enabled && set.Routing.Mode == RoutingModeProxy {
			if set.Routing.Upstream.Port < 1 || set.Routing.Upstream.Port > 65535 {
				v.addf(fmt.Sprintf("sets[%d].routing.upstream.port", setIdx), "out_of_range", map[string]any{"set": set.Name, "min": 1, "max": 65535}, "set %q: upstream proxy port must be 1-65535", set.Name)
				return v.result()
			}
			h := strings.ToLower(strings.TrimSpace(set.Routing.Upstream.Host))
			if h == "" {
				h = "127.0.0.1"
			}
			if c.System.Socks5.Enabled && set.Routing.Upstream.Port == c.System.Socks5.Port {
				if h == "127.0.0.1" || h == "::1" || h == "localhost" || h == "0.0.0.0" || h == "::" {
					v.addf(fmt.Sprintf("sets[%d].routing.upstream.port", setIdx), "socks5_loop", map[string]any{"set": set.Name}, "set %q: upstream proxy points to b4's own SOCKS5 server (loop)", set.Name)
					return v.result()
				}
			}
		}

		set.DNS.Pins = sanitizePins(set.DNS.Pins, func(domain, value string) {
			log.Warnf("Set '%s': DNS pin for %q ignores %q, which is not an IP address", set.Name, domain, value)
		})

		set.Discovery.URLs = utils.SanitizeProbeURLs(set.Discovery.URLs, func(raw string, err error) {
			log.Warnf("Set '%s': dropping discovery URL %q: %v", set.Name, raw, err)
		})

		if set.Discovery.Watchdog {
			if blocker := set.watchdogStructuralBlocker(); blocker != "" {
				log.Warnf("Set '%s': turning its watchdog off: %s", set.Name, WatchdogBlockerText(blocker))
				set.Discovery.Watchdog = false
			}
		}

		if set.DNS.Enabled && set.DNS.DoHURL != "" && !strings.HasPrefix(strings.ToLower(set.DNS.DoHURL), "https://") {
			v.addf(fmt.Sprintf("sets[%d].dns.doh_url", setIdx), "doh_url_must_be_https", map[string]any{"set": set.Name}, "set %q: DNS-over-HTTPS URL must start with https://", set.Name)
			return v.result()
		}

		if set.DNS.Enabled && !normalizeSetUpstreams(v, setIdx, set) {
			return v.result()
		}

		if len(set.Targets.ASNs) > 0 {
			if !normalizeSetASNs(v, setIdx, set) {
				return v.result()
			}
		}

		if set.TCP.Duplicate.Enabled {
			if len(set.Targets.IPs) == 0 && len(set.Targets.GeoIpCategories) == 0 && len(set.Targets.ASNs) == 0 && !set.Targets.UseCollectedIPs {
				log.Warnf("Set '%s' has duplication enabled but no IP targets configured", set.Name)
			}
		}

		if set.Targets.DomainOnly && set.Routing.Enabled &&
			(len(set.Targets.SNIDomains) > 0 || len(set.Targets.GeoSiteCategories) > 0) {
			log.Warnf("Set '%s' has both domain-only matching and routing enabled: the IPs behind its domains will not be routed (only explicitly listed IP targets are routed)", set.Name)
		}

		if set.TCP.ConnBytesLimit > c.Queue.TCPConnBytesLimit {
			set.TCP.ConnBytesLimit = c.Queue.TCPConnBytesLimit
		}
		if set.UDP.ConnBytesLimit > c.Queue.UDPConnBytesLimit {
			set.UDP.ConnBytesLimit = c.Queue.UDPConnBytesLimit
		}

		if len(set.Targets.GeoSiteCategories) > 0 && c.System.Geo.GeoSitePath == "" {
			v.add(fmt.Sprintf("sets[%d].targets.geosite_categories", setIdx), "geosite_path_missing", "geosite path must be configured to use geosite categories", nil)
			return v.result()
		}

		if len(set.Targets.GeoIpCategories) > 0 && c.System.Geo.GeoIpPath == "" {
			v.add(fmt.Sprintf("sets[%d].targets.geoip_categories", setIdx), "geoip_path_missing", "geoip path must be configured to use geoip categories", nil)
			return v.result()
		}

		if set.MSSClamp.Enabled {
			if set.MSSClamp.Size <= 0 {
				set.MSSClamp.Size = 88
			} else if set.MSSClamp.Size < 10 {
				set.MSSClamp.Size = 10
			}
			if set.MSSClamp.Size > 1460 {
				set.MSSClamp.Size = 1460
			}
			hasIPScope := len(set.Targets.IPs) > 0 || len(set.Targets.GeoIpCategories) > 0 || len(set.Targets.ASNs) > 0 || set.Targets.UseCollectedIPs
			hasMACScope := set.HasSourceIPs() || len(set.Targets.SourceDevices) > 0 && !set.Targets.SourceDevicesExclude
			if !hasIPScope && !hasMACScope {
				v.addf(fmt.Sprintf("sets[%d].mss_clamp", setIdx), "mss_clamp_scope_required",
					map[string]any{"set": set.Name},
					"set %q: MSS clamp requires IP, GeoIP, ASN, collected IP, or included source device targets (MSS is set on SYN, before SNI/GeoSite can match; excluded devices cannot scope it)", set.Name)
				return v.result()
			}
		}

		if dscp := &set.DSCP; dscp.Enabled && (dscp.Value < 0 || dscp.Value > MaxDSCPValue) {
			v.addf(fmt.Sprintf("sets[%d].dscp.value", setIdx), "out_of_range",
				map[string]any{"set": set.Name, "value": dscp.Value, "min": 0, "max": MaxDSCPValue},
				"set %q: DSCP value %d is outside 0-%d", set.Name, dscp.Value, MaxDSCPValue)
			return v.result()
		}
	}
	for _, clash := range findSharedTableRouteClashes(c.Sets) {
		warnEgressGatewayOnce("Sets %s share routing table %d with different routing.egress_interface or routing.egress_gateway values, so their default routes overwrite each other and the last written one wins for all of them; give each its own routing.table", clash.names, clash.table)
	}

	c.sanitizeEscalation()

	// Validate global MSS clamp
	if c.Queue.MSSClamp.Enabled {
		if c.Queue.MSSClamp.Size < 10 {
			c.Queue.MSSClamp.Size = 10
		}
		if c.Queue.MSSClamp.Size > 1460 {
			c.Queue.MSSClamp.Size = 1460
		}
	}

	for i := range c.Queue.Devices.Devices {
		d := &c.Queue.Devices.Devices[i]
		d.MAC = strings.ToUpper(strings.TrimSpace(d.MAC))
		if d.MSSClamp > 0 {
			if d.MSSClamp < 10 {
				d.MSSClamp = 10
			}
			if d.MSSClamp > 1460 {
				d.MSSClamp = 1460
			}
		}
	}

	if c.Queue.Threads < 1 {
		v.add("queue.threads", "out_of_range", "threads must be at least 1", nil)
		return v.result()
	}

	if c.Queue.Mode != "" && c.Queue.Mode != "nfqueue" && c.Queue.Mode != "tun" {
		v.add("queue.mode", "invalid", "queue mode must be 'nfqueue' or 'tun'", nil)
		return v.result()
	}

	if c.Queue.Mode == "tun" {
		const tunReservedMarkBits = uint(engine.TunSteerMark | engine.ClientMark | engine.ReinjectMarkBit)
		if m := c.MainInjectedMark(); m&tunReservedMarkBits != 0 {
			v.addf("queue.mark", "mark_conflict", map[string]any{"mark": fmt.Sprintf("0x%x", m)},
				"queue mark 0x%x overlaps reserved TUN mark bits (0x%x steer, 0x%x client, 0x%x reinject); choose a mark clear of those bits",
				m, uint(engine.TunSteerMark), uint(engine.ClientMark), uint(engine.ReinjectMarkBit))
			return v.result()
		}
		if t := c.Queue.TUN.RouteTable; t < 0 || IsReservedRouteTable(t) || int64(t) > math.MaxUint32 {
			log.Warnf("queue.tun.route_table %d is reserved or out of range, so TUN picks a free routing table instead; 253, 254 and 255 are the kernel's default, main and local tables", t)
			c.Queue.TUN.RouteTable = 0
		}
	} else if c.System.Tables.Masquerade.Enabled {
		if m := c.MainInjectedMark(); m&uint(engine.ClientMark) != 0 {
			v.addf("queue.mark", "mark_conflict", map[string]any{"mark": fmt.Sprintf("0x%x", m)},
				"queue mark 0x%x overlaps the reserved client mark bit (0x%x) used by NAT masquerade; choose a mark clear of that bit",
				m, uint(engine.ClientMark))
			return v.result()
		}
	} else if c.System.Tables.DSCP.Enabled || c.AnySetDSCP() {
		if m := c.MainInjectedMark(); m&uint(engine.ClientMark) != 0 {
			v.addf("queue.mark", "mark_conflict", map[string]any{"mark": fmt.Sprintf("0x%x", m)},
				"queue mark 0x%x overlaps the reserved client mark bit (0x%x) the DSCP stamp uses to leave b4's packets to LAN clients alone; choose a mark clear of that bit",
				m, uint(engine.ClientMark))
			return v.result()
		}
	}

	if dscp := &c.System.Tables.DSCP; dscp.Enabled && (dscp.Value < 0 || dscp.Value > MaxDSCPValue) {
		v.addf("system.tables.dscp.value", "out_of_range", map[string]any{"value": dscp.Value, "min": 0, "max": MaxDSCPValue},
			"DSCP value %d is outside 0-%d", dscp.Value, MaxDSCPValue)
		return v.result()
	}
	c.System.Tables.DSCP.Interfaces = cleanIfaceList(c.System.Tables.DSCP.Interfaces)

	if c.Queue.StartNum < 0 || c.Queue.StartNum > 65535 {
		v.add("queue.start_num", "out_of_range", "queue-num must be between 0 and 65535", nil)
		return v.result()
	}

	c.Queue.Mark = c.MainInjectedMark()
	if uint64(c.System.Checker.DiscoveryFlowMark) == uint64(c.Queue.Mark)+1 {
		c.System.Checker.DiscoveryFlowMark = 0
	}
	if uint64(c.System.Checker.DiscoveryInjectedMark) == uint64(c.Queue.Mark)+2 {
		c.System.Checker.DiscoveryInjectedMark = 0
	}

	maxMark := uint(^uint32(0))
	if c.Queue.Mark > maxMark {
		v.addf("queue.mark", "out_of_range", map[string]any{"mark": fmt.Sprintf("0x%x", c.Queue.Mark)}, "mark value 0x%x exceeds uint32 max", c.Queue.Mark)
		return v.result()
	}
	if c.Queue.Mark > maxMark-2 && (c.System.Checker.DiscoveryFlowMark == 0 || c.System.Checker.DiscoveryInjectedMark == 0) {
		v.addf("queue.mark", "out_of_range", map[string]any{"mark": fmt.Sprintf("0x%x", c.Queue.Mark)}, "mark value 0x%x is too high for auto-derived discovery marks", c.Queue.Mark)
		return v.result()
	}

	if c.QueueRouteBits() == TelegramBridgeMark {
		v.addf("queue.mark", "mark_conflict", map[string]any{"mark": fmt.Sprintf("0x%x", c.Queue.Mark)},
			"queue mark 0x%x has the Telegram bridge mark 0x%x as its bits under 0x%x, so every packet b4 injects would follow the bridge's rule; choose a mark with other bits there",
			c.Queue.Mark, TelegramBridgeMark, PerSetRouteMarkBits)
		return v.result()
	}

	if c.Queue.Mark != 0 && uint32(c.Queue.Mark)&^SelfDialRelayMark == 0 {
		v.addf("queue.mark", "mark_conflict", map[string]any{"mark": fmt.Sprintf("0x%x", c.Queue.Mark)},
			"mark value 0x%x is made only of the bits b4 puts on the connections it opens itself; sharing them would carry those connections past b4's own DPI bypass", c.Queue.Mark)
		return v.result()
	}

	if c.Queue.Mark != 0 && uint32(c.Queue.Mark)&^(PerSetRouteMarkBits|RouterOwnProxyMarkBit) == 0 {
		v.addf("queue.mark", "mark_conflict", map[string]any{"mark": fmt.Sprintf("0x%x", c.Queue.Mark)}, "mark value 0x%x conflicts with per-set mark bits {0-14, 17, 24}; bypass rule would catch TPROXY-redirected traffic. Use a value with at least one bit in {15-16, 18-23, 26-31} (default 0x8000 has bit 15)", c.Queue.Mark)
		return v.result()
	}

	flowMark := c.DiscoveryFlowMark()
	injectedMark := c.DiscoveryInjectedMark()

	if flowMark > maxMark || injectedMark > maxMark {
		v.add("queue.mark", "out_of_range", "discovery mark values exceed uint32 max", nil)
		return v.result()
	}
	for _, dm := range []struct {
		path string
		mark uint
	}{
		{"system.checker.discovery_flow_mark", flowMark},
		{"system.checker.discovery_injected_mark", injectedMark},
	} {
		if IsSelfDialSkipMark(uint32(dm.mark)) {
			v.addf(dm.path, "mark_conflict", map[string]any{"mark": fmt.Sprintf("0x%x", dm.mark)},
				"discovery mark 0x%x matches b4's own no-DPI dial mark 0x%x (modulo transit bits 0x%x), so Discovery would test nothing; choose a queue mark or discovery marks that do not match that pattern", dm.mark, SelfDialRelayMark, SelfDialSkipTransitBits)
			return v.result()
		}
	}
	if c.Queue.Mark == flowMark || c.Queue.Mark == injectedMark || flowMark == injectedMark {
		v.add("queue.mark", "mark_conflict", "queue marks must be unique: mark, discovery_flow_mark, discovery_injected_mark", nil)
		return v.result()
	}
	if c.Queue.Mode == "tun" {
		warnDiscoveryMarksWithTUNBits(flowMark, injectedMark)
	}
	warnDiscoveryMarksWithoutRouteBits(flowMark, injectedMark)
	if c.Queue.Mode != "tun" && !c.Queue.IsDiscovery {
		warnQueueMarkWithInjectedBit(c.Queue.Mark)
	}

	for setIdx, set := range c.Sets {
		if set.Id == "" {
			v.add(fmt.Sprintf("sets[%d].id", setIdx), "required", "each set must have a unique non-empty ID", nil)
			return v.result()
		}

		set.UDP.DPortFilter = utils.ValidatePorts(set.UDP.DPortFilter)
		set.TCP.DPortFilter = utils.ValidatePorts(set.TCP.DPortFilter)

		switch {
		case set.UDP.FakeLen < 0:
			v.addf(fmt.Sprintf("sets[%d].udp.fake_len", setIdx), "out_of_range",
				map[string]any{"set": set.Name, "value": set.UDP.FakeLen, "min": 0, "max": MaxUDPFakeLen},
				"set %q: udp.fake_len %d is outside 0-%d", set.Name, set.UDP.FakeLen, MaxUDPFakeLen)
			return v.result()
		case set.UDP.FakeLen > MaxUDPFakeLen:
			log.Warnf("Set '%s': UDP fake length %d adjusted to %d, the most one 1500-byte IPv4 packet carries", set.Name, set.UDP.FakeLen, MaxUDPFakeLen)
			set.UDP.FakeLen = MaxUDPFakeLen
		}

		if len(set.UDP.FilterL7) > 0 {
			if set.UDP.DPortFilter == "" {
				v.add(fmt.Sprintf("sets[%d].udp.dport_filter", setIdx), "required", "a set that selects UDP protocols must list the UDP ports it applies to", nil)
				return v.result()
			}
			if set.DeclaresDestinationTargets() {
				v.add(fmt.Sprintf("sets[%d].udp.filter_l7", setIdx), "conflict", "UDP protocol selection applies to sets without domain, IP, GeoSite, GeoIP, ASN or collected IP targets", nil)
				return v.result()
			}
			if set.TCP.DPortFilter != "" {
				v.add(fmt.Sprintf("sets[%d].tcp.dport_filter", setIdx), "conflict", "a set that selects UDP protocols takes no TCP port filter, as without targets the set would act on every TCP connection on those ports", map[string]any{"ports": set.TCP.DPortFilter})
				return v.result()
			}
			for _, class := range set.UDP.FilterL7 {
				if !slices.Contains(UDPL7Classes, class) {
					log.Warnf("Set '%s' selects unknown UDP protocol '%s'; this version matches no traffic for it", set.Name, class)
				}
			}
		}
	}

	c.LoadCapturePayloads()
	c.warnEmptyFakePayloadChoices()
	c.warnFakesLargerThanOnePacket()
	c.BuildTCPPortMap()
	c.BuildSetPortRanges()
	c.MarkEscalationTargets()
	c.validateWSReuse(v)

	return v.result()
}

var (
	fakePayloadWarnMu sync.Mutex
	fakePayloadWarned = map[string]struct{}{}
)

func warnFakePayloadOnce(format string, a ...any) {
	text := fmt.Sprintf(format, a...)
	fakePayloadWarnMu.Lock()
	_, seen := fakePayloadWarned[text]
	if !seen {
		fakePayloadWarned[text] = struct{}{}
	}
	fakePayloadWarnMu.Unlock()
	if !seen {
		log.Warnf("%s", text)
	}
}

func (c *Config) warnEmptyFakePayloadChoices() {
	for _, set := range c.Sets {
		if !set.Enabled || !set.SendsFake() {
			continue
		}
		switch {
		case set.Faking.SNIType == FakePayloadCapture && set.Faking.PayloadFile == "":
			warnFakePayloadOnce("Set '%s': the fake payload type is a payload file (faking.sni_type %d), but no file is chosen (faking.payload_file is empty), so the set's fakes carry the built-in google payload", set.Name, FakePayloadCapture)
		case set.Faking.SNIType == FakePayloadDomain && set.Faking.PayloadDomain == "":
			warnFakePayloadOnce("Set '%s': the fake payload type is generated from a domain (faking.sni_type %d), but no domain is given (faking.payload_domain is empty), so the set's fakes carry the built-in google payload", set.Name, FakePayloadDomain)
		}
	}
}

func (c *Config) warnFakesLargerThanOnePacket() {
	for _, set := range c.Sets {
		if !set.Enabled || !set.Faking.SNI || set.Faking.FakeLenMode == "match" {
			continue
		}
		var source string
		switch set.Faking.SNIType {
		case FakePayloadCapture:
			source = "file " + set.Faking.PayloadFile
		case FakePayloadCustom:
			source = "custom payload"
		default:
			continue
		}
		if n := len(set.Faking.PayloadData); n > MaxTCPFakeLenInOnePacket {
			warnFakePayloadOnce("Set '%s': the fake payload (%s) is %d bytes, more than the %d bytes one 1500-byte packet carries after its IP and TCP headers, so the fake will not fit one packet and a 1500-byte link refuses it; turn on Match Fake Size (faking.fake_len_mode match) or choose a smaller payload",
				set.Name, source, n, MaxTCPFakeLenInOnePacket)
		}
	}
}

var injectedBitWarnedMark atomic.Uint64

func warnQueueMarkWithInjectedBit(mark uint) {
	if mark&engine.InjectedMarkBit == 0 || injectedBitWarnedMark.Swap(uint64(mark)) == uint64(mark) {
		return
	}
	log.Warnf("queue.mark 0x%x has bit 0x%x, the bit b4 adds to the packets it sends into a client's connection, so b4 cannot tell those connections from its own: their SYN-ACKs and resets skip b4, and RST protection, RST escalation and TTL learning miss every connection b4 changed. Choose a queue mark without that bit", mark, uint(engine.InjectedMarkBit))
}

var tunBitsWarnedMarks atomic.Uint64

func warnDiscoveryMarksWithTUNBits(flow, injected uint) {
	const reserved = uint(engine.TunSteerMark | engine.ClientMark | engine.ReinjectMarkBit)
	key := uint64(flow)<<32 | uint64(injected)
	if (flow|injected)&reserved == 0 || tunBitsWarnedMarks.Swap(key) == key {
		return
	}
	log.Warnf("system.checker.discovery_flow_mark 0x%x or discovery_injected_mark 0x%x has bits of 0x%x, the marks the TUN engine reserves (0x%x steer, 0x%x client, 0x%x reinject), so under the TUN engine Discovery's probes or re-sends would go past its carrier, and every Discovery run and watchdog heal is refused. Choose Discovery marks without those bits",
		flow, injected, reserved, uint(engine.TunSteerMark), uint(engine.ClientMark), uint(engine.ReinjectMarkBit))
}

var routeBitsWarnedMarks atomic.Uint64

func warnDiscoveryMarksWithoutRouteBits(flow, injected uint) {
	const routeBits = uint(PerSetRouteMarkBits)
	key := uint64(flow)<<32 | uint64(injected)
	if (flow&routeBits != 0 && injected&routeBits != 0) || routeBitsWarnedMarks.Swap(key) == key {
		return
	}
	log.Warnf("system.checker.discovery_flow_mark 0x%x or discovery_injected_mark 0x%x has no bit under 0x%x, the bits that tell a routing set a packet is already taken, so a routing set that targets an address Discovery probes can re-mark Discovery's packets and send them along the set's route instead of the path under test. Choose Discovery marks with a bit under 0x%x",
		flow, injected, routeBits, routeBits)
}

func normalizeSetASNs(v *validator, setIdx int, set *SetConfig) bool {
	path := fmt.Sprintf("sets[%d].targets.asns", setIdx)
	clean := make([]string, 0, len(set.Targets.ASNs))
	seen := make(map[string]struct{}, len(set.Targets.ASNs))
	valid := true
	for _, raw := range set.Targets.ASNs {
		id, ok := NormalizeASN(raw)
		if !ok {
			v.addf(path, "asn_invalid", map[string]any{"set": set.Name, "value": raw},
				"set %q: %q is not a public AS number", set.Name, raw)
			valid = false
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		clean = append(clean, id)
	}
	if valid {
		set.Targets.ASNs = clean
	}
	return valid
}

func (c *Config) checkSocks5Sources(v *validator) {
	for _, entry := range c.System.Socks5.AllowedSources {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		p, err := ParseSourcePrefix(entry)
		if err != nil {
			v.addf("system.socks5.allowed_sources", "socks5_invalid_source",
				map[string]any{"value": strings.TrimSpace(entry)},
				"%q is not an IP address or CIDR range", strings.TrimSpace(entry))
			continue
		}
		if p.Bits() == 0 {
			v.addf("system.socks5.allowed_sources", "socks5_source_all",
				map[string]any{"value": strings.TrimSpace(entry)},
				"%q allows every source and disables the restriction; remove the entry instead", strings.TrimSpace(entry))
			continue
		}
		if p.Addr().IsUnspecified() {
			v.addf("system.socks5.allowed_sources", "socks5_source_unspecified",
				map[string]any{"value": strings.TrimSpace(entry)},
				"%q covers only the unspecified address, which no client connects from, so this entry allows nobody", strings.TrimSpace(entry))
		}
	}
}

func (c *Config) checkPortCollisions(v *validator) {
	type portRef struct {
		path string
		port int
	}
	portRangeParams := map[string]any{"min": 1, "max": 65535}
	var refs []portRef
	if c.System.WebServer.Port > 0 && c.System.WebServer.Port <= 65535 {
		refs = append(refs, portRef{"system.web_server.port", c.System.WebServer.Port})
	}
	if c.System.Socks5.Enabled {
		if c.System.Socks5.Port < 1 || c.System.Socks5.Port > 65535 {
			v.add("system.socks5.port", "out_of_range", "port must be between 1 and 65535", portRangeParams)
		} else {
			refs = append(refs, portRef{"system.socks5.port", c.System.Socks5.Port})
		}
	}
	if !c.System.DNS.TCPDisabled {
		if p := c.System.DNS.TCPPort; p != 0 && (p < 1 || p > 65535) {
			v.add("system.dns.tcp_port", "out_of_range", "port must be between 1 and 65535", portRangeParams)
		} else {
			refs = append(refs, portRef{"system.dns.tcp_port", c.DNSTCPListenPort()})
		}
	}
	if f := strings.TrimSpace(c.System.MTProto.WSFrontSNI); f != "" && !strings.EqualFold(f, "off") {
		if net.ParseIP(f) != nil || !strings.Contains(f, ".") || strings.ContainsAny(f, " :/[]") {
			v.addf("system.mtproto.ws_front_sni", "invalid_host",
				map[string]any{"value": f},
				"ws_front_sni must be a host name (got %q)", f)
		}
	}
	if h := strings.TrimSpace(c.System.MTProto.PublicHost); h != "" && !validPublicHost(h) {
		v.addf("system.mtproto.public_host", "invalid_host",
			map[string]any{"value": h},
			"public_host must be a host name or IP address without scheme, port or path (got %q)", h)
	}
	if p := c.System.MTProto.PublicPort; p != 0 && (p < 1 || p > 65535) {
		v.add("system.mtproto.public_port", "out_of_range", "port must be between 1 and 65535", portRangeParams)
	}
	if c.System.MTProto.Enabled {
		if c.System.MTProto.Port < 1 || c.System.MTProto.Port > 65535 {
			v.add("system.mtproto.port", "out_of_range", "port must be between 1 and 65535", portRangeParams)
		} else {
			refs = append(refs, portRef{"system.mtproto.port", c.System.MTProto.Port})
		}
		switch c.System.MTProto.UpstreamMode {
		case "", "tcp", "ws", "auto":
		default:
			v.addf("system.mtproto.upstream_mode", "invalid_value",
				map[string]any{"value": c.System.MTProto.UpstreamMode, "allowed": []string{"tcp", "ws", "auto"}},
				"upstream_mode must be one of tcp, ws, auto (got %q)", c.System.MTProto.UpstreamMode)
		}
		if h := c.System.MTProto.WSEndpointHost; h != "" {
			if strings.HasPrefix(h, "[") || (strings.Contains(h, ":") && net.ParseIP(h) == nil) {
				v.addf("system.mtproto.ws_endpoint_host", "invalid_host",
					map[string]any{"value": h},
					"ws_endpoint_host must be a host or IP without port (got %q)", h)
			}
		}
		if mc := c.System.MTProto.MaxConnections; mc < 0 || mc > 100000 {
			v.addf("system.mtproto.max_connections", "out_of_range",
				map[string]any{"value": mc, "min": 0, "max": 100000},
				"max_connections must be between 0 (default) and 100000 (got %d)", mc)
		}
		for i, sec := range c.System.MTProto.Secrets {
			if mn := sec.MaxNetworks; mn < 0 || mn > 1000 {
				v.addf(fmt.Sprintf("system.mtproto.secrets[%d].max_networks", i), "out_of_range",
					map[string]any{"value": mn, "min": 0, "max": 1000},
					"max_networks must be between 0 (unlimited) and 1000 (got %d)", mn)
			}
		}
		if wp := c.System.MTProto.WebProxy; wp.Enabled && wp.Port != 0 {
			if wp.Port < 1 || wp.Port > 65535 {
				v.add("system.mtproto.web_proxy.port", "out_of_range", "port must be between 1 and 65535", portRangeParams)
			} else {
				refs = append(refs, portRef{"system.mtproto.web_proxy.port", wp.Port})
			}
		}
		if ut := c.System.MTProto.TCPUserTimeoutSec; ut < -1 || ut > 86400 {
			v.addf("system.mtproto.tcp_user_timeout_sec", "out_of_range",
				map[string]any{"value": ut, "min": -1, "max": 86400},
				"tcp_user_timeout_sec must be -1 (disable), 0 (default 120), or up to 86400 (got %d)", ut)
		}
		if it := c.System.MTProto.IdleTimeoutSec; it < -1 || it > 86400 {
			v.addf("system.mtproto.idle_timeout_sec", "out_of_range",
				map[string]any{"value": it, "min": -1, "max": 86400},
				"idle_timeout_sec must be -1 (disable), 0 (default 300), or up to 86400 (got %d)", it)
		}
	}
	if bw := c.System.MTProto.BridgeWaitSec; bw < -1 || bw > 86400 {
		v.addf("system.mtproto.bridge_wait_sec", "out_of_range",
			map[string]any{"value": bw, "min": -1, "max": 86400},
			"bridge_wait_sec must be -1 (wait indefinitely), 0 (default 180), or up to 86400 (got %d)", bw)
	}
	for i := 0; i < len(refs); i++ {
		for j := i + 1; j < len(refs); j++ {
			if refs[i].port == refs[j].port {
				v.addf(refs[j].path, "port_in_use", map[string]any{"port": refs[j].port, "conflict": refs[i].path}, "port %d is already used by %s", refs[j].port, refs[i].path)
			}
		}
	}
}

const (
	WatchdogBlockedDisabled = "set_disabled"
	WatchdogBlockedRouted   = "routed_set"
	WatchdogBlockedNoURLs   = "no_urls"
	WatchdogBlockedDevices  = "device_scoped"
	WatchdogBlockedIPOnly   = "ip_only"
)

func (s *SetConfig) WatchdogBlocker() string {
	if s == nil {
		return WatchdogBlockedDisabled
	}
	if blocker := s.watchdogStructuralBlocker(); blocker != "" {
		return blocker
	}
	switch {
	case !s.Enabled:
		return WatchdogBlockedDisabled
	case len(s.Discovery.URLs) == 0:
		return WatchdogBlockedNoURLs
	case len(s.Targets.SNIDomains) == 0 && len(s.Targets.GeoSiteCategories) == 0:
		return WatchdogBlockedIPOnly
	}
	return ""
}

func (s *SetConfig) watchdogStructuralBlocker() string {
	switch {
	case s.Routing.Enabled:
		return WatchdogBlockedRouted
	case s.HasSourceIPs() || len(s.Targets.SourceDevices) > 0 && !s.Targets.SourceDevicesExclude:
		return WatchdogBlockedDevices
	}
	return ""
}

func (s *SetConfig) WatchdogActive() bool {
	return s != nil && s.Discovery.Watchdog && s.WatchdogBlocker() == ""
}

func WatchdogBlockerText(blocker string) string {
	switch blocker {
	case WatchdogBlockedDisabled:
		return "the set is disabled"
	case WatchdogBlockedRouted:
		return "the set routes its traffic, so the direct path the watchdog heals is not the one it uses"
	case WatchdogBlockedNoURLs:
		return "the set has no discovery URLs to check"
	case WatchdogBlockedDevices:
		return "the set is limited to source devices or IP addresses, so the router cannot check it on behalf of those clients"
	case WatchdogBlockedIPOnly:
		return "the set lists no domains or geosite categories, only IP addresses, GeoIP categories or ASNs, and the watchdog confirms which set handles a URL by its host name, so it can never confirm this one"
	}
	return blocker
}

func validPublicHost(h string) bool {
	if net.ParseIP(h) != nil {
		return true
	}
	if len(h) > 253 || strings.HasPrefix(h, ".") || strings.HasSuffix(h, ".") || strings.Contains(h, "..") {
		return false
	}
	for label := range strings.SplitSeq(h, ".") {
		if len(label) > 63 {
			return false
		}
	}
	for _, r := range h {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '.', r == '_':
		default:
			return false
		}
	}
	return true
}
