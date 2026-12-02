package handler

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/sni"
	"github.com/daniellavrushin/b4/watchdog"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func sourceIPTestSet(id string, sourceIPs ...string) *config.SetConfig {
	set := config.NewSetConfig()
	set.Id, set.Name, set.Enabled = id, id, true
	set.Targets.SourceIPs = sourceIPs
	return &set
}

func TestHubStatusNamesTheSetTheRoutersOwnConnectionUsesRatherThanASourceIPSet(t *testing.T) {
	plain, subnet := sourceIPTestSet("plain"), sourceIPTestSet("subnet", "192.0.2.0/24")
	for _, set := range []*config.SetConfig{plain, subnet} {
		set.Targets.IpsToMatch = []string{"203.0.113.0/24"}
	}
	cfg := config.NewConfig()
	cfg.Sets = []*config.SetConfig{plain, subnet}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	got := matchAddressesToSets(sni.NewSuffixSet(cfg.Sets), []string{"203.0.113.7"})
	if len(got) != 1 || got[0].SetId != "plain" {
		t.Errorf("hub address matches = %+v, want the plain set: the router's connection to the hub carries no client address inside the subnet set", got)
	}

	env := newHubEnv(t)
	env.update(func(cfg *config.Config) {
		named, scoped := sourceIPTestSet("named"), sourceIPTestSet("scoped", "192.0.2.0/24")
		named.Targets.SNIDomains = []string{"mirror.example"}
		scoped.Targets.SNIDomains = []string{"mirror.example"}
		cfg.Sets = append(cfg.Sets, named, scoped)
		cfg.System.Hub.URLs = []string{"https://mirror.example/base"}
	})
	rec := getJSON(t, env.mux, "/api/hub/status")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	var st hubStatusResponse
	decodeInto(t, rec, &st)
	var names []string
	for _, m := range st.SetMatches {
		names = append(names, m.SetName)
	}
	if strings.Join(names, ",") != "named" {
		t.Errorf("hub host matches %v, want only the set without source IPs", names)
	}
}

func TestTheCopyWarningJudgesTheAddressOwnerFromTheClientsItServes(t *testing.T) {
	video := sourceIPTestSet("video")
	video.Targets.IpsToMatch = []string{"203.0.113.0/24"}
	video.Targets.IPPriority = true
	other := sourceIPTestSet("other")
	other.Targets.SNIDomains = []string{"example.net"}
	other.Targets.DomainsToMatch = []string{"example.net"}
	subnet := sourceIPTestSet("subnet", "192.0.2.0/24")
	subnet.Targets.IpsToMatch = []string{"203.0.113.0/24"}
	for _, c := range []struct {
		name   string
		scoped bool
		sets   []*config.SetConfig
	}{
		{"a set without source IPs, behind a source IP set listing the same addresses", false, []*config.SetConfig{subnet, video, other}},
		{"a set limited to source IPs, behind a name set without them", true, []*config.SetConfig{other, video}},
	} {
		video.Targets.SourceIPs = nil
		if c.scoped {
			video.Targets.SourceIPs = []string{"198.51.100.0/24"}
		}
		cfg := config.NewConfig()
		cfg.Sets = c.sets
		if err := cfg.Validate(); err != nil {
			t.Fatal(err)
		}
		if !mcpHoldsAgainstANameSet(sni.NewSuffixSet(cfg.Sets), &cfg, video) {
			t.Errorf("%s: its addresses hold against the name set for the clients it serves, so a copy placed above it must be warned about", c.name)
		}
	}
}

func TestMCPRefusesToWriteASetsSourceIPs(t *testing.T) {
	srv, api := newMCPTestServerAPI(t, writableCfg(t))
	session, ctx := connectMCP(t, srv)
	for _, value := range []string{"", "198.51.100.0/24"} {
		res := callSetValue(t, session, ctx, "sets[video].targets.source_ips", value)
		if !res.IsError {
			t.Errorf("writing source_ips=%q must be refused: an empty list widens the set to every client", value)
		}
	}
	if got := api.getCfg().Sets[0].Targets.SourceIPs; len(got) != 0 {
		t.Errorf("source_ips changed to %v", got)
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "b4_list_writable_paths",
		Arguments: map[string]any{"prefix": "sets[].targets"},
	})
	if err != nil {
		t.Fatalf("list writable paths: %v", err)
	}
	var out mcpListPathsOut
	if err := json.Unmarshal(mustStructured(t, res), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, p := range out.Paths {
		if strings.HasSuffix(p.Path, ".source_ips") {
			t.Errorf("%s must not be offered as writable", p.Path)
		}
	}
}

func TestSourceIPSaveValidatesBeforePublishingOrWriting(t *testing.T) {
	api, mux := watchdogAPI(t, urlSet("source", "https://example.com/"))
	current := api.getCfg()
	before, err := os.ReadFile(current.ConfigPath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	bad := setBody(t, current.Sets[0], watchdog.SetRevision(current.Sets[0]), func(raw map[string]any) {
		raw["targets"].(map[string]any)["source_ips"] = []string{"192.0.2.0/99"}
	})
	rec := serve(mux, http.MethodPut, "/api/sets/source", bad)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid source status %d: %s", rec.Code, rec.Body.String())
	}
	if api.getCfg() != current {
		t.Fatal("invalid source changed running config")
	}
	after, _ := os.ReadFile(current.ConfigPath)
	if string(before) != string(after) {
		t.Fatal("invalid source changed saved config")
	}
	good := setBody(t, current.Sets[0], watchdog.SetRevision(current.Sets[0]), func(raw map[string]any) {
		raw["targets"].(map[string]any)["source_ips"] = []string{"192.0.2.0/24"}
	})
	rec = serve(mux, http.MethodPut, "/api/sets/source", good)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid source status %d: %s", rec.Code, rec.Body.String())
	}
	set := api.getCfg().GetSetById("source")
	if !set.MatchesSourceIP(net.ParseIP("192.0.2.7")) || set.MatchesSourceIP(net.ParseIP("198.51.100.1")) {
		t.Fatal("saved source selector was not compiled")
	}
	var response map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverySuggestsTheSameURLsForASetLimitedBySourceIPs(t *testing.T) {
	detector := map[bool]int{}
	for _, sources := range [][]string{nil, {"192.168.10.0/24"}} {
		yt := namedSet("yt", "YouTube", true, "youtube.com", "googlevideo.com")
		yt.Targets.SourceIPs = sources
		_, mux := discoveryAPI(t, yt)
		var resp DiscoverySuggestResponse
		decodeInto(t, suggest(t, mux, "yt"), &resp)
		for _, u := range resp.URLs {
			if u.Source == suggestSourceDetector {
				detector[sources != nil]++
			}
			if u.OwnerSetId != "yt" {
				t.Errorf("source_ips %v: %s is owned by %q, want yt", sources, u.Host, u.OwnerSetId)
			}
		}
	}
	if detector[false] == 0 || detector[true] != detector[false] {
		t.Errorf("detector suggestions: %d without source IPs, %d with them", detector[false], detector[true])
	}
}
