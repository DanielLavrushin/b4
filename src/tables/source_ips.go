package tables

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

var routeSourceIPApplied = make(map[string]map[string][]string)

type routeSourceGuard struct {
	v6  bool
	set string
}

func routeBuildSourceSetNames(setID string) (string, string) {
	s := routeSanitizeSetID(setID)
	return "b4r_" + s + "_s4", "b4r_" + s + "_s6"
}

func routeSourceIPKey(set *config.SetConfig) string {
	if !set.HasSourceIPs() {
		return ""
	}
	return fmt.Sprint(set.SourceIPPrefixes())
}

func routeSourceIPEntries(set *config.SetConfig, v6 bool) []string {
	var entries []string
	for _, prefix := range set.SourceIPPrefixes() {
		if prefix.Addr().Is6() == v6 {
			entries = append(entries, prefix.String())
		}
	}
	return expandZeroPrefix(entries)
}

func routeSourceGuards(set *config.SetConfig, ipv4, ipv6 bool) []routeSourceGuard {
	if !set.HasSourceIPs() {
		return nil
	}
	s4, s6 := routeBuildSourceSetNames(set.Id)
	var guards []routeSourceGuard
	for _, g := range []struct {
		guard   routeSourceGuard
		enabled bool
	}{{routeSourceGuard{false, s4}, ipv4}, {routeSourceGuard{true, s6}, ipv6}} {
		if !g.enabled {
			continue
		}
		if len(routeSourceIPEntries(set, g.guard.v6)) == 0 {
			g.guard.set = ""
		}
		guards = append(guards, g.guard)
	}
	return guards
}

func (g routeSourceGuard) nftRule() string {
	switch {
	case g.set == "" && g.v6:
		return "meta nfproto ipv6 return"
	case g.set == "":
		return "meta nfproto ipv4 return"
	case g.v6:
		return "ip6 saddr != @" + g.set + " return"
	}
	return "ip saddr != @" + g.set + " return"
}

func (g routeSourceGuard) iptArgs() []string {
	if g.set == "" {
		return []string{"-j", "RETURN"}
	}
	return []string{"-m", "set", "!", "--match-set", g.set, "src", "-j", "RETURN"}
}

func (g routeSourceGuard) iptListed(line string) bool {
	fields := strings.Fields(line)
	n := len(fields)
	if n < 8 || fields[2] != "RETURN" {
		return false
	}
	if g.set == "" {
		return n <= 9 && (fields[3] == "all" || fields[3] == "0") && fields[n-4] == "*" && fields[n-3] == "*" &&
			routeAnyAddress(fields[n-2]) && routeAnyAddress(fields[n-1])
	}
	for i := 3; i+3 < n; i++ {
		if fields[i] == "!" && fields[i+1] == "match-set" && fields[i+2] == g.set && fields[i+3] == "src" {
			return true
		}
	}
	return false
}

func routeAnyAddress(field string) bool {
	return field == "0.0.0.0/0" || field == "::/0"
}

const routeSourceIPUnrestored = "\x00unrestored"

func routeSourceIPSnapshot(id string) map[string][]string {
	return maps.Clone(routeSourceIPApplied[id])
}

func routeRestoreSourceIPs(be routeBackend, id string, before map[string][]string) bool {
	applied := routeSourceIPApplied[id]
	restored := true
	for _, name := range slices.Sorted(maps.Keys(applied)) {
		want, kept := before[name]
		switch {
		case !kept:
			be.flushIPSet(name)
			be.destroyIPSet(name)
			delete(applied, name)
		case !slices.Equal(applied[name], want):
			if err := routeFillSourceSet(be, name, applied[name], want); err != nil {
				log.Warnf("Routing: could not put back the source IP addresses in %s after a failed rebuild: %v", name, err)
				applied[name] = append(slices.Clone(want), routeEntriesGone(applied[name], want)...)
				restored = false
				continue
			}
			applied[name] = want
		}
	}
	if len(applied) == 0 {
		delete(routeSourceIPApplied, id)
	}
	return restored
}

func routePrepareSourceIPs(be routeBackend, cfg *config.Config, set *config.SetConfig) error {
	applied := routeSourceIPApplied[set.Id]
	if applied == nil {
		applied = make(map[string][]string, 2)
	}
	defer func() {
		if len(applied) == 0 {
			delete(routeSourceIPApplied, set.Id)
		} else {
			routeSourceIPApplied[set.Id] = applied
		}
	}()
	for _, guard := range routeSourceGuards(set, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled) {
		if guard.set == "" {
			continue
		}
		entries := routeSourceIPEntries(set, guard.v6)
		if err := be.ensureIPSet(guard.set, guard.v6); err != nil {
			return err
		}
		prev := applied[guard.set]
		if err := routeFillSourceSet(be, guard.set, prev, entries); err != nil {
			applied[guard.set] = append(slices.Clone(entries), routeEntriesGone(prev, entries)...)
			return fmt.Errorf("load the source IP addresses of set %q into %s: %w", set.Name, guard.set, err)
		}
		applied[guard.set] = entries
	}
	return nil
}

func routeFillSourceSet(be routeBackend, name string, prev, entries []string) error {
	if be.name() == backendNFTables && !slices.Equal(prev, entries) {
		_, err := runNftStdin("flush set inet " + routeNftTable + " " + name + "\n" + routeNftElementScript("add", name, entries))
		if err == nil {
			return nil
		}
		log.Tracef("routing: replacing the elements of %s in one script failed (%s), flushing and refilling it", name, routeNftScriptError(err))
		be.flushIPSet(name)
	}
	if failed := be.addElements(name, entries, 0); len(failed) > 0 {
		return fmt.Errorf("%d of %d prefixes refused (%s)", len(failed), len(entries), strings.Join(failed, ", "))
	}
	gone := routeEntriesGone(prev, entries)
	if be.name() == backendNFTables || len(gone) == 0 {
		return nil
	}
	if stuck := be.delElements(name, gone); len(stuck) > 0 {
		return fmt.Errorf("removed prefixes stayed in the set (%s)", strings.Join(stuck, ", "))
	}
	return nil
}

func routeRetireSourceIPSets(be routeBackend, cfg *config.Config, set *config.SetConfig) {
	applied := routeSourceIPApplied[set.Id]
	if len(applied) == 0 {
		return
	}
	wanted := make(map[string]bool, 2)
	for _, guard := range routeSourceGuards(set, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled) {
		wanted[guard.set] = true
	}
	for _, name := range slices.Sorted(maps.Keys(applied)) {
		if wanted[name] {
			continue
		}
		be.flushIPSet(name)
		be.destroyIPSet(name)
		delete(applied, name)
	}
	if len(applied) == 0 {
		delete(routeSourceIPApplied, set.Id)
	}
}

func routeDropSourceIPSets(be routeBackend, setID string) {
	for _, name := range slices.Sorted(maps.Keys(routeSourceIPApplied[setID])) {
		be.flushIPSet(name)
		be.destroyIPSet(name)
	}
	delete(routeSourceIPApplied, setID)
}

func routeSourceIPGuard(be routeBackend, cfg *config.Config, set *config.SetConfig, chain, table string) error {
	for _, guard := range routeSourceGuards(set, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled) {
		var args []string
		if be.name() == backendNFTables {
			args = append([]string{"nft", "add", "rule", "inet", routeNftTable, chain}, strings.Fields(guard.nftRule())...)
		} else {
			cmd := iptCmdFor(guard.v6, isLegacyIptBackend(be))
			if !hasBinary(cmd) {
				continue
			}
			args = append([]string{cmd, "-w", "-t", table, "-A", chain}, guard.iptArgs()...)
		}
		if !runLogged("routing: source IP guard "+chain, args...) {
			return fmt.Errorf("install source IP restriction for set %q in %s", set.Name, chain)
		}
	}
	return nil
}

func routeSourceGuardChains(st routeState, table string) []string {
	var chains []string
	for _, chain := range routeStateChains(st) {
		if chain.table != "nat" && (table == "" || chain.table == table) {
			chains = append(chains, chain.chain)
		}
	}
	return chains
}

func routeNftChainRules(out string) map[string]map[string]bool {
	rules := make(map[string]map[string]bool)
	chain := ""
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "chain "):
			chain = strings.TrimSpace(strings.TrimSuffix(line[len("chain "):], "{"))
			rules[chain] = make(map[string]bool)
		case line == "}":
			chain = ""
		case chain != "":
			rules[chain][line] = true
		}
	}
	return rules
}

func routeNftSourceGuardsPresent(cfg *config.Config, st routeState, rules func() map[string]map[string]bool) bool {
	guards := routeSourceGuards(st.set, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled)
	if len(guards) == 0 {
		return true
	}
	listed := rules()
	for _, chain := range routeSourceGuardChains(st, "") {
		for _, guard := range guards {
			if !listed[chain][guard.nftRule()] {
				log.Tracef("Routing: chain %s lost its source IP guard %q", chain, guard.nftRule())
				return false
			}
		}
	}
	return true
}

func routeIptSourceGuardsPresent(cfg *config.Config, st routeState, table string, v6 bool, chains map[string]iptChainInfo) bool {
	for _, guard := range routeSourceGuards(st.set, cfg.Queue.IPv4Enabled, cfg.Queue.IPv6Enabled) {
		if guard.v6 != v6 {
			continue
		}
		for _, chain := range routeSourceGuardChains(st, table) {
			if !slices.ContainsFunc(chains[chain].rules, guard.iptListed) {
				log.Tracef("Routing: chain %s lost its source IP guard on %v", chain, guard.iptArgs())
				return false
			}
		}
	}
	return true
}
