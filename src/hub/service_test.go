package hub

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/hub/hubtest"
	"github.com/daniellavrushin/b4/hubwire"
)

type testBox struct {
	cfg *atomic.Pointer[config.Config]
	svc *Service
}

func newTestBox(t *testing.T, f *hubtest.FakeHub, dir string) *testBox {
	t.Helper()
	cfg := f.Config(t, filepath.Join(dir, "config.json"))
	ptr := &atomic.Pointer[config.Config]{}
	ptr.Store(cfg)
	svc := New(func() *config.Config { return ptr.Load() }, Options{Version: "1.83.0", HTTPClient: f.Client(), BuiltinBases: []string{}})
	return &testBox{cfg: ptr, svc: svc}
}

func (b *testBox) update(fn func(cfg *config.Config)) {
	clone := b.cfg.Load().Clone()
	fn(clone)
	b.cfg.Store(clone)
}

func strategySet(name string, domains []string, categories []string, ttl uint8) config.SetConfig {
	set := config.NewSetConfig()
	set.Name = name
	set.Targets.SNIDomains = domains
	set.Targets.GeoSiteCategories = categories
	set.Fragmentation.Strategy = "tls"
	set.Faking.SNI = true
	set.Faking.TTL = ttl
	return set
}

func sampleCatalogue(t *testing.T, epoch, seq int64) *hubwire.Catalogue {
	t.Helper()
	byDomain := strategySet("YouTube direct", []string{"youtube.com"}, nil, 7)
	byCategory := strategySet("YouTube category", nil, []string{"youtube"}, 8)
	pending := strategySet("Not yet reviewed", []string{"youtube.com"}, nil, 9)
	direct, _ := hubtest.CatalogueSet(t, "direct", 1, &byDomain, nil)
	category, _ := hubtest.CatalogueSet(t, "category", 1, &byCategory, nil)
	unreviewed, _ := hubtest.CatalogueSet(t, "pending", 1, &pending, nil)
	unreviewed.Status = hubwire.SetStatusPending
	category.Scores.Global = hubwire.Score{Score: 0.9, N: 5, Devices: 4}
	return &hubwire.Catalogue{Epoch: epoch, Seq: seq, Sets: []hubwire.CatalogueSet{category, direct, unreviewed}}
}

func TestSyncStoresAndReloadsTheCatalogue(t *testing.T) {
	f := hubtest.New(t)
	f.Publish(t, sampleCatalogue(t, 1, 3), time.Now().Add(7*24*time.Hour))
	dir := t.TempDir()
	box := newTestBox(t, f, dir)

	changed, err := box.svc.Sync(context.Background())
	if err != nil || !changed {
		t.Fatalf("first sync must fetch the catalogue: changed=%v err=%v", changed, err)
	}
	st := box.svc.Status()
	if st.Catalogue == nil || st.Catalogue.Epoch != 1 || st.Catalogue.Seq != 3 || st.Catalogue.Sets != 3 || st.Catalogue.Expired {
		t.Fatalf("unexpected catalogue status %+v", st.Catalogue)
	}
	if st.LastSync == "" || st.LastError != "" || !st.Enabled || !st.Configured {
		t.Errorf("unexpected status %+v", st)
	}

	changed, err = box.svc.Sync(context.Background())
	if err != nil || changed {
		t.Errorf("a second sync of the same manifest must be a no-op: changed=%v err=%v", changed, err)
	}

	reloaded := newTestBox(t, f, dir)
	if m := reloaded.svc.Manifest(); m == nil || m.Seq != 3 {
		t.Fatalf("a new service must load the stored catalogue, got %+v", m)
	}
	if _, ok := reloaded.svc.Get("direct"); !ok {
		t.Errorf("stored catalogue must be searchable before any sync")
	}
}

func TestSyncIgnoresOlderManifestsAndReportsExpiry(t *testing.T) {
	f := hubtest.New(t)
	f.Publish(t, sampleCatalogue(t, 2, 5), time.Now().Add(24*time.Hour))
	box := newTestBox(t, f, t.TempDir())
	if _, err := box.svc.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}

	f.Publish(t, sampleCatalogue(t, 2, 4), time.Now().Add(24*time.Hour))
	changed, err := box.svc.Sync(context.Background())
	if err != nil || changed {
		t.Errorf("an older seq must not replace the stored catalogue: changed=%v err=%v", changed, err)
	}
	if m := box.svc.Manifest(); m.Seq != 5 {
		t.Errorf("stored manifest was replaced by an older one: seq %d", m.Seq)
	}

	f.Publish(t, sampleCatalogue(t, 3, 1), time.Now().Add(-time.Hour))
	changed, err = box.svc.Sync(context.Background())
	if err != nil || !changed {
		t.Fatalf("a new epoch must be accepted even with a lower seq: changed=%v err=%v", changed, err)
	}
	st := box.svc.Status()
	if st.Catalogue == nil || st.Catalogue.Epoch != 3 || !st.Catalogue.Expired {
		t.Errorf("an expired manifest must be kept and reported as expired: %+v", st.Catalogue)
	}
}

func TestSyncFailsWhenANewerCatalogueIsNotDelivered(t *testing.T) {
	stale := hubtest.New(t)
	fresh := hubtest.New(t)
	fresh.Identity = stale.Identity
	stale.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	fresh.Publish(t, sampleCatalogue(t, 1, 2), time.Now().Add(time.Hour))
	box := newTestBox(t, stale, t.TempDir())
	box.update(func(cfg *config.Config) { cfg.System.Hub.URLs = []string{stale.URL(), fresh.URL()} })

	stale.SetDown(true)
	if changed, err := box.svc.Sync(context.Background()); err != nil || !changed {
		t.Fatalf("the fresh base must be synced while the first one is down: changed=%v err=%v", changed, err)
	}
	if st := box.svc.Status(); st.Active != fresh.URL() {
		t.Errorf("the status must name the base that delivered the catalogue, got %q", st.Active)
	}
	stale.SetDown(false)

	fresh.Publish(t, sampleCatalogue(t, 1, 3), time.Now().Add(time.Hour))
	fresh.SetCatalogueMissing(true)
	changed, err := box.svc.Sync(context.Background())
	if !errors.Is(err, ErrUnreachable) || changed {
		t.Fatalf("a newer catalogue that cannot be fetched must fail the sync: changed=%v err=%v", changed, err)
	}
	if m := box.svc.Manifest(); m == nil || m.Seq != 2 {
		t.Errorf("the stored catalogue must survive the failed sync")
	}
	if st := box.svc.Status(); st.LastError == "" || st.Active != "" {
		t.Errorf("a failed sync must be reported without an answering base: %+v", st)
	}

	fresh.SetCatalogueMissing(false)
	if changed, err := box.svc.Sync(context.Background()); err != nil || !changed {
		t.Fatalf("the newer catalogue must be picked up once it is served: changed=%v err=%v", changed, err)
	}
	if m := box.svc.Manifest(); m.Seq != 3 {
		t.Errorf("stored manifest seq %d, want 3", m.Seq)
	}

	fresh.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	if changed, err := box.svc.Sync(context.Background()); err != nil || changed {
		t.Errorf("bases that only serve older catalogues are not a failure: changed=%v err=%v", changed, err)
	}
	if st := box.svc.Status(); st.Active != "" {
		t.Errorf("no base delivered the stored catalogue, yet the status names %q", st.Active)
	}
}

type failingTransport struct{ calls atomic.Int32 }

func (f *failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	f.calls.Add(1)
	return nil, errors.New("read: connection reset by peer")
}

func TestSyncFallsBackToTheBypassMarkWhenOwnProcessingBreaksTheConnection(t *testing.T) {
	f := hubtest.New(t)
	f.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	dir := t.TempDir()
	cfg := f.Config(t, filepath.Join(dir, "config.json"))
	ptr := &atomic.Pointer[config.Config]{}
	ptr.Store(cfg)
	broken := &failingTransport{}
	svc := New(func() *config.Config { return ptr.Load() }, Options{
		Version:      "1.83.0",
		HTTPClient:   &http.Client{Transport: broken},
		PlainClient:  f.Client(),
		BuiltinBases: []string{},
	})

	if changed, err := svc.Sync(context.Background()); err != nil || !changed {
		t.Fatalf("the sync must succeed through the bypass client: changed=%v err=%v", changed, err)
	}
	st := svc.Status()
	if !st.SelfBypass || st.LastError != "" || st.Active != f.URL() {
		t.Fatalf("status must report the bypass and a clean sync: %+v", st)
	}
	if broken.calls.Load() == 0 {
		t.Fatalf("the protected client must be tried first")
	}

	protectedCalls := broken.calls.Load()
	f.Publish(t, sampleCatalogue(t, 1, 2), time.Now().Add(time.Hour))
	if changed, err := svc.Sync(context.Background()); err != nil || !changed {
		t.Fatalf("the next sync must go straight to the bypass client: changed=%v err=%v", changed, err)
	}
	if broken.calls.Load() != protectedCalls {
		t.Errorf("the protected client was tried again although the bypass one worked last time")
	}
	if !svc.PlainMode() {
		t.Errorf("the bypass mode must stick while it works")
	}

	f.SetDown(true)
	if _, err := svc.Sync(context.Background()); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("a hub that answers 503 must fail the sync, got %v", err)
	}
	if !svc.PlainMode() {
		t.Errorf("a failed sync must keep the last working mode")
	}
	if st := svc.Status(); st.LastError == "" || st.Active != "" {
		t.Errorf("the failure must be visible: %+v", st)
	}
}

func serviceWithClients(t *testing.T, f *hubtest.FakeHub, protected, plain *http.Client, edit func(*config.Config)) *Service {
	t.Helper()
	cfg := f.Config(t, filepath.Join(t.TempDir(), "config.json"))
	if edit != nil {
		edit(cfg)
	}
	ptr := &atomic.Pointer[config.Config]{}
	ptr.Store(cfg)
	return New(func() *config.Config { return ptr.Load() }, Options{
		Version:      "1.83.0",
		HTTPClient:   protected,
		PlainClient:  plain,
		BuiltinBases: []string{},
	})
}

func TestSyncDoesNotRetryWhenTheHubAnswered(t *testing.T) {
	f := hubtest.New(t)
	f.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	f.SetDown(true)
	plain := &failingTransport{}
	svc := serviceWithClients(t, f, f.Client(), &http.Client{Transport: plain}, nil)

	if _, err := svc.Sync(context.Background()); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("expected an unreachable failure, got %v", err)
	}
	if plain.calls.Load() != 0 || svc.PlainMode() {
		t.Errorf("the hub answered 503, so b4's own packet processing did not break the connection and the bypass must not be tried")
	}
}

func TestSyncRetriesARefusedBaseAfterASignerFailure(t *testing.T) {
	f := hubtest.New(t)
	f.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	other, _ := hubwire.NewIdentity()
	plain := &failingTransport{}
	svc := serviceWithClients(t, f, f.Client(), &http.Client{Transport: plain}, func(cfg *config.Config) {
		cfg.System.Hub.URLs = []string{"https://127.0.0.1:9", f.URL()}
		cfg.System.Hub.PublicKey = other.KeyID()
	})

	if _, err := svc.Sync(context.Background()); !errors.Is(err, hubwire.ErrManifestSigner) {
		t.Fatalf("expected the signer failure of the last base, got %v", err)
	}
	if plain.calls.Load() == 0 {
		t.Errorf("the refused base must still be retried over the bypass when a later base failed the signer check")
	}
}

func TestSyncNamesBothPathsWhenBothFail(t *testing.T) {
	f := hubtest.New(t)
	f.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	svc := serviceWithClients(t, f, &http.Client{Transport: &failingTransport{}}, &http.Client{Transport: &failingTransport{}}, nil)

	_, err := svc.Sync(context.Background())
	if !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "; with b4's own packet processing bypassed: ") {
		t.Fatalf("the error must carry the failure of each path, got %v", err)
	}
	if st := svc.Status(); !strings.Contains(st.LastError, "with b4's own packet processing bypassed: ") {
		t.Errorf("the status must carry both failures too: %q", st.LastError)
	}
	if svc.PlainMode() {
		t.Errorf("a failure on both paths must keep the mode the sync started in")
	}
}

func TestSyncDoesNotRetryOnASignerOrLookupFailure(t *testing.T) {
	f := hubtest.New(t)
	f.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	dir := t.TempDir()
	cfg := f.Config(t, filepath.Join(dir, "config.json"))
	ptr := &atomic.Pointer[config.Config]{}
	ptr.Store(cfg)
	plain := &failingTransport{}
	svc := New(func() *config.Config { return ptr.Load() }, Options{
		Version:      "1.83.0",
		HTTPClient:   f.Client(),
		PlainClient:  &http.Client{Transport: plain},
		BuiltinBases: []string{},
	})
	other, _ := hubwire.NewIdentity()
	clone := cfg.Clone()
	clone.System.Hub.PublicKey = other.KeyID()
	ptr.Store(clone)
	if _, err := svc.Sync(context.Background()); !errors.Is(err, hubwire.ErrManifestSigner) {
		t.Fatalf("expected a signer failure, got %v", err)
	}
	if plain.calls.Load() != 0 || svc.PlainMode() {
		t.Errorf("a signer failure must not be retried with the other mark")
	}

	ptr.Store(cfg)
	lookup := cfg.Clone()
	lookup.System.Hub.URLs = []string{"https://hub.invalid"}
	ptr.Store(lookup)
	if _, err := svc.Sync(context.Background()); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("expected an unreachable failure, got %v", err)
	}
	if plain.calls.Load() != 0 || svc.PlainMode() {
		t.Errorf("a lookup failure must not be retried with the other mark")
	}
}

func TestSyncNamesWhyABaseDidNotAnswer(t *testing.T) {
	f := hubtest.New(t)
	f.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	box := newTestBox(t, f, t.TempDir())
	f.SetDown(true)
	_, err := box.svc.Sync(context.Background())
	if !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), f.URL()+" did not answer: ") || strings.HasSuffix(err.Error(), "did not answer: ") {
		t.Fatalf("the error must carry the base and the cause, got %v", err)
	}
	if st := box.svc.Status(); !strings.Contains(st.LastError, "did not answer: ") {
		t.Errorf("the status must carry the cause too: %q", st.LastError)
	}

	f.SetDown(false)
	other := hubtest.New(t)
	other.Identity = f.Identity
	other.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	other.SetDown(true)
	box.update(func(cfg *config.Config) { cfg.System.Hub.URLs = []string{other.URL(), "https://127.0.0.1:9", f.URL()} })
	f.SetDown(true)
	_, err = box.svc.Sync(context.Background())
	if err == nil {
		t.Fatal("every base is down, the sync must fail")
	}
	for _, base := range []string{other.URL(), "https://127.0.0.1:9", f.URL()} {
		if !strings.Contains(err.Error(), base) {
			t.Errorf("the error must name every base that failed, %s is missing in %v", base, err)
		}
	}
	if strings.Index(err.Error(), other.URL()) > strings.Index(err.Error(), f.URL()) {
		t.Errorf("the bases must be listed in the order they were tried: %v", err)
	}
}

func TestSyncRefusesAnUntrustedSigner(t *testing.T) {
	f := hubtest.New(t)
	f.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	box := newTestBox(t, f, t.TempDir())
	other, _ := hubwire.NewIdentity()
	box.update(func(cfg *config.Config) { cfg.System.Hub.PublicKey = other.KeyID() })

	_, err := box.svc.Sync(context.Background())
	if !errors.Is(err, ErrUnreachable) || !errors.Is(err, hubwire.ErrManifestSigner) {
		t.Fatalf("a manifest signed by another key must be refused, got %v", err)
	}
	if box.svc.Status().LastError == "" {
		t.Errorf("the failure must be visible in the status")
	}

	builtin := hubwire.BuiltinHubKeys
	hubwire.BuiltinHubKeys = nil
	t.Cleanup(func() { hubwire.BuiltinHubKeys = builtin })
	box.update(func(cfg *config.Config) { cfg.System.Hub.PublicKey = "" })
	if box.svc.Configured() {
		t.Fatal("with no key the service is not configured")
	}
	if _, err := box.svc.Sync(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("expected ErrNotConfigured, got %v", err)
	}
}

func TestOnlyTheWideSearchFindsSubdomainsAndTitles(t *testing.T) {
	f := hubtest.New(t)
	subdomain := strategySet("Subdomain only", []string{"suggestqueries.google.com"}, nil, 7)
	category := strategySet("Category", []string{"fonts.google.com"}, []string{"google"}, 8)
	named := strategySet("My Google.com fix", []string{"example.org"}, nil, 10)
	both := strategySet("Also Google.com", []string{"fonts.google.com"}, nil, 11)
	exact := strategySet("Exact", []string{"mail.google.com", "google.com"}, nil, 9)
	sub, _ := hubtest.CatalogueSet(t, "sub", 1, &subdomain, nil)
	cat, _ := hubtest.CatalogueSet(t, "category", 1, &category, nil)
	direct, _ := hubtest.CatalogueSet(t, "exact", 1, &exact, nil)
	title, _ := hubtest.CatalogueSet(t, "title", 1, &named, nil)
	titled, _ := hubtest.CatalogueSet(t, "titled", 1, &both, nil)
	sub.Scores.Global = hubwire.Score{Score: 0.9, N: 5, Devices: 4}
	f.Publish(t, &hubwire.Catalogue{Epoch: 1, Seq: 1, Sets: []hubwire.CatalogueSet{sub, title, titled, cat, direct}, Groups: []hubwire.CatalogueGroup{
		{ID: "g-sub", Version: 1, Title: "Trinity", Members: []hubwire.CatalogueGroupMember{{SetID: "sub"}}},
	}}, time.Now().Add(time.Hour))
	box := newTestBox(t, f, t.TempDir())
	if _, err := box.svc.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}

	found := func(results []Result, _ int) string {
		var out []string
		for _, r := range results {
			out = append(out, r.Set.ID+":"+r.Match.Relation+":"+r.Match.Via+":"+r.Match.Entry)
		}
		return strings.Join(out, " ")
	}
	covering := "exact:exact:domain:google.com category:covered:category:google"
	if got := found(box.svc.Search("google.com", 0)); got != covering {
		t.Errorf("Search must keep only the sets that cover the domain, got %s", got)
	}
	if got := found(box.svc.SearchWithGrouped("google.com", 0)); got != covering {
		t.Errorf("the search Discovery uses must keep only the sets that cover the domain, got %s", got)
	}
	if got := found(box.svc.SearchWide("google.com", 0)); got != covering+" title::title:My Google.com fix sub:covers:domain:suggestqueries.google.com titled:covers:domain:fonts.google.com" {
		t.Errorf("a set found by its title or only through a subdomain comes after the covering ones whatever its score, and one that matches both ways names the subdomain, got %s", got)
	}
	if got := found(box.svc.Search("fix", 0)); got != "" {
		t.Errorf("Search must not look at titles, got %s", got)
	}
	if got := found(box.svc.SearchWide("My GOOGLE", 0)); got != "title::title:My Google.com fix" {
		t.Errorf("a title is matched in any case, got %s", got)
	}
	if got := found(box.svc.SearchWide("com", 0)); got != "title::title:My Google.com fix titled::title:Also Google.com" {
		t.Errorf("a text without a dot is a name, not the parent of every domain under it, got %s", got)
	}
	if got := box.svc.Groups("google.com"); len(got) != 0 {
		t.Errorf("Groups must keep only the groups that cover the domain, got %v", groupIDs(got))
	}
	for query, want := range map[string]int{"google.com": 0, "trinity": 1, "subdomain only": 1} {
		if got := box.svc.GroupsWide(query); len(got) != want {
			t.Errorf("GroupsWide(%q) must match the titles of the group and its members and nothing looser, got %v", query, groupIDs(got))
		}
	}
	if got := box.svc.Groups("trinity"); len(got) != 0 {
		t.Errorf("Groups must not look at titles, got %v", groupIDs(got))
	}
}

func TestSearchRanksDomainMatchAboveCategory(t *testing.T) {
	f := hubtest.New(t)
	f.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	box := newTestBox(t, f, t.TempDir())
	if _, err := box.svc.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}

	results, total := box.svc.Search("www.youtube.com", 0)
	if total != 2 || len(results) != 2 {
		t.Fatalf("expected the two active sets, got %d (%d)", len(results), total)
	}
	if results[0].Set.ID != "direct" || results[0].Match == nil || results[0].Match.Via != MatchViaDomain || results[0].Match.Relation != "covered" {
		t.Errorf("a domain match must rank first even against a better scored category set: %+v %+v", results[0].Set.ID, results[0].Match)
	}
	if results[1].Set.ID != "category" || results[1].Match == nil || results[1].Match.Via != MatchViaCategory || results[1].Match.Entry != "youtube" {
		t.Errorf("the category set must match through its geosite category: %+v %+v", results[1].Set.ID, results[1].Match)
	}

	all, total := box.svc.Search("", 1)
	if total != 2 || len(all) != 1 {
		t.Errorf("without a domain every active set is listed and the limit applies: %d of %d", len(all), total)
	}
	if all[0].Set.ID != "category" || all[0].Display.Bucket != hubwire.BucketGlobal {
		t.Errorf("without a domain the best scored set leads: %s (%s)", all[0].Set.ID, all[0].Display.Bucket)
	}
	if _, total := box.svc.Search("example.org", 0); total != 0 {
		t.Errorf("an unrelated domain must match nothing")
	}
	if _, ok := box.svc.Get("pending"); !ok {
		t.Errorf("a pending set stays fetchable by id")
	}
}

func TestFetchBlobVerifiesTheHash(t *testing.T) {
	f := hubtest.New(t)
	box := newTestBox(t, f, t.TempDir())
	ref := f.AddBlob(hubwire.Payload{SHA256: hubwire.BlobHash(config.FakeSNI1), Protocol: hubwire.ProtocolTLS, Domain: "www.google.com", Size: len(config.FakeSNI1), Data: config.FakeSNI1})

	data, err := box.svc.FetchBlob(context.Background(), ref)
	if err != nil || string(data) != string(config.FakeSNI1) {
		t.Fatalf("the blob must round trip: %v", err)
	}

	f.ReplaceBlob(ref.SHA256, append([]byte("x"), config.FakeSNI1[1:]...))
	if _, err := box.svc.FetchBlob(context.Background(), ref); err == nil {
		t.Fatal("a blob that does not hash to its reference must be refused")
	}

	missing := ref
	missing.SHA256 = hubwire.BlobHash([]byte("nothing"))
	if _, err := box.svc.FetchBlob(context.Background(), missing); !errors.Is(err, ErrBlobNotFound) {
		t.Errorf("expected ErrBlobNotFound, got %v", err)
	}
	if _, err := box.svc.FetchBlob(context.Background(), hubwire.BlobRef{SHA256: "nope"}); !errors.Is(err, ErrBlobRef) {
		t.Errorf("expected ErrBlobRef, got %v", err)
	}
}

func TestFetchBlobAsksTheNextBaseAfterAWrongPayload(t *testing.T) {
	bad := hubtest.New(t)
	good := hubtest.New(t)
	payload := hubwire.Payload{SHA256: hubwire.BlobHash(config.FakeSNI1), Protocol: hubwire.ProtocolTLS, Domain: "www.google.com", Size: len(config.FakeSNI1), Data: config.FakeSNI1}
	bad.AddBlob(payload)
	ref := good.AddBlob(payload)
	box := newTestBox(t, good, t.TempDir())
	box.update(func(cfg *config.Config) { cfg.System.Hub.URLs = []string{bad.URL(), good.URL()} })

	for name, data := range map[string][]byte{
		"changed":   append([]byte("x"), config.FakeSNI1[1:]...),
		"truncated": config.FakeSNI1[:10],
	} {
		bad.ReplaceBlob(ref.SHA256, data)
		got, err := box.svc.FetchBlob(context.Background(), ref)
		if err != nil || string(got) != string(config.FakeSNI1) {
			t.Errorf("%s: the next address has the payload, got %d bytes, %v", name, len(got), err)
		}
	}
}

func TestHubClientsDoNotFollowRedirects(t *testing.T) {
	var reached atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(target.Close)
	redirect := httptest.NewTLSServer(http.RedirectHandler(target.URL+"/api/config/reset", http.StatusTemporaryRedirect))
	t.Cleanup(redirect.Close)
	f := hubtest.New(t)
	client := hubClient(0)
	client.Transport.(*http.Transport).TLSClientConfig = f.Client().Transport.(*http.Transport).TLSClientConfig
	svc := serviceWithClients(t, f, client, nil, func(cfg *config.Config) { cfg.System.Hub.URLs = []string{redirect.URL, f.URL()} })

	if err := svc.healthy(context.Background(), redirect.URL); err == nil {
		t.Error("a redirect is not a passing health check")
	}
	vote, err := svc.Sign(hubwire.RecordVote, hubwire.VoteBody{SetID: "direct", Version: 1, FP: "ff", Kind: hubwire.VoteWorks})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Send(context.Background(), vote); err != nil || len(f.Records()) != 1 {
		t.Errorf("a record a base only redirects must go to the next base: %d delivered, %v", len(f.Records()), err)
	}
	if n := reached.Load(); n != 0 {
		t.Errorf("the redirect target got %d requests", n)
	}

	built := New(func() *config.Config { return f.Config(t, filepath.Join(t.TempDir(), "config.json")) }, Options{BuiltinBases: []string{}})
	for name, c := range map[string]*http.Client{"marked": built.http, "plain": built.plainClient()} {
		if c.CheckRedirect == nil || !errors.Is(c.CheckRedirect(nil, nil), http.ErrUseLastResponse) {
			t.Errorf("the %s client follows redirects", name)
		}
	}
}

func TestSendOrQueueQueuesWhileTheHubIsDownAndFlushDrains(t *testing.T) {
	f := hubtest.New(t)
	box := newTestBox(t, f, t.TempDir())
	f.SetDown(true)

	vote, err := box.svc.Sign(hubwire.RecordVote, hubwire.VoteBody{SetID: "direct", Version: 1, FP: "ff", Kind: hubwire.VoteWorks})
	if err != nil {
		t.Fatal(err)
	}
	sent, queued, _, err := box.svc.SendOrQueue(context.Background(), vote)
	if err != nil || sent || !queued {
		t.Fatalf("a vote must be queued while the hub is down: sent=%v queued=%v err=%v", sent, queued, err)
	}
	if box.svc.OutboxCount() != 1 {
		t.Fatalf("outbox must hold the vote, got %d", box.svc.OutboxCount())
	}

	share, _ := box.svc.Sign(hubwire.RecordShare, hubwire.ShareBody{Envelope: hubwire.Envelope{Format: hubwire.Format, Set: map[string]interface{}{}}})
	if _, _, _, err := box.svc.SendOrQueue(context.Background(), share); !errors.Is(err, ErrShareNotQueued) {
		t.Errorf("a share is never queued, got %v", err)
	}

	box.svc.FlushOutbox(context.Background())
	if box.svc.OutboxCount() != 1 {
		t.Fatalf("flushing against a dead hub must keep the record")
	}

	f.SetDown(false)
	box.svc.FlushOutbox(context.Background())
	if box.svc.OutboxCount() != 0 {
		t.Fatalf("the outbox must drain once the hub answers, %d left", box.svc.OutboxCount())
	}
	records := f.Records()
	if len(records) != 1 || records[0].Kind != hubwire.RecordVote || records[0].ID() != vote.ID() {
		t.Errorf("the queued vote must reach the hub unchanged: %+v", records)
	}

	f.SetAnswer(func(*hubwire.Record) hubtest.Answer {
		return hubtest.Answer{Status: http.StatusForbidden, Body: map[string]string{"code": "banned"}}
	})
	sent, queued, _, err = box.svc.SendOrQueue(context.Background(), vote)
	var he *HubError
	if sent || queued || !errors.As(err, &he) || he.Code != "banned" || he.Status != http.StatusForbidden {
		t.Errorf("a refusal must come back as a HubError and never queue: sent=%v queued=%v err=%v", sent, queued, err)
	}
}

func TestFlushOutboxKeepsTheRecordWhenCancelled(t *testing.T) {
	f := hubtest.New(t)
	box := newTestBox(t, f, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	released := make(chan struct{})
	defer close(released)
	stalled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != hubwire.PathMessage {
			http.NotFound(w, r)
			return
		}
		cancel()
		<-released
	}))
	t.Cleanup(stalled.Close)
	box.update(func(cfg *config.Config) { cfg.System.Hub.URLs = []string{stalled.URL, f.URL()} })

	vote, err := box.svc.Sign(hubwire.RecordVote, hubwire.VoteBody{SetID: "direct", Version: 1, FP: "ff", Kind: hubwire.VoteWorks})
	if err != nil {
		t.Fatal(err)
	}
	if err := box.svc.enqueue(vote); err != nil {
		t.Fatal(err)
	}

	box.svc.FlushOutbox(ctx)
	if box.svc.OutboxCount() != 1 {
		t.Fatalf("a flush cancelled mid-send must keep the record, %d left", box.svc.OutboxCount())
	}
	if len(f.Records()) != 0 {
		t.Errorf("no further base may be tried after the cancellation")
	}

	box.update(func(cfg *config.Config) { cfg.System.Hub.URLs = []string{f.URL()} })
	box.svc.FlushOutbox(context.Background())
	if box.svc.OutboxCount() != 0 || len(f.Records()) != 1 {
		t.Errorf("the kept record must drain on the next flush: outbox=%d delivered=%d", box.svc.OutboxCount(), len(f.Records()))
	}
}

func TestIdentityRestoreRoundTrip(t *testing.T) {
	f := hubtest.New(t)
	first := newTestBox(t, f, t.TempDir())
	id, created, err := first.svc.Identity()
	if err != nil || created.IsZero() {
		t.Fatalf("identity must be created on first use: %v", err)
	}
	again, _, _ := first.svc.Identity()
	if again.KeyID() != id.KeyID() {
		t.Fatal("identity must be stable")
	}

	second := newTestBox(t, f, t.TempDir())
	other, _, _ := second.svc.Identity()
	if other.KeyID() == id.KeyID() {
		t.Fatal("a fresh directory gets its own identity")
	}
	restored, err := second.svc.RestoreIdentity(id.RecoveryCode())
	if err != nil || restored.KeyID() != id.KeyID() {
		t.Fatalf("restore must reproduce the key: %v", err)
	}
	if _, err := second.svc.RestoreIdentity("garbage"); !errors.Is(err, hubwire.ErrRecoveryCode) {
		t.Errorf("a malformed code must be refused, got %v", err)
	}
	reloaded := newTestBox(t, f, filepath.Dir(second.cfg.Load().ConfigPath))
	if persisted, _, _ := reloaded.svc.Identity(); persisted.KeyID() != id.KeyID() {
		t.Errorf("the restored identity must be persisted")
	}
}

func TestSchedulerFollowsTheEnabledSwitch(t *testing.T) {
	f := hubtest.New(t)
	f.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	box := newTestBox(t, f, t.TempDir())
	box.update(func(cfg *config.Config) { cfg.System.Hub.Enabled = false })

	box.svc.Start()
	defer box.svc.Stop()

	box.svc.Kick()
	time.Sleep(100 * time.Millisecond)
	if box.svc.Status().LastSync != "" {
		t.Fatal("a disabled hub must never sync")
	}

	box.update(func(cfg *config.Config) { cfg.System.Hub.Enabled = true })
	box.svc.Kick()
	deadline := time.Now().Add(5 * time.Second)
	for box.svc.Status().LastSync == "" {
		if time.Now().After(deadline) {
			t.Fatal("the scheduler did not sync after the switch was flipped on")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if box.svc.Status().Catalogue == nil {
		t.Errorf("the kick must have fetched the catalogue")
	}
	box.svc.Stop()
	box.svc.Stop()
}

func TestBaseURLsNormalisation(t *testing.T) {
	f := hubtest.New(t)
	box := newTestBox(t, f, t.TempDir())
	box.update(func(cfg *config.Config) {
		cfg.System.Hub.PublicKey = ""
		cfg.System.Hub.URLs = []string{" https://one.example/ ", "http://plain.example", "https://user:pw@two.example", "https://one.example", "https://three.example/path?x=1", "https://four.example/base"}
	})
	box.svc.builtin = DefaultBases
	got := box.svc.BaseURLs()
	want := []string{"https://one.example", "https://four.example/base", DefaultBaseURL}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("base %d = %q want %q", i, got[i], want[i])
		}
	}
	box.update(func(cfg *config.Config) { cfg.System.Hub.PublicKey = "custom" })
	got = box.svc.BaseURLs()
	if len(got) != 2 || got[len(got)-1] == DefaultBaseURL {
		t.Errorf("a self-hosted hub with its own key must not fall back to the central address: %v", got)
	}
}

func assertBases(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("base %d = %q want %q", i, got[i], want[i])
		}
	}
}

func TestManifestMirrorsFollowConfiguredURLsAndRevokedKeysAreDropped(t *testing.T) {
	f := hubtest.New(t)
	hubKey := f.Identity.KeyID()
	builtin := hubwire.BuiltinHubKeys
	hubwire.BuiltinHubKeys = []string{hubKey}
	t.Cleanup(func() { hubwire.BuiltinHubKeys = builtin })
	f.Mirrors = []string{" https://mirror-a.example/ ", "http://plain.example", "http://10.0.0.5:8080", f.URL(), DefaultBaseURL, "https://mirror-b.example"}
	f.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	dir := t.TempDir()
	box := newTestBox(t, f, dir)
	box.update(func(cfg *config.Config) { cfg.System.Hub.PublicKey = "" })
	box.svc.builtin = DefaultBases

	if _, err := box.svc.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{f.URL(), DefaultBaseURL, "https://mirror-a.example", "http://10.0.0.5:8080", "https://mirror-b.example"}
	assertBases(t, box.svc.BaseURLs(), want)
	box.update(func(cfg *config.Config) { cfg.System.Hub.URLs = []string{"https://mirror-b.example", f.URL()} })
	assertBases(t, box.svc.BaseURLs(), []string{"https://mirror-b.example", f.URL(), DefaultBaseURL, "https://mirror-a.example", "http://10.0.0.5:8080"})
	box.update(func(cfg *config.Config) { cfg.System.Hub.URLs = []string{f.URL()} })
	if st := box.svc.Status(); len(st.Mirrors) != 4 {
		t.Errorf("status must list the learned mirrors, got %v", st.Mirrors)
	} else if st.Active != f.URL() {
		t.Errorf("status must name the base that answered, got %q", st.Active)
	}

	reloaded := newTestBox(t, f, dir)
	reloaded.update(func(cfg *config.Config) { cfg.System.Hub.PublicKey = "" })
	reloaded.svc.builtin = DefaultBases
	assertBases(t, reloaded.svc.BaseURLs(), want)

	old, _ := hubwire.NewIdentity()
	hubwire.BuiltinHubKeys = []string{old.KeyID(), hubKey}
	f.RevokedKeys = []string{old.KeyID()}
	f.Mirrors = nil
	f.Publish(t, sampleCatalogue(t, 1, 2), time.Now().Add(time.Hour))
	if _, err := box.svc.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if keys := box.svc.TrustedKeys(); len(keys) != 1 || keys[0] != hubKey {
		t.Errorf("the revoked key must leave the trusted list: %v", keys)
	}
	assertBases(t, box.svc.BaseURLs(), []string{f.URL(), DefaultBaseURL})

	box.svc.builtin = []string{}
	f.Identity = old
	f.Publish(t, sampleCatalogue(t, 1, 3), time.Now().Add(time.Hour))
	if _, err := box.svc.Sync(context.Background()); !errors.Is(err, hubwire.ErrManifestSigner) {
		t.Errorf("a manifest signed by a revoked key must be refused, got %v", err)
	}
	if m := box.svc.Manifest(); m == nil || m.Seq != 2 {
		t.Errorf("the refused manifest must not replace the stored one")
	}
	again := newTestBox(t, f, dir)
	again.update(func(cfg *config.Config) { cfg.System.Hub.PublicKey = "" })
	if keys := again.svc.TrustedKeys(); len(keys) != 1 || keys[0] != hubKey {
		t.Errorf("the revocation must survive a restart: %v", keys)
	}
}

func TestSyncLearnsTheNetworkFromTheHub(t *testing.T) {
	f := hubtest.New(t)
	f.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(7*24*time.Hour))
	dir := t.TempDir()
	box := newTestBox(t, f, dir)
	if _, err := box.svc.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := box.svc.Network(); n.ASN != "" || n.Source != "" {
		t.Fatalf("a hub without the network endpoint leaves the network unknown, got %+v", n)
	}

	f.Network = &hubwire.NetworkInfo{ASN: "3292", Country: "DK", Name: "TDC"}
	if _, err := box.svc.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := Network{ASN: "3292", CC: "DK", Name: "TDC", Source: NetworkSourceHub}
	if n := box.svc.Network(); n != want {
		t.Fatalf("network must come from the hub after a sync, got %+v", n)
	}
	if st := box.svc.Status(); st.Network != want {
		t.Fatalf("status must carry the learned network, got %+v", st.Network)
	}

	reloaded := newTestBox(t, f, dir)
	if n := reloaded.svc.Network(); n != want {
		t.Fatalf("the learned network must survive a restart, got %+v", n)
	}

	f.Network = &hubwire.NetworkInfo{ASN: "8359", Country: "RU", Name: "MTS"}
	if _, err := reloaded.svc.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := reloaded.svc.Network(); n.ASN != "8359" || n.CC != "RU" {
		t.Fatalf("a changed network must replace the stored one, got %+v", n)
	}
}

func TestSyncRecordsTheAddressItReached(t *testing.T) {
	f := hubtest.New(t)
	f.Publish(t, sampleCatalogue(t, 1, 1), time.Now().Add(time.Hour))
	box := newTestBox(t, f, t.TempDir())
	for i := 0; i < 2; i++ {
		if _, err := box.svc.Sync(context.Background()); err != nil {
			t.Fatalf("sync: %v", err)
		}
	}
	u, _ := url.Parse(f.URL())
	if got := box.svc.ConnectedAddresses(); len(got) != 1 || got[0] != u.Hostname() {
		t.Fatalf("ConnectedAddresses = %v, want [%s] once: the status names a set by the address b4's own connection reached", got, u.Hostname())
	}
}
