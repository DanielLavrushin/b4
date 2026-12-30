package discovery

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"

	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/netprobe"
	"github.com/daniellavrushin/b4/utils"
)

// collectTargetIPs returns deduplicated IPs from DNS discovery results, limited to maxIPs.
func (ds *DiscoverySuite) collectTargetIPs(domain string, maxIPs int) []string {
	dnsResult := ds.dnsResults[domain]
	if dnsResult == nil {
		return nil
	}
	if dnsResult.Pinned && len(dnsResult.AlternativeIPs) > 0 {
		ips := dnsResult.AlternativeIPs
		if maxIPs > 0 && len(ips) > maxIPs {
			ips = ips[:maxIPs]
		}
		return append([]string(nil), ips...)
	}
	if len(dnsResult.AlternativeIPs) > 0 && dnsResult.TransportBlocked {
		var ips []string
		for _, ip := range dnsResult.AlternativeIPs {
			if !refusedProbeIP(ip) {
				ips = append(ips, ip)
			}
		}
		return ips
	}

	seen := make(map[string]bool)
	for _, ip := range dnsResult.GatewayIPs {
		seen[ip] = true
	}
	for _, list := range [][]string{dnsResult.AlternativeIPs, dnsResult.ExpectedIPs} {
		for _, ip := range list {
			if refusedProbeIP(ip) {
				seen[ip] = true
			}
		}
	}
	for _, probe := range dnsResult.ProbeResults {
		if refusedProbeIP(probe.ResolvedIP) {
			seen[probe.ResolvedIP] = true
		}
	}
	var ips []string
	for _, ip := range dnsResult.AlternativeIPs {
		if !seen[ip] {
			seen[ip] = true
			ips = append(ips, ip)
		}
	}
	for _, ip := range dnsResult.ExpectedIPs {
		if !seen[ip] {
			seen[ip] = true
			ips = append(ips, ip)
		}
	}
	for _, probe := range dnsResult.ProbeResults {
		if probe.ResolvedIP != "" && !seen[probe.ResolvedIP] {
			seen[probe.ResolvedIP] = true
			ips = append(ips, probe.ResolvedIP)
		}
	}
	if maxIPs > 0 && len(ips) > maxIPs+len(dnsResult.AlternativeIPs) {
		ips = ips[:maxIPs+len(dnsResult.AlternativeIPs)]
	}
	return ips
}

func (ds *DiscoverySuite) fetchForDomain(di DomainInput, timeout time.Duration) CheckResult {
	if dnsResult := ds.dnsResults[di.Domain]; dnsResult.gatewayIntercepted() {
		return CheckResult{
			Domain: di.Domain,
			Status: CheckStatusFailed,
			Error:  "TCP to every known address is answered by the first hop, not tried",
		}
	}
	if ds.unresolved(di.Domain) {
		return CheckResult{
			Domain:  di.Domain,
			Status:  CheckStatusFailed,
			Error:   "the name does not resolve, not tried",
			untried: true,
		}
	}
	if ds.badLink(di.Domain) {
		return CheckResult{
			Domain:  di.Domain,
			Status:  CheckStatusFailed,
			Error:   "the link answers an HTTP error without any strategy, not tried",
			untried: true,
		}
	}
	// Use IPs already collected during DNS discovery — no fresh DNS lookups.
	// Fresh lookups are slow (poisoned DNS can timeout) and redundant since
	// DNS discovery already gathered all valid IPs from DoH + system resolver.
	// Limit to 2 IPs to avoid slow sequential fallback.
	allIPs := ds.collectTargetIPs(di.Domain, 2)

	geoip, geosite := GetCDNCategories(di.Domain)
	if len(geoip) > 0 || len(geosite) > 0 {
		// CDN domains are matched by geoip/geosite in a real config, but the
		// validation fetch still needs a resolvable IP. Pin the IP discovered
		// during the DNS phase; only fall back to system DNS when none exist
		// (otherwise a poisoned system resolver fails every preset).
		ip := ""
		if len(allIPs) > 0 {
			ip = allIPs[0]
		}
		return ds.fetchUsingIPForDomain(di, timeout, ip)
	}

	var last CheckResult
	for i, ip := range allIPs {
		last = ds.fetchUsingIPForDomain(di, timeout, ip)
		last.triedIPs = allIPs[:i]
		if last.Status == CheckStatusComplete {
			log.Tracef("Success with IP %s for %s", ip, di.Domain)
			return last
		}
		log.Tracef("IP %s failed for %s, trying next", ip, di.Domain)
	}

	if len(allIPs) > 0 {
		last.Status = CheckStatusFailed
		last.Error = fmt.Sprintf("all %d IPs failed: %s", len(allIPs), last.Error)
		return last
	}

	return ds.fetchUsingIPForDomain(di, timeout, "")
}

const smallHelloTries = 2

func (ds *DiscoverySuite) fetchThrough(presetName string, di DomainInput, timeout time.Duration) CheckResult {
	result := ds.fetchForDomain(di, timeout)
	if result.Status != CheckStatusComplete || plainFixName(presetName) || ds.tlsVersion == "tls12" || (result.firstTLS == nil && !result.finalHTTPS) {
		return result
	}

	small := di
	small.smallHello = true
	var again CheckResult
	for range smallHelloTries {
		again = ds.fetchUsingIPForDomain(small, timeout, result.dialedIP)
		if again.Status == CheckStatusComplete {
			return result
		}
	}
	again.UsedIP = result.UsedIP
	again.carryAddresses(result)
	if ds.ctx.Err() == nil {
		again.Error = "loads with a long ClientHello, not with a short one: " + again.Error
	}
	return again
}

func (ds *DiscoverySuite) dialNetwork() string {
	if ds.carrier {
		return "tcp4"
	}
	switch ds.ipVersion {
	case "ipv4":
		return "tcp4"
	case "ipv6":
		return "tcp6"
	}
	if ds.cfg == nil || !ds.cfg.Queue.IPv4Enabled && !ds.cfg.Queue.IPv6Enabled {
		return ""
	}
	return ds.cfg.HandledNetwork()
}

func (ds *DiscoverySuite) lookupNetwork() string {
	return "ip" + strings.TrimPrefix(ds.dialNetwork(), "tcp")
}

// dialContext builds the probe dialer: it forces the address family from
// dialNetwork and pins pinnedIP when DNS discovery already resolved one.
func (ds *DiscoverySuite) dialContext(timeout time.Duration, pinnedHost, pinnedIP string) func(context.Context, string, string) (net.Conn, error) {
	baseDialer := probeDialer(int(ds.flowMark), timeout/2, timeout)
	baseDialer.Resolver = probeResolver(int(ds.flowMark), timeout/2)
	forcedNet := ds.dialNetwork()

	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if forcedNet != "" {
			network = forcedNet
		}
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			host, port = addr, "443"
		}
		if port == "" {
			port = "443"
		}
		if pinnedIP != "" && strings.EqualFold(host, pinnedHost) {
			directAddr := net.JoinHostPort(pinnedIP, port)
			log.Tracef("DNS bypass: connecting to %s instead of %s", directAddr, addr)
			return baseDialer.DialContext(ctx, network, directAddr)
		}
		return baseDialer.DialContext(ctx, network, addr)
	}
}

func (ds *DiscoverySuite) tlsConfig() *tls.Config {
	cfg := &tls.Config{
		InsecureSkipVerify: true,
		NextProtos:         []string{"h2", "http/1.1"},
	}
	switch ds.tlsVersion {
	case "tls12":
		cfg.MinVersion = tls.VersionTLS12
		cfg.MaxVersion = tls.VersionTLS12
	case "tls13":
		cfg.MinVersion = tls.VersionTLS13
		cfg.MaxVersion = tls.VersionTLS13
	}
	return cfg
}

const probeStallTimeout = 2 * time.Second

var probeRefusesAddr = utils.IsReservedAddr

var probeResolver = func(mark int, timeout time.Duration) *net.Resolver {
	return netprobe.MarkedResolver(mark, timeout)
}

func refusedProbeIP(ip string) bool {
	if probeRefusesAddr == nil {
		return false
	}
	addr, err := netip.ParseAddr(ip)
	return err == nil && probeRefusesAddr(addr)
}

func probeDialer(mark int, timeout, keepAlive time.Duration) *net.Dialer {
	return netprobe.RefuseAddrs(netprobe.Dialer(mark, timeout, keepAlive), probeRefusesAddr)
}

func lookupFailureOf(err error) nameLookup {
	var dnsErr *net.DNSError
	switch {
	case !errors.As(err, &dnsErr), errors.Is(err, context.Canceled):
		return lookupOK
	case dnsErr.IsNotFound:
		return lookupNotFound
	}
	return lookupFailed
}

func lookupHostOf(err error) string {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return dnsErr.Name
	}
	return ""
}

type blockPageRedirect struct {
	target string
}

func (e *blockPageRedirect) Error() string {
	return "ISP block page (redirect to " + e.target + ")"
}

type progressConn struct {
	net.Conn
	onRead func()
}

func (c *progressConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.onRead()
	}
	return n, err
}

func (ds *DiscoverySuite) fetchUsingIPForDomain(di DomainInput, timeout time.Duration, ip string) CheckResult {
	result := CheckResult{
		Domain:    di.Domain,
		Status:    CheckStatusRunning,
		Timestamp: time.Now(),
		UsedIP:    ip,
	}

	ctx, cancel := ds.fetchContext(timeout)
	defer cancel()
	reqCtx, abort := context.WithCancel(ctx)
	defer abort()
	reqCtx = httptrace.WithClientTrace(reqCtx, &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		if result.dialedIP == "" {
			result.dialedIP, _, _ = net.SplitHostPort(info.Conn.RemoteAddr().String())
		}
	}})

	transport := &http.Transport{
		TLSClientConfig:       ds.tlsConfig(),
		ResponseHeaderTimeout: timeout,
		IdleConnTimeout:       timeout,
		ForceAttemptHTTP2:     true,
	}
	if di.smallHello {
		transport.TLSClientConfig.CurvePreferences = []tls.CurveID{tls.X25519, tls.CurveP256, tls.CurveP384, tls.CurveP521}
	}
	defer transport.CloseIdleConnections()

	var armed atomic.Bool
	var stalled atomic.Bool
	stall := time.AfterFunc(probeStallTimeout, func() {
		stalled.Store(true)
		abort()
	})
	stall.Stop()
	defer func() {
		armed.Store(false)
		stall.Stop()
	}()
	dial := ds.dialContext(timeout, di.Domain, ip)
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &progressConn{Conn: conn, onRead: func() {
			if armed.Load() {
				stall.Reset(probeStallTimeout)
			}
		}}, nil
	}
	if _, ech := ds.echFor(di.Domain); ech && !di.plainTLS {
		transport.DialTLSContext = ds.echDialTLS(transport.DialContext, transport.TLSClientConfig)
	}

	redirected := false
	client := &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) == 1 {
				redirected = true
				if req.Response != nil {
					result.firstTLS = req.Response.TLS
				}
			}
			if len(via) > 0 && netprobe.IsBlockPageRedirectFrom(via[len(via)-1].URL, req.URL) {
				return &blockPageRedirect{target: req.URL.String()}
			}
			if len(via) >= maxProbeRedirects {
				return fmt.Errorf("stopped after %d redirects", len(via))
			}
			result.FinalHost = req.URL.Hostname()
			return nil
		},
	}

	req, err := http.NewRequestWithContext(reqCtx, "GET", di.CheckURL, nil)
	if err != nil {
		result.Status = CheckStatusFailed
		result.Error = err.Error()
		return result
	}

	req.Header.Set("User-Agent", netprobe.ProbeUserAgent)

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		result.Status = CheckStatusFailed
		var blocked *blockPageRedirect
		var reserved *netprobe.ReservedAddrError
		switch {
		case errors.As(err, &blocked):
			result.Error = blocked.Error()
		case errors.As(err, &reserved):
			result.Error = reserved.Error()
		default:
			_, detail := netprobe.ClassifyTLSError(err)
			result.Error = detail
		}
		if result.FinalHost == "" {
			result.lookup = lookupFailureOf(err)
			result.lookupHost = lookupHostOf(err)
		}
		result.Duration = time.Since(start)
		return result
	}
	defer resp.Body.Close()

	result.StatusCode = resp.StatusCode
	result.ContentSize = resp.ContentLength
	result.finalHTTPS = resp.TLS != nil
	if !redirected {
		result.firstTLS = resp.TLS
	}

	// A malformed request is our own doing: the strategy under test corrupted the stream
	// before the origin parsed it, so the fetch is not evidence that the strategy works.
	if resp.StatusCode == http.StatusBadRequest {
		result.Status = CheckStatusFailed
		result.Error = "server answered HTTP 400, the strategy corrupted the request"
		result.Duration = time.Since(start)
		return result
	}

	// Check for ISP block page indicators before reading body.
	if resp.StatusCode == 451 {
		result.Status = CheckStatusFailed
		result.Error = "ISP block page (HTTP 451)"
		result.Duration = time.Since(start)
		return result
	}
	if resp.StatusCode >= 500 {
		result.Status = CheckStatusFailed
		result.Error = fmt.Sprintf("server answered HTTP %d", resp.StatusCode)
		result.Duration = time.Since(start)
		return result
	}

	buf := make([]byte, 16*1024)
	tailBuf := make([]byte, 0, 64)     // rolling tail for </body></html> detection
	headBuf := make([]byte, 0, 4*1024) // first 4KB for ISP block page detection
	var bytesRead int64

	maxRead := int64(100 * 1024)
	if result.ContentSize > 0 && result.ContentSize < maxRead {
		maxRead = result.ContentSize
	}

	for bytesRead < maxRead {
		select {
		case <-ctx.Done():
			goto evaluate
		default:
		}

		n, err := resp.Body.Read(buf)
		if n > 0 {
			if !armed.Swap(true) {
				stall.Reset(probeStallTimeout)
			}
			bytesRead += int64(n)
			if len(headBuf) < 4*1024 {
				headBuf = append(headBuf, buf[:n]...)
				if len(headBuf) > 4*1024 {
					headBuf = headBuf[:4*1024]
				}
			}
			tailBuf = append(tailBuf, buf[:n]...)
			if len(tailBuf) > 64 {
				tailBuf = tailBuf[len(tailBuf)-64:]
			}
		}

		if err == io.EOF {
			break
		}
		if err != nil {
			result.Status = CheckStatusFailed
			if stalled.Load() {
				result.Error = fmt.Sprintf("stalled after %d bytes", bytesRead)
			} else {
				result.Error = fmt.Sprintf("read error after %d bytes: %v", bytesRead, err)
			}
			result.Duration = time.Since(start)
			result.BytesRead = bytesRead
			return result
		}
	}

evaluate:
	duration := time.Since(start)
	result.Duration = duration
	result.BytesRead = bytesRead

	if duration.Seconds() > 0 {
		result.Speed = float64(bytesRead) / duration.Seconds()
	}

	// Check for ISP block page in response body before marking as success.
	if blockErr := netprobe.DetectBlockPageBody(headBuf); blockErr != "" {
		result.Status = CheckStatusFailed
		result.Error = blockErr
		return result
	}

	if len(tailBuf) > 0 {
		tailLower := bytes.ToLower(tailBuf)
		if bytes.Contains(tailLower, []byte("</body>")) && bytes.Contains(tailLower, []byte("</html>")) {
			result.Status = CheckStatusComplete
			return result
		}
	}

	if result.ContentSize > 0 {
		expectedBytes := result.ContentSize
		if expectedBytes > 100*1024 {
			expectedBytes = 100 * 1024
		}

		if bytesRead < expectedBytes*9/10 {
			result.Status = CheckStatusFailed
			result.Error = fmt.Sprintf("truncated: %d/%d bytes (%.0f%%)",
				bytesRead, expectedBytes, float64(bytesRead)*100/float64(expectedBytes))
			return result
		}
	}

	if bytesRead < minSuccessBytes {
		result.Status = CheckStatusFailed
		result.Error = fmt.Sprintf("insufficient data: %d bytes", bytesRead)
		return result
	}

	result.Status = CheckStatusComplete
	return result
}
