package watchdog

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/discovery"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/tables"
	"github.com/google/uuid"
)

var (
	ErrBaselineWorks    = errors.New("the domain loads without a bypass")
	errUnconfirmed      = errors.New("the strategy discovery found did not pass confirmation")
	errUnresolved       = errors.New("the domain does not resolve, no strategy was tested")
	errBadLink          = errors.New("the link answers an HTTP error without any strategy, no strategy was tested")
	errDSCPRulesPending = errors.New("b4 is still applying its DSCP rules, which decide the network path of the set's traffic")

	dscpStampNow = tables.DiscoveryDSCPStamp
)

func dscpPathMoved(cfg *config.Config, set, tested *config.SetConfig, path *config.DSCPPath) error {
	change, err := discovery.DSCPPathChanged(cfg, set, tested, path, dscpStampNow)
	switch {
	case errors.Is(err, discovery.ErrDSCPRulesPending):
		return errDSCPRulesPending
	case err != nil:
		return err
	case change != nil:
		return change
	}
	return nil
}

type domainWithSet struct {
	domain string
	set    *config.SetConfig
	port   uint16
}

func applyBatchResults(cfg *config.Config, domains []string, ports map[string]uint16, suite *discovery.CheckSuite, saveFunc func(*config.Config) error) map[string]error {
	results := make(map[string]error)

	var successful []domainWithSet
	for _, input := range domains {
		domainKey := ExtractDomain(input)
		dr, ok := suite.DomainDiscoveryResults[domainKey]
		if ok && dr.Outcome == discovery.OutcomeUnresolved {
			results[input] = errUnresolved
			continue
		}
		if ok && dr.Outcome == discovery.OutcomeBadLink {
			results[input] = errBadLink
			continue
		}
		if !ok || !dr.BestSuccess {
			results[input] = fmt.Errorf("no working config found")
			continue
		}
		if dr.BaselineWorks {
			results[input] = ErrBaselineWorks
			continue
		}
		set, confirmed := winnerSetFor(suite, domainKey, dr)
		if set == nil {
			results[input] = fmt.Errorf("best preset has no set config")
			continue
		}
		if !confirmed {
			results[input] = errUnconfirmed
			continue
		}
		successful = append(successful, domainWithSet{domain: input, set: set, port: ports[input]})
	}

	var applied []domainWithSet
	for _, group := range groupBySet(successful) {
		var ready []domainWithSet
		for _, ds := range group {
			if err := dscpPathMoved(cfg, healTarget(cfg, ds), ds.set, suite.DSCPPath); err != nil {
				results[ds.domain] = err
				continue
			}
			ready = append(ready, ds)
		}
		if len(ready) == 0 {
			continue
		}
		if err := applyGroup(cfg, ready, suite.DSCPPath); err != nil {
			for _, ds := range ready {
				results[ds.domain] = err
			}
			continue
		}
		applied = append(applied, ready...)
	}

	if len(applied) == 0 {
		return results
	}

	if err := saveFunc(cfg); err != nil {
		for _, ds := range applied {
			results[ds.domain] = err
		}
		return results
	}

	return results
}

func winnerSetFor(suite *discovery.CheckSuite, domainKey string, dr *discovery.DomainDiscoveryResult) (*config.SetConfig, bool) {
	for _, group := range suite.StrategyGroups {
		if group.Set == nil || !slices.Contains(group.Domains, domainKey) {
			continue
		}
		return group.Set, presetConfirmed(dr, group.WinnerPreset)
	}
	if best, ok := dr.Results[dr.BestPreset]; ok && best.Set != nil {
		return best.Set, !dr.Unconfirmed
	}
	return nil, false
}

func presetConfirmed(dr *discovery.DomainDiscoveryResult, name string) bool {
	r := dr.Results[name]
	return r != nil && r.ConfirmTries > 0 && r.Confirmed >= r.ConfirmTries
}

func groupBySet(items []domainWithSet) [][]domainWithSet {
	var groups [][]domainWithSet
	type target struct {
		set  *config.SetConfig
		port uint16
	}
	index := make(map[target]int)
	for _, item := range items {
		key := target{item.set, item.port}
		if i, ok := index[key]; ok {
			groups[i] = append(groups[i], item)
			continue
		}
		index[key] = len(groups)
		groups = append(groups, []domainWithSet{item})
	}
	return groups
}

func listingSet(cfg *config.Config, domains []string, port uint16) *config.SetConfig {
	var first *config.SetConfig
	for _, set := range cfg.Sets {
		if !set.Enabled || set.Routing.Enabled || !setListsAnyDomain(set, domains) {
			continue
		}
		if set.MatchesTCPDPort(port) {
			return set
		}
		if first == nil {
			first = set
		}
	}
	return first
}

func newHealSet(domains []string, refSet *config.SetConfig) config.SetConfig {
	newSet := config.NewSetConfig()
	newSet.Id = uuid.New().String()
	newSet.Name = "watchdog-" + domains[0]
	newSet.Enabled = true
	newSet.Targets.SNIDomains = domains
	newSet.Targets.DomainsToMatch = domains
	newSet.AdoptStrategy(refSet)
	newSet.DSCP = refSet.DSCP
	newSet.Targets.IPVersion = refSet.Targets.IPVersion
	return newSet
}

func healTarget(cfg *config.Config, ds domainWithSet) *config.SetConfig {
	domains := []string{ExtractDomain(ds.domain)}
	if set := listingSet(cfg, domains, ds.port); set != nil {
		return set
	}
	set := newHealSet(domains, ds.set)
	return &set
}

func applyGroup(cfg *config.Config, group []domainWithSet, path *config.DSCPPath) error {
	groupDomains := make([]string, len(group))
	for i, ds := range group {
		groupDomains[i] = ExtractDomain(ds.domain)
	}
	refSet := group[0].set

	if existingSet := listingSet(cfg, groupDomains, group[0].port); existingSet != nil {
		if err := dscpPathMoved(cfg, existingSet, refSet, path); err != nil {
			return err
		}
		changes := describeSetChanges(existingSet, refSet)

		existingSet.AdoptStrategy(refSet)

		for _, domain := range groupDomains {
			if !domainInSNIList(existingSet.Targets.SNIDomains, domain) {
				existingSet.Targets.SNIDomains = append(existingSet.Targets.SNIDomains, domain)
				existingSet.Targets.DomainsToMatch = append(existingSet.Targets.DomainsToMatch, domain)
			}
		}

		if len(changes) == 0 {
			log.Infof("[WATCHDOG] %s: set %q already matched the discovered strategy, left unchanged",
				strings.Join(groupDomains, ", "), existingSet.Name)
		} else {
			log.Infof("[WATCHDOG] %s: adopted the discovered strategy into set %q (%s)",
				strings.Join(groupDomains, ", "), existingSet.Name, strings.Join(changes, ", "))
		}
		return nil
	}

	newSet := newHealSet(groupDomains, refSet)
	if err := dscpPathMoved(cfg, &newSet, refSet, path); err != nil {
		return err
	}
	cfg.Sets = append([]*config.SetConfig{&newSet}, cfg.Sets...)
	log.Infof("[WATCHDOG] %s: created set %q (strategy: %s)",
		strings.Join(groupDomains, ", "), newSet.Name, refSet.Fragmentation.Strategy)
	return nil
}

// describeSetChanges lists the fields the discovered strategy will overwrite, so
// the log says what a heal actually did to a hand-tuned set rather than just
// naming the fragmentation strategy.
func describeSetChanges(old, next *config.SetConfig) []string {
	var changes []string

	add := func(field string, from, to any) {
		if fmt.Sprint(from) == fmt.Sprint(to) {
			return
		}
		changes = append(changes, fmt.Sprintf("%s %v -> %v", field, from, to))
	}

	add("fragmentation.strategy", old.Fragmentation.Strategy, next.Fragmentation.Strategy)
	add("fragmentation.sni_position", old.Fragmentation.SNIPosition, next.Fragmentation.SNIPosition)
	add("fragmentation.tlsrec_pos", old.Fragmentation.TLSRecordPosition, next.Fragmentation.TLSRecordPosition)
	add("fragmentation.combo.shuffle_mode", old.Fragmentation.Combo.ShuffleMode, next.Fragmentation.Combo.ShuffleMode)
	add("fragmentation.combo.first_delay_ms", old.Fragmentation.Combo.FirstDelayMs, next.Fragmentation.Combo.FirstDelayMs)
	add("faking.strategy", old.Faking.Strategy, next.Faking.Strategy)
	add("faking.ttl", old.Faking.TTL, next.Faking.TTL)
	add("faking.sni_type", old.Faking.SNIType, next.Faking.SNIType)
	add("faking.sni_seq_length", old.Faking.SNISeqLength, next.Faking.SNISeqLength)
	add("faking.tcp_md5", old.Faking.TCPMD5, next.Faking.TCPMD5)
	add("faking.tls_mod", strings.Join(old.Faking.TLSMod, "+"), strings.Join(next.Faking.TLSMod, "+"))
	add("tcp.seg2delay", old.TCP.Seg2Delay, next.TCP.Seg2Delay)
	add("tcp.conn_bytes_limit", old.TCP.ConnBytesLimit, next.TCP.ConnBytesLimit)
	add("tcp.desync.mode", old.TCP.Desync.Mode, next.TCP.Desync.Mode)
	add("tcp.wssize", wssizeLabel(old.TCP.WSSize), wssizeLabel(next.TCP.WSSize))

	return changes
}

func wssizeLabel(ws config.WSSizeConfig) string {
	if summary := ws.Summary(); summary != "" {
		return summary
	}
	return config.ConfigOff
}

func normalizeDomain(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func setListsAnyDomain(set *config.SetConfig, domains []string) bool {
	for _, rawSNI := range set.Targets.SNIDomains {
		sni := normalizeDomain(rawSNI)
		if sni == "" {
			continue
		}
		for _, rawDomain := range domains {
			domain := normalizeDomain(rawDomain)
			if domain == "" {
				continue
			}
			if sni == domain || (len(domain) > len(sni) && strings.HasSuffix(domain, "."+sni)) {
				return true
			}
		}
	}
	return false
}

func setContainsAnyDomain(set *config.SetConfig, domains []string) bool {
	matchList := set.Targets.DomainsToMatch
	if len(matchList) == 0 {
		matchList = set.Targets.SNIDomains
	}
	for _, rawTarget := range matchList {
		target := normalizeDomain(rawTarget)
		if target == "" {
			continue
		}
		for _, rawDomain := range domains {
			domain := normalizeDomain(rawDomain)
			if domain == "" {
				continue
			}
			if target == domain || domainMatchesSuffix(domain, target) {
				return true
			}
		}
	}
	return false
}

func domainMatchesSuffix(domain, target string) bool {
	if len(domain) > len(target) && strings.HasSuffix(domain, "."+target) {
		return true
	}
	if len(target) > len(domain) && strings.HasSuffix(target, "."+domain) {
		return true
	}
	return false
}

func domainInSNIList(sniList []string, domain string) bool {
	target := normalizeDomain(domain)
	for _, sni := range sniList {
		if normalizeDomain(sni) == target {
			return true
		}
	}
	return false
}
