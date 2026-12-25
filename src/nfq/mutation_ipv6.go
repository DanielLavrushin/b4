package nfq

import (
	"net"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

const ipv6HdrLen = IPv6HeaderLen

func (w *Worker) MutateClientHelloV6(cfg *config.SetConfig, packet []byte, dst net.IP) []byte {
	if cfg == nil || cfg.Faking.SNIMutation.Mode == config.ConfigOff {
		return packet
	}

	if len(packet) < ipv6HdrLen+20 {
		return packet
	}

	if !hasPlainIPv6Header(packet, ipProtoTCP) {
		log.Tracef("SNI mutation v6: skipping %s, the TCP header is not at the fixed IPv6 offset", dst.String())
		return packet
	}

	return w.MutateClientHello(cfg, packet, dst)
}
