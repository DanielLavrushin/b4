package http

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/utils"
)

const managedHost = "home.duckdns.org"

func holding(cert *tls.Certificate) certificateSource {
	return func() (string, *tls.Certificate) { return managedHost, cert }
}

func testCertificate(t *testing.T) *tls.Certificate {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	srv.StartTLS()
	defer srv.Close()
	return &srv.TLS.Certificates[0]
}

func serveSniffed(t *testing.T, managed certificateSource) (string, *sniffListener) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sniffing := newSniffListener(ln, managed)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_, _ = io.WriteString(w, requestScheme(r)+" "+r.Proto+" "+string(body))
	})}
	go srv.Serve(sniffing)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().String(), sniffing
}

func answer(t *testing.T, url string) (string, error) {
	t.Helper()
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
		ForceAttemptHTTP2: true,
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
	}}
	resp, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return string(body), err
}

func TestOnePortServesHTTPAndHTTPSOnlyWithAManagedCertificate(t *testing.T) {
	var cert atomic.Pointer[tls.Certificate]
	addr, _ := serveSniffed(t, func() (string, *tls.Certificate) { return managedHost, cert.Load() })

	if got, err := answer(t, "http://"+addr); err != nil || got != "http HTTP/1.1 " {
		t.Fatalf("plain HTTP without a certificate: %q %v", got, err)
	}
	if got, err := answer(t, "https://"+addr); err == nil {
		t.Fatalf("HTTPS answered %q without a certificate", got)
	}

	cert.Store(testCertificate(t))
	silent, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	if got, err := answer(t, "http://"+addr); err != nil || got != "http HTTP/1.1 " {
		t.Fatalf("plain HTTP next to HTTPS: %q %v", got, err)
	}
	if got, err := answer(t, "https://"+addr); err != nil || got != "https HTTP/1.1 " {
		t.Fatalf("HTTPS: %q %v", got, err)
	}
}

func TestClosingTheListenerDropsConnectionsThatSentNothing(t *testing.T) {
	addr, sniffing := serveSniffed(t, holding(testCertificate(t)))
	silent, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	time.Sleep(50 * time.Millisecond)
	sniffing.Close()
	_ = silent.SetReadDeadline(time.Now().Add(sniffTimeout / 2))
	if _, err := silent.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("the connection is still open: %v", err)
	}
	if _, err := sniffing.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Accept after Close: %v", err)
	}
}

func TestTheOwnCertificateStaysForEveryOtherName(t *testing.T) {
	cert := testCertificate(t)
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "own.pem")
	bundle := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})...)
	if err := os.WriteFile(path, bundle, 0600); err != nil {
		t.Fatal(err)
	}
	own, err := utils.LoadKeyPairFiles(path, path)
	if err != nil {
		t.Fatal(err)
	}
	ownPair, _ := own.GetCertificate(nil)
	pick := webCertificate(holding(cert), own)

	for name, want := range map[string]*tls.Certificate{
		managedHost: cert, "Home.DuckDNS.org": cert, "router.lan": ownPair, "": ownPair,
	} {
		if got, err := pick(&tls.ClientHelloInfo{ServerName: name}); err != nil || got != want {
			t.Errorf("the wrong certificate for %q (%v)", name, err)
		}
	}
	if got, _ := webCertificate(holding(nil), own)(&tls.ClientHelloInfo{ServerName: managedHost}); got != ownPair {
		t.Error("the own certificate must serve the name while b4 holds none")
	}
}

func TestPlainHTTPFromTheInternetMovesToHTTPS(t *testing.T) {
	managed := holding(testCertificate(t))
	const visitor, home = "93.184.216.34:5000", "192.168.1.20:5000"
	for _, c := range []struct {
		name, method, url, remote, forwarded, want string
	}{
		{"a page", "GET", "http://home.duckdns.org:7000/sets?a=1", visitor, "", "https://home.duckdns.org:7000/sets?a=1"},
		{"another port outside", "GET", "http://HOME.duckdns.org:8443/", visitor, "", "https://home.duckdns.org:8443/"},
		{"port 80", "GET", "http://home.duckdns.org/", visitor, "", "https://home.duckdns.org:80/"},
		{"the address instead of the name", "GET", "http://203.0.113.7:7000/", visitor, "", ""},
		{"from home", "GET", "http://home.duckdns.org:7000/", home, "", ""},
		{"behind an HTTPS proxy", "GET", "http://home.duckdns.org/", visitor, "https", ""},
		{"the API", "GET", "http://home.duckdns.org:7000/api/version", visitor, "", ""},
		{"a post", "POST", "http://home.duckdns.org:7000/", visitor, "", ""},
	} {
		r := httptest.NewRequest(c.method, c.url, nil)
		r.RemoteAddr = c.remote
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-Proto", c.forwarded)
		}
		w := httptest.NewRecorder()
		redirectToManagedTLS(managed, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {})).ServeHTTP(w, r)
		if got := w.Header().Get("Location"); got != c.want {
			t.Errorf("%s: redirected to %q, want %q", c.name, got, c.want)
		}
	}
	if got := managedTLSURL(holding(nil), httptest.NewRequest("GET", "http://home.duckdns.org:7000/", nil)); got != "" {
		t.Errorf("redirected to %q without a certificate", got)
	}
}
