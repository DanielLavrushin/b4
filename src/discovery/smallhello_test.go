package discovery

import (
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/nfq"
)

const oneSegment = 1400

func bigHello(info *tls.ClientHelloInfo) bool {
	return slices.Contains(info.SupportedCurves, tls.X25519MLKEM768)
}

type helloSite struct {
	mu     sync.Mutex
	hellos []bool
}

func (s *helloSite) seen() []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.hellos)
}

func helloSuite(t *testing.T, tlsVersion string, opens func(set, addr string, big bool) bool) (*DiscoverySuite, *helloSite) {
	t.Helper()
	refuses := probeRefusesAddr
	probeRefusesAddr = nil
	t.Cleanup(func() { probeRefusesAddr = refuses })

	cfg := config.NewConfig()
	cfg.Queue.IsDiscovery = true
	cfg.System.Checker.ConfigPropagateMs = 0
	cfg.System.Checker.DiscoveryTimeoutSec = 2
	pool := nfq.NewPool(&cfg)
	t.Cleanup(pool.Stop)

	site := &helloSite{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/broken" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		size := 4096
		if r.TLS.CurveID != tls.X25519MLKEM768 {
			size *= 2
		}
		_, _ = w.Write(htmlOf(size))
	}))
	srv.TLS = &tls.Config{GetConfigForClient: func(info *tls.ClientHelloInfo) (*tls.Config, error) {
		big := bigHello(info)
		site.mu.Lock()
		site.hellos = append(site.hellos, big)
		site.mu.Unlock()
		addr, _, _ := net.SplitHostPort(info.Conn.LocalAddr().String())
		if !opens(pool.GetFirstWorkerConfig().Sets[0].Name, addr, big) {
			return nil, errors.New("dropped")
		}
		return nil, nil
	}}
	srv.Listener.Close()
	ln, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	srv.Listener = ln
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	ds := NewDiscoverySuite([]string{"https://open.example:" + port + "/"}, pool, true, true, nil, 1, tlsVersion, "ipv4", 0)
	t.Cleanup(ds.ctxCancel)
	ds.cfg = pool.GetFirstWorkerConfig()
	ds.dnsResults["open.example"] = &DNSDiscoveryResult{ExpectedIPs: []string{"127.0.0.1"}}
	return ds, site
}

func TestAStrategyThatOpensTheSiteOnlyForABigClientHelloFailsItsTest(t *testing.T) {
	ds, site := helloSuite(t, "", func(_, _ string, big bool) bool { return big })
	preset := presetByName(t, GetPhase1Presets(), "fake-mirror-ts")

	for name, result := range map[string]CheckResult{
		"one site":  ds.testPresetInternal(preset),
		"all sites": ds.testPresetAllDomains(preset)["open.example"],
	} {
		if result.Status != CheckStatusFailed || !strings.Contains(result.Error, "not with a short one") {
			t.Errorf("%s: a strategy that drops small ClientHellos scored %s (%s)", name, result.Status, result.Error)
		}
	}
	if hellos := site.seen(); !slices.Equal(hellos, []bool{true, false, false, true, false, false}) {
		t.Errorf("each test must try a big ClientHello and then a small one twice, got big=%v", hellos)
	}
}

func TestAStrategyThatOpensTheSiteForBothClientHellosPasses(t *testing.T) {
	ds, site := helloSuite(t, "", func(string, string, bool) bool { return true })
	preset := presetByName(t, GetPhase1Presets(), "fake-one-byte")

	if r := ds.testPresetInternal(preset); r.Status != CheckStatusComplete || r.Speed <= 0 || r.Set == nil {
		t.Fatalf("got %s (%s), speed %v, set %v", r.Status, r.Error, r.Speed, r.Set != nil)
	} else if want := int64(len(htmlOf(4096))); r.BytesRead != want {
		t.Errorf("the result must be the one of the big ClientHello, %d bytes, got %d", want, r.BytesRead)
	}
	if hellos := site.seen(); !slices.Equal(hellos, []bool{true, false}) {
		t.Errorf("want a big and a small ClientHello, got big=%v", hellos)
	}
}

func TestAStrategyThatFailsTheBigClientHelloIsNotTestedWithTheSmallOne(t *testing.T) {
	ds, site := helloSuite(t, "", func(string, string, bool) bool { return true })
	ds.CheckURL += "broken"
	r := ds.testPresetInternal(presetByName(t, GetPhase1Presets(), "fake-one-byte"))
	if r.Status != CheckStatusFailed || strings.Contains(r.Error, "short one") {
		t.Errorf("got %s (%s)", r.Status, r.Error)
	}
	if hellos := site.seen(); !slices.Equal(hellos, []bool{true}) {
		t.Errorf("want the big ClientHello alone, got big=%v", hellos)
	}
}

func TestOneLostSmallClientHelloDoesNotFailAStrategy(t *testing.T) {
	var small atomic.Int32
	ds, site := helloSuite(t, "", func(_, _ string, big bool) bool { return big || small.Add(1) > 1 })
	preset := presetByName(t, GetPhase1Presets(), "fake-one-byte")

	if r := ds.testPresetInternal(preset); r.Status != CheckStatusComplete {
		t.Errorf("got %s (%s)", r.Status, r.Error)
	}
	if hellos := site.seen(); !slices.Equal(hellos, []bool{true, false, false}) {
		t.Errorf("want one repeat of the small ClientHello, got big=%v", hellos)
	}
}

func TestTheSmallClientHelloGoesToTheAddressThatLoaded(t *testing.T) {
	preset := presetByName(t, GetPhase1Presets(), "fake-one-byte")

	ds, _ := helloSuite(t, "", func(string, string, bool) bool { return true })
	delete(ds.dnsResults, "open.example")
	stubResolver(t, map[string]stubName{"open.example": {a: "127.0.0.1", aAnswers: 1}})
	if r := ds.testPresetInternal(preset); r.Status != CheckStatusComplete {
		t.Errorf("the name resolves once, the second fetch must reuse its address: %s (%s)", r.Status, r.Error)
	}

	ds, _ = helloSuite(t, "", func(_, addr string, big bool) bool { return big || addr != "127.0.0.1" })
	ds.dnsResults["open.example"].ExpectedIPs = []string{"127.0.0.1", "127.0.0.2"}
	if r := ds.testPresetInternal(preset); r.Status != CheckStatusFailed {
		t.Errorf("a client that is given 127.0.0.1 and sends a small ClientHello gets nothing, the strategy scored %s", r.Status)
	}
}

func TestAStopDuringTheSmallClientHelloIsNotBlamedOnIt(t *testing.T) {
	var ds *DiscoverySuite
	ds, _ = helloSuite(t, "", func(_, _ string, big bool) bool {
		if !big {
			ds.ctxCancel()
		}
		return big
	})
	r := ds.testPresetInternal(presetByName(t, GetPhase1Presets(), "fake-one-byte"))
	if r.Status != CheckStatusFailed || strings.Contains(r.Error, "short one") {
		t.Errorf("got %s (%s)", r.Status, r.Error)
	}
}

func TestOnlyStrategiesAreTestedWithTheSmallClientHello(t *testing.T) {
	ds, site := helloSuite(t, "", func(_, _ string, big bool) bool { return big })
	for _, name := range []string{presetNoBypass, presetAltAddress, presetDNSRedirect, presetECHStrip} {
		if r := ds.testPresetAllDomains(ConfigPreset{Name: name})["open.example"]; r.Status != CheckStatusComplete {
			t.Errorf("%s changes no packets and scored %s (%s)", name, r.Status, r.Error)
		}
	}
	if hellos := site.seen(); !slices.Equal(hellos, []bool{true, true, true, true}) {
		t.Errorf("fetches without a strategy sent big=%v", hellos)
	}

	tls12, site := helloSuite(t, "tls12", func(string, string, bool) bool { return true })
	preset := presetByName(t, GetPhase1Presets(), "fake-one-byte")
	if r := tls12.testPresetInternal(preset); r.Status != CheckStatusComplete {
		t.Errorf("TLS 1.2: %s (%s)", r.Status, r.Error)
	}
	if hellos := site.seen(); !slices.Equal(hellos, []bool{false}) {
		t.Errorf("a TLS 1.2 ClientHello is small already, got big=%v", hellos)
	}
}

func TestTheConfirmationDropsAStrategyThatFailsSmallClientHellos(t *testing.T) {
	ds, _ := helloSuite(t, "", func(set, _ string, big bool) bool { return big || set == "fake-one-byte" })
	for i, name := range []string{"fake-ttl6-md5", "fake-one-byte"} {
		preset := presetByName(t, GetPhase1Presets(), name)
		ds.domainResults["open.example"].Results[name] = &DomainPresetResult{
			PresetName: name, Family: preset.Family, Phase: preset.Phase, Priority: preset.Priority,
			Status: CheckStatusComplete, Speed: float64(1000 - i), Set: ds.buildTestConfig(preset).Sets[0],
		}
	}
	ds.determineBest()

	ds.confirmWinners()

	dr := ds.domainResults["open.example"]
	if dr.BestPreset != "fake-one-byte" || dr.Confirmed != confirmTries {
		t.Errorf("best %q confirmed %d of %d, want fake-one-byte confirmed", dr.BestPreset, dr.Confirmed, confirmTries)
	}
	if r := dr.Results["fake-ttl6-md5"]; r.Status != CheckStatusFailed || r.Set != nil {
		t.Errorf("the strategy that drops small ClientHellos stayed %s", r.Status)
	}
}

func TestTheSmallClientHelloFitsOnePacketAndTheUsualOneDoesNot(t *testing.T) {
	_, list := echKeyPair(t, 7, "cover.example")
	for name, tc := range map[string]struct {
		small, ech bool
		fits       bool
	}{
		"usual":          {fits: false},
		"small":          {small: true, fits: true},
		"usual with ECH": {ech: true, fits: false},
		"small with ECH": {small: true, ech: true, fits: true},
	} {
		t.Run(name, func(t *testing.T) {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			sizes := make(chan int, 4)
			go func() {
				for {
					conn, err := ln.Accept()
					if err != nil {
						return
					}
					head := make([]byte, 5)
					if _, err := io.ReadFull(conn, head); err == nil {
						sizes <- 5 + int(head[3])<<8 + int(head[4])
					}
					conn.Close()
				}
			}()

			refuses := probeRefusesAddr
			probeRefusesAddr = nil
			defer func() { probeRefusesAddr = refuses }()
			ds := newProbeOnlySuite("https://site.example/")
			if tc.ech {
				trustECHRejections(t, nil, false)
				ds.storeECH("site.example", echKey{configList: list, coverName: "cover.example"})
			}
			_, port, _ := net.SplitHostPort(ln.Addr().String())
			di := DomainInput{Domain: "site.example", CheckURL: "https://site.example:" + port + "/", smallHello: tc.small}
			ds.fetchUsingIPForDomain(di, 2*time.Second, "127.0.0.1")

			select {
			case size := <-sizes:
				if (size <= oneSegment) != tc.fits {
					t.Errorf("the ClientHello has %d bytes, fits one packet: %v, want %v", size, size <= oneSegment, tc.fits)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("no ClientHello arrived")
			}
		})
	}
}
