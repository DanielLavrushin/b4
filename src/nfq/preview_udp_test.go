package nfq

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/discord"
	"github.com/daniellavrushin/b4/engine"
	"github.com/daniellavrushin/b4/netif"
	"github.com/daniellavrushin/b4/quic"
	"github.com/daniellavrushin/b4/sock"
	"github.com/daniellavrushin/b4/stun"
)

func previewUDPSet(mod func(*config.SetConfig)) *config.SetConfig {
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "preview", "preview", true
	set.UDP.DPortFilter, set.UDP.FakeSeqLength = "50000-50100", 2
	if mod != nil {
		mod(&set)
	}
	set.UDPPortRanges = config.ParsePortRanges(set.UDP.DPortFilter)
	set.Fragmentation.FillSeqOverlapBytes()
	return &set
}

func previewUDPAddresses(s *config.SetConfig) {
	s.Targets.IPs, s.Targets.IpsToMatch = []string{previewDst.String()}, []string{previewDst.String()}
}

func previewUDPDomains(s *config.SetConfig) {
	s.Targets.SNIDomains, s.Targets.DomainsToMatch = []string{"youtube.com"}, []string{"youtube.com"}
}

func previewUDPBlock(s *config.SetConfig) {
	s.Routing.Enabled, s.Routing.Mode = true, config.RoutingModeBlock
}

func udpSignatures(pkts []PreviewPacket) []string {
	out := []string{}
	for _, p := range pkts {
		out = append(out, fmt.Sprintf("fake=%v %s", p.Fake, previewSignature(p)))
	}
	return out
}

func liveDatagram(t *testing.T, set *config.SetConfig, sample string, port int, prepare func(*Worker)) ([]string, string) {
	t.Helper()
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{set}
	cfg.Queue.IsDiscovery = true
	cfg.BuildSetPortRanges()
	w := newTestWorker(t, &cfg)
	if prepare != nil {
		prepare(w)
	}
	sent := captureInjected(t, w)
	payload, _ := previewUDPSample(sample)
	raw := sock.BuildUDPPacketV4(previewSrc, previewDst, 51234, uint16(port), payload)
	var pkts []PreviewPacket
	outcome := "dropped"
	if w.ProcessPacket(raw) == engine.VerdictAccept {
		outcome = "unchanged"
		pkts = append(pkts, describePreviewPacket(raw, stepDatagram, 0, payload))
	}
	for _, out := range sent() {
		if net.IP(out[16:20]).Equal(previewDst) {
			outcome = "sent"
			pkts = append(pkts, describePreviewPacket(out, stepDatagram, 0, payload))
		}
	}
	return udpSignatures(pkts), outcome
}

func previewDatagramOutcome(u *PreviewUDP) string {
	switch {
	case slices.ContainsFunc(u.Packets, func(p PreviewPacket) bool { return p.Fake }):
		return "sent"
	case len(u.Packets) == 0:
		return "dropped"
	}
	return "unchanged"
}

func runPreviewDatagram(t *testing.T, set *config.SetConfig, sample string) *PreviewUDP {
	t.Helper()
	u := RunPreview(set, previewHello(t), PreviewOptions{UDPSample: sample}).UDP
	if u == nil {
		t.Fatal("no UDP datagram stage")
	}
	return u
}

func TestPreviewDatagramSamplesClassifyAsIntended(t *testing.T) {
	for _, c := range []struct {
		sample, class string
		size          int
		isSTUN, voice bool
	}{
		{UDPSampleGame, "", 64, false, false},
		{UDPSampleSTUN, config.UDPL7STUN, 20, true, false},
		{UDPSampleDiscord, config.UDPL7Discord, 74, false, true},
	} {
		payload, layout := previewUDPSample(c.sample)
		if len(payload) != c.size {
			t.Errorf("%s: %d bytes, want %d", c.sample, len(payload), c.size)
		}
		if got := udpL7Class(payload); got != c.class {
			t.Errorf("%s: class %q, want %q", c.sample, got, c.class)
		}
		if stun.IsSTUNMessage(payload) != c.isSTUN || discord.IsVoicePacket(payload) != c.voice || discord.IsIPDiscovery(payload) != c.voice {
			t.Errorf("%s: STUN %v, Discord voice %v, want %v and %v", c.sample, stun.IsSTUNMessage(payload), discord.IsVoicePacket(payload), c.isSTUN, c.voice)
		}
		if quic.LooksLikeQUIC(payload) {
			t.Errorf("%s: reads as QUIC", c.sample)
		}
		at := 0
		for _, f := range layout {
			if f.Start != at || f.End <= f.Start {
				t.Fatalf("%s: field %+v does not follow byte %d", c.sample, f, at)
			}
			at = f.End
		}
		if at != len(payload) {
			t.Errorf("%s: layout ends at %d of %d", c.sample, at, len(payload))
		}
	}
}

func TestPreviewDatagramPicksTheSampleAndThePort(t *testing.T) {
	calls := func(classes ...string) func(*config.SetConfig) {
		return func(s *config.SetConfig) { s.UDP.FilterL7 = classes }
	}
	for _, c := range []struct {
		name, want, sample string
		mod                func(*config.SetConfig)
	}{
		{"port set", "", UDPSampleGame, nil},
		{"browser calls", "", UDPSampleSTUN, calls(config.UDPL7STUN)},
		{"Discord calls", "", UDPSampleDiscord, calls(config.UDPL7Discord)},
		{"all calls", "", UDPSampleDiscord, calls(config.UDPL7STUN, config.UDPL7Discord)},
		{"asked for", UDPSampleSTUN, UDPSampleSTUN, nil},
		{"unknown name", "quic", UDPSampleGame, nil},
	} {
		if got := runPreviewDatagram(t, previewUDPSet(c.mod), c.want).Sample; got != c.sample {
			t.Errorf("%s: sample %q, want %q", c.name, got, c.sample)
		}
	}
	for filter, port := range map[string]int{"5000-6000,8000": 5000, "53-60": 54, "53,5000": 5000, "443": 443} {
		set := previewUDPSet(func(s *config.SetConfig) { s.UDP.DPortFilter = filter })
		if got := runPreviewDatagram(t, set, "").Port; got != port {
			t.Errorf("filter %q: port %d, want %d", filter, got, port)
		}
	}
	for _, filter := range []string{"", "53"} {
		set := previewUDPSet(func(s *config.SetConfig) { s.UDP.DPortFilter = filter })
		if u := RunPreview(set, previewHello(t), PreviewOptions{}).UDP; u != nil {
			t.Errorf("filter %q: drew %+v, want no datagram stage", filter, u)
		}
	}
	for filter, pass := range map[string]string{"": UDPPassCallsNoPorts, "53": UDPPassCallsDNSPort} {
		u := runPreviewDatagram(t, previewUDPSet(func(s *config.SetConfig) { s.UDP.DPortFilter, s.UDP.FilterL7 = filter, []string{config.UDPL7STUN} }), "")
		if u.Match != QUICMatchCalls || u.Pass != pass || u.Port != 0 || len(u.Packets) != 0 {
			t.Errorf("calls with filter %q drawn as %+v, want %s with no packets", filter, u, pass)
		}
	}
}

func TestPreviewDatagramOutcomes(t *testing.T) {
	calls := func(s *config.SetConfig) { s.UDP.FilterL7 = []string{config.UDPL7STUN} }
	mode := func(m string) func(*config.SetConfig) {
		return func(s *config.SetConfig) { s.UDP.Mode = m }
	}
	both := func(mods ...func(*config.SetConfig)) func(*config.SetConfig) {
		return func(s *config.SetConfig) {
			for _, m := range mods {
				m(s)
			}
		}
	}
	cases := []struct {
		name, sample       string
		mod                func(*config.SetConfig)
		prepare            func(*Worker)
		match, route, pass string
		fakes              int
		sent, live         bool
	}{
		{"port set fakes the datagram", UDPSampleGame, nil, nil, QUICMatchPort, "", "", 2, true, true},
		{"fakes with a bad checksum", UDPSampleGame, func(s *config.SetConfig) { s.UDP.FakingStrategy = "checksum" }, nil, QUICMatchPort, "", "", 2, true, true},
		{"one fake and a pause", UDPSampleGame, func(s *config.SetConfig) { s.UDP.FakeSeqLength, s.UDP.Seg2Delay = 1, 20 }, nil, QUICMatchPort, "", "", 1, true, true},
		{"fake QUIC payload", UDPSampleGame, func(s *config.SetConfig) { s.UDP.FakeLen, s.UDP.FakePayloadFile = 200, config.FakePayloadAutoQUIC }, nil, QUICMatchPort, "", "", 2, true, true},
		{"off", UDPSampleGame, mode(config.ConfigOff), nil, QUICMatchPort, "", "", 0, true, true},
		{"drop", UDPSampleGame, mode(config.UDPModeDrop), nil, QUICMatchPort, "", "", 0, false, true},
		{"reject", UDPSampleGame, mode(config.UDPModeReject), nil, QUICMatchPort, "", "", 0, false, true},
		{"coalesce leaves a datagram alone", UDPSampleGame, mode(config.UDPModeCoalesce), nil, QUICMatchPort, "", "", 0, true, true},
		{"Pass call setup passes a STUN request", UDPSampleSTUN, nil, nil, QUICMatchPort, "", UDPPassCalls, 0, true, true},
		{"Pass call setup passes Discord voice", UDPSampleDiscord, mode(config.UDPModeDrop), nil, QUICMatchPort, "", UDPPassCalls, 0, true, true},
		{"calls handled like other UDP", UDPSampleSTUN, func(s *config.SetConfig) { s.UDP.FilterSTUN = false }, nil, QUICMatchPort, "", "", 2, true, true},
		{"calls set fakes the STUN request", UDPSampleSTUN, calls, nil, QUICMatchCalls, "", "", 2, true, true},
		{"calls set passes a game datagram", UDPSampleGame, calls, nil, QUICMatchCalls, "", UDPPassCallsOther, 0, true, true},
		{"calls set passes a class it does not select", UDPSampleDiscord, calls, nil, QUICMatchCalls, "", UDPPassCallsOther, 0, true, true},
		{"calls set drops", UDPSampleSTUN, both(calls, mode(config.UDPModeDrop)), nil, QUICMatchCalls, "", "", 0, false, true},
		{"address set", UDPSampleGame, previewUDPAddresses, nil, QUICMatchAddress, "", "", 2, true, true},
		{"learned address", UDPSampleGame, previewUDPDomains, previewLearnYouTube, HostMatchLearned, "", "", 2, true, true},
		{"domain only", UDPSampleGame, func(s *config.SetConfig) { previewUDPDomains(s); s.Targets.DomainOnly = true }, previewLearnYouTube, QUICMatchNone, "", "", 0, true, true},
		{"calls set with addresses takes other UDP by address", UDPSampleGame, both(calls, previewUDPAddresses), nil, QUICMatchAddress, "", "", 2, true, true},
		{"block by port passes", UDPSampleGame, previewUDPBlock, nil, QUICMatchPort, "", UDPPassBlockPort, 0, true, true},
		{"block by address", UDPSampleGame, both(previewUDPAddresses, previewUDPBlock), nil, QUICMatchAddress, QUICRouteBlocked, "", 0, false, true},
		{"block by address refuses a STUN request in the firewall", UDPSampleSTUN, both(previewUDPAddresses, previewUDPBlock), nil, QUICMatchAddress, QUICRouteBlocked, "", 0, false, false},
		{"block of a learned address", UDPSampleGame, both(previewUDPDomains, previewUDPBlock), previewLearnYouTube, HostMatchLearned, QUICRouteBlocked, "", 0, false, true},
		{"block of a learned address outside the TLS filter", UDPSampleGame, both(previewUDPDomains, previewUDPBlock, func(s *config.SetConfig) { s.Targets.TLSVersion = "1.2" }), previewLearnYouTube, HostMatchLearned, QUICRouteBlocked, "", 0, false, true},
		{"block of a learned address passes a STUN request", UDPSampleSTUN, both(previewUDPDomains, previewUDPBlock), previewLearnYouTube, HostMatchLearned, "", UDPPassCalls, 0, true, true},
		{"block of calls", UDPSampleSTUN, both(calls, previewUDPBlock), nil, QUICMatchCalls, QUICRouteBlocked, "", 0, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := runPreviewDatagram(t, previewUDPSet(c.mod), c.sample)
			if u.Match != c.match || u.Route != c.route || u.Pass != c.pass {
				t.Errorf("match %q route %q pass %q, want %q %q %q", u.Match, u.Route, u.Pass, c.match, c.route, c.pass)
			}
			fakes, whole := 0, 0
			for _, p := range u.Packets {
				switch {
				case p.Fake && p.Step == stepUDPFake:
					fakes++
				case !p.Fake && p.Step == stepDatagram && p.Len == u.Len:
					whole++
				default:
					t.Errorf("unexpected packet %+v", p)
				}
			}
			if fakes != c.fakes || (whole == 1) != c.sent || whole > 1 {
				t.Errorf("%d fakes and %d datagrams, want %d fakes and the datagram sent %v", fakes, whole, c.fakes, c.sent)
			}
			if fakes > 0 && u.Packets[len(u.Packets)-1].Fake {
				t.Errorf("the datagram does not follow the fakes: %+v", u.Packets)
			}
			if missing, data := previewMissingBytes(u.Packets, u.Len); data != c.sent || data && len(missing) > 0 {
				t.Errorf("the datagram drawn %v and %d of %d bytes uncovered, want drawn %v", data, len(missing), u.Len, c.sent)
			}
			if !c.live {
				return
			}
			live, _ := liveDatagram(t, previewUDPSet(c.mod), c.sample, u.Port, c.prepare)
			if got := udpSignatures(u.Packets); !slices.Equal(got, live) {
				t.Errorf("datagram stage differs from the engine\npreview: %v\nengine:  %v", got, live)
			}
		})
	}
}

func TestPreviewDatagramMatchesTheLiveEngine(t *testing.T) {
	hello := previewHello(t)
	calls := func(classes ...string) func(*config.SetConfig) {
		return func(s *config.SetConfig) { s.UDP.FilterL7 = classes }
	}
	kinds := []struct {
		name    string
		mod     func(*config.SetConfig)
		prepare func(*Worker)
	}{
		{"port", nil, nil},
		{"calls stun", calls(config.UDPL7STUN), nil},
		{"calls discord", calls(config.UDPL7Discord), nil},
		{"calls both", calls(config.UDPL7Discord, config.UDPL7STUN), nil},
		{"address", previewUDPAddresses, nil},
		{"learned", previewUDPDomains, previewLearnYouTube},
		{"learned outside the TLS filter", func(s *config.SetConfig) { previewUDPDomains(s); s.Targets.TLSVersion = "1.2" }, previewLearnYouTube},
		{"domain only", func(s *config.SetConfig) { previewUDPDomains(s); s.Targets.DomainOnly = true }, previewLearnYouTube},
		{"calls stun with addresses", func(s *config.SetConfig) { calls(config.UDPL7STUN)(s); previewUDPAddresses(s) }, nil},
	}
	modes := []string{config.ConfigOff, config.UDPModeFake, config.UDPModeDrop, config.UDPModeReject, config.UDPModeCoalesce}
	for _, k := range kinds {
		for _, sample := range []string{UDPSampleGame, UDPSampleSTUN, UDPSampleDiscord} {
			for _, mode := range modes {
				for _, filterSTUN := range []bool{true, false} {
					for _, block := range []bool{false, true} {
						t.Run(fmt.Sprintf("%s/%s/%s/stun_pass_%v/block_%v", k.name, sample, mode, filterSTUN, block), func(t *testing.T) {
							build := func() *config.SetConfig {
								return previewUDPSet(func(s *config.SetConfig) {
									if k.mod != nil {
										k.mod(s)
									}
									s.UDP.Mode, s.UDP.FilterSTUN = mode, filterSTUN
									if block {
										previewUDPBlock(s)
									}
								})
							}
							u := RunPreview(build(), hello, PreviewOptions{UDPSample: sample}).UDP
							if u == nil || u.Sample != sample {
								t.Fatalf("stage %+v, want the %s sample", u, sample)
							}
							live, outcome := liveDatagram(t, build(), sample, u.Port, k.prepare)
							if block && u.Match == QUICMatchAddress && filterSTUN && sample != UDPSampleGame {
								if u.Route != QUICRouteBlocked || len(u.Packets) != 0 || outcome != "unchanged" {
									t.Errorf("route %q with %d packets, engine %s; want the engine to pass the call packet and the firewall to block the Block set's address", u.Route, len(u.Packets), outcome)
								}
								return
							}
							if got := udpSignatures(u.Packets); !slices.Equal(got, live) {
								t.Errorf("datagram stage differs from the engine (match %q)\npreview: %v\nengine:  %v", u.Match, got, live)
							}
							if got := previewDatagramOutcome(u); got != outcome {
								t.Errorf("preview %s the datagram (match %q route %q pass %q), the engine %s it", got, u.Match, u.Route, u.Pass, outcome)
							}
							if (u.Route != "" && outcome != "dropped") || ((u.Pass != "" || u.Match == QUICMatchNone) && outcome != "unchanged") {
								t.Errorf("route %q pass %q match %q, but the engine %s the datagram", u.Route, u.Pass, u.Match, outcome)
							}
						})
					}
				}
			}
		}
	}
}

func previewTunnelIface(t *testing.T, name string) {
	t.Helper()
	root := t.TempDir() + string(os.PathSeparator)
	if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, name, "uevent"), []byte("DEVTYPE=wireguard\nINTERFACE="+name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := netif.Root
	netif.Root = root
	netif.Forget()
	t.Cleanup(func() {
		netif.Root = prev
		netif.Forget()
	})
}

func TestPreviewDatagramFollowsRouting(t *testing.T) {
	previewTunnelIface(t, "wgpv0")
	proxy := func(udp bool) func(*config.SetConfig) {
		return func(s *config.SetConfig) {
			s.Routing.Enabled, s.Routing.Mode, s.Routing.Upstream.UDP = true, config.RoutingModeProxy, udp
			s.Routing.Upstream.Host, s.Routing.Upstream.Port = "192.0.2.1", 1080
		}
	}
	iface := func(name string) func(*config.SetConfig) {
		return func(s *config.SetConfig) {
			previewUDPAddresses(s)
			s.Routing.Enabled, s.Routing.Mode, s.Routing.EgressInterface = true, config.RoutingModeInterface, name
		}
	}
	at := func(filter string) func(*config.SetConfig) {
		return func(s *config.SetConfig) { s.UDP.DPortFilter = filter }
	}
	with := func(mods ...func(*config.SetConfig)) func(*config.SetConfig) {
		return func(s *config.SetConfig) {
			for _, m := range mods {
				m(s)
			}
		}
	}
	cases := []struct {
		name    string
		route   string
		live    bool
		mod     func(*config.SetConfig)
		prepare func(*Worker)
	}{
		{"proxy with UDP takes an address", QUICRouteRouted, false, with(previewUDPAddresses, proxy(true)), nil},
		{"proxy with UDP takes a learned address", QUICRouteRouted, false, with(previewUDPDomains, proxy(true)), nil},
		{"proxy without UDP leaves the datagram to the set", "", true, with(previewUDPAddresses, proxy(false)), nil},
		{"proxy without UDP refuses UDP 443", QUICRouteRefused, false, with(previewUDPAddresses, proxy(false), at("443")), nil},
		{"proxy with UDP and Block QUIC refuses UDP 443", QUICRouteRefused, false, with(previewUDPAddresses, proxy(true), at("443"), func(s *config.SetConfig) {
			s.UDP.Mode, s.UDP.FilterQUIC = config.UDPModeReject, config.QUICFilterAll
		}), nil},
		{"proxy with UDP and Block QUIC routes other ports", QUICRouteRouted, false, with(previewUDPAddresses, proxy(true), func(s *config.SetConfig) {
			s.UDP.Mode, s.UDP.FilterQUIC = config.UDPModeReject, config.QUICFilterAll
		}), nil},
		{"UDP routed by port", QUICRouteRouted, false, with(proxy(true), func(s *config.SetConfig) { s.Routing.SourceInterfaces = []string{"br0"} }), nil},
		{"proxy with UDP and no targets leaves the port to the set", "", true, proxy(true), nil},
		{"proxy with UDP leaves calls to the set", "", true, with(proxy(true), func(s *config.SetConfig) { s.UDP.FilterL7 = []string{config.UDPL7STUN} }), nil},
		{"mtproto-ws carries no UDP", "", true, with(previewUDPAddresses, proxy(true), func(s *config.SetConfig) { s.Routing.Mode = config.RoutingModeMTProtoWS }), nil},
		{"tunnel interface takes the datagram", QUICRouteRouted, true, iface("wgpv0"), nil},
		{"tunnel interface with drop", "", true, with(iface("wgpv0"), func(s *config.SetConfig) { s.UDP.Mode = config.UDPModeDrop }), nil},
		{"interface that is no tunnel", "", true, iface("wgmissing0"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := runPreviewDatagram(t, previewUDPSet(c.mod), UDPSampleGame)
			if u.Route != c.route {
				t.Fatalf("route %q, want %q", u.Route, c.route)
			}
			if c.route != "" && len(u.Packets) != 0 {
				t.Errorf("%d packets drawn for a %s datagram, want none", len(u.Packets), c.route)
			}
			if !c.live {
				return
			}
			live, outcome := liveDatagram(t, previewUDPSet(c.mod), UDPSampleGame, u.Port, c.prepare)
			if c.route != "" {
				if outcome != "unchanged" {
					t.Errorf("the engine %s the datagram, want it handed to the interface unchanged", outcome)
				}
				return
			}
			if got := udpSignatures(u.Packets); !slices.Equal(got, live) {
				t.Errorf("datagram stage differs from the engine\npreview: %v\nengine:  %v", got, live)
			}
		})
	}
}

func TestPreviewDatagramNamesItsPacketsAndCountsDelays(t *testing.T) {
	set := previewUDPSet(func(s *config.SetConfig) { s.UDP.Seg2Delay, s.UDP.FakePayloadData = 3000, []byte{1, 2, 3} })
	began := time.Now()
	p := RunPreview(set, previewHello(t), PreviewOptions{})
	if took := time.Since(began); took > time.Second {
		t.Fatalf("preview took %v, want the 3 s delays counted, not slept", took)
	}
	var steps []string
	for _, pkt := range p.UDP.Packets {
		steps = append(steps, fmt.Sprintf("%s/%v@%d", pkt.Step, pkt.Fake, pkt.AtUs))
	}
	if want := []string{"udp_fake/true@0", "udp_fake/true@3000000", "datagram/false@6000000"}; !slices.Equal(steps, want) {
		t.Errorf("steps %v, want %v", steps, want)
	}
	if p.UDP.FakePayloadLen != 3 {
		t.Errorf("fake_payload_len %d, want 3", p.UDP.FakePayloadLen)
	}
	for _, pkt := range p.QUIC.Packets {
		if pkt.Step == stepDatagram {
			t.Errorf("QUIC stage packet %+v named as a datagram", pkt)
		}
	}

	set = previewUDPSet(func(s *config.SetConfig) { s.UDP.FakeSeqLength = 50_000_000 })
	p = RunPreview(set, previewHello(t), PreviewOptions{})
	if !p.UDP.Truncated || p.Truncated || len(p.UDP.Packets) != previewMaxPackets {
		t.Errorf("%d packets, truncated=%v (TCP %v), want %d and only the UDP stages truncated", len(p.UDP.Packets), p.UDP.Truncated, p.Truncated, previewMaxPackets)
	}
}
