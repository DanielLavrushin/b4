package geodat

import (
	"context"
	"errors"
	"sort"
	"sync"

	"github.com/daniellavrushin/b4/log"
)

type GeodataType int

const (
	GEOSITE GeodataType = iota
	GEOIP
)

// GeodataManager handles geodata file operations with caching and statistics
type GeodataManager struct {
	mu          sync.RWMutex
	geositePath string
	geoipPath   string

	categoryDomains       map[string][]string // category -> domains (cached)
	categoryDomainsCounts map[string]int      // category -> domain count (fast lookup)

	categoryIps       map[string][]string // category -> IPs (cached)
	categoryIpsCounts map[string]int      // category -> IP count (fast lookup)

	categoryList      map[string][]string // file path -> category names (cached)
	categoryListStamp map[string]string   // file path -> size:modtime the listing came from

	unreadSite map[string]unreadCategory
	unreadIP   map[string]unreadCategory
}

type unreadCategory struct {
	stamp string
	err   error
}

// NewGeodataManager creates a new geodata manager instance
func NewGeodataManager(geositePath, geoipPath string) *GeodataManager {
	return &GeodataManager{
		geositePath:           geositePath,
		geoipPath:             geoipPath,
		categoryDomains:       make(map[string][]string),
		categoryDomainsCounts: make(map[string]int),
		categoryIps:           make(map[string][]string),
		categoryIpsCounts:     make(map[string]int),
		categoryList:          make(map[string][]string),
		categoryListStamp:     make(map[string]string),
		unreadSite:            make(map[string]unreadCategory),
		unreadIP:              make(map[string]unreadCategory),
	}
}

func (gm *GeodataManager) unread(t GeodataType, category, stamp string) error {
	if stamp == "" {
		return nil
	}
	gm.mu.RLock()
	defer gm.mu.RUnlock()
	known := gm.unreadSite
	if t == GEOIP {
		known = gm.unreadIP
	}
	if u, ok := known[category]; ok && u.stamp == stamp {
		return u.err
	}
	return nil
}

func (gm *GeodataManager) noteUnread(t GeodataType, category, stamp string, err error) {
	var damage *DamageError
	if stamp == "" || !errors.As(err, &damage) {
		return
	}
	gm.mu.Lock()
	defer gm.mu.Unlock()
	if t == GEOIP {
		gm.unreadIP[category] = unreadCategory{stamp: stamp, err: err}
	} else {
		gm.unreadSite[category] = unreadCategory{stamp: stamp, err: err}
	}
}

// UpdatePaths updates the geodata file paths and clears cache if paths changed
func (gm *GeodataManager) UpdatePaths(geositePath, geoipPath string) {
	gm.mu.Lock()
	defer gm.mu.Unlock()

	pathsChanged := gm.geositePath != geositePath || gm.geoipPath != geoipPath

	gm.geositePath = geositePath
	gm.geoipPath = geoipPath

	if pathsChanged {
		gm.resetCachesLocked()
		log.Infof("Geodata paths updated, cache cleared")
	}
}

func (gm *GeodataManager) cacheLocked(t GeodataType) (path string, lists map[string][]string, counts map[string]int) {
	if t == GEOIP {
		return gm.geoipPath, gm.categoryIps, gm.categoryIpsCounts
	}
	return gm.geositePath, gm.categoryDomains, gm.categoryDomainsCounts
}

func (gm *GeodataManager) LoadGeoipCategory(category string) ([]string, error) {
	return gm.loadCategory(GEOIP, category)
}

func (gm *GeodataManager) LoadGeositeCategory(category string) ([]string, error) {
	return gm.loadCategory(GEOSITE, category)
}

func (gm *GeodataManager) loadCategory(t GeodataType, category string) ([]string, error) {
	name, noun, load := "geosite", "domains", LoadDomainsFromCategories
	if t == GEOIP {
		name, noun, load = "geoip", "IPs", LoadIpsFromCategories
	}

	gm.mu.RLock()
	path, lists, _ := gm.cacheLocked(t)
	list, exists := lists[category]
	gm.mu.RUnlock()

	if exists {
		log.Tracef("Using cached %s for category: %s (%d %s)", noun, category, len(list), noun)
		return list, nil
	}

	if path == "" {
		return nil, log.Errorf("%s path not configured", name)
	}

	stamp, _ := fileStamp(path)
	if err := gm.unread(t, category, stamp); err != nil {
		return nil, err
	}
	list, err := load(path, []string{category})
	if err != nil {
		gm.noteUnread(t, category, stamp, err)
		return nil, err
	}

	gm.mu.Lock()
	_, lists, counts := gm.cacheLocked(t)
	lists[category] = list
	counts[category] = len(list)
	gm.mu.Unlock()

	log.Tracef("Loaded and cached %d %s for category: %s", len(list), noun, category)
	return list, nil
}

func (gm *GeodataManager) GetGeositeCategoryCounts(categories []string) (map[string]int, error) {
	return gm.categoryCounts(GEOSITE, categories)
}

func (gm *GeodataManager) GetGeoipCategoryCounts(categories []string) (map[string]int, error) {
	return gm.categoryCounts(GEOIP, categories)
}

func (gm *GeodataManager) categoryCounts(t GeodataType, categories []string) (map[string]int, error) {
	if len(categories) == 0 {
		return make(map[string]int), nil
	}

	name, countIn := "geosite", CountDomainsInCategories
	if t == GEOIP {
		name, countIn = "geoip", CountIpsInCategories
	}

	counts := make(map[string]int, len(categories))
	missing := make([]string, 0, len(categories))

	gm.mu.RLock()
	path, _, cached := gm.cacheLocked(t)
	for _, category := range categories {
		if count, exists := cached[category]; exists {
			counts[category] = count
			continue
		}
		missing = append(missing, category)
	}
	gm.mu.RUnlock()

	stamp, _ := fileStamp(path)
	readable := missing[:0]
	for _, category := range missing {
		if gm.unread(t, category, stamp) != nil {
			counts[category] = 0
			continue
		}
		readable = append(readable, category)
	}
	missing = readable
	if len(missing) == 0 {
		return counts, nil
	}

	streamed, err := countIn(path, missing)
	if err != nil {
		log.Debugf("Failed to count %s categories %v: %v", name, missing, err)
		for _, category := range missing {
			counts[category] = 0
		}
		return counts, nil
	}

	gm.mu.Lock()
	_, _, cached = gm.cacheLocked(t)
	for _, category := range missing {
		counts[category] = streamed[category]
		cached[category] = streamed[category]
	}
	gm.mu.Unlock()

	return counts, nil
}

func (gm *GeodataManager) GeositeCategoryCached(category string) bool {
	gm.mu.RLock()
	defer gm.mu.RUnlock()
	_, cached := gm.categoryDomains[category]
	return cached
}

func (gm *GeodataManager) PreviewGeositeCategory(ctx context.Context, category string, limit int) ([]string, int, error) {
	gm.mu.RLock()
	domains, cached := gm.categoryDomains[category]
	path := gm.geositePath
	gm.mu.RUnlock()

	if cached {
		preview := domains
		if len(preview) > limit {
			preview = preview[:limit]
		}
		return preview, len(domains), nil
	}

	if path == "" {
		return nil, 0, log.Errorf("geosite path not configured")
	}

	return PreviewDomainsInCategory(ctx, path, category, limit)
}

func (gm *GeodataManager) RetainCategories(geositeCategories, geoipCategories []string) {
	keepSite := make(map[string]struct{}, len(geositeCategories))
	for _, c := range geositeCategories {
		keepSite[c] = struct{}{}
	}
	keepIp := make(map[string]struct{}, len(geoipCategories))
	for _, c := range geoipCategories {
		keepIp[c] = struct{}{}
	}

	gm.mu.Lock()
	defer gm.mu.Unlock()

	for category := range gm.categoryDomains {
		if _, ok := keepSite[category]; !ok {
			delete(gm.categoryDomains, category)
			delete(gm.categoryDomainsCounts, category)
			log.Tracef("Evicted geosite category %s from cache (no longer selected)", category)
		}
	}
	for category := range gm.categoryIps {
		if _, ok := keepIp[category]; !ok {
			delete(gm.categoryIps, category)
			delete(gm.categoryIpsCounts, category)
			log.Tracef("Evicted geoip category %s from cache (no longer selected)", category)
		}
	}
}

func (gm *GeodataManager) ListCategories(filePath string) ([]string, error) {
	stamp, ok := fileStamp(filePath)
	if ok {
		gm.mu.RLock()
		cached, hit := gm.categoryList[filePath]
		cachedStamp := gm.categoryListStamp[filePath]
		gm.mu.RUnlock()
		if hit && cachedStamp == stamp {
			return append([]string(nil), cached...), nil
		}
	}

	log.Tracef("Listing geo dat tags from %s", filePath)

	set := map[string]struct{}{}
	err := track(filePath, stamp, ok, scanEntries(filePath, func(tag string, _ *entryBody) error {
		set[tag] = struct{}{}
		return nil
	}))
	if err != nil {
		return nil, err
	}

	tags := make([]string, 0, len(set))
	for t := range set {
		tags = append(tags, t)
	}
	sort.Strings(tags)

	if ok {
		gm.mu.Lock()
		gm.categoryList[filePath] = tags
		gm.categoryListStamp[filePath] = stamp
		gm.mu.Unlock()
	}

	return tags, nil
}

func (gm *GeodataManager) PreloadCategories(t GeodataType, categories []string) (map[string]int, error) {
	log.Infof("Preloading %d geodata categories...", len(categories))

	counts := make(map[string]int, len(categories))
	missing := make([]string, 0, len(categories))

	gm.mu.RLock()
	path, lists, _ := gm.cacheLocked(t)
	for _, category := range categories {
		if list, ok := lists[category]; ok {
			counts[category] = len(list)
			continue
		}
		missing = append(missing, category)
	}
	gm.mu.RUnlock()

	if len(missing) > 0 && path != "" {
		load := LoadDomainsByCategory
		if t == GEOIP {
			load = LoadIpsByCategory
		}
		stamp, _ := fileStamp(path)
		found, err := load(path, missing)
		if err != nil && !errors.As(err, new(*DamageError)) {
			log.Errorf("Failed to preload categories: %v", err)
		}
		for _, category := range missing {
			if _, ok := found[category]; !ok && err != nil {
				gm.noteUnread(t, category, stamp, err)
			}
		}

		gm.mu.Lock()
		_, lists, sizes := gm.cacheLocked(t)
		for _, category := range missing {
			list, ok := found[category]
			if !ok && err != nil {
				counts[category] = 0
				continue
			}
			if list == nil {
				list = []string{}
			}
			lists[category] = list
			sizes[category] = len(list)
			counts[category] = len(list)
		}
		gm.mu.Unlock()
	} else {
		for _, category := range missing {
			counts[category] = 0
		}
	}

	total := 0
	for _, n := range counts {
		total += n
	}
	log.Infof("Preloaded %d entries across %d categories", total, len(counts))
	return counts, nil
}

// ClearCache clears all cached data
func (gm *GeodataManager) ClearCache() {
	gm.mu.Lock()
	defer gm.mu.Unlock()

	gm.resetCachesLocked()
	log.Infof("Geodata cache cleared")
}

func (gm *GeodataManager) resetCachesLocked() {
	gm.categoryDomains = make(map[string][]string)
	gm.categoryDomainsCounts = make(map[string]int)
	gm.categoryIps = make(map[string][]string)
	gm.categoryIpsCounts = make(map[string]int)
	gm.categoryList = make(map[string][]string)
	gm.categoryListStamp = make(map[string]string)
	gm.unreadSite = make(map[string]unreadCategory)
	gm.unreadIP = make(map[string]unreadCategory)
}

func (gm *GeodataManager) IsGeositeConfigured() bool {
	gm.mu.RLock()
	defer gm.mu.RUnlock()
	return gm.geositePath != ""
}

func (gm *GeodataManager) IsGeoipConfigured() bool {
	gm.mu.RLock()
	defer gm.mu.RUnlock()
	return gm.geoipPath != ""
}

// GetGeositePath returns the current geosite path
func (gm *GeodataManager) GetGeositePath() string {
	gm.mu.RLock()
	defer gm.mu.RUnlock()
	return gm.geositePath
}

func (gm *GeodataManager) GetGeoipPath() string {
	gm.mu.RLock()
	defer gm.mu.RUnlock()
	return gm.geoipPath
}
