package nfq

import (
	"net"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/discord"
	"github.com/daniellavrushin/b4/quic"
	"github.com/daniellavrushin/b4/sock"
	"github.com/daniellavrushin/b4/stun"
)

const (
	maxUDPFakeLenV6  = config.MaxUDPFakeLen - (IPv6HeaderLen - IPv4HeaderMinLen)
	coalesceDecoys   = 3
	coalesceDecoyLen = 64
)

func udpFakePayload(udpCfg *config.UDPConfig, size int, realPayload []byte) ([]byte, int) {
	switch udpCfg.FakePayloadFile {
	case config.FakePayloadAutoQUIC:
		return sock.BuildQUICInitial(size), size
	case config.FakePayloadAutoSTUN:
		return sock.BuildSTUNRequest(size), size
	}
	if size > 0 && len(udpCfg.FakePayloadData) == 0 && quic.LooksLikeQUIC(realPayload) {
		size = config.NormalizeSTUNFakeLen(size)
		return sock.BuildSTUNRequest(size), size
	}
	return udpCfg.FakePayloadData, size
}

func (w *Worker) sendCoalesceDecoys(cfg *config.SetConfig, raw []byte, dst net.IP) {
	build, send := sock.BuildFakeUDPFromOriginalV4, w.sock.SendIPv4
	if raw[0]>>4 == IPv6 {
		build, send = sock.BuildFakeUDPFromOriginalV6, w.sock.SendIPv6
	}
	for range coalesceDecoys {
		decoy, ok := build(raw, coalesceDecoyLen, cfg.Faking.TTL, sock.BuildSTUNRequest(coalesceDecoyLen))
		if !ok {
			return
		}
		if err := send(decoy, dst); err != nil {
			w.warnUDPFakeSend(cfg, len(decoy), dst, err)
		}
	}
}

func udpL7Class(payload []byte) string {
	switch {
	case discord.IsIPDiscovery(payload):
		return config.UDPL7Discord
	case stun.IsSTUNMessage(payload):
		return config.UDPL7STUN
	}
	return ""
}
