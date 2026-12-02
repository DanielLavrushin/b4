package nfq

import (
	"net"
	"slices"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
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

func refusedDNSKey(ver byte, port uint16, payload []byte) (dnsPinNoteKey, bool) {
	txid, ok := dns.ParseTransactionID(payload)
	qtype, typed := dns.QuestionType(payload)
	if !ok || !typed {
		return dnsPinNoteKey{}, false
	}
	return dnsPinNoteKey{ver: ver, port: port, txid: txid, qtype: qtype, name: replyDomain(payload)}, true
}

func noteRefusedDNSQuery(pkt *pktInfo, sport uint16, payload []byte) {
	if hostAddress(pkt.dst) {
		return
	}
	if pkt.devicePort != 0 {
		sport = pkt.devicePort
	}
	if key, ok := refusedDNSKey(pkt.ver, sport, payload); ok {
		dnsRefusedQueries.put(key, "")
	}
}

func answersRefusedDNSQuery(ver byte, dport uint16, payload []byte) bool {
	key, ok := refusedDNSKey(ver, dport, payload)
	if !ok {
		return false
	}
	_, refused := dnsRefusedQueries.take(key)
	return refused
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
