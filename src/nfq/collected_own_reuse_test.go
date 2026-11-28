package nfq

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/metrics"
)

func ownReuseProducer() *config.SetConfig {
	producer := readyProducer()
	producer.Id, producer.Name = "own-video", "Own video"
	producer.Targets.DomainOnly = false
	producer.Targets.SNIDomains = []string{"ytimg.com"}
	producer.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
	producer.TCP.WSSizeReuse.Enabled = true
	return producer
}

func collectTwice(t *testing.T, r *collectCountRig) {
	t.Helper()
	r.silent(t, 42000)
	r.sweep(2 * time.Second)
	r.at(3 * time.Second)
	r.silent(t, 42001)
	r.sweep(5 * time.Second)
}

func viewSet(cfg *config.Config, id string) *config.SetConfig {
	for _, set := range cfg.Sets {
		if set.Id == id {
			return set
		}
	}
	return nil
}

func TestWSSizeNeverRewritesTheSYNOfASetThatReusesItsOwnCollectedAddresses(t *testing.T) {
	cfg, set := wsFixture()
	set.Targets.SNIDomains = []string{"example.org"}
	set.TCP.IPBlockDetect.Enabled, set.TCP.IPBlockDetect.Action = true, "collect"
	set.TCP.WSSizeReuse.Enabled = true
	if !set.ReusesOwnCollected() {
		t.Fatal("setup: the set does not reuse its own collected addresses")
	}
	c, now := newWSSizeCache(), time.Now()
	if c.rewrite(wsPacket(IPv4, 40000, 100, 0x02, wsKernelSynOptions, nil), 20, set, cfg, now) {
		t.Fatal("the SYN of a set that reuses its own collected addresses was rewritten; its working connections must keep the server's window, or the silent servers answer and nothing is ever collected")
	}
	set.TCP.IPBlockDetect.Enabled = false
	set.TCP.WSSizeReuse.Enabled = false
	if !c.rewrite(wsPacket(IPv4, 40001, 100, 0x02, wsKernelSynOptions, nil), 20, set, cfg, now) {
		t.Fatal("control: the same set without Reuse no longer rewrites its SYN")
	}
}

func TestASetThatReusesItsOwnAddressesCollectsForItsCompanion(t *testing.T) {
	r := newCollectReadyRig(t, ownReuseProducer())
	collectTwice(t, r)
	if r.collected() != 1 {
		t.Fatalf("a set with Collect and Reuse on its domains collected %d addresses, want 1: its companion takes the next connection", r.collected())
	}
	view := r.w.getConfig()
	companion := viewSet(view, config.CompanionSetID("own-video"))
	if companion == nil {
		t.Fatalf("the workers' view has no companion: %d sets", len(view.Sets))
	}
	if !slices.Equal(companion.Targets.CollectedIPs, []string{"1.2.3.4"}) {
		t.Fatalf("the companion got %v, want the address its producer collected", companion.Targets.CollectedIPs)
	}
	if ports := resetsTo(r.sent()); len(ports) == 0 {
		t.Fatal("the silent connections were not reset, so the device's retry never reaches the relay")
	}
	entries := r.p.GetCollectedIPs()
	if len(entries) != 1 || entries[0].Set != "Own video" || entries[0].Port != 443 {
		t.Fatalf("the pool entry %+v does not name the producer and the port", entries)
	}
}

func TestAnOrdinaryConsumerNeverGetsAddressesAProducerCollectedForItself(t *testing.T) {
	consumer := readyConsumer(true)
	r := newCollectReadyRig(t, consumer, ownReuseProducer())
	collectTwice(t, r)
	if r.collected() != 1 {
		t.Fatalf("setup: %d addresses collected", r.collected())
	}
	view := r.w.getConfig()
	if got := viewSet(view, consumer.Id).Targets.CollectedIPs; len(got) != 0 {
		t.Fatalf("the ordinary consumer got %v from a producer that reuses its own addresses", got)
	}
	if got := viewSet(view, config.CompanionSetID("own-video")).Targets.CollectedIPs; !slices.Equal(got, []string{"1.2.3.4"}) {
		t.Fatalf("the companion got %v", got)
	}
}

func TestAnOwnReuseSetWhoseReuseCannotRunWatchesNothing(t *testing.T) {
	for name, withConsumer := range map[string]bool{"alone": false, "next to a Use collected IPs set": true} {
		t.Run(name, func(t *testing.T) {
			sets := []*config.SetConfig{ownReuseProducer()}
			if withConsumer {
				sets = append([]*config.SetConfig{readyConsumer(true)}, sets...)
			}
			r := newCollectReadyRig(t, sets...)
			r.w.getConfig().Queue.Mark = 0x48000
			r.p.collectedBase.Queue.Mark = 0x48000
			if reason := r.p.collectedBase.WSReuseInactiveReason(); reason != "queue_mark" {
				t.Fatalf("setup: inactive reason %q", reason)
			}
			for i, sport := range []uint16{42000, 42001} {
				r.w.ProcessPacket(silentHelloFrom(sport))
				if r.watched(sport) {
					t.Errorf("the ClientHello from port %d is watched although the set's reuse cannot run, so nothing it finds can be collected", sport)
				}
				r.stamp()
				r.serverSends(t, sport, 0x10, nil)
				r.sweep(time.Duration(2+3*i) * time.Second)
				r.at(time.Duration(3+3*i) * time.Second)
			}
			if r.collected() != 0 {
				t.Fatal("an address was collected for a companion that cannot run here")
			}
			if got := r.p.CollectedState().Unowned; got != 0 {
				t.Fatalf("unowned = %d, want 0: an address the set could never collect is not a collection no set took", got)
			}
			if state := r.p.CollectedState(); state.Idle != "reuse_inactive" || state.Active {
				t.Fatalf("state %+v, want inactive with idle reuse_inactive", state)
			}
		})
	}
}

func TestAPlainProducerNextToAnOwnReuseSetWhoseReuseCannotRunStillCollects(t *testing.T) {
	consumer := readyConsumer(true)
	r := newCollectReadyRig(t, consumer, readyProducer(), ownReuseProducer())
	r.w.getConfig().Queue.Mark = 0x48000
	r.p.collectedBase.Queue.Mark = 0x48000
	collectTwice(t, r)
	if r.collected() != 1 {
		t.Fatalf("%d addresses collected by the plain producer, want 1", r.collected())
	}
	if got := viewSet(r.w.getConfig(), consumer.Id).Targets.CollectedIPs; len(got) != 1 {
		t.Fatalf("the consumer holds %v, want the plain producer's address", got)
	}
}

func TestAnAddressCollectedForOwnReuseNeverReachesAConsumerAfterTheSetChanges(t *testing.T) {
	for name, edit := range map[string]func(*config.Config){
		"disabled": func(c *config.Config) { viewSet(c, "own-video").Enabled = false },
		"deleted": func(c *config.Config) {
			c.Sets = slices.DeleteFunc(c.Sets, func(s *config.SetConfig) bool { return s.Id == "own-video" })
		},
		"reuse off":   func(c *config.Config) { viewSet(c, "own-video").TCP.WSSizeReuse.Enabled = false },
		"collect off": func(c *config.Config) { viewSet(c, "own-video").TCP.IPBlockDetect.Enabled = false },
	} {
		t.Run(name, func(t *testing.T) {
			consumer := readyConsumer(true)
			r := newCollectReadyRig(t, consumer, ownReuseProducer())
			collectTwice(t, r)
			if r.collected() != 1 {
				t.Fatalf("setup: %d addresses collected, want 1", r.collected())
			}
			r.p.configMu.Lock()
			base := r.p.collectedBase.Origin().Clone()
			r.p.configMu.Unlock()
			next := base.Clone()
			edit(next)
			if err := r.p.UpdateConfig(next); err != nil {
				t.Fatal(err)
			}
			if got := viewSet(r.w.getConfig(), consumer.Id).Targets.CollectedIPs; len(got) != 0 {
				t.Fatalf("right after the save the consumer takes %v, which the set collected for its own reuse", got)
			}
			r.sweep(10 * time.Second)
			if got := viewSet(r.w.getConfig(), consumer.Id).Targets.CollectedIPs; len(got) != 0 {
				t.Fatalf("after the next pass the consumer takes %v, which the set collected for its own reuse", got)
			}
			if name == "deleted" {
				return
			}
			if err := r.p.UpdateConfig(base.Clone()); err != nil {
				t.Fatal(err)
			}
			if companion := viewSet(r.w.getConfig(), config.CompanionSetID("own-video")); companion == nil || len(companion.Targets.CollectedIPs) != 1 {
				t.Fatalf("with the set back in its mode its companion holds %v, want the address it collected", companion)
			}
		})
	}
}

func TestAPlainProducersAddressesStaySharedAfterItIsDisabled(t *testing.T) {
	consumer := readyConsumer(true)
	r := newCollectReadyRig(t, consumer, readyProducer())
	collectTwice(t, r)
	if r.collected() != 1 {
		t.Fatalf("setup: %d addresses collected, want 1", r.collected())
	}
	r.p.configMu.Lock()
	next := r.p.collectedBase.Origin().Clone()
	r.p.configMu.Unlock()
	for _, s := range next.Sets {
		if s.Id != consumer.Id {
			s.Enabled = false
		}
	}
	if err := r.p.UpdateConfig(next); err != nil {
		t.Fatal(err)
	}
	if got := viewSet(r.w.getConfig(), consumer.Id).Targets.CollectedIPs; len(got) != 1 {
		t.Fatalf("the consumer holds %v after the plain producer was disabled, want the shared pool as before", got)
	}
}

func helloTo(sport, dport uint16) []byte {
	raw := silentHelloFrom(sport)
	raw[22], raw[23] = byte(dport>>8), byte(dport)
	return raw
}

func TestAnOwnReuseSetWatchesNoClientHelloOffPort443(t *testing.T) {
	for _, own := range []bool{true, false} {
		var sets []*config.SetConfig
		producer := readyProducer()
		if own {
			producer = ownReuseProducer()
		} else {
			consumer := readyConsumer(false)
			consumer.TCP.WSSize = config.WSSizeConfig{Enabled: true, Window: 1, Scale: 1}
			consumer.TCP.WSSizeReuse.Enabled = true
			sets = append(sets, consumer)
		}
		producer.TCP.DPortFilter = "443,8443"
		producer.TCPPortRanges = config.ParsePortRanges("443,8443")
		r := newCollectReadyRig(t, append(sets, producer)...)
		r.w.getConfig().BuildTCPPortMap()
		if !r.w.getConfig().IsTCPPort(8443) {
			t.Fatal("setup: 8443 is not captured")
		}
		r.w.ProcessPacket(helloTo(42010, 8443))
		watched := r.watched(42010)
		r.hello(t, 42011)
		if own && watched {
			t.Error("a set that reuses its own addresses watches a ClientHello to port 8443, where its relay can never take the next connection")
		}
		if !own && !watched {
			t.Error("control: a plain Collect set no longer watches a ClientHello to port 8443")
		}
	}
}

func TestAPlainProducerNextToAnOwnReuseSetNamesTheMissingConsumer(t *testing.T) {
	buf := captureLog(t)
	r := newCollectReadyRig(t, readyProducer(), ownReuseProducer())
	collectTwice(t, r)
	if r.collected() != 0 {
		t.Fatal("setup: an address of the plain producer was collected without any set using collected IPs")
	}
	out := buf.String()
	if !strings.Contains(out, "not collected: no enabled set has Use collected IPs") {
		t.Fatalf("the log does not say that no set uses collected IPs:\n%s", out)
	}
	if strings.Contains(out, "set order, IP priority or routing") {
		t.Fatalf("the log blames set order, IP priority or routing while no set uses collected IPs:\n%s", out)
	}
}

func TestAFreshPoolStartsWithTheCompanion(t *testing.T) {
	cfg := config.NewConfig()
	cfg.ConfigPath = t.TempDir() + "/b4.json"
	cfg.Sets = []*config.SetConfig{ownReuseProducer()}
	copyBefore, dropBefore := dnsCopyCurrent.Load(), flowDropCurrent.Load()
	pool := NewPool(&cfg)
	t.Cleanup(func() {
		pool.Stop()
		dnsCopyCurrent.Store(copyBefore)
		flowDropCurrent.Store(dropBefore)
	})
	view := pool.Workers[0].getConfig()
	if viewSet(view, config.CompanionSetID("own-video")) == nil {
		t.Fatal("a fresh pool's workers start on the saved config without the companion, while the firewall already diverts to the companion's relay")
	}
	if pool.CollectedConfig(&cfg) != view {
		t.Fatal("the collected view handed to the firewall is not the one the workers hold")
	}
}

func TestCollectedStateNamesWhyCollectionIsIdle(t *testing.T) {
	plainProducer := func() *config.SetConfig { return readyProducer() }
	for _, c := range []struct {
		name   string
		sets   func() []*config.SetConfig
		edit   func(*config.Config, *Pool)
		active bool
		idle   string
	}{
		{"a producer and a consumer", func() []*config.SetConfig { return []*config.SetConfig{readyConsumer(true), plainProducer()} }, nil, true, ""},
		{"a producer alone", func() []*config.SetConfig { return []*config.SetConfig{plainProducer()} }, nil, false, "no_consumer"},
		{"a producer for itself", func() []*config.SetConfig { return []*config.SetConfig{ownReuseProducer()} }, nil, true, ""},
		{"a producer for itself without Reuse", func() []*config.SetConfig { return []*config.SetConfig{ownReuseProducer()} }, func(c *config.Config, _ *Pool) { c.Queue.Mark = 0x48000 }, false, "reuse_inactive"},
		{"TUN", func() []*config.SetConfig { return []*config.SetConfig{readyConsumer(true), plainProducer()} }, func(c *config.Config, _ *Pool) { c.Queue.Mode = "tun" }, false, "tun"},
		{"Skip setup", func() []*config.SetConfig { return []*config.SetConfig{readyConsumer(true), plainProducer()} }, func(c *config.Config, _ *Pool) { c.System.Tables.SkipSetup = true }, false, "skip_setup"},
		{"a Discovery run", func() []*config.SetConfig { return []*config.SetConfig{readyConsumer(true), plainProducer()} }, func(_ *config.Config, p *Pool) { p.collectedPaused = func() bool { return true } }, false, "discovery"},
		{"nothing collects", func() []*config.SetConfig { return []*config.SetConfig{readyConsumer(true)} }, nil, false, ""},
		{"no set at all", func() []*config.SetConfig { return nil }, nil, false, ""},
		{"TUN with nothing collecting", func() []*config.SetConfig { return []*config.SetConfig{readyConsumer(true)} }, func(c *config.Config, _ *Pool) { c.Queue.Mode = "tun" }, false, ""},
		{"a Collect set that uses collected IPs itself", func() []*config.SetConfig {
			p := readyProducer()
			p.Targets.UseCollectedIPs = true
			return []*config.SetConfig{p}
		}, nil, false, ""},
		{"a producer for itself under TUN", func() []*config.SetConfig { return []*config.SetConfig{ownReuseProducer()} }, func(c *config.Config, _ *Pool) { c.Queue.Mode = "tun" }, false, "tun"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newCollectReadyRig(t, c.sets()...)
			if c.edit != nil {
				c.edit(r.p.collectedBase, r.p)
			}
			state := r.p.CollectedState()
			if state.Active != c.active || state.Idle != c.idle {
				t.Fatalf("active=%v idle=%q, want active=%v idle=%q", state.Active, state.Idle, c.active, c.idle)
			}
			mc := metrics.GetMetricsCollector()
			r.p.collectedPass(r.start)
			if frame := mc.Hello().Collected; frame == nil || frame.Active != c.active || frame.Idle != c.idle {
				t.Fatalf("the dashboard frame carries %+v, want active=%v idle=%q", frame, c.active, c.idle)
			}
		})
	}
}
