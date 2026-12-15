package nfq

import (
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/dns"
	"github.com/daniellavrushin/b4/iphealth"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/sock"
	"github.com/florianl/go-nfqueue"
)

func newEscalateWorker() *Worker {
	w := &Worker{
		destState: newDestState(),
		goodIPs:   iphealth.NewKnownGood(),
		hostHints: newHostHintCache(),
		ipHealth:  iphealth.NewTracker(nil),
	}
	cfg := config.NewConfig()
	w.cfg.Store(&cfg)
	return w
}

func escalatePair(t *testing.T) (*config.Config, *config.SetConfig, *config.SetConfig) {
	t.Helper()
	primary := config.NewSetConfig()
	primary.Id = "primary"
	primary.Name = "primary"
	primary.Enabled = true
	primary.Escalate.To = "backup"

	backup := config.NewSetConfig()
	backup.Id = "backup"
	backup.Name = "backup"
	backup.Enabled = true

	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{&primary, &backup}
	return &cfg, &primary, &backup
}

func TestTryEscalate_SwitchesToTheBackupSet(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, backup := escalatePair(t)

	next := w.tryEscalate(cfg, primary, "ntc.party", "", net.ParseIP("1.2.3.4"), escalateReasonDNS, 0, 0)
	if next == nil || next.Id != backup.Id {
		t.Fatalf("expected escalation to %q, got %v", backup.Id, next)
	}
	if got := w.destState.GetEscalationReason("ntc.party"); got != escalateReasonDNS {
		t.Fatalf("reason not recorded, got %q", got)
	}
}

func TestTryEscalate_SkipsDisabledTarget(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, backup := escalatePair(t)
	backup.Enabled = false

	if next := w.tryEscalate(cfg, primary, "ntc.party", "", nil, escalateReasonDNS, 0, 0); next != nil {
		t.Fatalf("a disabled backup must not be escalated to, got %q", next.Name)
	}
	if _, _, ok := w.destState.GetEscalation("ntc.party"); ok {
		t.Fatal("no escalation state should be stored for a disabled backup")
	}
}

func TestEscalatedSetFor_ClearsWhenTargetDisappears(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, _ := escalatePair(t)
	w.tryEscalate(cfg, primary, "ntc.party", "", nil, escalateReasonDNS, 0, 0)

	cfg.Sets = cfg.Sets[:1]
	if got := w.escalatedSetFor(cfg, nil, "ntc.party", ""); got != nil {
		t.Fatalf("expected no set once the target is gone, got %q", got.Name)
	}
	if _, _, ok := w.destState.GetEscalation("ntc.party"); ok {
		t.Fatal("a dangling escalation must be dropped on lookup")
	}
}

func TestEscalatedSetFor_HonoursSourceDeviceFilter(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, backup := escalatePair(t)
	backup.Targets.SourceDevices = []string{"AA:BB:CC:DD:EE:FF"}
	w.tryEscalate(cfg, primary, "ntc.party", "AA:BB:CC:DD:EE:FF", nil, escalateReasonDNS, 0, 0)

	if got := w.escalatedSetFor(cfg, nil, "ntc.party", "11:22:33:44:55:66"); got != nil {
		t.Fatalf("a device outside the backup's filter must not be escalated, got %q", got.Name)
	}
	if got := w.escalatedSetFor(cfg, nil, "ntc.party", "AA:BB:CC:DD:EE:FF"); got == nil {
		t.Fatal("the device the backup targets must be escalated")
	}
}

func TestTryEscalate_SkipsBackupThatDoesNotTargetTheDevice(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, backup := escalatePair(t)
	backup.Targets.SourceDevices = []string{"AA:BB:CC:DD:EE:FF"}

	if next := w.tryEscalate(cfg, primary, "ntc.party", "11:22:33:44:55:66", nil, escalateReasonDNS, 0, 0); next != nil {
		t.Fatalf("a backup that does not target the device must not take over, got %q", next.Name)
	}
	if _, _, ok := w.destState.GetEscalation("ntc.party"); ok {
		t.Fatal("no escalation state should be stored when the backup cannot serve the device")
	}
}

func TestTryEscalate_ExcludeFilterStillCoversUnknownDevices(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, backup := escalatePair(t)
	backup.Targets.SourceDevices = []string{"AA:BB:CC:DD:EE:FF"}
	backup.Targets.SourceDevicesExclude = true

	if next := w.tryEscalate(cfg, primary, "ntc.party", "", nil, escalateReasonDNS, 0, 0); next == nil {
		t.Fatal("a backup that excludes one device must still serve the rest")
	}
}

func TestASetInBlockModeEscalatesOnlyWithItsRoutingOff(t *testing.T) {
	for _, routing := range []bool{false, true} {
		t.Run(fmt.Sprintf("routing enabled=%v", routing), func(t *testing.T) {
			w := newEscalateWorker()
			cfg, primary, backup := escalatePair(t)
			primary.Routing.Mode = config.RoutingModeBlock
			primary.Routing.Enabled = routing

			next := w.tryEscalate(cfg, primary, "ntc.party", "", nil, escalateReasonStall, 0, 0)
			if routing && next != nil {
				t.Fatalf("a block set escalated to %q", next.Name)
			}
			if !routing && (next == nil || next.Id != backup.Id) {
				t.Fatalf("a set in block mode with its routing off escalated to %v, want %q like any other set", next, backup.Id)
			}
			if _, _, ok := w.destState.GetEscalation("ntc.party"); !ok {
				w.destState.SetEscalation("ntc.party", backup.Id, escalateReasonStall, time.Hour)
			}
			got := w.escalatedSetFor(cfg, primary, "ntc.party", "")
			if routing && got != nil {
				t.Fatalf("an escalation replaced the block set with %q", got.Name)
			}
			if !routing && (got == nil || got.Id != backup.Id) {
				t.Fatalf("the escalation for a set in block mode with its routing off gave %v, want %q", got, backup.Id)
			}
		})
	}
}

func TestABlockSetNeverEscalates(t *testing.T) {
	idx := scopeIfaces(t)
	const domain = "www.example.com"
	for _, c := range []struct {
		name   string
		blocks int
		run    func(r *learnRig)
	}{
		{"retransmitted ClientHellos", 4, func(r *learnRig) {
			for range 4 {
				r.hello(domain, 13101)
			}
		}},
		{"a DNS failure", 0, func(r *learnRig) {
			r.set("block").Escalate.DNSThreshold = 1
			r.answer(dns.BuildBlockResponse(dns.BuildQuery(domain, 0x9d1, dnsTypeA)), 40901)
		}},
		{"a SYN to a dead address", 0, func(r *learnRig) {
			markDead(r.t, r.w, quicServer.String())
			r.resolvesTo(domain, 0x9d2, 40902)
			r.syn(13102)
		}},
	} {
		for _, scoped := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/scoped=%v", c.name, scoped), func(t *testing.T) {
				thisHost(t, scopeRouter)
				routeByClient(t, map[string]uint32{scopeLAN: idx["br0"], scopeGuest: idx["br-guest"]})
				r := newLearnRig(t, learnClient{name: "br-guest", ip: scopeGuest, in: idx["br-guest"]})
				block := r.set("block")
				block.Escalate.To = "spare"
				if !scoped {
					block.Routing.SourceInterfaces = nil
				}
				r.w.matcher.Store(buildMatcher(r.w.getConfig()))
				lines := connectionLines(t)
				c.run(r)
				holdsDone(t, r.w)
				if id, _, ok := r.w.destState.GetEscalation(domain); ok {
					t.Fatalf("the block set recorded an escalation of %s to %s", domain, id)
				}
				route, dscp := r.route.snapshot(), r.dscp.list()
				routed := len(dscp) != 0
				for written := range route {
					routed = routed || strings.HasSuffix(written, " spare")
				}
				if routed {
					t.Fatalf("the block set's escalation wrote the escalation target's kernel sets: routing %v, DSCP %+v", route, dscp)
				}
				blocks := 0
				for _, l := range drainLines(lines) {
					if strings.Contains(l, "escalate->") {
						t.Fatalf("a connection of the block set was logged as escalated: %s", l)
					}
					if strings.HasSuffix(l, ",block") {
						blocks++
					}
				}
				if blocks != c.blocks {
					t.Fatalf("%d connections logged as blocked, want %d", blocks, c.blocks)
				}
			})
		}
	}
}

func TestEscalateOnStall_UsesEscalateThresholdNotIPBlockDetect(t *testing.T) {
	set := config.NewSetConfig()
	set.Escalate.To = "backup"
	set.Escalate.StallThreshold = 5
	set.TCP.IPBlockDetect.RetransmitThreshold = 2

	now := time.Now()
	if escalateOnStall(&set.Escalate, 2, now) {
		t.Fatal("2 retransmits must not trip a stall threshold of 5")
	}
	if !escalateOnStall(&set.Escalate, 5, now) {
		t.Fatal("5 retransmits must trip a stall threshold of 5")
	}
}

func TestEscalateOnStall_TimeoutPathNeedsMoreThanOneHello(t *testing.T) {
	set := config.NewSetConfig()
	set.Escalate.To = "backup"
	set.Escalate.StallTimeoutMs = 10

	stale := time.Now().Add(-time.Second)
	if escalateOnStall(&set.Escalate, 1, stale) {
		t.Fatal("a single ClientHello must never trip the timeout path")
	}
	if !escalateOnStall(&set.Escalate, 2, stale) {
		t.Fatal("a retransmit older than the timeout must trip")
	}
}

func TestEscalateOnStall_InactiveSetNeverTrips(t *testing.T) {
	set := config.NewSetConfig()
	if escalateOnStall(&set.Escalate, 100, time.Now().Add(-time.Hour)) {
		t.Fatal("a set with no escalate target must never trip")
	}
}

func TestHostAddresses_IncludesKnownGoodIPs(t *testing.T) {
	w := newEscalateWorker()
	w.goodIPs.Remember("ntc.party", net.ParseIP("130.255.77.28"))

	ips := w.hostAddresses("ntc.party", net.ParseIP("1.2.3.4"))
	if len(ips) != 2 {
		t.Fatalf("expected the destination plus the known-good address, got %v", ips)
	}
	if !ips[0].Equal(net.ParseIP("1.2.3.4")) {
		t.Fatalf("the destination must come first, got %v", ips[0])
	}
}

func TestHostAddresses_DoesNotDuplicateTheDestination(t *testing.T) {
	w := newEscalateWorker()
	w.goodIPs.Remember("ntc.party", net.ParseIP("1.2.3.4"))

	if ips := w.hostAddresses("ntc.party", net.ParseIP("1.2.3.4")); len(ips) != 1 {
		t.Fatalf("expected one address, got %v", ips)
	}
}

func TestRegisterEscalatedRoute_SkipsDomainOnlySets(t *testing.T) {
	prevSync, prevAsync := RoutingHandleDNSFunc, RoutingHandleDNSAsyncFunc
	defer func() {
		RoutingHandleDNSFunc, RoutingHandleDNSAsyncFunc = prevSync, prevAsync
	}()

	calls := 0
	RoutingHandleDNSAsyncFunc = func(*config.Config, *config.SetConfig, []net.IP) { calls++ }
	RoutingHandleDNSFunc = nil

	set := config.NewSetConfig()
	set.Enabled = true
	set.Routing.Enabled = true
	set.Targets.DomainOnly = true

	registerEscalatedRoute(&config.Config{}, &set, []net.IP{net.ParseIP("1.2.3.4")})
	if calls != 0 {
		t.Fatalf("a domain-only set carries no ipset to fill, got %d calls", calls)
	}
}

func TestShouldRefreshRoute_ThrottlesRepeatHits(t *testing.T) {
	b := newDestState()
	b.SetEscalation("ntc.party", "backup", escalateReasonDNS, 0)

	if !b.ShouldRefreshRoute("ntc.party", time.Minute) {
		t.Fatal("the first hit must register the route")
	}
	if b.ShouldRefreshRoute("ntc.party", time.Minute) {
		t.Fatal("a second hit inside the interval must not re-register")
	}
	if !b.ShouldRefreshRoute("ntc.party", time.Nanosecond) {
		t.Fatal("a hit past the interval must re-register")
	}
}

func TestShouldRefreshRoute_IgnoresUnknownHost(t *testing.T) {
	b := newDestState()
	if b.ShouldRefreshRoute("ntc.party", time.Minute) {
		t.Fatal("a host with no escalation has no route to refresh")
	}
}

func TestShouldLogHopCap_ThrottlesPerHost(t *testing.T) {
	b := newDestState()
	b.SetEscalation("ntc.party", "backup", escalateReasonStall, 0)

	if !b.ShouldLogHopCap("ntc.party") {
		t.Fatal("the first hop-cap report must be logged")
	}
	if b.ShouldLogHopCap("ntc.party") {
		t.Fatal("repeat reports inside the interval must stay quiet")
	}
}

func TestPruneEscalations_DropsOnlyInvalidTargets(t *testing.T) {
	b := newDestState()
	b.SetEscalation("keep.example", "live", escalateReasonRST, 0)
	b.SetEscalation("drop.example", "gone", escalateReasonRST, 0)

	b.PruneEscalations(func(setId, _ string) bool { return setId == "live" })

	if _, _, ok := b.GetEscalation("keep.example"); !ok {
		t.Fatal("an escalation pointing at a live set must survive a config reload")
	}
	if _, _, ok := b.GetEscalation("drop.example"); ok {
		t.Fatal("an escalation pointing at a vanished set must be pruned")
	}
}

func TestRecordDNSFailure_TripsAtThreshold(t *testing.T) {
	b := newDestState()
	if b.RecordDNSFailure("ntc.party", 2, time.Minute) {
		t.Fatal("the first failure must not trip a threshold of 2")
	}
	if !b.RecordDNSFailure("ntc.party", 2, time.Minute) {
		t.Fatal("the second failure must trip a threshold of 2")
	}
}

func TestRecordDNSFailure_ThresholdOfOneTripsImmediately(t *testing.T) {
	b := newDestState()
	if !b.RecordDNSFailure("ntc.party", 1, time.Minute) {
		t.Fatal("a threshold of 1 must trip on the first failure")
	}
}

func TestRecordDNSFailure_ClearedBySuccess(t *testing.T) {
	b := newDestState()
	b.RecordDNSFailure("ntc.party", 2, time.Minute)
	b.ClearDNSFailures("ntc.party")
	if b.RecordDNSFailure("ntc.party", 2, time.Minute) {
		t.Fatal("a good answer must reset the counter")
	}
}

func TestDNSAnswerFailed(t *testing.T) {
	aQuery := dns.BuildQuery("ntc.party", 1, 1)
	aaaaQuery := dns.BuildQuery("ntc.party", 1, 28)

	cases := []struct {
		name string
		resp []byte
		want bool
	}{
		{"empty response", nil, true},
		{"nxdomain", dns.BuildBlockResponse(aQuery), true},
		{"servfail", dns.BuildServfailResponse(aQuery), true},
		{"answered A", dns.BuildAnswerFromIPs(aQuery, 60, []net.IP{net.ParseIP("1.2.3.4")}), false},
		{"answered AAAA", dns.BuildAnswerFromIPs(aaaaQuery, 60, []net.IP{net.ParseIP("2001:db8::1")}), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := dnsAnswerFailed(tc.resp); got != tc.want {
				t.Fatalf("dnsAnswerFailed = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDNSAnswerFailed_EmptyNoErrorOnlyCountsForA(t *testing.T) {
	empty := func(qtype uint16) []byte {
		resp := dns.BuildBlockResponse(dns.BuildQuery("ntc.party", 1, qtype))
		resp[3] &= 0xF0
		return resp
	}

	if !dnsAnswerFailed(empty(1)) {
		t.Fatal("an A answer with no addresses is a failure")
	}
	if dnsAnswerFailed(empty(28)) {
		t.Fatal("an empty AAAA answer is normal for IPv4-only hosts and must not count")
	}
}

func TestDNSAnswerFailed_IgnoresOtherQuestionTypes(t *testing.T) {
	https := dns.BuildBlockResponse(dns.BuildQuery("ntc.party", 1, 65))
	if dnsAnswerFailed(https) {
		t.Fatal("escalation must only judge A and AAAA questions")
	}
}

func TestNoteDNSOutcome_EscalatesAfterThreshold(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, backup := escalatePair(t)
	primary.Escalate.DNSThreshold = 2

	nx := dns.BuildBlockResponse(dns.BuildQuery("ntc.party", 1, 1))

	if next := w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, nx); next != nil {
		t.Fatal("the first NXDOMAIN must not escalate at a threshold of 2")
	}
	next := w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, nx)
	if next == nil || next.Id != backup.Id {
		t.Fatalf("the second NXDOMAIN must escalate to the backup, got %v", next)
	}
}

func TestNoteDNSOutcome_GoodAnswerResetsTheCounter(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, _ := escalatePair(t)
	primary.Escalate.DNSThreshold = 2

	query := dns.BuildQuery("ntc.party", 1, 1)
	nx := dns.BuildBlockResponse(query)
	good := dns.BuildAnswerFromIPs(query, 60, []net.IP{net.ParseIP("1.2.3.4")})

	w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, nx)
	w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, good)
	if next := w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, nx); next != nil {
		t.Fatal("a good answer in between must reset the failure run")
	}
}

func TestNoteDNSOutcome_GoodAAAADoesNotClearAFailures(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, backup := escalatePair(t)
	primary.Escalate.DNSThreshold = 2

	emptyA := dns.BuildBlockResponse(dns.BuildQuery("ntc.party", 1, dnsTypeA))
	emptyA[3] &= 0xF0
	goodAAAA := dns.BuildAnswerFromIPs(dns.BuildQuery("ntc.party", 1, dnsTypeAAAA), 60,
		[]net.IP{net.ParseIP("2a02:e00:ffec:4b8::1")})

	w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, emptyA)
	w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeAAAA, goodAAAA)
	next := w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, emptyA)

	if next == nil || next.Id != backup.Id {
		t.Fatal("an IPv6-only host answers AAAA fine; that must not wipe the A-record failure run a dual-stack client produces")
	}
}

func TestNoteDNSOutcome_OtherQuestionTypesAreNeutral(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, backup := escalatePair(t)
	primary.Escalate.DNSThreshold = 2

	emptyA := dns.BuildBlockResponse(dns.BuildQuery("ntc.party", 1, dnsTypeA))
	emptyA[3] &= 0xF0
	https := dns.BuildBlockResponse(dns.BuildQuery("ntc.party", 1, 65))
	https[3] &= 0xF0

	w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, emptyA)
	if next := w.noteDNSOutcome(cfg, primary, "ntc.party", "", 65, https); next != nil {
		t.Fatal("an HTTPS/SVCB answer must not count as a failure of its own")
	}
	if next := w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, emptyA); next == nil || next.Id != backup.Id {
		t.Fatal("an HTTPS/SVCB answer in between must not clear the A-record failure run either")
	}
}

func TestNoteDNSOutcome_GoodAnswerClearsItsOwnFamily(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, _ := escalatePair(t)
	primary.Escalate.DNSThreshold = 2

	query := dns.BuildQuery("ntc.party", 1, dnsTypeA)
	nx := dns.BuildBlockResponse(query)
	good := dns.BuildAnswerFromIPs(query, 60, []net.IP{net.ParseIP("1.2.3.4")})

	w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, nx)
	w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, good)
	if next := w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, nx); next != nil {
		t.Fatal("a good A answer must reset the A-record failure run")
	}
}

func TestNoteDNSOutcome_UpstreamErrorOnANonAddressQueryIsIgnored(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, _ := escalatePair(t)
	primary.Escalate.DNSThreshold = 2

	// an upstream outage fails every query type; only address lookups may count
	for i := 0; i < 6; i++ {
		if next := w.noteDNSOutcome(cfg, primary, "ntc.party", "", 65, nil); next != nil {
			t.Fatal("a failed HTTPS/SVCB lookup must never escalate on its own")
		}
	}
	if next := w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, nil); next != nil {
		t.Fatal("failed HTTPS/SVCB lookups must not have been counted into the A-record run")
	}
}

func TestNoteDNSOutcome_UpstreamErrorOnAnAddressQueryCounts(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, backup := escalatePair(t)
	primary.Escalate.DNSThreshold = 2

	if next := w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, nil); next != nil {
		t.Fatal("the first upstream error must not trip a threshold of 2")
	}
	next := w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, nil)
	if next == nil || next.Id != backup.Id {
		t.Fatalf("a second failed A lookup must escalate, got %v", next)
	}
}

func TestNoteDNSOutcome_UpstreamErrorKeepsFamiliesApart(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, _ := escalatePair(t)
	primary.Escalate.DNSThreshold = 2

	w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, nil)
	if next := w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeAAAA, nil); next != nil {
		t.Fatal("one failed A and one failed AAAA are one failure each, not two of either")
	}
}

func TestNoteDNSOutcome_ChainTerminatesAtTheHopCap(t *testing.T) {
	w := newEscalateWorker()
	cfg := config.NewConfig()

	// a long chain with a threshold of 1 makes every level trip in one pass,
	// which is the shape that drives the inline resolve into recursion
	const links = MaxEscalationHops + 5
	sets := make([]*config.SetConfig, links)
	for i := range sets {
		s := config.NewSetConfig()
		s.Id = fmt.Sprintf("set-%d", i)
		s.Name = s.Id
		s.Enabled = true
		s.Escalate.DNSThreshold = 1
		if i+1 < links {
			s.Escalate.To = fmt.Sprintf("set-%d", i+1)
		}
		sets[i] = &s
		cfg.Sets = append(cfg.Sets, &s)
	}

	hops := 0
	set := sets[0]
	for i := 0; i < links*2; i++ {
		next := w.noteDNSOutcome(&cfg, set, "ntc.party", "", dnsTypeA, nil)
		if next == nil {
			break
		}
		hops++
		set = next
	}

	if hops == 0 {
		t.Fatal("the chain should have escalated at least once")
	}
	if hops > MaxEscalationHops {
		t.Fatalf("the chain ran %d hops, past the cap of %d; an inline resolve would recurse that deep", hops, MaxEscalationHops)
	}
}

func TestDNSQueryType_FallsBackToTheResponse(t *testing.T) {
	resp := dns.BuildBlockResponse(dns.BuildQuery("ntc.party", 1, dnsTypeAAAA))
	if got := dnsQueryType(nil, resp); got != dnsTypeAAAA {
		t.Fatalf("expected the question type to be read off the response, got %d", got)
	}
	query := dns.BuildQuery("ntc.party", 1, dnsTypeA)
	if got := dnsQueryType(query, resp); got != dnsTypeA {
		t.Fatalf("the query must win when it is readable, got %d", got)
	}
	if got := dnsQueryType(nil, nil); got != 0 {
		t.Fatalf("expected 0 when nothing is readable, got %d", got)
	}
}

func TestClassifyDNSAnswer(t *testing.T) {
	aQuery := dns.BuildQuery("ntc.party", 1, dnsTypeA)
	emptyAAAA := dns.BuildBlockResponse(dns.BuildQuery("ntc.party", 1, dnsTypeAAAA))
	emptyAAAA[3] &= 0xF0

	cases := []struct {
		name string
		resp []byte
		want dnsVerdict
	}{
		{"no response at all", nil, dnsVerdictFailed},
		{"nxdomain", dns.BuildBlockResponse(aQuery), dnsVerdictFailed},
		{"servfail", dns.BuildServfailResponse(aQuery), dnsVerdictFailed},
		{"answered A", dns.BuildAnswerFromIPs(aQuery, 60, []net.IP{net.ParseIP("1.2.3.4")}), dnsVerdictGood},
		{"empty AAAA", emptyAAAA, dnsVerdictGood},
		{"HTTPS question", dns.BuildBlockResponse(dns.BuildQuery("ntc.party", 1, 65)), dnsVerdictIgnore},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyDNSAnswer(tc.resp); got != tc.want {
				t.Fatalf("classifyDNSAnswer = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNoteDNSOutcome_IgnoresSetsWithoutATarget(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, _ := escalatePair(t)
	primary.Escalate.To = ""

	nx := dns.BuildBlockResponse(dns.BuildQuery("ntc.party", 1, 1))
	for i := 0; i < 5; i++ {
		if next := w.noteDNSOutcome(cfg, primary, "ntc.party", "", dnsTypeA, nx); next != nil {
			t.Fatal("a set with no escalate target must never escalate")
		}
	}
}

func TestSynTrackingEnabled(t *testing.T) {
	plain := config.NewSetConfig()
	if synTrackingEnabled(&plain) {
		t.Fatal("a plain set needs no SYN health tracking")
	}

	escalating := config.NewSetConfig()
	escalating.Escalate.To = "backup"
	if !synTrackingEnabled(&escalating) {
		t.Fatal("an escalating set must track SYN health even with IP block detect off")
	}

	detecting := config.NewSetConfig()
	detecting.TCP.IPBlockDetect.Enabled = true
	detecting.TCP.IPBlockDetect.SynDetect = true
	if !synTrackingEnabled(&detecting) {
		t.Fatal("IP block detect with SYN detect must still track")
	}
}

func TestRouteRefreshInterval_HalvesTheIPSetTTL(t *testing.T) {
	set := config.NewSetConfig()
	set.Routing.IPTTLSeconds = 600
	if got := routeRefreshInterval(&set); got != 300*time.Second {
		t.Fatalf("expected half the ipset TTL, got %s", got)
	}

	set.Routing.IPTTLSeconds = 10
	if got := routeRefreshInterval(&set); got != 30*time.Second {
		t.Fatalf("a short TTL must still be floored at 30s, got %s", got)
	}
}

func TestFallbackAnswerLeavesTheDNSFailureCountAlone(t *testing.T) {
	w := newEscalateWorker()
	cfg, primary, backup := escalatePair(t)
	primary.Escalate.DNSThreshold = 2

	srv := &dnsTCPServer{worker: w}

	query := dns.BuildQuery("ntc.party", 1, 1)
	nx := dns.BuildBlockResponse(query)
	good := dns.BuildAnswerFromIPs(query, 60, []net.IP{net.ParseIP("1.2.3.4")})

	if next := srv.escalationTarget(cfg, primary, "ntc.party", "", dnsTypeA, good, true); next != nil {
		t.Fatal("an answer served from the fallback must not be judged at all")
	}

	if next := srv.escalationTarget(cfg, primary, "ntc.party", "", dnsTypeA, nx, false); next != nil {
		t.Fatal("the first NXDOMAIN must not escalate at a threshold of 2")
	}

	if next := srv.escalationTarget(cfg, primary, "ntc.party", "", dnsTypeA, good, true); next != nil {
		t.Fatal("a fallback answer must not escalate")
	}

	next := srv.escalationTarget(cfg, primary, "ntc.party", "", dnsTypeA, nx, false)
	if next == nil || next.Id != backup.Id {
		t.Fatalf("a fallback answer must not clear the count either, the second NXDOMAIN must still escalate, got %v", next)
	}
}

func TestSetChangesForgetAddressesCachedAsBlocked(t *testing.T) {
	ds := newDestState()
	ds.AddBlocked("203.0.113.7:443")
	cfg := config.NewConfig()
	cfg.Queue.IsDiscovery = true
	set := config.NewSetConfig()
	set.Id = "a"
	cfg.Sets = []*config.SetConfig{&set}

	w := &Worker{}
	w.cfg.Store(&cfg)
	w.matcher.Store(buildMatcher(&cfg))
	pool := &Pool{Workers: []*Worker{w}, state: &runtimeState{destState: ds}}

	pool.UpdateConfig(&cfg)
	if !ds.IsBlocked("203.0.113.7:443") {
		t.Fatal("a reload that leaves the sets alone keeps the cache")
	}

	changed := cfg.Clone()
	changed.Sets[0].Fragmentation.Strategy = "combo"
	pool.UpdateConfig(changed)
	if ds.IsBlocked("203.0.113.7:443") {
		t.Fatal("a new strategy can open an address the old one lost, so the cache must be tested again")
	}
}

func TestAHostEscalatedToASetThatTurnsToCallsOnlyLosesItsEscalation(t *testing.T) {
	ds := newDestState()
	ds.SetEscalation("ntc.party", "b", escalateReasonRST, 0)
	cfg := config.NewConfig()
	cfg.Queue.IsDiscovery = true
	from := config.NewSetConfig()
	from.Id = "a"
	from.Escalate.To = "b"
	to := config.NewSetConfig()
	to.Id = "b"
	cfg.Sets = []*config.SetConfig{&from, &to}

	w := &Worker{}
	w.cfg.Store(&cfg)
	w.matcher.Store(buildMatcher(&cfg))
	pool := &Pool{Workers: []*Worker{w}, state: &runtimeState{destState: ds}}

	tuned := cfg.Clone()
	tuned.Sets[1].Fragmentation.Strategy = "combo"
	pool.UpdateConfig(tuned)
	if _, _, ok := ds.GetEscalation("ntc.party"); !ok {
		t.Fatal("a new strategy on the target set keeps the hosts escalated to it")
	}

	calls := tuned.Clone()
	calls.Sets[1].UDP.FilterL7 = []string{config.UDPL7Discord}
	pool.UpdateConfig(calls)
	if _, _, ok := ds.GetEscalation("ntc.party"); ok {
		t.Fatal("a set that handles only calls acts on nothing but the calls it selects, so a host escalated to it must lose that escalation")
	}
}

func TestASiteMovedByFailedLookupsOrADeadAddressIsReleasedWhenTheBackupTurnsToBlocking(t *testing.T) {
	ds := newDestState()
	ds.SetEscalation("dns.example", "b", escalateReasonDNS, 0)
	ds.SetEscalation("dead.example", "b", escalateReasonDeadIP, 0)
	ds.SetEscalation("stall.example", "b", escalateReasonStall, 0)
	cfg := config.NewConfig()
	cfg.Queue.IsDiscovery = true
	from := config.NewSetConfig()
	from.Id = "a"
	from.Escalate.To = "b"
	to := config.NewSetConfig()
	to.Id = "b"
	cfg.Sets = []*config.SetConfig{&from, &to}

	w := &Worker{}
	w.cfg.Store(&cfg)
	w.matcher.Store(buildMatcher(&cfg))
	pool := &Pool{Workers: []*Worker{w}, state: &runtimeState{destState: ds}}

	renamed := cfg.Clone()
	renamed.Sets[1].Name = "renamed"
	pool.UpdateConfig(renamed)
	if n := len(ds.ListEscalations()); n != 3 {
		t.Fatalf("%d sites left after a save that keeps the backup out of block mode, want all 3", n)
	}

	blocking := cfg.Clone()
	blocking.Sets[1].Routing.Enabled, blocking.Sets[1].Routing.Mode = true, config.RoutingModeBlock
	pool.UpdateConfig(blocking)
	for _, host := range []string{"dns.example", "dead.example"} {
		if _, _, ok := ds.GetEscalation(host); ok {
			t.Errorf("%s stayed on a backup that turned to blocking, which can neither resolve a name nor reach an address", host)
		}
	}
	if _, _, ok := ds.GetEscalation("stall.example"); !ok {
		t.Error("a host moved by unanswered handshakes stays on a backup that turns to blocking")
	}
}

func TestAFailureSeenAfterTheBackupTurnsToBlockingLeavesTheSiteOnItsSet(t *testing.T) {
	const site = "www.youtube.com"
	client, router, dead := net.ParseIP(rigDevice).To4(), net.ParseIP(rigRouter).To4(), net.ParseIP(healDeadIP).To4()
	for _, c := range []struct {
		name  string
		asks  bool
		start func(t *testing.T, w *Worker, cfg *config.Config, set *config.SetConfig) (finish func())
	}{
		{"a redirected lookup", true, func(t *testing.T, w *Worker, cfg *config.Config, set *config.SetConfig) func() {
			done := make(chan struct{})
			go func() {
				defer close(done)
				w.resolveDNSRedirect(IPv4, set, cfg, dns.BuildQuery(site, 1, dnsTypeA), client, 40000, router, redirectServers(cfg, set), "", 0, false)
			}()
			return func() { <-done }
		}},
		{"a lookup over TCP", true, func(t *testing.T, w *Worker, _ *config.Config, _ *config.SetConfig) func() {
			answered := dscpTCPAsk(t, w, dns.BuildQuery(site, 2, dnsTypeA))
			return func() { dscpWithin(t, answered, "the client got no answer over TCP") }
		}},
		{"a dead address", false, func(_ *testing.T, w *Worker, cfg *config.Config, set *config.SetConfig) func() {
			return func() { w.tryEscalate(cfg, set, site, "", dead, escalateReasonDeadIP, 0, 0) }
		}},
	} {
		for _, saved := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, saved as blocking=%v", c.name, saved), func(t *testing.T) {
				resetDNSAnswerCache()
				t.Cleanup(resetDNSAnswerCache)
				captureSends(t)
				stubRouteHooks(t)
				cfg, primary, _ := passiveDNSPair(t, 1)
				w := dnsBlockWorker(t, cfg.Sets...)
				cfg = w.getConfig()
				w.goodIPs = iphealth.NewKnownGood()
				w.ipHealth = iphealth.NewTracker(func(string, uint16, int) bool { return false })
				t.Cleanup(w.ipHealth.Stop)
				pool := &Pool{Workers: []*Worker{w}, state: &runtimeState{destState: w.destState}}

				asked, release := make(chan struct{}, 4), make(chan struct{})
				primary.DNS.Enabled = true
				primary.DNS.DoHURL = dohServerReplying(t, w, func(query []byte) []byte {
					asked <- struct{}{}
					<-release
					return dns.BuildServfailResponse(query)
				})
				finish := c.start(t, w, cfg, primary)
				if c.asks {
					select {
					case <-asked:
					case <-time.After(5 * time.Second):
						close(release)
						t.Fatal("the lookup never reached the resolver")
					}
				}
				if saved {
					blocking := cfg.Clone()
					blocking.Queue.IsDiscovery = true
					blocking.Sets[1].Routing.Enabled, blocking.Sets[1].Routing.Mode = true, config.RoutingModeBlock
					pool.UpdateConfig(blocking)
				}
				close(release)
				finish()

				if _, _, moved := w.destState.GetEscalation(site); moved == saved {
					t.Fatalf("site moved to the backup: %v, want %v", moved, !saved)
				}
			})
		}
	}
}

func TestAHostEscalatedThroughARemovedLinkGoesBackToItsOwnSet(t *testing.T) {
	ds := newDestState()
	cfg := config.NewConfig()
	cfg.Queue.IsDiscovery = true
	from := config.NewSetConfig()
	from.Id = "a"
	from.Escalate.To = "b"
	to := config.NewSetConfig()
	to.Id = "b"
	cfg.Sets = []*config.SetConfig{&from, &to}

	w := &Worker{}
	w.cfg.Store(&cfg)
	w.matcher.Store(buildMatcher(&cfg))
	pool := &Pool{Workers: []*Worker{w}, state: &runtimeState{destState: ds}}

	for _, c := range []struct {
		name string
		edit func(*config.Config)
	}{
		{"the link is removed", func(c *config.Config) { c.Sets[0].Escalate.To = "" }},
		{"the link points to another set", func(c *config.Config) { c.Sets[0].Escalate.To = "elsewhere" }},
	} {
		pool.UpdateConfig(cfg.Clone())
		ds.SetEscalation("ntc.party", "b", escalateReasonRST, 0)
		edited := cfg.Clone()
		c.edit(edited)
		pool.UpdateConfig(edited)
		if _, _, ok := ds.GetEscalation("ntc.party"); ok {
			t.Errorf("%s: no set escalates to the backup any more, so the host escalated to it must go back to its own set", c.name)
		}
	}
}

func TestAConfigChangeWritesTheAddressesOfEscalatedHostsAgain(t *testing.T) {
	ds := newDestState()
	cfg := config.NewConfig()
	cfg.Queue.IsDiscovery = true
	from := config.NewSetConfig()
	from.Id, from.Escalate.To = "a", "b"
	to := config.NewSetConfig()
	to.Id = "b"
	cfg.Sets = []*config.SetConfig{&from, &to}

	w := &Worker{}
	w.cfg.Store(&cfg)
	w.matcher.Store(buildMatcher(&cfg))
	pool := &Pool{Workers: []*Worker{w}, state: &runtimeState{destState: ds}}
	ds.SetEscalation("ntc.party", "b", escalateReasonRST, 0)
	if !ds.ShouldRefreshRoute("ntc.party", time.Hour) || ds.ShouldRefreshRoute("ntc.party", time.Hour) {
		t.Fatal("the first hit writes the addresses, the next one inside the interval does not")
	}

	edited := cfg.Clone()
	edited.Sets[0].Enabled = false
	pool.UpdateConfig(edited)
	if !ds.ShouldRefreshRoute("ntc.party", time.Hour) {
		t.Error("after the sets changed the backup's routing may have been rebuilt empty, so the next hit must write the addresses again")
	}
}

func TestAnEscalationOnlyInterfaceSetDoesNotHandOffOtherSetsTraffic(t *testing.T) {
	const out, wg = uint32(4242), "b4esc-wg0"
	ifaceCache.Store(out, "b4esc-ppp0")
	t.Cleanup(func() { ifaceCache.Delete(out) })

	for name, targets := range map[string][]string{"without targets": nil, "with targets": {"198.51.100.7"}} {
		t.Run(name, func(t *testing.T) {
			from := config.NewSetConfig()
			from.Id, from.Enabled, from.Escalate.To = "a", true, "b"
			from.Targets.SNIDomains = []string{"youtube.com"}
			backup := config.NewSetConfig()
			backup.Id, backup.Enabled = "b", true
			backup.Routing.Enabled, backup.Routing.Mode, backup.Routing.EgressInterface = true, config.RoutingModeInterface, wg
			backup.Targets.IPs = targets
			cfg := config.NewConfig()
			cfg.Sets = []*config.SetConfig{&from, &backup}
			if err := cfg.Validate(); err != nil {
				t.Fatalf("validate: %v", err)
			}
			if _, _, _, errs := cfg.LoadTargets(); len(errs) > 0 {
				t.Fatalf("load targets: %v", errs)
			}
			if !backup.RoutesAddressesToInterface() {
				t.Fatal("the backup routes the addresses it gets to its interface")
			}

			w := &Worker{}
			vc := &verdictCtx{outDev: out, foreignMark: uint32(cfg.MainInjectedMark())}
			pkt := &pktInfo{dst: net.ParseIP("203.0.113.5"), dstStr: "203.0.113.5"}
			got := w.interfaceSetRoutesElsewhere(vc, pkt, &cfg, nil)
			if want := map[bool]string{true: "", false: "b4esc-ppp0"}[targets == nil]; got != want {
				t.Errorf("a connection leaving by another interface is handed off for %q, want %q: a backup that only routes the sites escalated to it has no addresses of other connections", got, want)
			}
		})
	}
}

func TestAHotspotDeviceEscalatedToABackupThatRoutesOnlyEscalationsIsHandedOff(t *testing.T) {
	idx := fakeEgressIfaces(t, egressRoutes(egressUplink))
	for _, c := range []struct {
		name      string
		escalated bool
		want      int
		flags     string
		why       string
	}{
		{"escalated to the backup", true, nfqueue.NfAccept, "reroute->eth7", "the backup's output rule sends b4's packets to the escalated site through ppp9 while the hotspot mark sends the connection by eth7"},
		{"not escalated", false, nfqueue.NfDrop, "", "a backup that routes only the sites escalated to it routes no address of this connection"},
	} {
		t.Run(c.name, func(t *testing.T) {
			stubInjectRoute(t, idx["eth7"], true)
			from := newFragmentingYTImagesSet()
			from.Id, from.Escalate.To = "a", "b"
			backup := newFragmentingYTImagesSet()
			backup.Id, backup.Name = "b", "Backup"
			backup.Targets.DomainOnly, backup.Targets.DomainsToMatch = false, nil
			backup.Routing.Enabled, backup.Routing.Mode, backup.Routing.EgressInterface = true, config.RoutingModeInterface, "ppp9"
			cfg := config.NewConfig()
			cfg.Sets = []*config.SetConfig{&from, &backup}
			if err := cfg.Validate(); err != nil {
				t.Fatalf("validate: %v", err)
			}
			if !backup.RoutesEscalations() {
				t.Fatal("the backup routes only the sites escalated to it")
			}
			w := newTestWorker(t, &cfg)
			w.sock = &sock.Sender{}
			t.Cleanup(w.wg.Wait)
			if c.escalated {
				w.destState.SetEscalation("i.ytimg.com", "b", escalateReasonRST, 0)
			}
			ch, _ := log.GetConnectionHub().Subscribe()
			defer log.GetConnectionHub().Unsubscribe(ch)
			hotspot := keeneticHotspotMark
			if got := queuedVerdict(t, w, ytimgHello(), &hotspot, idx["eth7"], 0); got != c.want {
				t.Fatalf("verdict %d, want %d: %s", got, c.want, c.why)
			}
			if c.flags != "" {
				if f := nextConnectionLine(t, ch); f[len(f)-1] != c.flags {
					t.Fatalf("connection line flags %q, want %q", f[len(f)-1], c.flags)
				}
			}
		})
	}
}

func TestAnEscalationOnlyBackupGetsEveryNewAddressOfAnEscalatedHost(t *testing.T) {
	const quicAddr = "203.0.113.30"
	for _, mode := range []string{config.RoutingModeProxy, "interface on a tunnel"} {
		for _, withTargets := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/targets=%v", mode, withTargets), func(t *testing.T) {
				kernel := stubSetOrderKernelWith(t, func(*config.Config, *config.SetConfig, net.IP) bool { return true })
				a := newSetOrderGWSet()
				a.Escalate.To = "esc-backup"
				b := newSetOrderStrategySet("esc-backup", "EscBackup", 13, 25)
				b.Routing.Enabled, b.Routing.Mode = true, mode
				if mode != config.RoutingModeProxy {
					fakeEgressIfaces(t, egressRoutes())
					b.Routing.Mode, b.Routing.EgressInterface = config.RoutingModeInterface, "wgt0"
				}
				if withTargets {
					b.Targets.SNIDomains = []string{"esc-backup.invalid"}
				}
				h := newSetOrderHarness(t, nil, []*config.SetConfig{a, b})
				h.w.getConfig().MarkEscalationTargets()

				x := newSetOrderConn("203.0.113.10", 40001, 1000)
				h.syn(t, x)
				h.hello(t, x, setOrderGWName)
				for range 3 {
					h.retransmittedHello(t, x)
				}
				if id, _, ok := h.w.destState.GetEscalation(setOrderGWName); !ok || id != "esc-backup" {
					t.Fatalf("the stalled host was not escalated: %q %v", id, ok)
				}
				before, _ := kernel.of("route", "esc-backup")
				for i, sport := range []uint16{40002, 40003} {
					y := newSetOrderConn("203.0.113.20", sport, uint32(5000+i*4000))
					h.syn(t, y)
					h.hello(t, y, setOrderGWName)
					h.data(t, y)
				}
				h.quic(t, quicAddr, "QUIC Initial", buildQUICInitialWithSNI(t, setOrderQUICDCID, setOrderGWName))
				written, _ := kernel.of("route", "esc-backup")
				added := written[len(before):]

				want := []string{"203.0.113.20", quicAddr}
				if withTargets {
					want = nil
				}
				if !slices.Equal(added, want) {
					t.Errorf("after the escalation the backup was given %v, want %v: a backup that routes only what is escalated to it gets each new address of the host once, a backup with targets keeps the refresh interval", added, want)
				}
			})
		}
	}
}

func TestARepeatedAddressOfAnEscalatedHostCostsNoAllocation(t *testing.T) {
	stubSetOrderKernelWith(t, func(*config.Config, *config.SetConfig, net.IP) bool { return true })
	a := newSetOrderGWSet()
	a.Escalate.To = "esc-backup"
	b := newSetOrderStrategySet("esc-backup", "EscBackup", 13, 25)
	b.Routing.Enabled, b.Routing.Mode = true, config.RoutingModeProxy
	h := newSetOrderHarness(t, nil, []*config.SetConfig{a, b})
	cfg := h.w.getConfig()
	cfg.MarkEscalationTargets()
	h.w.destState.SetEscalation(setOrderGWName, "esc-backup", escalateReasonStall, time.Hour)
	dst := net.ParseIP("203.0.113.20").To4()
	h.w.refreshEscalatedRoute(cfg, b, setOrderGWName, dst)
	h.w.refreshEscalatedRoute(cfg, b, setOrderGWName, dst)
	if n := testing.AllocsPerRun(1000, func() { h.w.refreshEscalatedRoute(cfg, b, setOrderGWName, dst) }); n != 0 {
		t.Errorf("a packet to an address already written allocates %v times", n)
	}
	h.w.destState.ForgetRouteRefreshes()
	if !h.w.destState.ShouldRouteAddress(setOrderGWName, dst) {
		t.Error("after the sets change, the address is written again")
	}
}

func TestTheAddressesARefreshWroteAreNotWrittenAgainUntilTheNextRefresh(t *testing.T) {
	kernel := stubSetOrderKernelWith(t, func(*config.Config, *config.SetConfig, net.IP) bool { return true })
	a := newSetOrderGWSet()
	a.Escalate.To = "esc-backup"
	b := newSetOrderStrategySet("esc-backup", "EscBackup", 13, 25)
	b.Routing.Enabled, b.Routing.Mode = true, config.RoutingModeProxy
	h := newSetOrderHarness(t, nil, []*config.SetConfig{a, b})
	cfg := h.w.getConfig()
	cfg.MarkEscalationTargets()
	h.w.goodIPs = iphealth.NewKnownGood()
	good := []string{"198.51.100.1", "198.51.100.2", "198.51.100.3"}
	for _, ip := range good {
		h.w.goodIPs.Remember(setOrderGWName, net.ParseIP(ip).To4())
	}
	h.w.destState.SetEscalation(setOrderGWName, "esc-backup", escalateReasonStall, time.Hour)
	h.w.refreshEscalatedRoute(cfg, b, setOrderGWName, net.ParseIP("203.0.113.20").To4())
	before, _ := kernel.of("route", "esc-backup")
	if len(before) != 1+len(good) {
		t.Fatalf("the refresh wrote %v, want the packet's address and the %d known good ones", before, len(good))
	}
	for _, ip := range good {
		h.w.refreshEscalatedRoute(cfg, b, setOrderGWName, net.ParseIP(ip).To4())
	}
	fresh := 0
	want := maxRoutedPerEscalation + 8
	for i := range want {
		h.w.refreshEscalatedRoute(cfg, b, setOrderGWName, net.IPv4(203, 0, 113, byte(100+i)).To4())
		written, _ := kernel.of("route", "esc-backup")
		if len(written) == len(before)+fresh+1 {
			fresh++
		}
	}
	written, _ := kernel.of("route", "esc-backup")
	added := written[len(before):]
	if fresh != want || len(added) != want {
		t.Errorf("after a refresh wrote %d addresses, packets to them and to new ones wrote %v, want each new address alone and %d of them: the addresses a refresh wrote are not written again, and no new address waits for the next refresh", len(before), added, want)
	}
}

func TestAnEscalatedAddressWhoseWriteWasLostIsWrittenAgainAfterTheRetryInterval(t *testing.T) {
	stubSetOrderKernelWith(t, func(*config.Config, *config.SetConfig, net.IP) bool { return true })
	const lost = "203.0.113.20"
	attempts, landed, drop := 0, 0, 1
	write := func(_ *config.Config, set *config.SetConfig, ips []net.IP) {
		for _, ip := range ips {
			if set.Id != "esc-backup" || ip.String() != lost {
				continue
			}
			attempts++
			if drop > 0 {
				drop--
				continue
			}
			landed++
		}
	}
	RoutingHandleDNSFunc, RoutingHandleDNSAsyncFunc = write, write
	RoutingHandleDNSAwaitFunc = func(cfg *config.Config, set *config.SetConfig, ips []net.IP) []<-chan struct{} {
		write(cfg, set, ips)
		return nil
	}
	a := newSetOrderGWSet()
	a.Escalate.To = "esc-backup"
	b := newSetOrderStrategySet("esc-backup", "EscBackup", 13, 25)
	b.Routing.Enabled, b.Routing.Mode = true, config.RoutingModeProxy
	h := newSetOrderHarness(t, nil, []*config.SetConfig{a, b})
	cfg := h.w.getConfig()
	cfg.MarkEscalationTargets()
	h.w.destState.SetEscalation(setOrderGWName, "esc-backup", escalateReasonStall, time.Hour)
	h.w.refreshEscalatedRoute(cfg, b, setOrderGWName, net.ParseIP("203.0.113.15").To4())
	dst := net.ParseIP(lost).To4()
	for range 5 {
		h.w.refreshEscalatedRoute(cfg, b, setOrderGWName, dst)
	}
	if attempts != 1 || landed != 0 {
		t.Fatalf("within the retry interval the address went to the firewall %d times, %d landed; want once, dropped", attempts, landed)
	}
	h.w.destState.mu.Lock()
	h.w.destState.escalations[setOrderGWName].routedOn = time.Now().Add(-routedRetryInterval)
	h.w.destState.mu.Unlock()
	for range 3 {
		h.w.refreshEscalatedRoute(cfg, b, setOrderGWName, dst)
	}
	if attempts != 2 || landed != 1 {
		t.Errorf("after the retry interval the address went to the firewall %d times, %d landed; want it handed over once more and kept until the next interval", attempts, landed)
	}
}

func TestAnEscalatedHostWithManyAddressesGetsEachOneIntoATargetlessBackup(t *testing.T) {
	for _, mode := range []string{config.RoutingModeProxy, "interface on a tunnel"} {
		t.Run(mode, func(t *testing.T) {
			kernel := stubSetOrderKernelWith(t, func(*config.Config, *config.SetConfig, net.IP) bool { return true })
			a := newSetOrderGWSet()
			a.Escalate.To = "esc-backup"
			b := newSetOrderStrategySet("esc-backup", "EscBackup", 13, 25)
			b.Routing.Enabled, b.Routing.Mode = true, mode
			if mode != config.RoutingModeProxy {
				fakeEgressIfaces(t, egressRoutes())
				b.Routing.Mode, b.Routing.EgressInterface = config.RoutingModeInterface, "wgt0"
			}
			h := newSetOrderHarness(t, nil, []*config.SetConfig{a, b})
			h.w.getConfig().MarkEscalationTargets()
			h.w.destState.SetEscalation(setOrderGWName, "esc-backup", escalateReasonStall, time.Hour)

			sport := uint16(41000)
			connect := func(dst string) {
				sport++
				c := newSetOrderConn(dst, sport, uint32(sport)*1000)
				h.syn(t, c)
				h.hello(t, c, setOrderGWName)
			}
			connect("203.0.113.20")
			before, _ := kernel.of("route", "esc-backup")

			var want []string
			for i := range maxRoutedPerEscalation + 8 {
				dst := net.IPv4(203, 0, 113, byte(100+i)).String()
				want = append(want, dst)
				connect(dst)
			}
			last := want[len(want)-1]
			connect(last)
			written, _ := kernel.of("route", "esc-backup")
			if added := written[len(before):]; !slices.Equal(added, want) {
				t.Errorf("an escalated host's new addresses wrote %d of %d into the backup (%v): past %d addresses between refreshes, a new address must still be written once, and its retry not again", len(added), len(want), added, maxRoutedPerEscalation)
			}
		})
	}
}
