package ai

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

type fakeSetDialer struct {
	running bool
	refuse  bool
	target  string

	mu         sync.Mutex
	generation int
	dials      []string
	dialedOn   []int
}

func (f *fakeSetDialer) ListenerID(setID string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return setID + "#" + strconv.Itoa(f.generation), f.running
}

func (f *fakeSetDialer) restart() {
	f.mu.Lock()
	f.generation++
	f.mu.Unlock()
}

func (f *fakeSetDialer) DialViaSetBy(setID, host string, port int, _ time.Time) (net.Conn, bool, error) {
	f.mu.Lock()
	f.dials = append(f.dials, setID+" "+net.JoinHostPort(host, strconv.Itoa(port)))
	f.dialedOn = append(f.dialedOn, f.generation)
	f.mu.Unlock()
	if f.refuse {
		return nil, false, nil
	}
	conn, err := net.Dial("tcp", f.target)
	return conn, true, err
}

func (f *fakeSetDialer) dialed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.dials...)
}

func (f *fakeSetDialer) lastDialOn() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dialedOn[len(f.dialedOn)-1]
}

func aiSetConfig() *config.Config {
	cfg := config.NewConfig()
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "ai", "AI proxy", true
	set.Routing.Enabled, set.Routing.Mode = true, config.RoutingModeProxy
	set.Routing.Upstream.Host, set.Routing.Upstream.Port = "127.0.0.1", 7890
	cfg.Sets = []*config.SetConfig{&set}
	cfg.System.AI.Enabled, cfg.System.AI.UpstreamSet = true, "ai"
	return &cfg
}

func routedManager(t *testing.T, cfg *config.Config, via SetDialer) (*Manager, *routedTransport) {
	t.Helper()
	m := NewManager(cfg.System.AI, filepath.Join(t.TempDir(), "config.json"))
	m.SetRouting(via, func() *config.Config { return cfg })
	return m, m.httpc.Transport.(*routedTransport)
}

func drain(t *testing.T, resp *http.Response, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

func TestTheAssistantsRequestsGoThroughTheChosenProxySetByName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "via "+r.Host)
	}))
	defer srv.Close()

	via := &fakeSetDialer{running: true, target: srv.Listener.Addr().String()}
	m, rt := routedManager(t, aiSetConfig(), via)

	if tr := rt.pick("provider.example"); tr == rt.direct || tr.Proxy != nil {
		t.Fatal("with a usable set the request must take the set's transport, with no environment proxy")
	}
	resp, err := m.httpc.Get("http://provider.example:8080/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "via provider.example:8080" {
		t.Fatalf("body %q, want the provider's answer", body)
	}
	if got := via.dialed(); len(got) != 1 || got[0] != "ai provider.example:8080" {
		t.Fatalf("set dials %v, want one dial of the provider's name through set ai", got)
	}
}

func setRouteRig(t *testing.T) (*config.Config, *fakeSetDialer, *routedTransport, func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "through the set")
	}))
	t.Cleanup(srv.Close)
	cfg := aiSetConfig()
	via := &fakeSetDialer{running: true, target: srv.Listener.Addr().String()}
	m, rt := routedManager(t, cfg, via)
	get := func() {
		t.Helper()
		resp, err := m.httpc.Get("http://provider.example/v1/models")
		drain(t, resp, err)
	}
	return cfg, via, rt, get
}

func TestAConnectionIsNotReusedOnceTheSetsListenerIsReplaced(t *testing.T) {
	cfg, via, _, get := setRouteRig(t)

	get()
	get()
	if n := len(via.dialed()); n != 1 {
		t.Fatalf("set dials %d, want one: an unchanged listener reuses its connection", n)
	}
	cfg.Sets[0].Targets.SNIDomains = []string{"example.com"}
	get()
	if n := len(via.dialed()); n != 1 {
		t.Fatalf("set dials %d after a change that keeps the listener, want the connection reused", n)
	}
	via.restart()
	get()
	if n := len(via.dialed()); n != 2 || via.lastDialOn() != 1 {
		t.Fatalf("set dials %d, last through listener %d, want a new dial through the replacement listener", n, via.lastDialOn())
	}
}

func TestADialDuringASaveDoesNotTieTheOldListenerToTheNewRoute(t *testing.T) {
	cfg, via, _, get := setRouteRig(t)

	get()
	cfg.Sets[0].Routing.Upstream.Port, cfg.Sets[0].Routing.Upstream.Username = 7891, "new-account"
	get()
	via.restart()
	get()
	if via.lastDialOn() != 1 {
		t.Fatalf("after the listener for the new upstream started, the request still used a connection dialled through the old listener %d", via.lastDialOn())
	}
}

func TestReenablingTheSetDoesNotReuseTheStoppedListenersConnections(t *testing.T) {
	cfg, via, rt, get := setRouteRig(t)

	get()
	cfg.Sets[0].Enabled, via.running = false, false
	if rt.pick("provider.example") != rt.direct {
		t.Fatal("a disabled set must fall back to the direct transport")
	}
	cfg.Sets[0].Enabled, via.running = true, true
	via.restart()
	get()
	if n := len(via.dialed()); n != 2 || via.lastDialOn() != 1 {
		t.Fatalf("set dials %d, last through listener %d, want a new dial through the listener started when the set came back", n, via.lastDialOn())
	}
}

func TestAConnectionBusyDuringARouteChangeIsNotReusedOnTheNewRoute(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	var mu sync.Mutex
	remotes := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		remotes[r.URL.Path] = r.RemoteAddr
		mu.Unlock()
		if r.URL.Path == "/stream" {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-release
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	defer unblock()

	cfg := aiSetConfig()
	via := &fakeSetDialer{running: true, target: srv.Listener.Addr().String()}
	m, _ := routedManager(t, cfg, via)

	stream, err := m.httpc.Get("http://provider.example/stream")
	if err != nil {
		t.Fatal(err)
	}
	via.restart()
	resp, err := m.httpc.Get("http://provider.example/during")
	drain(t, resp, err)
	unblock()
	drain(t, stream, nil)
	resp, err = m.httpc.Get("http://provider.example/after")
	drain(t, resp, err)

	mu.Lock()
	defer mu.Unlock()
	if remotes["/after"] == remotes["/stream"] {
		t.Fatalf("a request on the new route reused the connection a stream had opened on the old one (%s)", remotes["/after"])
	}
}

func TestARequestFailsWhenTheChosenSetDoesNotTakeItsDial(t *testing.T) {
	via := &fakeSetDialer{running: true, refuse: true}
	m, _ := routedManager(t, aiSetConfig(), via)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://provider.invalid/v1/models", nil)
	_, err := m.httpc.Do(req)
	if !errors.Is(err, errSetNotRunning) {
		t.Fatalf("got %v, want the set's refusal rather than a dial the set never saw", err)
	}
	if n := len(via.dialed()); n != 1 {
		t.Fatalf("set dials %d, want 1", n)
	}
}

func TestTheDirectPathNeverDialsThroughTheSet(t *testing.T) {
	via := &fakeSetDialer{running: true, refuse: true}
	_, rt := routedManager(t, aiSetConfig(), via)

	if rt.pick("192.168.1.20") != rt.direct {
		t.Fatal("an endpoint in the local network must take the direct transport")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, _ = rt.direct.DialContext(ctx, "tcp", "proxy.invalid:3128")
	if n := len(via.dialed()); n != 0 {
		t.Fatalf("the direct transport, which also dials an environment proxy, went through the set %d times", n)
	}
}

func TestLocalNetworkNamesNeverGoThroughTheSet(t *testing.T) {
	for _, host := range []string{"localhost", "ollama", "pc.lan", "nas.local", "foo.localhost", "box.internal", "router.home.arpa", "PC.LAN.", "fe80::1%br0", "127.0.0.1", "10.0.0.5", "::1", "100.101.102.103", "100.64.0.1", "100.127.255.254"} {
		if !localHost(host) {
			t.Errorf("%s must count as local", host)
		}
	}
	for _, host := range []string{"generativelanguage.googleapis.com", "api.openai.com", "local.example.com", "8.8.8.8", "2001:db8::1", "100.63.255.255", "100.128.0.1"} {
		if localHost(host) {
			t.Errorf("%s must not count as local", host)
		}
	}
}

func TestWithoutAUsableSetTheAssistantDialsAsBefore(t *testing.T) {
	for _, c := range []struct {
		name    string
		host    string
		running bool
		change  func(*config.Config)
		warned  bool
	}{
		{"no set chosen", "provider.example", true, func(c *config.Config) { c.System.AI.UpstreamSet = "" }, false},
		{"the assistant is off", "provider.example", true, func(c *config.Config) { c.System.AI.Enabled = false }, false},
		{"the chosen set no longer exists", "provider.example", true, func(c *config.Config) { c.System.AI.UpstreamSet = "gone" }, true},
		{"the chosen set is disabled", "provider.example", true, func(c *config.Config) { c.Sets[0].Enabled = false }, true},
		{"an interface set", "provider.example", true, func(c *config.Config) {
			c.Sets[0].Routing.Mode, c.Sets[0].Routing.EgressInterface = config.RoutingModeInterface, "wg0"
		}, true},
		{"no upstream port", "provider.example", true, func(c *config.Config) { c.Sets[0].Routing.Upstream.Port = 0 }, true},
		{"its proxy listener is not running", "provider.example", false, func(*config.Config) {}, true},
		{"a local endpoint on the router", "127.0.0.1", true, func(*config.Config) {}, false},
		{"localhost", "localhost", true, func(*config.Config) {}, false},
		{"an endpoint in the local network", "192.168.1.20", true, func(*config.Config) {}, false},
		{"a local endpoint with a set that no longer exists", "127.0.0.1", true, func(c *config.Config) { c.System.AI.UpstreamSet = "gone" }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := aiSetConfig()
			c.change(cfg)
			m, rt := routedManager(t, cfg, &fakeSetDialer{running: c.running})
			if rt.pick(c.host) != rt.direct {
				t.Fatal("routed through the set, want the dial b4 makes without a set")
			}
			if got := m.routeNote != ""; got != c.warned {
				t.Fatalf("warned %v (%q), want %v", got, m.routeNote, c.warned)
			}
		})
	}
}
