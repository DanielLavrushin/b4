package sock

import (
	"bytes"
	"testing"
)

func TestStrippingSACKKeepsEveryOtherOptionInOrderInBothFamilies(t *testing.T) {
	mss, wscale := []byte{2, 4, 5, 180}, []byte{3, 3, 7}
	sackPermitted, sack := []byte{4, 2}, []byte{5, 10, 1, 2, 3, 4, 5, 6, 7, 8}
	for _, c := range []struct {
		name       string
		opts, want [][]byte
	}{
		{"both kinds go", [][]byte{mss, sackPermitted, sack}, [][]byte{mss}},
		{"NOPs stay and the rest is padded", [][]byte{{1}, sackPermitted, {1}, wscale, {1}}, [][]byte{{1, 1}, wscale, {1, 0, 0}}},
		{"nothing behind the end of the list", [][]byte{mss, {0}, wscale}, [][]byte{mss}},
		{"nothing behind a length that is too long", [][]byte{mss, {8, 10, 1, 2}}, [][]byte{mss}},
		{"nothing behind a length below two", [][]byte{mss, {8, 1, 1, 1}}, [][]byte{mss}},
		{"nothing behind a kind without its length", [][]byte{mss, {1, 1, 1, 8}}, [][]byte{mss, {1, 1, 1, 0}}},
		{"no option left", [][]byte{sackPermitted, {0, 0}}, nil},
	} {
		opts, want := bytes.Join(c.opts, nil), bytes.Join(c.want, nil)
		v4 := buildMinimalIPv4TCPPacket(50)
		if got := StripSACKFromTCP(withTCPOptions(v4, 20, opts)); !bytes.Equal(got, withTCPOptions(v4, 20, want)) {
			t.Errorf("IPv4, %s: got %x", c.name, got)
		}
		v6 := buildMinimalIPv6TCPPacket(50)
		if got := StripSACKFromTCPv6(withTCPOptions(v6, 40, opts)); !bytes.Equal(got, withTCPOptions(v6, 40, want)) {
			t.Errorf("IPv6, %s: got %x", c.name, got)
		}
	}
}
