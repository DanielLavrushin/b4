package hub

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/hubwire"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/netprobe"
)

const (
	DefaultBaseURL = "https://hub.b4core.app"
	DirName        = ".hub"
	RequestTimeout = 60 * time.Second

	baseScheme  = "https://"
	plainScheme = "http://"

	maxHubAddresses = 8
)

var DefaultBases = []string{DefaultBaseURL}

type Options struct {
	Version      string
	HTTPClient   *http.Client
	PlainClient  *http.Client
	BuiltinBases []string
	Now          func() time.Time
}

type CategoryMatcher func(domain string, categories []string) (string, bool)

type Service struct {
	getCfg  func() *config.Config
	version string
	http    *http.Client
	builtin []string
	now     func() time.Time

	plainMu    sync.Mutex
	plain      *http.Client
	plainMark  uint
	plainFixed bool

	mu            sync.RWMutex
	manifest      *hubwire.Manifest
	catalogue     *hubwire.Catalogue
	byID          map[string]*hubwire.CatalogueSet
	groups        []*hubwire.CatalogueGroup
	groupByID     map[string]*hubwire.CatalogueGroup
	lastSync      time.Time
	lastError     string
	preferredBase string
	syncedBase    string
	plainMode     bool
	addresses     []string

	identityMu      sync.Mutex
	identity        *hubwire.Identity
	identityCreated time.Time

	networkMu     sync.Mutex
	network       Network
	hubNetwork    Network
	networkPinned bool
	networkReadAt time.Time

	trustMu       sync.RWMutex
	mirrors       []string
	mirrorsKey    string
	categoryMatch CategoryMatcher
	revoked       []string

	syncMu sync.Mutex

	runMu   sync.Mutex
	stop    chan struct{}
	stopped chan struct{}
	kick    chan struct{}
	cancel  context.CancelFunc
}

func hubClient(mark int) *http.Client {
	client := netprobe.HTTPClient(mark, RequestTimeout)
	client.Transport.(*http.Transport).MaxResponseHeaderBytes = responseLimit
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

func New(getCfg func() *config.Config, opts Options) *Service {
	s := &Service{
		getCfg:     getCfg,
		version:    opts.Version,
		http:       opts.HTTPClient,
		plain:      opts.PlainClient,
		plainFixed: opts.PlainClient != nil,
		builtin:    opts.BuiltinBases,
		now:        opts.Now,
	}
	if s.http == nil {
		s.http = hubClient(int(config.SelfDialMark))
	}
	if s.builtin == nil {
		s.builtin = DefaultBases
	}
	if s.now == nil {
		s.now = time.Now
	}
	s.loadTrust()
	s.loadStored()
	s.loadNetwork()
	return s
}

func (s *Service) SetCategoryMatcher(fn CategoryMatcher) {
	s.trustMu.Lock()
	s.categoryMatch = fn
	s.trustMu.Unlock()
}

func (s *Service) categoryMatcher() CategoryMatcher {
	s.trustMu.RLock()
	defer s.trustMu.RUnlock()
	return s.categoryMatch
}

func (s *Service) Version() string {
	return s.version
}

func (s *Service) Dir() string {
	return filepath.Join(filepath.Dir(s.getCfg().ConfigPath), DirName)
}

func (s *Service) ensureDir() error {
	return os.MkdirAll(s.Dir(), 0700)
}

func (s *Service) Enabled() bool {
	return s.getCfg().System.Hub.Enabled
}

func (s *Service) TrustedKeys() []string {
	if key := strings.TrimSpace(s.getCfg().System.Hub.PublicKey); key != "" {
		return s.withoutRevoked([]string{key})
	}
	return s.withoutRevoked(append([]string(nil), hubwire.BuiltinHubKeys...))
}

func (s *Service) Configured() bool {
	for _, key := range s.TrustedKeys() {
		if _, err := hubwire.DecodeKey(key); err == nil {
			return true
		}
	}
	return false
}

func (s *Service) ready() bool {
	return s.Enabled() && s.Configured()
}

func NormalizeBaseURL(raw string) string {
	base := strings.TrimSpace(raw)
	if base == "" {
		return ""
	}
	base = strings.TrimRight(base, "/")
	plain := strings.HasPrefix(base, plainScheme)
	if !strings.HasPrefix(base, baseScheme) && !plain {
		return ""
	}
	for _, r := range base {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return ""
		}
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	if plain && !localHost(u.Hostname()) {
		return ""
	}
	return base
}

func localHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func (s *Service) BaseURLs() []string {
	seen := map[string]bool{}
	hubCfg := s.getCfg().System.Hub
	configured := hubCfg.URLs
	mirrors := s.KnownMirrors()
	lists := [][]string{configured, s.builtin, mirrors}
	if strings.TrimSpace(hubCfg.PublicKey) != "" && len(configured) > 0 {
		lists = [][]string{configured, mirrors}
	}
	out := make([]string, 0, len(configured)+len(mirrors)+len(s.builtin))
	for _, list := range lists {
		for _, raw := range list {
			base := NormalizeBaseURL(raw)
			if base == "" || seen[base] {
				continue
			}
			seen[base] = true
			out = append(out, base)
		}
	}
	return out
}

func (s *Service) orderedBases() []string {
	bases := s.BaseURLs()
	s.mu.RLock()
	preferred := s.preferredBase
	s.mu.RUnlock()
	if preferred == "" {
		return bases
	}
	out := make([]string, 0, len(bases))
	for _, base := range bases {
		if base == preferred {
			out = append(out, base)
		}
	}
	for _, base := range bases {
		if base != preferred {
			out = append(out, base)
		}
	}
	return out
}

func (s *Service) setPreferredBase(base string) {
	s.mu.Lock()
	s.preferredBase = base
	s.mu.Unlock()
}

func (s *Service) dropUntrusted(trusted []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.manifest == nil || slices.Contains(trusted, s.manifest.KeyID) {
		return
	}
	log.Infof("hub: dropping the catalogue signed by %s, that key is no longer trusted", s.manifest.KeyID)
	s.manifest = nil
	s.catalogue = nil
	s.byID = nil
	s.groups = nil
	s.groupByID = nil
}

func (s *Service) install(m *hubwire.Manifest, cat *hubwire.Catalogue) {
	byID := make(map[string]*hubwire.CatalogueSet, len(cat.Sets))
	for i := range cat.Sets {
		byID[cat.Sets[i].ID] = &cat.Sets[i]
	}
	groups := listedGroups(cat, byID)
	groupByID := make(map[string]*hubwire.CatalogueGroup, len(groups))
	for _, g := range groups {
		groupByID[g.ID] = g
	}
	s.mu.Lock()
	s.manifest = m
	s.catalogue = cat
	s.byID = byID
	s.groups = groups
	s.groupByID = groupByID
	s.mu.Unlock()
}

func (s *Service) loadStored() {
	st := s.store()
	m, err := st.loadManifest()
	if err != nil {
		if !os.IsNotExist(err) {
			log.Warnf("hub: stored manifest ignored: %v", err)
		}
		return
	}
	if err := hubwire.VerifyManifest(m, s.TrustedKeys()); err != nil {
		log.Warnf("hub: stored manifest ignored: %v", err)
		return
	}
	cat, err := st.loadCatalogue(m.Catalogue)
	if err != nil {
		log.Warnf("hub: stored catalogue ignored: %v", err)
		return
	}
	s.install(m, cat)
	log.Infof("hub: loaded catalogue %d-%d with %d sets", cat.Epoch, cat.Seq, len(cat.Sets))
}

func (s *Service) Manifest() *hubwire.Manifest {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.manifest
}

func (s *Service) catalogueLoaded() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.catalogue != nil
}

func (s *Service) bypassMark() uint {
	if cfg := s.getCfg(); cfg != nil {
		return cfg.MainInjectedMark()
	}
	return config.DefaultConfig.Queue.Mark
}

func (s *Service) client() *http.Client {
	s.mu.RLock()
	plain := s.plainMode
	s.mu.RUnlock()
	if plain {
		return s.plainClient()
	}
	return s.http
}

func (s *Service) plainClient() *http.Client {
	s.plainMu.Lock()
	defer s.plainMu.Unlock()
	if s.plainFixed {
		return s.plain
	}
	if mark := s.bypassMark(); s.plain == nil || mark != s.plainMark {
		if s.plain != nil {
			s.plain.CloseIdleConnections()
		}
		s.plain = hubClient(int(mark))
		s.plainMark = mark
	}
	return s.plain
}

func (s *Service) noteAddress(hostport string) {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil || net.ParseIP(host) == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := []string{host}
	for _, addr := range s.addresses {
		if addr != host && len(kept) < maxHubAddresses {
			kept = append(kept, addr)
		}
	}
	s.addresses = kept
}

func (s *Service) ConnectedAddresses() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]string(nil), s.addresses...)
}

func (s *Service) PlainMode() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.plainMode
}

func (s *Service) setPlainMode(plain bool) {
	s.mu.Lock()
	s.plainMode = plain
	s.mu.Unlock()
}

func (s *Service) markSynced(base string) {
	s.mu.Lock()
	s.lastSync = s.now()
	s.lastError = ""
	s.syncedBase = base
	s.mu.Unlock()
}

func (s *Service) markFailed(err error) {
	s.mu.Lock()
	s.lastError = err.Error()
	s.syncedBase = ""
	s.mu.Unlock()
}
