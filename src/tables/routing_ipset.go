package tables

import (
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

const routeIPSetRecheck = 10 * time.Minute

type routeIPSetVerdict struct {
	detail string
	cfg    *config.Config
	at     time.Time
}

var (
	routeIPSetGap     routeIPSetVerdict
	routeIPSetWorks   string
	routeIPSetWarned  string
	routeIPSetBlocked atomic.Bool
	routeIPSetProbe   = routeIPSetKernelProbe
)

func routeIPSetKernelProbe(cfg *config.Config, be *routeIptBackend) (detail string, known bool) {
	var bins []string
	if cfg.Queue.IPv4Enabled {
		bins = append(bins, be.ipt4())
	}
	if cfg.Queue.IPv6Enabled {
		bins = append(bins, be.ipt6())
	}
	loadKernelModuleList("xt_set")
	im := NewIPTablesManager(cfg, be.legacy)
	for _, bin := range bins {
		if !hasBinary(bin) {
			continue
		}
		err := ipsetMatchProbe(im, bin)
		switch {
		case err == nil:
			return "", true
		case ipsetProbeTransient(err) || errors.Is(err, errNoProbeChain) || errors.Is(err, errProbeChainGone):
			return "", false
		case detail == "":
			detail = err.Error()
		}
	}
	return detail, detail != ""
}

func ipsetProbeTransient(err error) bool {
	msg := strings.ToLower(err.Error())
	return dscpIptProbeBusy(err) || strings.Contains(msg, "cannot allocate memory") || strings.Contains(msg, "memory allocation problem")
}

func ipsetTableFull(text string) bool {
	return strings.Contains(strings.ToLower(text), "maximal number of sets reached")
}

func routeIPSetGapKnown(be routeBackend, cfg *config.Config) string {
	if _, ipt := be.(*routeIptBackend); !ipt || routeIPSetGap.detail == "" || routeIPSetGap.cfg != cfg || time.Since(routeIPSetGap.at) >= routeIPSetRecheck {
		return ""
	}
	return routeIPSetGap.detail
}

func routeIPSetGapAfterFailure(be routeBackend, cfg *config.Config) string {
	ipt, ok := be.(*routeIptBackend)
	if !ok || routeIPSetWorks == be.name() {
		return ""
	}
	detail, known := routeIPSetProbe(cfg, ipt)
	switch {
	case !known:
		return ""
	case detail == "":
		routeIPSetWorks = be.name()
		return ""
	}
	routeIPSetGap = routeIPSetVerdict{detail: detail, cfg: cfg, at: time.Now()}
	return detail
}

func routeNoteIPSetGap(be routeBackend, attempt time.Time, detail string) {
	routeClearSyncRetry()
	since := routeSyncOutcome.since
	if since.IsZero() {
		since = attempt
	}
	routeSyncOutcome = routeSyncReport{ipsetGap: detail, since: since, attempt: attempt}
	routeIPSetBlocked.Store(true)
	key := be.name() + "|" + detail
	if routeIPSetWarned == key {
		log.Tracef("Routing: the sets with routing turned on still cannot install, because %s", detail)
		return
	}
	routeIPSetWarned = key
	log.Warnf("Routing: no set with routing turned on can install, because %s, and routing through %s needs ipsets. b4 checks again after a settings change or a restart; System Info shows it under Firewall", detail, be.name())
}

func routeForgetIPSetGap() {
	routeIPSetBlocked.Store(false)
	if routeIPSetWarned == "" || len(routeRuleCache) == 0 {
		return
	}
	routeIPSetWarned = ""
	routeIPSetGap = routeIPSetVerdict{}
	log.Infof("Routing: ipsets work in this kernel now, so the sets with routing turned on install again")
}
