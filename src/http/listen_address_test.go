package http

import (
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func TestTheListenAddressBracketsOnlyIPv6(t *testing.T) {
	const refusedPort = 70000
	for bind, want := range map[string]string{
		"":              "0.0.0.0:70000",
		"192.168.1.1":   "192.168.1.1:70000",
		"localhost":     "localhost:70000",
		"::":            "[::]:70000",
		"fe80::1%eth0":  "[fe80::1%eth0]:70000",
		"2001:db8::1:1": "[2001:db8::1:1]:70000",
	} {
		cfg := config.NewConfig()
		cfg.ConfigPath = filepath.Join(t.TempDir(), "config.json")
		cfg.System.WebServer.BindAddress, cfg.System.WebServer.Port = bind, refusedPort
		ptr := &atomic.Pointer[config.Config]{}
		ptr.Store(&cfg)
		srv, _, err := StartServer(ptr, nil)
		if err != nil || srv == nil {
			t.Fatalf("%q: %v", bind, err)
		}
		if srv.Addr != want {
			t.Errorf("bind address %q listens on %q, want %q", bind, srv.Addr, want)
		}
	}
}
