package nfq

import (
	"encoding/binary"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/discord"
	"github.com/daniellavrushin/b4/sock"
	"github.com/daniellavrushin/b4/stun"
)

const (
	UDPSampleGame    = "game"
	UDPSampleSTUN    = "stun"
	UDPSampleDiscord = "discord"
)

const (
	UDPPassCalls        = "calls_pass"
	UDPPassCallsOther   = "calls_other"
	UDPPassCallsNoPorts = "calls_no_ports"
	UDPPassCallsDNSPort = "calls_dns_port"
	UDPPassBlockPort    = "block_port"
)

type PreviewUDP struct {
	Sample         string          `json:"sample"`
	Port           int             `json:"port"`
	Len            int             `json:"len"`
	Layout         []PreviewField  `json:"layout"`
	Mode           string          `json:"mode"`
	Match          string          `json:"match"`
	Route          string          `json:"route,omitempty"`
	Pass           string          `json:"pass,omitempty"`
	Packets        []PreviewPacket `json:"packets"`
	Truncated      bool            `json:"truncated,omitempty"`
	FakePayloadLen int             `json:"fake_payload_len,omitempty"`
}

func previewUDPSample(name string) ([]byte, []PreviewField) {
	switch name {
	case UDPSampleSTUN:
		return sock.BuildSTUNRequest(20), []PreviewField{{"stun_type", 0, 2}, {"stun_length", 2, 4}, {"magic_cookie", 4, 8}, {"transaction_id", 8, 20}}
	case UDPSampleDiscord:
		b := make([]byte, 74)
		binary.BigEndian.PutUint16(b[0:2], 1)
		binary.BigEndian.PutUint16(b[2:4], 70)
		binary.BigEndian.PutUint32(b[4:8], 0x00b4_0001)
		return b, []PreviewField{{"discord_type", 0, 2}, {"discord_length", 2, 4}, {"ssrc", 4, 8}, {"address", 8, 72}, {"port", 72, 74}}
	}
	b := make([]byte, 64)
	for i := range b {
		b[i] = byte(i + 1)
	}
	return b, []PreviewField{{"payload", 0, len(b)}}
}

func previewUDPSampleFor(set *config.SetConfig, want string) string {
	switch {
	case want == UDPSampleGame, want == UDPSampleSTUN, want == UDPSampleDiscord:
		return want
	case set.SelectsL7Class(config.UDPL7Discord):
		return UDPSampleDiscord
	case set.SelectsL7():
		return UDPSampleSTUN
	}
	return UDPSampleGame
}

func previewUDPPort(set *config.SetConfig) int {
	for _, r := range set.UDPPortRanges {
		if r.Min != config.DNSPort {
			return int(r.Min)
		}
		if r.Max > config.DNSPort {
			return config.DNSPort + 1
		}
	}
	return 0
}

func previewUDPMatch(set *config.SetConfig, class string) string {
	switch {
	case set.SelectsL7Class(class), set.SelectsL7() && !set.DeclaresDestinationTargets():
		return QUICMatchCalls
	case set.DeclaresIPTargets():
		return QUICMatchAddress
	case !previewListsDomains(set):
		return QUICMatchPort
	case set.Targets.DomainOnly:
		return QUICMatchNone
	}
	return HostMatchLearned
}

func previewUDPRoute(set *config.SetConfig, match string, port int) string {
	switch {
	case routingBlocks(set):
		if match == QUICMatchAddress {
			return QUICRouteBlocked
		}
	case set.RoutesUDPByPort():
		return QUICRouteRouted
	case set.RoutingModeOrDefault() != config.RoutingModeProxy || !set.RoutingHandsOffPackets() || match != QUICMatchAddress && match != HostMatchLearned:
	case port == 443 && (!set.Routing.Upstream.UDP || set.BlocksQUIC()):
		return QUICRouteRefused
	case set.Routing.Upstream.UDP:
		return QUICRouteRouted
	}
	return ""
}

func (w *Worker) previewUDP(set *config.SetConfig, rec *previewRecorder, want string) *PreviewUDP {
	sample := previewUDPSampleFor(set, want)
	payload, layout := previewUDPSample(sample)
	if payload == nil {
		return nil
	}
	class := udpL7Class(payload)
	u := &PreviewUDP{Sample: sample, Port: previewUDPPort(set), Len: len(payload), Layout: layout, Mode: set.UDP.Mode, Match: previewUDPMatch(set, class), FakePayloadLen: len(set.UDP.FakePayloadData)}
	if u.Port == 0 {
		if !set.SelectsL7() {
			return nil
		}
		u.Match, u.Pass = QUICMatchCalls, UDPPassCallsNoPorts
		if len(set.UDPPortRanges) > 0 {
			u.Pass = UDPPassCallsDNSPort
		}
		return u
	}
	raw := sock.BuildUDPPacketV4(previewSrc, previewDst, 51234, uint16(u.Port), payload)
	if raw == nil {
		return nil
	}
	rec.begin(stepDatagram)
	rec.real = payload
	defer func() { u.Packets, u.Truncated, rec.dropped = rec.out, rec.dropped, false }()
	if u.Route = previewUDPRoute(set, u.Match, u.Port); u.Route != "" {
		return u
	}
	blocks := routingBlocks(set)
	mode := set.UDP.Mode
	switch {
	case u.Match == QUICMatchNone:
	case u.Match == QUICMatchCalls && !set.SelectsL7Class(class):
		u.Pass = UDPPassCallsOther
	case u.Match != QUICMatchCalls && set.UDP.FilterSTUN && (stun.IsSTUNMessage(payload) || discord.IsVoicePacket(payload)):
		u.Pass = UDPPassCalls
	case blocks && (u.Match == QUICMatchCalls || u.Match == HostMatchLearned):
		u.Route = QUICRouteBlocked
		return u
	case blocks:
		u.Pass = UDPPassBlockPort
	case !config.RoutingUsesTProxy(set.RoutingModeOrDefault()) && set.RoutingHandsOffPackets() && mode != config.UDPModeDrop && mode != config.UDPModeReject:
		u.Route = QUICRouteRouted
		return u
	case mode == config.UDPModeFake:
		w.dropAndInjectQUIC(set, raw, previewDst)
		return u
	case mode == config.UDPModeDrop, mode == config.UDPModeReject:
		return u
	}
	rec.record(raw)
	return u
}
