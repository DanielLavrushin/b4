package handler

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/daniellavrushin/b4/ai"
	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/sni"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	mcpEndpoint     = "/api/mcp"
	mcpServerName   = "b4"
	mcpTopicScheme  = "b4://topics/"
	mcpMaxSetsInOut = 200
	mcpDefaultLines = 100
	mcpMaxLines     = 500
	mcpTailReadCap  = 512 << 10
	mcpMaxBodyBytes = 1 << 20

	mcpMaxTopicHits    = 5
	mcpMaxTopicWords   = 8
	mcpTopicExcerptLen = 400
	mcpMaxRelated      = 6
)

var mcpUnauthWarnOnce sync.Once

func boolPtr(b bool) *bool { return &b }

func addTool[In, Out any](srv *mcp.Server, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	if t.InputSchema == nil {
		if s, err := jsonschema.For[In](&jsonschema.ForOptions{}); err == nil && s.Type == "object" {
			if s.Properties == nil {
				s.Properties = map[string]*jsonschema.Schema{}
			}
			t.InputSchema = s
		}
	}
	mcp.AddTool(srv, t, func(ctx context.Context, req *mcp.CallToolRequest, in In) (res *mcp.CallToolResult, out Out, err error) {
		started := time.Now()
		defer func() {
			if r := recover(); r != nil {
				log.Errorf("mcp: tool %q panicked: %v\n%s", t.Name, r, debug.Stack())
				var zero Out
				res, out, err = nil, zero, fmt.Errorf("internal error in tool %s", t.Name)
			}
			mcpLogCall(ctx, t.Name, started, err)
		}()
		return h(ctx, req, in)
	})
}

type mcpCallerKey struct{}

func mcpWithCaller(ctx context.Context, r *http.Request) context.Context {
	return context.WithValue(ctx, mcpCallerKey{}, mcpCallerOf(r))
}

func mcpCallerOf(r *http.Request) string {
	host, _ := splitHostPort(r.RemoteAddr)
	if host == "" {
		host = "unknown"
	}
	if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); fwd != "" {
		if i := strings.IndexByte(fwd, ','); i >= 0 {
			fwd = strings.TrimSpace(fwd[:i])
		}
		return fmt.Sprintf("%s (forwarded-for %s)", host, fwd)
	}
	return host
}

func mcpCaller(ctx context.Context) string {
	if s, ok := ctx.Value(mcpCallerKey{}).(string); ok && s != "" {
		return s
	}
	return "unknown"
}

func mcpLogCall(ctx context.Context, tool string, started time.Time, err error) {
	took := time.Since(started).Round(time.Millisecond)
	if err != nil {
		log.Warnf("mcp: %s from %s refused after %s: %v", tool, mcpCaller(ctx), took, err)
		return
	}
	log.Infof("mcp: %s from %s (%s)", tool, mcpCaller(ctx), took)
}

var mcpReadOnly = &mcp.ToolAnnotations{
	ReadOnlyHint:    true,
	DestructiveHint: boolPtr(false),
	IdempotentHint:  true,
	OpenWorldHint:   boolPtr(false),
}

// @Summary Model Context Protocol endpoint
// @Description JSON-RPC 2.0 endpoint implementing the Model Context Protocol (Streamable HTTP, stateless).
// @Description This is not a REST resource: there is one endpoint and the operation is named in the body's "method"
// @Description field ("tools/list", "tools/call", "resources/list", "resources/read", "prompts/list", "prompts/get").
// @Description Tool names go in params.name - there are no per-tool URLs. Call tools/list for the authoritative,
// @Description self-describing tool catalogue and its JSON schemas.
// @Description The Accept header MUST list both application/json and text/event-stream; responses are Server-Sent Events.
// @Description Disabled unless system.web_server.mcp.enabled is true. Authentication follows the web server:
// @Description when a username and password are configured, the usual Bearer token is required.
// @Tags MCP
// @Accept json
// @Produce text/event-stream
// @Param body body object true "JSON-RPC 2.0 request, e.g. {\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}"
// @Success 200 {string} string "JSON-RPC response as an SSE stream"
// @Failure 400 {string} string "Accept header missing application/json or text/event-stream"
// @Failure 403 {object} map[string]string "Origin not allowed, or an outside Host on a loopback listener without a token or login (DNS-rebinding protection)"
// @Failure 404 {object} map[string]string "MCP server is disabled"
// @Security BearerAuth
// @Router /mcp [post]
func (api *API) RegisterMCPApi() {
	var mu sync.Mutex
	cache := map[mcpCapabilities]*mcp.Server{}
	pick := func(*http.Request) *mcp.Server {
		caps := mcpCapabilitiesFor(api.getCfg())
		mu.Lock()
		defer mu.Unlock()
		if srv, ok := cache[caps]; ok {
			return srv
		}
		srv := api.newMCPServer(caps)
		cache[caps] = srv
		return srv
	}
	api.mux.Handle(mcpEndpoint, api.mcpHandler(pick))
	api.mux.HandleFunc("/api/mcp/generate-token", api.handleMCPGenerateToken)
}

func (api *API) mcpHandler(pick func(*http.Request) *mcp.Server) http.Handler {
	return api.mcpGate(mcp.NewStreamableHTTPHandler(pick, &mcp.StreamableHTTPOptions{
		Stateless:                    true,
		MaxRequestBodyBytes:          mcpMaxBodyBytes,
		PropagateRequestCancellation: true,
		DisableLocalhostProtection:   true,
	}))
}

// @Summary Generate an MCP access token
// @Description Returns a fresh random token for MCP clients. It is not saved - store it via the config API to activate it.
// @Tags MCP
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Security BearerAuth
// @Router /mcp/generate-token [post]
func (api *API) handleMCPGenerateToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	token, err := GenerateMCPToken()
	if err != nil {
		writeJsonError(w, http.StatusInternalServerError, "failed to generate token")
		return
	}
	sendResponse(w, map[string]interface{}{"success": true, "token": token})
}

func GenerateMCPToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

const MCPEndpoint = mcpEndpoint

func MCPTokenAccepts(cfg *config.Config, token string) bool {
	want := cfg.System.WebServer.MCP.Token
	if want == "" || token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(want), []byte(token)) == 1
}

func BearerToken(authorization string) (string, bool) {
	h := strings.TrimSpace(authorization)
	scheme, token := h, ""
	if i := strings.IndexAny(h, " \t"); i >= 0 {
		scheme, token = h[:i], strings.TrimSpace(h[i+1:])
	}
	if !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	return token, true
}

func (api *API) mcpGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := api.getCfg()

		if !cfg.System.WebServer.MCP.Enabled {
			mcpLogRefusal(r, "the MCP server is switched off")
			writeJsonError(w, http.StatusNotFound, "mcp server is disabled")
			return
		}

		authenticated := mcpAuthConfigured(cfg)
		if cfg.System.WebServer.MCP.Token != "" {
			if token, _ := BearerToken(r.Header.Get("Authorization")); !MCPTokenAccepts(cfg, token) {
				MCPRefuseToken(w, r)
				return
			}
			authenticated = true
		} else if !authenticated {
			mcpUnauthWarnOnce.Do(func() {
				log.Warnf("mcp: serving without authentication - no MCP token is set and web_server.username/password are empty, so anyone who can reach %s can read b4 status, configuration and diagnostics", mcpEndpoint)
			})
		}

		if !authenticated && mcpOutsideHostOnLoopback(r) {
			mcpLogRefusal(r, fmt.Sprintf("it reached a loopback address under the host name %q, which needs an MCP token or a web login (a reverse proxy, or a DNS-rebinding page)", r.Host))
			writeJsonError(w, http.StatusForbidden, "host not allowed: set system.web_server.mcp.token to reach MCP through a reverse proxy")
			return
		}

		if origin := r.Header.Get("Origin"); origin != "" && !mcpOriginAllowed(origin, r.Host, cfg.System.WebServer.MCP.AllowedOrigins) {
			mcpLogRefusal(r, fmt.Sprintf("a browser page at %s tried to reach it", origin))
			writeJsonError(w, http.StatusForbidden, "origin not allowed: add it to system.web_server.mcp.allowed_origins to permit it")
			return
		}

		req := r.WithContext(mcpWithCaller(r.Context(), r))
		if method, ok := mcpBareNotification(req); ok {
			log.Debugf("mcp: %q from %s carries no protocol version in _meta; accepted and ignored", method, mcpCaller(req.Context()))
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("X-Accel-Buffering", "no")
		next.ServeHTTP(w, req)
	})
}

const mcpStatelessProtocol = "2026-07-28"

func mcpBareNotification(r *http.Request) (string, bool) {
	if r.Method != http.MethodPost || r.Body == nil || r.Header.Get("Mcp-Protocol-Version") < mcpStatelessProtocol {
		return "", false
	}
	head, err := io.ReadAll(io.LimitReader(r.Body, mcpMaxBodyBytes+1))
	rest := io.Reader(r.Body)
	if err != nil {
		rest = mcpFailedRead{err}
	}
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(head), rest), r.Body}
	if err != nil || len(head) > mcpMaxBodyBytes {
		return "", false
	}
	return mcpNotificationWithoutVersion(head)
}

type mcpFailedRead struct{ err error }

func (f mcpFailedRead) Read([]byte) (int, error) { return 0, f.err }

func mcpNotificationWithoutVersion(body []byte) (string, bool) {
	var msg map[string]json.RawMessage
	if json.Unmarshal(body, &msg) != nil {
		return "", false
	}
	var method string
	if _, call := msg["id"]; call || json.Unmarshal(msg["method"], &method) != nil || method == "" {
		return "", false
	}
	var params struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	if raw := msg["params"]; len(raw) > 0 && json.Unmarshal(raw, &params) != nil {
		return "", false
	}
	if _, stated := params.Meta[mcp.MetaKeyProtocolVersion]; stated {
		return "", false
	}
	return method, true
}

func MCPRefuseToken(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	token, bearer := BearerToken(auth)
	reason := "no MCP token was presented"
	switch {
	case token != "":
		reason = "the MCP token presented is wrong"
	case !bearer && strings.TrimSpace(auth) != "":
		reason = "an Authorization header was sent, but its scheme is not Bearer"
	}
	mcpLogRefusal(r, reason)
	w.Header().Set("WWW-Authenticate", `Bearer realm="b4 MCP"`)
	writeJsonError(w, http.StatusUnauthorized, "invalid or missing MCP token")
}

func mcpAuthConfigured(cfg *config.Config) bool {
	return cfg.System.WebServer.Username != "" && cfg.System.WebServer.Password != ""
}

func mcpOriginAllowed(origin, host string, allowed []string) bool {
	for _, a := range allowed {
		a = strings.TrimSpace(a)
		if a == "*" || strings.EqualFold(a, origin) {
			return true
		}
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}

	oHost, oPort := splitHostPort(u.Host)
	hHost, hPort := splitHostPort(host)
	if !strings.EqualFold(oHost, hHost) {
		return false
	}
	if oPort != "" && hPort != "" && !strings.EqualFold(oPort, hPort) {
		return false
	}

	return mcpLiteralHost(oHost)
}

func mcpOutsideHostOnLoopback(r *http.Request) bool {
	local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	return ok && local != nil && mcpLoopbackHost(local.String()) && !mcpLoopbackHost(r.Host)
}

func mcpLoopbackHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]")
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func mcpLiteralHost(h string) bool {
	h = strings.Trim(h, "[]")
	if strings.EqualFold(h, "localhost") {
		return true
	}
	return net.ParseIP(h) != nil
}

func splitHostPort(hostport string) (host, port string) {
	if i := strings.LastIndex(hostport, ":"); i > 0 && !strings.Contains(hostport[i:], "]") {
		return hostport[:i], hostport[i+1:]
	}
	return hostport, ""
}

type mcpCapabilities struct {
	Writes bool
	Probes bool
}

func mcpCapabilitiesFor(cfg *config.Config) mcpCapabilities {
	return mcpCapabilities{
		Writes: cfg.System.WebServer.MCP.AllowWrites,
		Probes: cfg.System.WebServer.MCP.AllowActiveProbes,
	}
}

func (api *API) newMCPServer(caps mcpCapabilities) *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    mcpServerName,
		Title:   "B4 DPI-bypass control plane",
		Version: Version,
	}, &mcp.ServerOptions{
		Instructions: strings.Join([]string{
			"B4 is a Linux DPI-bypass daemon controlled through this server.",
			"Call b4_get_topic before explaining or tuning any setting: it returns authoritative facts for that setting and is the same corpus as the b4://topics/<key> resources, which most clients never show you.",
			"Never infer a setting's unit, default or meaning from its name; several are deliberately misleading, and a zero often means 'use the fixed value' rather than 'off'.",
			"Prefer b4_check_domain before changing sets: it tells you whether a domain is already covered and by which set. It reads configuration only - it cannot tell you whether a site loads.",
			mcpCapabilityInstruction(caps),
		}, " "),
	})
	srv.AddReceivingMiddleware(mcpIgnoreWaitForPrevious)

	api.addMCPTools(srv)
	api.addMCPPathTools(srv)
	api.addMCPGeoTools(srv)
	api.addMCPWatchdogTools(srv)
	api.addMCPBlockedTools(srv)
	api.addMCPAPITools(srv)
	if caps.Writes {
		api.addMCPWriteTools(srv)
		api.addMCPTargetTools(srv)
		api.addMCPSetTools(srv)
		api.addMCPImportTools(srv)
	}
	if caps.Probes {
		api.addMCPProbeTools(srv)
		api.addMCPDiscoveryTools(srv)
	}
	api.addMCPResources(srv)
	api.addMCPPrompts(srv, caps)
	return srv
}

const mcpWaitForPrevious = "wait_for_previous"

func mcpIgnoreWaitForPrevious(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if call, ok := req.(*mcp.CallToolRequest); ok && call.Params != nil {
			call.Params.Arguments = mcpWithoutArgument(call.Params.Arguments, mcpWaitForPrevious)
		}
		return next(ctx, method, req)
	}
}

func mcpWithoutArgument(raw json.RawMessage, key string) json.RawMessage {
	if !bytes.Contains(raw, []byte(key)) {
		return raw
	}
	var args map[string]json.RawMessage
	if err := json.Unmarshal(raw, &args); err != nil {
		return raw
	}
	if _, ok := args[key]; !ok {
		return raw
	}
	delete(args, key)
	stripped, err := json.Marshal(args)
	if err != nil {
		return raw
	}
	return stripped
}

type mcpEmpty struct{}

type mcpStatusOut struct {
	Version         string               `json:"version"`
	Engine          string               `json:"engine"`
	FirewallBackend string               `json:"firewall_backend"`
	SetsTotal       int                  `json:"sets_total"`
	SetsEnabled     int                  `json:"sets_enabled"`
	Socks5Enabled   bool                 `json:"socks5_enabled"`
	MTProtoOn       bool                 `json:"mtproto_enabled"`
	TelegramBridge  mcpTelegramBridgeOut `json:"telegram_bridge"`
	Uptime          string               `json:"uptime"`
	UptimeS         int64                `json:"uptime_s"`
	Connections     int64                `json:"connections"`
	CountersSince   string               `json:"counters_since"`
	CanChangeConfig bool                 `json:"you_can_change_settings"`
	CanProbe        bool                 `json:"you_can_test_and_discover"`
	Note            string               `json:"note"`
}

type mcpTelegramBridgeOut struct {
	Enabled         bool   `json:"enabled"`
	Working         bool   `json:"working"`
	AddressRanges   int    `json:"address_ranges"`
	AddressSource   string `json:"address_source"`
	ListenerPort    int    `json:"listener_port"`
	ListenerError   string `json:"listener_error,omitempty"`
	RuleInstalled   bool   `json:"rule_installed"`
	RuleShadowedBy  string `json:"rule_shadowed_by,omitempty"`
	SessionsRelayed uint64 `json:"sessions_relayed"`
	SetsInBridge    int    `json:"sets_in_bridge_routing_mode"`
	Note            string `json:"note"`
}

func mcpTelegramBridge(cfg *config.Config) mcpTelegramBridgeOut {
	st := buildTelegramBridgeStatus(cfg, false, false)
	out := mcpTelegramBridgeOut{
		Enabled:         st.Enabled,
		Working:         st.Enabled && st.RuleInstalled && st.Listener.Running && st.RuleShadowed == "",
		AddressRanges:   st.Addresses.Total,
		AddressSource:   st.Addresses.Source,
		ListenerPort:    st.Listener.Port,
		ListenerError:   st.Listener.Error,
		RuleInstalled:   st.RuleInstalled,
		RuleShadowedBy:  st.RuleShadowed,
		SessionsRelayed: st.Stats.Relayed,
		SetsInBridge:    len(st.LegacySets),
		Note:            "The Telegram WebSocket bridge diverts Telegram TCP from every device behind b4 and from the router itself into the bridge, without a set. It is switched by system.mtproto.bridge.enabled.",
	}
	return out
}

type mcpConfigIn struct {
	Section string `json:"section,omitempty" jsonschema:"Optional dotted path to return instead of the whole config, e.g. 'system.dns' or 'sets'."`
}

type mcpConfigOut struct {
	Section string `json:"section,omitempty"`
	Config  any    `json:"config"`
}

type mcpGetSetOut struct {
	Set  any    `json:"set"`
	Note string `json:"note,omitempty"`
}

type mcpTopicIn struct {
	Topic string `json:"topic,omitempty" jsonschema:"Exact key, e.g. 'faking.tcp_md5'."`
	Path  string `json:"path,omitempty" jsonschema:"A b4_set_config_value path, e.g. 'sets[video].tcp.win.mode'. The set reference is ignored."`
	Query string `json:"query,omitempty" jsonschema:"Every word must be in a key or body; key matches first. At most 5, bodies shortened."`
}

type mcpTopicEntry struct {
	Topic     string `json:"topic"`
	Facts     string `json:"facts,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

type mcpTopicOut struct {
	Found      bool            `json:"found"`
	Topics     []mcpTopicEntry `json:"topics,omitempty"`
	Related    []string        `json:"related,omitempty"`
	Documented int             `json:"documented_total"`
	Truncated  bool            `json:"truncated,omitempty"`
	Note       string          `json:"note"`
}

type mcpDiagnosticsOut struct {
	Diagnostics any `json:"diagnostics"`
}

type mcpMetricsOut struct {
	LastMinuteInSets   uint64  `json:"last_minute_in_sets"`
	LastMinuteNotInSet uint64  `json:"last_minute_not_in_set"`
	LastMinuteMatched  float64 `json:"last_minute_matched_percent"`
	Connections        uint64  `json:"connections"`
	CountersSince      string  `json:"counters_since"`
	RSTDropped         uint64  `json:"rst_dropped"`
	BlockedDNS         uint64  `json:"blocked_dns"`
	BlockedConnections uint64  `json:"blocked_connections"`
	CPUPercent         float64 `json:"cpu_percent"`
	RSSBytes           uint64  `json:"rss_bytes"`
	RSSPercentOfRAM    float64 `json:"rss_percent_of_ram"`
	MemTotalBytes      uint64  `json:"mem_total_bytes"`
	Uptime             string  `json:"uptime"`
	UptimeS            int64   `json:"uptime_s"`
}

type mcpCheckDomainIn struct {
	Domain string `json:"domain" jsonschema:"Domain to test, e.g. youtube.com. Several may be comma-separated."`
}

type mcpCheckDomainOut struct {
	Matches         []SetDomainMatch `json:"matches"`
	Checked         []string         `json:"checked"`
	Covered         bool             `json:"covered"`
	CoveredByDomain map[string]bool  `json:"covered_by_domain"`
	Truncated       bool             `json:"truncated"`
	Note            string           `json:"note,omitempty"`
}

type mcpSetSummary struct {
	Id            string `json:"id"`
	Name          string `json:"name"`
	Enabled       bool   `json:"enabled"`
	Domains       int    `json:"domain_count"`
	ManualDomains int    `json:"manual_domain_count"`
	Strategy      string `json:"strategy,omitempty"`
	Group         string `json:"group,omitempty"`
}

type mcpSetsOut struct {
	Sets      []mcpSetSummary `json:"sets"`
	Truncated bool            `json:"truncated"`
}

type mcpGetSetIn struct {
	Set string `json:"set" jsonschema:"Set id or name, as reported by b4_list_sets."`
}

type mcpRecentConnIn struct {
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum lines to return, newest last. Default 100, maximum 500."`
	Contains string `json:"contains,omitempty" jsonschema:"Optional case-insensitive substring filter, e.g. a domain or set name."`
}

type mcpRecentConnOut struct {
	Connections []string `json:"connections"`
	Truncated   bool     `json:"truncated"`
}

type mcpLogsIn struct {
	File     string `json:"file,omitempty" jsonschema:"'errors' (default) or 'update'."`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum lines to return, newest last. Default 100, maximum 500."`
	Contains string `json:"contains,omitempty" jsonschema:"Optional case-insensitive substring filter."`
}

type mcpLogsOut struct {
	File      string   `json:"file,omitempty"`
	Path      string   `json:"path,omitempty"`
	Lines     []string `json:"lines"`
	Matched   int      `json:"matched"`
	Scanned   int      `json:"scanned"`
	Truncated bool     `json:"truncated"`
	Note      string   `json:"note"`
}

type tailResult struct {
	Lines     []string
	Matched   int
	Scanned   int
	Truncated bool
	Exists    bool
	Partial   bool
}

func mcpClampLimit(v int) int {
	switch {
	case v <= 0:
		return mcpDefaultLines
	case v > mcpMaxLines:
		return mcpMaxLines
	default:
		return v
	}
}

func (api *API) addMCPTools(srv *mcp.Server) {
	addTool(srv, &mcp.Tool{
		Name:        "b4_status",
		Title:       "B4 status",
		Description: "High-level health of the running b4 daemon: version, packet capture engine (nfqueue or tun), firewall backend, how many strategy sets exist and are enabled, which subsystems are on, process uptime and connections counted. Call this first when diagnosing, and whenever you are unsure whether b4 can do something: it reports which capabilities are switched on in b4, so an ability you have no tool for reads as gated rather than missing. 'connections' counts each flow once since 'counters_since' (b4_metrics says what counts), not open connections.",
		Annotations: mcpReadOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ mcpEmpty) (*mcp.CallToolResult, mcpStatusOut, error) {
		cfg := api.getCfg()
		mc := GetMetricsCollector()

		backend := cfg.System.Tables.Engine
		if backend == "" {
			backend = "auto"
		}

		out := mcpStatusOut{
			Version:         Version,
			Engine:          collectEngineInfo(cfg).Mode,
			FirewallBackend: backend,
			SetsTotal:       len(cfg.Sets),
			Socks5Enabled:   cfg.System.Socks5.Enabled,
			MTProtoOn:       cfg.System.MTProto.Enabled,
			TelegramBridge:  mcpTelegramBridge(cfg),
			Uptime:          mc.UptimeString(),
			UptimeS:         mc.UptimeSeconds(),
			Connections:     int64(mc.Totals().Conns),
			CountersSince:   mcpWallTime(mc.StatsSince()),
		}
		for _, s := range cfg.Sets {
			if s.Enabled {
				out.SetsEnabled++
			}
		}
		out.CanChangeConfig = cfg.System.WebServer.MCP.AllowWrites
		out.CanProbe = cfg.System.WebServer.MCP.AllowActiveProbes
		out.Note = mcpCapabilityNote(out.CanChangeConfig, out.CanProbe)
		if failure := mc.GetEngineFailure(); failure != nil {
			out.Note = fmt.Sprintf("The %s engine did not start, so b4 is running without it and processes no traffic: %s. %s", out.Engine, failure.Error, out.Note)
		}
		return nil, out, nil
	})

	addTool(srv, &mcp.Tool{
		Name:        "b4_get_config",
		Title:       "Read b4 configuration",
		Description: "Return the b4 configuration as JSON, with all credentials redacted. Pass 'section' to narrow it (e.g. 'system.dns', 'system.mtproto', 'sets') - the full config is large, so prefer a section.",
		Annotations: mcpReadOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpConfigIn) (*mcp.CallToolResult, any, error) {
		redacted := redactConfigForMCP(api.getCfg())
		raw, err := json.Marshal(redacted)
		if err != nil {
			return nil, nil, fmt.Errorf("marshal config: %w", err)
		}
		section := strings.TrimSpace(in.Section)
		if section != "" {
			sub, err := extractJSONPath(raw, section)
			if err != nil {
				return nil, nil, err
			}
			raw = sub
		}
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, nil, fmt.Errorf("decode config: %w", err)
		}
		return nil, mcpConfigOut{Section: section, Config: value}, nil
	})

	addTool(srv, &mcp.Tool{
		Name:  "b4_get_topic",
		Title: "Read authoritative facts about a setting",
		Description: "Authoritative b4-specific facts for one setting: what it does, its unit, its real default, what a zero or empty value means, and what it interacts with. " +
			"Call this before explaining or changing ANY setting - b4 field names are often misleading and a zero usually means 'use the fixed value', not 'off'. " +
			"Give at most one of topic, path or query; calling it with no argument lists every documented key.",
		Annotations: mcpReadOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpTopicIn) (*mcp.CallToolResult, mcpTopicOut, error) {
		keys := ai.TopicKeys()
		out := mcpTopicOut{Documented: len(keys)}

		if q := strings.TrimSpace(in.Query); q != "" {
			hits, total := mcpSearchTopics(keys, q)
			out.Topics = hits
			out.Found = len(hits) > 0
			out.Truncated = total > len(hits)
			switch {
			case len(hits) == 0:
				out.Note = fmt.Sprintf("nothing matches %q: every word of the query must appear in a key or its body. Call with no arguments to see every documented key.", q)
			case out.Truncated:
				out.Note = fmt.Sprintf("the first %d of %d matches for %q, keys that hold every word first, bodies shortened. Add a word to narrow the search, or call with no arguments to list every key and then with topic=<key> for the full text.", len(hits), total, q)
			default:
				out.Note = fmt.Sprintf("%d match(es) for %q, bodies shortened. Call again with topic=<key> for the full text.", len(hits), q)
			}
			return nil, out, nil
		}

		want := strings.ToLower(strings.TrimSpace(in.Topic))
		if want == "" {
			want = mcpTopicKeyFromPath(in.Path)
		} else {
			want = mcpTopicKeyFromPath(want)
		}

		if want == "" {
			for _, k := range keys {
				out.Topics = append(out.Topics, mcpTopicEntry{Topic: k})
			}
			out.Found = len(keys) > 0
			out.Note = fmt.Sprintf("%d documented settings, keys only. Call again with topic=<key> for the facts, or query=<text> to search.", len(keys))
			return nil, out, nil
		}

		if facts := ai.TopicFacts(want); facts != "" {
			out.Found = true
			out.Topics = []mcpTopicEntry{{Topic: want, Facts: facts}}
			out.Note = "authoritative for this setting: prefer it over anything inferred from the field name"
			return nil, out, nil
		}

		out.Related = mcpRelatedTopics(keys, want)
		out.Note = fmt.Sprintf(
			"no authoritative facts for %q. Do NOT infer this setting's unit, default or meaning from its name - in b4 several names are misleading and a zero often means 'use the fixed value' rather than 'off'. "+
				"Say plainly that you are unsure, and call b4_list_writable_paths for the accepted values.", want)
		if len(out.Related) > 0 {
			out.Note += " Documented settings nearby are listed in 'related'."
		}
		return nil, out, nil
	})

	addTool(srv, &mcp.Tool{
		Name:        "b4_check_domain",
		Title:       "Check domain coverage",
		Description: "Report which strategy sets already target a domain, how the match was made (relation exact; covered = a parent is listed; regexp; covers = only a subdomain is listed, so the domain itself is not matched), whether it came from a manual entry or a geosite category, and whether that set is enabled. Use before adding a domain to avoid duplicates.",
		Annotations: mcpReadOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpCheckDomainIn) (*mcp.CallToolResult, mcpCheckDomainOut, error) {
		domains, truncated := parseCheckDomains(in.Domain)
		if len(domains) == 0 {
			if strings.TrimSpace(in.Domain) != "" {
				shown := fmt.Sprintf("%q", in.Domain)
				if len(in.Domain) > 80 {
					shown = fmt.Sprintf("%q… (%d bytes)", mcpTruncate(in.Domain, 80), len(in.Domain))
				}
				return nil, mcpCheckDomainOut{}, fmt.Errorf(
					"no domain name found in %s: pass names or URLs, and a name is at most %d bytes", shown, maxCheckDomainLength)
			}
			return nil, mcpCheckDomainOut{}, fmt.Errorf("domain is required")
		}
		matches := api.matchDomainsToSets(domains, "")

		byDomain := make(map[string]bool, len(domains))
		for _, d := range domains {
			byDomain[d] = false
		}
		for _, m := range matches {
			if m.Enabled && sni.DomainRelation(m.Relation) != sni.RelationCovers {
				byDomain[m.Domain] = true
			}
		}

		covered := true
		uncovered := make([]string, 0, len(domains))
		for _, d := range domains {
			if !byDomain[d] {
				covered = false
				uncovered = append(uncovered, d)
			}
		}

		out := mcpCheckDomainOut{
			Matches:         matches,
			Checked:         domains,
			Covered:         covered,
			CoveredByDomain: byDomain,
			Truncated:       truncated,
		}
		switch {
		case truncated:
			out.Note = fmt.Sprintf(
				"only the first %d domains were checked; call again with the rest. Not covered so far: %s",
				maxCheckDomains, strings.Join(uncovered, ", "))
		case covered:
			out.Note = "every domain checked is matched by at least one enabled set"
		default:
			out.Note = "not matched by any enabled set: " + strings.Join(uncovered, ", ")
		}
		if narrower := mcpNarrowerOnly(matches, byDomain); narrower != "" {
			out.Note += ". " + narrower
		}
		return nil, out, nil
	})

	addTool(srv, &mcp.Tool{
		Name:        "b4_list_sets",
		Title:       "List strategy sets",
		Description: "Summarise the strategy sets in priority order: id, name, group, whether enabled, how many domains each targets, and the primary strategy. 'domain_count' counts every domain the set matches, geosite expansions included; 'manual_domain_count' only the ones listed by hand.",
		Annotations: mcpReadOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ mcpEmpty) (*mcp.CallToolResult, mcpSetsOut, error) {
		cfg := api.getCfg()
		out := mcpSetsOut{Sets: make([]mcpSetSummary, 0, len(cfg.Sets))}
		for i, s := range cfg.Sets {
			if i >= mcpMaxSetsInOut {
				out.Truncated = true
				break
			}
			total := len(s.Targets.DomainsToMatch)
			if total < len(s.Targets.SNIDomains) {
				total = len(s.Targets.SNIDomains)
			}
			out.Sets = append(out.Sets, mcpSetSummary{
				Id:            s.Id,
				Name:          s.Name,
				Enabled:       s.Enabled,
				Domains:       total,
				ManualDomains: len(s.Targets.SNIDomains),
				Strategy:      s.Fragmentation.Strategy,
				Group:         s.Group,
			})
		}
		return nil, out, nil
	})

	addTool(srv, &mcp.Tool{
		Name:        "b4_metrics",
		Title:       "Traffic metrics",
		Description: "Packet engine and b4 process counters. A connection is one TCP connection or UDP flow to a port b4 watches, counted once from its first packets, the only ones b4 sees. Connections the router opens itself count too, b4's own included (update checks, watchdog checks, SOCKS5 direct dials); proxy-set connections and SOCKS5 sessions sent to a set's upstream count once each. Not counted: other ports, DNS, UDP to private addresses. last_minute_* cover the last complete minute. connections, rst_dropped, blocked_dns and blocked_connections run since counters_since; blocks are those b4 made itself, not later firewall drops. cpu_percent: all cores, last 10 s. rss_percent_of_ram: rss_bytes against mem_total_bytes.",
		Annotations: mcpReadOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ mcpEmpty) (*mcp.CallToolResult, any, error) {
		return nil, mcpMetricsSnapshot(GetMetricsCollector()), nil
	})

	addTool(srv, &mcp.Tool{
		Name:        "b4_get_set",
		Title:       "Read one strategy set",
		Description: "Return the full configuration of a single strategy set by id or name, with upstream proxy credentials redacted: targets, fragmentation, faking, TCP/UDP options, DNS and routing. Use this instead of b4_get_config when reasoning about one set.",
		Annotations: mcpReadOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpGetSetIn) (*mcp.CallToolResult, any, error) {
		want := strings.TrimSpace(in.Set)
		if want == "" {
			return nil, nil, fmt.Errorf("set (id or name) is required")
		}
		for _, s := range api.getCfg().Sets {
			if !strings.EqualFold(s.Id, want) && !strings.EqualFold(s.Name, want) {
				continue
			}
			redacted, err := redactedSetForMCP(s)
			if err != nil {
				return nil, nil, err
			}
			return nil, mcpGetSetOut{Set: redacted, Note: mcpCatchAllRoutingNote(s)}, nil
		}
		return nil, nil, fmt.Errorf("no set with id or name %q", want)
	})

	addTool(srv, &mcp.Tool{
		Name:  "b4_recent_connections",
		Title: "Recent connections",
		Description: "Recent connections b4 actually processed, newest last, as CSV lines: time,protocol,sni_set,domain,source,ip_set,destination,mac,tls and an optional action. The set that handled the flow is sni_set, or ip_set when it matched by IP. " +
			"Use it for any question about a specific site: it shows whether traffic reached b4 and which set matched it, which the error log does not record. Pass the domain in 'contains' to filter. " +
			"Holds only the last 500 events, often under a minute on a busy router, so empty means none in that window.",
		Annotations: mcpReadOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpRecentConnIn) (*mcp.CallToolResult, mcpRecentConnOut, error) {
		lines := log.GetConnectionHub().Snapshot()

		if filter := strings.ToLower(strings.TrimSpace(in.Contains)); filter != "" {
			kept := lines[:0:0]
			for _, l := range lines {
				if strings.Contains(strings.ToLower(l), filter) {
					kept = append(kept, l)
				}
			}
			lines = kept
		}

		limit := mcpClampLimit(in.Limit)
		truncated := false
		if len(lines) > limit {
			lines = lines[len(lines)-limit:]
			truncated = true
		}
		return nil, mcpRecentConnOut{Connections: lines, Truncated: truncated}, nil
	})

	addTool(srv, &mcp.Tool{
		Name:  "b4_logs_tail",
		Title: "Tail the b4 log",
		Description: "Most recent lines from one of b4's logs, newest last. Use after b4_status and b4_diagnostics when a correct configuration still does not work. " +
			"file=errors holds b4's errors, startup warnings and stderr output: empty means no errors were recorded, not that nothing happened. " +
			"file=update is the installer transcript of the last update started in the web interface, kept nowhere else: read it when an update left b4 broken. " +
			"Neither records per-domain traffic, so never filter by a domain name; use b4_recent_connections for that. The 'note' field explains every result, including an empty one.",
		Annotations: mcpReadOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpLogsIn) (*mcp.CallToolResult, mcpLogsOut, error) {
		which, path, err := mcpLogChoice(api.getCfg(), in.File)
		if err != nil {
			return nil, mcpLogsOut{}, err
		}
		if path == "" {
			return nil, mcpLogsOut{
				File:  which,
				Lines: []string{},
				Note:  "file logging is disabled (system.logging.directory is empty), so there is no log to read",
			}, nil
		}

		limit := mcpClampLimit(in.Limit)

		filter := strings.TrimSpace(in.Contains)
		res, rolled, err := tailWithRotation(path, limit, filter)
		if err != nil {
			return nil, mcpLogsOut{}, fmt.Errorf("read %s: %w", path, err)
		}

		out := mcpLogsOut{
			File:      which,
			Path:      path,
			Lines:     res.Lines,
			Matched:   res.Matched,
			Scanned:   res.Scanned,
			Truncated: res.Truncated,
		}
		switch {
		case !res.Exists && which == "update":
			out.Note = "no update has been started from the web interface on this machine, so there is no transcript. An update run over SSH writes nothing here"
		case !res.Exists:
			out.Note = "the log file does not exist yet - b4 has not written anything to it"
		case res.Scanned == 0 && which == "errors":
			out.Note = "the error log exists but is empty, which means b4 has recorded no errors. It does not mean nothing happened: ordinary activity and most warnings are not written here"
		case res.Scanned == 0:
			out.Note = "the log file exists but is empty"
		case filter != "" && res.Matched == 0:
			out.Note = fmt.Sprintf(
				"no lines matched %q among the %d most recent lines. This log contains b4's own output, not per-domain traffic - to check whether a domain is being matched, call b4_recent_connections instead",
				filter, res.Scanned)
		case filter != "" && res.Truncated:
			out.Note = fmt.Sprintf("%d of the %d most recent lines matched %q; the newest %d are returned", res.Matched, res.Scanned, filter, len(res.Lines))
		case filter != "":
			out.Note = fmt.Sprintf("%d of the %d most recent lines matched %q", res.Matched, res.Scanned, filter)
		case res.Truncated:
			out.Note = fmt.Sprintf("the newest %d of %d available lines", len(res.Lines), res.Matched)
		default:
			out.Note = fmt.Sprintf("%d most recent lines", len(res.Lines))
		}
		if rolled {
			out.Note += fmt.Sprintf(". %s had rolled over, so the older %s.1 was read as well", filepath.Base(path), filepath.Base(path))
		}
		if which == "errors" && res.Exists && res.Scanned > 0 {
			out.Note += ". Lines tagged [ERROR] are b4 errors; the file also holds start markers, startup warnings and anything written to stderr, such as crash traces and web server messages (a client dropping its connection is not a b4 failure)"
		}
		return nil, out, nil
	})

	addTool(srv, &mcp.Tool{
		Name:        "b4_diagnostics",
		Title:       "System diagnostics",
		Description: "Full environment report: OS and kernel, memory, b4 build and paths, detected firewall backend and the live nftables/iptables rule groups b4 installed, network interfaces, engine and TUN state. Use when the bypass appears not to be applied at all. This report includes the hostname, every interface address and the firewall ruleset, so treat the output as identifying information about the network it came from.",
		Annotations: mcpReadOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ mcpEmpty) (*mcp.CallToolResult, any, error) {
		return nil, mcpDiagnosticsOut{Diagnostics: api.buildDiagnostics()}, nil
	})
}

func mcpNarrowerOnly(matches []SetDomainMatch, covered map[string]bool) string {
	var parts []string
	for _, m := range matches {
		if m.Enabled && !covered[m.Domain] && sni.DomainRelation(m.Relation) == sni.RelationCovers {
			parts = append(parts, fmt.Sprintf("Set %q lists only narrower names such as %s, not %s itself", m.SetName, m.Entry, m.Domain))
		}
	}
	return strings.Join(parts, "; ")
}

func mcpTruncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

func mcpTopicKeyFromPath(path string) string {
	p := strings.TrimSpace(path)
	if open := strings.Index(p, "["); open >= 0 {
		if closing := strings.Index(p, "]"); closing > open {
			p = p[:open] + p[closing+1:]
		}
	}
	p = strings.TrimPrefix(p, "sets")
	p = strings.TrimPrefix(p, ".")
	return strings.ToLower(strings.TrimSpace(p))
}

func mcpTopicWordBreak(r rune) bool {
	return r == '.' || r == '_' || unicode.IsSpace(r)
}

func mcpTopicWords(query string) []string {
	var words []string
	for w := range strings.FieldsFuncSeq(strings.ToLower(query), mcpTopicWordBreak) {
		if slices.Contains(words, w) {
			continue
		}
		words = append(words, w)
		if len(words) == mcpMaxTopicWords {
			break
		}
	}
	return words
}

func mcpTopicTier(key, facts string, words []string) (int, bool) {
	segments := strings.FieldsFunc(key, mcpTopicWordBreak)
	lowered := ""
	tier := 0
	for _, w := range words {
		switch {
		case slices.Contains(segments, w):
		case strings.Contains(key, w):
			tier = max(tier, 1)
		default:
			if lowered == "" {
				lowered = strings.ToLower(facts)
			}
			if !strings.Contains(lowered, w) {
				return 0, false
			}
			tier = 2
		}
	}
	return tier, true
}

func mcpSearchTopics(keys []string, query string) ([]mcpTopicEntry, int) {
	words := mcpTopicWords(query)
	if len(words) == 0 {
		return nil, 0
	}
	var tiers [3][]string
	for _, k := range keys {
		if tier, ok := mcpTopicTier(k, ai.TopicFacts(k), words); ok {
			tiers[tier] = append(tiers[tier], k)
		}
	}
	ranked := slices.Concat(tiers[:]...)
	var hits []mcpTopicEntry
	for _, k := range ranked[:min(len(ranked), mcpMaxTopicHits)] {
		facts := ai.TopicFacts(k)
		entry := mcpTopicEntry{Topic: k, Facts: facts}
		if len(facts) > mcpTopicExcerptLen {
			entry.Facts = mcpTruncate(facts, mcpTopicExcerptLen) + "…"
			entry.Truncated = true
		}
		hits = append(hits, entry)
	}
	return hits, len(ranked)
}

func mcpRelatedTopics(keys []string, want string) []string {
	parts := strings.Split(want, ".")
	for n := len(parts) - 1; n >= 1; n-- {
		prefix := strings.Join(parts[:n], ".") + "."
		var out []string
		for _, k := range keys {
			if strings.HasPrefix(k, prefix) {
				out = append(out, k)
				if len(out) == mcpMaxRelated {
					break
				}
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

const (
	mcpSwitchWhere     = "in b4's own web interface (Settings -> Integrations -> MCP server), not in the AI app or the IDE"
	mcpSwitchRetry     = "A switch there takes effect as soon as the user clicks Save Changes; then retry the call - b4 needs no restart"
	mcpSwitchReconnect = "A switch there takes effect as soon as the user clicks Save Changes, and b4 needs no restart, but an AI app that is already connected, " +
		"such as the one you run in, keeps the tool list it fetched earlier: the tools a switch adds show up once the user reconnects that app to this MCP server"
	mcpStaleToolList = "If your tool list lacks a tool for a capability that is on, the AI app most likely fetched the list before that switch was turned on: " +
		"ask the user to reconnect the AI app to this MCP server, which fetches the current list"
)

func mcpNeedsSwitch(names string) string {
	return fmt.Sprintf("%s, which the user turns on %s. %s", names, mcpSwitchWhere, mcpSwitchRetry)
}

const mcpProbesOffInstruction = "'Allow active probes' is switched off in b4, so this MCP server does not offer two things b4 CAN do: " +
	"fetching a domain to see whether it actually loads, and running a discovery search that brute-forces bypass strategies until one works. " +
	"If the user asks for either, say b4 supports it and that the user can allow it by turning on 'Allow active probes' " + mcpSwitchWhere +
	" - do not conclude the feature does not exist."

const mcpWritesOffInstruction = "If the user wants you to make changes yourself, that switch is " + mcpSwitchWhere + ". " +
	"It also adds " + mcpImportTool + ", which converts a zapret or byedpi command line or config file into sets; " +
	"while it is off the user can convert one in b4's web interface (Sets -> Import), so do not translate such options into settings yourself."

func mcpCapabilityNote(writes, probes bool) string {
	var off []string
	if !writes {
		off = append(off, "changing any setting, and converting a zapret or byedpi command line into sets ('Allow configuration changes')")
	}
	if !probes {
		off = append(off, "testing whether a domain loads, and running a discovery search for a working bypass strategy ('Allow active probes')")
	}
	if len(off) == 0 {
		return "b4 supports everything this server exposes: reading, changing settings, testing a domain and running discovery. " + mcpStaleToolList
	}
	note := "b4 SUPPORTS these, but they are switched off in b4's own settings, so no tool for them is offered: " +
		strings.Join(off, "; ") + ". If the user asks for one, say b4 can do it and that its switch is " + mcpSwitchWhere +
		" - do not tell them the feature does not exist. " + mcpSwitchReconnect
	if writes || probes {
		note += ". " + mcpStaleToolList
	}
	return note
}

func mcpCapabilityInstruction(caps mcpCapabilities) string {
	switch {
	case caps.Writes && caps.Probes:
		return "A write reports the value read back after saving, so a 'changed: false' result means b4 did not accept the value."
	case caps.Writes:
		return "A write reports the value read back after saving, so a 'changed: false' result means b4 did not accept the value. " +
			mcpProbesOffInstruction + " " + mcpSwitchReconnect + "."
	case caps.Probes:
		return "This server is read-only apart from probing: 'Allow configuration changes' is off, so report what should change rather than offering to change it. " +
			mcpWritesOffInstruction + " " + mcpSwitchReconnect + "."
	default:
		return "This server is read-only: 'Allow configuration changes' is off, so report what should change rather than offering to change it. " +
			mcpWritesOffInstruction + " " + mcpProbesOffInstruction + " " + mcpSwitchReconnect + "."
	}
}

func (api *API) addMCPResources(srv *mcp.Server) {
	for _, key := range ai.TopicKeys() {
		topic := key
		srv.AddResource(&mcp.Resource{
			URI:         mcpTopicScheme + topic,
			Name:        topic,
			Title:       "b4 setting: " + topic,
			Description: "Authoritative b4-specific behaviour notes for the " + topic + " setting. Trust this over inference from the field name.",
			MIMEType:    "text/plain",
		}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			facts := ai.TopicFacts(topic)
			if facts == "" {
				return nil, fmt.Errorf("no facts for topic %q", topic)
			}
			return &mcp.ReadResourceResult{
				Contents: []*mcp.ResourceContents{{
					URI:      mcpTopicScheme + topic,
					MIMEType: "text/plain",
					Text:     facts,
				}},
			}, nil
		})
	}
}

func mcpDiagnoseLoadStep(probes bool) (step, verdict string) {
	if probes {
		return "6. To learn whether the site loads through b4, offer b4_test_domain_now and run it only after the user agrees: it sends real traffic from the router.",
			"Never say the site works unless b4_test_domain_now succeeded through b4 or the user confirms it."
	}
	return "6. Whether the site loads cannot be tested from here: fetching it through b4 needs 'Allow active probes', which the user turns on " + mcpSwitchWhere + ". " +
			mcpSwitchReconnect + ". Until then, ask the user whether the site opens.",
		"Never say the site works unless the user confirms it."
}

func (api *API) addMCPPrompts(srv *mcp.Server, caps mcpCapabilities) {
	srv.AddPrompt(&mcp.Prompt{
		Name:        "diagnose_domain",
		Title:       "Diagnose a blocked domain",
		Description: "Walk through why a specific domain is not working and what to change in b4.",
		Arguments: []*mcp.PromptArgument{{
			Name:        "domain",
			Description: "The domain that is not working, e.g. youtube.com",
			Required:    true,
		}},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		domain := ""
		if req.Params != nil {
			domain = req.Params.Arguments["domain"]
		}
		if strings.TrimSpace(domain) == "" {
			return nil, fmt.Errorf("domain argument is required")
		}
		loadStep, verdict := mcpDiagnoseLoadStep(caps.Probes)
		text := strings.Join([]string{
			fmt.Sprintf("The domain %q is not loading correctly through b4. Diagnose it.", domain),
			"",
			"Work in this order:",
			"1. Call b4_status to confirm b4 is running and its engine started. If the engine did not start, stop and report that before suggesting any strategy change. " +
				"Call b4_diagnostics only when b4_status shows a problem or the later steps find no cause: it reports the kernel, the firewall backend and the rule groups b4 installed, " +
				"but it also carries the router's hostname, every interface address and the firewall ruleset, all of which go to your AI provider. If b4's rules are missing, stop and report that.",
			"2. Call b4_logs_tail with file=errors and no filter: that log has no per-domain lines, so a domain filter would hide every error.",
			fmt.Sprintf("3. Call b4_check_domain for %q to see whether an enabled set covers it. If nothing covers it, say so and propose which existing set it belongs in, or a new one. ", domain) +
				"If a set covers it, call b4_get_set for that set, and b4_get_topic for each setting before commenting on it.",
			fmt.Sprintf("4. Ask the user to open %s again in a new private window, so the browser opens a new connection instead of reusing an old one, "+
				"then call b4_recent_connections right away with %q in contains: it keeps only the last 500 events. ", domain, domain) +
				"The domain field comes from the ClientHello, so no line naming the domain means only that b4 saw no ClientHello for it: " +
				fmt.Sprintf("call b4_recent_connections again with the device's address in contains, or with limit=%d and no filter, since without a limit it returns only the newest %d lines. ", mcpMaxLines, mcpDefaultLines) +
				"A result marked truncated has lost its older lines, so narrow it by the device's address. " +
				"No line from the device in a result that is not truncated means b4 saw none of its traffic in that window: ask the user to retry once more and read again right away. " +
				"If there is still none, its traffic does not reach b4: stop and say so before giving any strategy advice. " +
				"A line with no set means no set took that packet, which is normal for the packets before the server name and for the data after it: judge a connection by the line of its ClientHello, the first one with both the domain and the tls version. No set, or another set, on that line is a targeting finding. " +
				"A set can also take or refuse a connection before b4 reads its ClientHello, which leaves only lines without a tls version, with the action tcp-dup, block, proxy, ipblock-ban or ipblock-syn: the set on them is the one that acted. " +
				"They seldom name the domain, so look for them with the device's address in contains, even when another line names the domain, and count only those to the site's own address, which the user can look up on the device. " +
				"Over QUIC, also name a set on the connection's other lines that drops or rejects QUIC, or whose line has the action block; leave out lines whose action starts with tunnel-> or reroute->.",
			"5. Name the installed version that b4_status reports. If you can read the web, check b4's release notes for a later fix of this symptom; otherwise ask the user whether b4's web interface offers a newer version.",
			loadStep,
			"",
			"Do not guess a setting's unit or default from its name - call b4_get_topic for it.",
			verdict,
			"State clearly which changes you are recommending and why; do not claim to have applied anything.",
		}, "\n")
		return &mcp.GetPromptResult{
			Description: fmt.Sprintf("Diagnostic plan for %s", domain),
			Messages: []*mcp.PromptMessage{{
				Role:    "user",
				Content: &mcp.TextContent{Text: text},
			}},
		}, nil
	})
}

func redactConfigForMCP(cfg *config.Config) *config.Config {
	clone := cfg.Clone()
	clone.RedactCredentials()

	clone.System.WebServer.Username = ""
	clone.System.WebServer.TLSKey = ""
	clone.System.AI.APIKeyRef = ""

	return clone
}

func redactedSetForMCP(set *config.SetConfig) (*config.SetConfig, error) {
	raw, err := json.Marshal(set)
	if err != nil {
		return nil, err
	}
	var clone config.SetConfig
	if err := json.Unmarshal(raw, &clone); err != nil {
		return nil, err
	}
	clone.RedactCredentials()
	return &clone, nil
}

const redactedMarker = config.RedactedMarker

func tailLines(path string, limit int, contains string) (tailResult, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return tailResult{Lines: []string{}}, nil
		}
		return tailResult{}, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return tailResult{}, err
	}

	size := info.Size()
	offset := int64(0)
	if size > mcpTailReadCap {
		offset = size - mcpTailReadCap
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return tailResult{}, err
	}

	raw, err := io.ReadAll(io.LimitReader(f, mcpTailReadCap))
	if err != nil {
		return tailResult{}, err
	}
	if offset > 0 {
		if i := bytes.IndexByte(raw, '\n'); i >= 0 {
			raw = raw[i+1:]
		}
	}

	filter := strings.ToLower(contains)
	out := make([]string, 0, limit)
	scanned := 0
	matched := 0
	for _, l := range strings.Split(string(raw), "\n") {
		l = strings.TrimRight(l, "\r")
		if l == "" {
			continue
		}
		scanned++
		if filter != "" && !strings.Contains(strings.ToLower(l), filter) {
			continue
		}
		matched++
		out = append(out, l)
	}
	truncated := false
	if len(out) > limit {
		out = out[len(out)-limit:]
		truncated = true
	}
	return tailResult{Lines: out, Matched: matched, Scanned: scanned, Truncated: truncated, Exists: true, Partial: offset > 0}, nil
}

func extractJSONPath(raw []byte, path string) ([]byte, error) {
	var cur any
	if err := json.Unmarshal(raw, &cur); err != nil {
		return nil, err
	}
	parts := strings.Split(path, ".")
	for i, part := range parts {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil, mcpSectionNotObject(path, strings.Join(parts[:i], "."), cur)
		}
		next, ok := obj[part]
		if !ok {
			return nil, fmt.Errorf("section %q: no such key %q", path, part)
		}
		cur = next
	}
	return json.Marshal(cur)
}

func mcpSectionNotObject(path, parent string, value any) error {
	if _, isArray := value.([]any); !isArray {
		return fmt.Errorf("section %q: %q is not an object", path, parent)
	}
	if parent == "sets" {
		return fmt.Errorf("section %q: %q is an array, not an object; call b4_get_set with the set's id or name to read one set", path, parent)
	}
	return fmt.Errorf("section %q: %q is an array, not an object; ask for %q itself", path, parent, parent)
}

func mcpLogChoice(cfg *config.Config, want string) (name, path string, err error) {
	switch strings.ToLower(strings.TrimSpace(want)) {
	case "", "errors", "error", "errors.log":
		return "errors", cfg.System.Logging.ErrorFilePath(), nil
	case "update", "updates", "update.log":
		return "update", cfg.System.Logging.UpdateLogPath(), nil
	}
	return "", "", fmt.Errorf("unknown log %q: expected errors or update", want)
}

func tailWithRotation(path string, limit int, contains string) (tailResult, bool, error) {
	res, err := tailLines(path, limit, contains)
	if err != nil {
		return tailResult{}, false, err
	}
	if len(res.Lines) >= limit || res.Partial {
		return res, false, nil
	}

	older, err := tailLines(path+".1", limit-len(res.Lines), contains)
	if err != nil || !older.Exists {
		return res, false, nil
	}

	res.Lines = append(older.Lines, res.Lines...)
	res.Matched += older.Matched
	res.Scanned += older.Scanned
	res.Truncated = res.Truncated || older.Truncated
	res.Exists = res.Exists || older.Exists
	return res, true, nil
}

const mcpRefusalWindow = 30 * time.Second

const mcpRefusalTimeLayout = "2006/01/02 15:04:05"

var mcpRefusals struct {
	sync.Mutex
	last            time.Time
	suppressed      int
	firstSuppressed time.Time
	lastSuppressed  time.Time
}

func mcpLogRefusal(r *http.Request, reason string) {
	caller := mcpCallerOf(r)

	mcpRefusals.Lock()
	defer mcpRefusals.Unlock()

	now := time.Now()
	if !mcpRefusals.last.IsZero() && now.Sub(mcpRefusals.last) < mcpRefusalWindow {
		if mcpRefusals.suppressed == 0 {
			mcpRefusals.firstSuppressed = now
		}
		mcpRefusals.suppressed++
		mcpRefusals.lastSuppressed = now
		return
	}

	switch n := mcpRefusals.suppressed; {
	case n == 1:
		log.Warnf("mcp: 1 more refusal at %s was not listed", mcpRefusals.firstSuppressed.Format(mcpRefusalTimeLayout))
	case n > 1:
		log.Warnf("mcp: %d more refusals between %s and %s were not listed", n,
			mcpRefusals.firstSuppressed.Format(mcpRefusalTimeLayout), mcpRefusals.lastSuppressed.Format(mcpRefusalTimeLayout))
	}
	mcpRefusals.suppressed = 0
	mcpRefusals.last = now
	log.Warnf("mcp: refused a request from %s: %s", caller, reason)
}
