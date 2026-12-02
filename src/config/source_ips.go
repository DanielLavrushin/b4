package config

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
)

func ParseSourceIPs(entry string) ([]netip.Prefix, error) {
	entry = strings.TrimSpace(entry)
	if !strings.Contains(entry, "-") {
		prefix, err := ParseSourcePrefix(entry)
		if err != nil {
			return nil, err
		}
		return []netip.Prefix{prefix}, nil
	}
	parts := strings.Split(entry, "-")
	if len(parts) != 2 {
		return nil, fmt.Errorf("expected an IP address, CIDR or start-end range")
	}
	first, err := netip.ParseAddr(strings.TrimSpace(parts[0]))
	if err != nil {
		return nil, err
	}
	last, err := netip.ParseAddr(strings.TrimSpace(parts[1]))
	if err != nil {
		return nil, err
	}
	if first.Zone() != "" || last.Zone() != "" {
		return nil, fmt.Errorf("zoned addresses are not supported")
	}
	first, last = first.Unmap(), last.Unmap()
	if first.BitLen() != last.BitLen() || first.Compare(last) > 0 {
		return nil, fmt.Errorf("range endpoints must use the same address family and be in ascending order")
	}
	var prefixes []netip.Prefix
	for first.IsValid() && first.Compare(last) <= 0 {
		prefix := netip.PrefixFrom(first, first.BitLen())
		for bits := prefix.Bits() - 1; bits >= 0; bits-- {
			wider := netip.PrefixFrom(first, bits).Masked()
			if wider.Addr() != first || sourcePrefixLast(wider).Compare(last) > 0 {
				break
			}
			prefix = wider
		}
		prefixes = append(prefixes, prefix)
		first = sourcePrefixLast(prefix).Next()
	}
	return prefixes, nil
}

func sourcePrefixLast(prefix netip.Prefix) netip.Addr {
	addr := prefix.Addr().As16()
	start := prefix.Bits()
	if prefix.Addr().Is4() {
		start += 96
	}
	for bit := start; bit < 128; bit++ {
		addr[bit/8] |= 1 << (7 - bit%8)
	}
	if prefix.Addr().Is4() {
		return netip.AddrFrom4([4]byte(addr[12:16]))
	}
	return netip.AddrFrom16(addr)
}

func (set *SetConfig) HasSourceIPs() bool {
	return set != nil && anyNonBlank(set.Targets.SourceIPs)
}

func (set *SetConfig) HasSourceFilter() bool {
	return set != nil && (len(set.Targets.SourceDevices) > 0 || set.HasSourceIPs())
}

func (set *SetConfig) MatchesSourceIP(ip net.IP) bool {
	if !set.HasSourceIPs() {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	for _, prefix := range set.Targets.sourceIPPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func (set *SetConfig) SourceIPPrefixes() []netip.Prefix {
	return set.Targets.sourceIPPrefixes
}

func (set *SetConfig) SourceIPExclusions() []netip.Prefix {
	return set.Targets.sourceIPExclusions
}

func sourceIPOutside(network netip.Prefix, allowed []netip.Prefix) []netip.Prefix {
	var inside []netip.Prefix
	for _, prefix := range allowed {
		if prefix.Addr().BitLen() != network.Addr().BitLen() {
			continue
		}
		if prefix.Contains(network.Addr()) && prefix.Bits() <= network.Bits() {
			return nil
		}
		if network.Contains(prefix.Addr()) {
			inside = append(inside, prefix)
		}
	}
	if len(inside) == 0 {
		return []netip.Prefix{network}
	}
	left := netip.PrefixFrom(network.Addr(), network.Bits()+1)
	right := netip.PrefixFrom(sourcePrefixLast(left).Next(), left.Bits())
	return append(sourceIPOutside(left, inside), sourceIPOutside(right, inside)...)
}

func (cfg *Config) sourceIPMSSMatches(set *SetConfig, devices []DeviceMatch) ([]DeviceMatch, []string) {
	prefixes := set.SourceIPPrefixes()
	var excludedMACs []string
	if set.Targets.SourceDevicesExclude {
		var denied []netip.Prefix
		for _, raw := range set.Targets.SourceDevices {
			match, ok := cfg.Queue.Devices.MatchForMAC(raw)
			if !ok {
				continue
			}
			if match.IsIP() {
				prefix, err := ParseSourcePrefix(match.IP)
				if err == nil {
					denied = append(denied, prefix)
				}
			} else {
				excludedMACs = append(excludedMACs, match.MAC)
			}
		}
		var remaining []netip.Prefix
		for _, prefix := range prefixes {
			remaining = append(remaining, sourceIPOutside(prefix, denied)...)
		}
		prefixes = remaining
	}
	if len(devices) == 0 {
		if len(set.Targets.SourceDevices) > 0 && !set.Targets.SourceDevicesExclude {
			return nil, excludedMACs
		}
		devices = []DeviceMatch{{}}
	}
	var matches []DeviceMatch
	seen := make(map[string]struct{})
	for _, device := range devices {
		for _, prefix := range prefixes {
			if device.IsIP() {
				other, err := ParseSourcePrefix(device.IP)
				if err != nil || !prefix.Overlaps(other) {
					continue
				}
				if other.Bits() > prefix.Bits() {
					prefix = other
				}
			}
			matches = AppendDeviceMatch(matches, seen, DeviceMatch{MAC: device.MAC, IP: prefix.String(), V6: prefix.Addr().Is6()})
		}
	}
	return matches, excludedMACs
}

func normalizeSourceIPs(v *validator, index int, set *SetConfig) {
	var prefixes []netip.Prefix
	seen := make(map[netip.Prefix]bool)
	for i, raw := range set.Targets.SourceIPs {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		parsed, err := ParseSourceIPs(raw)
		if err != nil {
			v.addf(fmt.Sprintf("sets[%d].targets.source_ips[%d]", index, i), "invalid_source_ip",
				map[string]any{"value": raw}, "%q is not a valid source IP address, CIDR or range: %v", raw, err)
			continue
		}
		for _, prefix := range parsed {
			if !seen[prefix] {
				seen[prefix] = true
				prefixes = append(prefixes, prefix)
			}
		}
	}
	set.Targets.sourceIPPrefixes = prefixes
	set.Targets.sourceIPExclusions = nil
	if set.HasSourceIPs() {
		for _, root := range []string{"0.0.0.0/0", "::/0"} {
			set.Targets.sourceIPExclusions = append(set.Targets.sourceIPExclusions, sourceIPOutside(netip.MustParsePrefix(root), prefixes)...)
		}
	}
}
