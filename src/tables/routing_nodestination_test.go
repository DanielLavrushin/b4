package tables

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func captureTablesLog(t *testing.T) *lockedBuffer {
	t.Helper()
	buf := &lockedBuffer{}
	previous := log.Level(log.CurLevel.Load())
	log.Init(io.Discard, log.LevelInfo, true)
	log.StartCapture(buf)
	t.Cleanup(func() {
		log.StopCapture(buf)
		log.Init(os.Stderr, previous, true)
	})
	return buf
}

func TestRouteWarnNoDestinationNamesUnresolvedTargets(t *testing.T) {
	buf := captureTablesLog(t)

	unresolved := &config.SetConfig{Id: "nodest-asn", Name: "asn-set"}
	unresolved.Targets.ASNs = []string{"15169"}
	empty := &config.SetConfig{Id: "nodest-empty", Name: "empty-set"}
	t.Cleanup(func() {
		routeForgetNoDestinationWarning(unresolved.Id)
		routeForgetNoDestinationWarning(empty.Id)
	})

	routeWarnNoDestination(nil, unresolved)
	routeWarnNoDestination(nil, unresolved)
	routeWarnNoDestination(nil, empty)

	out := buf.String()
	var asnLine, emptyLine string
	asnLines := 0
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.Contains(line, "'asn-set'"):
			asnLine = line
			asnLines++
		case strings.Contains(line, "'empty-set'"):
			emptyLine = line
		}
	}
	if asnLines != 1 {
		t.Errorf("the warning must be logged once per state, got %d lines:\n%s", asnLines, out)
	}
	if !strings.Contains(asnLine, "resolve to no domain or address yet") {
		t.Errorf("a set with an unresolved ASN must be told its targets have not resolved, got %q", asnLine)
	}
	if strings.Contains(asnLine, "Match any IP address") {
		t.Errorf("a set with declared targets must not be steered towards a catch-all, got %q", asnLine)
	}
	if !strings.Contains(emptyLine, "has no domain or IP target") || !strings.Contains(emptyLine, "Match any IP address") {
		t.Errorf("a set with no target at all keeps its original advice, got %q", emptyLine)
	}
}

func TestAReuseSetWithUnresolvedTargetsStillWarns(t *testing.T) {
	buf := captureTablesLog(t)
	consumer := config.NewSetConfig()
	consumer.Id, consumer.Name, consumer.Enabled = "nodest-cons", "Consumer", true
	consumer.Targets.UseCollectedIPs = true
	consumer.Targets.ASNs = []string{"15169"}
	consumer.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	consumer.TCP.WSSizeReuse.Enabled = true
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{&consumer}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("setup: %v", err)
	}
	collected := cfg.WithCollectedIPs(nil)
	var view *config.SetConfig
	for _, set := range collected.RoutingSets() {
		if set.Id == consumer.Id {
			view = set
		}
	}
	if view == nil || view.Routing.Mode != config.RoutingModeWSReuse || len(view.TargetIPs()) != 0 {
		t.Fatalf("setup: want the consumer's reuse routing view with nothing resolved, got %+v", view)
	}
	t.Cleanup(func() { routeForgetNoDestinationWarning(view.Id) })
	routeWarnNoDestination(collected, view)
	if out := buf.String(); !strings.Contains(out, "'Consumer'") || !strings.Contains(out, "resolve to no domain or address yet") {
		t.Fatalf("a reuse set whose ASN has not resolved must warn as on main, even with Use collected IPs on:\n%s", out)
	}
}

func TestAnEmptyReusePoolIsNoRoutingWarning(t *testing.T) {
	buf := captureTablesLog(t)
	producer := config.NewSetConfig()
	producer.Id, producer.Name, producer.Enabled = "nodest-video", "Video", true
	producer.Targets.SNIDomains = []string{"googlevideo.com"}
	producer.Targets.DomainsToMatch = []string{"googlevideo.com"}
	producer.TCP.IPBlockDetect.Enabled = true
	producer.TCP.IPBlockDetect.Action = "collect"
	producer.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	producer.TCP.WSSizeReuse.Enabled = true
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{&producer}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("setup: %v", err)
	}
	collected := cfg.WithCollectedIPs(nil)
	var companion *config.SetConfig
	for _, set := range collected.RoutingSets() {
		if set.Id == config.CompanionSetID(producer.Id) {
			companion = set
		}
	}
	if companion == nil || companion.Routing.Mode != config.RoutingModeWSReuse || len(companion.TargetIPs()) != 0 {
		t.Fatalf("setup: want the companion's reuse routing view with an empty pool, got %+v", companion)
	}
	t.Cleanup(func() { routeForgetNoDestinationWarning(companion.Id) })
	routeWarnNoDestination(collected, companion)
	if out := buf.String(); strings.Contains(out, "'Video'") {
		t.Fatalf("an empty pool of collected addresses is reported as a routing set without a destination, for a set with routing off:\n%s", out)
	}
}

func TestAReuseSetThatNoSetFeedsStillWarns(t *testing.T) {
	buf := captureTablesLog(t)
	consumer := config.NewSetConfig()
	consumer.Id, consumer.Name, consumer.Enabled = "nodest-orphan", "Orphan", true
	consumer.Targets.UseCollectedIPs = true
	consumer.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	consumer.TCP.WSSizeReuse.Enabled = true
	collector := config.NewSetConfig()
	collector.Id, collector.Name, collector.Enabled = "nodest-collector", "Collector", true
	collector.Targets.SNIDomains = []string{"example.com"}
	collector.Targets.DomainsToMatch = []string{"example.com"}
	collector.TCP.IPBlockDetect.Enabled = true
	collector.TCP.IPBlockDetect.Action = "collect"
	own := collector
	own.Id, own.Name = "nodest-own", "Video"
	own.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	own.TCP.WSSizeReuse.Enabled = true
	t.Cleanup(func() { routeForgetNoDestinationWarning(consumer.Id) })
	warnWith := func(others ...config.SetConfig) int {
		t.Helper()
		cons := consumer
		cfg := config.NewConfig()
		cfg.Sets = []*config.SetConfig{&cons}
		for i := range others {
			cfg.Sets = append(cfg.Sets, &others[i])
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("setup: %v", err)
		}
		view := cfg.WithCollectedIPs(nil)
		for _, set := range view.RoutingSets() {
			if set.Id == consumer.Id {
				routeWarnNoDestination(view, set)
				return strings.Count(buf.String(), "'Orphan'")
			}
		}
		t.Fatal("setup: the consumer is no routing set")
		return 0
	}
	if n := warnWith(); n != 1 {
		t.Fatalf("a reuse set with Use collected IPs that no set collects for must warn as on main, got %d warnings:\n%s", n, buf.String())
	}
	if n := warnWith(collector); n != 1 {
		t.Fatalf("an empty pool that a Collect set fills is no routing warning, got %d warnings:\n%s", n, buf.String())
	}
	if n := warnWith(own); n != 2 {
		t.Fatalf("addresses a set collects for its own reuse go to that set only, so the consumer must warn again, got %d warnings:\n%s", n, buf.String())
	}
}

func TestAnAIProxySetStillWarnsWhenItsTargetsDoNotResolve(t *testing.T) {
	buf := captureTablesLog(t)
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "nodest-ai-asn", "AI proxy ASN", true
	set.Routing.Enabled, set.Routing.Mode = true, config.RoutingModeProxy
	set.Routing.Upstream.Host, set.Routing.Upstream.Port = "127.0.0.1", 7890
	set.Targets.ASNs = []string{"15169"}
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{&set}
	cfg.System.AI.Enabled, cfg.System.AI.UpstreamSet = true, set.Id
	t.Cleanup(func() { routeForgetNoDestinationWarning(set.Id) })
	routeWarnNoDestination(&cfg, &set)
	if !strings.Contains(buf.String(), "resolve to no domain or address yet") {
		t.Fatalf("an AI set whose ASN has not resolved gave no warning:\n%s", buf.String())
	}
}

func TestATargetlessRoutedBackupHasADestinationWhileASetEscalatesToIt(t *testing.T) {
	from := config.NewSetConfig()
	from.Id, from.Name, from.Enabled = "nodest-from", "from", true
	from.Targets.SNIDomains = []string{"instagram.com"}
	backup := config.NewSetConfig()
	backup.Id, backup.Name, backup.Enabled = "nodest-backup", "backup", true
	backup.Routing.Enabled, backup.Routing.Mode = true, config.RoutingModeProxy
	backup.Routing.Upstream.Host, backup.Routing.Upstream.Port = "127.0.0.1", 20000
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{&from, &backup}

	cfg.MarkEscalationTargets()
	if routeSetHasDestination(&cfg, &backup) {
		t.Fatal("a proxy set with no targets that nothing escalates to has no destination")
	}
	from.Escalate.To = backup.Id
	cfg.MarkEscalationTargets()
	if !routeSetHasDestination(&cfg, &backup) {
		t.Fatal("a proxy set with no targets that another set escalates to routes the sites escalated to it, so its rules must be installed")
	}
}

func TestATargetlessInterfaceBackupTakesEscalatedAddressesOnlyWhileLinked(t *testing.T) {
	if !hasBinary("ip") {
		t.Skip("RoutingHandleDNS gives up before it touches a set when the ip binary is missing")
	}
	linked := func(from *config.SetConfig, backup string) { from.Escalate.To = backup }
	asIs := func(backup *config.SetConfig) {}
	for name, tc := range map[string]struct {
		link   func(from *config.SetConfig, backup string)
		backup func(backup *config.SetConfig)
		want   bool
	}{
		"linked":                        {linked, asIs, true},
		"unlinked":                      {func(from *config.SetConfig, backup string) {}, asIs, false},
		"the source is off":             {func(from *config.SetConfig, backup string) { from.Escalate.To, from.Enabled = backup, false }, asIs, false},
		"linked with a TCP port filter": {linked, func(backup *config.SetConfig) { backup.TCP.DPortFilter = "443" }, true},
		"linked with a UDP port filter": {linked, func(backup *config.SetConfig) { backup.UDP.DPortFilter = "50000-50100" }, true},
		"a linked proxy with a port filter": {linked, func(backup *config.SetConfig) {
			backup.TCP.DPortFilter = "443"
			backup.Routing.Mode = config.RoutingModeProxy
			backup.Routing.Upstream.Host, backup.Routing.Upstream.Port = "127.0.0.1", 1080
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			familyResetGlobals(t)
			backup := familyTestSet()
			backup.Targets.IpsToMatch = nil
			tc.backup(backup)
			from := config.NewSetConfig()
			from.Id, from.Enabled = "nodest-source", true
			tc.link(&from, backup.Id)
			cfg := queueMarkTestConfig(0x8000)
			cfg.Sets = []*config.SetConfig{&from, backup}
			cfg.MarkEscalationTargets()
			started := false
			routeEngine = &mockRouteBackend{ensureBaseFn: func() error {
				started = true
				if backup.Routing.Mode == config.RoutingModeProxy {
					return errors.New("a proxy rule runs iptables itself, so the test ends the install here")
				}
				return nil
			}}

			RoutingHandleDNS(cfg, backup, []net.IP{net.ParseIP("198.51.100.9")})

			if started != tc.want {
				t.Errorf("an escalated address started installing the targetless backup: %v, want %v", started, tc.want)
			}
			if _, installed := routeRuleCache[backup.Id]; installed != (tc.want && backup.Routing.Mode != config.RoutingModeProxy) {
				t.Errorf("an escalated address installed the targetless backup: %v", installed)
			}
		})
	}
}

func TestATargetlessProxySetWarnsUnlessTheAIAssistantUsesIt(t *testing.T) {
	buf := captureTablesLog(t)
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = "nodest-ai", "AI proxy", true
	set.Routing.Enabled, set.Routing.Mode = true, config.RoutingModeProxy
	set.Routing.Upstream.Host, set.Routing.Upstream.Port = "127.0.0.1", 7890
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{&set}
	t.Cleanup(func() { routeForgetNoDestinationWarning(set.Id) })

	routeWarnNoDestination(&cfg, &set)
	if n := strings.Count(buf.String(), "'AI proxy'"); n != 1 {
		t.Fatalf("a proxy set with no targets that nothing uses must warn, got %d warnings:\n%s", n, buf.String())
	}

	routeForgetNoDestinationWarning(set.Id)
	cfg.System.AI.Enabled, cfg.System.AI.UpstreamSet = true, set.Id
	routeWarnNoDestination(&cfg, &set)
	if n := strings.Count(buf.String(), "'AI proxy'"); n != 1 {
		t.Fatalf("chosen for the AI assistant, the set needs no targets and must not warn, got %d warnings:\n%s", n, buf.String())
	}
}

func TestAProxySetTakesEscalatedAddressesOnlyWhenAListenerServesIt(t *testing.T) {
	if !hasBinary("ip") {
		t.Skip("RoutingHandleDNS gives up before it touches a set when the ip binary is missing")
	}
	for name, tc := range map[string]struct {
		unresolved, ai, linked bool
		port                   string
		want                   bool
	}{
		"no targets, linked":                            {want: true, linked: true},
		"no targets, linked, a port filter":             {linked: true, port: "443"},
		"no targets, linked, a port filter, the AI set": {linked: true, port: "443", ai: true, want: true},
		"no targets, no link, the AI set":               {ai: true, want: true},
		"an unresolved target, linked":                  {unresolved: true, linked: true},
		"an unresolved target, linked, the AI set":      {unresolved: true, linked: true, ai: true, want: true},
	} {
		t.Run(name, func(t *testing.T) {
			familyResetGlobals(t)
			backup := familyTestSet()
			backup.Targets.IpsToMatch = nil
			backup.Targets.UseCollectedIPs = tc.unresolved
			backup.TCP.DPortFilter = tc.port
			backup.Routing.Mode = config.RoutingModeProxy
			backup.Routing.Upstream.Host, backup.Routing.Upstream.Port = "127.0.0.1", 1080
			from := config.NewSetConfig()
			from.Id, from.Enabled = "nodest-source", true
			if tc.linked {
				from.Escalate.To = backup.Id
			}
			cfg := queueMarkTestConfig(0x8000)
			cfg.Sets = []*config.SetConfig{&from, backup}
			if tc.ai {
				cfg.System.AI.Enabled, cfg.System.AI.UpstreamSet = true, backup.Id
			}
			cfg.MarkEscalationTargets()
			if cfg.WantsProxyListener(backup) != tc.want {
				t.Fatalf("setup: the set gets a listener: %v, want %v", !tc.want, tc.want)
			}
			started := false
			routeEngine = &mockRouteBackend{ensureBaseFn: func() error {
				started = true
				return errors.New("a proxy rule runs iptables itself, so the test ends the install here")
			}}

			RoutingHandleDNS(cfg, backup, []net.IP{net.ParseIP("198.51.100.9")})

			if started != tc.want {
				t.Errorf("an escalated address started installing the proxy set: %v, want %v, the same as whether a listener serves the set", started, tc.want)
			}
		})
	}
}
