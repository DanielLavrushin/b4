package config

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func ownReuseSet() SetConfig {
	s := NewSetConfig()
	s.Id, s.Name, s.Enabled = "video", "Video", true
	s.Targets.SNIDomains = []string{"googlevideo.com"}
	s.Targets.DomainsToMatch = []string{"googlevideo.com"}
	s.TCP.IPBlockDetect.Enabled = true
	s.TCP.IPBlockDetect.Action = "collect"
	s.TCP.WSSize = WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	s.TCP.WSSizeReuse.Enabled = true
	s.Fragmentation.Strategy = "oob"
	s.Faking.Strategy = "timestamp"
	return s
}

func ownReuseConfig(t *testing.T) *Config {
	t.Helper()
	c := NewConfig()
	s := ownReuseSet()
	c.Sets = []*SetConfig{&s}
	return &c
}

func TestReusesOwnCollectedNeedsEveryCondition(t *testing.T) {
	set := ownReuseSet()
	if !set.ReusesOwnCollected() {
		t.Fatal("a domain set with Collect and Reuse does not reuse its own collected addresses")
	}
	if set.ReusesWSSize() {
		t.Fatal("a set that reuses its own collected addresses still counts as a Reuse set, so its own connections would go to the relay")
	}
	geosite := ownReuseSet()
	geosite.Targets.SNIDomains = nil
	geosite.Targets.GeoSiteCategories = []string{"youtube"}
	if !geosite.ReusesOwnCollected() {
		t.Fatal("a GeoSite set with Collect and Reuse does not reuse its own collected addresses")
	}
	for name, edit := range map[string]func(*SetConfig){
		"disabled":          func(s *SetConfig) { s.Enabled = false },
		"detection off":     func(s *SetConfig) { s.TCP.IPBlockDetect.Enabled = false },
		"block action":      func(s *SetConfig) { s.TCP.IPBlockDetect.Action = "block" },
		"reuse off":         func(s *SetConfig) { s.TCP.WSSizeReuse.Enabled = false },
		"uses collected":    func(s *SetConfig) { s.Targets.UseCollectedIPs = true },
		"domain only":       func(s *SetConfig) { s.Targets.DomainOnly = true },
		"no domain targets": func(s *SetConfig) { s.Targets.SNIDomains = nil },
	} {
		s := ownReuseSet()
		edit(&s)
		if s.ReusesOwnCollected() {
			t.Errorf("%s: the set still reuses its own collected addresses", name)
		}
	}
	var none *SetConfig
	if none.ReusesOwnCollected() {
		t.Fatal("a nil set reuses its own collected addresses")
	}
}

func TestReuseOwnCollectedValidation(t *testing.T) {
	c := ownReuseConfig(t)
	if err := c.Validate(); err != nil {
		t.Fatalf("a domain set that collects and reuses its own addresses was refused: %v", err)
	}
	withIPs := ownReuseConfig(t)
	withIPs.Sets[0].Targets.IPs = []string{"203.0.113.0/24"}
	if err := withIPs.Validate(); err != nil {
		t.Fatalf("the same set with IP targets was refused: %v", err)
	}
	refusals := map[string]func(*Config){
		"wssize_reuse_window":    func(c *Config) { c.Sets[0].TCP.WSSize.Window = 0 },
		"wssize_reuse_tls":       func(c *Config) { c.Sets[0].Targets.TLSVersion = "1.3" },
		"wssize_reuse_port":      func(c *Config) { c.Sets[0].TCP.DPortFilter = "8443" },
		"wssize_reuse_age_range": func(c *Config) { c.Sets[0].TCP.WSSizeReuse.MaxAgeSeconds = MaxWSReuseMaxAgeSeconds + 1 },
		"wssize_reuse_conflict": func(c *Config) {
			other := NewSetConfig()
			other.Id, other.Name, other.Enabled = "other", "Other", true
			other.Targets.SNIDomains = []string{"example.net"}
			c.Sets = append(c.Sets, &other)
			c.Sets[0].Escalate.To = "other"
		},
		"wssize_reuse_domains": func(c *Config) { c.Sets[0].TCP.IPBlockDetect.Enabled = false },
	}
	for code, edit := range refusals {
		c := ownReuseConfig(t)
		edit(c)
		err := c.Validate()
		if err == nil || !strings.Contains(validationCodes(err), code) {
			t.Errorf("%s: got %v, want a %s refusal", code, err, code)
		}
	}
	for _, code := range []string{"wssize_reuse_domains", "wssize_reuse_targets"} {
		c := ownReuseConfig(t)
		if err := c.Validate(); err != nil && strings.Contains(validationCodes(err), code) {
			t.Errorf("the set got the %s refusal it is exempt from", code)
		}
	}
	collectOff := ownReuseConfig(t)
	collectOff.Sets[0].TCP.IPBlockDetect.Enabled = false
	if codes := validationCodes(collectOff.Validate()); !strings.Contains(codes, "wssize_reuse_domains") || strings.Contains(codes, "wssize_reuse_targets") {
		t.Errorf("a domain set with Reuse and Collect off got %q, want only wssize_reuse_domains: the targets refusal says to turn on Use collected IPs, the domains one to keep it off", codes)
	}
}

func validationCodes(err error) string {
	var codes []string
	if v, ok := err.(*ValidationError); ok {
		for _, f := range v.Fields {
			codes = append(codes, f.Code)
		}
	}
	return strings.Join(codes, ",") + " " + err.Error()
}

func TestReuseOwnCollectedWarnsWhenReuseCannotRun(t *testing.T) {
	c := ownReuseConfig(t)
	c.Sets[0].Name = "Own video"
	c.Queue.Mode = "tun"
	warnings := captureEgressGatewayWarnings(t)
	if err := c.Validate(); err != nil {
		t.Fatalf("the set was refused under TUN: %v", err)
	}
	found := 0
	for _, line := range *warnings {
		if strings.Contains(line, "'Own video'") && strings.Contains(line, "collects nothing") && strings.Contains(line, "without the real TCP window") {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("want one warning that the set collects nothing and keeps its strategy without the real TCP window, got %q", *warnings)
	}
}

func TestCollectedViewAddsTheCompanionAfterTheRealSets(t *testing.T) {
	c := ownReuseConfig(t)
	producer := c.Sets[0]
	producer.Targets.IPs = []string{"203.0.113.0/24"}
	producer.Targets.IpsToMatch = []string{"203.0.113.0/24"}
	producer.Targets.ASNs = []string{"15169"}
	producer.Targets.SourceDevices = []string{"aa:bb:cc:dd:ee:ff"}
	producer.Targets.IPVersion = "4"
	producer.Targets.TLSVersion = "1.3"
	producer.DNS.Enabled = true
	producer.Escalate.To = "x"
	producer.Hub = &HubOrigin{ID: "hub"}
	producer.Group = "g"
	producer.Discovery.Watchdog = true
	producer.MSSClamp = MSSClampConfig{Enabled: true, Size: 88}
	plain := NewSetConfig()
	plain.Id, plain.Name, plain.Enabled = "plain", "Plain", true
	c.Sets = append(c.Sets, &plain)
	if !c.CollectedViewNeeded() {
		t.Fatal("a set that reuses its own collected addresses does not need the collected view, so workers never see its companion")
	}
	view := c.WithCollectedIPs(nil)
	if view == c || len(view.Sets) != 3 || len(c.Sets) != 2 {
		t.Fatalf("the view must append one companion to a copy and leave the base alone: %d sets in the view, %d in the base", len(view.Sets), len(c.Sets))
	}
	companion := view.Sets[2]
	if companion.Id != CompanionSetID("video") || companion.Name != "Video" || ProducerSetID(companion.Id) != "video" {
		t.Fatalf("companion id %q name %q", companion.Id, companion.Name)
	}
	ct := companion.Targets
	if !ct.UseCollectedIPs || len(ct.SNIDomains) != 0 || len(ct.DomainsToMatch) != 0 || len(ct.GeoSiteCategories) != 0 || ct.DomainOnly || ct.IPPriority != producer.Targets.IPPriority || ct.TLSVersion != "" || ct.IPVersion != "4" || !slices.Equal(ct.SourceDevices, producer.Targets.SourceDevices) {
		t.Fatalf("companion targets %+v", ct)
	}
	if !slices.Equal(ct.IPs, []string{"203.0.113.0/24"}) || !slices.Equal(ct.IpsToMatch, []string{"203.0.113.0/24"}) || !slices.Equal(ct.ASNs, []string{"15169"}) {
		t.Fatalf("the producer's IP targets did not move to the companion: %+v", ct)
	}
	if pt := view.Sets[0].Targets; len(pt.IPs) != 0 || len(pt.IpsToMatch) != 0 || len(pt.ASNs) != 0 || !slices.Equal(pt.SNIDomains, []string{"googlevideo.com"}) {
		t.Fatalf("the producer's view copy kept its IP targets or lost its domains: %+v", pt)
	}
	if len(producer.Targets.IpsToMatch) != 1 {
		t.Fatal("building the view changed the base producer")
	}
	if !companion.ReusesWSSize() || !view.WSReuseActive(companion) || companion.TCP.IPBlockDetect.Enabled || companion.Routing.Enabled || companion.Escalate.To != "" || companion.DNS.Enabled || companion.Discovery.Watchdog || companion.Hub != nil || companion.Group != "" || companion.MSSClamp != producer.MSSClamp {
		t.Fatalf("companion is not a plain Reuse consumer: %+v", companion)
	}
	if companion.TCP.WSSize != producer.TCP.WSSize || companion.Fragmentation.Strategy != "oob" || companion.Faking.Strategy != "timestamp" || companion.TCP.DPortFilter != producer.TCP.DPortFilter {
		t.Fatal("the companion did not copy the producer's strategy")
	}
	if view.Sets[0].ReusesWSSize() || !view.Sets[0].ReusesOwnCollected() {
		t.Fatal("the producer's view copy turned into a Reuse set")
	}
	routing := view.RoutingSets()
	if routing[0].Routing.Enabled || routing[2].Routing.Mode != RoutingModeWSReuse {
		t.Fatalf("only the companion may be diverted to the relay: producer %+v companion %+v", routing[0].Routing, routing[2].Routing)
	}
	for name, cfg := range map[string]*Config{"base": c, "view": view} {
		if ids := wsReuseRoutingShape(cfg); !slices.Equal(ids, []string{CompanionSetID("video")}) {
			t.Fatalf("the %s firewall shape lists Reuse sets %v, want only the companion", name, ids)
		}
	}
	off := c.Clone()
	off.Sets[0].TCP.WSSizeReuse.Enabled = false
	if !FirewallRefreshNeeded(off, c) {
		t.Fatal("turning Reuse on for a set that collects for itself did not request the firewall refresh the companion's relay needs")
	}
	if ProducerSetID("plain") != "plain" || ProducerSetID("") != "" {
		t.Fatal("ProducerSetID changed an ordinary id")
	}
}

func TestCollectedViewHasNoCompanionWhileReuseCannotRun(t *testing.T) {
	for name, edit := range map[string]func(*Config){
		"tun":        func(c *Config) { c.Queue.Mode = "tun" },
		"skip setup": func(c *Config) { c.System.Tables.SkipSetup = true },
		"queue mark": func(c *Config) { c.Queue.Mark = 0x48000 },
		"discovery":  func(c *Config) { c.Queue.IsDiscovery = true },
	} {
		c := ownReuseConfig(t)
		c.Sets[0].Targets.IpsToMatch = []string{"203.0.113.0/24"}
		edit(c)
		view := c.WithCollectedIPs([]string{"203.0.113.9"})
		if len(view.Sets) != 1 {
			t.Errorf("%s: %d sets in the view, want no companion", name, len(view.Sets))
			continue
		}
		if len(view.Sets[0].Targets.IpsToMatch) != 1 {
			t.Errorf("%s: the producer lost its IP targets without a companion to take them", name)
		}
	}
	discovery := ownReuseConfig(t)
	discovery.Queue.IsDiscovery = true
	if discovery.CollectedViewNeeded() {
		t.Fatal("a Discovery config needs the collected view")
	}
}

func TestCollectedViewScopesThePoolByProducer(t *testing.T) {
	c := ownReuseConfig(t)
	plainProducer := NewSetConfig()
	plainProducer.Id, plainProducer.Name, plainProducer.Enabled = "discord", "Discord", true
	plainProducer.Targets.SNIDomains = []string{"discord.com"}
	plainProducer.TCP.IPBlockDetect.Enabled, plainProducer.TCP.IPBlockDetect.Action = true, "collect"
	consumer := NewSetConfig()
	consumer.Id, consumer.Name, consumer.Enabled = "consumer", "Consumer", true
	consumer.Targets.UseCollectedIPs = true
	c.Sets = append(c.Sets, &plainProducer, &consumer)
	ips := []string{"198.51.100.1", "198.51.100.2", "198.51.100.3"}
	by := map[string]string{"198.51.100.1": "discord", "198.51.100.2": "video"}
	view := c.WithCollectedIPsFrom(ips, by)
	if got := view.Sets[2].Targets.CollectedIPs; !slices.Equal(got, []string{"198.51.100.1", "198.51.100.3"}) {
		t.Fatalf("the ordinary consumer got %v, want the plain producer's and the unattributed addresses only", got)
	}
	if got := view.Sets[3].Targets.CollectedIPs; !slices.Equal(got, []string{"198.51.100.2"}) {
		t.Fatalf("the companion got %v, want only the addresses its producer collected", got)
	}
	again := view.WithCollectedIPs(ips)
	if got := again.Sets[3].Targets.CollectedIPs; !slices.Equal(got, []string{"198.51.100.2"}) {
		t.Fatalf("re-deriving a view from its flattened pool lost the producers: the companion got %v", got)
	}
	if got := again.Sets[2].Targets.CollectedIPs; !slices.Equal(got, []string{"198.51.100.1", "198.51.100.3"}) {
		t.Fatalf("re-deriving a view from its flattened pool lost the producers: the consumer got %v", got)
	}
}

func TestCollectedViewOfAViewMatchesTheViewOfTheBase(t *testing.T) {
	c := ownReuseConfig(t)
	c.Sets[0].Targets.IpsToMatch = []string{"203.0.113.0/24"}
	consumer := NewSetConfig()
	consumer.Id, consumer.Enabled, consumer.Targets.UseCollectedIPs = "consumer", true, true
	c.Sets = append(c.Sets, &consumer)
	first := c.WithCollectedIPsFrom([]string{"198.51.100.1"}, map[string]string{"198.51.100.1": "video"})
	second := c.WithCollectedIPsFrom([]string{"198.51.100.1", "198.51.100.2"}, map[string]string{"198.51.100.1": "video", "198.51.100.2": "video"})
	want := c.WithCollectedIPs(nil)
	for name, view := range map[string]*Config{"first": first, "second": second} {
		got := view.WithCollectedIPs(nil)
		if len(got.Sets) != 3 {
			t.Fatalf("%s: re-deriving a view gave %d sets, want the two real sets and one companion", name, len(got.Sets))
		}
		if !reflect.DeepEqual(got.Sets, want.Sets) {
			t.Fatalf("%s: a view re-derived from a view differs from the base's view", name)
		}
		copied := *view
		if again := copied.WithCollectedIPs(nil); !reflect.DeepEqual(again.Sets, want.Sets) {
			t.Fatalf("%s: a copied view re-derived differently", name)
		}
	}
	if !reflect.DeepEqual(first.WithCollectedIPs(nil), second.WithCollectedIPs(nil)) {
		t.Fatal("two views that differ only in the pool are not equal once the pool is stripped, so a pool change would drop warm leases")
	}
}

func TestAPoolChangeNeverRebuildsTheFirewallForACompanion(t *testing.T) {
	c := ownReuseConfig(t)
	producer := c.Sets[0]
	producer.Targets.IPs = []string{"203.0.113.0/24"}
	producer.Targets.IpsToMatch = []string{"203.0.113.0/24"}
	producer.MSSClamp = MSSClampConfig{Enabled: true, Size: 88}
	producer.DSCP = SetDSCPConfig{Enabled: true, Value: 10}
	if err := c.Validate(); err != nil {
		t.Fatalf("setup: %v", err)
	}
	empty := c.WithCollectedIPs(nil)
	one := c.WithCollectedIPsFrom([]string{"198.51.100.1"}, map[string]string{"198.51.100.1": "video"})
	two := c.WithCollectedIPsFrom([]string{"198.51.100.1", "198.51.100.2"}, map[string]string{"198.51.100.1": "video", "198.51.100.2": "video"})
	for name, pair := range map[string][2]*Config{"empty to one": {empty, one}, "one to two": {one, two}, "two to empty": {two, empty}} {
		if FirewallRefreshNeeded(pair[0], pair[1]) {
			t.Errorf("%s: a pool change asks for a firewall rebuild, so every publish would wait for a refresh that never comes", name)
		}
	}
}

func TestAdoptStrategyKeepsACollectSetsDetection(t *testing.T) {
	result := NewSetConfig()
	result.TCP.IPBlockDetect = IPBlockDetectConfig{Enabled: true, Action: "block", CacheBlockedIPs: true, SynDetect: true, HealDNS: true}
	feeder := ownReuseSet()
	feeder.TCP.WSSizeReuse.Enabled = false
	for name, set := range map[string]SetConfig{"that reuses its own addresses": ownReuseSet(), "that feeds sets with Use collected IPs": feeder} {
		set.TCP.IPBlockDetect.TimeoutMs = 4000
		set.TCP.IPBlockDetect.SynDetect, set.TCP.IPBlockDetect.HealDNS = false, false
		before := set.TCP.IPBlockDetect
		set.AdoptStrategy(&result)
		if got := set.TCP.IPBlockDetect; got != before {
			t.Errorf("a Discovery result turned a Collect set %s into %+v, want %+v", name, got, before)
		}
	}
	block := NewSetConfig()
	block.TCP.IPBlockDetect = IPBlockDetectConfig{Enabled: true, Action: "block"}
	block.AdoptStrategy(&result)
	if !block.TCP.IPBlockDetect.CacheBlockedIPs || !block.TCP.IPBlockDetect.SynDetect {
		t.Fatal("a Block set no longer takes the result's detection")
	}
}

func TestAClampChangeOnAProducerWithUnresolvedTargetsRefreshesTheFirewall(t *testing.T) {
	c := ownReuseConfig(t)
	c.Sets[0].Targets.ASNs = []string{"15169"}
	c.Sets[0].MSSClamp = MSSClampConfig{Enabled: true, Size: 88}
	if err := c.Validate(); err != nil {
		t.Fatalf("setup: %v", err)
	}
	for name, edit := range map[string]func(*SetConfig){
		"size": func(s *SetConfig) { s.MSSClamp.Size = 100 },
		"off":  func(s *SetConfig) { s.MSSClamp.Enabled = false },
	} {
		next := c.Clone()
		edit(next.Sets[0])
		if !FirewallRefreshNeeded(c, next) {
			t.Errorf("%s: a clamp change on the producer asks for no firewall refresh, while its companion's clamp is installed from the view", name)
		}
	}
}

func TestASetSharingTheProducersIdKeepsItsOwnTargets(t *testing.T) {
	c := ownReuseConfig(t)
	twin := NewSetConfig()
	twin.Id, twin.Name, twin.Enabled = "video", "Plain twin", true
	twin.Targets.IPs = []string{"198.51.100.0/24"}
	twin.Targets.IpsToMatch = []string{"198.51.100.0/24"}
	c.Sets = append(c.Sets, &twin)
	view := c.WithCollectedIPsFrom([]string{"192.0.2.1"}, map[string]string{"192.0.2.1": "video"})
	for name, cfg := range map[string]*Config{"view": view, "view of the view": view.WithCollectedIPs(nil)} {
		companions := 0
		for _, s := range cfg.Sets {
			if s.Name == "Plain twin" && !slices.Equal(s.Targets.IpsToMatch, twin.Targets.IpsToMatch) {
				t.Fatalf("%s: the plain twin's targets became %v", name, s.Targets.IpsToMatch)
			}
			if ProducerSetID(s.Id) != s.Id {
				companions++
			}
		}
		if companions != 1 {
			t.Fatalf("%s: %d companions, want only the producer's", name, companions)
		}
	}
}

func TestARenamedSetKeepsItsMTProtoUpstreamRole(t *testing.T) {
	for _, id := range []string{"tg~reuse", TelegramBridgeSetID} {
		c := NewConfig()
		set := NewSetConfig()
		set.Id, set.Name, set.Enabled = id, "Telegram", true
		set.Targets.SNIDomains = []string{"telegram.org"}
		set.Targets.DomainsToMatch = []string{"telegram.org"}
		c.Sets = []*SetConfig{&set}
		c.System.MTProto.UpstreamSet = id
		if err := c.Validate(); err != nil {
			t.Fatalf("%s: validate: %v", id, err)
		}
		if set.Id == id {
			t.Fatalf("%s: the set kept the reserved id", id)
		}
		if c.System.MTProto.UpstreamSet != set.Id || c.TelegramUpstreamSet() == nil {
			t.Fatalf("%s: upstream_set is %q after the set was renamed to %q, so the proxy loses its upstream set", id, c.System.MTProto.UpstreamSet, set.Id)
		}
	}
}

func TestASetIdEndingLikeACompanionIsRenamed(t *testing.T) {
	c := ownReuseConfig(t)
	taken := NewSetConfig()
	taken.Id, taken.Name, taken.Enabled = CompanionSetID("video"), "Other", true
	taken.Targets.SNIDomains = []string{"example.net"}
	taken.Targets.DomainsToMatch = []string{"example.net"}
	from := NewSetConfig()
	from.Id, from.Name, from.Enabled = "from", "From", true
	from.Targets.SNIDomains = []string{"example.org"}
	from.Targets.DomainsToMatch = []string{"example.org"}
	from.Escalate = EscalateConfig{To: CompanionSetID("video")}
	c.Sets = append(c.Sets, &taken, &from)
	if err := c.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if ProducerSetID(taken.Id) != taken.Id {
		t.Fatalf("a real set kept the id %q, which b4 reads as a companion's", taken.Id)
	}
	if from.Escalate.To != taken.Id {
		t.Fatalf("an escalation to the renamed set points at %q, want %q", from.Escalate.To, taken.Id)
	}
	view := c.WithCollectedIPs(nil)
	again := view.WithCollectedIPs(nil)
	for name, cfg := range map[string]*Config{"view": view, "view of the view": again} {
		if got := cfg.GetSetById(taken.Id); got == nil || got.Name != "Other" {
			t.Fatalf("%s lost the renamed set", name)
		}
		if got := cfg.GetSetById(CompanionSetID("video")); got == nil || got.Name != "Video" {
			t.Fatalf("%s: the companion id names %v, want the producer's companion", name, got)
		}
	}
}

func TestCollectedViewNeverWidensTheProducersClampToWholeDevices(t *testing.T) {
	c := ownReuseConfig(t)
	producer := c.Sets[0]
	producer.Targets.IPs = []string{"203.0.113.0/24"}
	producer.Targets.IpsToMatch = []string{"203.0.113.0/24"}
	producer.Targets.SourceDevices = []string{"AA:BB:CC:DD:EE:01"}
	producer.MSSClamp = MSSClampConfig{Enabled: true, Size: 88}
	if err := c.Validate(); err != nil {
		t.Fatalf("setup: %v", err)
	}
	deviceWide := func(cfg *Config) []string {
		var ids []string
		for _, e := range cfg.CollectSetMSSClamps() {
			if len(e.IPv4) == 0 && len(e.IPv6) == 0 && !e.Collected && len(e.Sources) > 0 {
				ids = append(ids, e.SetID)
			}
		}
		return ids
	}
	if got := deviceWide(c); len(got) != 0 {
		t.Fatalf("setup: the base config already clamps whole devices for %v", got)
	}
	view := c.WithCollectedIPsFrom([]string{"198.51.100.1"}, map[string]string{"198.51.100.1": "video"})
	for name, cfg := range map[string]*Config{"view": view, "view of the view": view.WithCollectedIPs(nil)} {
		if got := deviceWide(cfg); len(got) != 0 {
			t.Fatalf("%s: the clamp of %v covers every connection of its devices, the base clamps only the set's addresses", name, got)
		}
		companion := cfg.GetSetById(CompanionSetID("video"))
		if companion == nil || !companion.MSSClamp.Enabled || !slices.Equal(companion.Targets.IpsToMatch, producer.Targets.IpsToMatch) {
			t.Fatalf("%s: the companion lost the clamp of the moved addresses", name)
		}
	}
	devicesOnly := ownReuseConfig(t)
	devicesOnly.Sets[0].Targets.SourceDevices = []string{"AA:BB:CC:DD:EE:01"}
	devicesOnly.Sets[0].MSSClamp = MSSClampConfig{Enabled: true, Size: 88}
	if got := deviceWide(devicesOnly.WithCollectedIPs(nil)); !slices.Equal(got, []string{"video"}) {
		t.Fatalf("a producer scoped by devices alone clamps %v in the view, want its devices as in the base", got)
	}
}
