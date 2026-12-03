package nfq

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sni"
)

func TestSourceIPPacketScopeAndSettledScope(t *testing.T) {
	cfg := config.NewConfig()
	set := config.NewSetConfig()
	set.Id, set.Name = "subnet", "Subnet"
	set.Targets.SourceIPs = []string{"192.0.2.0/24", "2001:db8::/64"}
	cfg.Sets = []*config.SetConfig{&set}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	matcher := sni.NewSuffixSet(cfg.Sets)
	if sni.SetMatchesSource(&set, "", (*ingressScope)(nil).filter()) {
		t.Fatal("an absent client scope admitted a source-filtered set")
	}
	if !matcher.ScopesSources() || matcher.ScopesBlockSets() {
		t.Fatal("source filter activation depends on block routing")
	}
	for _, c := range []struct {
		ip   string
		want bool
	}{{"192.0.2.7", true}, {"198.51.100.1", false}, {"2001:db8::1", true}, {"2001:db9::1", false}, {"", false}} {
		scope := clientScopeIn(matcher, net.ParseIP(c.ip), "")
		if scope == nil || scope.filter().Keeps(&set) != c.want {
			t.Fatalf("scope %s: %+v", c.ip, scope)
		}
		scope.resolved = true
		settled := scope.settled()
		if settled.filter().Keeps(&set) != c.want {
			t.Fatalf("settled scope lost %s", c.ip)
		}
		if settled.settled().filter().Keeps(&set) != c.want {
			t.Fatalf("a scope settled twice lost %s", c.ip)
		}
		if len(scope.client) > 0 {
			scope.client[0] ^= 0xff
			if settled.filter().Keeps(&set) != c.want {
				t.Fatal("settled scope shares packet address storage")
			}
		}
	}
}

func TestTheTUNUplinkAddressNeverStandsInForAnUnattributedClient(t *testing.T) {
	cfg := config.NewConfig()
	cfg.Queue.Mode = "tun"
	set := config.NewSetConfig()
	set.Id, set.Name = "lan", "LAN"
	set.Targets.SourceIPs = []string{"192.0.2.0/24"}
	set.Targets.IpsToMatch = []string{"10.9.0.0/24"}
	cfg.Sets = []*config.SetConfig{&set}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	matcher := buildMatcher(&cfg)
	w := &Worker{}
	w.cfg.Store(&cfg)
	w.matcher.Store(matcher)
	uplink := net.ParseIP("192.0.2.1").To4()
	private := net.ParseIP("10.9.0.5")
	for _, c := range []struct {
		name     string
		resolver bool
		miss     bool
		want     bool
	}{
		{"without conntrack attribution", false, false, false},
		{"after an attribution miss", true, true, false},
		{"with an attributed client address", true, false, true},
	} {
		w.srcResolver = nil
		if c.resolver {
			w.srcResolver = &tunSrcResolver{}
		}
		pkt := &pktInfo{src: uplink, ver: IPv4, proto: 6, srcUnattributed: c.miss}
		scope := w.packetScope(&verdictCtx{}, pkt, matcher)
		if got := scope.admits(&set); got != c.want {
			t.Errorf("%s: the scope admitted the source IP set: %v, want %v", c.name, got, c.want)
		}
		if got := scope.settled().admits(&set); got != c.want {
			t.Errorf("%s: the settled scope admitted the source IP set: %v, want %v", c.name, got, c.want)
		}
		if got := matcher.ListsPrivateTCPTarget(private, "", 443, matcher.ClientIPFilter(scope.sourceClient())); got != c.want {
			t.Errorf("%s: the private target of the source IP set was listed: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAnUnrelatedSourceIPSetKeepsDeviceSetsOutOfTheUnknownDeviceECHLookup(t *testing.T) {
	cfg := config.NewConfig()
	allButTV, vlan := config.NewSetConfig(), config.NewSetConfig()
	allButTV.Id, allButTV.Name, allButTV.Enabled = "all-but-tv", "AllButTV", true
	allButTV.Targets.SNIDomains = []string{"example.com"}
	allButTV.Targets.DomainsToMatch = allButTV.Targets.SNIDomains
	allButTV.Targets.SourceDevices, allButTV.Targets.SourceDevicesExclude = []string{"AA:BB:CC:00:00:02"}, true
	vlan.Id, vlan.Name, vlan.Enabled = "vlan", "VLAN", true
	vlan.Targets.SNIDomains = []string{"example.org"}
	vlan.Targets.DomainsToMatch = vlan.Targets.SNIDomains
	vlan.Targets.SourceIPs = []string{"10.99.0.0/24"}
	cfg.Sets = []*config.SetConfig{&allButTV, &vlan}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	matcher := buildMatcher(&cfg)
	w := &Worker{}
	w.cfg.Store(&cfg)
	w.matcher.Store(matcher)
	outside := clientScopeIn(matcher, net.ParseIP("192.168.1.50").To4(), "")
	if set := w.echMatchSet("www.example.com", "", true, outside); set != nil {
		t.Errorf("a client of unknown device got the device-exclusion set %q", set.Name)
	}
	inside := clientScopeIn(matcher, net.ParseIP("10.99.0.7").To4(), "")
	if set := w.echMatchSet("www.example.org", "", true, inside); set == nil || set.Id != "vlan" {
		t.Errorf("a client inside the source IP set lost it on the unknown-device path: %v", set)
	}
}

func TestSourceIPsChooseDifferentStrategiesWithoutRegisteredDevices(t *testing.T) {
	plain := newSetOrderNameSet("plain", "Plain", 2, 3, "example.com")
	scoped := newSetOrderNameSet("subnet", "Subnet", 3, 5, "example.com")
	scoped.Targets.SourceIPs = []string{setOrderClient + "/32"}
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{plain, scoped}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	h := newSetOrderHarness(t, nil, []*config.SetConfig{plain, scoped})
	first := newSetOrderConn(setOrderGoogleAddr, 43001, 1000).from(setOrderClient)
	second := newSetOrderConn(setOrderGoogleAddr, 43002, 2000).from(setOrderOtherClient)
	expectSetOrder(t, "inside subnet", h.hello(t, first, "example.com"), "Subnet", true)
	expectSetOrder(t, "outside subnet same destination", h.hello(t, second, "example.com"), "Plain", true)
	expectSetOrder(t, "cached inside subnet", h.data(t, first), "Subnet", true)
	expectSetOrder(t, "cached outside subnet", h.data(t, second), "Plain", true)
	updated := *scoped
	updated.Targets.SourceIPs = []string{setOrderOtherClient + "/32"}
	cfg.Sets = []*config.SetConfig{plain, &updated}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	h.reload(t, []*config.SetConfig{plain, &updated})
	third := newSetOrderConn(setOrderGoogleAddr, 43003, 3000).from(setOrderClient)
	fourth := newSetOrderConn(setOrderGoogleAddr, 43004, 4000).from(setOrderOtherClient)
	expectSetOrder(t, "reload removes first client", h.hello(t, third, "example.com"), "Plain", true)
	expectSetOrder(t, "reload admits second client", h.hello(t, fourth, "example.com"), "Subnet", true)
}

func TestATelegramSetEscalatingToAnInterfaceScopedBlockSetKeepsTheRoutersOwnDial(t *testing.T) {
	idx := scopeIfaces(t)
	thisHost(t, scopeRouter)
	telegram := newPassiveSet()
	telegram.Id, telegram.Name = "tg", "Telegram"
	telegram.Escalate.To = "blk"
	block := newPassiveSet()
	block.Id, block.Name = "blk", "Blk"
	block.TCP.RSTProtection.Enabled = false
	scopeToGuest(&block, config.BlockActionDrop)
	w := newInjectingWorker(t, &block, &telegram)
	w.getConfig().System.MTProto.UpstreamSet = "tg"
	for _, c := range []struct {
		name  string
		local bool
		in    uint32
		want  string
	}{
		{"the router's own Telegram dial", true, 0, "tg"},
		{"a Telegram connection from the LAN", false, idx["br0"], "tg"},
		{"a Telegram connection from the guest network", false, idx["br-guest"], "blk"},
	} {
		pkt, ok := w.parseIPHeaders(ytimgHello())
		if !ok {
			t.Fatal("parse")
		}
		vc := &verdictCtx{localSocket: c.local, inDev: c.in, telegramSet: &telegram}
		got := "no set"
		if _, set := w.getMatcher().MatchSNIWithSourceTLS("i.ytimg.com", "", 0, 4, w.blockScope(vc, pkt, w.getMatcher())); set != nil {
			got = set.Id
		}
		if got != c.want {
			t.Errorf("%s picked %s, want %s: the block set is limited to br-guest, so only the guest network's connection reaches it", c.name, got, c.want)
		}
	}
}

func TestAnEscalationToASourceIPSetMovesOnlyTheClientsInsideIt(t *testing.T) {
	from, to := config.NewSetConfig(), config.NewSetConfig()
	from.Id, from.Name, from.Enabled = "from", "From", true
	to.Id, to.Name, to.Enabled = "to", "To", true
	to.Targets.SourceIPs = []string{"192.0.2.0/24"}
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{&from, &to}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	ds := newDestState()
	ds.SetEscalation("example.com", "to", escalateReasonRST, time.Minute)
	for _, c := range []struct {
		client string
		want   bool
	}{{"192.0.2.7", true}, {"198.51.100.7", false}} {
		h := helloWatch{host: "example.com", setID: "from", client: net.ParseIP(c.client)}
		if got := ds.escalatedAway(&cfg, h); got != c.want {
			t.Errorf("client %s: escalated away %v, want %v", c.client, got, c.want)
		}
	}
}

func TestTUNWithoutSourceAttributionNamesTheSetsThatCannotMatchForwardedClients(t *testing.T) {
	logs := captureLog(t)
	subnet, phone, plain := config.NewSetConfig(), config.NewSetConfig(), config.NewSetConfig()
	subnet.Id, subnet.Name, subnet.Enabled = "subnet", "Subnet", true
	subnet.Targets.SourceIPs = []string{"192.0.2.0/24"}
	phone.Id, phone.Name, phone.Enabled = "phone", "Phone", true
	phone.Targets.SourceDevices = []string{"aa:bb:cc:00:00:01"}
	plain.Id, plain.Name, plain.Enabled = "plain", "Plain", true
	allButTV := config.NewSetConfig()
	allButTV.Id, allButTV.Name, allButTV.Enabled = "all-but-tv", "AllButTV", true
	allButTV.Targets.SourceDevices, allButTV.Targets.SourceDevicesExclude = []string{"aa:bb:cc:00:00:02"}, true
	cfg := config.NewConfig()
	cfg.Queue.Mode = "tun"
	cfg.Sets = []*config.SetConfig{&subnet, &phone, &plain, &allButTV}
	w := &Worker{}
	w.cfg.Store(&cfg)
	w.matcher.Store(buildMatcher(&cfg))
	pool := &Pool{Workers: []*Worker{w}, state: &runtimeState{}}
	attributed := cfg.Clone()
	attributed.Sets[2].Name = "Attributed"
	pool.UpdateConfig(attributed)
	if strings.Contains(logs.String(), "without source attribution") {
		t.Fatal("warned while source attribution was never found missing")
	}
	pool.tunSrcMissing.Store(true)
	changed := cfg.Clone()
	changed.Sets[2].Name = "Fallback"
	pool.UpdateConfig(changed)
	got := logs.String()
	if !strings.Contains(got, "without source attribution") || !strings.Contains(got, "Subnet, Phone") || strings.Contains(got, "Fallback") || strings.Contains(got, "AllButTV") {
		t.Fatalf("want one warning naming Subnet and Phone only, got:\n%s", got)
	}
}

func TestTheDomainOverlapWarningNamesSourceIPsAsATieBreaker(t *testing.T) {
	logs := captureLog(t)
	first, second := config.NewSetConfig(), config.NewSetConfig()
	first.Name, first.Enabled, first.Targets.SNIDomains = "First", true, []string{"example.com"}
	second.Name, second.Enabled, second.Targets.SNIDomains = "Second", true, []string{"example.com"}
	logDomainOverlaps([]*config.SetConfig{&first, &second})
	if !strings.Contains(logs.String(), "source devices or source IP addresses") {
		t.Fatalf("the warning must name source IPs next to devices:\n%s", logs.String())
	}
}
