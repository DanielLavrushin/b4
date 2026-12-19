package tables

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
)

var routeCollectedApplied = make(map[string]map[string][]string)

func routePrepareCollected(be routeBackend, cfg *config.Config, set *config.SetConfig, st routeState) error {
	prev := routeCollectedApplied[st.setID]
	next := make(map[string][]string, 2)
	var failure error
	for _, family := range []struct {
		v6      bool
		enabled bool
		name    string
	}{{false, st.ipv4, st.setV4}, {true, st.ipv6, st.setV6}} {
		name := family.name + "c"
		recorded, wasRecorded := prev[name]
		if !set.Targets.UseCollectedIPs || !family.enabled {
			if !wasRecorded {
				continue
			}
			if len(recorded) > 0 {
				routeDropCollectedSet(be, name, false)
			}
			next[name] = nil
			continue
		}
		if failure != nil {
			if wasRecorded {
				next[name] = recorded
			}
			continue
		}
		if err := routeEnsureCollectedSet(be, name, family.v6); err != nil {
			if wasRecorded {
				next[name] = recorded
			}
			failure = err
			continue
		}
		entries := routeCollectedFamilyEntries(set, family.v6)
		next[name] = entries
		if gone := routeEntriesGone(recorded, entries); len(gone) > 0 {
			if stuck := be.delElements(name, gone); len(stuck) > 0 {
				next[name] = append(slices.Clone(entries), stuck...)
				failure = fmt.Errorf("collected guard removal failed for %s", set.Name)
			}
		}
		if failed := be.addElements(name, entries, 0); len(failed) > 0 {
			failure = fmt.Errorf("collected guard membership failed for %s", set.Name)
		}
	}
	if len(next) == 0 {
		delete(routeCollectedApplied, st.setID)
	} else {
		routeCollectedApplied[st.setID] = next
	}
	return failure
}

func routeEnsureCollectedSet(be routeBackend, name string, v6 bool) error {
	if plain, ok := be.(interface {
		ensureCollectedSet(name string, v6 bool) error
	}); ok {
		return plain.ensureCollectedSet(name, v6)
	}
	return be.ensureIPSet(name, v6)
}

func routeDropCollectedSet(be routeBackend, name string, destroy bool) {
	if _, ok := be.(*routeNftBackend); ok {
		runLogged("routing: flush set "+name, "nft", "flush", "set", "inet", routeNftTable, name)
		if destroy {
			runLogged("routing: delete set "+name, "nft", "delete", "set", "inet", routeNftTable, name)
		}
		return
	}
	be.flushIPSet(name)
	if destroy {
		be.destroyIPSet(name)
	}
}

func routeCollectedFamilyEntries(set *config.SetConfig, v6 bool) []string {
	version := uint8(4)
	if v6 {
		version = 6
	}
	var entries []string
	for _, raw := range set.Targets.CollectedIPs {
		ip, err := netip.ParseAddr(raw)
		if err == nil && ip.Is6() == v6 && set.MatchesIPVersion(version) {
			entries = append(entries, raw)
		}
	}
	return entries
}

type routeCollectedGuardChain struct {
	chain   string
	sources []string
}

var (
	routeCollectedConnmarkMu     sync.Mutex
	routeCollectedConnmarkProbed = make(map[bool][]string)
	routeCollectedConnmarkWarned sync.Map
)

func routeProbeCollectedConnmark(be routeBackend, sets map[string]*config.SetConfig) {
	ipt, ok := be.(*routeIptBackend)
	if !ok {
		return
	}
	for _, id := range slices.Sorted(maps.Keys(sets)) {
		set := sets[id]
		if !set.Targets.UseCollectedIPs || config.RoutingIsBlock(set.Routing.Mode) {
			continue
		}
		missing, _ := routeCollectedConnmarkMissing(ipt.legacy)
		if len(missing) == 0 {
			return
		}
		if _, warned := routeCollectedConnmarkWarned.LoadOrStore(id, true); !warned {
			log.Warnf("Routing: set '%s' uses collected IPs, but this firewall has no connmark match or CONNMARK target (%s), so b4 cannot leave the connections already open to an address on their old route when the address is collected: they move to the set's route as well. %s",
				set.Name, strings.Join(missing, ", "), kmodMissingHint(missing))
		}
	}
}

func routeCollectedConnmarkMissing(legacy bool) ([]string, bool) {
	routeCollectedConnmarkMu.Lock()
	defer routeCollectedConnmarkMu.Unlock()
	if missing, ok := routeCollectedConnmarkProbed[legacy]; ok {
		return missing, true
	}
	missing, probed := connmarkMissingIpt(legacy)
	if probed {
		routeCollectedConnmarkProbed[legacy] = missing
	}
	return missing, probed
}

func routeCollectedConnmarkUsable(legacy bool) bool {
	routeCollectedConnmarkMu.Lock()
	defer routeCollectedConnmarkMu.Unlock()
	return len(routeCollectedConnmarkProbed[legacy]) == 0
}

func routeForgetCollectedConnmarkWarning(setID string) {
	routeCollectedConnmarkWarned.Delete(setID)
}

func routeForgetCollectedConnmark() {
	routeCollectedConnmarkMu.Lock()
	routeCollectedConnmarkProbed = make(map[bool][]string)
	routeCollectedConnmarkMu.Unlock()
	routeCollectedConnmarkWarned.Range(func(id, _ any) bool {
		routeCollectedConnmarkWarned.Delete(id)
		return true
	})
}

func routeCollectedGuardChains(be routeBackend, st routeState) []routeCollectedGuardChain {
	if !st.collected {
		return nil
	}
	if ipt, ok := be.(*routeIptBackend); ok && !config.RoutingIsBlock(st.mode) && !routeCollectedConnmarkUsable(ipt.legacy) {
		return nil
	}
	if !config.RoutingIsBlock(st.mode) && !config.RoutingUsesTProxy(st.mode) && !routeCTMarkIsHeld() {
		return nil
	}
	pre := routeCollectedGuardChain{chain: st.chainPre, sources: st.sources}
	if config.RoutingIsBlock(st.mode) || config.RoutingUsesTProxy(st.mode) && st.srcScoped {
		return []routeCollectedGuardChain{pre}
	}
	return []routeCollectedGuardChain{pre, {chain: st.chainOut}}
}

func routeCollectedGuardOn(be routeBackend, st routeState, chain string) (routeCollectedGuardChain, bool) {
	for _, guard := range routeCollectedGuardChains(be, st) {
		if guard.chain == chain {
			return guard, true
		}
	}
	return routeCollectedGuardChain{}, false
}

func routeCollectedGuard(be routeBackend, cfg *config.Config, set *config.SetConfig, st routeState, chain string) error {
	guard, on := routeCollectedGuardOn(be, st, chain)
	if !on {
		return nil
	}
	return routeCollectedGuardFor(be, cfg, set, st, guard)
}

func routeCollectedGuardFor(be routeBackend, cfg *config.Config, set *config.SetConfig, st routeState, guard routeCollectedGuardChain) error {
	return routeCollectedGuardRules(be, cfg, set, st, guard.chain, guard.sources, func(args []string) error { _, err := run(args...); return err })
}

func routeCollectedGuardRules(be routeBackend, cfg *config.Config, set *config.SetConfig, st routeState, chain string, sources []string, emit func([]string) error) error {
	if !set.Targets.UseCollectedIPs {
		return nil
	}
	if len(sources) == 0 {
		sources = []string{""}
	}
	proxy := config.RoutingUsesTProxy(st.mode)
	udpTag := proxy && chain == st.chainPre && set.Routing.Upstream.UDP && st.udpPorts == "" && len(proxyModePorts(st.mode)) == 0
	nftRestored := make(map[string]bool, len(sources))
	for _, family := range []struct {
		v6      bool
		enabled bool
		name    string
	}{{false, st.ipv4, st.setV4}, {true, st.ipv6, st.setV6}} {
		if !family.enabled {
			continue
		}
		for _, src := range sources {
			mark := st.mark
			if proxy && chain == st.chainOut {
				mark |= config.RouterOwnProxyMarkBit
			}
			if be.name() == backendNFTables {
				field := "ip"
				if family.v6 {
					field = "ip6"
				}
				scope := []string{"nft", "add", "rule", "inet", routeNftTable, chain}
				if src != "" {
					scope = append(scope, "iifname", fmt.Sprintf("%q", src))
				}
				var ports []string
				if proxy {
					ports = proxyNftPorts(proxyModePorts(st.mode))
				}
				base := append(append(append([]string{}, scope...), field, "daddr", "@"+family.name+"c"), ports...)
				if proxy {
					args := append(append([]string{}, base...), "meta", "l4proto", "tcp", "tcp", "flags", "&", "(syn|ack)", "==", "syn", "ct", "state", "new", "ct", "mark", "set", "ct", "mark", "&", fmt.Sprintf("0x%x", ^routeSetMarkMask), "or", fmt.Sprintf("0x%x", st.mark))
					if err := emit(args); err != nil {
						return err
					}
					if udpTag {
						args = append(append([]string{}, base...), "meta", "l4proto", "udp")
						if st.quicReject {
							args = append(args, "udp", "dport", "!=", strconv.Itoa(quicRejectPort))
						}
						args = append(args, "ct", "state", "new", "ct", "mark", "set", "ct", "mark", "&", fmt.Sprintf("0x%x", ^routeSetMarkMask), "or", fmt.Sprintf("0x%x", st.mark))
						if err := emit(args); err != nil {
							return err
						}
					}
					if !nftRestored[src] && (family.v6 || !st.ipv6) {
						nftRestored[src] = true
						args = append(append(append([]string{}, scope...), ports...), "ct", "direction", "original", "ct", "mark", "&", fmt.Sprintf("0x%x", routeSetMarkMask), "==", fmt.Sprintf("0x%x", st.mark), "meta", "mark", "set", fmt.Sprintf("0x%x", mark))
						if err := emit(args); err != nil {
							return err
						}
					}
				}
				args := append(append([]string{}, base...), "ct", "state", "!=", "new", "ct", "mark", "&", fmt.Sprintf("0x%x", routeSetMarkMask), "!=", fmt.Sprintf("0x%x", st.mark), "counter", "return")
				if config.RoutingIsBlock(st.mode) {
					args = append(append([]string{}, base...), "ct", "state", "!=", "new", "counter", "return")
				}
				if err := emit(args); err != nil {
					return err
				}
			} else {
				ipt, ok := be.(*routeIptBackend)
				if !ok {
					return fmt.Errorf("unsupported collected backend")
				}
				if !hasBinary(ipt.iptFor(family.v6)) {
					continue
				}
				tableName := "mangle"
				if config.RoutingIsBlock(st.mode) {
					tableName = "filter"
				}
				scope := []string{ipt.iptFor(family.v6), "-w", "-t", tableName, "-A", chain}
				if src != "" {
					scope = append(scope, "-i", src)
				}
				var ports []string
				if proxy {
					if modePorts := proxyModePorts(st.mode); len(modePorts) > 0 {
						ports = append([]string{"-p", "tcp"}, proxyIptPorts(modePorts)...)
					}
				}
				base := append(append(append([]string{}, scope...), "-m", "set", "--match-set", family.name+"c", "dst"), ports...)
				if proxy {
					tagBase := append([]string{}, base...)
					if len(ports) == 0 {
						tagBase = append(tagBase, "-p", "tcp")
					}
					args := append(tagBase, "--syn", "-m", "conntrack", "--ctstate", "NEW", "-j", "CONNMARK", "--set-xmark", fmt.Sprintf("0x%x/0x%x", st.mark, routeSetMarkMask))
					if err := emit(args); err != nil {
						return err
					}
					if udpTag {
						args = append(append([]string{}, base...), "-p", "udp")
						if st.quicReject {
							args = append(args, "!", "--dport", strconv.Itoa(quicRejectPort))
						}
						args = append(args, "-m", "conntrack", "--ctstate", "NEW", "-j", "CONNMARK", "--set-xmark", fmt.Sprintf("0x%x/0x%x", st.mark, routeSetMarkMask))
						if err := emit(args); err != nil {
							return err
						}
					}
					args = append(append(append([]string{}, scope...), ports...), "-m", "conntrack", "--ctdir", "ORIGINAL", "-m", "connmark", "--mark", fmt.Sprintf("0x%x/0x%x", st.mark, routeSetMarkMask), "-j", "MARK", "--set-xmark", fmt.Sprintf("0x%x/0x%x", mark, routeProxyMarkMask))
					if err := emit(args); err != nil {
						return err
					}
				}
				args := append(append([]string{}, base...), "-m", "conntrack", "!", "--ctstate", "NEW", "-m", "connmark", "!", "--mark", fmt.Sprintf("0x%x/0x%x", st.mark, routeSetMarkMask), "-j", "RETURN")
				if config.RoutingIsBlock(st.mode) {
					args = append(append([]string{}, base...), "-m", "conntrack", "!", "--ctstate", "NEW", "-j", "RETURN")
				}
				if err := emit(args); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func routeCollectedGuardLine(line string) bool {
	return strings.Contains(line, "_v4c dst") || strings.Contains(line, "_v6c dst")
}

func CollectedTargetsReady(cfg *config.Config) error {
	routeMu.Lock()
	defer routeMu.Unlock()
	if cfg == nil || cfg.System.Tables.SkipSetup {
		return fmt.Errorf("firewall setup unavailable")
	}
	if routeSyncOutcome.err != "" {
		return fmt.Errorf("routing: %s", routeSyncOutcome.err)
	}
	for _, set := range cfg.RoutingSets() {
		if !set.Enabled || !set.Routing.Enabled || !set.Targets.UseCollectedIPs || len(set.Targets.CollectedIPs) == 0 {
			continue
		}
		if routeSyncOutcome.ipsetGap != "" {
			return fmt.Errorf("consumer %q: %s", set.Name, routeSyncOutcome.ipsetGap)
		}
		st, ok := routeRuleCache[set.Id]
		if !ok || routeEngine == nil {
			return fmt.Errorf("consumer %q not installed", set.Name)
		}
		if failed, ok := routeSyncOutcome.setErrs[set.Id]; ok {
			return fmt.Errorf("consumer %q: %s", set.Name, failed.Error)
		}
		v4, v6 := routeCollectEntries(set)
		if st.ipv4 && len(routeEngine.addElements(st.setV4, v4, 0)) > 0 || st.ipv6 && len(routeEngine.addElements(st.setV6, v6, 0)) > 0 {
			return fmt.Errorf("consumer %q destination membership failed", set.Name)
		}
	}
	return nil
}

var collectedAccounting = SysctlSetting{Name: "net.netfilter.nf_conntrack_acct", Desired: "1"}

func applyCollectedAccounting(cfg *config.Config) {
	if !cfg.CollectsReplies() {
		revertCollectedAccounting()
		return
	}
	snap, err := readSysctlSnapshot()
	if _, saved := snap[collectedAccounting.Name]; err == nil && !saved && getSysctl(collectedAccounting.Name) == "1" {
		return
	}
	collectedAccounting.Apply()
}

func revertCollectedAccounting() {
	snap, err := readSysctlSnapshot()
	if _, saved := snap[collectedAccounting.Name]; err != nil || saved {
		collectedAccounting.RevertBack()
	}
}

func routeCollectedGuardsPresent(be routeBackend, cfg *config.Config) bool {
	for _, st := range routeRuleCache {
		if !st.collected || st.set == nil {
			continue
		}
		for _, family := range []struct {
			on   bool
			name string
		}{{st.ipv4, st.setV4}, {st.ipv6, st.setV6}} {
			if family.on && !be.hasIPSet(family.name+"c") {
				return false
			}
		}
		for _, guard := range routeCollectedGuardChains(be, st) {
			if be.name() == backendNFTables {
				out, err := run("nft", "list", "chain", "inet", routeNftTable, guard.chain)
				if err != nil {
					return false
				}
				for _, family := range []struct {
					on   bool
					name string
				}{{st.ipv4, st.setV4}, {st.ipv6, st.setV6}} {
					if !family.on {
						continue
					}
					found := false
					for _, line := range strings.Split(out, "\n") {
						if strings.Contains(line, "@"+family.name+"c") && strings.Contains(line, "ct state != new") && strings.Contains(line, "return") {
							found = true
							break
						}
					}
					if !found {
						return false
					}
				}
			} else {
				err := routeCollectedGuardRules(be, cfg, st.set, st, guard.chain, guard.sources, func(args []string) error {
					check := append([]string(nil), args...)
					for i, arg := range check {
						if arg == "-A" {
							check[i] = "-C"
							break
						}
					}
					_, err := run(check...)
					return err
				})
				if err != nil {
					return false
				}
			}
		}
	}
	return true
}

func collectedReplyObservation(cfg *config.Config) bool {
	return cfg != nil && cfg.CollectsReplies()
}
