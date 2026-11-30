package nfq

import (
	"net"
	"slices"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/netif"
)

func servesDNSClient(cfg *config.Config, client net.IP, ingress string, router bool) bool {
	if router || ingress == loopbackIface || (client != nil && hostAddress(client)) {
		return true
	}
	if trusted := cfg.DNSTrustedInterfaces(); len(trusted) > 0 && ingress != "" {
		return slices.Contains(trusted, ingress)
	}
	return netif.HasSpecificRoute(client)
}

func dnsAnswerEgress(cfg *config.Config, client net.IP) string {
	if len(cfg.DNSTrustedInterfaces()) == 0 {
		return ""
	}
	if oif, ok := sourceRouteOIF(client); ok {
		return scopeIfaceName(oif)
	}
	return ""
}

func dnsTCPIngress(c net.Conn, redirected bool) string {
	la, ok := c.LocalAddr().(*net.TCPAddr)
	if !ok {
		return ""
	}
	if redirected && la.IP.IsLoopback() {
		return loopbackIface
	}
	if la.Zone != "" {
		return la.Zone
	}
	return netif.AddrOwner(la.IP)
}
