package sni

import (
	"container/list"
	"net"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/utils"
	"github.com/yl2chen/cidranger"
)

type ipRange struct {
	ipNet *net.IPNet
	sets  []*config.SetConfig
	order int
}

type portRange struct {
	min int
	max int
	set *config.SetConfig
}

type SuffixSet struct {
	connectionPolicy *byte
	sets             map[string]*config.SetConfig
	multiSets        map[string][]*config.SetConfig
	regexes          []*regexWithSet
	regexPatterns    int
	catchAlls        []*config.SetConfig
	position         map[*config.SetConfig]int
	regexCache       sync.Map
	ipRanger         cidranger.Ranger
	udpPortRanges    []portRange
	udpL7Ranges      []portRange
	tcpPortRanges    []portRange

	ipCache      map[string]*cacheEntry
	ipCacheLRU   *list.List
	ipCacheMu    sync.RWMutex
	ipCacheLimit int

	domainCache      map[string]*cacheEntry
	domainCacheLRU   *list.List
	domainCacheMu    sync.RWMutex
	domainCacheLimit int

	learnedIPCache      map[string]*learnedIPEntry
	learnedIPCacheLRU   *list.List
	learnedIPCacheMu    sync.RWMutex
	learnedIPCacheLimit int
	learnedIPTTL        time.Duration

	regexCacheSize int32

	scopesBlock bool
	scopesIPs   bool

	nameSets      []*config.SetConfig
	setIndex      map[string]int
	rank          map[string]int
	scopedSet     map[string]bool
	anyIPPriority bool
	builtFrom     []*config.SetConfig
	agreement     atomic.Pointer[ownershipAgreement]
}

type SetFilter func(*config.SetConfig) bool

func (f SetFilter) Keeps(set *config.SetConfig) bool {
	return f == nil || f(set)
}

func joinFilters(filters []SetFilter) SetFilter {
	var joined SetFilter
	for _, f := range filters {
		switch {
		case f == nil:
		case joined == nil:
			joined = f
		default:
			prev, next := joined, f
			joined = func(set *config.SetConfig) bool { return prev(set) && next(set) }
		}
	}
	return joined
}

type cacheEntry struct {
	matched bool
	set     *config.SetConfig
	element *list.Element
}

type learnedIPEntry struct {
	domain    string
	set       *config.SetConfig
	learnedAt time.Time
	element   *list.Element
}

type regexWithSet struct {
	regex   *regexp.Regexp
	set     *config.SetConfig
	pattern int
}

type setPattern struct {
	set     *config.SetConfig
	pattern string
}

const regexMemoSize = 512

func (s *SuffixSet) regexMemo(buf *[regexMemoSize]int8) []int8 {
	if s.regexPatterns <= len(buf) {
		return buf[:s.regexPatterns]
	}
	return make([]int8, s.regexPatterns)
}

func (r *regexWithSet) matches(host string, memo []int8) bool {
	if memo[r.pattern] == 0 {
		memo[r.pattern] = -1
		if r.regex.MatchString(host) {
			memo[r.pattern] = 1
		}
	}
	return memo[r.pattern] > 0
}

func (e *ipRange) Network() net.IPNet {
	return *e.ipNet
}

func NewSuffixSet(sets []*config.SetConfig) *SuffixSet {
	totalDomains := 0
	for _, set := range sets {
		if set.Enabled {
			totalDomains += len(set.Targets.DomainsToMatch)
		}
	}

	s := &SuffixSet{
		connectionPolicy: new(byte),
		sets:             make(map[string]*config.SetConfig, totalDomains),
		multiSets:        make(map[string][]*config.SetConfig),
		regexes:          make([]*regexWithSet, 0),
		position:         make(map[*config.SetConfig]int, len(sets)),
		ipRanger:         cidranger.NewPCTrieRanger(),

		ipCache:      make(map[string]*cacheEntry),
		ipCacheLRU:   list.New(),
		ipCacheLimit: 2000,

		domainCache:      make(map[string]*cacheEntry),
		domainCacheLRU:   list.New(),
		domainCacheLimit: 2000,

		learnedIPCache:      make(map[string]*learnedIPEntry),
		learnedIPCacheLRU:   list.New(),
		learnedIPCacheLimit: 5000,
		learnedIPTTL:        10 * time.Minute,

		builtFrom: sets,
		setIndex:  make(map[string]int, len(sets)),
		rank:      make(map[string]int, len(sets)),
		scopedSet: make(map[string]bool, len(sets)),
	}

	seenRegexes := make(map[setPattern]bool)
	patternIndex := make(map[string]int)
	var patterns []*regexp.Regexp
	ipEntries := make(map[string]*ipRange)

	for setOrder, set := range sets {
		if !set.Enabled {
			continue
		}
		s.position[set] = setOrder
		rank := setOrder
		if producer := config.ProducerSetID(set.Id); producer != set.Id {
			if producerRank, known := s.rank[producer]; known {
				rank = producerRank
			}
		}
		if _, seen := s.setIndex[set.Id]; !seen && set.Id != "" {
			s.setIndex[set.Id] = setOrder
			s.rank[set.Id] = rank
			s.scopedSet[set.Id] = set.HasSourceFilter()
		}
		if set.IPPriorityApplies() && len(set.TargetIPs()) > 0 {
			s.anyIPPriority = true
		}
		if set.HasSourceIPs() {
			s.scopesIPs = true
		}
		if set.BlockRoutingScoped() {
			s.scopesBlock = true
		}
		named := false
		for _, entry := range set.Targets.DomainsToMatch {
			d, isRegex := ParseDomainEntry(entry)
			if d == "" {
				continue
			}

			if isRegex && IsCatchAllPattern(d) {
				s.catchAlls = append(s.catchAlls, set)
				named = true
				continue
			}

			if isRegex {
				key := setPattern{set: set, pattern: d}
				if seenRegexes[key] {
					continue
				}
				seenRegexes[key] = true
				idx, known := patternIndex[d]
				if !known {
					idx = -1
					if re, err := regexp.Compile(d); err == nil {
						idx = len(patterns)
						patterns = append(patterns, re)
					}
					patternIndex[d] = idx
				}
				if idx >= 0 {
					s.regexes = append(s.regexes, &regexWithSet{regex: patterns[idx], set: set, pattern: idx})
					named = true
				}
				continue
			}

			named = true
			prev, exists := s.sets[d]
			if !exists {
				s.sets[d] = set
			} else if multi, ok := s.multiSets[d]; ok {
				s.multiSets[d] = append(multi, set)
			} else {
				s.multiSets[d] = []*config.SetConfig{prev, set}
			}
		}
		if named {
			s.nameSets = append(s.nameSets, set)
		}

		for _, ipStr := range set.TargetIPs() {
			if ipNet := parseTargetNetwork(ipStr); ipNet != nil {
				key := ipNet.String()
				if existing, ok := ipEntries[key]; ok {
					if !slices.Contains(existing.sets, set) {
						at := len(existing.sets)
						for at > 0 && s.rank[existing.sets[at-1].Id] > rank {
							at--
						}
						existing.sets = slices.Insert(existing.sets, at, set)
					}
				} else {
					entry := &ipRange{
						ipNet: ipNet,
						sets:  []*config.SetConfig{set},
						order: rank,
					}
					ipEntries[key] = entry
					_ = s.ipRanger.Insert(entry)
				}
			}
		}

		if set.UDP.DPortFilter != "" && !set.RoutesUDPByPort() {
			for _, part := range strings.Split(set.UDP.DPortFilter, ",") {
				if pr, ok := parsePortRange(part, set); ok {
					if set.SelectsL7() {
						s.udpL7Ranges = append(s.udpL7Ranges, pr)
					} else {
						s.udpPortRanges = append(s.udpPortRanges, pr)
					}
				}
			}
		}

		if set.TCP.DPortFilter != "" {
			for _, part := range strings.Split(set.TCP.DPortFilter, ",") {
				if pr, ok := parsePortRange(part, set); ok {
					s.tcpPortRanges = append(s.tcpPortRanges, pr)
				}
			}
		}
	}

	s.regexPatterns = len(patterns)
	return s
}

func (s *SuffixSet) ScopesSources() bool {
	return s != nil && (s.scopesBlock || s.scopesIPs)
}

func (s *SuffixSet) ScopesSourceIPs() bool {
	return s != nil && s.scopesIPs
}

func SourceIPFilter(ip net.IP) SetFilter {
	if ip == nil {
		return unknownClient
	}
	return func(set *config.SetConfig) bool { return set.MatchesSourceIP(ip) }
}

func unknownClient(set *config.SetConfig) bool {
	return set.MatchesSourceIP(nil)
}

func (s *SuffixSet) ClientIPFilter(ip net.IP) SetFilter {
	if !s.ScopesSourceIPs() {
		return nil
	}
	return SourceIPFilter(ip)
}

func (s *SuffixSet) keepFor(keep []SetFilter) SetFilter {
	if joined := joinFilters(keep); joined != nil || !s.ScopesSourceIPs() {
		return joined
	}
	return unknownClient
}

func (s *SuffixSet) ScopesBlockSets() bool {
	return s != nil && s.scopesBlock
}

func (s *SuffixSet) KeepNameSets(keep SetFilter) {
	if s == nil {
		return
	}
	kept := make([]*config.SetConfig, 0, len(s.nameSets))
	for _, set := range s.nameSets {
		if keep.Keeps(set) {
			kept = append(kept, set)
		}
	}
	s.nameSets = kept
}

func (s *SuffixSet) NameSetCoversTCPPort(port uint16) bool {
	if s == nil {
		return false
	}
	for _, set := range s.nameSets {
		if set.MatchesTCPDPort(port) {
			return true
		}
	}
	return false
}

func (s *SuffixSet) ScopedBlockSetWins(host, srcMAC string, tlsVersion uint16, ipVersion uint8, keep ...SetFilter) bool {
	if !s.ScopesBlockSets() {
		return false
	}
	matched, set := s.MatchSNIWithSourceTLS(host, srcMAC, tlsVersion, ipVersion, keep...)
	return matched && set.BlockRoutingScoped()
}

func parsePortRange(part string, set *config.SetConfig) (portRange, bool) {
	part = strings.TrimSpace(part)
	if part == "" {
		return portRange{}, false
	}
	if strings.Contains(part, "-") {
		bounds := strings.SplitN(part, "-", 2)
		if len(bounds) == 2 {
			min, err1 := strconv.Atoi(bounds[0])
			max, err2 := strconv.Atoi(bounds[1])
			if err1 == nil && err2 == nil && min >= 0 && max >= 0 && min <= max {
				return portRange{min: min, max: max, set: set}, true
			}
		}
	} else {
		port, err := strconv.Atoi(part)
		if err == nil && port >= 0 {
			return portRange{min: port, max: port, set: set}, true
		}
	}
	return portRange{}, false
}

func (s *SuffixSet) MatchUDPPort(dport uint16, srcMAC string, keep ...SetFilter) (bool, *config.SetConfig) {
	if s == nil || len(s.udpPortRanges) == 0 {
		return false, nil
	}

	port := int(dport)
	keepSet := s.keepFor(keep)

	for _, r := range s.udpPortRanges {
		if r.set.DeclaresDestinationTargets() {
			continue
		}
		if !setMatchesSource(r.set, srcMAC) {
			continue
		}
		if port >= r.min && port <= r.max && keepSet.Keeps(r.set) {
			return true, r.set
		}
	}

	return false, nil
}

func (s *SuffixSet) MatchUDPL7(dport uint16, srcMAC, class string, ipVersion uint8, keep ...SetFilter) (bool, *config.SetConfig) {
	if s == nil || class == "" || len(s.udpL7Ranges) == 0 {
		return false, nil
	}

	port := int(dport)
	keepSet := s.keepFor(keep)

	for _, r := range s.udpL7Ranges {
		if !r.set.SelectsL7Class(class) || !r.set.MatchesIPVersion(ipVersion) {
			continue
		}
		if !setMatchesSource(r.set, srcMAC) {
			continue
		}
		if port >= r.min && port <= r.max && keepSet.Keeps(r.set) {
			return true, r.set
		}
	}

	return false, nil
}

func (s *SuffixSet) SelectsUDPL7() bool {
	return s != nil && len(s.udpL7Ranges) > 0
}

func (s *SuffixSet) UDPL7Owner(id string, dport uint16, srcMAC string, ipVersion uint8, keep ...SetFilter) *config.SetConfig {
	if s == nil || id == "" {
		return nil
	}

	port := int(dport)
	keepSet := s.keepFor(keep)

	for _, r := range s.udpL7Ranges {
		if r.set.Id != id || port < r.min || port > r.max {
			continue
		}
		if r.set.MatchesIPVersion(ipVersion) && setMatchesSource(r.set, srcMAC) && keepSet.Keeps(r.set) {
			return r.set
		}
	}

	return nil
}

func (s *SuffixSet) MatchTCPPort(dport uint16, srcMAC string, keep ...SetFilter) (bool, *config.SetConfig) {
	if s == nil || len(s.tcpPortRanges) == 0 {
		return false, nil
	}

	port := int(dport)
	keepSet := s.keepFor(keep)

	for _, r := range s.tcpPortRanges {
		if r.set.DeclaresDestinationTargets() {
			continue
		}
		if !setMatchesSource(r.set, srcMAC) {
			continue
		}
		if port >= r.min && port <= r.max && keepSet.Keeps(r.set) {
			return true, r.set
		}
	}

	return false, nil
}

func (s *SuffixSet) MatchSNI(host string) (bool, *config.SetConfig) {
	return s.matchName(host)
}

func (s *SuffixSet) listsNames() bool {
	return s != nil && len(s.sets)+len(s.regexes)+len(s.catchAlls) > 0
}

func (s *SuffixSet) higher(a, b *config.SetConfig) *config.SetConfig {
	if a == nil || b != nil && s.position[b] < s.position[a] {
		return b
	}
	return a
}

func (s *SuffixSet) matchName(host string) (bool, *config.SetConfig) {
	if !s.listsNames() || host == "" {
		return false, nil
	}

	lower := NormalizeDomain(host)
	if lower == "" {
		return false, nil
	}

	_, winner := s.matchDomain(lower)
	if len(s.regexes) > 0 {
		_, byPattern := s.matchRegex(lower)
		winner = s.higher(winner, byPattern)
	}
	if winner == nil && len(s.catchAlls) > 0 {
		winner = s.catchAlls[0]
	}

	return winner != nil, winner
}

func (s *SuffixSet) MatchIP(ip net.IP) (bool, *config.SetConfig) {
	if s == nil || s.ipRanger == nil || ip == nil {
		return false, nil
	}

	ipStr := ip.String()

	s.ipCacheMu.RLock()
	_, found := s.ipCache[ipStr]
	s.ipCacheMu.RUnlock()

	if found {
		s.ipCacheMu.Lock()
		if entry, ok := s.ipCache[ipStr]; ok {
			s.ipCacheLRU.MoveToFront(entry.element)
			matched, set := entry.matched, entry.set
			s.ipCacheMu.Unlock()
			return matched, set
		}
		s.ipCacheMu.Unlock()
	}

	entries, err := s.ipRanger.ContainingNetworks(ip)
	if err != nil || len(entries) == 0 {
		s.cacheIPResult(ipStr, false, nil)
		return false, nil
	}

	// Sort by prefix length descending so most specific match wins
	// (e.g., /32 beats /16 when IP falls in both ranges)
	if len(entries) > 1 {
		sortEntriesBySpecificity(entries)
	}

	matchedSet := entries[0].(*ipRange).sets[0]
	s.cacheIPResult(ipStr, true, matchedSet)
	return true, matchedSet
}

func (s *SuffixSet) cacheIPResult(ipStr string, matched bool, set *config.SetConfig) {
	s.ipCacheMu.Lock()
	defer s.ipCacheMu.Unlock()

	if existing, ok := s.ipCache[ipStr]; ok {
		s.ipCacheLRU.MoveToFront(existing.element)
		return
	}

	if len(s.ipCache) >= s.ipCacheLimit {
		oldest := s.ipCacheLRU.Back()
		if oldest != nil {
			delete(s.ipCache, oldest.Value.(string))
			s.ipCacheLRU.Remove(oldest)
		}
	}

	element := s.ipCacheLRU.PushFront(ipStr)
	s.ipCache[ipStr] = &cacheEntry{
		matched: matched,
		set:     set,
		element: element,
	}
}

func (s *SuffixSet) matchDomain(host string) (bool, *config.SetConfig) {
	s.domainCacheMu.RLock()
	_, found := s.domainCache[host]
	s.domainCacheMu.RUnlock()

	if found {
		s.domainCacheMu.Lock()
		if entry, ok := s.domainCache[host]; ok {
			s.domainCacheLRU.MoveToFront(entry.element)
			matched, set := entry.matched, entry.set
			s.domainCacheMu.Unlock()
			return matched, set
		}
		s.domainCacheMu.Unlock()
	}

	var matched bool
	var matchedSet *config.SetConfig

	if set, ok := s.sets[host]; ok {
		matched = true
		matchedSet = set
	} else {
		remaining := host
		for {
			idx := strings.IndexByte(remaining, '.')
			if idx == -1 {
				break
			}
			remaining = remaining[idx+1:]
			if set, ok := s.sets[remaining]; ok {
				matched = true
				matchedSet = set
				break
			}
		}
	}

	s.domainCacheMu.Lock()
	defer s.domainCacheMu.Unlock()

	if existing, ok := s.domainCache[host]; ok {
		s.domainCacheLRU.MoveToFront(existing.element)
		return existing.matched, existing.set
	}

	if len(s.domainCache) >= s.domainCacheLimit {
		oldest := s.domainCacheLRU.Back()
		if oldest != nil {
			delete(s.domainCache, oldest.Value.(string))
			s.domainCacheLRU.Remove(oldest)
		}
	}

	element := s.domainCacheLRU.PushFront(host)
	s.domainCache[host] = &cacheEntry{
		matched: matched,
		set:     matchedSet,
		element: element,
	}

	return matched, matchedSet
}

func (s *SuffixSet) matchRegex(host string) (bool, *config.SetConfig) {
	if cached, ok := s.regexCache.Load(host); ok {
		entry := cached.(cacheEntry)
		return entry.matched, entry.set
	}

	var matched bool
	var matchedSet *config.SetConfig
	var buf [regexMemoSize]int8
	memo := s.regexMemo(&buf)
	for _, rws := range s.regexes {
		if rws.matches(host, memo) {
			matched = true
			matchedSet = rws.set
			break
		}
	}

	if atomic.LoadInt32(&s.regexCacheSize) < 2000 {
		s.regexCache.Store(host, cacheEntry{matched: matched, set: matchedSet})
		atomic.AddInt32(&s.regexCacheSize, 1)
	}

	return matched, matchedSet
}

func (s *SuffixSet) LearnIPToDomain(ip net.IP, domain string, set *config.SetConfig) {
	if s == nil || ip == nil || domain == "" || set == nil {
		return
	}
	if set.Targets.DomainOnly {
		return
	}

	ipStr := ip.String()

	s.learnedIPCacheMu.Lock()
	defer s.learnedIPCacheMu.Unlock()

	if entry, exists := s.learnedIPCache[ipStr]; exists {
		s.learnedIPCacheLRU.MoveToFront(entry.element)
		entry.domain = domain
		entry.set = set
		entry.learnedAt = time.Now()
		return
	}

	if len(s.learnedIPCache) >= s.learnedIPCacheLimit {
		oldest := s.learnedIPCacheLRU.Back()
		if oldest != nil {
			delete(s.learnedIPCache, oldest.Value.(string))
			s.learnedIPCacheLRU.Remove(oldest)
		}
	}

	element := s.learnedIPCacheLRU.PushFront(ipStr)
	s.learnedIPCache[ipStr] = &learnedIPEntry{
		domain:    domain,
		set:       set,
		learnedAt: time.Now(),
		element:   element,
	}
}

func (s *SuffixSet) MatchLearnedIP(ip net.IP) (bool, *config.SetConfig, string) {
	if s == nil || ip == nil {
		return false, nil, ""
	}

	ipStr := ip.String()

	s.learnedIPCacheMu.RLock()
	entry, exists := s.learnedIPCache[ipStr]
	s.learnedIPCacheMu.RUnlock()

	if !exists {
		return false, nil, ""
	}
	if entry.set != nil && entry.set.Targets.DomainOnly {
		return false, nil, ""
	}

	s.learnedIPCacheMu.Lock()
	defer s.learnedIPCacheMu.Unlock()

	entry, exists = s.learnedIPCache[ipStr]
	if !exists {
		return false, nil, ""
	}
	if entry.set != nil && entry.set.Targets.DomainOnly {
		return false, nil, ""
	}

	if time.Since(entry.learnedAt) > s.learnedIPTTL {
		if currentEntry, stillExists := s.learnedIPCache[ipStr]; stillExists && currentEntry == entry {
			delete(s.learnedIPCache, ipStr)
			s.learnedIPCacheLRU.Remove(entry.element)
		}
		return false, nil, ""
	}

	entry.learnedAt = time.Now()
	s.learnedIPCacheLRU.MoveToFront(entry.element)
	return true, entry.set, entry.domain
}

func (s *SuffixSet) TransferLearnedIPs(old *SuffixSet) {
	if s == nil || old == nil {
		return
	}

	old.learnedIPCacheMu.RLock()
	entries := make([]struct {
		ip     string
		domain string
		set    *config.SetConfig
	}, 0, len(old.learnedIPCache))
	now := time.Now()
	for ipStr, entry := range old.learnedIPCache {
		if now.Sub(entry.learnedAt) <= old.learnedIPTTL {
			entries = append(entries, struct {
				ip     string
				domain string
				set    *config.SetConfig
			}{ip: ipStr, domain: entry.domain, set: entry.set})
		}
	}
	old.learnedIPCacheMu.RUnlock()

	for _, e := range entries {
		if matched, newSet := s.matchName(e.domain); matched {
			ip := net.ParseIP(e.ip)
			if ip != nil {
				s.LearnIPToDomain(ip, e.domain, newSet)
			}
		}
	}
}

func (s *SuffixSet) GetCacheStats() map[string]interface{} {
	if s == nil {
		return nil
	}

	s.ipCacheMu.RLock()
	ipCacheSize := len(s.ipCache)
	s.ipCacheMu.RUnlock()

	s.domainCacheMu.RLock()
	domainCacheSize := len(s.domainCache)
	s.domainCacheMu.RUnlock()

	s.learnedIPCacheMu.RLock()
	learnedIPCacheSize := len(s.learnedIPCache)
	s.learnedIPCacheMu.RUnlock()

	regexCacheSize := atomic.LoadInt32(&s.regexCacheSize)

	return map[string]interface{}{
		"ip_cache_size":          ipCacheSize,
		"ip_cache_limit":         s.ipCacheLimit,
		"domain_cache_size":      domainCacheSize,
		"domain_cache_limit":     s.domainCacheLimit,
		"learned_ip_cache_size":  learnedIPCacheSize,
		"learned_ip_cache_limit": s.learnedIPCacheLimit,
		"regex_cache_size":       regexCacheSize,
		"regex_cache_limit":      10000,
	}
}

func setMatchesSource(set *config.SetConfig, srcMAC string) bool {
	if len(set.Targets.SourceDevices) == 0 {
		return true
	}
	exclude := set.Targets.SourceDevicesExclude
	if srcMAC == "" {
		return exclude
	}
	for _, mac := range set.Targets.SourceDevices {
		if strings.EqualFold(mac, srcMAC) {
			return !exclude
		}
	}
	return exclude
}

func SetMatchesSource(set *config.SetConfig, srcMAC string, keep ...SetFilter) bool {
	if set == nil {
		return false
	}
	keepSet := joinFilters(keep)
	if keepSet == nil {
		keepSet = unknownClient
	}
	return setMatchesSource(set, srcMAC) && keepSet(set)
}

func (s *SuffixSet) MatchSNIWithSource(host string, srcMAC string, keep ...SetFilter) (bool, *config.SetConfig) {
	return s.MatchSNIWithSourceTLS(host, srcMAC, 0, 0, keep...)
}

// MatchSNIWithSourceTLS matches a domain with source MAC, TLS version and IP version filtering.
// tlsVersion is the client's max TLS version in wire format (0x0303=1.2, 0x0304=1.3).
// ipVersion is the packet's IP version (4 or 6). Pass 0 for either to skip that filter.
func (s *SuffixSet) MatchSNIWithSourceTLS(host string, srcMAC string, tlsVersion uint16, ipVersion uint8, keep ...SetFilter) (bool, *config.SetConfig) {
	if !s.listsNames() || host == "" {
		return false, nil
	}

	keepSet := s.keepFor(keep)

	if matched, set := s.matchNamedSets(strings.ToLower(host), srcMAC, tlsVersion, ipVersion, keepSet); matched {
		return true, set
	}

	return selectSetBySourceAndTLS(s.catchAlls, srcMAC, tlsVersion, ipVersion, keepSet)
}

func TakesTCPPort(port uint16) SetFilter {
	return func(set *config.SetConfig) bool { return set.MatchesTCPDPort(port) }
}

func TakesUDPPort(port uint16) SetFilter {
	return func(set *config.SetConfig) bool { return set.MatchesUDPDPort(port) }
}

func ServesTCPSite(port uint16) SetFilter {
	return func(set *config.SetConfig) bool {
		return set.MatchesTCPDPort(port) || set.Routing.Enabled
	}
}

func (s *SuffixSet) MatchSNIOnPort(host, srcMAC string, tlsVersion uint16, ipVersion uint8, takesPort SetFilter, keep ...SetFilter) (first, taker *config.SetConfig) {
	_, first = s.MatchSNIWithSourceTLS(host, srcMAC, tlsVersion, ipVersion, keep...)
	if first == nil || takesPort(first) {
		return first, first
	}
	scope := s.keepFor(keep)
	_, taker = s.MatchSNIWithSourceTLS(host, srcMAC, tlsVersion, ipVersion, func(set *config.SetConfig) bool {
		return takesPort(set) && scope.Keeps(set)
	})
	return first, taker
}

func (s *SuffixSet) TCPSiteSet(host, srcMAC string, port uint16, keep ...SetFilter) *config.SetConfig {
	first, taker := s.MatchSNIOnPort(host, srcMAC, 0, 0, ServesTCPSite(port), keep...)
	if taker != nil {
		return taker
	}
	return first
}

func (s *SuffixSet) AnyDeviceSiteSet(host string, takesPort SetFilter) *config.SetConfig {
	_, first := s.MatchSNI(host)
	if first == nil || takesPort(first) {
		return first
	}
	lower := NormalizeDomain(host)
	for _, set := range slices.Concat(s.withDomainSets(lower, s.patternSets(lower)), s.catchAlls) {
		if takesPort(set) {
			return set
		}
	}
	return first
}

func (s *SuffixSet) MatchSNIForUnknownDevice(host string, keep ...SetFilter) (bool, *config.SetConfig) {
	if !s.listsNames() || host == "" {
		return false, nil
	}

	lower := strings.ToLower(host)
	keepSet := joinFilters(keep)
	var winner *config.SetConfig

	for name := lower; ; {
		if listed, set := s.unknownDeviceSetAt(name, keepSet); listed {
			winner = set
			break
		}
		idx := strings.IndexByte(name, '.')
		if idx == -1 {
			break
		}
		name = name[idx+1:]
	}

	var buf [regexMemoSize]int8
	memo := s.regexMemo(&buf)
	for _, rws := range s.regexes {
		if takesUnknownDevice(rws.set, keepSet) && rws.matches(lower, memo) {
			winner = s.higher(winner, rws.set)
			break
		}
	}
	if winner != nil {
		return true, winner
	}

	for _, set := range s.catchAlls {
		if takesUnknownDevice(set, keepSet) {
			return true, set
		}
	}
	return false, nil
}

func takesUnknownDevice(set *config.SetConfig, keep SetFilter) bool {
	return !set.HasSourceFilter() && acceptsAnyVersion(set) && keep.Keeps(set)
}

func (s *SuffixSet) unknownDeviceSetAt(name string, keep SetFilter) (bool, *config.SetConfig) {
	var only [1]*config.SetConfig
	sets, ok := s.multiSets[name]
	if !ok {
		set, listed := s.sets[name]
		if !listed {
			return false, nil
		}
		only[0] = set
		sets = only[:]
	}

	listed := false
	for _, set := range sets {
		if set.HasSourceFilter() || !keep.Keeps(set) {
			continue
		}
		listed = true
		if acceptsAnyVersion(set) {
			return true, set
		}
	}
	return listed, nil
}

func acceptsAnyVersion(set *config.SetConfig) bool {
	return set.MatchesTLSVersion(0) && set.MatchesIPVersion(0)
}

func (s *SuffixSet) matchDomainWithSourceTLS(host string, srcMAC string, tlsVersion uint16, ipVersion uint8, keep SetFilter) (bool, *config.SetConfig) {
	single, candidates := s.findDomainCandidates(host)

	if single != nil {
		only := [1]*config.SetConfig{single}
		return selectSetBySourceAndTLS(only[:], srcMAC, tlsVersion, ipVersion, keep)
	}

	if len(candidates) == 0 {
		return false, nil
	}

	return selectSetBySourceAndTLS(candidates, srcMAC, tlsVersion, ipVersion, keep)
}

func (s *SuffixSet) findDomainCandidates(host string) (*config.SetConfig, []*config.SetConfig) {
	if sets, ok := s.multiSets[host]; ok {
		return nil, sets
	}
	if set, ok := s.sets[host]; ok {
		return set, nil
	}

	remaining := host
	for {
		idx := strings.IndexByte(remaining, '.')
		if idx == -1 {
			break
		}
		remaining = remaining[idx+1:]
		if sets, ok := s.multiSets[remaining]; ok {
			return nil, sets
		}
		if set, ok := s.sets[remaining]; ok {
			return set, nil
		}
	}
	return nil, nil
}

func (s *SuffixSet) SetHasDomain(setID, host string) bool {
	if s == nil || setID == "" {
		return false
	}
	h := NormalizeDomain(host)
	if h == "" {
		return false
	}
	for suffix := h; ; {
		if set, ok := s.sets[suffix]; ok && set.Id == setID {
			return true
		}
		for _, set := range s.multiSets[suffix] {
			if set.Id == setID {
				return true
			}
		}
		idx := strings.IndexByte(suffix, '.')
		if idx == -1 {
			break
		}
		suffix = suffix[idx+1:]
	}
	for _, rws := range s.regexes {
		if rws.set.Id == setID && rws.regex.MatchString(h) {
			return true
		}
	}
	return slices.ContainsFunc(s.catchAlls, func(set *config.SetConfig) bool { return set.Id == setID })
}

func (s *SuffixSet) matchNamedSets(host string, srcMAC string, tlsVersion uint16, ipVersion uint8, keep SetFilter) (bool, *config.SetConfig) {
	byPattern := s.patternSets(host)
	if len(byPattern) == 0 {
		return s.matchDomainWithSourceTLS(host, srcMAC, tlsVersion, ipVersion, keep)
	}
	return selectSetBySourceAndTLS(s.withDomainSets(host, byPattern), srcMAC, tlsVersion, ipVersion, keep)
}

func (s *SuffixSet) patternSets(host string) []*config.SetConfig {
	var candidates []*config.SetConfig
	var buf [regexMemoSize]int8
	memo := s.regexMemo(&buf)
	for _, rws := range s.regexes {
		if rws.matches(host, memo) {
			candidates = append(candidates, rws.set)
		}
	}
	return candidates
}

func (s *SuffixSet) withDomainSets(host string, candidates []*config.SetConfig) []*config.SetConfig {
	single, listed := s.findDomainCandidates(host)
	if single != nil {
		candidates = append(candidates, single)
	}
	candidates = append(candidates, listed...)
	slices.SortStableFunc(candidates, func(a, b *config.SetConfig) int { return s.position[a] - s.position[b] })
	return candidates
}

func (s *SuffixSet) MatchIPWithSource(ip net.IP, srcMAC string, keep ...SetFilter) (bool, *config.SetConfig) {
	if s == nil || s.ipRanger == nil || ip == nil {
		return false, nil
	}

	entries, err := s.ipRanger.ContainingNetworks(ip)
	if err != nil || len(entries) == 0 {
		return false, nil
	}

	// Sort by prefix length descending so most specific match wins
	sortEntriesBySpecificity(entries)

	var candidates []*config.SetConfig
	for _, e := range entries {
		candidates = append(candidates, e.(*ipRange).sets...)
	}

	return selectSetBySource(candidates, srcMAC, ipVersionOf(ip), s.keepFor(keep))
}

func (s *SuffixSet) ListsPrivateTCPTarget(ip net.IP, srcMAC string, dport uint16, keep ...SetFilter) bool {
	if s == nil || s.ipRanger == nil || ip == nil {
		return false
	}
	entries, err := s.ipRanger.ContainingNetworks(ip)
	if err != nil {
		return false
	}
	version := ipVersionOf(ip)
	keepSet := s.keepFor(keep)
	for _, e := range entries {
		r := e.(*ipRange)
		if !utils.IsPrivateNet(r.ipNet) {
			continue
		}
		for _, set := range r.sets {
			if set.HasSourceFilter() && !setMatchesSource(set, srcMAC) {
				continue
			}
			if set.MatchesIPVersion(version) && set.MatchesTCPDPort(dport) && keepSet.Keeps(set) {
				return true
			}
		}
	}
	return false
}

func ipVersionOf(ip net.IP) uint8 {
	if ip == nil {
		return 0
	}
	if ip.To4() != nil {
		return 4
	}
	return 6
}

// sortEntriesBySpecificity sorts CIDR entries by prefix length descending,
// so more specific matches (e.g., /32) come before broader ones (e.g., /16).
func sortEntriesBySpecificity(entries []cidranger.RangerEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		ni := entries[i].Network()
		nj := entries[j].Network()
		onesI, _ := ni.Mask.Size()
		onesJ, _ := nj.Mask.Size()
		if onesI != onesJ {
			return onesI > onesJ
		}
		ri, oki := entries[i].(*ipRange)
		rj, okj := entries[j].(*ipRange)
		if !oki || !okj {
			return false
		}
		return ri.order < rj.order
	})
}

func (s *SuffixSet) MatchLearnedIPWithSource(ip net.IP, srcMAC string, keep ...SetFilter) (bool, *config.SetConfig, string) {
	if s == nil || ip == nil {
		return false, nil, ""
	}

	ipStr := ip.String()

	s.learnedIPCacheMu.RLock()
	entry, exists := s.learnedIPCache[ipStr]
	s.learnedIPCacheMu.RUnlock()

	if !exists {
		return false, nil, ""
	}
	if entry.set != nil && entry.set.Targets.DomainOnly {
		return false, nil, ""
	}

	if keepSet := s.keepFor(keep); keepSet != nil {
		return s.matchLearnedIPKept(ipStr, ipVersionOf(ip), srcMAC, keepSet)
	}

	s.learnedIPCacheMu.Lock()
	defer s.learnedIPCacheMu.Unlock()

	entry, exists = s.learnedIPCache[ipStr]
	if !exists {
		return false, nil, ""
	}
	if entry.set != nil && entry.set.Targets.DomainOnly {
		return false, nil, ""
	}

	if time.Since(entry.learnedAt) > s.learnedIPTTL {
		if currentEntry, stillExists := s.learnedIPCache[ipStr]; stillExists && currentEntry == entry {
			delete(s.learnedIPCache, ipStr)
			s.learnedIPCacheLRU.Remove(entry.element)
		}
		return false, nil, ""
	}

	if !setMatchesSource(entry.set, srcMAC) || !entry.set.MatchesIPVersion(ipVersionOf(ip)) {
		if matched, altSet := s.MatchSNIWithSourceTLS(entry.domain, srcMAC, 0, ipVersionOf(ip)); matched {
			entry.learnedAt = time.Now()
			s.learnedIPCacheLRU.MoveToFront(entry.element)
			return true, altSet, entry.domain
		}
		return false, nil, ""
	}

	entry.learnedAt = time.Now()
	s.learnedIPCacheLRU.MoveToFront(entry.element)
	return true, entry.set, entry.domain
}

func (s *SuffixSet) matchLearnedIPKept(ipStr string, ipVersion uint8, srcMAC string, keep SetFilter) (bool, *config.SetConfig, string) {
	s.learnedIPCacheMu.Lock()
	entry, exists := s.learnedIPCache[ipStr]
	if !exists || (entry.set != nil && entry.set.Targets.DomainOnly) {
		s.learnedIPCacheMu.Unlock()
		return false, nil, ""
	}
	if time.Since(entry.learnedAt) > s.learnedIPTTL {
		delete(s.learnedIPCache, ipStr)
		s.learnedIPCacheLRU.Remove(entry.element)
		s.learnedIPCacheMu.Unlock()
		return false, nil, ""
	}
	set, domain := entry.set, entry.domain
	s.learnedIPCacheMu.Unlock()

	eligible := setMatchesSource(set, srcMAC) && set.MatchesIPVersion(ipVersion) && keep(set)
	if !eligible || s.scopesIPs {
		matched, altSet := s.MatchSNIWithSourceTLS(domain, srcMAC, 0, ipVersion, keep)
		if !matched && !eligible {
			return false, nil, ""
		}
		if matched {
			set = altSet
		}
	}

	s.learnedIPCacheMu.Lock()
	if current, ok := s.learnedIPCache[ipStr]; ok && current == entry {
		entry.learnedAt = time.Now()
		s.learnedIPCacheLRU.MoveToFront(entry.element)
	}
	s.learnedIPCacheMu.Unlock()
	return true, set, domain
}

func selectSetBySource(candidates []*config.SetConfig, srcMAC string, ipVersion uint8, keep SetFilter) (bool, *config.SetConfig) {
	return selectSetBySourceAndTLS(candidates, srcMAC, 0, ipVersion, keep)
}

func selectSetBySourceAndTLS(candidates []*config.SetConfig, srcMAC string, tlsVersion uint16, ipVersion uint8, keep SetFilter) (bool, *config.SetConfig) {
	if len(candidates) == 0 {
		return false, nil
	}

	for _, set := range candidates {
		if set.HasSourceFilter() && setMatchesSource(set, srcMAC) && set.MatchesTLSVersion(tlsVersion) && set.MatchesIPVersion(ipVersion) && keep.Keeps(set) {
			return true, set
		}
	}

	for _, set := range candidates {
		if !set.HasSourceFilter() && set.MatchesTLSVersion(tlsVersion) && set.MatchesIPVersion(ipVersion) && keep.Keeps(set) {
			return true, set
		}
	}

	if tlsVersion != 0 || ipVersion != 0 {
		return selectSetBySourceAndTLS(candidates, srcMAC, 0, 0, keep)
	}

	return false, nil
}

func (s *SuffixSet) KeepConnectionPolicy(previous *SuffixSet) {
	if previous != nil {
		s.connectionPolicy = previous.connectionPolicy
	}
}

func (s *SuffixSet) SameConnectionPolicy(previous *SuffixSet) bool {
	return s != nil && previous != nil && s.connectionPolicy != nil && s.connectionPolicy == previous.connectionPolicy
}
