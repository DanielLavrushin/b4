package nfq

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/log"
	"golang.org/x/net/dns/dnsmessage"
)

const metaAlias = "z-p42-instagram.c10r.instagram.com"

func aliasReply(t *testing.T, query []byte, ttl uint32, chain ...string) []byte {
	t.Helper()
	var p dnsmessage.Parser
	h, err := p.Start(query)
	if err != nil {
		t.Fatal(err)
	}
	q, err := p.Question()
	if err != nil {
		t.Fatal(err)
	}
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: h.ID, Response: true, RecursionDesired: true, RecursionAvailable: true})
	if err := b.StartQuestions(); err != nil {
		t.Fatal(err)
	}
	if err := b.Question(q); err != nil {
		t.Fatal(err)
	}
	if err := b.StartAnswers(); err != nil {
		t.Fatal(err)
	}
	owner := q.Name
	for _, target := range chain {
		name := dnsmessage.MustNewName(target + ".")
		if err := b.CNAMEResource(dnsmessage.ResourceHeader{Name: owner, Type: dnsmessage.TypeCNAME, Class: dnsmessage.ClassINET, TTL: ttl}, dnsmessage.CNAMEResource{CNAME: name}); err != nil {
			t.Fatal(err)
		}
		owner = name
	}
	if err := b.AResource(dnsmessage.ResourceHeader{Name: owner, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 31}, dnsmessage.AResource{A: [4]byte{31, 13, 72, 174}}); err != nil {
		t.Fatal(err)
	}
	msg, err := b.Finish()
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

type fakeAliasResolver struct {
	t       *testing.T
	mu      sync.Mutex
	chains  map[string][]string
	asked   []dns.Server
	names   []string
	fail    map[string]bool
	release chan struct{}
}

func (f *fakeAliasResolver) exchange(ctx context.Context, srv dns.Server, query []byte) ([]byte, error) {
	name, _ := dns.ParseQueryDomain(query)
	f.mu.Lock()
	f.asked = append(f.asked, srv)
	f.names = append(f.names, name)
	chain, fail, release := f.chains[name], f.fail[pinAliasServerKey(srv)], f.release
	f.mu.Unlock()
	if release != nil {
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if fail {
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
		}
		return nil, errors.New("no answer")
	}
	return aliasReply(f.t, query, 3571, chain...), nil
}

func (f *fakeAliasResolver) seen() ([]dns.Server, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]dns.Server(nil), f.asked...), append([]string(nil), f.names...)
}

func aliasWorker(t *testing.T, chains map[string][]string) (*Worker, *fakeAliasResolver) {
	t.Helper()
	f := &fakeAliasResolver{t: t, chains: chains, fail: map[string]bool{}}
	w := healWorker(t)
	w.pinAliases = newPinAliases(f.exchange)
	t.Cleanup(w.pinAliases.stop)
	return w, f
}

func learnAliases(t *testing.T, a *pinAliases, cfg *config.Config, target string) {
	t.Helper()
	a.check(cfg)
	if !waitFor(t, func() bool { return a.due(0) }) {
		t.Fatal("the learning round never finished")
	}
	if target != "" && len(a.pinsFor(target)) == 0 {
		t.Fatalf("%s was never learned as an alias", target)
	}
}

func TestAQueryForALearnedAliasIsAnsweredFromThePin(t *testing.T) {
	w, _ := aliasWorker(t, map[string][]string{"www.instagram.com": {metaAlias}})
	set := pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34", "157.240.0.174"}})

	query := dns.BuildQuery(metaAlias, 0x1234, dnsTypeA)
	if w.pinnedAnswer(set, query, metaAlias) != nil {
		t.Fatal("an alias nobody learned yet must pass through")
	}
	learnAliases(t, w.pinAliases, &config.Config{Sets: []*config.SetConfig{set}}, metaAlias)

	pinned := w.pinnedAnswer(set, query, metaAlias)
	if pinned == nil {
		t.Fatal("a resolver on the network asking for the pinned name's alias got the resolver's address, the pin is bypassed")
	}
	ips := dns.ParseResponseIPs(pinned)
	if len(ips) != 2 || ips[0].String() != "57.144.248.34" || ips[1].String() != "157.240.0.174" {
		t.Fatalf("addresses = %v, want the pinned ones", ips)
	}
	if name, _ := dns.ParseQueryDomain(pinned); name != metaAlias {
		t.Errorf("question = %q, want the asked alias kept", name)
	}

	aaaa := dns.BuildQuery(metaAlias, 2, dnsTypeAAAA)
	expectEmptyPinnedAnswer(t, w.pinnedAnswer(set, aaaa, metaAlias), aaaa, "AAAA query for the alias of IPv4-only pins")
	https := dns.BuildQuery(metaAlias, 3, dnsTypeHTTPS)
	expectEmptyPinnedAnswer(t, w.pinnedAnswer(set, https, metaAlias), https, "HTTPS query for the alias, its address hints would bypass the pin")

	for _, other := range []string{"i.instagram.com", "b.i.instagram.com", "c10r.instagram.com", "x." + metaAlias} {
		if w.pinnedAnswer(set, dns.BuildQuery(other, 4, dnsTypeA), other) != nil {
			t.Errorf("%s is no alias of a pinned name and must pass through", other)
		}
	}
}

func TestALearnedAliasOutsideThePinningSetPassesThrough(t *testing.T) {
	w, _ := aliasWorker(t, map[string][]string{"www.instagram.com": {metaAlias}})
	pinning := pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})
	other := pinnedSet(map[string][]string{"whatsapp.com": {"157.240.253.60"}})
	other.Id = "other"
	bare := pinnedSet(nil)
	bare.Id = "bare"
	learnAliases(t, w.pinAliases, &config.Config{Sets: []*config.SetConfig{pinning, other, bare}}, metaAlias)

	query := dns.BuildQuery(metaAlias, 1, dnsTypeA)
	if w.pinnedAnswer(other, query, metaAlias) != nil || w.pinnedAnswer(bare, query, metaAlias) != nil {
		t.Fatal("an alias matched by a set that does not pin its name must pass through")
	}
}

func TestALearnedAliasStopsAnsweringOnceThePinIsRemoved(t *testing.T) {
	w, _ := aliasWorker(t, map[string][]string{"www.instagram.com": {metaAlias}, "www.whatsapp.com": {"mmx-ds.cdn.whatsapp.net"}})
	set := pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}, "www.whatsapp.com": {"157.240.253.60"}})
	learnAliases(t, w.pinAliases, &config.Config{Sets: []*config.SetConfig{set}}, metaAlias)

	kept := pinnedSet(map[string][]string{"www.whatsapp.com": {"157.240.253.60"}})
	w.pinAliases.check(&config.Config{Sets: []*config.SetConfig{kept}})
	if names := w.pinAliases.pinsFor(metaAlias); len(names) != 0 {
		t.Fatalf("the alias still answers for %v after its pin was removed", names)
	}
	if len(w.pinAliases.pinsFor("mmx-ds.cdn.whatsapp.net")) == 0 {
		t.Fatal("the alias of a pin that stays must stay")
	}
}

func TestASubdomainAnsweredByASuffixPinLearnsItsAlias(t *testing.T) {
	w, f := aliasWorker(t, map[string][]string{"www.whatsapp.com": {"mmx-ds.cdn.whatsapp.net"}})
	set := pinnedSet(map[string][]string{"whatsapp.com": {"157.240.253.60"}})
	cfg := &config.Config{Sets: []*config.SetConfig{set}}

	if w.pinnedAnswer(set, dns.BuildQuery("WWW.whatsapp.com", 1, dnsTypeA), "WWW.whatsapp.com") == nil {
		t.Fatal("the subdomain must get the suffix pin")
	}
	w.pinnedAnswer(set, dns.BuildQuery("whatsapp.com", 2, dnsTypeA), "whatsapp.com")
	learnAliases(t, w.pinAliases, cfg, "mmx-ds.cdn.whatsapp.net")

	query := dns.BuildQuery("mmx-ds.cdn.whatsapp.net", 3, dnsTypeA)
	pinned := w.pinnedAnswer(set, query, "mmx-ds.cdn.whatsapp.net")
	if ips := dns.ParseResponseIPs(pinned); len(ips) != 1 || ips[0].String() != "157.240.253.60" {
		t.Fatalf("addresses = %v, want the suffix pin: the alias of a subdomain a pin covers bypassed it", ips)
	}
	_, names := f.seen()
	for _, name := range names {
		if name != "whatsapp.com" && name != "www.whatsapp.com" {
			t.Errorf("looked up %s, want only the pin and the subdomain devices asked for", name)
		}
	}

	w.pinAliases.check(&config.Config{Sets: []*config.SetConfig{pinnedSet(map[string][]string{"example.com": {"93.184.216.34"}})}})
	if !waitFor(t, func() bool { return w.pinAliases.due(0) }) {
		t.Fatal("the round never finished")
	}
	if got := w.pinAliases.pinsFor("mmx-ds.cdn.whatsapp.net"); len(got) != 0 {
		t.Fatalf("the alias still answers for %v once no pin covers the subdomain", got)
	}
}

func TestPinAliasesAskTheSetsAndPublicResolversWithTheirOwnMark(t *testing.T) {
	w, f := aliasWorker(t, map[string][]string{"www.instagram.com": {"www.c10r.instagram.com", metaAlias}})
	a := w.pinAliases
	set := pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}, "web.whatsapp.com": {"157.240.253.60"}})
	set.DNS.Enabled = true
	set.DNS.TargetDNS = "203.0.113.53"
	cfg := &config.Config{Sets: []*config.SetConfig{set}}
	cfg.System.IPHealth.RetestIntervalSec = 7200
	f.fail["https://8.8.8.8/dns-query"] = true

	learnAliases(t, a, cfg, metaAlias)
	servers, _ := f.seen()
	asked := map[string]int{}
	marks := map[string]int{}
	for _, srv := range servers {
		asked[pinAliasServerKey(srv)]++
		marks[pinAliasServerKey(srv)] = srv.Mark
	}
	if asked["203.0.113.53:53"] == 0 {
		t.Errorf("asked %v, want the set's own resolver among them", asked)
	}
	if asked["127.0.0.1:53"] != 0 {
		t.Error("the router's own resolver answers the pinned name from the pin and shows no alias")
	}
	if asked["https://1.1.1.1/dns-query"] != 2 || marks["https://1.1.1.1/dns-query"] != int(cfg.MainInjectedMark()) {
		t.Errorf("asked %v with marks %v, want each pinned name asked of the public resolvers with b4's own mark, so the lookup is not answered from the pin", asked, marks)
	}
	if asked["https://8.8.8.8/dns-query"] != 1 {
		t.Errorf("a resolver that timed out was asked %d times in one round, want once", asked["https://8.8.8.8/dns-query"])
	}
	if len(a.pinsFor("www.c10r.instagram.com")) == 0 {
		t.Error("every hop of the chain is an alias")
	}

	a.mu.Lock()
	expires := a.targets[metaAlias]["www.instagram.com"]
	a.mu.Unlock()
	if left := time.Until(expires); left < 2*7200*time.Second-time.Minute {
		t.Errorf("the alias expires in %v, want it to outlive the next round two hours away: a resolver keeps the alias for its own TTL and asks for it directly meanwhile", left)
	}
}

func TestPinAliasesAskASetsPublicResolverOnce(t *testing.T) {
	set := pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})
	set.DNS.Enabled = true
	set.DNS.TargetDNS = "203.0.113.53"
	set.DNS.Upstreams = []string{"https://1.1.1.1/dns-query"}
	cfg := &config.Config{Sets: []*config.SetConfig{set}}
	n := 0
	for _, srv := range pinAliasServers(cfg) {
		if pinAliasServerKey(srv) == "https://1.1.1.1/dns-query" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("1.1.1.1 is listed %d times, want once: the set's resolver and the public one are the same server", n)
	}
}

func TestPinAliasesSendNoPlainDNSBeyondTheSetsOwnResolver(t *testing.T) {
	hostLooksUpAt(t, "8.8.4.4")
	set := pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})
	set.DNS.Enabled = true
	set.DNS.TargetDNS = "203.0.113.53"
	var doh []string
	for _, srv := range pinAliasServers(&config.Config{Sets: []*config.SetConfig{set}}) {
		if srv.UDP != nil && !srv.UDP.Equal(net.ParseIP("203.0.113.53")) {
			t.Errorf("asked %s in plain DNS, want pinned names and the subdomains devices asked sent in the clear only to the set's own resolver", srv.UDP)
		}
		if srv.DoHURL != "" {
			doh = append(doh, srv.DoHURL)
		}
	}
	if !slices.Contains(doh, "https://8.8.8.8/dns-query") || !slices.Contains(doh, "https://77.88.8.8/dns-query") {
		t.Errorf("asked %v over DoH, want the public resolvers 8.8.8.8 and 77.88.8.8 among them", doh)
	}
}

func TestPinAliasesRetryARoundNoResolverAnswered(t *testing.T) {
	hostLooksUpAt(t)
	set := pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})
	set.DNS.Enabled = true
	set.DNS.TargetDNS = "192.168.77.2"
	set.DNS.Upstreams = []string{"2a02:6b8:0:77::53", "https://dns.home.example/dns-query", "https://192.168.77.5/dns-query"}
	cfg := &config.Config{Sets: []*config.SetConfig{set}}
	unreachable := errors.New("network is unreachable")
	lan := map[string]bool{"192.168.77.2:53": true, "[2a02:6b8:0:77::53]:53": true, "https://dns.home.example/dns-query": true, "https://192.168.77.5/dns-query": true}
	forwarder := func(reply func(query []byte) []byte) func(dns.Server, []byte) ([]byte, error) {
		return func(srv dns.Server, q []byte) ([]byte, error) {
			if !lan[pinAliasServerKey(srv)] {
				return nil, unreachable
			}
			return reply(q), nil
		}
	}
	cases := []struct {
		what  string
		reply func(srv dns.Server, query []byte) ([]byte, error)
		retry bool
	}{
		{"no route before the uplink is up", func(dns.Server, []byte) ([]byte, error) { return nil, unreachable }, true},
		{"resolvers that lost their upstream", func(_ dns.Server, q []byte) ([]byte, error) {
			resp := aliasReply(t, q, 60)
			resp[3] |= dns.RcodeServFail
			return resp, nil
		}, true},
		{"a forwarder relaying the pinned answer b4 gave it", forwarder(func(q []byte) []byte { return aliasReply(t, q, 60) }), true},
		{"a forwarder with an encrypted upstream", forwarder(func(q []byte) []byte { return aliasReply(t, q, 60, metaAlias) }), false},
		{"an answer without an alias", func(_ dns.Server, q []byte) ([]byte, error) { return aliasReply(t, q, 60), nil }, false},
	}
	for _, c := range cases {
		a := newPinAliases(func(_ context.Context, srv dns.Server, q []byte) ([]byte, error) { return c.reply(srv, q) })
		learnAliases(t, a, cfg, "")
		if got := a.due(cfg.System.IPHealth.RetestInterval()); got != c.retry {
			t.Errorf("%s: due again on the next tick = %v, want %v", c.what, got, c.retry)
		}
		a.stop()
	}
}

func TestPinAliasLogsEscapeTheAskedName(t *testing.T) {
	logs := captureLog(t)
	log.SetLevel(log.LevelTrace)
	w, _ := aliasWorker(t, nil)
	a := w.pinAliases
	now := time.Now()
	a.mu.Lock()
	a.keys = []string{"example.com"}
	a.learn("a\nforged line.example.com", dns.Alias{Name: "edge.example.net", TTL: 60}, now)
	a.mu.Unlock()
	set := pinnedSet(map[string][]string{"example.com": {"93.184.216.34"}})
	if w.pinnedAnswer(set, dns.BuildQuery("edge.example.net", 1, dnsTypeA), "edge.example.net") == nil {
		t.Fatal("the alias was not answered from the pin")
	}
	a.mu.Lock()
	a.prune(now.Add(2 * pinAliasMaxKeep))
	a.mu.Unlock()
	got := logs.String()
	for _, line := range []string{"answering it from the pin", "answering it from that pin", "no longer an alias"} {
		if !strings.Contains(got, line) {
			t.Errorf("log = %q, want a line %q", got, line)
		}
	}
	if strings.Contains(got, "\nforged") {
		t.Errorf("log = %q, want the name a device asked for escaped in every line", got)
	}
}

func TestPinAliasesRunARoundQueuedWhileAnotherRan(t *testing.T) {
	w, f := aliasWorker(t, map[string][]string{"www.whatsapp.com": {"mmx-ds.cdn.whatsapp.net"}})
	f.release = make(chan struct{})
	a := w.pinAliases
	a.check(&config.Config{Sets: []*config.SetConfig{pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})}})
	a.check(&config.Config{Sets: []*config.SetConfig{pinnedSet(map[string][]string{"www.whatsapp.com": {"157.240.253.60"}})}})
	close(f.release)
	if !waitFor(t, func() bool { return len(a.pinsFor("mmx-ds.cdn.whatsapp.net")) > 0 }) {
		t.Fatal("a pin saved while a round ran waited for the next retest interval: the queued round never started")
	}
}

func TestPinAliasesKeepAtMostMaxTargets(t *testing.T) {
	a := newPinAliases(nil)
	t.Cleanup(a.stop)
	a.keys = []string{"instagram.com"}
	now := time.Now()
	for i := range pinAliasMaxTargets + 100 {
		a.learn("www.instagram.com", dns.Alias{Name: "t" + strconv.Itoa(i) + ".example.net", TTL: 86400}, now)
	}
	if len(a.targets) != pinAliasMaxTargets {
		t.Fatalf("targets = %d, want %d: forged answers must not grow the table without bound", len(a.targets), pinAliasMaxTargets)
	}
	a.learn("instagram.com", dns.Alias{Name: "t0.example.net", TTL: 86400}, now)
	if _, ok := a.targets["t0.example.net"]["instagram.com"]; !ok {
		t.Fatal("a known target stopped learning names at the cap")
	}
}

func TestPinAliasesDropAQueuedRoundOnceThePinsAreGone(t *testing.T) {
	w, f := aliasWorker(t, nil)
	f.release = make(chan struct{})
	a := w.pinAliases

	a.check(&config.Config{Sets: []*config.SetConfig{pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})}})
	a.check(&config.Config{Sets: []*config.SetConfig{pinnedSet(map[string][]string{"www.whatsapp.com": {"157.240.253.60"}})}})
	a.check(&config.Config{Sets: []*config.SetConfig{pinnedSet(nil)}})
	close(f.release)
	time.Sleep(50 * time.Millisecond)
	if !waitFor(t, func() bool { return a.due(0) }) {
		t.Fatal("the round never finished")
	}
	_, names := f.seen()
	for _, name := range names {
		if name == "www.whatsapp.com" {
			t.Fatal("a round queued before every pin was removed still looked its names up")
		}
	}
}

func TestPinAliasesSkipBlockSetsAndDiscovery(t *testing.T) {
	w, f := aliasWorker(t, map[string][]string{"www.instagram.com": {metaAlias}})
	block := pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})
	block.Routing.Enabled = true
	block.Routing.Mode = config.RoutingModeBlock
	pool := &Pool{state: &runtimeState{pinAliases: w.pinAliases}}

	pool.learnPinAliases(&config.Config{Sets: []*config.SetConfig{block}})
	discovery := &config.Config{Sets: []*config.SetConfig{pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})}}
	discovery.Queue.IsDiscovery = true
	pool.learnPinAliases(discovery)
	time.Sleep(20 * time.Millisecond)
	if servers, _ := f.seen(); len(servers) != 0 {
		t.Fatalf("asked %d lookups, want none for a block set's pins or in a discovery pool", len(servers))
	}
}

func TestPinAliasesStopCancelsALookupInFlight(t *testing.T) {
	started := make(chan struct{}, 16)
	a := newPinAliases(func(ctx context.Context, _ dns.Server, _ []byte) ([]byte, error) {
		started <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	a.check(&config.Config{Sets: []*config.SetConfig{pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})}})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("no lookup started")
	}
	done := make(chan struct{})
	go func() {
		a.stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stop must cancel the lookups in flight instead of waiting for them")
	}
}

func TestTheLearnersOwnReplyReachesItUnchanged(t *testing.T) {
	set := pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})
	set.Targets.SNIDomains = []string{"instagram.com"}
	set.Targets.DomainsToMatch = []string{"instagram.com"}
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{set}
	w := passiveDNSWorker(t, &cfg)
	w.pinAliases = newPinAliases(func(context.Context, dns.Server, []byte) ([]byte, error) { return nil, errors.New("unused") })
	t.Cleanup(w.pinAliases.stop)

	query := dns.BuildQuery("www.instagram.com", 0x5150, dnsTypeA)
	payload := aliasReply(t, query, 3571, metaAlias)
	if binary.BigEndian.Uint16(payload[0:2]) != 0x5150 {
		t.Fatal("the reply lost the query's id")
	}

	q := newFakeModQueue()
	handleReply(t, w, &verdictCtx{id: 1, q: q}, masqueradedReply(payload))
	if v := q.now(t); v.packet == nil || len(dns.AliasChain(v.packet[28:], "www.instagram.com")) != 0 {
		t.Fatal("control: a reply for a pinned name that b4 did not ask for must lose its alias")
	}

	done := w.pinAliases.begin(pinAliasLookup{0x5150, "www.instagram.com", pinAliasServerKey(dns.Server{UDP: net.ParseIP(rigOutside)})})
	defer done()
	q = newFakeModQueue()
	handleReply(t, w, &verdictCtx{id: 2, q: q}, masqueradedReply(payload))
	passedUnchanged(t, q.now(t), "where no connmark keeps b4's own lookups out of the queue, stripping the alias from the learner's reply leaves it nothing to learn")
}

func TestAReplyFromAnotherResolverWithTheLearnersIDLosesItsAlias(t *testing.T) {
	const setResolver, otherResolver = "203.0.113.53", "198.51.100.53"
	set := pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})
	set.Targets.SNIDomains = []string{"instagram.com"}
	set.Targets.DomainsToMatch = []string{"instagram.com"}
	set.DNS.Enabled = true
	set.DNS.TargetDNS = setResolver
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{set}
	w := passiveDNSWorker(t, &cfg)

	type lookup struct {
		srv  dns.Server
		txid uint16
	}
	started := make(chan lookup, 16)
	w.pinAliases = newPinAliases(func(ctx context.Context, srv dns.Server, query []byte) ([]byte, error) {
		started <- lookup{srv, binary.BigEndian.Uint16(query[0:2])}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	t.Cleanup(w.pinAliases.stop)
	w.pinAliases.check(&cfg)

	var plain, doh lookup
	busy := map[uint16]bool{}
	for range pinAliasParallel {
		select {
		case l := <-started:
			busy[l.txid] = true
			if l.srv.UDP != nil {
				plain = l
			} else if doh.srv.DoHURL == "" {
				doh = l
			}
		case <-time.After(2 * time.Second):
			t.Fatal("the learner's lookups never started")
		}
	}
	if plain.srv.UDP == nil || doh.srv.DoHURL == "" {
		t.Fatalf("in flight: plain %+v, DoH %+v, want a plain lookup at the set's resolver and a DoH lookup at a public one", plain.srv, doh.srv)
	}
	idle := plain.txid + 1
	for busy[idle] {
		idle++
	}

	id := uint32(0)
	feed := func(txid uint16, src string) modVerdict {
		t.Helper()
		id++
		q := newFakeModQueue()
		payload := aliasReply(t, dns.BuildQuery("www.instagram.com", txid, dnsTypeA), 3571, metaAlias)
		handleReply(t, w, &verdictCtx{id: id, q: q}, replyRaw(payload, src, rigWAN, 40000))
		return q.now(t)
	}
	strips := func(what string, txid uint16, src string) {
		t.Helper()
		if v := feed(txid, src); v.packet == nil || len(dns.AliasChain(v.packet[28:], "www.instagram.com")) != 0 {
			t.Errorf("%s: the reply kept its alias, want the learner to claim only the reply its own lookup gets", what)
		}
	}

	strips("control, an id no lookup holds", idle, setResolver)
	strips("another resolver, same id and name as the lookup at the set's resolver", plain.txid, otherResolver)
	strips("plain DNS from a public resolver the learner asks over DoH, same id and name", doh.txid, serverAddress(doh.srv).String())
	passedUnchanged(t, feed(plain.txid, setResolver), "where no connmark keeps b4's own lookups out of the queue, the learner's reply from the set's resolver must keep its alias")
}

func TestPoolWorkersShareThePinAliasLearner(t *testing.T) {
	cfg := config.NewConfig()
	cfg.ConfigPath = t.TempDir() + "/b4.json"
	cfg.Queue.Threads = 2
	pool := NewPool(&cfg)
	t.Cleanup(pool.Stop)
	if pool.state.pinAliases == nil {
		t.Fatal("the pool has no alias learner")
	}
	for i, w := range pool.Workers {
		if w.pinAliases != pool.state.pinAliases {
			t.Fatalf("worker %d does not share the pool's alias learner, its answers never see a learned alias", i)
		}
	}
}

func TestPinAliasesKeepPinnedNamesOffPlainDNSWhenEverySetWithPinsUsesDoH(t *testing.T) {
	hostLooksUpAt(t, "8.8.4.4")
	w, f := aliasWorker(t, nil)
	set := pinnedSet(map[string][]string{"whatsapp.com": {"157.240.253.60"}})
	set.DNS.Enabled = true
	set.DNS.DoHURL = "https://dns.quad9.net/dns-query"
	cfg := &config.Config{Sets: []*config.SetConfig{set}}
	w.pinnedAnswer(set, dns.BuildQuery("edge-chat.whatsapp.com", 1, dnsTypeA), "edge-chat.whatsapp.com")

	learnAliases(t, w.pinAliases, cfg, "")
	servers, names := f.seen()
	if len(servers) == 0 {
		t.Fatal("the set's DoH resolver was never asked")
	}
	for i, srv := range servers {
		if srv.DoHURL == "" {
			t.Errorf("asked %s for %s over plain DNS, want only the DoH resolver of the set: its user chose DoH to keep names off the wire", srv.UDP, names[i])
		}
	}
	if w.pinAliases.due(cfg.System.IPHealth.RetestInterval()) {
		t.Error("a DoH answer without an alias made the learner ask again on the next 30 s tick, though no other resolver is asked")
	}

	plain := pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})
	plain.Id = "plain"
	if !slices.ContainsFunc(pinAliasServers(&config.Config{Sets: []*config.SetConfig{set, plain}}), func(srv dns.Server) bool { return srv.DoHURL == "https://8.8.8.8/dns-query" }) {
		t.Error("another set with pins and no DoH lost the public resolvers")
	}
}

func TestPinAliasesKeepADoHSetsNamesOffPlainDNSNextToASetWithoutDoH(t *testing.T) {
	hostLooksUpAt(t, "8.8.4.4")
	w, f := aliasWorker(t, nil)
	doh := pinnedSet(map[string][]string{"whatsapp.com": {"157.240.253.60"}})
	doh.DNS.Enabled = true
	doh.DNS.DoHURL = "https://dns.quad9.net/dns-query"
	plain := pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})
	plain.Id = "plain"
	plain.DNS.Enabled = true
	plain.DNS.TargetDNS = "203.0.113.53"
	w.pinnedAnswer(doh, dns.BuildQuery("edge-chat.whatsapp.com", 1, dnsTypeA), "edge-chat.whatsapp.com")

	learnAliases(t, w.pinAliases, &config.Config{Sets: []*config.SetConfig{doh, plain}}, "")
	servers, names := f.seen()
	asked := map[string][]string{}
	for i, srv := range servers {
		asked[names[i]] = append(asked[names[i]], pinAliasServerKey(srv))
	}
	for _, name := range []string{"whatsapp.com", "edge-chat.whatsapp.com"} {
		if !slices.Equal(asked[name], []string{"https://dns.quad9.net/dns-query"}) {
			t.Errorf("%s was asked of %v, want only the DoH resolver of its set: another set's plain resolvers must not get it", name, asked[name])
		}
	}
	for _, want := range []string{"203.0.113.53:53", "https://8.8.8.8/dns-query", "https://dns.quad9.net/dns-query"} {
		if !slices.Contains(asked["www.instagram.com"], want) {
			t.Errorf("www.instagram.com was asked of %v, want %s among them", asked["www.instagram.com"], want)
		}
	}
}

func TestPinAliasesAskPublicResolversForASetWhoseDoHResolverIsOnTheLAN(t *testing.T) {
	hostLooksUpAt(t)
	set := pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})
	set.DNS.Enabled = true
	set.DNS.DoHURL = "https://192.168.77.5/dns-query"
	a := newPinAliases(func(_ context.Context, srv dns.Server, q []byte) ([]byte, error) {
		if srv.DoHURL == "https://192.168.77.5/dns-query" {
			return aliasReply(t, q, 60), nil
		}
		return aliasReply(t, q, 60, metaAlias), nil
	})
	defer a.stop()

	learnAliases(t, a, &config.Config{Sets: []*config.SetConfig{set}}, metaAlias)
}

func TestPinAliasesSkipABlockSetsResolver(t *testing.T) {
	hostLooksUpAt(t)
	block := pinnedSet(map[string][]string{"blocked.example": {"192.0.2.1"}})
	block.Id = "block"
	block.Routing.Enabled = true
	block.Routing.Mode = config.RoutingModeBlock
	block.DNS.Enabled = true
	block.DNS.TargetDNS = "203.0.113.99"
	cfg := &config.Config{Sets: []*config.SetConfig{block, pinnedSet(map[string][]string{"www.instagram.com": {"57.144.248.34"}})}}
	for _, srv := range pinAliasServers(cfg) {
		if srv.UDP.Equal(net.ParseIP("203.0.113.99")) {
			t.Fatal("asked a block set's resolver about another set's pins: b4 never sends that set's queries there, and its aliases would answer from the other set's pins")
		}
	}
}

func TestPinAliasesStopRetryingQuicklyWhenNoReplyCanEverCount(t *testing.T) {
	hostLooksUpAt(t)
	set := pinnedSet(map[string][]string{"rutracker.org": {"104.21.32.39"}})
	set.DNS.Enabled = true
	set.DNS.TargetDNS = "192.168.77.2"
	cfg := &config.Config{Sets: []*config.SetConfig{set}}
	retest := cfg.System.IPHealth.RetestInterval()
	var up atomic.Bool
	a := newPinAliases(func(_ context.Context, srv dns.Server, q []byte) ([]byte, error) {
		if pinAliasServerKey(srv) != "192.168.77.2:53" && !up.Load() {
			return nil, context.DeadlineExceeded
		}
		return aliasReply(t, q, 60), nil
	})
	defer a.stop()

	learnAliases(t, a, cfg, "")
	if !a.due(retest) {
		t.Fatal("a round nobody answered must retry on the next tick, the uplink may come up after b4")
	}
	for tick := 0; tick < 40 && a.due(retest); tick++ {
		learnAliases(t, a, cfg, "")
	}
	if a.due(retest) {
		t.Fatal("with the public resolvers unreachable and a LAN forwarder that shows no alias, every 30 s tick starts another round for as long as b4 runs")
	}

	up.Store(true)
	learnAliases(t, a, cfg, "")
	up.Store(false)
	learnAliases(t, a, cfg, "")
	if !a.due(retest) {
		t.Fatal("an outage after an answered round must get the quick retries again")
	}
}

func sharedAliasAnswer(t *testing.T, w *Worker, set *config.SetConfig) string {
	t.Helper()
	pinned := w.pinnedAnswer(set, dns.BuildQuery(metaAlias, 7, dnsTypeA), metaAlias)
	if pinned == nil {
		return "passed through"
	}
	return fmt.Sprint(dns.ParseResponseIPs(pinned))
}

func TestASharedAliasAnswersFromThePinsOfEveryNameBehindIt(t *testing.T) {
	const api, i = "57.144.248.34", "157.240.0.174"
	w, _ := aliasWorker(t, map[string][]string{"api.instagram.com": {metaAlias}, "i.instagram.com": {metaAlias}})
	w.ipHealth = healWorker(t, api).ipHealth
	set := pinnedSet(map[string][]string{"api.instagram.com": {api}, "i.instagram.com": {i}})
	learnAliases(t, w.pinAliases, &config.Config{Sets: []*config.SetConfig{set}}, metaAlias)

	if got := sharedAliasAnswer(t, w, set); got != "["+api+" "+i+"]" {
		t.Errorf("alias -> %s, want the pins of both names behind it", got)
	}
	set.TCP.IPBlockDetect.Enabled = true
	set.TCP.IPBlockDetect.SynDetect = true
	if got := sharedAliasAnswer(t, w, set); got != "["+i+"]" {
		t.Errorf("api's pin marked unreachable: alias -> %s, want i's pin instead of the resolver's address", got)
	}
	set.TCP.IPBlockDetect.Enabled = false
	w.pinHealth = newPinHealth(func(context.Context, string, int) pinVerdict { return pinUnknown })
	t.Cleanup(w.pinHealth.stop)
	w.pinHealth.record([]string{api, i}, []pinVerdict{pinDead, pinAlive})
	if got := sharedAliasAnswer(t, w, set); got != "["+i+"]" {
		t.Errorf("api's pin dead: alias -> %s, want i's live pin", got)
	}
}

func TestASharedAliasAnswersEachAddressOnceInTheAskedFamily(t *testing.T) {
	const api, i, both, v6 = "57.144.248.34", "157.240.0.174", "157.240.0.1", "2a03:2880:f12d:83:face:b00c:0:25de"
	for _, c := range []struct {
		api, i []string
		want   string
	}{
		{[]string{both, api}, []string{i, both}, "[" + both + " " + api + " " + i + "]"},
		{[]string{"::ffff:" + both, api}, []string{both}, "[" + both + " " + api + "]"},
		{[]string{v6}, []string{i}, "[" + i + "]"},
	} {
		w, _ := aliasWorker(t, map[string][]string{"api.instagram.com": {metaAlias}, "i.instagram.com": {metaAlias}})
		set := pinnedSet(map[string][]string{"api.instagram.com": c.api, "i.instagram.com": c.i})
		learnAliases(t, w.pinAliases, &config.Config{Sets: []*config.SetConfig{set}}, metaAlias)
		if got := sharedAliasAnswer(t, w, set); got != c.want {
			t.Errorf("api=%v i=%v: alias -> %s, want %s", c.api, c.i, got, c.want)
		}
	}
}

func TestPinAliasesKeepAtMostMaxNamesPerAlias(t *testing.T) {
	a := newPinAliases(nil)
	t.Cleanup(a.stop)
	a.keys = []string{"facebook.com"}
	now := time.Now()
	for i := range pinAliasMaxNames + 100 {
		a.learn("x"+strconv.Itoa(i)+".facebook.com", dns.Alias{Name: "star-mini.c10r.facebook.com", TTL: 86400}, now)
	}
	if n := len(a.targets["star-mini.c10r.facebook.com"]); n != pinAliasMaxNames {
		t.Fatalf("names = %d, want %d: subdomains devices ask for under a wildcard CNAME must not grow an alias without bound", n, pinAliasMaxNames)
	}
	a.learn("facebook.com", dns.Alias{Name: "star-mini.c10r.facebook.com", TTL: 86400}, now)
	if _, ok := a.targets["star-mini.c10r.facebook.com"]["facebook.com"]; !ok {
		t.Fatal("a pinned name stopped being learned once devices filled its alias")
	}
}

func TestPinAliasesAskTheNamesAfterANameEveryResolverDrops(t *testing.T) {
	hostLooksUpAt(t)
	a := newPinAliases(func(_ context.Context, _ dns.Server, q []byte) ([]byte, error) {
		if name, _ := dns.ParseQueryDomain(q); name == "a.example.com" {
			return nil, errors.New("i/o timeout")
		}
		return aliasReply(t, q, 3600, "b-edge.cdn.example.net"), nil
	})
	defer a.stop()
	cfg := &config.Config{Sets: []*config.SetConfig{pinnedSet(map[string][]string{"a.example.com": {"192.0.2.1"}, "b.example.com": {"192.0.2.2"}})}}
	learnAliases(t, a, cfg, "")
	learnAliases(t, a, cfg, "b-edge.cdn.example.net")
}

func TestPinAliasesKeepAFailureAtOneResolverWhenAnotherAnswersTheName(t *testing.T) {
	hostLooksUpAt(t)
	doh := pinnedSet(map[string][]string{"b.example.com": {"192.0.2.2"}})
	doh.DNS.Enabled = true
	doh.DNS.DoHURL = "https://dns.quad9.net/dns-query"
	plain := pinnedSet(map[string][]string{"a1.example.com": {"192.0.2.1"}, "a2.example.com": {"192.0.2.1"}})
	plain.Id = "plain"
	a := newPinAliases(func(_ context.Context, srv dns.Server, q []byte) ([]byte, error) {
		name, _ := dns.ParseQueryDomain(q)
		if srv.DoHURL == "https://dns.quad9.net/dns-query" && name != "b.example.com" {
			return nil, errors.New("i/o timeout")
		}
		return aliasReply(t, q, 3600, name+"-edge.cdn.example.net"), nil
	})
	defer a.stop()
	cfg := &config.Config{Sets: []*config.SetConfig{doh, plain}}
	learnAliases(t, a, cfg, "")
	learnAliases(t, a, cfg, "")
	learnAliases(t, a, cfg, "b.example.com-edge.cdn.example.net")
}

func TestPinAliasesOrderARoundQueuedDuringAnotherByThatRoundsFailures(t *testing.T) {
	hostLooksUpAt(t)
	set := pinnedSet(map[string][]string{"a.example.com": {"192.0.2.1"}, "b.example.com": {"192.0.2.2"}})
	set.DNS.Enabled = true
	set.DNS.DoHURL = "https://dns.quad9.net/dns-query"
	cfg := &config.Config{Sets: []*config.SetConfig{set}}
	asked := make(chan string, 8)
	release := make(chan struct{})
	a := newPinAliases(func(ctx context.Context, _ dns.Server, q []byte) ([]byte, error) {
		name, _ := dns.ParseQueryDomain(q)
		asked <- name
		if name == "a.example.com" {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return nil, errors.New("i/o timeout")
		}
		return aliasReply(t, q, 3600, "b-edge.cdn.example.net"), nil
	})
	defer a.stop()

	a.check(cfg)
	<-asked
	a.check(cfg)
	close(release)
	if !waitFor(t, func() bool { return a.due(0) }) {
		t.Fatal("the rounds never finished")
	}
	if len(a.pinsFor("b-edge.cdn.example.net")) == 0 {
		t.Fatal("a round queued while another ran asked first the name that round had just seen fail, so b.example.com was asked in neither")
	}
}

func TestPinAliasesRetryANameOneResolverLostOnceBeforeTheNamesThatKeepFailing(t *testing.T) {
	hostLooksUpAt(t)
	pins := map[string][]string{"key.example.com": {"192.0.2.1"}}
	for _, name := range []string{"s1.example.com", "s2.example.com", "s3.example.com"} {
		pins[name] = []string{"192.0.2.2"}
	}
	var mu sync.Mutex
	round, lost := 0, ""
	answered := map[int][]string{}
	a := newPinAliases(func(_ context.Context, srv dns.Server, q []byte) ([]byte, error) {
		if name, _ := dns.ParseQueryDomain(q); name != "key.example.com" {
			return nil, errors.New("i/o timeout")
		}
		mu.Lock()
		defer mu.Unlock()
		if round == 8 && lost == "" {
			lost = pinAliasServerKey(srv)
			return nil, errors.New("i/o timeout")
		}
		answered[round] = append(answered[round], pinAliasServerKey(srv))
		return aliasReply(t, q, 3600, "key-edge.cdn.example.net"), nil
	})
	defer a.stop()
	cfg := &config.Config{Sets: []*config.SetConfig{pinnedSet(pins)}}
	for r := 1; r <= 9; r++ {
		mu.Lock()
		round = r
		mu.Unlock()
		learnAliases(t, a, cfg, "")
	}

	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(answered[9], lost) {
		t.Fatalf("%s lost key.example.com once in round 8 and did not ask it again in round 9, behind the names that keep failing there", lost)
	}
}
