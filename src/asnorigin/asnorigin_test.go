package asnorigin

import (
	"net"
	"testing"
)

const (
	wide   = "64500 | 203.0.112.0/22 | US | arin | 2010-01-01"
	narrow = "64501 | 203.0.113.0/24 | DE | ripencc | 2015-06-01"
)

func TestPick(t *testing.T) {
	tests := []struct {
		name    string
		txts    []string
		wantASN string
		wantCC  string
	}{
		{"wide prefix first", []string{wide, narrow}, "64501", "DE"},
		{"narrow prefix first", []string{narrow, wide}, "64501", "DE"},
		{"equal prefixes pick the lowest ASN", []string{"64510 | 203.0.113.0/24 | US | arin | x", narrow}, "64501", "DE"},
		{"equal prefixes, longer ASN loses", []string{"100000 | 203.0.113.0/24 | US | arin | x", "99999 | 203.0.113.0/24 | FR | arin | x"}, "99999", "FR"},
		{"single record", []string{wide}, "64500", "US"},
		{"several origins in one record", []string{"64520 64510 | 203.0.113.0/24 | gb | arin | x"}, "64510", "GB"},
		{"malformed records are ignored", []string{"garbage", "", " | 203.0.113.0/24 | US", wide}, "64500", "US"},
		{"bad prefix counts as least specific", []string{"64599 | not-a-prefix | US | x | x", wide}, "64500", "US"},
		{"no records", nil, "", ""},
		{"only malformed", []string{"garbage"}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			asn, cc := Pick(tt.txts)
			if asn != tt.wantASN || cc != tt.wantCC {
				t.Fatalf("Pick() = %q, %q; want %q, %q", asn, cc, tt.wantASN, tt.wantCC)
			}
		})
	}
}

func TestCymruNames(t *testing.T) {
	if n := CymruName(net.ParseIP("192.0.2.1")); n != "1.2.0.192.origin.asn.cymru.com" {
		t.Errorf("v4 name %s", n)
	}
	if n := CymruName(net.ParseIP("2001:db8::1")); n != "1.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.8.b.d.0.1.0.0.2.origin6.asn.cymru.com" {
		t.Errorf("v6 name %s", n)
	}
}
