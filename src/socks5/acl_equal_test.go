package socks5

import "testing"

func TestAnUnusableListIsNotEqualToNoList(t *testing.T) {
	denyAll, open := sourceACL{denyAll: true}, sourceACL{}
	if denyAll.equal(&open) || open.equal(&denyAll) {
		t.Error("a list that refuses everyone compares equal to one that lets everyone in, so the change is never applied")
	}
	two, err := buildSourceACL([]string{"192.0.2.0/24", "198.51.100.0/24"})
	if err != nil {
		t.Fatal(err)
	}
	one := sourceACL{prefixes: two.prefixes[:1]}
	if two.equal(&one) || one.equal(&two) {
		t.Error("a shortened list compares equal to the full one")
	}
	if !open.equal(&sourceACL{prefixes: two.prefixes[:0]}) {
		t.Error("two empty lists compare different")
	}
}
