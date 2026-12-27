package asnorigin

import (
	"fmt"
	"net"
	"strings"
)

func Pick(txts []string) (asn, country string) {
	longest := 0
	for _, txt := range txts {
		candidate, cc := parse(txt)
		if candidate == "" {
			continue
		}
		bits := prefixLen(txt)
		if asn == "" || bits > longest || (bits == longest && lowerASN(candidate, asn)) {
			asn, country, longest = candidate, cc, bits
		}
	}
	return asn, country
}

func CymruName(ip net.IP) string {
	if v4 := ip.To4(); v4 != nil {
		return fmt.Sprintf("%d.%d.%d.%d.origin.asn.cymru.com", v4[3], v4[2], v4[1], v4[0])
	}
	hex := make([]byte, 0, 32)
	for _, b := range ip.To16() {
		hex = append(hex, "0123456789abcdef"[b>>4], "0123456789abcdef"[b&0x0f])
	}
	parts := make([]string, 0, 32)
	for i := len(hex) - 1; i >= 0; i-- {
		parts = append(parts, string(hex[i]))
	}
	return strings.Join(parts, ".") + ".origin6.asn.cymru.com"
}

func parse(txt string) (asn, country string) {
	fields := strings.Split(txt, "|")
	if len(fields) < 3 {
		return "", ""
	}
	for _, candidate := range strings.Fields(fields[0]) {
		if asn == "" || lowerASN(candidate, asn) {
			asn = candidate
		}
	}
	if asn == "" {
		return "", ""
	}
	return asn, strings.ToUpper(strings.TrimSpace(fields[2]))
}

func prefixLen(txt string) int {
	fields := strings.Split(txt, "|")
	if len(fields) < 2 {
		return 0
	}
	_, n, err := net.ParseCIDR(strings.TrimSpace(fields[1]))
	if err != nil {
		return 0
	}
	bits, _ := n.Mask.Size()
	return bits
}

func lowerASN(a, b string) bool {
	if len(a) != len(b) {
		return len(a) < len(b)
	}
	return a < b
}
