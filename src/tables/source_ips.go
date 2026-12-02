package tables

import (
	"fmt"
	"net/netip"
	"strings"

	"github.com/daniellavrushin/b4/config"
)

func routeSourceIPGuard(be routeBackend, cfg *config.Config, set *config.SetConfig, chain, table string) error {
	if !set.HasSourceIPs() {
		return nil
	}
	prefixes := set.SourceIPExclusions()
	if len(set.SourceIPPrefixes()) == 0 {
		prefixes = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("::/0")}
	}
	for _, prefix := range prefixes {
		v6 := prefix.Addr().Is6()
		if !cfg.IPFamilyEnabled(v6) {
			continue
		}
		var args []string
		if be.name() == backendNFTables {
			family := "ip"
			if v6 {
				family = "ip6"
			}
			args = []string{"nft", "add", "rule", "inet", routeNftTable, chain, family, "saddr", prefix.String(), "return"}
		} else {
			args = []string{iptCmdFor(v6, isLegacyIptBackend(be)), "-w", "-t", table, "-A", chain, "-s", prefix.String(), "-j", "RETURN"}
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

func routeSourceGuardsPresent(cfg *config.Config, st routeState, table string, v6 *bool, observed map[string]map[netip.Prefix]bool) bool {
	set := cfg.GetSetById(st.setID)
	if !set.HasSourceIPs() {
		return true
	}
	for _, chain := range routeSourceGuardChains(st, table) {
		for _, prefix := range set.SourceIPExclusions() {
			family := prefix.Addr().Is6()
			if !cfg.IPFamilyEnabled(family) || v6 != nil && *v6 != family {
				continue
			}
			if !observed[chain][prefix] {
				return false
			}
		}
	}
	return true
}

func routeIptSourceGuards(chains map[string]iptChainInfo) map[string]map[netip.Prefix]bool {
	observed := make(map[string]map[netip.Prefix]bool)
	for name, chain := range chains {
		for _, line := range chain.rules {
			fields := strings.Fields(line)
			if len(fields) < 8 || len(fields) > 9 || fields[2] != "RETURN" || fields[3] != "all" || fields[len(fields)-4] != "*" || fields[len(fields)-3] != "*" {
				continue
			}
			prefix, err := parseSourceGuardPrefix(fields[len(fields)-2])
			if err != nil {
				continue
			}
			destination, err := parseSourceGuardPrefix(fields[len(fields)-1])
			if err != nil || destination.Bits() != 0 {
				continue
			}
			if observed[name] == nil {
				observed[name] = make(map[netip.Prefix]bool)
			}
			observed[name][prefix] = true
		}
	}
	return observed
}

func routeNftSourceGuards(out string) map[string]map[netip.Prefix]bool {
	observed := make(map[string]map[netip.Prefix]bool)
	chain := ""
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "chain" {
			chain = fields[1]
			continue
		}
		if strings.TrimSpace(line) == "}" {
			chain = ""
		}
		if chain == "" || len(fields) < 4 || fields[1] != "saddr" || fields[3] != "return" {
			continue
		}
		prefix, err := parseSourceGuardPrefix(fields[2])
		if err != nil {
			continue
		}
		if observed[chain] == nil {
			observed[chain] = make(map[netip.Prefix]bool)
		}
		observed[chain][prefix] = true
	}
	return observed
}

func parseSourceGuardPrefix(raw string) (netip.Prefix, error) {
	if strings.Contains(raw, "/") {
		prefix, err := netip.ParsePrefix(raw)
		return prefix.Masked(), err
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}
