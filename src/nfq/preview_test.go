package nfq

import (
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/engine"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/quic"
	"github.com/daniellavrushin/b4/sni"
	"github.com/daniellavrushin/b4/sock"
	"github.com/daniellavrushin/b4/tlsgen"
	"github.com/florianl/go-nfqueue"
)

func previewHello(t *testing.T) []byte {
	t.Helper()
	hello, err := tlsgen.GenerateTLSClientHello("www.youtube.com")
	if err != nil {
		t.Fatal(err)
	}
	return hello
}

func previewAddressSet(mod func(*config.SetConfig)) config.SetConfig {
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "preview", "preview", true
	set.Targets.IPs = []string{previewDst.String()}
	set.Targets.IpsToMatch = []string{previewDst.String()}
	if mod != nil {
		mod(&set)
	}
	set.Fragmentation.FillSeqOverlapBytes()
	return set
}

func previewSignature(p PreviewPacket) string {
	return fmt.Sprintf("flags=%v seq=%d len=%d ttl=%d bad=%v md5=%v sack=%v win=%d scale=%d ts=%d frag=%v/%d", p.Flags, p.Seq, p.Len, p.TTL, p.BadSum, p.MD5, p.SACK, p.Window, p.Scale, p.TSDelta, p.Fragment, p.FragOffset)
}

func previewSignatures(pkts []PreviewPacket) []string {
	var out []string
	for _, p := range pkts {
		out = append(out, previewSignature(p))
	}
	slices.Sort(out)
	return out
}

func liveSignatures(t *testing.T, set *config.SetConfig, hello []byte) ([]string, []string) {
	t.Helper()
	return liveSetsSignatures(t, []*config.SetConfig{set}, hello, nil)
}

func liveSetsSignatures(t *testing.T, sets []*config.SetConfig, hello []byte, prepare func(*Worker)) ([]string, []string) {
	t.Helper()
	cfg := config.NewConfig()
	cfg.Sets = sets
	cfg.Queue.IsDiscovery = true
	w := newTestWorker(t, &cfg)
	if prepare != nil {
		prepare(w)
	}
	sent := captureInjected(t, w)
	run := func(pkt []byte, step string) []string {
		var pkts []PreviewPacket
		if w.ProcessPacket(pkt) == engine.VerdictAccept {
			pkts = append(pkts, describePreviewPacket(pkt, step, 0, hello))
		}
		for _, raw := range sent() {
			pkts = append(pkts, describePreviewPacket(raw, step, 0, hello))
		}
		return previewSignatures(pkts)
	}
	return run(previewSynPacket(), stepSyn), run(previewDataPacket(hello), stepHello)
}

func previewMissingBytes(pkts []PreviewPacket, n int) (missing []int, data bool) {
	got := make([]bool, n)
	for _, p := range pkts {
		if p.Fake || p.Len <= 0 || !slices.Contains([]string{stepHello, stepSegment, stepInitial, stepFragment, stepCoalesced, stepDatagram}, p.Step) {
			continue
		}
		data = true
		for b := max(p.Seq+p.Overlap, 0); b < min(p.Seq+p.Len, n); b++ {
			got[b] = true
		}
	}
	for b, ok := range got {
		if !ok {
			missing = append(missing, b)
		}
	}
	return missing, data
}

func TestPreviewMatchesTheLiveEngine(t *testing.T) {
	hello := previewHello(t)
	cases := []struct {
		name string
		mod  func(*config.SetConfig)
	}{
		{"default", nil},
		{"syn fake and md5 syn", func(s *config.SetConfig) { s.TCP.SynFake, s.TCP.SynFakeLen, s.Faking.TCPMD5 = true, 64, true }},
		{"drop sack", func(s *config.SetConfig) { s.TCP.DropSACK = true }},
		{"drop sack with syn fake", func(s *config.SetConfig) { s.TCP.DropSACK, s.TCP.SynFake = true, true }},
		{"drop sack with md5 syn", func(s *config.SetConfig) { s.TCP.DropSACK, s.Faking.TCPMD5 = true, true }},
		{"desync rst and post desync", func(s *config.SetConfig) {
			s.TCP.Desync.Mode, s.TCP.Desync.Count, s.TCP.Desync.PostDesync = "rst", 3, true
		}},
		{"window oscillate", func(s *config.SetConfig) { s.TCP.Win.Mode = "oscillate" }},
		{"tcp", func(s *config.SetConfig) { s.Fragmentation.Strategy = "tcp" }},
		{"ip", func(s *config.SetConfig) { s.Fragmentation.Strategy = "ip" }},
		{"tls", func(s *config.SetConfig) { s.Fragmentation.Strategy = "tls" }},
		{"oob", func(s *config.SetConfig) { s.Fragmentation.Strategy = "oob" }},
		{"disorder", func(s *config.SetConfig) { s.Fragmentation.Strategy = "disorder" }},
		{"extsplit", func(s *config.SetConfig) { s.Fragmentation.Strategy = "extsplit" }},
		{"firstbyte", func(s *config.SetConfig) { s.Fragmentation.Strategy = "firstbyte" }},
		{"hybrid", func(s *config.SetConfig) { s.Fragmentation.Strategy = "hybrid" }},
		{"none with fakes", func(s *config.SetConfig) { s.Fragmentation.Strategy = config.ConfigNone }},
		{"nothing to inject", func(s *config.SetConfig) { s.Fragmentation.Strategy, s.Faking.SNI = config.ConfigNone, false }},
		{"fake ttl", func(s *config.SetConfig) { s.Faking.Strategy = "ttl" }},
		{"fake tcp_check", func(s *config.SetConfig) { s.Faking.Strategy = "tcp_check" }},
		{"fake md5sum", func(s *config.SetConfig) { s.Faking.Strategy = "md5sum" }},
		{"fake timestamp", func(s *config.SetConfig) { s.Faking.Strategy = "timestamp" }},
		{"three fakes", func(s *config.SetConfig) { s.Faking.SNISeqLength = 3 }},
		{"combo decoy", func(s *config.SetConfig) { s.Fragmentation.Combo.DecoyEnabled = true }},
		{"disorder overlap", func(s *config.SetConfig) {
			s.Fragmentation.Strategy = "disorder"
			s.Fragmentation.Disorder.ShuffleMode = "reverse"
			s.Fragmentation.SeqOverlapPattern = []string{"0x16", "0x03", "0x01"}
			s.Fragmentation.SeqOverlapLength = 8
		}},
		{"duplicate", func(s *config.SetConfig) { s.TCP.Duplicate.Enabled, s.TCP.Duplicate.Count = true, 3 }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := previewAddressSet(c.mod)
			liveSyn, liveHello := liveSignatures(t, &set, hello)
			p := RunPreview(&set, hello, PreviewOptions{})
			if !p.SynMatched {
				t.Fatalf("an address set matches at the SYN, the preview says it does not")
			}
			if got := previewSignatures(p.Syn); !slices.Equal(got, liveSyn) {
				t.Errorf("SYN stage differs from the engine\npreview: %v\nengine:  %v", got, liveSyn)
			}
			if got := previewSignatures(p.Hello); !slices.Equal(got, liveHello) {
				t.Errorf("ClientHello stage differs from the engine\npreview: %v\nengine:  %v", got, liveHello)
			}
			if missing, data := previewMissingBytes(p.Hello, p.RealLen); !p.Truncated && (!data || len(missing) > 0) {
				t.Errorf("the real segments leave %d of %d ClientHello bytes uncovered (data packets: %v), first %v", len(missing), p.RealLen, data, missing[:min(len(missing), 8)])
			}
		})
	}
}

func TestThePreviewDrawsTheSynOfASetThatSendsFakeSynsWithoutSACK(t *testing.T) {
	hello := previewHello(t)
	for _, c := range []previewSetCase{
		{"syn fake", func(s *config.SetConfig) { s.TCP.DropSACK, s.TCP.SynFake = true, true }},
		{"md5 syn", func(s *config.SetConfig) { s.TCP.DropSACK, s.Faking.TCPMD5 = true, true }},
	} {
		t.Run(c.name, func(t *testing.T) {
			set := previewAddressSet(c.mod)
			p := RunPreview(&set, hello, PreviewOptions{})
			if len(p.Syn) != 2 {
				t.Fatalf("want the fake SYN and the SYN, got %v", previewSignatures(p.Syn))
			}
			for _, pkt := range p.Syn {
				if pkt.SACK {
					t.Errorf("the %s row keeps SACK-permitted with Drop SACK on", pkt.Step)
				}
			}
		})
	}
}

func previewTLSFilteredSet(mod func(*config.SetConfig)) config.SetConfig {
	return previewAddressSet(func(s *config.SetConfig) {
		s.Targets.SNIDomains, s.Targets.DomainsToMatch = []string{"youtube.com"}, []string{"youtube.com"}
		s.Targets.TLSVersion = "1.2"
		if mod != nil {
			mod(s)
		}
	})
}

type previewSetCase struct {
	name string
	mod  func(*config.SetConfig)
}

func previewEverything(strategy string) func(*config.SetConfig) {
	return func(s *config.SetConfig) {
		s.Fragmentation.Strategy = strategy
		s.TCP.Desync.Mode, s.TCP.Desync.PostDesync = "combo", true
		s.TCP.Win.Mode = "oscillate"
		s.Faking.SNI = true
	}
}

func previewStrategyCases() []previewSetCase {
	everything := previewEverything
	return []previewSetCase{
		{"default", nil},
		{"syn fake and md5 syn", func(s *config.SetConfig) { s.TCP.SynFake, s.TCP.SynFakeLen, s.Faking.TCPMD5 = true, 64, true }},
		{"drop sack with syn fake", func(s *config.SetConfig) { s.TCP.DropSACK, s.TCP.SynFake = true, true }},
		{"duplicate", func(s *config.SetConfig) { s.TCP.Duplicate.Enabled, s.TCP.Duplicate.Count = true, 3 }},
		{"tcp split with desync, fakes and window", everything("tcp")},
		{"ip fragments with desync, fakes and window", everything("ip")},
		{"tls records with desync, fakes and window", everything("tls")},
		{"oob with desync, fakes and window", everything("oob")},
		{"disorder with desync, fakes and window", everything("disorder")},
		{"extsplit with desync, fakes and window", everything("extsplit")},
		{"firstbyte with desync, fakes and window", everything("firstbyte")},
		{"hybrid with desync, fakes and window", everything("hybrid")},
		{"combo with desync, fakes and window", everything("combo")},
	}
}

func TestPreviewDrawsAHostOutsideTheTLSFilter(t *testing.T) {
	hello, err := tlsgen.GenerateTLSClientHello("example.org")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range previewStrategyCases() {
		t.Run(c.name, func(t *testing.T) {
			set := previewTLSFilteredSet(c.mod)
			tcp, _ := PreviewUnlistedHost(&set)
			want := HostMatchTLSFilter
			if duplicatesPackets(&set) {
				want = HostMatchAddress
			}
			if tcp != want {
				t.Fatalf("verdict %q, want %q", tcp, want)
			}
			liveSyn, liveHello := liveSignatures(t, &set, hello)
			p := RunPreview(&set, hello, PreviewOptions{AddressKnown: true, HelloOutsideTLSFilter: tcp == HostMatchTLSFilter})
			if got := previewSignatures(p.Syn); !slices.Equal(got, liveSyn) {
				t.Errorf("verdict %q: SYN stage differs from the engine\npreview: %v\nengine:  %v", tcp, got, liveSyn)
			}
			if got := previewSignatures(p.Hello); !slices.Equal(got, liveHello) {
				t.Errorf("verdict %q: ClientHello stage differs from the engine\npreview: %v\nengine:  %v", tcp, got, liveHello)
			}
			if tcp == HostMatchTLSFilter && !p.Untouched {
				t.Errorf("a ClientHello outside the TLS filter is not marked unchanged")
			}
			if p.OutsideTLS != (tcp == HostMatchTLSFilter) {
				t.Errorf("outside the TLS filter: %v, verdict %q", p.OutsideTLS, tcp)
			}
		})
	}
}

func previewSetWithoutDomains(targets, mod func(*config.SetConfig)) config.SetConfig {
	return previewAddressSet(func(s *config.SetConfig) {
		if targets != nil {
			targets(s)
		}
		if mod != nil {
			mod(s)
		}
	})
}

var previewTargetsWithoutDomains = []previewSetCase{
	{"addresses", nil},
	{"port", func(s *config.SetConfig) { s.Targets.IPs, s.Targets.IpsToMatch, s.TCP.DPortFilter = nil, nil, "443" }},
}

func TestPreviewDrawsTheHelloOfASetWithoutDomainsOutsideItsTLSFilter(t *testing.T) {
	hello, err := tlsgen.GenerateTLSClientHello("example.org")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range previewTargetsWithoutDomains {
		for _, c := range previewStrategyCases() {
			t.Run(target.name+"/"+c.name, func(t *testing.T) {
				set := previewSetWithoutDomains(target.mod, func(s *config.SetConfig) {
					s.Targets.TLSVersion = "1.2"
					if c.mod != nil {
						c.mod(s)
					}
				})
				liveSyn, liveHello := liveSignatures(t, &set, hello)
				p := RunPreview(&set, hello, PreviewOptions{})
				if got := previewSignatures(p.Syn); !slices.Equal(got, liveSyn) {
					t.Errorf("SYN stage differs from the engine\npreview: %v\nengine:  %v", got, liveSyn)
				}
				if got := previewSignatures(p.Hello); !slices.Equal(got, liveHello) {
					t.Errorf("ClientHello stage differs from the engine\npreview: %v\nengine:  %v", got, liveHello)
				}
				if want := !duplicatesPackets(&set); p.OutsideTLS != want {
					t.Errorf("outside the TLS filter: %v, want %v", p.OutsideTLS, want)
				}
				if p.OutsideTLS && (!p.Untouched || p.Strategy != "") {
					t.Errorf("a ClientHello outside the TLS filter drawn with method %q, unchanged: %v", p.Strategy, p.Untouched)
				}
			})
		}
	}
}

func TestPreviewAppliesTheStrategyToAHelloInsideTheTLSFilter(t *testing.T) {
	listed := func(s *config.SetConfig) {
		s.Targets.SNIDomains, s.Targets.DomainsToMatch, s.Targets.TLSVersion = []string{"youtube.com"}, []string{"youtube.com"}, "1.2"
	}
	cases := []struct {
		name, host string
		target     func(*config.SetConfig)
		tls        string
	}{
		{"addresses, filter 1.3", "example.org", nil, "1.3"},
		{"addresses, no filter", "example.org", nil, ""},
		{"port, filter 1.3", "example.org", previewTargetsWithoutDomains[1].mod, "1.3"},
		{"listed domain, filter 1.2", "www.youtube.com", listed, "1.2"},
		{"geosite category, filter 1.2", "www.youtube.com", func(s *config.SetConfig) {
			s.Targets.GeoSiteCategories, s.Targets.DomainsToMatch = []string{"youtube"}, []string{"youtube.com"}
		}, "1.2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hello, err := tlsgen.GenerateTLSClientHello(c.host)
			if err != nil {
				t.Fatal(err)
			}
			set := previewSetWithoutDomains(c.target, func(s *config.SetConfig) {
				s.Targets.TLSVersion = c.tls
				s.Fragmentation.Strategy, s.Faking.SNI, s.TCP.Desync.PostDesync = "combo", true, true
			})
			liveSyn, liveHello := liveSignatures(t, &set, hello)
			if len(liveHello) < 2 {
				t.Fatalf("the engine sent the ClientHello as %v, want the strategy applied", liveHello)
			}
			p := RunPreview(&set, hello, PreviewOptions{AddressKnown: true})
			if p.OutsideTLS || p.Untouched {
				t.Errorf("outside the TLS filter: %v, unchanged: %v; want neither", p.OutsideTLS, p.Untouched)
			}
			if got := previewSignatures(p.Syn); !slices.Equal(got, liveSyn) {
				t.Errorf("SYN stage differs from the engine\npreview: %v\nengine:  %v", got, liveSyn)
			}
			if got := previewSignatures(p.Hello); !slices.Equal(got, liveHello) {
				t.Errorf("ClientHello stage differs from the engine\npreview: %v\nengine:  %v", got, liveHello)
			}
		})
	}
}

func TestPreviewLeavesABlockedOrRoutedSetOutOfTheTLSFilterDrawing(t *testing.T) {
	hello, err := tlsgen.GenerateTLSClientHello("example.org")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{config.RoutingModeBlock, config.RoutingModeProxy} {
		t.Run(mode, func(t *testing.T) {
			set := previewAddressSet(func(s *config.SetConfig) {
				s.Targets.TLSVersion, s.Routing.Enabled, s.Routing.Mode = "1.2", true, mode
			})
			p := RunPreview(&set, hello, PreviewOptions{})
			if !p.Blocked && !p.Routed || p.OutsideTLS {
				t.Errorf("blocked %v, routed %v, outside the TLS filter %v; want blocked or routed and not outside", p.Blocked, p.Routed, p.OutsideTLS)
			}
		})
	}
}

func TestPreviewDrawsTheStrategyOfAnEscalationTargetWithoutTargets(t *testing.T) {
	hello, err := tlsgen.GenerateTLSClientHello("www.youtube.com")
	if err != nil {
		t.Fatal(err)
	}
	primary := previewSetWithoutDomains(func(s *config.SetConfig) {
		s.Id, s.Name = "primary", "primary"
		s.Targets.IPs, s.Targets.IpsToMatch = nil, nil
		s.Targets.SNIDomains, s.Targets.DomainsToMatch = []string{"youtube.com"}, []string{"youtube.com"}
		s.Escalate.To = "backup"
	}, nil)
	backup := previewSetWithoutDomains(func(s *config.SetConfig) {
		s.Id, s.Name = "backup", "backup"
		s.Targets.IPs, s.Targets.IpsToMatch, s.Targets.TLSVersion = nil, nil, "1.2"
		s.Fragmentation.Strategy, s.Faking.SNI, s.TCP.Desync.PostDesync = "combo", true, true
	}, nil)
	liveSyn, liveHello := liveSetsSignatures(t, []*config.SetConfig{&primary, &backup}, hello, func(w *Worker) {
		w.destState.SetEscalation("www.youtube.com", "backup", escalateReasonStall, time.Hour)
	})
	if len(liveHello) < 2 {
		t.Fatalf("the engine sent the escalated ClientHello as %v, want the backup's strategy", liveHello)
	}
	p := RunPreview(&backup, hello, PreviewOptions{AddressKnown: true})
	if p.OutsideTLS {
		t.Errorf("an escalation target without targets is marked outside its TLS filter")
	}
	if got := previewSignatures(p.Syn); !slices.Equal(got, liveSyn) {
		t.Errorf("SYN stage differs from the engine\npreview: %v\nengine:  %v", got, liveSyn)
	}
	if got := previewSignatures(p.Hello); !slices.Equal(got, liveHello) {
		t.Errorf("ClientHello stage differs from the engine\npreview: %v\nengine:  %v", got, liveHello)
	}
}

func previewLearnYouTube(w *Worker) {
	w.getMatcher().LearnIPToDomain(previewDst, "youtube.com", w.getConfig().Sets[0])
}

func previewHintYouTube(w *Worker) {
	w.storeHostHint(previewSrc.String(), previewDst.String(), w.getConfig().Sets[0], "www.youtube.com", "tls", 0x0304, IPv4)
}

func liveQueuePackets(t *testing.T, set *config.SetConfig, hello []byte, prepare func(*Worker)) []PreviewPacket {
	t.Helper()
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{set}
	w := newTestWorker(t, &cfg)
	if prepare != nil {
		prepare(w)
	}
	q := &wsQueue{}
	live := func(id uint32, raw []byte, step string) PreviewPacket {
		sent := append([]byte(nil), raw...)
		v := wsDispatch(t, w, q, id, raw)
		if v.verdict != nfqueue.NfAccept {
			t.Fatalf("packet %d got verdict %d, want accept", id, v.verdict)
		}
		if v.packet != nil {
			sent = v.packet
		}
		return describePreviewPacket(sent, step, 0, hello)
	}
	return []PreviewPacket{live(1, previewSynPacket(), stepSyn), live(2, previewDataPacket(hello), stepHello)}
}

func previewTCPPorts(s *config.SetConfig, filter string) {
	s.TCP.DPortFilter, s.TCPPortRanges = filter, config.ParsePortRanges(filter)
}

func TestPreviewDrawsAConnectionOutsideTheTCPPortFilter(t *testing.T) {
	noAddresses := func(s *config.SetConfig) { s.Targets.IPs, s.Targets.IpsToMatch = nil, nil }
	domains := func(s *config.SetConfig) {
		noAddresses(s)
		s.Targets.SNIDomains, s.Targets.DomainsToMatch = []string{"youtube.com"}, []string{"youtube.com"}
	}
	targets := []struct {
		name, host string
		mod        func(*config.SetConfig)
		prepare    func(*Worker)
	}{
		{"addresses", "example.org", nil, nil},
		{"addresses outside the TLS filter", "example.org", func(s *config.SetConfig) { s.Targets.TLSVersion = "1.2" }, nil},
		{"port only", "example.org", noAddresses, nil},
		{"listed domain", "www.youtube.com", domains, nil},
		{"learned address", "example.org", domains, previewLearnYouTube},
		{"host hint", "www.youtube.com", domains, previewHintYouTube},
	}
	for _, target := range targets {
		hello, err := tlsgen.GenerateTLSClientHello(target.host)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range previewStrategyCases() {
			for _, filter := range []string{"8443", "80", "1-442"} {
				t.Run(target.name+"/"+c.name+"/"+filter, func(t *testing.T) {
					set := previewAddressSet(func(s *config.SetConfig) {
						if target.mod != nil {
							target.mod(s)
						}
						if c.mod != nil {
							c.mod(s)
						}
						s.TCP.SynFake = true
						previewTCPPorts(s, filter)
					})
					liveSyn, liveHello := liveSetsSignatures(t, []*config.SetConfig{&set}, hello, target.prepare)
					if len(liveSyn) != 1 || len(liveHello) != 1 {
						t.Fatalf("the engine sent %d SYN and %d ClientHello packets, want the connection left alone", len(liveSyn), len(liveHello))
					}
					p := RunPreview(&set, hello, PreviewOptions{AddressKnown: true})
					if !p.PortFilter || !p.Untouched || p.SynMatched || p.Duplicate != 0 || p.OutsideTLS || p.WSSize || p.Strategy != "" {
						t.Errorf("port filter %v, unchanged %v, SYN matched %v, duplicate %d, outside the TLS filter %v, wssize %v, method %q; want only the port filter and unchanged",
							p.PortFilter, p.Untouched, p.SynMatched, p.Duplicate, p.OutsideTLS, p.WSSize, p.Strategy)
					}
					if got := previewSignatures(p.Syn); !slices.Equal(got, liveSyn) {
						t.Errorf("SYN stage differs from the engine\npreview: %v\nengine:  %v", got, liveSyn)
					}
					if got := previewSignatures(p.Hello); !slices.Equal(got, liveHello) {
						t.Errorf("ClientHello stage differs from the engine\npreview: %v\nengine:  %v", got, liveHello)
					}
				})
			}
		}
	}
}

func TestPreviewAppliesTheStrategyWhenTheTCPPortFilterHas443(t *testing.T) {
	hello, err := tlsgen.GenerateTLSClientHello("example.org")
	if err != nil {
		t.Fatal(err)
	}
	for _, filter := range []string{"", "443", "443,8443", "8443, 443", "400-500", "not a port"} {
		t.Run(filter, func(t *testing.T) {
			set := previewAddressSet(func(s *config.SetConfig) {
				s.Fragmentation.Strategy, s.Faking.SNI, s.TCP.Desync.PostDesync, s.TCP.SynFake = "combo", true, true, true
				previewTCPPorts(s, filter)
			})
			liveSyn, liveHello := liveSignatures(t, &set, hello)
			if len(liveSyn) < 2 || len(liveHello) < 2 {
				t.Fatalf("the engine sent %d SYN and %d ClientHello packets, want the strategy applied", len(liveSyn), len(liveHello))
			}
			p := RunPreview(&set, hello, PreviewOptions{AddressKnown: true})
			if p.PortFilter {
				t.Errorf("marked outside the TCP Port Filter")
			}
			if got := previewSignatures(p.Syn); !slices.Equal(got, liveSyn) {
				t.Errorf("SYN stage differs from the engine\npreview: %v\nengine:  %v", got, liveSyn)
			}
			if got := previewSignatures(p.Hello); !slices.Equal(got, liveHello) {
				t.Errorf("ClientHello stage differs from the engine\npreview: %v\nengine:  %v", got, liveHello)
			}
		})
	}
}

func TestPreviewLeavesTheWindowOfAConnectionOutsideTheTCPPortFilter(t *testing.T) {
	hello, err := tlsgen.GenerateTLSClientHello("example.org")
	if err != nil {
		t.Fatal(err)
	}
	set := previewAddressSet(func(s *config.SetConfig) {
		s.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1}
		s.TCP.RSTProtection.Enabled = false
		previewTCPPorts(s, "8443")
	})
	want := liveQueuePackets(t, &set, hello, nil)
	for _, pkt := range want {
		if pkt.Window == 1 {
			t.Fatalf("the engine rewrote the window of a connection outside the port filter: %+v", want)
		}
	}
	p := RunPreview(&set, hello, PreviewOptions{AddressKnown: true})
	if got, live := previewSignatures(append(p.Syn, p.Hello...)), previewSignatures(want); !slices.Equal(got, live) {
		t.Errorf("preview differs from what the engine sends\npreview: %v\nengine:  %v", got, live)
	}
}

func TestPreviewDrawsTheWindowOfAHelloOutsideTheTLSFilter(t *testing.T) {
	hello, err := tlsgen.GenerateTLSClientHello("example.org")
	if err != nil {
		t.Fatal(err)
	}
	typed := PreviewOptions{AddressKnown: true, HelloOutsideTLSFilter: true}
	cases := []struct {
		name    string
		learned bool
		mod     func(*config.SetConfig)
		opts    PreviewOptions
	}{
		{"listed addresses", false, nil, typed},
		{"learned addresses", true, func(s *config.SetConfig) { s.Targets.IPs, s.Targets.IpsToMatch = nil, nil }, typed},
		{"addresses, no domains", false, func(s *config.SetConfig) { s.Targets.SNIDomains, s.Targets.DomainsToMatch = nil, nil }, PreviewOptions{}},
		{"port, no domains", false, func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.DomainsToMatch = nil, nil
			previewTargetsWithoutDomains[1].mod(s)
		}, PreviewOptions{}},
	}
	for _, c := range cases {
		learned := c.learned
		t.Run(c.name, func(t *testing.T) {
			set := previewTLSFilteredSet(func(s *config.SetConfig) {
				s.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1}
				s.TCP.RSTProtection.Enabled = false
				if c.mod != nil {
					c.mod(s)
				}
			})
			if tcp, _ := PreviewUnlistedHost(&set); tcp != HostMatchTLSFilter {
				t.Fatalf("verdict %q, want %q", tcp, HostMatchTLSFilter)
			}
			var prepare func(*Worker)
			if learned {
				prepare = previewLearnYouTube
			}
			want := liveQueuePackets(t, &set, hello, prepare)
			p := RunPreview(&set, hello, c.opts)
			if !p.OutsideTLS {
				t.Errorf("not marked outside the TLS filter")
			}
			if len(p.Hello) != 1 || p.Hello[0].Window != 1 {
				t.Fatalf("the preview drew the ClientHello as %+v, want one segment with window 1", p.Hello)
			}
			if got, live := previewSignatures(append(p.Syn, p.Hello...)), previewSignatures(want); !slices.Equal(got, live) {
				t.Errorf("preview differs from what the engine sends\npreview: %v\nengine:  %v", got, live)
			}
			if p.Untouched {
				t.Errorf("a ClientHello with a rewritten window is marked unchanged")
			}
		})
	}
}

func TestPreviewOfADomainSetLeavesTheFirstSynAlone(t *testing.T) {
	hello := previewHello(t)
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "preview", "preview", true
	set.Targets.SNIDomains = []string{"youtube.com"}
	set.Targets.DomainsToMatch = []string{"youtube.com"}
	set.TCP.SynFake = true

	liveSyn, liveHello := liveSignatures(t, &set, hello)
	p := RunPreview(&set, hello, PreviewOptions{})
	if p.SynMatch != SynMatchKnown || p.SynMatched {
		t.Fatalf("syn_match=%q matched=%v, want %q and false for a first connection", p.SynMatch, p.SynMatched, SynMatchKnown)
	}
	if got := previewSignatures(p.Syn); !slices.Equal(got, liveSyn) {
		t.Errorf("SYN stage differs from the engine\npreview: %v\nengine:  %v", got, liveSyn)
	}
	if got := previewSignatures(p.Hello); !slices.Equal(got, liveHello) {
		t.Errorf("ClientHello stage differs from the engine\npreview: %v\nengine:  %v", got, liveHello)
	}
	if known := RunPreview(&set, hello, PreviewOptions{AddressKnown: true}); len(known.Syn) != 2 || known.Syn[0].Step != stepSynFake {
		t.Errorf("with the address known the SYN stage is %+v, want a fake SYN then the SYN", known.Syn)
	}

	set.Targets.DomainOnly = true
	if p := RunPreview(&set, hello, PreviewOptions{AddressKnown: true}); p.SynMatch != SynMatchNever || p.SynMatched {
		t.Errorf("a domain-only set: syn_match=%q matched=%v, want never", p.SynMatch, p.SynMatched)
	}
}

func TestPreviewOverlapCountsPatternBytesThatMatchTheHello(t *testing.T) {
	hello := previewHello(t)
	withPattern := func(b byte) config.SetConfig {
		return previewAddressSet(func(s *config.SetConfig) {
			s.Fragmentation.Strategy = "disorder"
			s.Fragmentation.SeqOverlapPattern = []string{fmt.Sprintf("0x%02x", b)}
			s.Fragmentation.SeqOverlapLength = 8
		})
	}
	set := withPattern(0)
	cut := -1
	for _, pkt := range RunPreview(&set, hello, PreviewOptions{}).Hello {
		if pkt.Overlap > 0 {
			cut = pkt.Seq + 8
		}
	}
	if cut < 1 {
		t.Fatal("no segment carries overlap bytes")
	}
	set = withPattern(hello[cut-1])
	var got []int
	for _, pkt := range RunPreview(&set, hello, PreviewOptions{}).Hello {
		if pkt.Overlap > 0 {
			got = append(got, pkt.Overlap)
		}
	}
	if !slices.Equal(got, []int{8}) {
		t.Errorf("overlap of the segments %v with a pattern that matches the byte before the cut, want [8]", got)
	}
}

func previewSteps(pkts []PreviewPacket) []string {
	var out []string
	for _, p := range pkts {
		out = append(out, p.Step)
	}
	return out
}

func TestPreviewNamesTheCauseOfEachPacket(t *testing.T) {
	hello := previewHello(t)
	sniStart, _, _ := locateSNI(hello)
	cases := []struct {
		name string
		mod  func(*config.SetConfig)
		want func(*testing.T, *Preview)
	}{
		{"default", nil, func(t *testing.T, p *Preview) {
			if p.Strategy != "combo" {
				t.Errorf("strategy %q, want combo", p.Strategy)
			}
			if p.Hello[0].Step != stepFakeHello || !p.Hello[0].Fake || p.Hello[0].Seq >= 0 {
				t.Errorf("first packet %+v, want the fake ClientHello before the real bytes", p.Hello[0])
			}
			var starts []int
			for _, pkt := range p.Hello[1:] {
				if pkt.Step != stepSegment || pkt.Fake {
					t.Errorf("packet %+v, want a real segment", pkt)
				}
				starts = append(starts, pkt.Seq)
			}
			slices.Sort(starts)
			if want := []int{0, 1, findPreSNIExtensionPoint(hello), sniStart - 1, sniStart + 7}; !slices.Equal(starts, want) {
				t.Errorf("segments start at %v, want %v", starts, want)
			}
		}},
		{"combo decoy", func(s *config.SetConfig) { s.Fragmentation.Combo.DecoyEnabled = true }, func(t *testing.T, p *Preview) {
			if n := countStep(p.Hello, stepDecoy); n != 2 {
				t.Errorf("%d decoy packets in %v, want 2", n, previewSteps(p.Hello))
			}
		}},
		{"oob", func(s *config.SetConfig) { s.Fragmentation.Strategy = "oob" }, func(t *testing.T, p *Preview) {
			if n := countStep(p.Hello, stepOOB); n != 1 {
				t.Errorf("%d out-of-band bytes in %v, want 1", n, previewSteps(p.Hello))
			}
		}},
		{"disorder overlap", func(s *config.SetConfig) {
			s.Fragmentation.Strategy = "disorder"
			s.Fragmentation.SeqOverlapPattern = []string{"0x16", "0x03", "0x01"}
			s.Fragmentation.SeqOverlapLength = 8
		}, func(t *testing.T, p *Preview) {
			if countStep(p.Hello, stepShadow) == 0 {
				t.Errorf("no shadow fake in %v", previewSteps(p.Hello))
			}
			overlapped := 0
			for _, pkt := range p.Hello {
				if pkt.Step == stepSegment && pkt.Overlap > 0 {
					overlapped++
				}
			}
			if overlapped != 1 {
				t.Errorf("%d segments carry overlap bytes, want 1", overlapped)
			}
		}},
		{"desync, window, post desync", func(s *config.SetConfig) {
			s.TCP.Desync.Mode, s.TCP.Desync.Count, s.TCP.Desync.PostDesync = "rst", 2, true
			s.TCP.Win.Mode = "oscillate"
		}, func(t *testing.T, p *Preview) {
			steps := previewSteps(p.Hello)
			if steps[0] != stepDesync || steps[2] != stepWindow || steps[len(steps)-1] != stepPostDesync {
				t.Errorf("steps %v, want desync first, then window, post-desync last", steps)
			}
		}},
		{"hybrid names the method it picked", func(s *config.SetConfig) { s.Fragmentation.Strategy = "hybrid" }, func(t *testing.T, p *Preview) {
			if p.Strategy != "combo" {
				t.Errorf("strategy %q, want combo", p.Strategy)
			}
		}},
		{"sni mutation grows the real hello", func(s *config.SetConfig) {
			s.Faking.SNIMutation.Mode, s.Faking.SNIMutation.GreaseCount = "grease", 2
		}, func(t *testing.T, p *Preview) {
			if p.RealLen <= p.HelloLen {
				t.Errorf("real length %d, want more than the sample's %d", p.RealLen, p.HelloLen)
			}
			if len(p.Layout) == 0 || p.Layout[len(p.Layout)-1].End != p.RealLen {
				t.Errorf("layout %v does not cover the mutated hello of %d bytes", p.Layout, p.RealLen)
			}
			for _, pkt := range p.Hello {
				if pkt.Step == stepSegment && pkt.Overlap != 0 {
					t.Errorf("segment %+v compared against the unmutated hello", pkt)
				}
			}
		}},
		{"wssize rewrites the syn", func(s *config.SetConfig) {
			s.TCP.WSSize.Enabled, s.TCP.WSSize.Window, s.TCP.WSSize.StripScale = true, 1, true
		}, func(t *testing.T, p *Preview) {
			if syn := p.Syn[len(p.Syn)-1]; syn.Window != 1 || syn.Scale != -1 {
				t.Errorf("SYN window %d scale %d, want 1 and no scale option", syn.Window, syn.Scale)
			}
		}},
		{"wssize alone still rewrites the hello", func(s *config.SetConfig) {
			s.Fragmentation.Strategy, s.Faking.SNI = config.ConfigNone, false
			s.TCP.WSSize.Enabled, s.TCP.WSSize.Window = true, 1
		}, func(t *testing.T, p *Preview) {
			if p.Untouched || len(p.Hello) != 1 || p.Hello[0].Window != 1 {
				t.Errorf("untouched=%v hello %+v, want the hello drawn with window 1", p.Untouched, p.Hello)
			}
		}},
		{"wssize without a window leaves the hello alone", func(s *config.SetConfig) {
			s.Fragmentation.Strategy, s.Faking.SNI = config.ConfigNone, false
			s.TCP.WSSize.Enabled, s.TCP.WSSize.StripScale = true, true
		}, func(t *testing.T, p *Preview) {
			if !p.WSSize || !p.Untouched || p.Syn[0].Scale != -1 {
				t.Errorf("wssize=%v untouched=%v SYN scale %d, want the SYN rewritten and the hello untouched", p.WSSize, p.Untouched, p.Syn[0].Scale)
			}
		}},
		{"a long fake train stops at the cap", func(s *config.SetConfig) { s.Faking.SNISeqLength = 5 * previewMaxPackets }, func(t *testing.T, p *Preview) {
			if len(p.Hello) != previewMaxPackets || !p.Truncated {
				t.Errorf("%d packets, truncated=%v, want %d and truncated", len(p.Hello), p.Truncated, previewMaxPackets)
			}
		}},
		{"duplicate copies stop at the cap", func(s *config.SetConfig) {
			s.TCP.Duplicate.Enabled, s.TCP.Duplicate.Count = true, 1_000_000
		}, func(t *testing.T, p *Preview) {
			if len(p.Syn) != previewMaxPackets || len(p.Hello) != previewMaxPackets || !p.Truncated {
				t.Errorf("%d SYN and %d hello copies, truncated=%v, want %d each and truncated", len(p.Syn), len(p.Hello), p.Truncated, previewMaxPackets)
			}
		}},
		{"routing hands the connection off", func(s *config.SetConfig) {
			s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeProxy
		}, func(t *testing.T, p *Preview) {
			if !p.Routed || len(p.Hello) != 0 {
				t.Errorf("routed=%v with %d packets, want routed and none drawn", p.Routed, len(p.Hello))
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := previewAddressSet(c.mod)
			c.want(t, RunPreview(&set, hello, PreviewOptions{}))
		})
	}
}

func countStep(pkts []PreviewPacket, step string) int {
	n := 0
	for _, p := range pkts {
		if p.Step == step {
			n++
		}
	}
	return n
}

func TestHelloLayoutCoversTheHelloAndNamesTheServerName(t *testing.T) {
	hello := previewHello(t)
	layout := helloLayout(hello)
	at := 0
	for _, f := range layout {
		if f.Start != at || f.End <= f.Start {
			t.Fatalf("field %+v does not follow byte %d", f, at)
		}
		at = f.End
	}
	if at != len(hello) {
		t.Fatalf("layout ends at %d, the hello has %d bytes", at, len(hello))
	}
	sniStart, sniEnd, _ := locateSNI(hello)
	i := slices.IndexFunc(layout, func(f PreviewField) bool { return f.Name == "server_name" })
	if i < 0 || layout[i].Start > sniStart || layout[i].End < sniEnd {
		t.Errorf("server_name field %v does not hold the name at [%d,%d)", layout, sniStart, sniEnd)
	}
}

func TestPreviewCountsDelaysWithoutSleeping(t *testing.T) {
	hello := previewHello(t)
	set := previewAddressSet(func(s *config.SetConfig) {
		s.Fragmentation.Strategy, s.Fragmentation.ReverseOrder = "tcp", false
		s.TCP.Seg2Delay = 4000
		s.TCP.Desync.Mode, s.TCP.Desync.PostDesync = "rst", true
	})
	began := time.Now()
	p := RunPreview(&set, hello, PreviewOptions{})
	if took := time.Since(began); took > time.Second {
		t.Fatalf("preview took %v, want no real sleeps", took)
	}
	var segs []PreviewPacket
	for _, pkt := range p.Hello {
		if pkt.Step == stepSegment {
			segs = append(segs, pkt)
		}
	}
	if len(segs) < 2 {
		t.Fatalf("segments %v, want a split hello", previewSteps(p.Hello))
	}
	if gap := segs[1].AtUs - segs[0].AtUs; gap < 4_000_000 {
		t.Errorf("second segment %d us after the first, want the 4 s Segment 2 Delay", gap)
	}
	last := p.Hello[len(p.Hello)-1]
	if last.Step != stepPostDesync || last.AtUs-segs[len(segs)-1].AtUs < postDesyncDelay.Microseconds() {
		t.Errorf("last packet %+v, want the post-desync RST %v after the hello", last, postDesyncDelay)
	}
}

func TestPreviewBoundsTheEngineLoops(t *testing.T) {
	hello := previewHello(t)
	set := previewAddressSet(func(s *config.SetConfig) {
		s.Faking.SNISeqLength = 50_000_000
		s.TCP.Desync.Mode, s.TCP.Desync.Count = "rst", 50_000_000
	})
	began := time.Now()
	p := RunPreview(&set, hello, PreviewOptions{})
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("preview took %v, want the counts bounded", took)
	}
	if !p.Truncated || len(p.Hello) != previewMaxPackets {
		t.Errorf("%d packets, truncated=%v, want %d and truncated", len(p.Hello), p.Truncated, previewMaxPackets)
	}
}

func TestPreviewLeavesTheLogAlone(t *testing.T) {
	buf := &syncBuffer{}
	previous := log.Level(log.CurLevel.Load())
	log.Init(io.Discard, log.LevelDebug, true)
	log.StartCapture(buf)
	t.Cleanup(func() {
		log.StopCapture(buf)
		log.Init(os.Stderr, previous, true)
	})
	hello := previewHello(t)
	cases := append(previewFixedCases(), previewRandomCases()...)
	cases = append(cases, previewCase{"a mutation with a name that is too long", func(s *config.SetConfig) {
		previewMutate(s, "full")
		s.Faking.SNIMutation.FakeSNIs = []string{strings.Repeat("a", 300)}
	}}, previewCase{"a decoy without a payload", func(s *config.SetConfig) {
		s.Fragmentation.Combo.DecoyEnabled, s.Faking.SNIType, s.Faking.PayloadData = true, config.FakePayloadCustom, []byte("a")
	}}, previewCase{"IP fragments without a split position", func(s *config.SetConfig) {
		s.Fragmentation.Strategy, s.Fragmentation.MiddleSNI, s.Fragmentation.SNIPosition = "ip", false, 0
	}}, previewCase{"an overlap that does not fit the MTU", previewComboOverlap(config.MaxSeqOverlapLength)})
	for _, c := range cases {
		for _, sample := range []string{UDPSampleGame, UDPSampleSTUN, UDPSampleDiscord} {
			set := previewAddressSet(c.mod)
			if set.Faking.PayloadData == nil {
				set.Faking.PayloadData = config.FakeSNI1
			}
			set.UDP.DPortFilter, set.UDPPortRanges = "443,5000", config.ParsePortRanges("443,5000")
			RunPreview(&set, hello, PreviewOptions{AddressKnown: true, UDPSample: sample, Seed: 7})
			if lines := buf.String(); lines != "" {
				t.Fatalf("%s: drawing the packets wrote to the log:\n%s", c.name, lines)
			}
		}
	}
	for _, room := range []int{1200, 1300, 1330} {
		set := previewAddressSet(func(s *config.SetConfig) { previewMutate(s, "full") })
		RunPreview(&set, buildClientHello("www.example.org", room, 0xAB), PreviewOptions{Seed: 7})
		if lines := buf.String(); lines != "" {
			t.Fatalf("a mutation that outgrows the packet wrote to the log:\n%s", lines)
		}
	}

	cfg := config.NewConfig()
	set := previewAddressSet(func(s *config.SetConfig) { s.Faking.PayloadData = config.FakeSNI1 })
	w := newTestWorker(t, &cfg)
	captureInjected(t, w)
	w.dropAndInjectTCP(&set, previewDataPacket(hello), previewDst, true)
	for _, want := range []string{"Using fake SNI payload of", "Sending fake SNI packet 1/1 to 203.0.113.10"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("the live engine no longer logs %q:\n%s", want, buf.String())
		}
	}
}

func previewComboOverlap(length int) func(*config.SetConfig) {
	return func(s *config.SetConfig) {
		s.Fragmentation.Strategy, s.Fragmentation.Combo.FirstByteSplit = "combo", true
		s.Fragmentation.SeqOverlapPattern, s.Fragmentation.SeqOverlapLength = []string{"0x16", "0x03", "0x03"}, length
	}
}

func TestPreviewDrawsAnOverlapOnlyWhenTheSegmentFitsTheMTU(t *testing.T) {
	const longest = 1500 - 20 - previewTCPh - 1
	for overlap, want := range map[int]int{longest: longest, longest + 1: 0} {
		set := previewAddressSet(previewComboOverlap(overlap))
		first := PreviewPacket{Seq: 1}
		for _, p := range RunPreview(&set, previewHello(t), PreviewOptions{}).Hello {
			if p.Step == stepSegment && p.Seq < first.Seq {
				first = p
			}
		}
		if first.Seq != -want || first.Overlap != want || first.Len != want+1 {
			t.Errorf("overlap %d: the first piece is drawn as %d bytes at %d with an overlap of %d, want %d bytes at %d with %d", overlap, first.Len, first.Seq, first.Overlap, want+1, -want, want)
		}
	}
}

func TestTheEngineTakesTheStrategyCountsASaveKeeps(t *testing.T) {
	hello := previewHello(t)
	v6 := makeV6TCPPacket(hello, 1)
	for _, count := range []int{-1, -88888888, 88888888} {
		for _, mode := range []string{"grease", "full"} {
			for _, strategy := range []string{"combo", "disorder"} {
				set := previewAddressSet(func(s *config.SetConfig) {
					s.Faking.SNIMutation.Mode, s.Faking.SNIMutation.GreaseCount, s.Faking.SNIMutation.FakeExtCount = mode, count, count
					s.Fragmentation.Strategy, s.Fragmentation.SeqOverlapPattern, s.Fragmentation.SeqOverlapLength = strategy, []string{"0x16"}, count
				})
				cfg := config.NewConfig()
				cfg.Sets = []*config.SetConfig{&set}
				if err := cfg.Validate(); err != nil {
					t.Fatal(err)
				}
				w := newTestWorker(t, &cfg)
				w.clock = func(time.Duration) {}
				sent := captureInjected(t, w)
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				w.dropAndInjectTCP(&set, previewDataPacket(hello), previewDst, true)
				w.dropAndInjectTCPv6(&set, v6, net.ParseIP("2001:db8::1"), true)
				runtime.ReadMemStats(&after)
				if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 8 {
					t.Errorf("count %d, %s, %s: two connections allocated %d MB", count, mode, strategy, mb)
				}
				if len(sent()) == 0 {
					t.Errorf("count %d, %s, %s: nothing was sent", count, mode, strategy)
				}
			}
		}
	}
}

func TestPreviewWSSizeMatchesTheEngineRewrite(t *testing.T) {
	hello := previewHello(t)
	for _, ws := range []config.WSSizeConfig{
		{Enabled: true, Window: 1, StripScale: true},
		{Enabled: true, StripScale: true},
		{Enabled: true, Window: 2, Scale: 2},
		{Enabled: true},
	} {
		set := previewAddressSet(func(s *config.SetConfig) {
			s.Fragmentation.Strategy, s.Faking.SNI = config.ConfigNone, false
			s.TCP.WSSize = ws
		})
		cfg := config.NewConfig()
		cfg.Sets = []*config.SetConfig{&set}
		w := newTestWorker(t, &cfg)
		syn, data := previewSynPacket(), previewDataPacket(hello)
		w.wssize.rewrite(syn, 20, &set, &cfg, time.Now())
		w.wssize.rewrite(data, 20, nil, &cfg, time.Now())
		want := previewSignatures([]PreviewPacket{describePreviewPacket(syn, stepSyn, 0, hello), describePreviewPacket(data, stepHello, 0, hello)})
		p := RunPreview(&set, hello, PreviewOptions{})
		if got := previewSignatures(append(p.Syn, p.Hello...)); !slices.Equal(got, want) {
			t.Errorf("wssize %+v differs from the engine's rewrite\npreview: %v\nengine:  %v", ws, got, want)
		}
	}
}

func liveQUICSignatures(t *testing.T, set *config.SetConfig, hello []byte) []string {
	t.Helper()
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{set}
	cfg.Queue.IsDiscovery = true
	cfg.BuildSetPortRanges()
	w := newTestWorker(t, &cfg)
	sent := captureInjected(t, w)
	initial, _ := previewQUICInitial(hello)
	raw := sock.BuildUDPPacketV4(previewSrc, previewDst, 51234, 443, initial)
	var pkts []PreviewPacket
	if w.ProcessPacket(raw) == engine.VerdictAccept {
		pkts = append(pkts, describePreviewPacket(raw, "", 0, initial))
	}
	for _, out := range sent() {
		if net.IP(out[16:20]).Equal(previewDst) {
			pkts = append(pkts, describePreviewPacket(out, "", 0, initial))
		}
	}
	return quicSignatures(pkts)
}

func quicSignatures(pkts []PreviewPacket) []string {
	out := []string{}
	for _, p := range pkts {
		out = append(out, previewSignature(p))
	}
	return out
}

func previewQUICSet(mod func(*config.SetConfig)) config.SetConfig {
	set := previewAddressSet(mod)
	set.UDPPortRanges = config.ParsePortRanges(set.UDP.DPortFilter)
	return set
}

func TestPreviewQUICInitialCarriesTheHello(t *testing.T) {
	hello := previewHello(t)
	initial, layout := previewQUICInitial(hello)
	if len(initial) != previewQUICSize {
		t.Fatalf("Initial is %d bytes, want %d", len(initial), previewQUICSize)
	}
	if host, ok := sni.ParseQUICClientHelloSNI(initial); !ok || host != "www.youtube.com" {
		t.Fatalf("Initial names %q (ok=%v), want www.youtube.com", host, ok)
	}
	off, n := quic.LocateSNIOffset(initial)
	if off <= 0 || n != len("www.youtube.com") {
		t.Fatalf("SNI at %d+%d, want it located", off, n)
	}
	at := 0
	sniInside := false
	for _, f := range layout {
		if f.Start != at || f.End <= f.Start {
			t.Fatalf("field %+v does not follow byte %d", f, at)
		}
		if f.Name == "server_name" && f.Start <= off && off+n <= f.End {
			sniInside = true
		}
		at = f.End
	}
	if at != len(initial) || !sniInside {
		t.Errorf("layout ends at %d of %d, SNI inside server_name: %v", at, len(initial), sniInside)
	}
}

func TestPreviewQUICMatchesTheLiveEngine(t *testing.T) {
	hello := previewHello(t)
	domains := func(s *config.SetConfig) {
		s.Targets.IPs, s.Targets.IpsToMatch = nil, nil
		s.Targets.SNIDomains, s.Targets.DomainsToMatch = []string{"youtube.com"}, []string{"youtube.com"}
	}
	cases := []struct {
		name  string
		match string
		mod   func(*config.SetConfig)
	}{
		{"off", QUICMatchAddress, func(s *config.SetConfig) { s.UDP.Mode = config.ConfigOff }},
		{"fake", QUICMatchAddress, func(s *config.SetConfig) { s.UDP.Mode, s.UDP.FakeSeqLength, s.UDP.FakeLen = config.UDPModeFake, 2, 64 }},
		{"fake checksum", QUICMatchAddress, func(s *config.SetConfig) {
			s.UDP.Mode, s.UDP.FakeSeqLength, s.UDP.FakeLen, s.UDP.FakingStrategy = config.UDPModeFake, 3, 200, "checksum"
		}},
		{"fake, end first with reverse order on", QUICMatchAddress, func(s *config.SetConfig) {
			s.UDP.Mode, s.UDP.FakeSeqLength, s.UDP.FragmentOrder, s.Fragmentation.ReverseOrder = config.UDPModeFake, 1, config.FragmentOrderEndFirst, true
		}},
		{"fake, start first with reverse order off", QUICMatchAddress, func(s *config.SetConfig) {
			s.UDP.Mode, s.UDP.FakeSeqLength, s.UDP.FragmentOrder, s.Fragmentation.ReverseOrder = config.UDPModeFake, 1, config.FragmentOrderStartFirst, false
		}},
		{"fake, no order with reverse order off", QUICMatchAddress, func(s *config.SetConfig) {
			s.UDP.Mode, s.UDP.FakeSeqLength, s.UDP.FragmentOrder, s.Fragmentation.ReverseOrder = config.UDPModeFake, 1, "", false
		}},
		{"fake QUIC payload", QUICMatchAddress, func(s *config.SetConfig) {
			s.UDP.Mode, s.UDP.FakeSeqLength, s.UDP.FakeLen, s.UDP.FakePayloadFile = config.UDPModeFake, 2, 1200, config.FakePayloadAutoQUIC
		}},
		{"fragments only", QUICMatchAddress, func(s *config.SetConfig) { s.UDP.Mode, s.UDP.FakeSeqLength = config.UDPModeFake, 0 }},
		{"coalesce", QUICMatchAddress, func(s *config.SetConfig) { s.UDP.Mode = config.UDPModeCoalesce }},
		{"drop", QUICMatchAddress, func(s *config.SetConfig) { s.UDP.Mode = config.UDPModeDrop }},
		{"reject", QUICMatchAddress, func(s *config.SetConfig) { s.UDP.Mode = config.UDPModeReject }},
		{"by domain", QUICMatchDomain, func(s *config.SetConfig) { domains(s); s.UDP.Mode, s.UDP.FakeSeqLength = config.UDPModeFake, 2 }},
		{"by port", QUICMatchPort, func(s *config.SetConfig) {
			s.Targets.IPs, s.Targets.IpsToMatch = nil, nil
			s.UDP.Mode, s.UDP.FakeSeqLength, s.UDP.DPortFilter = config.UDPModeFake, 2, "443"
		}},
		{"port filter without 443", QUICMatchPortFilter, func(s *config.SetConfig) {
			domains(s)
			s.UDP.Mode, s.UDP.FakeSeqLength, s.UDP.DPortFilter = config.UDPModeFake, 2, "8443"
		}},
		{"fake, addresses outside the TLS filter", QUICMatchAddress, func(s *config.SetConfig) {
			s.UDP.Mode, s.UDP.FakeSeqLength, s.Targets.TLSVersion = config.UDPModeFake, 2, "1.2"
		}},
		{"fake by port outside the TLS filter", QUICMatchPort, func(s *config.SetConfig) {
			s.Targets.IPs, s.Targets.IpsToMatch = nil, nil
			s.UDP.Mode, s.UDP.FakeSeqLength, s.UDP.DPortFilter, s.Targets.TLSVersion = config.UDPModeFake, 2, "443", "1.2"
		}},
		{"no targets", QUICMatchNone, func(s *config.SetConfig) {
			s.Targets.IPs, s.Targets.IpsToMatch = nil, nil
			s.UDP.Mode, s.UDP.FakeSeqLength = config.UDPModeFake, 2
		}},
		{"calls only", QUICMatchCalls, func(s *config.SetConfig) {
			s.Targets.IPs, s.Targets.IpsToMatch = nil, nil
			s.UDP.Mode, s.UDP.FakeSeqLength, s.UDP.DPortFilter, s.UDP.FilterL7 = config.UDPModeFake, 2, "443", []string{config.UDPL7STUN}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := previewQUICSet(c.mod)
			live := liveQUICSignatures(t, &set, hello)
			p := RunPreview(&set, hello, PreviewOptions{})
			if p.QUIC == nil {
				t.Fatal("no QUIC stage")
			}
			if p.QUIC.Match != c.match {
				t.Errorf("match %q, want %q", p.QUIC.Match, c.match)
			}
			if got := quicSignatures(p.QUIC.Packets); !slices.Equal(got, live) {
				t.Errorf("QUIC stage differs from the engine\npreview: %v\nengine:  %v", got, live)
			}
			if missing, data := previewMissingBytes(p.QUIC.Packets, p.QUIC.Len); data && len(missing) > 0 {
				t.Errorf("the real datagrams leave %d of %d bytes uncovered, first %v", len(missing), p.QUIC.Len, missing[:min(len(missing), 8)])
			}
		})
	}
}

func TestPreviewQUICNamesTheCauseOfEachPacket(t *testing.T) {
	hello := previewHello(t)
	run := func(mod func(*config.SetConfig)) *PreviewQUIC {
		set := previewQUICSet(mod)
		return RunPreview(&set, hello, PreviewOptions{}).QUIC
	}
	steps := func(q *PreviewQUIC) []string {
		var out []string
		for _, p := range q.Packets {
			out = append(out, fmt.Sprintf("%s/%v", p.Step, p.Fake))
		}
		return out
	}

	for _, c := range fragmentOrderCases {
		q := run(func(s *config.SetConfig) {
			s.UDP.Mode, s.UDP.FakeSeqLength, s.Faking.TTL = config.UDPModeFake, 2, previewTTL
			s.UDP.FragmentOrder, s.Fragmentation.ReverseOrder = c.order, c.reverse
		})
		want := []string{"udp_fake/true", "udp_fake/true", "fragment/false", "fragment/false"}
		if got := steps(q); !slices.Equal(got, want) {
			t.Fatalf("%s: steps %v, want %v even when the fake TTL equals the real one", c.name, got, want)
		}
		head, tail := q.Packets[2], q.Packets[3]
		if !c.headFirst {
			head, tail = tail, head
		}
		if head.Seq != 0 || tail.Seq != head.Len || tail.Seq+tail.Len != q.Len {
			t.Errorf("%s: fragments %+v and %+v do not cover the %d byte Initial in that order", c.name, q.Packets[2], q.Packets[3], q.Len)
		}
		if tail.Seq > q.SNIStart+(q.SNIEnd-q.SNIStart)/2 || tail.Seq+8 <= q.SNIStart+(q.SNIEnd-q.SNIStart)/2 {
			t.Errorf("%s: cut at %d, want the 8-byte boundary at or below the middle of the SNI %d-%d", c.name, tail.Seq, q.SNIStart, q.SNIEnd)
		}
	}

	q := run(func(s *config.SetConfig) { s.UDP.Mode = config.UDPModeCoalesce })
	if got := steps(q); !slices.Equal(got, append(slices.Repeat([]string{"udp_fake/true"}, coalesceDecoys), "coalesced/false")) {
		t.Fatalf("coalesce: steps %v", got)
	}
	if q.Layout[0].Name != "padding_packet" || q.Layout[0].End+previewQUICSize != q.Len || q.Packets[coalesceDecoys].Len != q.Len {
		t.Errorf("coalesce: layout starts %+v, len %d, packet %d, want the padding packet ahead of the %d byte Initial", q.Layout[0], q.Len, q.Packets[coalesceDecoys].Len, previewQUICSize)
	}
	if name := fieldAt(q.Layout, q.SNIStart); name != "server_name" {
		t.Errorf("coalesce: SNI start %d falls in %q, want server_name", q.SNIStart, name)
	}

	for _, mode := range []string{config.UDPModeDrop, config.UDPModeReject} {
		if q := run(func(s *config.SetConfig) { s.UDP.Mode = mode }); len(q.Packets) != 0 || q.Mode != mode {
			t.Errorf("%s: %d packets, mode %q, want nothing sent to the server", mode, len(q.Packets), q.Mode)
		}
	}
}

func fieldAt(layout []PreviewField, at int) string {
	for _, f := range layout {
		if f.Start <= at && at < f.End {
			return f.Name
		}
	}
	return ""
}

func TestPreviewQUICCountsDelaysAndBoundsTheFakes(t *testing.T) {
	hello := previewHello(t)
	set := previewQUICSet(func(s *config.SetConfig) {
		s.UDP.Mode, s.UDP.FakeSeqLength, s.UDP.Seg2Delay = config.UDPModeFake, 2, 3000
	})
	began := time.Now()
	q := RunPreview(&set, hello, PreviewOptions{}).QUIC
	if took := time.Since(began); took > time.Second {
		t.Fatalf("preview took %v, want the 3 s delays counted, not slept", took)
	}
	if n := len(q.Packets); n != 4 || q.Packets[1].AtUs != 3_000_000 || q.Packets[3].AtUs-q.Packets[2].AtUs != 3_000_000 {
		t.Errorf("packets %+v, want a fake every 3 s and 3 s between the fragments", q.Packets)
	}

	set = previewQUICSet(func(s *config.SetConfig) { s.UDP.Mode, s.UDP.FakeSeqLength = config.UDPModeFake, 50_000_000 })
	began = time.Now()
	p := RunPreview(&set, hello, PreviewOptions{})
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("preview took %v, want the fake count bounded", took)
	}
	if !p.QUIC.Truncated || p.Truncated || len(p.QUIC.Packets) != previewMaxPackets {
		t.Errorf("%d packets, truncated=%v (TCP %v), want %d and only the QUIC stage truncated", len(p.QUIC.Packets), p.QUIC.Truncated, p.Truncated, previewMaxPackets)
	}
}

func TestPreviewOfABlockingSetDrawsNoTCP(t *testing.T) {
	hello := previewHello(t)
	set := previewQUICSet(func(s *config.SetConfig) { s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock })
	p := RunPreview(&set, hello, PreviewOptions{})
	if !p.Blocked || p.Routed || len(p.Syn) != 0 || len(p.Hello) != 0 {
		t.Errorf("blocked=%v routed=%v syn=%d hello=%d, want a blocked set with no TCP drawn", p.Blocked, p.Routed, len(p.Syn), len(p.Hello))
	}
}

func TestPreviewQUICFollowsRouting(t *testing.T) {
	hello := previewHello(t)
	noTargets := func(s *config.SetConfig) { s.Targets.IPs, s.Targets.IpsToMatch = nil, nil }
	domains := func(s *config.SetConfig) {
		noTargets(s)
		s.Targets.SNIDomains, s.Targets.DomainsToMatch = []string{"youtube.com"}, []string{"youtube.com"}
	}
	block := func(s *config.SetConfig) {
		s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock
		s.UDP.Mode, s.UDP.FakeSeqLength = config.UDPModeFake, 2
	}
	proxy := func(udp bool) func(*config.SetConfig) {
		return func(s *config.SetConfig) {
			s.Routing.Enabled, s.Routing.Mode, s.Routing.Upstream.UDP = true, config.RoutingModeProxy, udp
			s.UDP.Mode, s.UDP.FakeSeqLength = config.UDPModeFake, 2
		}
	}
	cases := []struct {
		name  string
		route string
		live  bool
		mod   func(*config.SetConfig)
	}{
		{"block by address", QUICRouteBlocked, true, block},
		{"block by domain", QUICRouteBlocked, true, func(s *config.SetConfig) { domains(s); block(s) }},
		{"block by port takes no QUIC by SNI alone", "", true, func(s *config.SetConfig) { noTargets(s); block(s); s.UDP.DPortFilter = "443" }},
		{"block by port with QUIC Matching all", QUICRouteBlocked, true, func(s *config.SetConfig) {
			noTargets(s)
			block(s)
			s.UDP.DPortFilter, s.UDP.FilterQUIC = "443", config.QUICFilterAll
		}},
		{"block of calls only", "", true, func(s *config.SetConfig) {
			noTargets(s)
			block(s)
			s.UDP.DPortFilter, s.UDP.FilterL7 = "443,3478", []string{config.UDPL7STUN}
		}},
		{"mtproto-ws leaves UDP to the set", "", true, func(s *config.SetConfig) {
			s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeMTProtoWS
			s.UDP.Mode, s.UDP.FakeSeqLength = config.UDPModeFake, 2
		}},
		{"proxy without UDP refuses QUIC", QUICRouteRefused, false, proxy(false)},
		{"proxy with UDP routes it", QUICRouteRouted, false, proxy(true)},
		{"proxy with UDP and Block QUIC refuses it", QUICRouteRefused, false, func(s *config.SetConfig) {
			proxy(true)(s)
			s.UDP.Mode, s.UDP.FilterQUIC = config.UDPModeReject, config.QUICFilterAll
		}},
		{"UDP routed by port", QUICRouteRouted, false, func(s *config.SetConfig) {
			noTargets(s)
			proxy(true)(s)
			s.UDP.DPortFilter, s.Routing.SourceInterfaces = "443", []string{"br0"}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := previewQUICSet(c.mod)
			q := RunPreview(&set, hello, PreviewOptions{}).QUIC
			if q == nil || q.Route != c.route {
				t.Fatalf("route %+v, want %q", q, c.route)
			}
			if c.route != "" && len(q.Packets) != 0 {
				t.Errorf("%d packets drawn for a %s Initial, want none", len(q.Packets), c.route)
			}
			if !c.live {
				return
			}
			if got, live := quicSignatures(q.Packets), liveQUICSignatures(t, &set, hello); !slices.Equal(got, live) {
				t.Errorf("QUIC stage differs from the engine\npreview: %v\nengine:  %v", got, live)
			}
		})
	}
}

func TestPreviewUnlistedHostAgreesWithTheEngine(t *testing.T) {
	server := net.IPv4(203, 0, 113, 10)
	client := net.IPv4(198, 51, 100, 7)
	const host = "example.org"
	cases := []struct {
		name           string
		edit           func(*config.SetConfig)
		learn, collect bool
	}{
		{name: "learned address", learn: true},
		{name: "learned address, QUIC matched by destination", learn: true, edit: func(s *config.SetConfig) { s.UDP.FilterQUIC = config.QUICFilterAll }},
		{name: "listed address", edit: func(s *config.SetConfig) {
			s.Targets.IPs, s.Targets.IpsToMatch = []string{"203.0.113.0/24"}, []string{"203.0.113.0/24"}
		}},
		{name: "collected address", collect: true, edit: func(s *config.SetConfig) { s.Targets.UseCollectedIPs = true }},
		{name: "listed address outside the TLS filter", edit: func(s *config.SetConfig) {
			s.Targets.IPs, s.Targets.IpsToMatch = []string{"203.0.113.0/24"}, []string{"203.0.113.0/24"}
			s.Targets.TLSVersion = "1.2"
		}},
		{name: "domain only", edit: func(s *config.SetConfig) { s.Targets.DomainOnly = true }},
		{name: "domain only, address learned", learn: true, edit: func(s *config.SetConfig) { s.Targets.DomainOnly = true }},
		{name: "learned address outside the TLS filter", learn: true, edit: func(s *config.SetConfig) { s.Targets.TLSVersion = "1.2" }},
		{name: "learned address outside the TLS filter, packets duplicated", learn: true, edit: func(s *config.SetConfig) {
			s.Targets.TLSVersion = "1.2"
			s.TCP.Duplicate.Enabled, s.TCP.Duplicate.Count = true, 2
		}},
		{name: "block, address learned", learn: true, edit: func(s *config.SetConfig) {
			s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock
		}},
		{name: "block, address learned, QUIC matched by destination", learn: true, edit: func(s *config.SetConfig) {
			s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock
			s.UDP.FilterQUIC = config.QUICFilterAll
		}},
		{name: "block, listed address", edit: func(s *config.SetConfig) {
			s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock
			s.Targets.IPs, s.Targets.IpsToMatch = []string{"203.0.113.0/24"}, []string{"203.0.113.0/24"}
		}},
	}
	for i, c := range cases {
		build := func() *config.SetConfig {
			set := newFragmentingYTImagesSet()
			set.Id, set.Name, set.Enabled = "yt", "yt", true
			set.Targets.SNIDomains, set.Targets.DomainsToMatch = []string{"youtube.com"}, []string{"youtube.com"}
			set.Targets.DomainOnly = false
			set.TCP.SynFake = true
			set.UDP.Mode = config.UDPModeDrop
			if c.edit != nil {
				c.edit(&set)
			}
			return &set
		}
		prepare := func(t *testing.T, w *Worker) {
			t.Helper()
			if c.collect {
				w.matcher.Store(buildMatcher(storeCollectedView(w, []string{server.String()})))
				if ok, _ := w.getMatcher().MatchIPWithSource(server, ""); !ok {
					t.Fatal("setup: the collected address is not matched")
				}
			}
			if c.learn {
				set := w.getConfig().Sets[0]
				w.getMatcher().LearnIPToDomain(server, "youtube.com", set)
				if ok, _, _ := w.getMatcher().MatchLearnedIP(server); ok == set.Targets.DomainOnly {
					t.Fatalf("setup: learned %v for a set with domain only %v", ok, set.Targets.DomainOnly)
				}
			}
		}
		tcpWant, quicWant := PreviewUnlistedHost(build())
		t.Run(c.name+"/tcp", func(t *testing.T) {
			w, sent := heldHelloWorker(t, build())
			prepare(t, w)
			handled := func(id uint32, raw []byte) bool {
				q := &verdictLog{}
				queueTo(w, q, id, raw)
				got := q.waitFor(1, 200*time.Millisecond)
				return len(sent()) > 0 || slices.ContainsFunc(got, func(v heldVerdict) bool { return v.verdict == nfqueue.NfDrop })
			}
			packet := func(payload []byte, seq uint32, flags byte) []byte {
				p := makeV4TCPPacketFlags(payload, seq, flags)
				copy(p[12:16], client.To4())
				copy(p[16:20], server.To4())
				return p
			}
			drawn := tcpWant == HostMatchAddress || tcpWant == HostMatchLearned
			syn := handled(1, packet(nil, 1000, 0x02))
			hello := handled(2, packet(buildClientHello(host, 16, 0xAB), 1001, 0x18))
			if hello != drawn || (drawn || tcpWant == HostMatchTLSFilter) && !syn {
				t.Errorf("preview says %q; the engine handled the SYN %v and the ClientHello %v", tcpWant, syn, hello)
			}
		})
		t.Run(c.name+"/quic", func(t *testing.T) {
			w := newQUICFlowWorker(t, build())
			sent := captureInjected(t, w)
			prepare(t, w)
			initial := buildQUICInitialWithSNI(t, []byte{0x7A, byte(i), 3, 4, 5, 6, 7, 8}, host)
			verdict := w.ProcessPacket(makeV4UDPPacket(initial, client, server, uint16(40000+i), 443))
			handled := verdict != engine.VerdictAccept || len(sent()) > 0
			if drawn := quicWant == HostMatchAddress || quicWant == HostMatchLearned; handled != drawn {
				t.Errorf("preview says %q; the engine handled the QUIC Initial %v (verdict %v)", quicWant, handled, verdict)
			}
		})
	}
}

func liveSetsStages(t *testing.T, sets []*config.SetConfig, hello []byte, prepare func(*Worker)) (syn, data, initial []string) {
	t.Helper()
	cfg := config.NewConfig()
	cfg.Sets = sets
	cfg.Queue.IsDiscovery = true
	cfg.BuildSetPortRanges()
	w := newTestWorker(t, &cfg)
	if prepare != nil {
		prepare(w)
	}
	sent := captureInjected(t, w)
	run := func(pkt []byte, step string) []string {
		var pkts []PreviewPacket
		if w.ProcessPacket(pkt) == engine.VerdictAccept {
			pkts = append(pkts, describePreviewPacket(pkt, step, 0, hello))
		}
		for _, raw := range sent() {
			pkts = append(pkts, describePreviewPacket(raw, step, 0, hello))
		}
		return previewSignatures(pkts)
	}
	syn, data = run(previewSynPacket(), stepSyn), run(previewDataPacket(hello), stepHello)
	quicInitial, _ := previewQUICInitial(hello)
	raw := sock.BuildUDPPacketV4(previewSrc, previewDst, 51234, 443, quicInitial)
	var pkts []PreviewPacket
	if w.ProcessPacket(raw) == engine.VerdictAccept {
		pkts = append(pkts, describePreviewPacket(raw, "", 0, quicInitial))
	}
	for _, out := range sent() {
		if net.IP(out[16:20]).Equal(previewDst) {
			pkts = append(pkts, describePreviewPacket(out, "", 0, quicInitial))
		}
	}
	return syn, data, quicSignatures(pkts)
}

func previewEscalationPrimary(mod func(*config.SetConfig)) *config.SetConfig {
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "primary", "primary", true
	set.Targets.SNIDomains, set.Targets.DomainsToMatch = []string{"youtube.com"}, []string{"youtube.com"}
	set.Escalate.To = "backup"
	set.TCP.RSTProtection.Enabled = false
	set.UDP.Mode = config.ConfigOff
	if mod != nil {
		mod(&set)
	}
	return &set
}

func previewEscalationBackup(mod func(*config.SetConfig)) *config.SetConfig {
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "backup", "backup", true
	set.Fragmentation.Strategy, set.Faking.SNI, set.TCP.Desync.PostDesync = "combo", true, true
	set.TCP.RSTProtection.Enabled = false
	set.TCP.SynFake, set.TCP.SynFakeLen = true, 64
	set.UDP.Mode, set.UDP.FakeSeqLength = config.UDPModeFake, 2
	if mod != nil {
		mod(&set)
	}
	set.Fragmentation.FillSeqOverlapBytes()
	return &set
}

func previewEscalateYouTube(learned bool) func(*Worker) {
	return func(w *Worker) {
		w.destState.SetEscalation("www.youtube.com", "backup", escalateReasonStall, time.Hour)
		if learned {
			w.getMatcher().LearnIPToDomain(previewDst, "www.youtube.com", w.getConfig().Sets[0])
		}
	}
}

func previewCompareStages(t *testing.T, p *Preview, syn, data, initial []string) {
	t.Helper()
	if got := previewSignatures(p.Syn); !slices.Equal(got, syn) {
		t.Errorf("SYN stage differs from the engine\npreview: %v\nengine:  %v", got, syn)
	}
	if got := previewSignatures(p.Hello); !slices.Equal(got, data) {
		t.Errorf("ClientHello stage differs from the engine\npreview: %v\nengine:  %v", got, data)
	}
	if p.QUIC == nil {
		t.Fatal("no QUIC stage")
	}
	if got := quicSignatures(p.QUIC.Packets); !slices.Equal(got, initial) {
		t.Errorf("QUIC stage differs from the engine\npreview: %v\nengine:  %v", got, initial)
	}
}

func TestPreviewDrawsWhatAnEscalatedHostGets(t *testing.T) {
	hello, err := tlsgen.GenerateTLSClientHello("www.youtube.com")
	if err != nil {
		t.Fatal(err)
	}
	backups := []previewSetCase{
		{"no targets", nil},
		{"own addresses outside the TLS filter", func(s *config.SetConfig) {
			s.Targets.IPs, s.Targets.IpsToMatch, s.Targets.TLSVersion = []string{"198.51.100.0/24"}, []string{"198.51.100.0/24"}, "1.2"
		}},
		{"port filters without 443", func(s *config.SetConfig) { s.TCP.DPortFilter, s.UDP.DPortFilter = "8443", "8443" }},
		{"domain only", func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.DomainsToMatch, s.Targets.DomainOnly = []string{"example.org"}, []string{"example.org"}, true
		}},
		{"QUIC Matching disabled", func(s *config.SetConfig) { s.UDP.FilterQUIC = "disabled" }},
		{"duplicate and window", func(s *config.SetConfig) {
			s.TCP.WSSize.Enabled = true
			s.TCP.Duplicate.Enabled, s.TCP.Duplicate.Count = true, 2
		}},
	}
	listing := []previewSetCase{
		{"lists the host, port filters without 443", func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.DomainsToMatch = []string{"youtube.com"}, []string{"youtube.com"}
			s.TCP.DPortFilter, s.UDP.DPortFilter = "8443", "8443"
		}},
		{"lists the host, domain only", func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.DomainsToMatch, s.Targets.DomainOnly = []string{"youtube.com"}, []string{"youtube.com"}, true
		}},
		{"lists the host outside its TLS filter", func(s *config.SetConfig) {
			s.Targets.SNIDomains, s.Targets.DomainsToMatch, s.Targets.TLSVersion = []string{"youtube.com"}, []string{"youtube.com"}, "1.2"
		}},
	}
	winningTheHello := []previewSetCase{
		{"primary", nil},
		{"domain only primary", func(s *config.SetConfig) { s.Targets.DomainOnly = true }},
		{"domain only primary with the address", func(s *config.SetConfig) {
			s.Targets.DomainOnly, s.Targets.IPs, s.Targets.IpsToMatch = true, []string{previewDst.String() + "/32"}, []string{previewDst.String() + "/32"}
		}},
	}
	primaries := append(slices.Clone(winningTheHello), previewSetCase{"primary outside its TLS filter", func(s *config.SetConfig) { s.Targets.TLSVersion = "1.2" }})
	for _, group := range []struct{ backups, primaries []previewSetCase }{{backups, primaries}, {listing, winningTheHello}} {
		for _, b := range group.backups {
			for _, pc := range group.primaries {
				for _, learned := range []bool{true, false} {
					t.Run(fmt.Sprintf("%s/%s/learned %v", b.name, pc.name, learned), func(t *testing.T) {
						primary, backup := previewEscalationPrimary(pc.mod), previewEscalationBackup(b.mod)
						syn, data, initial := liveSetsStages(t, []*config.SetConfig{primary, backup}, hello, previewEscalateYouTube(learned))
						if len(data) < 2 || len(initial) < 2 {
							t.Fatalf("the engine sent %d ClientHello and %d QUIC packets, want the backup's strategy", len(data), len(initial))
						}
						p := RunPreview(backup, hello, PreviewOptions{AddressKnown: learned, EscalatedFrom: primary, QUICTaker: primary})
						if p.PortFilter || p.OutsideTLS || p.Blocked || p.Routed {
							t.Errorf("port filter %v, outside the TLS filter %v, blocked %v, routed %v; want the strategy", p.PortFilter, p.OutsideTLS, p.Blocked, p.Routed)
						}
						previewCompareStages(t, p, syn, data, initial)
					})
				}
			}
		}
	}
}

func TestPreviewEscalatesOnlyThePortsThePrimaryTakes(t *testing.T) {
	hello, err := tlsgen.GenerateTLSClientHello("www.youtube.com")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name        string
		mod         func(*config.SetConfig)
		tcp, quic   bool
		compareTCP  bool
		compareQUIC bool
	}{
		{"no port filters", nil, true, true, true, true},
		{"TCP Port Filter without 443", func(s *config.SetConfig) { s.TCP.DPortFilter = "8443" }, false, true, false, true},
		{"UDP Port Filter without 443", func(s *config.SetConfig) { s.UDP.DPortFilter = "8443" }, true, false, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			primary, backup := previewEscalationPrimary(c.mod), previewEscalationBackup(nil)
			if tcp, quic := PreviewTakes443(primary); tcp != c.tcp || quic != c.quic {
				t.Fatalf("escalates TCP %v and QUIC %v, want %v and %v", tcp, quic, c.tcp, c.quic)
			}
			syn, data, initial := liveSetsStages(t, []*config.SetConfig{primary, backup}, hello, previewEscalateYouTube(true))
			if c.tcp != (len(data) > 1) || c.quic != (len(initial) > 1) {
				t.Fatalf("the engine sent %d ClientHello and %d QUIC packets, want the strategy on TCP %v and QUIC %v", len(data), len(initial), c.tcp, c.quic)
			}
			opts := PreviewOptions{AddressKnown: true, EscalatedFrom: primary}
			if c.quic {
				opts.QUICTaker = primary
			}
			p := RunPreview(backup, hello, opts)
			if c.compareTCP {
				if got := previewSignatures(p.Hello); !slices.Equal(got, data) {
					t.Errorf("ClientHello stage differs from the engine\npreview: %v\nengine:  %v", got, data)
				}
				if got := previewSignatures(p.Syn); !slices.Equal(got, syn) {
					t.Errorf("SYN stage differs from the engine\npreview: %v\nengine:  %v", got, syn)
				}
			}
			if got := quicSignatures(p.QUIC.Packets); c.compareQUIC && !slices.Equal(got, initial) {
				t.Errorf("QUIC stage differs from the engine\npreview: %v\nengine:  %v", got, initial)
			}
		})
	}
}

func TestPreviewDrawsTheEscalationOfAHostWhoseQUICAnotherSetTakes(t *testing.T) {
	hello, err := tlsgen.GenerateTLSClientHello("www.youtube.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name    string
		mod     func(*config.SetConfig)
		follows bool
	}{
		{"leaves QUIC alone", nil, true},
		{"drops QUIC", func(s *config.SetConfig) { s.UDP.Mode = config.UDPModeDrop }, true},
		{"blocks", func(s *config.SetConfig) { s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock }, false},
	} {
		for _, below := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/below %v", c.name, below), func(t *testing.T) {
				taker := previewEscalationPrimary(c.mod)
				taker.Id, taker.Name, taker.Escalate.To = "quic", "quic", ""
				taker.TCP.DPortFilter, taker.UDP.DPortFilter = "53", "443"
				primary, backup := previewEscalationPrimary(nil), previewEscalationBackup(nil)
				sets := []*config.SetConfig{taker, primary, backup}
				if below {
					primary.UDP.DPortFilter = "8443"
					sets = []*config.SetConfig{primary, taker, backup}
				}
				syn, data, initial := liveSetsStages(t, sets, hello, func(w *Worker) {
					if to := w.tryEscalate(w.getConfig(), primary, "www.youtube.com", "", previewDst, escalateReasonStall, 0x0304, 4); to == nil || to.Id != "backup" {
						t.Fatalf("the primary escalated to %v, want the backup", to)
					}
				})
				if len(data) < 2 || c.follows != (len(initial) > 1) {
					t.Fatalf("the engine sent %d ClientHello and %d QUIC packets, want the backup's ClientHello and its QUIC %v", len(data), len(initial), c.follows)
				}
				p := RunPreview(backup, hello, PreviewOptions{EscalatedFrom: primary, QUICTaker: taker})
				if c.follows {
					previewCompareStages(t, p, syn, data, initial)
				} else if p.QUIC.Match != QUICMatchNone || len(p.QUIC.Packets) != 1 {
					t.Errorf("QUIC drawn as %q with %d packets, want none of the backup's", p.QUIC.Match, len(p.QUIC.Packets))
				}
			})
		}
	}
}

func TestPreviewDrawsABlockSetByItsPortFilters(t *testing.T) {
	hello, err := tlsgen.GenerateTLSClientHello("www.youtube.com")
	if err != nil {
		t.Fatal(err)
	}
	block := func(tcp, udp string) func(*config.SetConfig) {
		return func(s *config.SetConfig) {
			s.Id, s.Name = "block", "block"
			s.Escalate.To = ""
			s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock
			s.TCP.DPortFilter, s.UDP.DPortFilter = tcp, udp
		}
	}
	cases := []struct {
		name             string
		sets             func() (*config.SetConfig, []*config.SetConfig, *config.SetConfig)
		prepare          func(*Worker)
		tcpBlocked, quic bool
	}{
		{"domains, no port filter", func() (*config.SetConfig, []*config.SetConfig, *config.SetConfig) {
			s := previewEscalationPrimary(block("", ""))
			return s, []*config.SetConfig{s}, nil
		}, nil, true, true},
		{"domains, TCP Port Filter without 443", func() (*config.SetConfig, []*config.SetConfig, *config.SetConfig) {
			s := previewEscalationPrimary(block("8443", ""))
			return s, []*config.SetConfig{s}, nil
		}, nil, false, true},
		{"domains, UDP Port Filter without 443", func() (*config.SetConfig, []*config.SetConfig, *config.SetConfig) {
			s := previewEscalationPrimary(block("", "8443"))
			return s, []*config.SetConfig{s}, nil
		}, nil, true, false},
		{"domains, both Port Filters without 443", func() (*config.SetConfig, []*config.SetConfig, *config.SetConfig) {
			s := previewEscalationPrimary(block("8443", "8443"))
			return s, []*config.SetConfig{s}, nil
		}, previewHintYouTube, false, false},
		{"escalation target, both Port Filters without 443", func() (*config.SetConfig, []*config.SetConfig, *config.SetConfig) {
			primary := previewEscalationPrimary(nil)
			backup := previewEscalationBackup(func(s *config.SetConfig) {
				s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock
				s.TCP.DPortFilter, s.UDP.DPortFilter = "8443", "8443"
			})
			return backup, []*config.SetConfig{primary, backup}, primary
		}, previewEscalateYouTube(true), true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set, sets, from := c.sets()
			syn, data, initial := liveSetsStages(t, sets, hello, c.prepare)
			passed := slices.ContainsFunc(data, func(sig string) bool { return strings.Contains(sig, "len=663") })
			if passed == c.tcpBlocked || (len(initial) == 0) != c.quic {
				t.Fatalf("the engine passed the ClientHello %v and sent %d QUIC packets; want TCP blocked %v, QUIC blocked %v", passed, len(initial), c.tcpBlocked, c.quic)
			}
			p := RunPreview(set, hello, PreviewOptions{AddressKnown: true, EscalatedFrom: from, QUICTaker: from})
			if p.Blocked != c.tcpBlocked || p.PortFilter == c.tcpBlocked {
				t.Errorf("blocked %v, port filter %v; want blocked %v", p.Blocked, p.PortFilter, c.tcpBlocked)
			}
			if !c.tcpBlocked {
				if got := previewSignatures(p.Syn); !slices.Equal(got, syn) {
					t.Errorf("SYN stage differs from the engine\npreview: %v\nengine:  %v", got, syn)
				}
				if got := previewSignatures(p.Hello); !slices.Equal(got, data) {
					t.Errorf("ClientHello stage differs from the engine\npreview: %v\nengine:  %v", got, data)
				}
			}
			if (p.QUIC.Route == QUICRouteBlocked) != c.quic {
				t.Errorf("QUIC route %q, want blocked %v", p.QUIC.Route, c.quic)
			}
			if got := quicSignatures(p.QUIC.Packets); !c.quic && !slices.Equal(got, initial) {
				t.Errorf("QUIC stage differs from the engine\npreview: %v\nengine:  %v", got, initial)
			}
		})
	}
}

func TestPreviewKeepsTheBlockOrRouteOfASetWithAddressesOutsideItsPortFilters(t *testing.T) {
	hello, err := tlsgen.GenerateTLSClientHello("example.org")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		mod    func(*config.SetConfig)
		routed bool
	}{
		{"block by address", func(s *config.SetConfig) { s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock }, false},
		{"block by collected addresses", func(s *config.SetConfig) {
			s.Targets.IPs, s.Targets.IpsToMatch, s.Targets.UseCollectedIPs = nil, nil, true
			s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock
		}, false},
		{"proxy", func(s *config.SetConfig) { s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeProxy }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := previewAddressSet(func(s *config.SetConfig) {
				c.mod(s)
				previewTCPPorts(s, "8443")
				s.UDP.DPortFilter = "8443"
				s.UDPPortRanges = config.ParsePortRanges("8443")
			})
			p := RunPreview(&set, hello, PreviewOptions{AddressKnown: true})
			if p.PortFilter || p.Blocked == c.routed || p.Routed != c.routed {
				t.Errorf("port filter %v, blocked %v, routed %v; want the set's own drawing", p.PortFilter, p.Blocked, p.Routed)
			}
			if !c.routed && p.QUIC.Route != QUICRouteBlocked {
				t.Errorf("QUIC route %q, want blocked: the firewall drops every port of the set's addresses", p.QUIC.Route)
			}
		})
	}
	geosite := previewAddressSet(func(s *config.SetConfig) {
		s.Targets.IPs, s.Targets.IpsToMatch, s.Targets.GeoSiteCategories = nil, nil, []string{"youtube"}
		s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock
		previewTCPPorts(s, "8443")
	})
	if p := RunPreview(&geosite, hello, PreviewOptions{AddressKnown: true}); p.Blocked || !p.PortFilter {
		t.Errorf("a block set with only a geosite category: blocked %v, port filter %v; want the port filter", p.Blocked, p.PortFilter)
	}
}

func TestPreviewDrawsWhatAFakeClientHelloCarries(t *testing.T) {
	hello := previewHello(t)
	set := previewAddressSet(nil)
	p := RunPreview(&set, hello, PreviewOptions{})
	fake := p.Hello[0]
	if fake.Step != stepFakeHello || fake.SNI == "" || fake.SNI == "www.youtube.com" {
		t.Fatalf("first packet %+v, want the fake ClientHello with a server name of its own", fake)
	}
	if !slices.ContainsFunc(fake.Layout, func(f PreviewField) bool { return f.Name == "server_name" && f.End <= fake.Len }) {
		t.Errorf("fake layout %v, want its own server_name inside its %d bytes", fake.Layout, fake.Len)
	}
	for _, pkt := range p.Hello[1:] {
		if pkt.SNI != "" || pkt.Layout != nil {
			t.Errorf("packet %+v carries a field map, want it only on the fake ClientHello", pkt)
		}
	}
	zero := previewAddressSet(func(s *config.SetConfig) { s.Faking.SNIType = config.FakePayloadZero })
	if z := RunPreview(&zero, hello, PreviewOptions{}).Hello[0]; z.Step != stepFakeHello || z.SNI != "" || z.Layout != nil {
		t.Errorf("all-zero fake %+v, want no field map", z)
	}
	notHello := previewAddressSet(func(s *config.SetConfig) {
		s.Faking.SNIType = config.FakePayloadCustom
		s.Faking.CustomPayload = "\x16 is not a ClientHello record"
	})
	if c := RunPreview(&notHello, hello, PreviewOptions{}).Hello[0]; c.Step != stepFakeHello || c.Layout != nil {
		t.Errorf("fake %+v starting with a handshake byte but no ClientHello record, want no field map", c)
	}
	whole := previewAddressSet(func(s *config.SetConfig) { s.Fragmentation.Strategy = config.ConfigNone })
	sent := RunPreview(&whole, hello, PreviewOptions{}).Hello
	if !slices.ContainsFunc(sent, func(p PreviewPacket) bool { return !p.Fake && p.Len == len(hello) }) {
		t.Fatalf("packets %+v, want the real ClientHello sent whole", sent)
	}
	for _, pkt := range sent {
		if !pkt.Fake && pkt.Layout != nil {
			t.Errorf("real packet %+v carries a field map, want it only on fakes", pkt)
		}
	}
}

func TestPreviewPassesTheClientHelloOfABlockSetWithoutDomainsOrAddresses(t *testing.T) {
	hello, err := tlsgen.GenerateTLSClientHello("www.youtube.com")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		mod  func(*config.SetConfig)
	}{
		{"default", nil},
		{"QUIC Matching all", func(s *config.SetConfig) { s.UDP.FilterQUIC = config.QUICFilterAll }},
		{"syn fake", func(s *config.SetConfig) { s.TCP.SynFake = true }},
		{"drop sack", func(s *config.SetConfig) { s.TCP.DropSACK = true }},
		{"drop sack with md5 syn", func(s *config.SetConfig) { s.TCP.DropSACK, s.Faking.TCPMD5 = true, true }},
		{"duplicate", func(s *config.SetConfig) { s.TCP.Duplicate.Enabled, s.TCP.Duplicate.Count = true, 3 }},
		{"wssize", func(s *config.SetConfig) { s.TCP.WSSize.Enabled, s.TCP.WSSize.Window = true, 1 }},
		{"desync and fake sni", func(s *config.SetConfig) { s.TCP.Desync.Mode, s.Faking.SNI = "rst", true }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			set := config.NewSetConfig()
			set.Id, set.Name, set.Enabled = "block", "block", true
			set.Routing.Enabled, set.Routing.Mode = true, config.RoutingModeBlock
			set.TCP.DPortFilter, set.UDP.DPortFilter = "443", "443"
			if c.mod != nil {
				c.mod(&set)
			}
			syn, data, initial := liveSetsStages(t, []*config.SetConfig{&set}, hello, nil)
			if !slices.ContainsFunc(data, func(sig string) bool { return strings.Contains(sig, "len=663") }) {
				t.Fatalf("the engine did not pass the ClientHello: %v", data)
			}
			p := RunPreview(&set, hello, PreviewOptions{AddressKnown: true})
			if p.Blocked || p.PortFilter || p.Strategy != "" {
				t.Errorf("blocked %v, port filter %v, strategy %q; want the ClientHello drawn as the engine passes it", p.Blocked, p.PortFilter, p.Strategy)
			}
			if got := previewSignatures(p.Syn); !slices.Equal(got, syn) {
				t.Errorf("SYN stage differs from the engine\npreview: %v\nengine:  %v", got, syn)
			}
			if got := previewSignatures(p.Hello); !slices.Equal(got, data) {
				t.Errorf("ClientHello stage differs from the engine\npreview: %v\nengine:  %v", got, data)
			}
			if got := quicSignatures(p.QUIC.Packets); !slices.Equal(got, initial) {
				t.Errorf("QUIC stage differs from the engine\npreview: %v\nengine:  %v", got, initial)
			}
		})
	}
}
