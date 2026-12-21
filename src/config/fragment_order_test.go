package config

import (
	"encoding/json"
	"fmt"
	"testing"
)

func decodeOrderSet(t *testing.T, data string) SetConfig {
	t.Helper()
	set := NewSetConfig()
	if err := json.Unmarshal([]byte(data), &set); err != nil {
		t.Fatalf("%s: %v", data, err)
	}
	return set
}

func TestImpliedFragmentOrder(t *testing.T) {
	cases := []struct {
		applies, reverse bool
		want             string
	}{
		{true, true, FragmentOrderStartFirst},
		{true, false, FragmentOrderEndFirst},
		{false, true, FragmentOrderStartFirst},
		{false, false, FragmentOrderStartFirst},
	}
	for _, c := range cases {
		if got := ImpliedFragmentOrder(c.applies, c.reverse); got != c.want {
			t.Errorf("ImpliedFragmentOrder(%v, %v) = %q, want %q", c.applies, c.reverse, got, c.want)
		}
	}
}

func TestADecodedSetWithoutAFragmentOrderGetsTheOrderItSentBefore(t *testing.T) {
	cases := []struct {
		name, data string
		udp, dns   string
	}{
		{"defaults", `{}`, FragmentOrderStartFirst, FragmentOrderStartFirst},
		{"reverse off, fake by default", `{"fragmentation":{"reverse_order":false}}`, FragmentOrderEndFirst, FragmentOrderStartFirst},
		{"reverse off, fake", `{"fragmentation":{"reverse_order":false},"udp":{"mode":"fake"}}`, FragmentOrderEndFirst, FragmentOrderStartFirst},
		{"reverse off, udp off", `{"fragmentation":{"reverse_order":false},"udp":{"mode":"off"}}`, FragmentOrderStartFirst, FragmentOrderStartFirst},
		{"reverse off, drop", `{"fragmentation":{"reverse_order":false},"udp":{"mode":"drop"}}`, FragmentOrderStartFirst, FragmentOrderStartFirst},
		{"reverse off, fragmented DNS", `{"fragmentation":{"reverse_order":false},"udp":{"mode":"off"},"dns":{"fragment_query":true}}`, FragmentOrderStartFirst, FragmentOrderEndFirst},
		{"reverse on, fragmented DNS", `{"fragmentation":{"reverse_order":true},"dns":{"fragment_query":true}}`, FragmentOrderStartFirst, FragmentOrderStartFirst},
		{"empty strings", `{"fragmentation":{"reverse_order":false},"udp":{"fragment_order":""},"dns":{"fragment_query":true,"fragment_order":""}}`, FragmentOrderEndFirst, FragmentOrderEndFirst},
		{"explicit start", `{"fragmentation":{"reverse_order":false},"udp":{"fragment_order":"start_first"},"dns":{"fragment_query":true,"fragment_order":"start_first"}}`, FragmentOrderStartFirst, FragmentOrderStartFirst},
		{"explicit end", `{"udp":{"fragment_order":"end_first"},"dns":{"fragment_order":"end_first"}}`, FragmentOrderEndFirst, FragmentOrderEndFirst},
	}
	for _, c := range cases {
		set := decodeOrderSet(t, c.data)
		if set.UDP.FragmentOrder != c.udp || set.DNS.FragmentOrder != c.dns {
			t.Errorf("%s: got udp %q dns %q, want udp %q dns %q", c.name, set.UDP.FragmentOrder, set.DNS.FragmentOrder, c.udp, c.dns)
		}
	}
}

func TestAZeroSetWithoutAModeTakesTheOrderOfTheFakeMode(t *testing.T) {
	var set SetConfig
	if err := json.Unmarshal([]byte(`{"fragmentation":{"reverse_order":false}}`), &set); err != nil {
		t.Fatal(err)
	}
	ApplySetDefaults(&set)
	if set.UDP.Mode != UDPModeFake || set.UDP.FragmentOrder != FragmentOrderEndFirst {
		t.Errorf("a set that runs fake with reverse_order off sent the QUIC tail first, got mode %q order %q", set.UDP.Mode, set.UDP.FragmentOrder)
	}
}

func TestANullSetLeavesTheDecodedSetAlone(t *testing.T) {
	var holder struct {
		Set SetConfig `json:"set"`
	}
	holder.Set = NewSetConfig()
	holder.Set.UDP.FragmentOrder = FragmentOrderEndFirst
	if err := json.Unmarshal([]byte(`{"set":null}`), &holder); err != nil {
		t.Fatal(err)
	}
	if holder.Set.UDP.FragmentOrder != FragmentOrderEndFirst {
		t.Errorf("null must not touch the set, got %q", holder.Set.UDP.FragmentOrder)
	}
}

func TestApplySetDefaultsFillsTheImpliedFragmentOrder(t *testing.T) {
	preset := SetConfig{Fragmentation: FragmentationConfig{Strategy: "tcp"}, DNS: DNSConfig{FragmentQuery: true}}
	ApplySetDefaults(&preset)
	if preset.UDP.FragmentOrder != FragmentOrderEndFirst || preset.DNS.FragmentOrder != FragmentOrderEndFirst {
		t.Errorf("a preset with reverse_order off and no UDP mode sent both tails first, got udp %q dns %q", preset.UDP.FragmentOrder, preset.DNS.FragmentOrder)
	}

	reversed := SetConfig{Fragmentation: FragmentationConfig{ReverseOrder: true}, DNS: DNSConfig{FragmentQuery: true}}
	ApplySetDefaultsKeepingFakeType(&reversed)
	if reversed.UDP.FragmentOrder != FragmentOrderStartFirst || reversed.DNS.FragmentOrder != FragmentOrderStartFirst {
		t.Errorf("reverse_order on sent both heads first, got udp %q dns %q", reversed.UDP.FragmentOrder, reversed.DNS.FragmentOrder)
	}

	offMode := SetConfig{UDP: UDPConfig{Mode: ConfigOff}}
	ApplySetDefaults(&offMode)
	if offMode.UDP.FragmentOrder != FragmentOrderStartFirst || offMode.DNS.FragmentOrder != FragmentOrderStartFirst {
		t.Errorf("without fake mode or fragmented DNS the order is start_first, got udp %q dns %q", offMode.UDP.FragmentOrder, offMode.DNS.FragmentOrder)
	}

	explicit := SetConfig{UDP: UDPConfig{FragmentOrder: FragmentOrderStartFirst}, DNS: DNSConfig{FragmentQuery: true, FragmentOrder: FragmentOrderStartFirst}}
	ApplySetDefaults(&explicit)
	if explicit.UDP.FragmentOrder != FragmentOrderStartFirst || explicit.DNS.FragmentOrder != FragmentOrderStartFirst {
		t.Errorf("an explicit order must stay, got udp %q dns %q", explicit.UDP.FragmentOrder, explicit.DNS.FragmentOrder)
	}
}

func TestValidateNormalisesFragmentOrders(t *testing.T) {
	cases := []struct {
		name             string
		mode, udp, dns   string
		reverse, fragDNS bool
		wantUDP, wantDNS string
	}{
		{"unknown values", UDPModeFake, "sideways", "sideways", false, true, FragmentOrderEndFirst, FragmentOrderEndFirst},
		{"empty values", UDPModeFake, "", "", true, true, FragmentOrderStartFirst, FragmentOrderStartFirst},
		{"unknown mode becomes fake first", "teleport", "", "", false, false, FragmentOrderEndFirst, FragmentOrderStartFirst},
		{"valid values stay", ConfigOff, FragmentOrderEndFirst, FragmentOrderEndFirst, true, false, FragmentOrderEndFirst, FragmentOrderEndFirst},
	}
	for _, c := range cases {
		set := NewSetConfig()
		set.Id, set.Name = "a", "A"
		set.UDP.Mode = c.mode
		set.UDP.FragmentOrder = c.udp
		set.DNS.FragmentOrder = c.dns
		set.DNS.FragmentQuery = c.fragDNS
		set.Fragmentation.ReverseOrder = c.reverse
		cfg := NewConfig()
		cfg.Sets = []*SetConfig{&set}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if set.UDP.FragmentOrder != c.wantUDP || set.DNS.FragmentOrder != c.wantDNS {
			t.Errorf("%s: got udp %q dns %q, want udp %q dns %q", c.name, set.UDP.FragmentOrder, set.DNS.FragmentOrder, c.wantUDP, c.wantDNS)
		}
	}
}

func TestFragmentOrderAccessorsResolveAnEmptyOrder(t *testing.T) {
	set := SetConfig{UDP: UDPConfig{Mode: UDPModeFake}, DNS: DNSConfig{FragmentQuery: true}}
	if set.QUICFragmentsHeadFirst() || set.DNSFragmentsHeadFirst() {
		t.Errorf("an empty order with reverse_order off follows the tail-first order the set sent before")
	}
	set.Fragmentation.ReverseOrder = true
	if !set.QUICFragmentsHeadFirst() || !set.DNSFragmentsHeadFirst() {
		t.Errorf("an empty order with reverse_order on follows the head-first order the set sent before")
	}
	set.UDP.FragmentOrder, set.DNS.FragmentOrder = FragmentOrderEndFirst, FragmentOrderEndFirst
	if set.QUICFragmentsHeadFirst() || set.DNSFragmentsHeadFirst() {
		t.Errorf("end_first sends the tail first whatever reverse_order says")
	}
	set.Fragmentation.ReverseOrder = false
	set.UDP.FragmentOrder, set.DNS.FragmentOrder = FragmentOrderStartFirst, FragmentOrderStartFirst
	if !set.QUICFragmentsHeadFirst() || !set.DNSFragmentsHeadFirst() {
		t.Errorf("start_first sends the head first whatever reverse_order says")
	}
}

func TestSparseOutputKeepsBothFragmentOrders(t *testing.T) {
	orders := []string{"absent", "", FragmentOrderStartFirst, FragmentOrderEndFirst}
	for _, reverse := range []bool{true, false} {
		for _, mode := range []string{UDPModeFake, ConfigOff} {
			for _, fragDNS := range []bool{true, false} {
				for _, udpOrder := range orders {
					for _, dnsOrder := range orders {
						udp := map[string]interface{}{"mode": mode}
						dns := map[string]interface{}{"fragment_query": fragDNS}
						if udpOrder != "absent" {
							udp["fragment_order"] = udpOrder
						}
						if dnsOrder != "absent" {
							dns["fragment_order"] = dnsOrder
						}
						in, _ := json.Marshal(map[string]interface{}{
							"id": "a", "name": "A", "enabled": true,
							"fragmentation": map[string]interface{}{"reverse_order": reverse},
							"udp":           udp,
							"dns":           dns,
						})
						name := fmt.Sprintf("reverse=%v mode=%s fragment_query=%v udp=%q dns=%q", reverse, mode, fragDNS, udpOrder, dnsOrder)
						set := decodeOrderSet(t, string(in))
						checkSparseRoundTrip(t, name, set, udpOrder == "absent", dnsOrder == "absent")
						set.UDP.FragmentOrder, set.DNS.FragmentOrder = "", ""
						checkSparseRoundTrip(t, name+" emptied", set, true, true)
					}
				}
			}
		}
	}
}

func checkSparseRoundTrip(t *testing.T, name string, set SetConfig, udpAbsent, dnsAbsent bool) {
	t.Helper()
	wantUDP, wantDNS := set.effectiveFragmentOrders()

	cfg := NewConfig()
	s := set
	cfg.Sets = []*SetConfig{&s}
	data, err := MarshalSparse(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	var back Config
	if err := back.DecodeWithSetDefaults(data); err != nil {
		t.Fatal(err)
	}
	if len(back.Sets) != 1 {
		t.Fatalf("%s: lost the set", name)
	}
	if got := back.Sets[0]; got.UDP.FragmentOrder != wantUDP || got.DNS.FragmentOrder != wantDNS {
		t.Errorf("%s: SparseMap round trip gave udp %q dns %q, want udp %q dns %q\n%s", name, got.UDP.FragmentOrder, got.DNS.FragmentOrder, wantUDP, wantDNS, data)
	}
	var file struct {
		Sets []map[string]interface{} `json:"sets"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	checkAbsentOrders(t, name+" SparseMap", file.Sets[0], udpAbsent, dnsAbsent)

	full, err := SetToMap(&set)
	if err != nil {
		t.Fatal(err)
	}
	sparse, err := SparsifySetMap(full)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(sparse)
	got := decodeOrderSet(t, string(raw))
	if got.UDP.FragmentOrder != wantUDP || got.DNS.FragmentOrder != wantDNS {
		t.Errorf("%s: SparsifySetMap round trip gave udp %q dns %q, want udp %q dns %q\n%s", name, got.UDP.FragmentOrder, got.DNS.FragmentOrder, wantUDP, wantDNS, raw)
	}
	checkAbsentOrders(t, name+" SparsifySetMap", sparse, udpAbsent, dnsAbsent)
}

func checkAbsentOrders(t *testing.T, name string, sparse map[string]interface{}, udpAbsent, dnsAbsent bool) {
	t.Helper()
	for block, absent := range map[string]bool{"udp": udpAbsent, "dns": dnsAbsent} {
		if !absent {
			continue
		}
		sub, _ := sparse[block].(map[string]interface{})
		if v, ok := sub["fragment_order"]; ok {
			t.Errorf("%s: a set without %s.fragment_order must save without it, got %v", name, block, v)
		}
		if sub != nil && len(sub) == 0 {
			t.Errorf("%s: an empty %s block must be dropped", name, block)
		}
	}
}

func TestAnOldSparseFileKeepsItsFragmentOrders(t *testing.T) {
	data := []byte(`{"version":52,"sets":[` +
		`{"id":"a","name":"A","enabled":true,"fragmentation":{"reverse_order":false}},` +
		`{"id":"b","name":"B","enabled":true},` +
		`{"id":"c","name":"C","enabled":true,"fragmentation":{"reverse_order":false},"dns":{"enabled":true,"fragment_query":true}}]}`)
	cfg := NewConfig()
	if err := cfg.DecodeWithSetDefaults(data); err != nil {
		t.Fatal(err)
	}
	want := [][2]string{
		{FragmentOrderEndFirst, FragmentOrderStartFirst},
		{FragmentOrderStartFirst, FragmentOrderStartFirst},
		{FragmentOrderEndFirst, FragmentOrderEndFirst},
	}
	for i, set := range cfg.Sets {
		if got := [2]string{set.UDP.FragmentOrder, set.DNS.FragmentOrder}; got != want[i] {
			t.Errorf("set %s: got %v, want %v", set.Id, got, want[i])
		}
	}

	cfg.Version = 0
	cfg.Sets = cfg.Sets[:1]
	out, err := MarshalSparse(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	before := "{\n  \"sets\": [\n    {\n      \"enabled\": true,\n      \"fragmentation\": {\n        \"reverse_order\": false\n      },\n      \"id\": \"a\",\n      \"name\": \"A\"\n    }\n  ],\n  \"version\": 0\n}"
	if string(out) != before {
		t.Errorf("an old set must save exactly as before, got\n%s", out)
	}
}
