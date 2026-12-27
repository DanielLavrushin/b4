package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/geodat"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/nfq"
	"github.com/daniellavrushin/b4/utils"
)

func postSetPreview(t *testing.T, api *API, set config.SetConfig) (*httptest.ResponseRecorder, SetPreviewResponse) {
	t.Helper()
	return postSetPreviewHost(t, api, set, "")
}

func postSetPreviewHost(t *testing.T, api *API, set config.SetConfig, host string) (*httptest.ResponseRecorder, SetPreviewResponse) {
	t.Helper()
	raw, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	request := map[string]any{"set": json.RawMessage(raw)}
	if host != "" {
		request["host"] = host
	}
	body, _ := json.Marshal(request)
	rec := httptest.NewRecorder()
	api.handleSetPreview(rec, httptest.NewRequest(http.MethodPost, "/api/sets/preview", bytes.NewReader(body)))
	var resp SetPreviewResponse
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
	}
	return rec, resp
}

func TestSetPreviewDrawsTheDraftWithItsOwnFakePayload(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	set := config.NewSetConfig()
	set.Enabled = false
	set.Targets.SNIDomains = []string{"regexp:.*\\.video\\.test", "*.Media.Example.org"}
	set.Faking.SNIType = config.FakePayloadDefault2

	rec, resp := postSetPreview(t, api, set)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if resp.Domain != "media.example.org" {
		t.Errorf("sample domain %q, want the first plain domain", resp.Domain)
	}
	if resp.HelloLen == 0 || len(resp.Layout) == 0 || resp.SNIEnd <= resp.SNIStart {
		t.Fatalf("no sample hello in %+v", resp.Preview)
	}
	var fake, real int
	for _, p := range resp.Hello {
		switch {
		case p.Step == "fake_hello":
			fake++
			if p.Len != len(config.FakeSNI2) {
				t.Errorf("fake hello of %d bytes, want the vk payload's %d", p.Len, len(config.FakeSNI2))
			}
		case !p.Fake:
			real += p.Len
		}
	}
	if fake != 1 || real != resp.HelloLen {
		t.Errorf("%d fake hellos and %d real bytes, want 1 and %d", fake, real, resp.HelloLen)
	}
}

func TestSetPreviewTakesTheTargetsFromTheDraft(t *testing.T) {
	cfg := config.NewConfig()
	saved := config.NewSetConfig()
	saved.Id, saved.Name, saved.Enabled = "s1", "saved", true
	saved.Targets.SNIDomains = []string{"example.org"}
	saved.Targets.DomainOnly = true
	saved.Targets.IPs = []string{"198.51.100.0/24"}
	saved.Targets.IpsToMatch = []string{"198.51.100.0/24"}
	cfg.Sets = append(cfg.Sets, &saved)
	api := &API{cfgPtr: testCfgPtr(&cfg)}

	draft := saved
	draft.Targets.IPs, draft.Targets.IpsToMatch = nil, nil
	rec, resp := postSetPreview(t, api, draft)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if resp.SynMatch != "never" {
		t.Errorf("syn_match %q for a domain-only draft without addresses, want never", resp.SynMatch)
	}
}

func TestSetPreviewRefusesOtherMethods(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	rec := httptest.NewRecorder()
	api.handleSetPreview(rec, httptest.NewRequest(http.MethodGet, "/api/sets/preview", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET answered %d, want 405", rec.Code)
	}
	rec = httptest.NewRecorder()
	api.handleSetPreview(rec, httptest.NewRequest(http.MethodPost, "/api/sets/preview", bytes.NewReader([]byte("{"))))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("broken JSON answered %d, want 400", rec.Code)
	}
}

func TestSetPreviewTakesTheUDPPortFilterFromTheDraft(t *testing.T) {
	cfg := config.NewConfig()
	saved := config.NewSetConfig()
	saved.Id, saved.Name, saved.Enabled = "s1", "saved", true
	saved.Targets.SNIDomains = []string{"example.org"}
	saved.UDP.Mode = config.UDPModeFake
	cfg.Sets = append(cfg.Sets, &saved)
	cfg.BuildSetPortRanges()
	api := &API{cfgPtr: testCfgPtr(&cfg)}

	for filter, want := range map[string]string{"": "domain", "443": "domain", "8443": "port_filter"} {
		draft := saved
		draft.UDP.DPortFilter = filter
		rec, resp := postSetPreview(t, api, draft)
		if rec.Code != http.StatusOK || resp.QUIC == nil {
			t.Fatalf("filter %q: status %d, quic %v", filter, rec.Code, resp.QUIC)
		}
		if resp.QUIC.Match != want {
			t.Errorf("filter %q: match %q, want %q", filter, resp.QUIC.Match, want)
		}
		if want == "domain" && len(resp.QUIC.Packets) < 2 {
			t.Errorf("filter %q: %d packets, want fakes and fragments", filter, len(resp.QUIC.Packets))
		}
	}
}

func TestSetPreviewDrawsATypedHostThatTheSetMatches(t *testing.T) {
	dest, _ := existingGeosite(t)
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg), geodataManager: geodat.NewGeodataManager(dest, "")}
	long := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 57) + ".org"
	cases := []struct {
		name, host, want string
		domains, geosite []string
	}{
		{"subdomain of a listed domain", "rr3---sn-4g5e6nsz.googlevideo.com", "rr3---sn-4g5e6nsz.googlevideo.com", []string{"googlevideo.com"}, nil},
		{"regexp entry", "rr5.example.org", "rr5.example.org", []string{"regexp:^rr[0-9]+\\.example\\.org$"}, nil},
		{"geosite category", "www.youtube.com", "www.youtube.com", nil, []string{"youtube"}},
		{"URL with scheme, port and path", "https://Media.Example.ORG:443/watch?v=1", "media.example.org", []string{"example.org"}, nil},
		{"non-ASCII name", "пример.рф", "xn--e1afmkfd.xn--p1ai", []string{"xn--p1ai"}, nil},
		{"longest host name", long, long, []string{"org"}, nil},
		{"set without domains", "anything.example.net", "anything.example.net", nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := config.NewSetConfig()
			set.Targets.SNIDomains = c.domains
			set.Targets.GeoSiteCategories = c.geosite
			set.UDP.Mode = config.UDPModeFake
			rec, resp := postSetPreviewHost(t, api, set, c.host)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if resp.Domain != c.want || resp.HostMatch != "" || resp.QUICHostMatch != "" {
				t.Fatalf("domain %q, host_match %q, quic_host_match %q; want %q drawn as matched", resp.Domain, resp.HostMatch, resp.QUICHostMatch, c.want)
			}
			if resp.SNIEnd-resp.SNIStart != len(c.want) || resp.Truncated {
				t.Errorf("hello SNI of %d bytes, truncated %v; want the %d-byte host", resp.SNIEnd-resp.SNIStart, resp.Truncated, len(c.want))
			}
			if resp.QUIC == nil || resp.QUIC.SNIEnd-resp.QUIC.SNIStart != len(c.want) || resp.QUIC.Truncated {
				t.Errorf("QUIC Initial %+v does not carry the %d-byte host", resp.QUIC, len(c.want))
			}
		})
	}
}

func TestSetPreviewSaysWhenTheSetDoesNotHandleATypedHost(t *testing.T) {
	dest, _ := existingGeosite(t)
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg), geodataManager: geodat.NewGeodataManager(dest, "")}
	cases := []struct {
		name, want, wantQUIC string
		edit                 func(*config.SetConfig)
	}{
		{"parent of a listed domain", nfq.HostMatchNone, nfq.HostMatchNone, func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.DomainOnly = []string{"video.example.org"}, true
		}},
		{"outside the geosite category", nfq.HostMatchNone, nfq.HostMatchNone, func(s *config.SetConfig) {
			s.Targets.GeoSiteCategories, s.Targets.DomainOnly = []string{"youtube"}, true
		}},
		{"addresses outside the TLS filter", nfq.HostMatchTLSFilter, nfq.HostMatchAddress, func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.IPs, s.Targets.TLSVersion = []string{"googlevideo.com"}, []string{"192.0.2.0/24"}, "1.2"
		}},
		{"learned addresses outside the TLS filter", nfq.HostMatchTLSFilter, nfq.HostMatchQUICBySNI, func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.TLSVersion = []string{"googlevideo.com"}, "1.2"
		}},
		{"learned addresses outside the TLS filter, packets duplicated", nfq.HostMatchLearned, nfq.HostMatchQUICBySNI, func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.TLSVersion = []string{"googlevideo.com"}, "1.2"
			s.TCP.Duplicate.Enabled, s.TCP.Duplicate.Count = true, 2
		}},
		{"block, learned addresses", nfq.HostMatchNone, nfq.HostMatchQUICBySNI, func(s *config.SetConfig) {
			s.Targets.SNIDomains = []string{"googlevideo.com"}
			s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock
		}},
		{"block, listed addresses", nfq.HostMatchAddress, nfq.HostMatchAddress, func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.IPs = []string{"googlevideo.com"}, []string{"192.0.2.0/24"}
			s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock
		}},
		{"proxy routing, learned addresses", nfq.HostMatchLearned, nfq.HostMatchQUICRefused, func(s *config.SetConfig) {
			s.Targets.SNIDomains = []string{"googlevideo.com"}
			s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeProxy
		}},
		{"proxy routing with UDP, learned addresses", nfq.HostMatchLearned, nfq.HostMatchQUICRouted, func(s *config.SetConfig) {
			s.Targets.SNIDomains = []string{"googlevideo.com"}
			s.Routing.Enabled, s.Routing.Mode, s.Routing.Upstream.UDP = true, config.RoutingModeProxy, true
		}},
		{"proxy routing, learned addresses outside the TLS filter", nfq.HostMatchLearned, nfq.HostMatchQUICRefused, func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.TLSVersion = []string{"googlevideo.com"}, "1.2"
			s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeProxy
		}},
		{"addresses learned for the set's domains", nfq.HostMatchLearned, nfq.HostMatchQUICBySNI, func(s *config.SetConfig) {
			s.Targets.SNIDomains = []string{"googlevideo.com"}
		}},
		{"addresses learned, QUIC matched by destination", nfq.HostMatchLearned, nfq.HostMatchLearned, func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.UDP.FilterQUIC = []string{"googlevideo.com"}, config.QUICFilterAll
		}},
		{"listed addresses", nfq.HostMatchAddress, nfq.HostMatchAddress, func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.IPs, s.Targets.DomainOnly = []string{"googlevideo.com"}, []string{"192.0.2.0/24"}, true
		}},
		{"geoip category", nfq.HostMatchAddress, nfq.HostMatchAddress, func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.GeoIpCategories, s.Targets.DomainOnly = []string{"googlevideo.com"}, []string{"google"}, true
		}},
		{"ASN", nfq.HostMatchAddress, nfq.HostMatchAddress, func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.ASNs, s.Targets.DomainOnly = []string{"googlevideo.com"}, []string{"AS15169"}, true
		}},
		{"collected addresses", nfq.HostMatchAddress, nfq.HostMatchAddress, func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.UseCollectedIPs, s.Targets.DomainOnly = []string{"googlevideo.com"}, true, true
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := config.NewSetConfig()
			c.edit(&set)
			rec, resp := postSetPreviewHost(t, api, set, "example.org")
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if resp.Domain != "example.org" || resp.HostMatch != c.want || resp.QUICHostMatch != c.wantQUIC {
				t.Fatalf("domain %q, host_match %q, quic_host_match %q; want example.org, %q, %q", resp.Domain, resp.HostMatch, resp.QUICHostMatch, c.want, c.wantQUIC)
			}
			if c.want != nfq.HostMatchNone && !resp.SynMatched {
				t.Errorf("SYN not matched; a connection to an address the set lists or learned is known at the SYN, address_known off")
			}
			if c.want == nfq.HostMatchTLSFilter && (len(resp.Hello) != 1 || resp.Strategy != "") {
				t.Errorf("a ClientHello outside the TLS filter drawn as %d packets with method %q, want one segment and none", len(resp.Hello), resp.Strategy)
			}
			if resp.OutsideTLS != (c.want == nfq.HostMatchTLSFilter) {
				t.Errorf("outside_tls_filter %v with host_match %q", resp.OutsideTLS, resp.HostMatch)
			}
		})
	}
}

func TestSetPreviewDrawsAConnectionOutsideTheTCPPortFilter(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	cases := []struct {
		name, host, filter, hostMatch, quicHostMatch string
		portFilter                                   bool
	}{
		{"sample host", "", "8443", "", "", true},
		{"listed host", "www.googlevideo.com", "8443", "", "", true},
		{"unlisted host", "example.org", "8443", "", nfq.HostMatchAddress, true},
		{"invalid host", "not a host", "8443", previewHostInvalid, "", true},
		{"443 in the filter", "example.org", "443,8443", nfq.HostMatchAddress, nfq.HostMatchAddress, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := config.NewSetConfig()
			set.Targets.SNIDomains, set.Targets.IPs = []string{"googlevideo.com"}, []string{"192.0.2.0/24"}
			set.TCP.SynFake, set.TCP.DPortFilter = true, c.filter
			rec, resp := postSetPreviewHost(t, api, set, c.host)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if resp.HostMatch != c.hostMatch || resp.QUICHostMatch != c.quicHostMatch {
				t.Errorf("host_match %q, quic_host_match %q; want %q, %q", resp.HostMatch, resp.QUICHostMatch, c.hostMatch, c.quicHostMatch)
			}
			if strings.Contains(rec.Body.String(), `"port_filter":true`) != c.portFilter {
				t.Fatalf("the response does not carry port_filter %v", c.portFilter)
			}
			if c.portFilter && (resp.SynMatched || len(resp.Syn) != 1 || len(resp.Hello) != 1 || resp.Strategy != "") {
				t.Errorf("drawn as %d SYN and %d ClientHello packets, SYN matched %v, method %q; want both unchanged", len(resp.Syn), len(resp.Hello), resp.SynMatched, resp.Strategy)
			}
		})
	}
}

func TestSetPreviewDrawsTheHelloOfASetWithoutDomainsOutsideItsTLSFilter(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	cases := []struct {
		name, host, tls, hostMatch string
		outside                    bool
	}{
		{"sample host", "", "1.2", "", true},
		{"typed host", "example.org", "1.2", "", true},
		{"invalid host", "not a host", "1.2", previewHostInvalid, true},
		{"filter 1.3", "", "1.3", "", false},
		{"no filter", "example.org", "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := config.NewSetConfig()
			set.Targets.IPs, set.Targets.TLSVersion = []string{"192.0.2.0/24"}, c.tls
			set.TCP.SynFake = true
			rec, resp := postSetPreviewHost(t, api, set, c.host)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if resp.HostMatch != c.hostMatch || resp.OutsideTLS != c.outside {
				t.Fatalf("host_match %q, outside_tls_filter %v; want %q, %v", resp.HostMatch, resp.OutsideTLS, c.hostMatch, c.outside)
			}
			if !resp.SynMatched || len(resp.Syn) != 2 {
				t.Errorf("SYN stage drawn as %d packets, matched %v; want the fake SYN and the SYN", len(resp.Syn), resp.SynMatched)
			}
			if strings.Contains(rec.Body.String(), `"outside_tls_filter":true`) != c.outside {
				t.Errorf("the response does not carry outside_tls_filter %v", c.outside)
			}
			if outside := len(resp.Hello) == 1 && resp.Strategy == ""; outside != c.outside {
				t.Errorf("ClientHello drawn as %d packets with method %q, outside the TLS filter %v", len(resp.Hello), resp.Strategy, c.outside)
			}
		})
	}
}

func TestSetPreviewLeavesGeositeAloneWithoutAGeositeFile(t *testing.T) {
	buf := &syncBuffer{}
	previous := log.Level(log.CurLevel.Load())
	log.Init(io.Discard, log.LevelInfo, true)
	log.StartCapture(buf)
	t.Cleanup(func() {
		log.StopCapture(buf)
		log.Init(os.Stderr, previous, true)
	})
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg), geodataManager: geodat.NewGeodataManager("", "")}
	set := config.NewSetConfig()
	set.Targets.GeoSiteCategories, set.Targets.DomainOnly = []string{"youtube", "discord"}, true
	rec, resp := postSetPreviewHost(t, api, set, "www.youtube.com")
	if rec.Code != http.StatusOK || resp.HostMatch != nfq.HostMatchNone || resp.QUICHostMatch != nfq.HostMatchNone {
		t.Fatalf("status %d, host_match %q, quic_host_match %q; want none for both", rec.Code, resp.HostMatch, resp.QUICHostMatch)
	}
	log.Flush()
	if strings.Contains(buf.String(), "geosite") {
		t.Errorf("preview logged about geosite: %s", buf.String())
	}
}

func TestSetPreviewRefusesATypedHostThatIsNotAHostName(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	set := config.NewSetConfig()
	set.Targets.SNIDomains = []string{"example.org"}
	for _, host := range []string{
		"192.0.2.1",
		"[2001:db8::1]",
		"192.0.2.1:443",
		"192.0.2.1.",
		"http://192.0.2.1./",
		"127.1",
		"0x7f.0.0.1",
		"localhost",
		"*.example.org",
		"exa mple.org",
		"a..example.org",
		strings.Repeat("a", 64) + ".example.org",
		strings.Repeat("a.", 126) + "org",
	} {
		rec, resp := postSetPreviewHost(t, api, set, host)
		if rec.Code != http.StatusOK {
			t.Fatalf("%q: status %d: %s", host, rec.Code, rec.Body.String())
		}
		if resp.HostMatch != previewHostInvalid || resp.QUICHostMatch != "" || resp.Domain != "example.org" {
			t.Errorf("%q: domain %q, host_match %q; want the set's domain drawn and invalid", host, resp.Domain, resp.HostMatch)
		}
	}
}

func TestSetPreviewWithoutAHostAnswersAsBefore(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	set := config.NewSetConfig()
	set.Targets.SNIDomains = []string{"example.org"}
	for _, host := range []string{"", "   "} {
		rec, resp := postSetPreviewHost(t, api, set, host)
		if rec.Code != http.StatusOK {
			t.Fatalf("%q: status %d", host, rec.Code)
		}
		if resp.Domain != "example.org" || strings.Contains(rec.Body.String(), "host_match") {
			t.Errorf("%q: domain %q, body carries host_match: %v", host, resp.Domain, strings.Contains(rec.Body.String(), "host_match"))
		}
	}
}

func TestSetPreviewDrawsAHostEscalatedToTheSet(t *testing.T) {
	addresses := func(s *config.SetConfig) {
		s.Targets.IPs, s.Targets.TLSVersion = []string{"192.0.2.0/24"}, "1.2"
	}
	ports := func(s *config.SetConfig) { s.TCP.DPortFilter, s.UDP.DPortFilter = "8443", "8443" }
	esc := nfq.HostMatchEscalated
	cases := []struct {
		name, host                                  string
		primary, backup                             func(*config.SetConfig)
		domain, hostMatch, quicHostMatch, escalated string
	}{
		{"typed host, backup without targets", "www.youtube.com", nil, nil, "www.youtube.com", esc, esc, "Primary"},
		{"empty host, backup without targets", "", nil, nil, "youtube.com", esc, esc, "Primary"},
		{"typed host, backup with addresses outside its TLS filter", "www.youtube.com", nil, addresses, "www.youtube.com", esc, esc, "Primary"},
		{"empty host, backup with addresses", "", nil, addresses, "www.example.com", "", "", ""},
		{"typed host, backup outside its Port Filters", "rr1.googlevideo.com", nil, ports, "rr1.googlevideo.com", esc, esc, "Primary"},
		{"empty host, backup outside its Port Filters", "", nil, ports, "youtube.com", esc, esc, "Primary"},
		{"host the backup lists after the primary", "www.youtube.com", nil, func(s *config.SetConfig) { s.Targets.SNIDomains = []string{"youtube.com"} }, "www.youtube.com", esc, esc, "Primary"},
		{"host the backup lists more specifically", "www.youtube.com", nil, func(s *config.SetConfig) { s.Targets.SNIDomains = []string{"www.youtube.com"} }, "www.youtube.com", "", "", ""},
		{"host the primary does not list", "example.org", nil, nil, "example.org", "", "", ""},
		{"backup without an id", "www.youtube.com", nil, func(s *config.SetConfig) { s.Id = "" }, "www.youtube.com", "", "", ""},
		{"new set and a primary that escalates nowhere", "www.youtube.com", func(s *config.SetConfig) { s.Escalate.To = "" }, func(s *config.SetConfig) { s.Id = "" }, "www.youtube.com", "", "", ""},
		{"saved copy of the set itself", "www.youtube.com", func(s *config.SetConfig) { s.Id = "backup" }, nil, "www.youtube.com", "", "", ""},
		{"primary turned off", "www.youtube.com", func(s *config.SetConfig) { s.Enabled = false }, nil, "www.youtube.com", "", "", ""},
		{"primary blocks", "www.youtube.com", func(s *config.SetConfig) { s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock }, nil, "www.youtube.com", "", "", ""},
		{"primary escalates to another set", "www.youtube.com", func(s *config.SetConfig) { s.Escalate.To = "other" }, nil, "www.youtube.com", "", "", ""},
		{"primary without 443 in its TCP Port Filter", "www.youtube.com", func(s *config.SetConfig) { s.TCP.DPortFilter = "8443" }, nil, "www.youtube.com", "", esc, "Primary"},
		{"primary without 443 in its UDP Port Filter", "www.youtube.com", func(s *config.SetConfig) { s.UDP.DPortFilter = "8443" }, nil, "www.youtube.com", esc, "", "Primary"},
		{"primary without 443 in either Port Filter", "", func(s *config.SetConfig) { s.TCP.DPortFilter, s.UDP.DPortFilter = "8443", "8443" }, nil, "www.example.com", "", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			primary := config.NewSetConfig()
			primary.Id, primary.Name, primary.Enabled = "primary", "Primary", true
			primary.Targets.SNIDomains, primary.Escalate.To = []string{"youtube.com", "googlevideo.com"}, "backup"
			if c.primary != nil {
				c.primary(&primary)
			}
			primary.Targets.DomainsToMatch = primary.Targets.SNIDomains
			cfg := config.NewConfig()
			cfg.Sets = []*config.SetConfig{&primary}
			api := &API{cfgPtr: testCfgPtr(&cfg)}
			backup := config.NewSetConfig()
			backup.Id, backup.Name = "backup", "Backup"
			backup.Fragmentation.Strategy, backup.Faking.SNI, backup.TCP.SynFake = "combo", true, true
			if c.backup != nil {
				c.backup(&backup)
			}
			rec, resp := postSetPreviewHost(t, api, backup, c.host)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if resp.Domain != c.domain || resp.HostMatch != c.hostMatch || resp.QUICHostMatch != c.quicHostMatch || resp.EscalatedFrom != c.escalated {
				t.Fatalf("domain %q, host_match %q, quic_host_match %q, escalated_from %q; want %q, %q, %q, %q",
					resp.Domain, resp.HostMatch, resp.QUICHostMatch, resp.EscalatedFrom, c.domain, c.hostMatch, c.quicHostMatch, c.escalated)
			}
			if c.escalated != "" && (resp.TakenBy != "" || resp.QUICTakenBy != "") {
				t.Errorf("taken_by %q, quic_taken_by %q for a host this set gets by escalation", resp.TakenBy, resp.QUICTakenBy)
			}
			if c.escalated != "" && !strings.Contains(rec.Body.String(), `"escalated_from":"Primary"`) {
				t.Errorf("the response does not name the escalating set: %s", rec.Body.String())
			}
			if c.hostMatch == esc && (resp.PortFilter || resp.OutsideTLS || resp.Strategy != "combo" || resp.SynMatch != nfq.SynMatchKnown) {
				t.Errorf("port filter %v, outside the TLS filter %v, method %q, SYN match %q; want the backup's strategy at a known address",
					resp.PortFilter, resp.OutsideTLS, resp.Strategy, resp.SynMatch)
			}
			if c.quicHostMatch == esc && (resp.QUIC == nil || resp.QUIC.Match != nfq.QUICMatchDomain || len(resp.QUIC.Packets) < 2) {
				t.Errorf("QUIC drawn as %+v, want the backup's fake packets", resp.QUIC)
			}
		})
	}
}

func TestSetPreviewEscalatesOnlyAHostTheEscalatingSetTakes(t *testing.T) {
	listsYouTube := func(s *config.SetConfig) { s.Targets.SNIDomains = []string{"youtube.com"} }
	cases := []struct {
		name, host        string
		order             []string
		backup, other     func(*config.SetConfig)
		domain, escalated string
		portFilter        bool
	}{
		{"backup with a Port Filter, saved after the primary", "www.youtube.com", []string{"primary", "backup"}, func(s *config.SetConfig) {
			listsYouTube(s)
			s.TCP.DPortFilter = "8443"
		}, nil, "www.youtube.com", "Primary", false},
		{"backup with a Port Filter, saved before the primary", "www.youtube.com", []string{"backup", "primary"}, func(s *config.SetConfig) {
			listsYouTube(s)
			s.TCP.DPortFilter = "8443"
		}, nil, "www.youtube.com", "Primary", false},
		{"backup outside its TLS filter, saved before the primary", "www.youtube.com", []string{"backup", "primary"}, func(s *config.SetConfig) {
			listsYouTube(s)
			s.Targets.TLSVersion = "1.2"
		}, nil, "www.youtube.com", "Primary", false},
		{"another set lists the host more specifically", "www.youtube.com", []string{"primary", "other", "backup"}, nil, func(s *config.SetConfig) {
			s.Targets.SNIDomains = []string{"www.youtube.com"}
		}, "www.youtube.com", "", false},
		{"another set lists the host before the primary", "www.youtube.com", []string{"other", "primary", "backup"}, nil, listsYouTube, "www.youtube.com", "", false},
		{"another set lists the sample before the primary", "", []string{"other", "primary", "backup"}, nil, listsYouTube, "www.example.com", "", false},
		{"another set lists the host after the primary", "www.youtube.com", []string{"primary", "other", "backup"}, nil, listsYouTube, "www.youtube.com", "Primary", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			primary, backup, other := config.NewSetConfig(), config.NewSetConfig(), config.NewSetConfig()
			primary.Id, primary.Name, primary.Enabled = "primary", "Primary", true
			primary.Targets.SNIDomains, primary.Escalate.To = []string{"youtube.com"}, "backup"
			backup.Id, backup.Name, backup.Enabled = "backup", "Backup", true
			backup.Fragmentation.Strategy, backup.Faking.SNI = "combo", true
			other.Id, other.Name, other.Enabled = "other", "Other", true
			if c.backup != nil {
				c.backup(&backup)
			}
			if c.other != nil {
				c.other(&other)
			}
			byId := map[string]*config.SetConfig{"primary": &primary, "backup": &backup, "other": &other}
			cfg := config.NewConfig()
			for _, id := range c.order {
				cfg.Sets = append(cfg.Sets, byId[id])
			}
			api := &API{cfgPtr: testCfgPtr(&cfg)}
			rec, resp := postSetPreviewHost(t, api, backup, c.host)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if resp.Domain != c.domain || resp.EscalatedFrom != c.escalated || resp.PortFilter != c.portFilter {
				t.Fatalf("domain %q, escalated_from %q, port filter %v; want %q, %q, %v", resp.Domain, resp.EscalatedFrom, resp.PortFilter, c.domain, c.escalated, c.portFilter)
			}
			if escalated := resp.HostMatch == nfq.HostMatchEscalated; escalated != (c.escalated != "") {
				t.Errorf("host_match %q, want escalated %v", resp.HostMatch, c.escalated != "")
			}
		})
	}
}

func TestSetPreviewTellsWhichSetTakesTheHost(t *testing.T) {
	lists := func(domains ...string) func(*config.SetConfig) {
		return func(s *config.SetConfig) { s.Targets.SNIDomains = domains }
	}
	also := func(mods ...func(*config.SetConfig)) func(*config.SetConfig) {
		return func(s *config.SetConfig) {
			for _, mod := range mods {
				mod(s)
			}
		}
	}
	const v4, v6 = "4", "6"
	version := func(v string) func(*config.SetConfig) { return func(s *config.SetConfig) { s.Targets.IPVersion = v } }
	device := func(s *config.SetConfig) { s.Targets.SourceDevices = []string{"aa:bb:cc:dd:ee:ff"} }
	addresses := func(s *config.SetConfig) { s.Targets.IPs = []string{"203.0.113.0/24"} }
	priority := func(s *config.SetConfig) { s.Targets.IPPriority = true }
	tls12 := func(s *config.SetConfig) { s.Targets.TLSVersion = "1.2" }
	blocks := func(interfaces ...string) func(*config.SetConfig) {
		return func(s *config.SetConfig) {
			s.Routing.Enabled, s.Routing.Mode, s.Routing.SourceInterfaces = true, config.RoutingModeBlock, interfaces
		}
	}
	cases := []struct {
		name         string
		order        []string
		draft, other func(*config.SetConfig)
		host         string
		tcp, quic    bool
	}{
		{"listed before the set", []string{"other", "draft"}, lists("youtube.com"), lists("youtube.com"), "", true, true},
		{"listed after the set", []string{"draft", "other"}, lists("youtube.com"), lists("youtube.com"), "", false, false},
		{"listed after the set, more specifically", []string{"draft", "other"}, lists("youtube.com"), lists("www.youtube.com"), "www.youtube.com", true, true},
		{"listed before the set, less specifically", []string{"other", "draft"}, lists("www.youtube.com"), lists("youtube.com"), "", false, false},
		{"listed before the set by a pattern", []string{"other", "draft"}, lists("youtube.com"), lists("regexp:you"), "", true, true},
		{"listed after the set by a pattern", []string{"draft", "other"}, lists("youtube.com"), lists("regexp:you"), "", false, false},
		{"listed before the set with any domain", []string{"other", "draft"}, lists("youtube.com"), lists("regexp:.*"), "", false, false},
		{"both by a pattern", []string{"other", "draft"}, lists("regexp:tube"), lists("regexp:you"), "www.youtube.com", true, true},
		{"a typed host that only the other set lists", []string{"draft", "other"}, lists("youtube.com"), lists("vk.com"), "vk.com", true, true},
		{"a typed host that no other set lists", []string{"other", "draft"}, lists("youtube.com"), lists("vk.com"), "ya.ru", false, false},
		{"a set without domains and a typed host", []string{"draft", "other"}, addresses, lists("vk.com"), "vk.com", true, true},
		{"a set that keeps its addresses", []string{"draft", "other"}, also(addresses, priority), lists("vk.com"), "vk.com", false, false},
		{"a set that would keep its addresses, listed after the other", []string{"other", "draft"}, also(addresses, priority), lists("vk.com"), "vk.com", true, true},
		{"a set limited to a device that keeps its addresses", []string{"other", "draft"}, also(addresses, priority, device), lists("vk.com"), "vk.com", false, false},
		{"address priority without addresses", []string{"draft", "other"}, also(lists("youtube.com"), priority), lists("vk.com"), "vk.com", true, true},
		{"address priority under a TLS filter", []string{"draft", "other"}, also(addresses, priority, tls12), lists("vk.com"), "vk.com", true, true},
		{"the default sample", []string{"other", "draft"}, addresses, lists("example.com"), "", false, false},
		{"a turned-off set", []string{"other", "draft"}, lists("youtube.com"), also(lists("youtube.com"), func(s *config.SetConfig) { s.Enabled = false }), "", false, false},
		{"a set limited to a device", []string{"other", "draft"}, lists("youtube.com"), also(lists("youtube.com"), device), "", false, false},
		{"a Block set", []string{"other", "draft"}, lists("youtube.com"), also(lists("youtube.com"), blocks()), "", true, true},
		{"a Block set limited to an interface", []string{"other", "draft"}, lists("youtube.com"), also(lists("youtube.com"), blocks("br1")), "", false, false},
		{"this set limited to a device", []string{"other", "draft"}, also(lists("youtube.com"), device), lists("youtube.com"), "", false, false},
		{"only TLS 1.2", []string{"other", "draft"}, lists("youtube.com"), also(lists("youtube.com"), tls12), "", false, false},
		{"only over IPv6", []string{"other", "draft"}, lists("youtube.com"), also(lists("youtube.com"), version(v6)), "", false, false},
		{"only over IPv4", []string{"other", "draft"}, lists("youtube.com"), also(lists("youtube.com"), version(v4)), "", true, true},
		{"over the only version of this set", []string{"other", "draft"}, also(lists("youtube.com"), version(v6)), lists("youtube.com"), "", true, true},
		{"a TCP Port Filter without 443", []string{"other", "draft"}, lists("youtube.com"), also(lists("youtube.com"), func(s *config.SetConfig) { s.TCP.DPortFilter = "80" }), "", false, true},
		{"a UDP Port Filter without 443", []string{"other", "draft"}, lists("youtube.com"), also(lists("youtube.com"), func(s *config.SetConfig) { s.UDP.DPortFilter = "50000-50100" }), "", true, false},
		{"a set that is not saved yet", []string{"other"}, lists("youtube.com"), lists("youtube.com"), "", false, false},
		{"a set that is not saved yet, less specific", []string{"other"}, lists("youtube.com"), lists("www.youtube.com"), "www.youtube.com", true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			draft, other := config.NewSetConfig(), config.NewSetConfig()
			draft.Id, draft.Name = "draft", "Draft"
			other.Id, other.Name, other.Enabled = "other", "Other", true
			c.draft(&draft)
			c.other(&other)
			saved := config.NewSetConfig()
			saved.Id, saved.Name, saved.Targets.SNIDomains = "draft", "Saved", []string{"saved.example.org"}
			cfg := config.NewConfig()
			for _, id := range c.order {
				cfg.Sets = append(cfg.Sets, map[string]*config.SetConfig{"draft": &saved, "other": &other}[id])
			}
			for _, s := range cfg.Sets {
				s.Targets.DomainsToMatch = s.Targets.SNIDomains
			}
			api := &API{cfgPtr: testCfgPtr(&cfg)}
			rec, resp := postSetPreviewHost(t, api, draft, c.host)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			want := func(taken bool) string {
				if taken {
					return "Other"
				}
				return ""
			}
			if resp.TakenBy != want(c.tcp) || resp.QUICTakenBy != want(c.quic) {
				t.Errorf("taken_by %q, quic_taken_by %q; want %q and %q", resp.TakenBy, resp.QUICTakenBy, want(c.tcp), want(c.quic))
			}
		})
	}
}

type previewSet struct {
	name, domain string
	mod          func(*config.SetConfig)
}

func previewConfigOf(ipv6 bool, sets ...previewSet) *config.Config {
	cfg := config.NewConfig()
	cfg.Queue.IPv6Enabled = ipv6
	for _, p := range sets {
		s := config.NewSetConfig()
		s.Id, s.Name, s.Enabled = strings.ToLower(p.name), p.name, true
		s.Targets.SNIDomains = []string{p.domain}
		if p.mod != nil {
			p.mod(&s)
		}
		s.Targets.DomainsToMatch = s.Targets.SNIDomains
		cfg.Sets = append(cfg.Sets, &s)
	}
	return &cfg
}

func TestSetPreviewPicksTheTakerAmongTheMostSpecificSetsAndHandledVersions(t *testing.T) {
	limited := func(s *config.SetConfig) { s.Targets.SourceDevices = []string{"aa:bb:cc:dd:ee:ff"} }
	version := func(v string) func(*config.SetConfig) { return func(s *config.SetConfig) { s.Targets.IPVersion = v } }
	dnsPorts := func(s *config.SetConfig) { s.TCP.DPortFilter, s.UDP.DPortFilter = "53", "53" }
	draft := previewSet{"Draft", "youtube.com", nil}
	for _, c := range []struct {
		name  string
		ipv6  bool
		sets  []previewSet
		host  string
		taken string
	}{
		{"a set for one device lists the host most specifically", false, []previewSet{{"Kids", "www.youtube.com", limited}, {"Video", "youtube.com", nil}, {"Draft", "vk.com", nil}}, "www.youtube.com", ""},
		{"a set for one device lists the host as specifically", false, []previewSet{{"Kids", "youtube.com", limited}, {"Video", "youtube.com", nil}, {"Draft", "vk.com", nil}}, "www.youtube.com", "Video"},
		{"an IPv4 set first, IPv6 off", false, []previewSet{{"Four", "youtube.com", version("4")}, draft}, "", "Four"},
		{"an IPv4 set first, IPv6 on", true, []previewSet{{"Four", "youtube.com", version("4")}, draft}, "", ""},
		{"an IPv6 set first, IPv6 on", true, []previewSet{{"Six", "youtube.com", version("6")}, draft}, "", ""},
		{"a set for each version first", true, []previewSet{{"Six", "youtube.com", version("6")}, {"Four", "youtube.com", version("4")}, draft}, "", "Four"},
		{"a set without port 443 first", false, []previewSet{{"DNS", "youtube.com", dnsPorts}, draft}, "", ""},
		{"a set without port 443 before another set", false, []previewSet{{"DNS", "youtube.com", dnsPorts}, {"Video", "youtube.com", nil}, draft}, "", "Video"},
		{"this set without port 443 before another set", false, []previewSet{{"Video", "vk.com", nil}, {"Draft", "vk.com", dnsPorts}}, "vk.com", "Video"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := previewConfigOf(c.ipv6, c.sets...)
			api := &API{cfgPtr: testCfgPtr(cfg)}
			rec, resp := postSetPreviewHost(t, api, *cfg.Sets[len(cfg.Sets)-1], c.host)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if resp.TakenBy != c.taken || resp.QUICTakenBy != c.taken {
				t.Errorf("taken_by %q, quic_taken_by %q; want %q", resp.TakenBy, resp.QUICTakenBy, c.taken)
			}
		})
	}
}

func TestSetPreviewNamesATakerPerProtocolAndDrawsTheEscalationBelowASetForAnotherPort(t *testing.T) {
	ports := func(tcp, udp string) func(*config.SetConfig) {
		return func(s *config.SetConfig) { s.TCP.DPortFilter, s.UDP.DPortFilter = tcp, udp }
	}
	cfg := previewConfigOf(false, previewSet{"Web", "youtube.com", ports("443", "53")}, previewSet{"Quic", "youtube.com", ports("53", "443")}, previewSet{"Draft", "youtube.com", nil})
	_, resp := postSetPreviewHost(t, &API{cfgPtr: testCfgPtr(cfg)}, *cfg.Sets[2], "")
	if resp.TakenBy != "Web" || resp.QUICTakenBy != "Quic" {
		t.Errorf("taken_by %q, quic_taken_by %q; want Web and Quic", resp.TakenBy, resp.QUICTakenBy)
	}

	cfg = previewConfigOf(false, previewSet{"Draft", "youtube.com", ports("53", "443")}, previewSet{"Video", "youtube.com", nil})
	_, resp = postSetPreviewHost(t, &API{cfgPtr: testCfgPtr(cfg)}, *cfg.Sets[0], "")
	if resp.TakenBy != "" || resp.QUICTakenBy != "" || !resp.PortFilter {
		t.Errorf("a set first in the list: taken_by %q, quic_taken_by %q, port filter %v; want only the port filter", resp.TakenBy, resp.QUICTakenBy, resp.PortFilter)
	}

	toBackup := func(s *config.SetConfig) { s.Escalate.To = "backup" }
	cfg = previewConfigOf(false, previewSet{"DNS", "youtube.com", ports("53", "53")}, previewSet{"Primary", "youtube.com", toBackup}, previewSet{"Backup", "backup.example", nil})
	_, resp = postSetPreviewHost(t, &API{cfgPtr: testCfgPtr(cfg)}, *cfg.Sets[2], "youtube.com")
	if resp.EscalatedFrom != "Primary" || resp.HostMatch != nfq.HostMatchEscalated {
		t.Errorf("escalated from %q (%s), want Primary", resp.EscalatedFrom, resp.HostMatch)
	}

	blocks := func(s *config.SetConfig) { s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock }
	for _, block := range []bool{false, true} {
		for _, below := range []bool{false, true} {
			quic := previewSet{"Quic", "youtube.com", func(s *config.SetConfig) {
				ports("53", "443")(s)
				if block {
					blocks(s)
				}
			}}
			sets := []previewSet{quic, {"Primary", "youtube.com", toBackup}, {"Backup", "backup.example", nil}}
			if below {
				sets = []previewSet{{"Primary", "youtube.com", func(s *config.SetConfig) {
					ports("", "8443")(s)
					toBackup(s)
				}}, quic, {"Backup", "backup.example", nil}}
			}
			cfg = previewConfigOf(false, sets...)
			_, resp = postSetPreviewHost(t, &API{cfgPtr: testCfgPtr(cfg)}, *cfg.Sets[2], "youtube.com")
			quicMatch, quicTaker := nfq.HostMatchEscalated, ""
			if block {
				quicMatch, quicTaker = nfq.HostMatchQUICBySNI, "Quic"
			}
			if resp.EscalatedFrom != "Primary" || resp.HostMatch != nfq.HostMatchEscalated || resp.QUICHostMatch != quicMatch || resp.QUICTakenBy != quicTaker {
				t.Errorf("another set for QUIC, below %v, blocking %v: escalated from %q (%q), quic_host_match %q, quic_taken_by %q; want Primary, %q and %q",
					below, block, resp.EscalatedFrom, resp.HostMatch, resp.QUICHostMatch, resp.QUICTakenBy, quicMatch, quicTaker)
			}
		}
	}

	cfg = previewConfigOf(false, previewSet{"Backup", "youtube.com", func(s *config.SetConfig) {
		ports("53", "443")(s)
		blocks(s)
	}}, previewSet{"Primary", "youtube.com", toBackup})
	_, resp = postSetPreviewHost(t, &API{cfgPtr: testCfgPtr(cfg)}, *cfg.Sets[0], "youtube.com")
	if resp.EscalatedFrom != "Primary" || resp.QUICTakenBy != "" || resp.QUIC.Route != "blocked" {
		t.Errorf("a backup that blocks QUIC itself: escalated from %q, quic_taken_by %q, QUIC route %q; want Primary, nobody and blocked", resp.EscalatedFrom, resp.QUICTakenBy, resp.QUIC.Route)
	}

	cfg = previewConfigOf(false, previewSet{"Primary", "youtube.com", func(s *config.SetConfig) {
		ports("", "8443")(s)
		toBackup(s)
	}}, previewSet{"Backup", "youtube.com", nil})
	_, resp = postSetPreviewHost(t, &API{cfgPtr: testCfgPtr(cfg)}, *cfg.Sets[1], "youtube.com")
	if resp.EscalatedFrom != "Primary" || resp.HostMatch != nfq.HostMatchEscalated || resp.QUICHostMatch != "" || resp.QUICTakenBy != "" {
		t.Errorf("a backup that takes the QUIC itself: escalated from %q (%q), quic_host_match %q, quic_taken_by %q; want Primary for TCP and nothing for QUIC", resp.EscalatedFrom, resp.HostMatch, resp.QUICHostMatch, resp.QUICTakenBy)
	}

	cfg = previewConfigOf(false, previewSet{"Backup", "", func(s *config.SetConfig) {
		s.Targets.SNIDomains, s.Targets.IPs, s.Targets.IPPriority = nil, []string{"203.0.113.0/24"}, true
	}}, previewSet{"Quic", "youtube.com", func(s *config.SetConfig) {
		ports("53", "443")(s)
		blocks(s)
	}}, previewSet{"Primary", "youtube.com", toBackup})
	_, resp = postSetPreviewHost(t, &API{cfgPtr: testCfgPtr(cfg)}, *cfg.Sets[0], "youtube.com")
	if resp.EscalatedFrom != "Primary" || resp.QUICTakenBy != "" {
		t.Errorf("a backup that keeps its own addresses: escalated from %q, quic_taken_by %q; want Primary and nobody", resp.EscalatedFrom, resp.QUICTakenBy)
	}

	cfg = previewConfigOf(false, previewSet{"Web", "youtube.com", ports("443", "53")}, previewSet{"Primary", "youtube.com", toBackup}, previewSet{"Backup", "backup.example", nil})
	_, resp = postSetPreviewHost(t, &API{cfgPtr: testCfgPtr(cfg)}, *cfg.Sets[2], "youtube.com")
	if resp.EscalatedFrom != "" || resp.TakenBy != "Web" {
		t.Errorf("with another set for HTTPS: escalated from %q, taken by %q; want no escalation and Web", resp.EscalatedFrom, resp.TakenBy)
	}
}

func TestSetPreviewAnswersTheSameForItsOwnDomainTypedOrNot(t *testing.T) {
	ports := func(s *config.SetConfig) { s.TCP.DPortFilter = "8443" }
	cfg := previewConfigOf(false, previewSet{"Primary", "youtube.com", func(s *config.SetConfig) { s.Escalate.To = "backup" }}, previewSet{"Backup", "youtube.com", ports})
	api := &API{cfgPtr: testCfgPtr(cfg)}
	for _, host := range []string{"", "youtube.com"} {
		rec, resp := postSetPreviewHost(t, api, *cfg.Sets[1], host)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if resp.HostMatch != nfq.HostMatchEscalated || resp.EscalatedFrom != "Primary" || resp.TakenBy != "" || resp.QUICTakenBy != "" || resp.PortFilter {
			t.Errorf("host %q: host_match %q from %q, taken_by %q, quic_taken_by %q, port filter %v; want the escalated connection", host, resp.HostMatch, resp.EscalatedFrom, resp.TakenBy, resp.QUICTakenBy, resp.PortFilter)
		}
	}
	rec, resp := postSetPreviewHost(t, api, *cfg.Sets[1], "not a host")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if resp.HostMatch != previewHostInvalid || resp.Domain != "youtube.com" || resp.PortFilter || resp.EscalatedFrom != "Primary" {
		t.Errorf("not a host: host_match %q, domain %q, port filter %v, escalated_from %q; want the drawing of an empty host marked invalid", resp.HostMatch, resp.Domain, resp.PortFilter, resp.EscalatedFrom)
	}
}

func TestSetPreviewDrawsAnInternationalDomainTheWayABrowserSendsIt(t *testing.T) {
	cfg := previewConfigOf(false, previewSet{"Draft", "\u043f\u0440\u0438\u043c\u0435\u0440.\u0440\u0444", nil})
	api := &API{cfgPtr: testCfgPtr(cfg)}
	rec, resp := postSetPreviewHost(t, api, *cfg.Sets[0], "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	const ascii = "xn--e1afmkfd.xn--p1ai"
	if resp.Domain != ascii || resp.SNI != ascii || resp.SNIEnd-resp.SNIStart != len(ascii) {
		t.Errorf("domain %q, sni %q in %d bytes; want %q", resp.Domain, resp.SNI, resp.SNIEnd-resp.SNIStart, ascii)
	}
	if api.engineMatcher().SetHasDomain("draft", ascii) || resp.HostMatch != nfq.HostMatchLearned {
		t.Errorf("host_match %q; the engine does not match the ASCII name against an entry in Cyrillic letters, so the set takes it at learned addresses only", resp.HostMatch)
	}
}

func TestSetPreviewHoldsTheDrawOfASeed(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	set := config.NewSetConfig()
	set.Fragmentation.Strategy, set.Fragmentation.MiddleSNI = "tcp", false
	set.Fragmentation.SNIPosition, set.Fragmentation.SNIPositionMax = 1, 400
	raw, _ := json.Marshal(set)
	draw := func(seed int64) string {
		body, _ := json.Marshal(SetPreviewRequest{Set: raw, Seed: seed})
		rec := httptest.NewRecorder()
		api.handleSetPreview(rec, httptest.NewRequest(http.MethodPost, "/api/sets/preview", bytes.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	seen := map[string]bool{}
	for seed := int64(1); seed <= 20; seed++ {
		first := draw(seed)
		if draw(seed) != first {
			t.Fatalf("seed %d gave two different drawings", seed)
		}
		seen[first] = true
	}
	if len(seen) < 2 {
		t.Error("20 seeds gave one drawing")
	}
}

func TestSetPreviewEscalatesAHostThePrimaryTakesForSomeDevice(t *testing.T) {
	listsYouTube := func(s *config.SetConfig) { s.Targets.SNIDomains = []string{"youtube.com"} }
	scoped := func(s *config.SetConfig) { s.Targets.SourceDevices = []string{"aa:bb:cc:dd:ee:ff"} }
	devices := func(exclude bool, macs ...string) func(*config.SetConfig) {
		return func(s *config.SetConfig) { s.Targets.SourceDevices, s.Targets.SourceDevicesExclude = macs, exclude }
	}
	addresses := func(entry string) func(*config.SetConfig) {
		return func(s *config.SetConfig) { s.Targets.SourceIPs = []string{entry} }
	}
	pair := []string{"primary", "backup"}
	cases := []struct {
		name                   string
		order                  []string
		primary, backup, other func(*config.SetConfig)
		ipv4Only, escalated    bool
	}{
		{name: "an IPv6-only set lists the host before the primary", order: []string{"other", "primary", "backup"}, other: func(s *config.SetConfig) {
			listsYouTube(s)
			s.Targets.IPVersion = "6"
		}, escalated: true},
		{name: "an IPv6-only primary lists the host before another set", order: []string{"primary", "other", "backup"}, primary: func(s *config.SetConfig) {
			s.Targets.IPVersion = "6"
		}, other: listsYouTube, escalated: true},
		{name: "an IPv6-only primary with IPv6 off", order: []string{"primary", "other", "backup"}, primary: func(s *config.SetConfig) {
			s.Targets.IPVersion = "6"
		}, other: listsYouTube, ipv4Only: true},
		{name: "a set scoped to a device lists the host more specifically", order: []string{"primary", "other", "backup"}, other: func(s *config.SetConfig) {
			s.Targets.SNIDomains = []string{"www.youtube.com"}
			scoped(s)
		}},
		{name: "a Block set limited to an interface lists the host before the primary", order: []string{"other", "primary", "backup"}, other: func(s *config.SetConfig) {
			listsYouTube(s)
			s.Routing.Enabled, s.Routing.Mode, s.Routing.SourceInterfaces = true, config.RoutingModeBlock, []string{"br1"}
		}, escalated: true},
		{name: "a set scoped to a device lists the host before the primary", order: []string{"other", "primary", "backup"}, other: func(s *config.SetConfig) {
			listsYouTube(s)
			scoped(s)
		}, escalated: true},
		{name: "the primary is scoped to a device after a set that lists the host", order: []string{"other", "primary", "backup"}, primary: scoped, other: listsYouTube, escalated: true},
		{name: "the backup is scoped to a device and lists the host after the primary", order: []string{"primary", "backup"}, backup: func(s *config.SetConfig) {
			listsYouTube(s)
			scoped(s)
		}},
		{name: "the two sets are limited to different devices", order: pair, primary: scoped, backup: devices(false, "11:22:33:44:55:66")},
		{name: "the two sets are limited to devices and share one", order: pair, primary: scoped, backup: devices(false, "11:22:33:44:55:66", "AA:BB:CC:DD:EE:FF"), escalated: true},
		{name: "the backup leaves out the only device of the primary", order: pair, primary: scoped, backup: devices(true, "aa:bb:cc:dd:ee:ff")},
		{name: "the primary leaves out the only device of the backup", order: pair, primary: devices(true, "aa:bb:cc:dd:ee:ff"), backup: scoped},
		{name: "each set leaves out another device", order: pair, primary: devices(true, "aa:bb:cc:dd:ee:ff"), backup: devices(true, "11:22:33:44:55:66"), escalated: true},
		{name: "only the backup is limited to a device", order: pair, backup: scoped, escalated: true},
		{name: "the source addresses of the two sets do not meet", order: pair, primary: addresses("192.168.1.10-192.168.1.20"), backup: addresses("192.168.1.64/26")},
		{name: "the source addresses of the two sets meet", order: pair, primary: addresses("192.168.1.10-192.168.1.20"), backup: addresses("192.168.1.16/28"), escalated: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			primary, backup, other := config.NewSetConfig(), config.NewSetConfig(), config.NewSetConfig()
			primary.Id, primary.Name, primary.Enabled = "primary", "Primary", true
			primary.Targets.SNIDomains, primary.Escalate.To = []string{"youtube.com"}, "backup"
			backup.Id, backup.Name, backup.Enabled = "backup", "Backup", true
			backup.Fragmentation.Strategy = "combo"
			other.Id, other.Name, other.Enabled = "other", "Other", true
			for set, change := range map[*config.SetConfig]func(*config.SetConfig){&primary: c.primary, &backup: c.backup, &other: c.other} {
				if change != nil {
					change(set)
				}
			}
			byId := map[string]*config.SetConfig{"primary": &primary, "backup": &backup, "other": &other}
			cfg := config.NewConfig()
			cfg.Queue.IPv6Enabled = !c.ipv4Only
			for _, id := range c.order {
				cfg.Sets = append(cfg.Sets, byId[id])
			}
			api := &API{cfgPtr: testCfgPtr(&cfg)}
			rec, resp := postSetPreviewHost(t, api, backup, "www.youtube.com")
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if escalated := resp.HostMatch == nfq.HostMatchEscalated; escalated != c.escalated || escalated != (resp.EscalatedFrom == "Primary") {
				t.Errorf("host_match %q, escalated_from %q; want escalated %v", resp.HostMatch, resp.EscalatedFrom, c.escalated)
			}
		})
	}
}

func TestSetPreviewDrawsTheFirstDomainThePrimaryTakesAsTheSample(t *testing.T) {
	other, primary := config.NewSetConfig(), config.NewSetConfig()
	other.Id, other.Name, other.Enabled = "other", "Other", true
	other.Targets.SNIDomains = []string{"youtube.com"}
	primary.Id, primary.Name, primary.Enabled = "primary", "Primary", true
	primary.Targets.SNIDomains, primary.Escalate.To = []string{"youtube.com", "regexp:^x\\.org$", "googlevideo.com"}, "backup"
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{&other, &primary}
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	backup := config.NewSetConfig()
	backup.Id, backup.Name, backup.Fragmentation.Strategy = "backup", "Backup", "combo"
	rec, resp := postSetPreviewHost(t, api, backup, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if resp.Domain != "googlevideo.com" || resp.HostMatch != nfq.HostMatchEscalated || resp.EscalatedFrom != "Primary" {
		t.Errorf("domain %q, host_match %q, escalated_from %q; want googlevideo.com escalated from Primary", resp.Domain, resp.HostMatch, resp.EscalatedFrom)
	}
}

func TestSetPreviewTakesTheSampleFromTheGeositeCategoriesOfThePrimary(t *testing.T) {
	path, _ := existingGeosite(t)
	for want, manual := range map[string][]string{
		"youtube.com":     {"regexp:^x\\.org$"},
		"googlevideo.com": {"googlevideo.com"},
	} {
		primary := config.NewSetConfig()
		primary.Id, primary.Name, primary.Enabled = "primary", "Primary", true
		primary.Targets.SNIDomains, primary.Targets.GeoSiteCategories, primary.Escalate.To = manual, []string{"youtube"}, "backup"
		cfg := config.NewConfig()
		cfg.Sets = []*config.SetConfig{&primary}
		api := &API{cfgPtr: testCfgPtr(&cfg), geodataManager: geodat.NewGeodataManager(path, "")}
		backup := config.NewSetConfig()
		backup.Id, backup.Name, backup.Fragmentation.Strategy = "backup", "Backup", "combo"
		backup.Routing.Enabled, backup.Routing.Mode = true, config.RoutingModeProxy
		rec, resp := postSetPreviewHost(t, api, backup, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if resp.Domain != want || resp.HostMatch != nfq.HostMatchEscalated || resp.EscalatedFrom != "Primary" || !resp.Routed {
			t.Errorf("domain %q, host_match %q, escalated_from %q, routed %v; want %s escalated from Primary and routed", resp.Domain, resp.HostMatch, resp.EscalatedFrom, resp.Routed, want)
		}
	}
}

func TestSetPreviewRoutesAConnectionEscalatedToARoutingSetWithoutTargets(t *testing.T) {
	primary := config.NewSetConfig()
	primary.Id, primary.Name, primary.Enabled = "primary", "Primary", true
	primary.Targets.SNIDomains, primary.Escalate.To = []string{"youtube.com"}, "backup"
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{&primary}
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	backup := config.NewSetConfig()
	backup.Id, backup.Name = "backup", "Backup"
	backup.Fragmentation.Strategy, backup.TCP.SynFake = "combo", true
	backup.Routing.Enabled, backup.Routing.Mode = true, config.RoutingModeProxy
	for _, host := range []string{"", "www.youtube.com"} {
		rec, resp := postSetPreviewHost(t, api, backup, host)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if resp.HostMatch != nfq.HostMatchEscalated || !resp.Routed {
			t.Errorf("host %q: host_match %q, routed %v; want the escalated connection routed", host, resp.HostMatch, resp.Routed)
		}
	}
	other := config.NewSetConfig()
	other.Id, other.Name, other.Enabled = "other", "Other", true
	other.Targets.SNIDomains = []string{"googlevideo.com"}
	cfg.Sets = append(cfg.Sets, &other)
	for _, host := range []string{"example.org", "rr1.googlevideo.com"} {
		rec, resp := postSetPreviewHost(t, api, backup, host)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if resp.HostMatch == nfq.HostMatchEscalated || resp.Routed {
			t.Errorf("host %q: host_match %q, routed %v; want a host nothing escalates left unrouted", host, resp.HostMatch, resp.Routed)
		}
	}
}

func TestSetPreviewFollowsAnEscalationChainFromTheSetThatTakesTheHost(t *testing.T) {
	const host = "video.example.org"
	routes := func(s *config.SetConfig) { s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeProxy }
	device := func(mac string) func(*config.SetConfig) {
		return func(s *config.SetConfig) { s.Targets.SourceDevices = []string{mac} }
	}
	const phone, tv = "aa:bb:cc:dd:ee:ff", "11:22:33:44:55:66"
	for _, c := range []struct {
		name      string
		sets      int
		mods      map[int]func(*config.SetConfig)
		tcp, quic bool
	}{
		{"three sets", 3, nil, true, true},
		{"four sets", 4, nil, true, true},
		{"as many steps as the engine takes", nfq.MaxEscalationHops + 1, nil, true, true},
		{"one step more than the engine takes", nfq.MaxEscalationHops + 2, nil, false, false},
		{"a turned-off step", 3, map[int]func(*config.SetConfig){1: func(s *config.SetConfig) { s.Enabled = false }}, false, false},
		{"a step that blocks", 3, map[int]func(*config.SetConfig){1: func(s *config.SetConfig) { s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock }}, false, false},
		{"a step that routes", 3, map[int]func(*config.SetConfig){1: routes}, true, true},
		{"a step for another device than the first set", 4, map[int]func(*config.SetConfig){0: device(phone), 2: device(tv)}, false, false},
		{"two steps for different devices", 4, map[int]func(*config.SetConfig){1: device(phone), 2: device(tv)}, false, false},
		{"every step for one device", 3, map[int]func(*config.SetConfig){0: device(phone), 1: device(phone), 2: device(phone)}, true, true},
		{"a step with Port Filters", 3, map[int]func(*config.SetConfig){1: func(s *config.SetConfig) { s.TCP.DPortFilter, s.UDP.DPortFilter = "8443", "8443" }}, true, true},
		{"the first set with a UDP Port Filter", 3, map[int]func(*config.SetConfig){0: func(s *config.SetConfig) { s.UDP.DPortFilter = "8443" }}, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var sets []previewSet
			for i := range c.sets {
				sets = append(sets, previewSet{fmt.Sprintf("Step%d", i), host, func(s *config.SetConfig) {
					if i > 0 {
						s.Targets.SNIDomains = nil
					}
					if s.Escalate.To = fmt.Sprintf("step%d", i+1); i == c.sets-1 {
						s.Escalate.To = ""
						routes(s)
					}
					if mod := c.mods[i]; mod != nil {
						mod(s)
					}
				}})
			}
			cfg := previewConfigOf(false, sets...)
			api := &API{cfgPtr: testCfgPtr(cfg)}
			want := func(on bool, value string) string {
				if on {
					return value
				}
				return ""
			}
			for _, typed := range []string{"", host} {
				rec, resp := postSetPreviewHost(t, api, *cfg.Sets[c.sets-1], typed)
				if rec.Code != http.StatusOK {
					t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
				}
				if resp.HostMatch != want(c.tcp, nfq.HostMatchEscalated) || resp.QUICHostMatch != want(c.quic, nfq.HostMatchEscalated) || resp.EscalatedFrom != want(c.tcp, "Step0") || resp.Routed != c.tcp {
					t.Errorf("host %q: host_match %q, quic_host_match %q, escalated_from %q, routed %v; want TCP escalated %v and QUIC %v from Step0", typed, resp.HostMatch, resp.QUICHostMatch, resp.EscalatedFrom, resp.Routed, c.tcp, c.quic)
				}
				if c.tcp && (resp.TakenBy != "" || resp.QUICTakenBy != "") {
					t.Errorf("host %q: taken_by %q, quic_taken_by %q for a host this set gets by escalation", typed, resp.TakenBy, resp.QUICTakenBy)
				}
			}
		})
	}
}

func TestSetPreviewReadsThePortFiltersTheWaySavingWritesThem(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	for _, c := range []struct {
		filter    string
		leavesOut bool
	}{
		{"8000:9000", true},
		{"8000 - 9000", true},
		{"443-443,8443", true},
		{"8443-8443", false},
		{"80,443:500", false},
		{"80, 443 - 500", false},
	} {
		t.Run(c.filter, func(t *testing.T) {
			saved := config.ParsePortRanges(utils.ValidatePorts(c.filter))
			if takes := len(saved) == 0 || slices.ContainsFunc(saved, func(r config.PortRange) bool { return r.Min <= 443 && 443 <= r.Max }); takes == c.leavesOut {
				t.Fatalf("setup: the saved filter %v takes 443 %v", saved, takes)
			}
			set := config.NewSetConfig()
			set.Targets.IPs = []string{"192.0.2.0/24"}
			set.TCP.SynFake, set.TCP.DPortFilter, set.UDP.DPortFilter = true, c.filter, c.filter
			rec, resp := postSetPreview(t, api, set)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if resp.PortFilter != c.leavesOut {
				t.Errorf("TCP drawn outside the Port Filter %v, want %v", resp.PortFilter, c.leavesOut)
			}
			if resp.QUIC == nil || (resp.QUIC.Match == nfq.QUICMatchPortFilter) != c.leavesOut {
				t.Errorf("QUIC drawn as %+v, want outside the Port Filter %v", resp.QUIC, c.leavesOut)
			}
		})
	}
}

func TestSetPreviewClearsEveryVerdictOutsideTheTCPPortFilter(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	for _, c := range []struct {
		name  string
		mod   func(*config.SetConfig)
		match string
	}{
		{"outside the TLS filter", func(s *config.SetConfig) { s.Targets.IPs, s.Targets.TLSVersion = []string{"192.0.2.0/24"}, "1.2" }, nfq.HostMatchTLSFilter},
		{"learned address", nil, nfq.HostMatchLearned},
	} {
		t.Run(c.name, func(t *testing.T) {
			set := config.NewSetConfig()
			set.Targets.SNIDomains = []string{"googlevideo.com"}
			if c.mod != nil {
				c.mod(&set)
			}
			probe := set
			previewTargets(&probe)
			if tcp, _ := nfq.PreviewUnlistedHost(&probe); tcp != c.match {
				t.Fatalf("setup: the host is %q without a Port Filter, want %q", tcp, c.match)
			}
			set.TCP.DPortFilter = "8443"
			rec, resp := postSetPreviewHost(t, api, set, "example.org")
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if resp.HostMatch != "" || resp.OutsideTLS || !resp.PortFilter {
				t.Errorf("host_match %q, outside the TLS filter %v, port filter %v; want only the port filter", resp.HostMatch, resp.OutsideTLS, resp.PortFilter)
			}
		})
	}
}

func TestSetPreviewDrawsABlockSetThatListsOnlyDomainsByItsPortFilters(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	for _, c := range []struct {
		tcp, udp                string
		tcpBlocked, quicBlocked bool
	}{
		{"", "", true, true},
		{"8443", "", false, true},
		{"", "8443", true, false},
	} {
		t.Run(c.tcp+"/"+c.udp, func(t *testing.T) {
			set := config.NewSetConfig()
			set.Targets.SNIDomains = []string{"youtube.com"}
			set.Routing.Enabled, set.Routing.Mode = true, config.RoutingModeBlock
			set.TCP.DPortFilter, set.UDP.DPortFilter = c.tcp, c.udp
			rec, resp := postSetPreview(t, api, set)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if resp.Blocked != c.tcpBlocked || resp.PortFilter == c.tcpBlocked {
				t.Errorf("blocked %v, port filter %v; want blocked %v", resp.Blocked, resp.PortFilter, c.tcpBlocked)
			}
			if resp.QUIC == nil || (resp.QUIC.Route == nfq.QUICRouteBlocked) != c.quicBlocked {
				t.Errorf("QUIC drawn as %+v, want blocked %v", resp.QUIC, c.quicBlocked)
			}
			for host, want := range map[string]string{"www.youtube.com": "", "example.org": nfq.HostMatchNone, "not a host": previewHostInvalid} {
				if _, typed := postSetPreviewHost(t, api, set, host); typed.HostMatch != want {
					t.Errorf("%s: host_match %q, want %q", host, typed.HostMatch, want)
				}
			}
		})
	}
}

func TestSetPreviewTellsHowManyBytesTheQUICFakesAreCutFrom(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "captures"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "captures", "quic_sample.bin"), bytes.Repeat([]byte{0xc3}, 300), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.NewConfig()
	cfg.ConfigPath = filepath.Join(dir, "b4.json")
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	for _, c := range []struct {
		file string
		want int
	}{
		{"", 0},
		{config.FakePayloadAutoQUIC, 0},
		{config.FakePayloadAutoSTUN, 0},
		{config.FakePayloadPreset1, len(config.FakeQUIC1)},
		{config.FakePayloadPreset2, len(config.FakeQUIC2)},
		{"captures/quic_sample.bin", 300},
		{"captures/missing.bin", 0},
	} {
		set := config.NewSetConfig()
		set.Targets.SNIDomains = []string{"example.org"}
		set.UDP.Mode = config.UDPModeFake
		set.UDP.FakeLen = 64
		set.UDP.FakePayloadFile = c.file
		rec, resp := postSetPreview(t, api, set)
		if rec.Code != http.StatusOK || resp.QUIC == nil {
			t.Fatalf("%q: status %d, quic %v", c.file, rec.Code, resp.QUIC)
		}
		if resp.QUIC.FakePayloadLen != c.want {
			t.Errorf("%q: fake_payload_len %d, want %d", c.file, resp.QUIC.FakePayloadLen, c.want)
		}
		fakes := 0
		for _, p := range resp.QUIC.Packets {
			if p.Step == "udp_fake" {
				fakes++
				if p.Len != 64 {
					t.Errorf("%q: a fake of %d bytes, want the 64 of udp.fake_len", c.file, p.Len)
				}
			}
		}
		if fakes == 0 {
			t.Errorf("%q: no fake drawn", c.file)
		}
	}
}

func postSetPreviewUDP(t *testing.T, api *API, set config.SetConfig, sample string) SetPreviewResponse {
	t.Helper()
	raw, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(SetPreviewRequest{Set: raw, UDPSample: sample})
	rec := httptest.NewRecorder()
	api.handleSetPreview(rec, httptest.NewRequest(http.MethodPost, "/api/sets/preview", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var resp SetPreviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return resp
}

func TestSetPreviewDrawsAUDPDatagramForAPortFilterOrCalls(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	set := config.NewSetConfig()
	set.Targets.SNIDomains = []string{"example.org"}
	if resp := postSetPreviewUDP(t, api, set, ""); resp.UDP != nil {
		t.Errorf("udp %+v for a set without a UDP Port Filter, want none", resp.UDP)
	}
	raw, _ := json.Marshal(SetPreviewRequest{UDPSample: "stun"})
	if !strings.Contains(string(raw), `"udp_sample":"stun"`) {
		t.Errorf("request encodes as %s, want udp_sample", raw)
	}

	set.UDP.DPortFilter = "5000-6000, 8000"
	for sample, want := range map[string]struct {
		name   string
		len    int
		fields []string
	}{
		"":        {"game", 64, []string{"payload"}},
		"game":    {"game", 64, []string{"payload"}},
		"stun":    {"stun", 20, []string{"stun_type", "stun_length", "magic_cookie", "transaction_id"}},
		"discord": {"discord", 74, []string{"discord_type", "discord_length", "ssrc", "address", "port"}},
		"quic":    {"game", 64, []string{"payload"}},
	} {
		resp := postSetPreviewUDP(t, api, set, sample)
		u := resp.UDP
		if u == nil {
			t.Fatalf("udp_sample %q: no udp stage", sample)
		}
		var fields []string
		for _, f := range u.Layout {
			fields = append(fields, f.Name)
		}
		if u.Sample != want.name || u.Len != want.len || !slices.Equal(fields, want.fields) {
			t.Errorf("udp_sample %q: sample %q of %d bytes with %v, want %q of %d with %v", sample, u.Sample, u.Len, fields, want.name, want.len, want.fields)
		}
		if u.Port != 5000 || u.Match != nfq.HostMatchLearned || u.Mode != config.UDPModeFake {
			t.Errorf("udp_sample %q: port %d match %q mode %q, want 5000, learned and fake", sample, u.Port, u.Match, u.Mode)
		}
	}
}

func TestSetPreviewPicksTheUDPSampleForTheSet(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	for _, c := range []struct {
		name    string
		classes []string
		want    string
	}{
		{"browser calls", []string{"stun"}, "stun"},
		{"Discord calls", []string{" Discord "}, "discord"},
		{"all calls", []string{"STUN", "discord"}, "discord"},
		{"other UDP", nil, "game"},
	} {
		set := config.NewSetConfig()
		set.UDP.DPortFilter, set.UDP.FilterL7 = "19294-19344,50000-50100", c.classes
		u := postSetPreviewUDP(t, api, set, "").UDP
		if u == nil || u.Sample != c.want {
			t.Fatalf("%s: udp %+v, want the %s sample", c.name, u, c.want)
		}
		if calls := c.classes != nil; calls != (u.Match == nfq.QUICMatchCalls) || calls && len(u.Packets) < 2 {
			t.Errorf("%s: match %q with %d packets, want calls %v drawn with fakes", c.name, u.Match, len(u.Packets), calls)
		}
	}
}

func TestSetPreviewSendsTheUDPSampleToAPortOtherThanDNS(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	for _, c := range []struct {
		filter string
		calls  bool
		port   int
		drawn  bool
		pass   string
	}{
		{"5000-6000,8000", false, 5000, true, ""},
		{"53", false, 0, false, ""},
		{"53-60", false, 54, true, ""},
		{"53,5000", false, 5000, true, ""},
		{"53", true, 0, true, nfq.UDPPassCallsDNSPort},
		{"", true, 0, true, nfq.UDPPassCallsNoPorts},
	} {
		set := config.NewSetConfig()
		set.UDP.DPortFilter = c.filter
		if c.calls {
			set.UDP.FilterL7 = []string{"stun"}
		}
		u := postSetPreviewUDP(t, api, set, "").UDP
		if (u != nil) != c.drawn {
			t.Fatalf("filter %q, calls %v: udp %+v, want drawn %v", c.filter, c.calls, u, c.drawn)
		}
		if u == nil {
			continue
		}
		if u.Port != c.port || (u.Port == 0 && u.Pass != c.pass) {
			t.Errorf("filter %q, calls %v: port %d pass %q, want port %d", c.filter, c.calls, u.Port, u.Pass, c.port)
		}
	}
}

func TestSetPreviewDrawsCountsOutOfRangeTheWayASaveKeepsThem(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	draw := func(change func(*config.SetConfig)) string {
		t.Helper()
		set := config.NewSetConfig()
		set.Targets.IPs = []string{"203.0.113.0/24"}
		change(&set)
		raw, err := json.Marshal(set)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(SetPreviewRequest{Set: raw, Host: "www.example.com", Seed: 7})
		rec := httptest.NewRecorder()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		api.handleSetPreview(rec, httptest.NewRequest(http.MethodPost, "/api/sets/preview", bytes.NewReader(body)))
		runtime.ReadMemStats(&after)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 8 {
			t.Errorf("one drawing allocated %d MB", mb)
		}
		var resp SetPreviewResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		var rows []string
		for _, p := range resp.Hello {
			rows = append(rows, fmt.Sprintf("%s %d+%d overlap %d", p.Step, p.Seq, p.Len, p.Overlap))
		}
		return strings.Join(rows, "\n")
	}
	overlap := func(length int) func(*config.SetConfig) {
		return func(s *config.SetConfig) {
			s.Fragmentation.SeqOverlapPattern, s.Fragmentation.SeqOverlapLength = []string{"0x16", "0x03", "0x03", "0x00", "0x00"}, length
		}
	}
	grease := func(count int) func(*config.SetConfig) {
		return func(s *config.SetConfig) {
			s.Faking.SNIMutation.Mode, s.Faking.SNIMutation.GreaseCount = "grease", count
		}
	}
	extensions := func(count int) func(*config.SetConfig) {
		return func(s *config.SetConfig) {
			s.Faking.SNIMutation.Mode, s.Faking.SNIMutation.FakeExtCount = "full", count
		}
	}
	copies := func(count int) func(*config.SetConfig) {
		return func(s *config.SetConfig) { s.TCP.Duplicate.Enabled, s.TCP.Duplicate.Count = true, count }
	}
	for _, c := range []struct {
		name      string
		out, kept func(*config.SetConfig)
	}{
		{"a huge overlap", overlap(88888888), overlap(config.MaxSeqOverlapLength)},
		{"a negative overlap", overlap(-5), overlap(0)},
		{"a huge GREASE count", grease(20000000), grease(1460 / 8)},
		{"a negative GREASE count", grease(-1), grease(0)},
		{"a huge extension count", extensions(20000000), extensions(1460 / 8)},
		{"a negative extension count", extensions(-1), extensions(0)},
		{"duplication without copies", copies(0), copies(1)},
		{"too many copies", copies(5000), copies(config.MaxDuplicateCount)},
	} {
		if got, want := draw(c.out), draw(c.kept); got != want || got == "" {
			t.Errorf("%s is drawn as\n%s\nwant\n%s", c.name, got, want)
		}
	}
}

func TestSetPreviewDrawsADraftTheWayItsSavedFormIsDrawn(t *testing.T) {
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	draw := func(t *testing.T, set config.SetConfig) (string, SetPreviewResponse) {
		t.Helper()
		raw, err := json.Marshal(set)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(SetPreviewRequest{Set: raw, Host: "www.example.com", UDPSample: nfq.UDPSampleGame, Seed: 7})
		rec := httptest.NewRecorder()
		api.handleSetPreview(rec, httptest.NewRequest(http.MethodPost, "/api/sets/preview", bytes.NewReader(body)))
		var resp SetPreviewResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("status %d, decode %v", rec.Code, err)
		}
		return rec.Body.String(), resp
	}
	stun := func(size int) func(*config.SetConfig) {
		return func(s *config.SetConfig) {
			s.UDP.FakePayloadFile, s.UDP.FakeLen = config.FakePayloadAutoSTUN, size
		}
	}
	for _, c := range []struct {
		name   string
		change func(*config.SetConfig)
	}{
		{"a STUN fake of 101 bytes", stun(101)},
		{"a STUN fake of 22 bytes", stun(22)},
		{"no segmentation strategy", func(s *config.SetConfig) { s.Fragmentation.Strategy = "" }},
		{"no desync mode", func(s *config.SetConfig) { s.TCP.Desync.Mode = "" }},
		{"no window mode", func(s *config.SetConfig) { s.TCP.Win.Mode = "" }},
		{"no UDP action", func(s *config.SetConfig) { s.UDP.Mode = "" }},
		{"an unknown UDP action", func(s *config.SetConfig) { s.UDP.Mode = "bogus" }},
		{"a window scale that is stripped", func(s *config.SetConfig) {
			s.TCP.WSSize.Enabled, s.TCP.WSSize.StripScale, s.TCP.WSSize.Scale = true, true, 5000
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			draft := config.NewSetConfig()
			draft.Id, draft.Name, draft.Enabled, draft.Targets.IPs = "draft", "draft", true, []string{"203.0.113.0/24"}
			draft.UDP.DPortFilter = "3478"
			c.change(&draft)
			saved := draft
			kept := config.NewConfig()
			kept.Sets = []*config.SetConfig{&saved}
			if err := kept.Validate(); err != nil {
				t.Fatal(err)
			}
			got, _ := draw(t, draft)
			want, resp := draw(t, saved)
			if len(resp.Hello) == 0 || resp.UDP == nil || len(resp.UDP.Packets) == 0 || !resp.UDP.Packets[0].Fake {
				t.Fatalf("the saved set draws %d TCP packets and UDP %+v, want a fake datagram", len(resp.Hello), resp.UDP)
			}
			if got != want {
				t.Errorf("draft\n%s\nsaved\n%s", got, want)
			}
		})
	}
}

func TestSetPreviewOfANewSetLeavesTheLogAlone(t *testing.T) {
	buf := &syncBuffer{}
	previous := log.Level(log.CurLevel.Load())
	log.Init(io.Discard, log.LevelDebug, true)
	log.StartCapture(buf)
	t.Cleanup(func() {
		log.StopCapture(buf)
		log.Init(os.Stderr, previous, true)
	})
	cfg := config.NewConfig()
	api := &API{cfgPtr: testCfgPtr(&cfg)}
	set := config.NewSetConfig()
	set.Targets.SNIDomains = []string{"example.org"}
	if rec, resp := postSetPreview(t, api, set); rec.Code != http.StatusOK || len(resp.Hello) == 0 {
		t.Fatalf("status %d with %d packets", rec.Code, len(resp.Hello))
	}
	if lines := buf.String(); lines != "" {
		t.Errorf("drawing a new set wrote to the log:\n%s", lines)
	}
}

func TestASetSavedOverRESTKeepsTheStrategyCountsInRange(t *testing.T) {
	api, mux := asnAPI(t)
	body := `{"name":"counts","enabled":true,"targets":{"sni_domains":["counts.example.org"]},"faking":{"sni_mutation":{"mode":"grease","grease_count":-1,"fake_ext_count":-1}},"fragmentation":{"seq_overlap_pattern":["0x16"],"seq_overlap_length":88888888}}`
	if rec := serve(mux, http.MethodPost, "/api/sets", body); rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/sets = %d %s", rec.Code, rec.Body.String())
	}
	sets := api.getCfg().Sets
	if len(sets) != 1 {
		t.Fatalf("the set was not stored: %d sets", len(sets))
	}
	mutation, overlap := sets[0].Faking.SNIMutation, sets[0].Fragmentation.SeqOverlapLength
	if mutation.GreaseCount != 0 || mutation.FakeExtCount != 0 || overlap != config.MaxSeqOverlapLength {
		t.Errorf("stored grease_count %d, fake_ext_count %d, seq_overlap_length %d, want 0, 0 and %d", mutation.GreaseCount, mutation.FakeExtCount, overlap, config.MaxSeqOverlapLength)
	}
}
