package dns

import (
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func chainReply(t *testing.T, h dnsmessage.Header, qname string, cnames ...[2]string) []byte {
	t.Helper()
	return aliasTestReply(t, qname, dnsmessage.TypeA, h, func(b *dnsmessage.Builder) error {
		if err := b.StartAnswers(); err != nil {
			return err
		}
		for i, c := range cnames {
			if err := cnameRR(b, c[0], c[1], uint32(3571-i)); err != nil {
				return err
			}
		}
		last := qname
		if len(cnames) > 0 {
			last = cnames[len(cnames)-1][1]
		}
		ah := rrHeader(last, dnsmessage.TypeA)
		ah.TTL = 31
		return b.AResource(ah, dnsmessage.AResource{A: [4]byte{31, 13, 72, 174}})
	})
}

func TestAliasChainFollowsTheCNAMEsOfTheAskedName(t *testing.T) {
	resp := chainReply(t, dnsmessage.Header{}, "API.instagram.com.",
		[2]string{"i.instagram.com.", "instagram.c10r.instagram.com."},
		[2]string{"api.instagram.com.", "I.instagram.com."},
		[2]string{"unrelated.example.", "elsewhere.example."},
	)
	got := AliasChain(resp, "api.instagram.com")
	want := []Alias{{Name: "i.instagram.com", TTL: 3570}, {Name: "instagram.c10r.instagram.com", TTL: 3571}}
	if len(got) != len(want) {
		t.Fatalf("chain = %v, want %v in order from the asked name, case folded, records out of order followed", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("chain = %v, want %v", got, want)
		}
	}
}

func TestAliasChainIgnoresAnAnswerItCannotTrust(t *testing.T) {
	chain := [2]string{"www.instagram.com.", "z-p42-instagram.c10r.instagram.com."}
	notResponse := chainReply(t, dnsmessage.Header{}, "www.instagram.com.", chain)
	notResponse[2] &^= 0x80
	cases := []struct {
		what  string
		asked string
		resp  []byte
	}{
		{"an answer for another name", "m.instagram.com", chainReply(t, dnsmessage.Header{}, "www.instagram.com.", chain)},
		{"an error rcode", "www.instagram.com", chainReply(t, dnsmessage.Header{RCode: dnsmessage.RCodeNameError}, "www.instagram.com.", chain)},
		{"an answer without an alias", "www.instagram.com", chainReply(t, dnsmessage.Header{}, "www.instagram.com.")},
		{"a message that is not a response", "www.instagram.com", notResponse},
		{"another opcode", "www.instagram.com", chainReply(t, dnsmessage.Header{OpCode: 2}, "www.instagram.com.", chain)},
	}
	for _, c := range cases {
		if got := AliasChain(c.resp, c.asked); len(got) != 0 {
			t.Errorf("%s: chain = %v, want none", c.what, got)
		}
	}
	resp := chainReply(t, dnsmessage.Header{}, "www.instagram.com.", chain)
	if got := AliasChain(resp[:len(resp)-6], "www.instagram.com"); len(got) != 0 {
		t.Errorf("a cut answer: chain = %v, want none", got)
	}
}

func TestAliasChainStopsAtALoop(t *testing.T) {
	resp := chainReply(t, dnsmessage.Header{}, "a.example.",
		[2]string{"a.example.", "b.example."},
		[2]string{"b.example.", "a.example."},
	)
	got := AliasChain(resp, "a.example")
	if len(got) != 1 || got[0].Name != "b.example" {
		t.Fatalf("chain = %v, want only b.example before the loop closes", got)
	}
}
