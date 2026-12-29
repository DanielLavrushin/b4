package ddns

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
)

const testToken = "s3cr3t+token"

type fakeDuckDNS struct {
	requests int
	query    map[string]string
	status   int
	body     string
}

func serveDuckDNS(t *testing.T, f *fakeDuckDNS) *updater {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests++
		f.query = map[string]string{}
		for key := range r.URL.Query() {
			f.query[key] = r.URL.Query().Get(key)
		}
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(f.body))
	}))
	previous := duckDNSURL
	duckDNSURL = srv.URL
	publish(Status{State: StateOff})
	t.Cleanup(func() {
		srv.Close()
		duckDNSURL = previous
		publish(Status{State: StateOff})
	})
	return &updater{client: &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second}}
}

func enabled() config.DDNSConfig {
	return config.DDNSConfig{Enabled: true, Provider: config.DDNSProviderDuckDNS, Domain: "home", Token: testToken}
}

func TestAnAcceptedUpdateReportsTheAddressDuckDNSRecorded(t *testing.T) {
	f := &fakeDuckDNS{status: http.StatusOK, body: "OK\n203.0.113.7\n\nUPDATED"}
	u := serveDuckDNS(t, f)

	if wait := u.step(context.Background(), enabled()); wait != refreshInterval {
		t.Fatalf("next update in %v, want %v", wait, refreshInterval)
	}
	if f.query["domains"] != "home" || f.query["token"] != testToken || f.query["verbose"] != "true" {
		t.Fatalf("sent %v", f.query)
	}
	if _, sent := f.query["ip"]; sent {
		t.Fatal("sent an address, but a router behind NAT only knows its private one")
	}
	st := CurrentStatus()
	if st.State != StateOK || st.Host != "home.duckdns.org" || st.Address != "203.0.113.7" || st.UpdatedAt == "" {
		t.Fatalf("status %+v", st)
	}
}

func TestSavingUnrelatedSettingsSendsNoExtraUpdate(t *testing.T) {
	f := &fakeDuckDNS{status: http.StatusOK, body: "OK\n203.0.113.7\n\nNOCHANGE"}
	u := serveDuckDNS(t, f)

	u.step(context.Background(), enabled())
	if wait := u.step(context.Background(), enabled()); f.requests != 1 || wait <= 0 {
		t.Fatalf("%d requests, next in %v after a save that left DDNS alone", f.requests, wait)
	}
	other := enabled()
	other.Domain = "cabin"
	u.step(context.Background(), other)
	if f.requests != 2 || f.query["domains"] != "cabin" {
		t.Fatalf("%d requests, last %v after the name changed", f.requests, f.query)
	}
}

func TestARejectedUpdateIsAnErrorDespiteHTTP200(t *testing.T) {
	u := serveDuckDNS(t, &fakeDuckDNS{status: http.StatusOK, body: "KO"})
	if wait := u.step(context.Background(), enabled()); wait != refreshInterval {
		t.Fatalf("next update in %v, want %v: a wrong token does not fix itself", wait, refreshInterval)
	}
	if st := CurrentStatus(); st.State != StateRejected || st.Address != "" {
		t.Fatalf("status %+v", st)
	}
}

func TestAFailureKeepsTheLastAddressAndRetriesSooner(t *testing.T) {
	f := &fakeDuckDNS{status: http.StatusOK, body: "OK\n203.0.113.7\n\nUPDATED"}
	u := serveDuckDNS(t, f)
	u.step(context.Background(), enabled())
	accepted := CurrentStatus()

	for _, answer := range []fakeDuckDNS{
		{status: http.StatusBadGateway, body: "OK"},
		{status: http.StatusOK, body: "<html>blocked by the provider</html>"},
	} {
		f.status, f.body = answer.status, answer.body
		u.next = time.Time{}
		if wait := u.step(context.Background(), enabled()); wait != retryInterval {
			t.Fatalf("next update in %v, want %v", wait, retryInterval)
		}
		st := CurrentStatus()
		if st.State != StateFailed || st.Error == "" || st.Address != accepted.Address || st.UpdatedAt != accepted.UpdatedAt {
			t.Fatalf("status %+v after %+v", st, answer)
		}
	}
}

func TestAConnectionErrorDoesNotCarryTheToken(t *testing.T) {
	u := serveDuckDNS(t, &fakeDuckDNS{})
	duckDNSURL = "http://127.0.0.1:1/update"
	u.step(context.Background(), enabled())
	st := CurrentStatus()
	if st.State != StateFailed || st.Error == "" {
		t.Fatalf("status %+v", st)
	}
	if strings.Contains(st.Error, "token") || strings.Contains(st.Error, "s3cr3t") {
		t.Fatalf("the error carries the token: %s", st.Error)
	}
}

func TestNothingIsSentWhileOffOrIncomplete(t *testing.T) {
	f := &fakeDuckDNS{status: http.StatusOK, body: "OK"}
	u := serveDuckDNS(t, f)
	off, noToken, noDomain := enabled(), enabled(), enabled()
	off.Enabled, noToken.Token, noDomain.Domain = false, "", ""
	for _, c := range []struct {
		cfg  config.DDNSConfig
		want string
	}{{off, StateOff}, {noToken, StateIncomplete}, {noDomain, StateIncomplete}} {
		if wait := u.step(context.Background(), c.cfg); wait != 0 || CurrentStatus().State != c.want {
			t.Fatalf("%+v: next in %v, status %+v, want %s", c.cfg, wait, CurrentStatus(), c.want)
		}
	}
	if f.requests != 0 {
		t.Fatalf("%d requests", f.requests)
	}
}

func waitForState(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for CurrentStatus().State != want {
		if time.Now().After(deadline) {
			t.Fatalf("status %+v, want %s", CurrentStatus(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

func start(t *testing.T, u *updater, ddns config.DDNSConfig) (save func(config.DDNSConfig)) {
	t.Helper()
	var cfg atomic.Pointer[config.Config]
	store := func(ddns config.DDNSConfig) {
		saved := &config.Config{}
		saved.System.DDNS = ddns
		cfg.Store(saved)
	}
	store(ddns)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		u.run(ctx, cfg.Load)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return func(ddns config.DDNSConfig) {
		store(ddns)
		Kick()
	}
}

func TestASaveWakesTheUpdater(t *testing.T) {
	u := serveDuckDNS(t, &fakeDuckDNS{status: http.StatusOK, body: "OK\n203.0.113.7\n\nUPDATED"})
	publish(Status{State: StatePending})
	save := start(t, u, config.DDNSConfig{})
	waitForState(t, StateOff)

	save(enabled())
	waitForState(t, StateOK)
}
