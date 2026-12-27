package tproxy

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/sni"
	"github.com/daniellavrushin/b4/socks5"
)

const nameAboveHint = "higher in the list has that domain"

func TestAProxySetThatTookAConnectionByAddressShowsAsIPSet(t *testing.T) {
	for _, useDomain := range []bool{true, false} {
		lines := watchConnLines(t)
		hello := realClientHello(t, "www.formula1.com")
		up := startMockSocks(t, len(hello), okReply)
		l := newTestListener(t, up.port(), fakeNames{})
		l.SetName = "slots-by-address"
		l.UseDomain = useDomain

		proxySent(t, l, hello)
		line := nextConnLine(t, lines, l.SetName)
		if line.ipSet != l.SetName || line.sniSet != "" || line.domain != "www.formula1.com" || line.meta != "proxy" {
			t.Fatalf("use_domain %v: connection line %+v, want the set as ip-set with no sni-set, for a name the set does not list", useDomain, line)
		}
		noMoreConnLines(t, lines, l.SetName, 100*time.Millisecond)
	}
}

func TestAProxySetShowsAsSNISetForADomainItLists(t *testing.T) {
	for _, useDomain := range []bool{true, false} {
		lines := watchConnLines(t)
		hello := realClientHello(t, "www.formula1.com")
		up := startMockSocks(t, len(hello), okReply)
		l := newTestListener(t, up.port(), fakeNames{inSet: []string{"www.formula1.com"}})
		l.SetName = "slots-by-name"
		l.UseDomain = useDomain

		proxySent(t, l, hello)
		line := nextConnLine(t, lines, l.SetName)
		if line.sniSet != l.SetName || line.ipSet != "" {
			t.Fatalf("use_domain %v: connection line %+v, want the set as sni-set for a name it lists", useDomain, line)
		}
	}
}

func TestLogSlots(t *testing.T) {
	listed := &Listener{Names: fakeNames{inSet: []string{"video.example.org"}}}
	cases := []struct {
		name          string
		l             *Listener
		id, host      string
		wantSNI, want string
	}{
		{"a name the set lists", listed, "producer", "video.example.org", "s", ""},
		{"a reuse companion whose producer lists the name", listed, config.CompanionSetID("producer"), "video.example.org", "s", ""},
		{"a name the set does not list", listed, "producer", "other.example.org", "", "s"},
		{"no name", listed, "producer", "", "", "s"},
		{"no name source", &Listener{}, "producer", "video.example.org", "", "s"},
	}
	for _, tc := range cases {
		sniSet, ipSet := tc.l.logSlots(tc.id, "s", tc.host)
		if sniSet != tc.wantSNI || ipSet != tc.want {
			t.Errorf("%s: sni-set %q ip-set %q, want %q and %q", tc.name, sniSet, ipSet, tc.wantSNI, tc.want)
		}
	}
}

func nameAboveSets() (pt, tor *config.SetConfig) {
	pt = proxySetFor("pt", []string{"www.formula1.com"}, nil)
	pt.Name = "PT"
	pt.Routing.Enabled = false
	tor = proxySetFor("tor", nil, []string{"127.0.0.0/8"})
	tor.Name = "TOR"
	return pt, tor
}

func resolverListener(t *testing.T, upstreamPort int, own *config.SetConfig, sets []*config.SetConfig) (*Listener, *sni.SuffixSet) {
	t.Helper()
	m := sni.NewSuffixSet(sets)
	r := NewResolver(dns.NewNameCache())
	r.Set(m)
	l := &Listener{
		SetID:     own.Id,
		SetName:   own.Name,
		Upstream:  socks5.ClientConfig{Host: "127.0.0.1", Port: upstreamPort, Timeout: 2 * time.Second},
		UseDomain: true,
		Names:     r,
	}
	l.set.Store(own)
	l.ctx, l.cancel = context.WithCancel(context.Background())
	t.Cleanup(l.cancel)
	return l, m
}

func waitHints(logged *lockedLog, want int) int {
	deadline := time.Now().Add(2 * time.Second)
	for logged.lines(nameAboveHint) < want && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	return logged.lines(nameAboveHint)
}

func TestTheLogNamesTheSetHigherInTheListThatHasTheDomainOnceAnHour(t *testing.T) {
	for _, useDomain := range []bool{true, false} {
		logged := captureWarnings(t)
		lines := watchConnLines(t)
		hello := realClientHello(t, "www.formula1.com")
		up := startMockSocks(t, len(hello), okReply)
		pt, tor := nameAboveSets()
		l, _ := resolverListener(t, up.port(), tor, []*config.SetConfig{pt, tor})
		l.UseDomain = useDomain

		for range 3 {
			proxySent(t, l, hello)
			if line := nextConnLine(t, lines, "TOR"); line.ipSet != "TOR" || line.sniSet != "" {
				t.Fatalf("use_domain %v: connection line %+v, want TOR as ip-set", useDomain, line)
			}
		}
		if n := waitHints(logged, 1); n != 1 {
			t.Fatalf("use_domain %v: %d hints for 3 connections to one site, want 1: %s", useDomain, n, logged.buf.String())
		}
		want := `set "TOR" took a connection to www.formula1.com by its address (127.0.0.0/8 in its targets), although set "PT" higher in the list has that domain`
		if logged.lines(want) != 1 {
			t.Fatalf("use_domain %v: hint does not name both sets and the range: %s", useDomain, logged.buf.String())
		}
	}
}

func TestOneHintAnHourForEachSetHigherInTheList(t *testing.T) {
	logged := captureWarnings(t)
	lines := watchConnLines(t)
	pt, tor := nameAboveSets()
	pt.Targets.DomainsToMatch = []string{"googlevideo.com"}
	images := proxySetFor("images", []string{"ytimg.com"}, nil)
	images.Name = "Images"
	images.Routing.Enabled = false
	hosts := []string{
		"rr1---sn-abc0.googlevideo.com",
		"rr2---sn-abc1.googlevideo.com",
		"rr3---sn-abc2.googlevideo.com",
		strings.Repeat("i", 19) + ".ytimg.com",
	}
	up := startMockSocks(t, len(realClientHello(t, hosts[0])), okReply)
	l, _ := resolverListener(t, up.port(), tor, []*config.SetConfig{pt, images, tor})

	for _, host := range hosts {
		proxySent(t, l, realClientHello(t, host))
		nextConnLine(t, lines, "TOR")
	}
	if n := waitHints(logged, 2); n != 2 {
		t.Fatalf("%d hints for three sites of one set above and one of another, want 2: %s", n, logged.buf.String())
	}
	for _, want := range []string{
		`.googlevideo.com by its address (127.0.0.0/8 in its targets), although set "PT" higher`,
		`although set "Images" higher`,
	} {
		if logged.lines(want) != 1 {
			t.Fatalf("no hint with %q: %s", want, logged.buf.String())
		}
	}
}

func TestNoHintWithoutASetHigherInTheListThatHasTheDomain(t *testing.T) {
	cases := []struct {
		name  string
		build func() (own *config.SetConfig, sets []*config.SetConfig)
	}{
		{"the set with the domain is below", func() (*config.SetConfig, []*config.SetConfig) {
			pt, tor := nameAboveSets()
			return tor, []*config.SetConfig{tor, pt}
		}},
		{"the set with the domain is disabled", func() (*config.SetConfig, []*config.SetConfig) {
			pt, tor := nameAboveSets()
			pt.Enabled = false
			return tor, []*config.SetConfig{pt, tor}
		}},
		{"the set above matches every name by a pattern", func() (*config.SetConfig, []*config.SetConfig) {
			pt, tor := nameAboveSets()
			pt.Targets.DomainsToMatch = []string{"regexp:.*"}
			return tor, []*config.SetConfig{pt, tor}
		}},
		{"the proxy set lists the domain itself", func() (*config.SetConfig, []*config.SetConfig) {
			pt, tor := nameAboveSets()
			pt.Targets.DomainsToMatch = []string{"other.example.org"}
			tor.Targets.DomainsToMatch = []string{"www.formula1.com"}
			return tor, []*config.SetConfig{pt, tor}
		}},
		{"the proxy set lists a shorter form of the domain", func() (*config.SetConfig, []*config.SetConfig) {
			pt, tor := nameAboveSets()
			tor.Targets.DomainsToMatch = []string{"formula1.com"}
			return tor, []*config.SetConfig{pt, tor}
		}},
		{"the set above takes other ports only", func() (*config.SetConfig, []*config.SetConfig) {
			pt, tor := nameAboveSets()
			pt.TCPPortRanges = []config.PortRange{{Min: 1, Max: 1}}
			return tor, []*config.SetConfig{pt, tor}
		}},
		{"the set above blocks clients of another interface only", func() (*config.SetConfig, []*config.SetConfig) {
			pt, tor := nameAboveSets()
			pt.Routing.Enabled = true
			pt.Routing.Mode = config.RoutingModeBlock
			pt.Routing.SourceInterfaces = []string{"guest0"}
			return tor, []*config.SetConfig{pt, tor}
		}},
		{"the set above routes clients of another interface only", func() (*config.SetConfig, []*config.SetConfig) {
			pt, tor := nameAboveSets()
			pt.Routing.Enabled = true
			pt.Routing.Mode = config.RoutingModeInterface
			pt.Routing.SourceInterfaces = []string{"guest0"}
			return tor, []*config.SetConfig{pt, tor}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logged := captureWarnings(t)
			lines := watchConnLines(t)
			hello := realClientHello(t, "www.formula1.com")
			up := startMockSocks(t, len(hello), okReply)
			own, sets := tc.build()
			l, _ := resolverListener(t, up.port(), own, sets)

			proxySent(t, l, hello)
			nextConnLine(t, lines, "TOR")
			if n := waitHints(logged, 0); n != 0 {
				t.Fatalf("%d hints, want none: %s", n, logged.buf.String())
			}
		})
	}
}

func TestNameListedAbove(t *testing.T) {
	pt, tor := nameAboveSets()
	tor.Targets.IpsToMatch = []string{"203.0.113.0/24", "2001:db8::/32"}
	r := NewResolver(dns.NewNameCache())
	m := sni.NewSuffixSet([]*config.SetConfig{pt, tor})
	r.Set(m)

	for _, tc := range []struct{ dst, want string }{
		{"203.0.113.9", "203.0.113.0/24"},
		{"2001:db8::9", "2001:db8::/32"},
		{"198.51.100.7", ""},
	} {
		owner, prefix := r.NameListedAbove("tor", "www.formula1.com", "", 0x0304, nil, net.ParseIP(tc.dst), 443)
		if owner == nil || owner.Id != "pt" || prefix != tc.want {
			t.Errorf("%s: owner %v prefix %q, want pt and %q", tc.dst, owner, prefix, tc.want)
		}
	}
	if owner, _ := r.NameListedAbove("pt", "www.formula1.com", "", 0, nil, net.ParseIP("203.0.113.9"), 443); owner != nil {
		t.Errorf("the set that lists the name is named above itself: %v", owner.Id)
	}
	if owner, _ := r.NameListedAbove("tor", "", "", 0, nil, net.ParseIP("203.0.113.9"), 443); owner != nil {
		t.Errorf("a connection without a name is named: %v", owner.Id)
	}
	pt.TCPPortRanges = []config.PortRange{{Min: 443, Max: 443}}
	r.Set(sni.NewSuffixSet([]*config.SetConfig{pt, tor}))
	if owner, _ := r.NameListedAbove("tor", "www.formula1.com", "", 0, nil, net.ParseIP("203.0.113.9"), 443); owner == nil {
		t.Error("a set above whose port filter takes the port is not named")
	}
	if owner, _ := r.NameListedAbove("tor", "www.formula1.com", "", 0, nil, net.ParseIP("203.0.113.9"), 80); owner != nil {
		t.Errorf("a set above whose port filter leaves the port out is named: %v", owner.Id)
	}
	dnsOnly := proxySetFor("dns-only", []string{"www.formula1.com"}, nil)
	dnsOnly.TCPPortRanges = []config.PortRange{{Min: 53, Max: 53}}
	r.Set(sni.NewSuffixSet([]*config.SetConfig{dnsOnly, pt, tor}))
	if owner, _ := r.NameListedAbove("tor", "www.formula1.com", "", 0, nil, net.ParseIP("203.0.113.9"), 443); owner == nil || owner.Id != "pt" {
		t.Errorf("below a set for port 53 with the same name: %v, want pt", owner)
	}
}

func TestTheHintSaysWhichNameTheAddressWasLearnedFor(t *testing.T) {
	logged := captureWarnings(t)
	lines := watchConnLines(t)
	hello := realClientHello(t, "www.formula1.com")
	up := startMockSocks(t, len(hello), okReply)
	pt, tor := nameAboveSets()
	tor.Targets.IpsToMatch = nil
	tor.Targets.DomainsToMatch = []string{"cdn.example.net"}
	l, m := resolverListener(t, up.port(), tor, []*config.SetConfig{pt, tor})
	m.LearnIPToDomain(net.ParseIP("127.0.0.1"), "cdn.example.net", tor)

	proxySent(t, l, hello)
	nextConnLine(t, lines, "TOR")
	waitHints(logged, 1)
	if logged.lines(`by its address (learned for cdn.example.net), although set "PT"`) != 1 {
		t.Fatalf("the hint does not name the domain the address was learned for: %s", logged.buf.String())
	}
}

func TestHintThrottle(t *testing.T) {
	var h hintThrottle
	now := time.Now()
	if !h.due("a", now) || h.due("a", now.Add(nameHintInterval-time.Second)) || !h.due("a", now.Add(nameHintInterval)) {
		t.Fatal("a key is not throttled to once per interval")
	}
	for i := range nameHintSets - 1 {
		h.due(strings.Repeat("x", i+1), now)
	}
	if h.due("y", now) {
		t.Fatal("a new key is due while the throttle is full")
	}
	if h.due("a", now.Add(nameHintInterval)) || h.due("x", now.Add(time.Minute)) {
		t.Fatal("a full throttle forgot the keys it already hinted")
	}
	if len(h.last) > nameHintSets {
		t.Fatalf("%d keys remembered, want at most %d", len(h.last), nameHintSets)
	}
	if !h.due("y", now.Add(2*nameHintInterval)) {
		t.Fatal("a new key is still refused after the hinted keys expired")
	}
}
