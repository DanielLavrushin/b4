package dns

import (
	"net"
	"testing"
)

func FuzzMessage(f *testing.F) {
	ech := []byte{0x00, 0x08, 0xfe, 0x0d, 0x00, 0x04, 0x01, 0x02, 0x03, 0x04}
	f.Add(BuildQuery("example.com", 0x1234, rrTypeA))
	f.Add(buildResponse("example.com", rrTypeA, []testRR{aRecord("192.0.2.1"), aRecord("192.0.2.2")}, true, false))
	f.Add(buildResponse("example.com", rrTypeAAAA, []testRR{{typ: rrTypeAAAA, ttl: 60, rdata: net.ParseIP("2001:db8::1")}}, true, true))
	f.Add(buildResponse("example.com", TypeHTTPS, []testRR{{typ: TypeHTTPS, ttl: 300, rdata: svcbRData(1, map[uint16][]byte{1: {0x02, 'h', '2'}, 5: ech}, []uint16{1, 5})}}, true, false))
	f.Add(buildCompressedChain("example.com", "cdn.example.net", true, 3))
	f.Fuzz(func(t *testing.T, msg []byte) {
		ParseQueryDomain(msg)
		ParseTransactionID(msg)
		ResponseRcode(msg)
		QuestionType(msg)
		ParseResponseIPs(msg)
		ParseResponseTXT(msg)
		ParseResponseECH(msg)
		ResponseECHPublicNames(msg)
		ECHPublicName(msg)
		AliasChain(msg, "example.com")
		BuildBlockResponse(msg)
		BuildServfailResponse(msg)
		BuildEmptyAnswer(msg)
		BuildAnswerFromIPs(msg, 60, []net.IP{net.IPv4(192, 0, 2, 1), net.ParseIP("2001:db8::1")})
		FilterAnswerIPs(msg, 60, 512, func(ip net.IP) bool { return ip.To4() != nil })
		WithoutPinnedAlias(msg, func(string) bool { return true }, 60, 512)
		StripECH(msg, 512)
	})
}
