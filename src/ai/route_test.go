package ai

import (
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
	target  string

	mu    sync.Mutex
	dials []string
}

func (f *fakeSetDialer) CanDialViaSet(string) bool { return f.running }

func (f *fakeSetDialer) DialViaSetBy(setID, host string, port int, _ time.Time) (net.Conn, bool, error) {
	f.mu.Lock()
	f.dials = append(f.dials, setID+" "+net.JoinHostPort(host, strconv.Itoa(port)))
	f.mu.Unlock()
	conn, err := net.Dial("tcp", f.target)
	return conn, true, err
}

func (f *fakeSetDialer) dialed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.dials...)
}

func aiSetConfig() *config.Config {
	cfg := config.NewConfig()
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "ai", "AI proxy", true
	set.Routing.Enabled, set.Routing.Mode = true, config.RoutingModeProxy
	set.Routing.Upstream.Host, set.Routing.Upstream.Port = "127.0.0.1", 7890
	cfg.Sets = []*config.SetConfig{&set}
	cfg.System.AI.UpstreamSet = "ai"
	return &cfg
}

func TestTheAssistantsRequestsGoThroughTheChosenProxySetByName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "via "+r.Host)
	}))
	defer srv.Close()

	cfg := aiSetConfig()
	via := &fakeSetDialer{running: true, target: srv.Listener.Addr().String()}
	m := NewManager(cfg.System.AI, filepath.Join(t.TempDir(), "config.json"))
	m.SetRouting(via, func() *config.Config { return cfg })

	req, _ := http.NewRequest(http.MethodGet, "http://provider.example:8080/v1/models", nil)
	if u, err := m.proxy(req); u != nil || err != nil {
		t.Fatalf("with a usable set the environment proxy must not apply, got %v, %v", u, err)
	}
	resp, err := m.httpc.Do(req)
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

func TestAConnectionOpenedOnTheOldRouteIsNotReusedAfterTheRouteChanges(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "through the set")
	}))
	defer srv.Close()

	cfg := aiSetConfig()
	via := &fakeSetDialer{running: true, target: srv.Listener.Addr().String()}
	m := NewManager(cfg.System.AI, filepath.Join(t.TempDir(), "config.json"))
	m.SetRouting(via, func() *config.Config { return cfg })
	get := func() {
		t.Helper()
		resp, err := m.httpc.Get("http://provider.example/v1/models")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}

	get()
	get()
	if n := len(via.dialed()); n != 1 {
		t.Fatalf("set dials %d, want one: an unchanged route reuses its connection", n)
	}
	cfg.Sets[0].Routing.Upstream.Port = 7891
	get()
	if n := len(via.dialed()); n != 2 {
		t.Fatalf("set dials %d after the set's upstream changed, want a new dial instead of the connection opened through the old upstream", n)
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
		{"the chosen set no longer exists", "provider.example", true, func(c *config.Config) { c.System.AI.UpstreamSet = "gone" }, true},
		{"the chosen set is disabled", "provider.example", true, func(c *config.Config) { c.Sets[0].Enabled = false }, true},
		{"an interface set", "provider.example", true, func(c *config.Config) {
			c.Sets[0].Routing.Mode, c.Sets[0].Routing.EgressInterface = config.RoutingModeInterface, "wg0"
		}, true},
		{"its proxy listener is not running", "provider.example", false, func(*config.Config) {}, true},
		{"a local endpoint on the router", "127.0.0.1", true, func(*config.Config) {}, false},
		{"localhost", "localhost", true, func(*config.Config) {}, false},
		{"an endpoint in the local network", "192.168.1.20", true, func(*config.Config) {}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := aiSetConfig()
			c.change(cfg)
			m := NewManager(cfg.System.AI, filepath.Join(t.TempDir(), "config.json"))
			m.SetRouting(&fakeSetDialer{running: c.running}, func() *config.Config { return cfg })
			if via, setID := m.setFor(c.host); via != nil || setID != "" {
				t.Fatalf("routed through set %q, want the dial b4 makes without a set", setID)
			}
			if got := m.routeNote != ""; got != c.warned {
				t.Fatalf("warned %v (%q), want %v", got, m.routeNote, c.warned)
			}
		})
	}
}
