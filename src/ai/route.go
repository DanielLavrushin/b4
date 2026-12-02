package ai

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

const dialTimeout = 10 * time.Second

type SetDialer interface {
	CanDialViaSet(setID string) bool
	DialViaSetBy(setID, host string, port int, by time.Time) (net.Conn, bool, error)
}

type routing struct {
	via    SetDialer
	config func() *config.Config
}

func (m *Manager) SetRouting(via SetDialer, cfg func() *config.Config) {
	m.routing.Store(&routing{via: via, config: cfg})
}

func (m *Manager) setFor(host string) (SetDialer, string) {
	via, setID := m.route()
	if via == nil || localHost(host) {
		return nil, ""
	}
	return via, setID
}

func (m *Manager) route() (SetDialer, string) {
	r := m.routing.Load()
	if r == nil || r.via == nil || r.config == nil {
		return nil, ""
	}
	cfg := r.config()
	if cfg == nil || cfg.System.AI.UpstreamSet == "" {
		m.noteRoute("", "")
		return nil, ""
	}
	set := cfg.AIUpstreamSet()
	switch {
	case set == nil:
		m.noteRoute("", "the set chosen for the AI assistant (id "+cfg.System.AI.UpstreamSet+") is missing, disabled or not routed through a proxy")
	case !r.via.CanDialViaSet(set.Id):
		m.noteRoute("", "the proxy of the set "+set.Name+" chosen for the AI assistant is not running")
	default:
		up := set.Routing.Upstream
		m.noteRoute(fmt.Sprintf("%s|%s|%d|%t", set.Id, up.Host, up.Port, up.UseDomain), "")
		return r.via, set.Id
	}
	return nil, ""
}

func (m *Manager) noteRoute(key, problem string) {
	m.routeMu.Lock()
	moved := key != m.routeKey
	warn := problem != "" && problem != m.routeNote
	m.routeKey, m.routeNote = key, problem
	m.routeMu.Unlock()
	if moved {
		m.mu.RLock()
		httpc := m.httpc
		m.mu.RUnlock()
		httpc.CloseIdleConnections()
	}
	if warn {
		log.Warnf("AI: %s, so its requests go out as they would without a set", problem)
	}
}

func (m *Manager) proxy(req *http.Request) (*url.URL, error) {
	if via, _ := m.setFor(req.URL.Hostname()); via != nil {
		return nil, nil
	}
	return http.ProxyFromEnvironment(req)
}

func (m *Manager) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(addr)
	if err == nil {
		if via, setID := m.setFor(host); via != nil {
			port, _ := strconv.Atoi(portText)
			by := time.Now().Add(dialTimeout)
			if d, ok := ctx.Deadline(); ok && d.Before(by) {
				by = d
			}
			if conn, handled, err := via.DialViaSetBy(setID, host, port, by); handled {
				return conn, err
			}
		}
	}
	return (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext(ctx, network, addr)
}

func localHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified())
}
