package hubwire

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/daniellavrushin/b4/config"
)

func jsonMap(t *testing.T, data string) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(data), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAnOldEnvelopeOpensWithTheFragmentOrdersItSentBefore(t *testing.T) {
	cases := []struct {
		name, set, projection, fingerprint string
		udp, dns                           string
	}{
		{
			name:        "reverse off, QUIC fake",
			set:         `{"targets":{"sni_domains":["example.com"]},"fragmentation":{"reverse_order":false}}`,
			projection:  `{"fragmentation":{"reverse_order":false},"name":"x","targets":{"sni_domains":["example.com"]}}`,
			fingerprint: "c249f6f9cbd27af186740269a58392825852b5f85b255097a4987cdb53c6a28b",
			udp:         config.FragmentOrderEndFirst,
			dns:         config.FragmentOrderStartFirst,
		},
		{
			name:        "reverse off, fragmented DNS",
			set:         `{"targets":{"sni_domains":["example.com"]},"fragmentation":{"reverse_order":false},"dns":{"enabled":true,"fragment_query":true,"doh_url":"https://cloudflare-dns.com/dns-query"}}`,
			projection:  `{"dns":{"doh_url":"https://cloudflare-dns.com/dns-query","enabled":true,"fragment_query":true},"fragmentation":{"reverse_order":false},"name":"x","targets":{"sni_domains":["example.com"]}}`,
			fingerprint: "8e1447536722cbf343c300adc977d6e8f5f8e928f012e9fad41f9b89025a4f22",
			udp:         config.FragmentOrderEndFirst,
			dns:         config.FragmentOrderEndFirst,
		},
		{
			name:        "no strategy, as an old router shared it",
			set:         `{"targets":{"sni_domains":["example.com"]},"fragmentation":{"strategy":"none"}}`,
			projection:  `{"fragmentation":{"strategy":"none"},"name":"x","targets":{"sni_domains":["example.com"]}}`,
			fingerprint: "4be8a9d964b7dc63d8a44eb14828f62693d2163d464f090638c80b1534de1656",
			udp:         config.FragmentOrderStartFirst,
			dns:         config.FragmentOrderStartFirst,
		},
		{
			name:        "fragmented DNS without a redirect",
			set:         `{"targets":{"sni_domains":["example.com"]},"fragmentation":{"reverse_order":false},"dns":{"enabled":false,"fragment_query":true}}`,
			projection:  `{"fragmentation":{"reverse_order":false},"name":"x","targets":{"sni_domains":["example.com"]}}`,
			fingerprint: "c249f6f9cbd27af186740269a58392825852b5f85b255097a4987cdb53c6a28b",
			udp:         config.FragmentOrderEndFirst,
			dns:         config.FragmentOrderStartFirst,
		},
	}
	for _, c := range cases {
		env := &Envelope{Format: Format, Title: "x", Set: jsonMap(t, c.set), Fingerprint: Fingerprint(jsonMap(t, c.set)), B4Version: "1.95.3"}
		imp, err := Open(env, OpenOptions{B4Version: "1.95.4"})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		for _, w := range imp.Warnings {
			if w.Code == "fingerprint_mismatch" || w.Code == "values_changed" || w.Code == "unknown_fields" {
				t.Errorf("%s: unexpected warning %+v", c.name, w)
			}
		}
		if imp.Set.UDP.FragmentOrder != c.udp || imp.Set.DNS.FragmentOrder != c.dns {
			t.Errorf("%s: opened with udp %q dns %q, want udp %q dns %q", c.name, imp.Set.UDP.FragmentOrder, imp.Set.DNS.FragmentOrder, c.udp, c.dns)
		}
		if imp.Fingerprint != c.fingerprint {
			t.Errorf("%s: fingerprint changed: %s", c.name, imp.Fingerprint)
		}
		projection, _, err := Scrub(&imp.Set)
		if err != nil {
			t.Fatal(err)
		}
		if want := jsonMap(t, c.projection); !reflect.DeepEqual(projection, want) {
			t.Errorf("%s: projection changed\n got %v\nwant %v", c.name, projection, want)
		}
		if got := Fingerprint(projection); got != c.fingerprint {
			t.Errorf("%s: a reshare changes the fingerprint: %s", c.name, got)
		}
		if got := MinVersion(projection); got != BaselineVersion {
			t.Errorf("%s: an old set must not need a newer router, got %s", c.name, got)
		}
	}
}

func TestAnOrderThatDiffersFromReverseOrderCrossesAndNeedsANewRouter(t *testing.T) {
	set := config.NewSetConfig()
	set.Name = "x"
	set.Targets.SNIDomains = []string{"example.com"}
	set.Fragmentation.ReverseOrder = false
	set.UDP.FragmentOrder = config.FragmentOrderStartFirst
	set.DNS.Enabled = true
	set.DNS.DoHURL = "https://cloudflare-dns.com/dns-query"
	set.DNS.FragmentQuery = true
	set.DNS.FragmentOrder = config.FragmentOrderStartFirst

	projection, _, err := Scrub(&set)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"udp.fragment_order", "dns.fragment_order"} {
		if v, _ := lookupPath(projection, path); v != config.FragmentOrderStartFirst {
			t.Errorf("%s must cross when it differs from what reverse_order implies: %v", path, v)
		}
	}
	if got := MinVersion(projection); got != "1.95.4" {
		t.Errorf("an explicit order needs 1.95.4, got %s", got)
	}

	env, _, err := Build(&set, BuildOptions{B4Version: "1.95.4", Engine: "nfqueue"})
	if err != nil {
		t.Fatal(err)
	}
	imp, err := Open(env, OpenOptions{B4Version: "1.95.4"})
	if err != nil {
		t.Fatal(err)
	}
	if imp.Set.UDP.FragmentOrder != config.FragmentOrderStartFirst || imp.Set.DNS.FragmentOrder != config.FragmentOrderStartFirst {
		t.Errorf("the receiver must send the head first, got udp %q dns %q", imp.Set.UDP.FragmentOrder, imp.Set.DNS.FragmentOrder)
	}
	if imp.Fingerprint != env.Fingerprint {
		t.Errorf("the stamped fingerprint must match the shared one")
	}
}

func TestASetWithoutAStrategyCarriesItsQUICOrder(t *testing.T) {
	set := config.NewSetConfig()
	if err := json.Unmarshal([]byte(`{"name":"x","targets":{"sni_domains":["example.com"]},"fragmentation":{"strategy":"none","reverse_order":false}}`), &set); err != nil {
		t.Fatal(err)
	}
	if set.UDP.FragmentOrder != config.FragmentOrderEndFirst {
		t.Fatalf("the local set sends the QUIC tail first, got %q", set.UDP.FragmentOrder)
	}
	projection, _, err := Scrub(&set)
	if err != nil {
		t.Fatal(err)
	}
	want := jsonMap(t, `{"fragmentation":{"strategy":"none"},"name":"x","targets":{"sni_domains":["example.com"]},"udp":{"fragment_order":"end_first"}}`)
	if !reflect.DeepEqual(projection, want) {
		t.Errorf("the share must carry the order the sender uses\n got %v\nwant %v", projection, want)
	}
	if got := MinVersion(projection); got != "1.95.4" {
		t.Errorf("the explicit order needs 1.95.4, got %s", got)
	}
	if Fingerprint(projection) == "4be8a9d964b7dc63d8a44eb14828f62693d2163d464f090638c80b1534de1656" {
		t.Errorf("the fingerprint must now cover the QUIC order")
	}

	env, _, err := Build(&set, BuildOptions{B4Version: "1.95.4", Engine: "nfqueue"})
	if err != nil {
		t.Fatal(err)
	}
	imp, err := Open(env, OpenOptions{B4Version: "1.95.4"})
	if err != nil {
		t.Fatal(err)
	}
	if imp.Set.UDP.FragmentOrder != config.FragmentOrderEndFirst || !imp.Set.Fragmentation.ReverseOrder {
		t.Errorf("the receiver must send the QUIC tail first with the reset fragmentation block, got %q reverse %v", imp.Set.UDP.FragmentOrder, imp.Set.Fragmentation.ReverseOrder)
	}
}

func TestADNSOrderWithoutARedirectDoesNotCross(t *testing.T) {
	set := config.NewSetConfig()
	set.Name = "x"
	set.Targets.SNIDomains = []string{"example.com"}
	set.DNS.FragmentQuery = true
	set.DNS.FragmentOrder = config.FragmentOrderEndFirst
	projection, _, err := Scrub(&set)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := projection["dns"]; ok {
		t.Errorf("a set without a DNS redirect shares no dns block: %v", v)
	}
}

func TestASetWithoutAStrategyCarriesItsDNSOrder(t *testing.T) {
	set := config.NewSetConfig()
	if err := json.Unmarshal([]byte(`{"name":"x","targets":{"sni_domains":["example.com"]},"fragmentation":{"strategy":"none","reverse_order":false},"udp":{"mode":"off"},"dns":{"enabled":true,"fragment_query":true,"doh_url":"https://cloudflare-dns.com/dns-query"}}`), &set); err != nil {
		t.Fatal(err)
	}
	env, _, err := Build(&set, BuildOptions{B4Version: "1.95.4", Engine: "nfqueue"})
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := lookupPath(env.Set, "dns.fragment_order"); v != config.FragmentOrderEndFirst {
		t.Errorf("the share must carry the DNS order the sender uses, got %v", v)
	}
	if env.MinB4 != "1.95.4" {
		t.Errorf("the explicit order needs 1.95.4, got %s", env.MinB4)
	}
	imp, err := Open(env, OpenOptions{B4Version: "1.95.4"})
	if err != nil {
		t.Fatal(err)
	}
	if imp.Set.DNSFragmentsHeadFirst() {
		t.Errorf("the receiver must send the DNS query tail first, got %q", imp.Set.DNS.FragmentOrder)
	}
}
