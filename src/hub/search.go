package hub

import (
	"sort"
	"strings"

	"github.com/daniellavrushin/b4/hubwire"
	"github.com/daniellavrushin/b4/sni"
	"golang.org/x/net/publicsuffix"
)

const (
	MatchViaDomain   = "domain"
	MatchViaCategory = "category"
	MatchViaTitle    = "title"

	DefaultSearchLimit = 50
)

type Match struct {
	Entry    string `json:"entry"`
	Relation string `json:"relation"`
	Via      string `json:"via"`
}

type Result struct {
	Set     *hubwire.CatalogueSet
	Match   *Match
	Display hubwire.Displayed
}

func setActive(cs *hubwire.CatalogueSet) bool {
	return cs.Status == "" || cs.Status == hubwire.SetStatusActive
}

func setListed(cs *hubwire.CatalogueSet) bool {
	return setActive(cs) || cs.Status == hubwire.SetStatusGrouped
}

func stringList(v interface{}) []string {
	items, ok := v.([]interface{})
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func TargetList(projection map[string]interface{}, key string) []string {
	targets, ok := projection["targets"].(map[string]interface{})
	if !ok {
		return nil
	}
	return stringList(targets[key])
}

func RegistrableBaseName(domain string) string {
	domain = strings.TrimPrefix(sni.NormalizeDomain(domain), "www.")
	registered, err := publicsuffix.EffectiveTLDPlusOne(domain)
	if err != nil {
		registered = domain
	}
	parts := strings.Split(registered, ".")
	if len(parts) == 0 {
		return ""
	}
	return strings.ToLower(parts[0])
}

func titleHas(title, text string) bool {
	return strings.Contains(strings.ToLower(title), text)
}

func matchSet(cs *hubwire.CatalogueSet, domain, baseName string, resolve CategoryMatcher, wide bool) *Match {
	var best, subdomain *Match
	bestRank := 0
	for _, entry := range TargetList(cs.Set, "sni_domains") {
		rel, matched := sni.MatchDomainEntry(entry, domain)
		switch rel {
		case sni.RelationExact, sni.RelationCovered, sni.RelationRegexp:
		case sni.RelationCovers:
			if wide && subdomain == nil && strings.Contains(domain, ".") {
				subdomain = &Match{Entry: matched, Relation: string(rel), Via: MatchViaDomain}
			}
			continue
		default:
			continue
		}
		if rank := rel.Priority(); rank > bestRank {
			bestRank = rank
			best = &Match{Entry: matched, Relation: string(rel), Via: MatchViaDomain}
		}
	}
	if best != nil {
		return best
	}
	categories := TargetList(cs.Set, "geosite_categories")
	if baseName != "" {
		for _, category := range categories {
			if strings.EqualFold(strings.TrimSpace(category), baseName) {
				return &Match{Entry: category, Relation: string(sni.RelationCovered), Via: MatchViaCategory}
			}
		}
	}
	if resolve != nil && domain != "" && len(categories) > 0 {
		if category, ok := resolve(domain, categories); ok {
			return &Match{Entry: category, Relation: string(sni.RelationCovered), Via: MatchViaCategory}
		}
	}
	if subdomain == nil && wide && titleHas(cs.Title, domain) {
		return &Match{Entry: cs.Title, Via: MatchViaTitle}
	}
	return subdomain
}

func matchRank(m *Match) int {
	if m == nil {
		return 0
	}
	if m.Relation == string(sni.RelationCovers) {
		return 1
	}
	if m.Via == MatchViaTitle {
		return 2
	}
	if m.Via == MatchViaCategory {
		return 3
	}
	return 2 + sni.DomainRelation(m.Relation).Priority()
}

func bucketRank(bucket string) int {
	switch bucket {
	case hubwire.BucketASN:
		return 3
	case hubwire.BucketCountry:
		return 2
	case hubwire.BucketGlobal:
		return 1
	}
	return 0
}

func rankResults(results []Result) {
	sort.SliceStable(results, func(i, j int) bool {
		a, b := results[i], results[j]
		if ra, rb := matchRank(a.Match), matchRank(b.Match); ra != rb {
			return ra > rb
		}
		if ba, bb := bucketRank(a.Display.Bucket), bucketRank(b.Display.Bucket); ba != bb {
			return ba > bb
		}
		if a.Display.Score != b.Display.Score {
			return a.Display.Score > b.Display.Score
		}
		if a.Display.N != b.Display.N {
			return a.Display.N > b.Display.N
		}
		if a.Set.UpdatedAt != b.Set.UpdatedAt {
			return a.Set.UpdatedAt > b.Set.UpdatedAt
		}
		return a.Set.ID < b.Set.ID
	})
}

func (s *Service) Search(domain string, limit int) ([]Result, int) {
	return s.search(domain, limit, false, false)
}

func (s *Service) SearchWithGrouped(domain string, limit int) ([]Result, int) {
	return s.search(domain, limit, true, false)
}

func (s *Service) SearchWide(domain string, limit int) ([]Result, int) {
	return s.search(domain, limit, false, true)
}

func activeOrInGroup(groups []*hubwire.CatalogueGroup) func(*hubwire.CatalogueSet) bool {
	members := map[string]bool{}
	for _, g := range groups {
		for _, m := range g.Members {
			members[m.SetID] = true
		}
	}
	return func(cs *hubwire.CatalogueSet) bool {
		return setActive(cs) || cs.Status == hubwire.SetStatusGrouped && members[cs.ID]
	}
}

func (s *Service) search(domain string, limit int, withGrouped, wide bool) ([]Result, int) {
	domain = sni.NormalizeDomain(domain)
	baseName := ""
	if domain != "" {
		baseName = RegistrableBaseName(domain)
	}
	net := s.Network()
	resolve := s.categoryMatcher()

	s.mu.RLock()
	cat, groups := s.catalogue, s.groups
	s.mu.RUnlock()
	if cat == nil {
		return []Result{}, 0
	}
	keep := setActive
	if withGrouped {
		keep = activeOrInGroup(groups)
	}

	results := make([]Result, 0, len(cat.Sets))
	for i := range cat.Sets {
		cs := &cat.Sets[i]
		if !keep(cs) {
			continue
		}
		var m *Match
		if domain != "" {
			m = matchSet(cs, domain, baseName, resolve, wide)
			if m == nil {
				continue
			}
		}
		results = append(results, Result{Set: cs, Match: m, Display: hubwire.PickScore(cs.Scores, net.ASN, net.CC)})
	}
	rankResults(results)
	total := len(results)
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if len(results) > limit {
		results = results[:limit]
	}
	return results, total
}

func (s *Service) Get(id string) (Result, bool) {
	s.mu.RLock()
	cs, ok := s.byID[id]
	s.mu.RUnlock()
	if !ok {
		return Result{}, false
	}
	net := s.Network()
	return Result{Set: cs, Display: hubwire.PickScore(cs.Scores, net.ASN, net.CC)}, true
}
