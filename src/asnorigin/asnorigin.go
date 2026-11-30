package asnorigin

import (
	"net"
	"strings"
)

func Pick(txts []string) (asn, country string) {
	longest := 0
	for _, txt := range txts {
		candidate, cc := Parse(txt)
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

func Parse(txt string) (asn, country string) {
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
