package tables

import (
	"bytes"
	"io"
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

	routeWarnNoDestination(unresolved)
	routeWarnNoDestination(unresolved)
	routeWarnNoDestination(empty)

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
	var view *config.SetConfig
	for _, set := range cfg.WithCollectedIPs(nil).RoutingSets() {
		if set.Id == consumer.Id {
			view = set
		}
	}
	if view == nil || view.Routing.Mode != config.RoutingModeWSReuse || len(view.TargetIPs()) != 0 {
		t.Fatalf("setup: want the consumer's reuse routing view with nothing resolved, got %+v", view)
	}
	t.Cleanup(func() { routeForgetNoDestinationWarning(view.Id) })
	routeWarnNoDestination(view)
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
	var companion *config.SetConfig
	for _, set := range cfg.WithCollectedIPs(nil).RoutingSets() {
		if set.Id == config.CompanionSetID(producer.Id) {
			companion = set
		}
	}
	if companion == nil || companion.Routing.Mode != config.RoutingModeWSReuse || len(companion.TargetIPs()) != 0 {
		t.Fatalf("setup: want the companion's reuse routing view with an empty pool, got %+v", companion)
	}
	t.Cleanup(func() { routeForgetNoDestinationWarning(companion.Id) })
	routeWarnNoDestination(companion)
	if out := buf.String(); strings.Contains(out, "'Video'") {
		t.Fatalf("an empty pool of collected addresses is reported as a routing set without a destination, for a set with routing off:\n%s", out)
	}
}
