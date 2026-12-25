package discovery

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAnAlternativeAddressServesTheSiteOnceItsTLSHandshakeCompletes(t *testing.T) {
	serves := func(srv *httptest.Server) bool {
		port := srv.Listener.Addr().(*net.TCPAddr).Port
		return newECSScanner(0, port, 2*time.Second).servesDomain(context.Background(), "site.example", "127.0.0.1")
	}

	named, closed := make(chan string, 1), make(chan struct{}, 1)
	site := httptest.NewUnstartedServer(http.NotFoundHandler())
	site.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		named <- hello.ServerName
		return nil, nil
	}}
	site.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			closed <- struct{}{}
		}
	}
	site.StartTLS()
	defer site.Close()

	if !serves(site) {
		t.Fatal("a finished TLS handshake means the address serves the site")
	}
	if got := <-named; got != "site.example" {
		t.Errorf("the handshake named %q, want site.example", got)
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Error("the connection to the address stays open after the check")
	}

	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	if serves(plain) {
		t.Error("an address that answers without TLS does not serve the site")
	}
}
