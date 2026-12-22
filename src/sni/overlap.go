package sni

import (
	"net/netip"
	"slices"

	"github.com/daniellavrushin/b4/config"
)

type DomainOverlap struct {
	Entry    string
	SetNames []string
}

func FindDomainOverlaps(sets []*config.SetConfig) []DomainOverlap {
	owners := make(map[string][]string)
	unscoped := make(map[string]int)
	ranges := make(map[string][][]netip.Prefix)
	devices := make(map[string]bool)
	clash := make(map[string]bool)
	var order []string

	for _, set := range sets {
		if set == nil || !set.Enabled {
			continue
		}
		scoped := set.HasSourceIPs()
		onDevices := listsDevices(set)
		var mine []netip.Prefix
		if scoped {
			mine = sourcePrefixes(set)
		}
		seen := make(map[string]bool, len(set.Targets.SNIDomains))
		for _, entry := range set.Targets.SNIDomains {
			canonical := CanonicalDomainEntry(entry)
			if canonical == "" || seen[canonical] {
				continue
			}
			seen[canonical] = true
			if _, exists := owners[canonical]; !exists {
				order = append(order, canonical)
			}
			owners[canonical] = append(owners[canonical], set.Name)
			if !scoped {
				unscoped[canonical]++
				if onDevices {
					devices[canonical] = true
					clash[canonical] = clash[canonical] || len(ranges[canonical]) > 0
				}
				continue
			}
			clash[canonical] = clash[canonical] || devices[canonical]
			for _, other := range ranges[canonical] {
				if prefixesOverlap(mine, other) {
					clash[canonical] = true
				}
			}
			ranges[canonical] = append(ranges[canonical], mine)
		}
	}

	var overlaps []DomainOverlap
	for _, entry := range order {
		if names := owners[entry]; len(names) > 1 && (unscoped[entry] > 1 || clash[entry]) {
			overlaps = append(overlaps, DomainOverlap{Entry: entry, SetNames: names})
		}
	}
	return overlaps
}

func SourcesOverlap(a, b *config.SetConfig) bool {
	if a.HasSourceIPs() && b.HasSourceIPs() && !prefixesOverlap(sourcePrefixes(a), sourcePrefixes(b)) {
		return false
	}
	if !listsDevices(a) {
		a, b = b, a
	}
	return !listsDevices(a) || slices.ContainsFunc(a.Targets.SourceDevices, func(mac string) bool { return setMatchesSource(b, mac) })
}

func listsDevices(set *config.SetConfig) bool {
	return len(set.Targets.SourceDevices) > 0 && !set.Targets.SourceDevicesExclude
}

func sourcePrefixes(set *config.SetConfig) []netip.Prefix {
	var out []netip.Prefix
	for _, raw := range set.Targets.SourceIPs {
		if parsed, err := config.ParseSourceIPs(raw); err == nil {
			out = append(out, parsed...)
		}
	}
	return out
}

func prefixesOverlap(a, b []netip.Prefix) bool {
	for _, x := range a {
		for _, y := range b {
			if x.Overlaps(y) {
				return true
			}
		}
	}
	return false
}
