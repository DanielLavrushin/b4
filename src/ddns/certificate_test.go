package ddns

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

type fakeCA struct {
	t        *testing.T
	url      string
	key      *ecdsa.PrivateKey
	cert     *x509.Certificate
	age      time.Duration
	proven   bool
	refuse   bool
	accounts int
	orders   int
	issued   []byte
	txt      func() string
	seenTXT  string
	ordering chan struct{}
	dropped  chan struct{}
}

func newFakeCA(t *testing.T) *fakeCA {
	t.Helper()
	ca := &fakeCA{t: t}
	ca.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test CA"},
		NotBefore:             time.Now().Add(-1000 * time.Hour * 24),
		NotAfter:              time.Now().Add(1000 * time.Hour * 24),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, ca.key.Public(), ca.key)
	if err != nil {
		t.Fatal(err)
	}
	ca.cert, _ = x509.ParseCertificate(der)
	srv := httptest.NewServer(http.HandlerFunc(ca.serve))
	ca.url = srv.URL
	previousURL, previousWait := acmeDirectoryURL, txtPropagation
	acmeDirectoryURL, txtPropagation = srv.URL+"/directory", 0
	t.Cleanup(func() {
		srv.Close()
		acmeDirectoryURL, txtPropagation = previousURL, previousWait
		active.Store(nil)
		publishCertificate(CertificateStatus{State: StateOff})
	})
	return ca
}

func (ca *fakeCA) serve(w http.ResponseWriter, r *http.Request) {
	var signed struct{ Payload string }
	_ = json.NewDecoder(r.Body).Decode(&signed)
	payload, _ := base64.RawURLEncoding.DecodeString(signed.Payload)
	w.Header().Set("Replay-Nonce", fmt.Sprint(time.Now().UnixNano()))
	reply := func(code int, body map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}
	status := func(done bool, name string) string {
		if done {
			return name
		}
		return "pending"
	}
	order := func() map[string]any {
		w.Header().Set("Location", ca.url+"/order")
		body := map[string]any{
			"status":         status(ca.proven, "ready"),
			"authorizations": []string{ca.url + "/authz"},
			"finalize":       ca.url + "/finalize",
		}
		if ca.issued != nil {
			body["status"], body["certificate"] = "valid", ca.url+"/certificate"
		}
		return body
	}
	switch r.URL.Path {
	case "/directory":
		reply(200, map[string]any{
			"newNonce": ca.url + "/nonce", "newAccount": ca.url + "/account", "newOrder": ca.url + "/new-order",
			"meta": map[string]any{"termsOfService": ca.url + "/terms"},
		})
	case "/nonce":
	case "/account":
		if !strings.Contains(string(payload), `"termsOfServiceAgreed":true`) {
			ca.t.Errorf("account request without the terms: %s", payload)
		}
		w.Header().Set("Location", ca.url+"/account/1")
		ca.accounts++
		reply(map[bool]int{true: 201, false: 200}[ca.accounts == 1], map[string]any{"status": "valid"})
	case "/new-order":
		ca.orders++
		if ca.ordering != nil {
			ca.ordering <- struct{}{}
			<-r.Context().Done()
			ca.dropped <- struct{}{}
			return
		}
		ca.issued = nil
		reply(201, order())
	case "/order":
		reply(200, order())
	case "/authz":
		reply(200, map[string]any{
			"status":     status(ca.proven, "valid"),
			"identifier": map[string]string{"type": "dns", "value": "home.duckdns.org"},
			"challenges": []map[string]string{
				{"type": "http-01", "url": ca.url + "/http", "token": "t", "status": "pending"},
				{"type": "dns-01", "url": ca.url + "/challenge", "token": "t", "status": "pending"},
			},
		})
	case "/challenge":
		ca.seenTXT = ca.txt()
		if ca.refuse {
			reply(403, map[string]any{"type": "urn:ietf:params:acme:error:unauthorized", "detail": "no TXT record at _acme-challenge.home.duckdns.org"})
			return
		}
		ca.proven = true
		reply(200, map[string]any{"type": "dns-01", "url": ca.url + "/challenge", "status": "valid"})
	case "/finalize":
		var req struct{ CSR string }
		_ = json.Unmarshal(payload, &req)
		raw, _ := base64.RawURLEncoding.DecodeString(req.CSR)
		csr, err := x509.ParseCertificateRequest(raw)
		if err != nil {
			ca.t.Errorf("bad CSR: %v", err)
			reply(400, nil)
			return
		}
		ca.issued = ca.sign(csr.DNSNames, csr.PublicKey)
		reply(200, order())
	case "/certificate":
		w.Header().Set("Content-Type", "application/pem-certificate-chain")
		_ = pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: ca.issued})
		_ = pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: ca.cert.Raw})
	default:
		ca.t.Errorf("unexpected request to %s", r.URL.Path)
	}
}

func (ca *fakeCA) sign(names []string, public any) []byte {
	issuedAt := time.Now().Add(-ca.age)
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		DNSNames:     names,
		NotBefore:    issuedAt,
		NotAfter:     issuedAt.Add(90 * 24 * time.Hour),
	}, ca.cert, public, ca.key)
	if err != nil {
		ca.t.Error(err)
	}
	return der
}

func certified() config.DDNSConfig {
	cfg := enabled()
	cfg.Certificate = true
	return cfg
}

func serveBoth(t *testing.T) (*updater, *fakeDuckDNS, *fakeCA) {
	t.Helper()
	duck := &fakeDuckDNS{status: http.StatusOK, body: "OK\n203.0.113.7\n\nNOCHANGE"}
	u := serveDuckDNS(t, duck)
	u.dir = filepath.Join(t.TempDir(), certificateDirName)
	ca := newFakeCA(t)
	ca.txt = func() string { return duck.query["txt"] }
	return u, duck, ca
}

func TestACertificateIsIssuedStoredAndUsedAgainAfterARestart(t *testing.T) {
	u, duck, ca := serveBoth(t)
	u.step(context.Background(), certified())

	host, pair := Certificate()
	if pair == nil || host != "home.duckdns.org" {
		t.Fatalf("no certificate, status %+v", CurrentStatus().Certificate)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca.cert)
	if _, err := pair.Leaf.Verify(x509.VerifyOptions{DNSName: host, Roots: roots}); err != nil {
		t.Fatal(err)
	}
	if len(ca.seenTXT) != 43 {
		t.Fatalf("the check ran with the TXT record %q", ca.seenTXT)
	}
	if duck.query["clear"] != "true" || duck.query["txt"] == "" {
		t.Fatalf("last DuckDNS request %v: clear without txt would delete the address", duck.query)
	}
	st := CurrentStatus()
	if st.State != StateOK || st.Address != "203.0.113.7" || st.Certificate.State != StateOK || st.Certificate.ExpiresAt == "" {
		t.Fatalf("status %+v", st)
	}
	for _, name := range []string{accountKeyName, "home.duckdns.org.pem"} {
		info, err := os.Stat(filepath.Join(u.dir, name))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("%s: %v %v", name, info, err)
		}
	}

	u.step(context.Background(), certified())
	active.Store(nil)
	restarted := &updater{client: u.client, dir: u.dir}
	restarted.step(context.Background(), certified())
	if _, again := Certificate(); again == nil || !again.Leaf.Equal(pair.Leaf) || ca.orders != 1 {
		t.Fatalf("%d orders after a save and a restart, want the stored certificate", ca.orders)
	}

	restarted.step(context.Background(), enabled())
	if _, off := Certificate(); off != nil || CurrentStatus().Certificate.State != StateOff {
		t.Fatal("the certificate is still served with the switch off")
	}
	if _, err := os.Stat(filepath.Join(u.dir, "home.duckdns.org.pem")); err != nil {
		t.Fatalf("turning the switch off deleted the certificate: %v", err)
	}
}

func TestACertificateIsRenewedInTheLastThirdOfItsLife(t *testing.T) {
	u, _, ca := serveBoth(t)
	ca.age = 59 * 24 * time.Hour
	u.step(context.Background(), certified())
	u.step(context.Background(), certified())
	if ca.orders != 1 {
		t.Fatalf("%d orders with 31 of 90 days left", ca.orders)
	}

	ca.age = 61 * 24 * time.Hour
	other := certified()
	other.Token += "x"
	if err := os.RemoveAll(u.dir); err != nil {
		t.Fatal(err)
	}
	u.step(context.Background(), other)
	_, old := Certificate()
	if wait := u.renewCertificate(context.Background(), other); ca.orders != 2 || wait <= 0 {
		t.Fatalf("%d orders: a certificate that looks due at once must wait like a failed one", ca.orders)
	}

	u.certNext = time.Time{}
	ca.refuse, ca.proven = true, false
	if wait := u.renewCertificate(context.Background(), other); wait != issueRetry {
		t.Fatalf("next attempt in %v after a failed renewal", wait)
	}
	_, kept := Certificate()
	st := CurrentStatus().Certificate
	if kept != old || st.State != StateFailed || st.ExpiresAt == "" || !strings.Contains(st.Error, "no TXT record") {
		t.Fatalf("a failed renewal must keep the certificate in use: %+v", st)
	}
	orders := ca.orders
	u.step(context.Background(), other)
	if ca.orders != orders {
		t.Fatal("a save of other settings asked again before the pause was over")
	}

	ca.refuse, ca.age = false, 0
	u.certNext = time.Now()
	u.step(context.Background(), other)
	if _, renewed := Certificate(); renewed == old || CurrentStatus().Certificate.State != StateOK {
		t.Fatalf("not renewed: %+v", CurrentStatus().Certificate)
	}
}

func TestSwitchingOffCancelsARunningRenewal(t *testing.T) {
	u, _, ca := serveBoth(t)
	u.client.Timeout = time.Minute
	ca.age = 61 * 24 * time.Hour
	u.step(context.Background(), certified())
	ca.ordering, ca.dropped = make(chan struct{}, 1), make(chan struct{}, 1)
	u.certNext = time.Time{}

	save := start(t, u, certified())
	<-ca.ordering
	if _, held := Certificate(); held == nil {
		t.Fatal("the old certificate is not served while the new one is requested")
	}
	save(certified())
	select {
	case <-ca.dropped:
		t.Fatal("a save of other settings cancelled the request")
	case <-time.After(100 * time.Millisecond):
	}

	save(config.DDNSConfig{})
	select {
	case <-ca.dropped:
	case <-time.After(5 * time.Second):
		t.Fatal("the request still runs with the switch off")
	}
	waitForState(t, StateOff)
	if _, held := Certificate(); held != nil {
		t.Fatal("the certificate is still served with the switch off")
	}
}

func TestAProvenNameSkipsTheTXTRecord(t *testing.T) {
	u, duck, ca := serveBoth(t)
	ca.proven = true
	u.step(context.Background(), certified())
	if _, pair := Certificate(); pair == nil || duck.requests != 1 {
		t.Fatalf("%d DuckDNS requests, status %+v", duck.requests, CurrentStatus().Certificate)
	}
}

func TestNothingIsOrderedThatCannotSucceed(t *testing.T) {
	t.Run("DuckDNS rejects the token", func(t *testing.T) {
		u, duck, ca := serveBoth(t)
		duck.body = "KO"
		if wait := u.step(context.Background(), certified()); wait != refreshInterval || ca.accounts != 0 {
			t.Fatalf("%d accounts, next in %v", ca.accounts, wait)
		}
	})
	t.Run("the disk is not writable", func(t *testing.T) {
		u, _, ca := serveBoth(t)
		u.dir = filepath.Join(os.DevNull, certificateDirName)
		u.step(context.Background(), certified())
		if st := CurrentStatus().Certificate; st.State != StateFailed || st.Error == "" || ca.accounts != 0 {
			t.Fatalf("%d accounts, status %+v", ca.accounts, st)
		}
	})
}

func TestTheLoggedErrorHidesTheName(t *testing.T) {
	u, _, ca := serveBoth(t)
	ca.refuse = true
	_, err := u.issueCertificate(context.Background(), certified())
	if err == nil {
		t.Fatal("a refused check gave a certificate")
	}
	if text := withoutHost(err, certified()); strings.Contains(text, "home") || strings.Contains(text, testToken) {
		t.Fatalf("the log line would say %q", text)
	}
}
