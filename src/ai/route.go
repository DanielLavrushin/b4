package ai

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

const dialTimeout = 10 * time.Second

var errSetNotRunning = errors.New("ai: the proxy of the set chosen for the AI assistant did not take the connection")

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

type routedTransport struct {
	m      *Manager
	header time.Duration
	direct *http.Transport

	mu     sync.Mutex
	key    string
	viaSet *http.Transport
}

func newRoutedTransport(m *Manager, header time.Duration) *routedTransport {
	direct := (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext
	return &routedTransport{m: m, header: header, direct: newTransport(http.ProxyFromEnvironment, direct, header)}
}

func newTransport(proxy func(*http.Request) (*url.URL, error), dial func(context.Context, string, string) (net.Conn, error), header time.Duration) *http.Transport {
	return &http.Transport{
		Proxy:                 proxy,
		DialContext:           dial,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: header,
	}
}

func (t *routedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.pick(req.URL.Hostname()).RoundTrip(req)
}

func (t *routedTransport) pick(host string) *http.Transport {
	if localHost(host) {
		return t.direct
	}
	via, setID, key := t.m.route()
	if via == nil {
		return t.direct
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.viaSet == nil || key != t.key {
		if t.viaSet != nil {
			t.viaSet.CloseIdleConnections()
		}
		t.key, t.viaSet = key, newTransport(nil, setDial(via, setID), t.header)
	}
	return t.viaSet
}

func setDial(via SetDialer, setID string) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, _, addr string) (net.Conn, error) {
		host, portText, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		port, err := strconv.Atoi(portText)
		if err != nil {
			return nil, err
		}
		by := time.Now().Add(dialTimeout)
		if d, ok := ctx.Deadline(); ok && d.Before(by) {
			by = d
		}
		conn, handled, err := via.DialViaSetBy(setID, host, port, by)
		if !handled {
			return nil, fmt.Errorf("%w: %s", errSetNotRunning, addr)
		}
		return conn, err
	}
}

func (m *Manager) route() (SetDialer, string, string) {
	r := m.routing.Load()
	if r == nil || r.via == nil || r.config == nil {
		return nil, "", ""
	}
	cfg := r.config()
	if cfg == nil || !cfg.System.AI.Enabled || cfg.System.AI.UpstreamSet == "" {
		m.noteRoute("")
		return nil, "", ""
	}
	set := cfg.AIUpstreamSet()
	switch {
	case set == nil:
		m.noteRoute(aiSetProblem(cfg))
	case !r.via.CanDialViaSet(set.Id):
		m.noteRoute("the proxy of the set " + set.Name + " chosen for the AI assistant is not running")
	default:
		m.noteRoute("")
		up := set.Routing.Upstream
		return r.via, set.Id, fmt.Sprintf("%s|%s|%d|%t|%t|%s|%s", set.Id, up.Host, up.Port, up.UseDomain, up.FailOpen, up.Username, up.Password)
	}
	return nil, "", ""
}

func aiSetProblem(cfg *config.Config) string {
	id := cfg.System.AI.UpstreamSet
	set := cfg.GetSetById(id)
	switch {
	case set == nil:
		return "the set chosen for the AI assistant (id " + id + ") no longer exists"
	case !set.Enabled:
		return "the set " + set.Name + " chosen for the AI assistant is disabled"
	case !set.Routing.Enabled || set.RoutingModeOrDefault() != config.RoutingModeProxy:
		return "the set " + set.Name + " chosen for the AI assistant is not routed through a proxy"
	}
	return "the set " + set.Name + " chosen for the AI assistant has no upstream port"
}

func (m *Manager) noteRoute(problem string) {
	m.routeMu.Lock()
	defer m.routeMu.Unlock()
	if problem == m.routeNote {
		return
	}
	m.routeNote = problem
	if problem != "" {
		log.Warnf("AI: %s, so its requests go out as they would without a set", problem)
	}
}

var (
	localSuffixes = []string{".localhost", ".local", ".lan", ".internal", ".home.arpa"}
	sharedSpace   = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}
)

func localHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if zone := strings.IndexByte(host, '%'); zone >= 0 {
		host = host[:zone]
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || sharedSpace.Contains(ip)
	}
	if !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range localSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}
