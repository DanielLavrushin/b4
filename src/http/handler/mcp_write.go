package handler

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/log"
	"github.com/daniellavrushin/b4/metrics"
	"github.com/daniellavrushin/b4/watchdog"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var mcpWriteMu sync.Mutex

var mcpDestructive = &mcp.ToolAnnotations{
	ReadOnlyHint:    false,
	DestructiveHint: boolPtr(true),
	IdempotentHint:  true,
	OpenWorldHint:   boolPtr(false),
}

var mcpDestructiveEachCall = &mcp.ToolAnnotations{
	ReadOnlyHint:    false,
	DestructiveHint: boolPtr(true),
	IdempotentHint:  false,
	OpenWorldHint:   boolPtr(false),
}

// mcpSetPathPrefix is the canonical form of a per-set path, with the set
// reference removed. Callers write sets[video].enabled; the allow-list, the
// enum table and b4_list_writable_paths all speak sets[].enabled.
const mcpSetPathPrefix = "sets[]"

// mcpWritableRoots are the only subtrees b4_set_config_value can reach. This
// is deliberately an allow-list rather than a deny-list: a config field added
// later is unreachable until someone puts its subtree here on purpose.
//
// Everything outside these roots is refused because a wrong value there can
// leave the machine unreachable with no way to undo it: system.web_server.*
// moves or locks the web interface, system.web_server.mcp.* would let the
// model widen its own permissions, queue.mode and queue.tun.* switch the
// capture engine underneath a live network, system.tables.* can stop the
// firewall rules being installed at all, and the packet marks are load-bearing
// for b4's own traffic.
var mcpWritableRoots = []string{
	mcpSetPathPrefix,
	"system.mtproto",
	"system.socks5",
	"system.logging",
}

var mcpFragmentationStrategies = []string{
	"combo", "hybrid", "tcp", "ip", "tls", "oob", "disorder", "extsplit", "firstbyte", config.ConfigNone,
}

// mcpEnums lists the accepted values for string fields whose set of options is
// not enforced by config.Validate. Keyed by canonical path.
var mcpEnums = map[string][]string{
	mcpSetPathPrefix + ".tcp.ip_block_detect.action":          {"block", "collect"},
	mcpSetPathPrefix + ".tcp.wssize.cutoff":                   {"", config.WSSizeCutoffFirstData},
	mcpSetPathPrefix + ".fragmentation.strategy":              mcpFragmentationStrategies,
	mcpSetPathPrefix + ".fragmentation.combo.shuffle_mode":    {"middle", "full", "reverse"},
	mcpSetPathPrefix + ".fragmentation.disorder.shuffle_mode": {"full", "middle", "reverse", "none"},
	mcpSetPathPrefix + ".tcp.win.mode":                        {"off", "oscillate", "zero", "random", "escalate"},
	mcpSetPathPrefix + ".tcp.desync.mode":                     {"off", "rst", "fin", "ack", "combo", "full"},
	mcpSetPathPrefix + ".tcp.incoming.mode":                   {"off", "fake", "reset", "fin", "desync"},
	mcpSetPathPrefix + ".tcp.incoming.strategy":               {"badsum", "badseq", "badack", "rand", "all"},
	mcpSetPathPrefix + ".faking.strategy":                     {"ttl", "pastseq", "randseq", "tcp_check", "md5sum", "timestamp"},
	mcpSetPathPrefix + ".faking.sni_mutation.mode": {
		"off", "duplicate", "grease", "padding", "reorder", "full", "advanced",
	},
	mcpSetPathPrefix + ".faking.fake_len_mode": {"", "match"},
	mcpSetPathPrefix + ".udp.faking_strategy":  {"none", "checksum"},
	mcpSetPathPrefix + ".udp.fragment_order":   {config.FragmentOrderStartFirst, config.FragmentOrderEndFirst},
	mcpSetPathPrefix + ".dns.fragment_order":   {config.FragmentOrderStartFirst, config.FragmentOrderEndFirst},
	mcpSetPathPrefix + ".routing.mode": {
		config.RoutingModeInterface, config.RoutingModeProxy, config.RoutingModeMTProtoWS, config.RoutingModeBlock,
	},
	mcpSetPathPrefix + ".routing.router_traffic": {
		config.RouterTrafficAuto, config.RouterTrafficInclude, config.RouterTrafficExclude,
	},
	mcpSetPathPrefix + ".routing.block_action": {config.BlockActionReject, config.BlockActionDrop},
	mcpSetPathPrefix + ".targets.tls":          {"", "1.2", "1.3"},
	mcpSetPathPrefix + ".targets.ip_version":   {"", "4", "6"},
	"system.mtproto.upstream_mode":             {"tcp", "ws", "auto"},
}

var mcpListEntryEnums = map[string][]string{
	mcpSetPathPrefix + ".udp.filter_l7": config.UDPL7Classes,
	mcpSetPathPrefix + ".fragmentation.strategy_pool": slices.DeleteFunc(slices.Clone(mcpFragmentationStrategies), func(s string) bool {
		return s == config.ConfigNone
	}),
	mcpSetPathPrefix + ".faking.tls_mod": {"rnd", "dupsid"},
}

type mcpRange struct {
	Min, Max  int64
	ZeroFixed bool
}

var mcpRanges = map[string]mcpRange{
	mcpSetPathPrefix + ".tcp.seg2delay":                                 {Min: 0, Max: 1000},
	mcpSetPathPrefix + ".tcp.seg2delay_max":                             {Min: 0, Max: 1000},
	mcpSetPathPrefix + ".tcp.duplicate.count":                           {Min: 1, Max: config.MaxDuplicateCount},
	mcpSetPathPrefix + ".tcp.desync.count":                              {Min: 1, Max: 20},
	mcpSetPathPrefix + ".tcp.incoming.fake_count":                       {Min: 1, Max: 10},
	mcpSetPathPrefix + ".tcp.wssize.window":                             {Min: 0, Max: config.MaxWSSizeWindow},
	mcpSetPathPrefix + ".tcp.wssize.scale":                              {Min: 0, Max: config.MaxWSSizeScale},
	mcpSetPathPrefix + ".udp.fake_seq_length":                           {Min: 1, Max: 20},
	mcpSetPathPrefix + ".udp.fake_len":                                  {Min: 32, Max: config.MaxUDPFakeLen},
	mcpSetPathPrefix + ".udp.seg2delay":                                 {Min: 0, Max: 1000},
	mcpSetPathPrefix + ".udp.seg2delay_max":                             {Min: 0, Max: 1000},
	mcpSetPathPrefix + ".faking.sni_seq_length":                         {Min: 1, Max: 20},
	mcpSetPathPrefix + ".faking.sni_mutation.grease_count":              {Min: 1, Max: 10},
	mcpSetPathPrefix + ".faking.sni_mutation.fake_ext_count":            {Min: 1, Max: 15},
	mcpSetPathPrefix + ".fragmentation.combo.first_delay_ms":            {Min: 10, Max: 500},
	mcpSetPathPrefix + ".fragmentation.combo.first_delay_ms_max":        {Min: 10, Max: 500, ZeroFixed: true},
	mcpSetPathPrefix + ".fragmentation.combo.jitter_max_us":             {Min: 100, Max: 10000},
	mcpSetPathPrefix + ".fragmentation.combo.jitter_max_us_max":         {Min: 100, Max: 10000, ZeroFixed: true},
	mcpSetPathPrefix + ".fragmentation.combo.fake_per_seg_count":        {Min: 1, Max: 11},
	mcpSetPathPrefix + ".fragmentation.combo.fake_per_seg_count_max":    {Min: 1, Max: 11, ZeroFixed: true},
	mcpSetPathPrefix + ".fragmentation.disorder.min_jitter_us":          {Min: 100, Max: 5000},
	mcpSetPathPrefix + ".fragmentation.disorder.max_jitter_us":          {Min: 500, Max: 10000},
	mcpSetPathPrefix + ".fragmentation.disorder.fake_per_seg_count":     {Min: 1, Max: 11},
	mcpSetPathPrefix + ".fragmentation.disorder.fake_per_seg_count_max": {Min: 1, Max: 11, ZeroFixed: true},
	mcpSetPathPrefix + ".fragmentation.disorder.split_position":         {Min: 0, Max: config.MaxDisorderSplitPosition},
	mcpSetPathPrefix + ".fragmentation.seq_overlap_length":              {Min: 0, Max: config.MaxSeqOverlapLength},
}

func (r mcpRange) String() string {
	if r.ZeroFixed {
		return fmt.Sprintf("%d to %d, or 0 to turn the random range off", r.Min, r.Max)
	}
	return fmt.Sprintf("%d to %d", r.Min, r.Max)
}

func mcpCheckRange(canonical, raw string, n int64) error {
	r, ok := mcpRanges[canonical]
	if !ok || (n >= r.Min && n <= r.Max) || (r.ZeroFixed && n == 0) {
		return nil
	}
	return fmt.Errorf("value %q is out of range for %s: expected %s", raw, canonical, r)
}

var mcpRestartOnlyPaths = []string{"system.logging.instaflush", "system.logging.syslog"}

const mcpSetNamePath = mcpSetPathPrefix + ".name"

// mcpAlias gives a numeric setting a name a model can write. Order is the
// order the options are reported in.
type mcpAlias struct{ Name, Value string }

// mcpValueAliases maps readable names onto the numbers b4 stores. The log
// level is an integer in the config file, and its order is not the usual one:
// trace is 2 and debug is 3, so debug is the most verbose of the four.
var mcpValueAliases = map[string][]mcpAlias{
	"system.logging.level": {
		{"error", "0"}, {"info", "1"}, {"trace", "2"}, {"debug", "3"},
	},
	mcpSetPathPrefix + ".faking.sni_type": mcpIndexAliases(config.FakePayloadNames[:]),
}

func mcpIndexAliases(names []string) []mcpAlias {
	aliases := make([]mcpAlias, len(names))
	for i, name := range names {
		aliases[i] = mcpAlias{name, strconv.Itoa(i)}
	}
	return aliases
}

func mcpAliasNames(canonical string) []string {
	aliases, ok := mcpValueAliases[canonical]
	if !ok {
		return nil
	}
	names := make([]string, 0, len(aliases))
	for _, a := range aliases {
		names = append(names, a.Name)
	}
	return names
}

// mcpApplyAlias turns a name into the stored value, and reports whether the
// path has aliases at all so an unknown name can be refused rather than parsed
// as a number.
func mcpApplyAlias(canonical, raw string) (string, bool, error) {
	aliases, ok := mcpValueAliases[canonical]
	if !ok {
		return raw, false, nil
	}
	for _, a := range aliases {
		if strings.EqualFold(a.Name, raw) || a.Value == raw {
			return a.Value, true, nil
		}
	}
	return "", true, fmt.Errorf("value %q is not allowed for %s: expected one of %s",
		raw, canonical, strings.Join(mcpAliasNames(canonical), ", "))
}

// mcpDeniedPathHint explains why a path outside the writable roots is refused,
// so the model reports something useful instead of retrying.
func mcpDeniedPathHint(path string) string {
	switch {
	case strings.HasPrefix(path, "system.web_server.mcp"):
		return "the MCP server's own settings are never writable, so the AI cannot widen its own permissions; " +
			"the switches 'Allow configuration changes' and 'Allow active probes' are " + mcpSwitchWhere
	case strings.HasPrefix(path, "system.web_server"):
		return "changing the web server would move or lock the interface used to undo the change"
	case strings.HasPrefix(path, "system.tables.dscp"):
		return "the DSCP stamp is not writable: rules on the next router, which b4 cannot see, act on the value, and a wrong one can send every packet this host sends down another route"
	case mcpPathUnder(path, mcpSetDSCPPath):
		return "a set's DSCP value is not writable: rules on the next router, which b4 cannot see, act on the value, and a wrong one can send the set's traffic down another route"
	case strings.HasPrefix(path, "system.tables"):
		return "the firewall backend and rule installation are not writable: a wrong value leaves the machine with no rules at all"
	case strings.HasPrefix(path, "queue.tun") || path == "queue.mode":
		return "the packet capture engine is not writable: switching it underneath a live network can cut the machine off"
	case strings.HasPrefix(path, "queue."):
		return "the queue settings carry b4's own packet marks and are not writable"
	case strings.HasPrefix(path, "system.geo"):
		return "the geo data file locations are not writable: pointing them at a missing file empties every geosite category at once"
	case strings.HasPrefix(path, "system.ai") || strings.HasPrefix(path, "system.api"):
		return "provider settings and API credentials are not writable"
	default:
		return "only strategy sets, the MTProto and SOCKS5 subsystems and the logging settings are writable"
	}
}

// mcpChange is one applied write, kept so it can be undone.
type mcpChange struct {
	Path     string
	Previous string
	Current  string
	When     time.Time
	// Snapshot is the whole configuration as it stood before the write. Undo
	// restores it wholesale rather than re-writing the single field, so a write
	// that b4 normalised on the way in is still fully reversed.
	Snapshot *config.Config

	PreRevision  string
	PostRevision string
}

const mcpHistoryLimit = 20

// mcpHistory holds recent writes, oldest first. Guarded by mcpWriteMu. It is
// in memory only: a restart clears it, which is fine because a restart is
// itself a way back to the saved configuration.
var mcpHistory []mcpChange

func mcpStripDerivedTargets(c *config.Config) {
	if c == nil {
		return
	}
	for _, set := range c.Sets {
		if set == nil {
			continue
		}
		set.Targets.DomainsToMatch = nil
		set.Targets.IpsToMatch = nil
	}
}

var (
	errMCPConfigMoved = errors.New("the configuration changed while this change was prepared (by the watchdog, the web interface or another tool); nothing was written, read the current value and retry")
	errMCPRevertStale = errors.New("the configuration changed since the change being undone")
	errMCPWritesOff   = errors.New("configuration writes are disabled: they need " + mcpNeedsSwitch("'Allow configuration changes'"))
)

type mcpProbesError struct{ what string }

func (e *mcpProbesError) Error() string {
	return fmt.Sprintf("this change would %s, which makes the router fetch sites on a timer. "+
		"That needs allow_active_probes ('Allow active probes'), which the user turns on %s; nothing was written. %s", e.what, mcpSwitchWhere, mcpSwitchRetry)
}

func (api *API) mcpSave(oldCfg, newCfg *config.Config) error {
	return mcpWithFieldReasons(api.saveAndPushConfigIf(newCfg, func(current *config.Config) error {
		if live := current.System.WebServer.MCP; !live.Enabled || !live.AllowWrites {
			return errMCPWritesOff
		}
		if current != oldCfg {
			return errMCPConfigMoved
		}
		if err := mcpExposureRefusal(current, newCfg); err != nil {
			return err
		}
		if !current.System.WebServer.MCP.AllowActiveProbes {
			if what := mcpStartsProbes(newCfg, current); what != "" {
				return &mcpProbesError{what: what}
			}
		}
		return nil
	}))
}

func mcpWithFieldReasons(err error) error {
	var ae *APIError
	if !errors.As(err, &ae) || len(ae.Fields) == 0 {
		return err
	}
	reasons := make([]string, 0, len(ae.Fields))
	for _, f := range ae.Fields {
		reasons = append(reasons, f.Path+": "+f.Message)
	}
	return fmt.Errorf("%w: %s", err, strings.Join(reasons, "; "))
}

func mcpRevision(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	neutral := *cfg
	neutral.System.WebServer.MCP = config.MCPConfig{}
	return watchdog.ConfigRevision(&neutral)
}

func mcpRecordChange(c mcpChange, before, after *config.Config) {
	c.PreRevision = mcpRevision(before)
	c.PostRevision = mcpRevision(after)
	mcpNoteWrite(c.Path, "MCP changed "+c.Path)
	mcpStripDerivedTargets(c.Snapshot)
	mcpHistory = append(mcpHistory, c)
	if len(mcpHistory) > mcpHistoryLimit {
		drop := len(mcpHistory) - mcpHistoryLimit
		copy(mcpHistory, mcpHistory[drop:])
		for i := mcpHistoryLimit; i < len(mcpHistory); i++ {
			mcpHistory[i] = mcpChange{}
		}
		mcpHistory = mcpHistory[:mcpHistoryLimit]
	}
}

func mcpNoteWrite(path, message string) {
	metrics.GetMetricsCollector().Event(metrics.LevelInfo, metrics.EventMCPWrite, map[string]string{"path": path}, message)
}

func mcpPopChange() (mcpChange, bool) {
	if len(mcpHistory) == 0 {
		return mcpChange{}, false
	}
	last := mcpHistory[len(mcpHistory)-1]
	mcpHistory[len(mcpHistory)-1] = mcpChange{}
	mcpHistory = mcpHistory[:len(mcpHistory)-1]
	return last, true
}

// mcpResetHistory exists for tests, which share the package-level history.
func mcpResetHistory() {
	mcpWriteMu.Lock()
	defer mcpWriteMu.Unlock()
	mcpHistory = nil
}

// parseMCPWritePath splits a caller-supplied path into its canonical form and,
// for a per-set path, the set the caller named.
func parseMCPWritePath(path string) (canonical, setRef string, err error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", "", fmt.Errorf("path is required")
	}
	open := strings.Index(path, "[")
	if open < 0 {
		return path, "", nil
	}
	closing := strings.Index(path, "]")
	if closing < open {
		return "", "", fmt.Errorf("malformed path %q: expected a closing ']'", path)
	}
	setRef = strings.TrimSpace(path[open+1 : closing])
	if setRef == "" {
		return "", "", fmt.Errorf("malformed path %q: put a set id or name in the brackets, e.g. sets[video].enabled", path)
	}
	return path[:open+1] + "]" + path[closing+1:], setRef, nil
}

func mcpLogValue(path, value string) string {
	switch canonical, _, _ := parseMCPWritePath(path); canonical {
	case mcpSetPathPrefix + ".dns.doh_url", mcpSetPathPrefix + ".dns.target_dns":
		return mcpResolverLabel(value)
	case mcpSetPathPrefix + ".dns.upstreams":
		var labels []string
		for _, entry := range strings.Split(value, ",") {
			if label := config.UpstreamLabel(entry); label != "" {
				labels = append(labels, label)
			}
		}
		return strings.Join(labels, ",")
	}
	return value
}

func mcpResolverLabel(value string) string {
	if label := config.UpstreamLabel(value); label != "" || strings.TrimSpace(value) == "" {
		return label
	}
	if _, err := netip.ParseAddrPort(value); err == nil {
		return value
	}
	return config.RedactedMarker
}

func mcpHasSourceEntries(entries []string) bool {
	for _, e := range entries {
		if strings.TrimSpace(e) != "" {
			return true
		}
	}
	return false
}

func mcpIsLoopbackBind(addr string) bool {
	ip := net.ParseIP(addr)
	return ip != nil && ip.IsLoopback()
}

func mcpPathTouchesTargets(canonical string) bool {
	return strings.HasPrefix(canonical, mcpSetPathPrefix+".targets")
}

func mcpPathIsTargetList(canonical string) bool {
	for _, kind := range mcpTargetKinds {
		if canonical == mcpSetPathPrefix+".targets."+kind {
			return true
		}
	}
	return false
}

func mcpExpansionNote(e *mcpTargetExpansion) string {
	if e == nil {
		return ""
	}
	var parts []string
	if len(e.EmptyGeoSite) > 0 {
		parts = append(parts, fmt.Sprintf(
			"geosite %s matched no domains - an unknown category name is skipped silently, so check the spelling or whether a geosite database is installed",
			strings.Join(e.EmptyGeoSite, ", ")))
	}
	if len(e.EmptyGeoIP) > 0 {
		parts = append(parts, fmt.Sprintf(
			"geoip %s matched no addresses - an unknown category name is skipped silently, so check the spelling or whether a geoip database is installed",
			strings.Join(e.EmptyGeoIP, ", ")))
	}
	if len(e.UnresolvedASNs) > 0 {
		verb := "have"
		if len(e.UnresolvedASNs) == 1 {
			verb = "has"
		}
		parts = append(parts, fmt.Sprintf(
			"%s %s no known prefixes yet - b4 is fetching them from RIPEstat in the background, and until that succeeds the set matches none of their addresses",
			mcpASNLabels(e.UnresolvedASNs), verb))
	}
	addresses := fmt.Sprintf("%d addresses", e.IPs)
	if e.ASNPrefixes > 0 {
		addresses = fmt.Sprintf("%d addresses (%d of them prefixes announced by its ASNs)", e.IPs, e.ASNPrefixes)
	}
	if len(parts) == 0 {
		return fmt.Sprintf("the set now matches %d domains and %s.", e.Domains, addresses)
	}
	return fmt.Sprintf("The set now matches %d domains and %s, but %s.",
		e.Domains, addresses, strings.Join(parts, "; "))
}

const mcpSetDSCPPath = mcpSetPathPrefix + ".dscp"

func mcpPathUnder(path, root string) bool {
	return path == root || strings.HasPrefix(path, root+".")
}

func mcpPathAllowed(canonical string) bool {
	if mcpPathUnder(canonical, mcpSetDSCPPath) {
		return false
	}
	for _, root := range mcpWritableRoots {
		if mcpPathUnder(canonical, root) {
			return true
		}
	}
	return false
}

func findSetIn(cfg *config.Config, ref string) *config.SetConfig {
	for _, s := range cfg.Sets {
		if strings.EqualFold(s.Id, ref) || strings.EqualFold(s.Name, ref) {
			return s
		}
	}
	return nil
}

// mcpFieldByJSONName finds a struct field by its JSON name. It reports fields
// carrying mcp:"deny" as forbidden rather than missing, so the refusal is
// explicit, and skips json:"-" fields, which are runtime state rather than
// configuration.
func mcpFieldByJSONName(v reflect.Value, name string) (reflect.Value, error) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" {
			continue
		}
		jsonName := strings.Split(f.Tag.Get("json"), ",")[0]
		if jsonName == "-" || jsonName == "" || jsonName != name {
			continue
		}
		if f.Tag.Get("mcp") == "deny" {
			return reflect.Value{}, fmt.Errorf("%q is not writable over MCP", name)
		}
		return v.Field(i), nil
	}
	return reflect.Value{}, fmt.Errorf("no such setting %q", name)
}

// mcpResolvePath walks cfg to the field the canonical path names and returns
// it as a settable value.
func mcpResolvePath(cfg *config.Config, canonical, setRef string) (reflect.Value, error) {
	var cur reflect.Value
	var rest string

	switch {
	case strings.HasPrefix(canonical, mcpSetPathPrefix):
		set := findSetIn(cfg, setRef)
		if set == nil {
			return reflect.Value{}, fmt.Errorf("no set with id or name %q", setRef)
		}
		cur = reflect.ValueOf(set).Elem()
		rest = strings.TrimPrefix(canonical, mcpSetPathPrefix)
	case strings.HasPrefix(canonical, "system."):
		cur = reflect.ValueOf(cfg).Elem()
		rest = "." + canonical
	default:
		return reflect.Value{}, fmt.Errorf("path %q is not writable: %s", canonical, mcpDeniedPathHint(canonical))
	}

	rest = strings.TrimPrefix(rest, ".")
	if rest == "" {
		return reflect.Value{}, fmt.Errorf("path %q names a section, not a setting", canonical)
	}

	for _, part := range strings.Split(rest, ".") {
		for cur.Kind() == reflect.Ptr {
			if cur.IsNil() {
				return reflect.Value{}, fmt.Errorf("path %q: %q is not set", canonical, part)
			}
			cur = cur.Elem()
		}
		if cur.Kind() != reflect.Struct {
			return reflect.Value{}, fmt.Errorf("path %q: %q is a value, not a section", canonical, part)
		}
		next, err := mcpFieldByJSONName(cur, part)
		if err != nil {
			return reflect.Value{}, fmt.Errorf("path %q: %w", canonical, err)
		}
		cur = next
	}
	return cur, nil
}

// mcpDescribeKind names a field's type in terms the model can act on.
func mcpDescribeKind(t reflect.Type) (string, bool) {
	switch t.Kind() {
	case reflect.Bool:
		return "bool", true
	case reflect.String:
		return "string", true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "number", true
	case reflect.Float32, reflect.Float64:
		return "number", true
	case reflect.Slice:
		if t.Elem().Kind() == reflect.String {
			return "list", true
		}
	}
	return "", false
}

// mcpFormatCurrent reports a value the way a caller would write it, so an
// aliased setting reads back as its name rather than the stored number.
func mcpFormatCurrent(canonical string, v reflect.Value) string {
	raw := mcpFormatValue(v)
	for _, a := range mcpValueAliases[canonical] {
		if a.Value == raw {
			return a.Name
		}
	}
	return raw
}

func mcpFormatValue(v reflect.Value) string {
	switch v.Kind() {
	case reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case reflect.String:
		return v.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(v.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(v.Float(), 'g', -1, 64)
	case reflect.Slice:
		parts := make([]string, 0, v.Len())
		for i := 0; i < v.Len(); i++ {
			parts = append(parts, v.Index(i).String())
		}
		return strings.Join(parts, ",")
	}
	return ""
}

// mcpAssignValue parses raw according to the field's type and assigns it.
func mcpAssignValue(v reflect.Value, canonical, raw string) error {
	val := strings.TrimSpace(raw)

	aliased, hasAliases, err := mcpApplyAlias(canonical, val)
	if err != nil {
		return err
	}
	if hasAliases {
		val = aliased
	}

	if opts, ok := mcpEnums[canonical]; ok {
		matched := false
		for _, opt := range opts {
			if strings.EqualFold(opt, val) {
				val = opt
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("value %q is not allowed for %s: expected one of %s",
				raw, canonical, strings.Join(mcpQuoteEmpty(opts), ", "))
		}
	}

	switch v.Kind() {
	case reflect.Bool:
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("value %q is not a boolean: use true or false", raw)
		}
		v.SetBool(b)
	case reflect.String:
		v.SetString(val)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(val, 10, 64)
		if err != nil {
			return fmt.Errorf("value %q is not a whole number that fits %s", raw, canonical)
		}
		if err := mcpCheckRange(canonical, raw, n); err != nil {
			return err
		}
		if v.OverflowInt(n) {
			return fmt.Errorf("value %q is not a whole number that fits %s", raw, canonical)
		}
		v.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(val, 10, v.Type().Bits())
		if err != nil {
			return fmt.Errorf("value %q is not a positive whole number that fits %s", raw, canonical)
		}
		v.SetUint(n)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(val, v.Type().Bits())
		if err != nil {
			return fmt.Errorf("value %q is not a number", raw)
		}
		v.SetFloat(f)
	case reflect.Slice:
		if v.Type().Elem().Kind() != reflect.String {
			return fmt.Errorf("%s holds a structured list and cannot be written as text", canonical)
		}
		opts := mcpListEntryEnums[canonical]
		items := []string{}
		for _, part := range strings.Split(val, ",") {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			if opts != nil {
				i := slices.IndexFunc(opts, func(opt string) bool { return strings.EqualFold(opt, p) })
				if i < 0 {
					return fmt.Errorf("entry %q is not allowed for %s: expected a comma-separated list of %s",
						p, canonical, strings.Join(opts, ", "))
				}
				p = opts[i]
			}
			items = append(items, p)
		}
		v.Set(reflect.ValueOf(items))
	default:
		return fmt.Errorf("%s is a section, not a value that can be written", canonical)
	}
	return nil
}

func mcpQuoteEmpty(opts []string) []string {
	out := make([]string, 0, len(opts))
	for _, o := range opts {
		if o == "" {
			out = append(out, `"" (empty)`)
			continue
		}
		out = append(out, o)
	}
	return out
}

// mcpValidateCandidate holds the preconditions the web interface enforces in
// its handlers rather than in config.Validate, so an MCP write cannot reach a
// state the Settings page refuses.
//
// Each rule is checked against the old config as well, and only reported when
// the write is what broke it. A configuration that already violates a rule,
// which is reachable by editing the file by hand, must not make every
// unrelated setting unwritable.
func mcpValidateCandidate(oldCfg, newCfg *config.Config) error {
	for _, rule := range []struct {
		ok  func(*config.Config) bool
		err string
	}{
		{
			ok: func(c *config.Config) bool {
				mt := c.System.MTProto
				return !mt.Enabled || len(mt.EffectiveSecrets()) > 0 || mt.FakeSNI != ""
			},
			err: "MTProto needs at least one secret or a fake SNI domain before it can be enabled",
		},
		{
			ok: func(c *config.Config) bool {
				return (c.System.Socks5.Username == "") == (c.System.Socks5.Password == "")
			},
			err: "the SOCKS5 username and password must both be set or both be empty",
		},
		{
			ok: func(c *config.Config) bool {
				s5 := c.System.Socks5
				return !s5.Enabled || s5.Username != "" || mcpHasSourceEntries(s5.AllowedSources) || mcpIsLoopbackBind(s5.BindAddress)
			},
			err: "the SOCKS5 server would accept every client that can reach it without a password: set a username and password, or an allowed_sources list, in the web interface first, or keep bind_address on a loopback address such as 127.0.0.1. The credentials and allowed_sources are refused over MCP, so they cannot be set from here",
		},
	} {
		if !rule.ok(newCfg) && rule.ok(oldCfg) {
			return fmt.Errorf("%s", rule.err)
		}
	}
	return mcpExposureRefusal(oldCfg, newCfg)
}

func mcpExposureRefusal(oldCfg, newCfg *config.Config) error {
	added := config.ExposureAdded(oldCfg, newCfg)
	if len(added) == 0 {
		return nil
	}
	return fmt.Errorf("this change would open TCP port %d to the internet, because %s is on. "+
		"A write that opens a port to the internet is refused over MCP; it can be made in the web interface",
		added[0].Port, config.ExposeSwitchPath(added[0].Service))
}

func mcpSetNameRefusal(cfg *config.Config, self *config.SetConfig, name string) error {
	switch {
	case name == "":
		return fmt.Errorf("a set name cannot be empty")
	case strings.Contains(name, ","):
		return fmt.Errorf(
			"a set name cannot contain a comma: b4_manage_set set_enabled takes a comma-separated list, so %q would be split into fragments matching no set", name)
	}
	for _, s := range cfg.Sets {
		if s != self && strings.EqualFold(s.Name, name) {
			return fmt.Errorf(
				"a set named %q already exists; pass a different name. Two sets sharing a name make every later reference to it ambiguous", s.Name)
		}
	}
	return nil
}

func mcpSaveSideEffects(before, saved *config.Config, canonical, writtenID string) string {
	prior := make(map[string]*config.SetConfig, len(before.Sets))
	for _, s := range before.Sets {
		if s != nil && s.Id != "" {
			prior[s.Id] = s
		}
	}
	var notes []string
	for _, s := range saved.Sets {
		if s == nil {
			continue
		}
		old := prior[s.Id]
		if old == nil {
			continue
		}
		ownLink := s.Id == writtenID && canonical == mcpSetPathPrefix+".escalate.to"
		if old.Escalate.To != "" && s.Escalate.To == "" && !ownLink {
			notes = append(notes, fmt.Sprintf("Saving also cleared escalate.to on set %q, which pointed at %s: %s.",
				s.Name, mcpSetLabel(before, old.Escalate.To), mcpEscalationDropReason(saved, old.Escalate.To)))
		}
		if old.Discovery.Watchdog && !s.Discovery.Watchdog {
			notes = append(notes, fmt.Sprintf("Saving also switched off the watchdog of set %q (%s); it stays off until it is switched on again.",
				s.Name, config.WatchdogBlockerText(s.WatchdogBlocker())))
		}
		if s.Targets.IPPriority && !s.IPPriorityApplies() && (old.IPPriorityApplies() || !old.Targets.IPPriority) {
			notes = append(notes, fmt.Sprintf("targets.ip_priority has no effect on set %q while its targets.tls is set.", s.Name))
		}
		if ws, was := s.TCP.WSSize, old.TCP.WSSize; ws.Enabled {
			switch {
			case saved.Queue.Mode == "tun":
				if !was.Enabled {
					notes = append(notes, fmt.Sprintf("tcp.wssize has no effect on set %q while the packet engine is TUN: only the NFQUEUE engine applies it.", s.Name))
				}
			case !ws.Rewrites() && (!was.Enabled || was.Rewrites()):
				notes = append(notes, fmt.Sprintf("tcp.wssize changes no packet on set %q until tcp.wssize.window or tcp.wssize.scale is above 0 or tcp.wssize.strip_scale is on.", s.Name))
			}
		}
		if ws, was := s.TCP.WSSize, old.TCP.WSSize; ws.StripScale && !was.StripScale && was.Scale > 0 {
			notes = append(notes, fmt.Sprintf("Saving also reset tcp.wssize.scale on set %q from %d to 0: tcp.wssize.strip_scale takes its place.", s.Name, was.Scale))
		}
		if catchAll := mcpCatchAllRoutingNote(s); catchAll != "" && catchAll != mcpCatchAllRoutingNote(old) {
			notes = append(notes, catchAll)
		}
	}
	return strings.Join(notes, " ")
}

func mcpSetLabel(cfg *config.Config, id string) string {
	if s := cfg.GetSetById(id); s != nil && s.Name != "" {
		return strconv.Quote(s.Name)
	}
	return strconv.Quote(id)
}

func mcpEscalationDropReason(saved *config.Config, targetID string) string {
	target := saved.GetSetById(targetID)
	switch {
	case target == nil:
		return "that set no longer exists"
	case len(config.NormalizeL7Filter(target.UDP.FilterL7)) > 0:
		return fmt.Sprintf("%q now selects UDP protocols, and a set that does cannot be an escalation target", target.Name)
	}
	return "keeping it would have closed an escalation loop"
}

// mcpWritablePaths walks the writable roots and lists every leaf a caller can
// address, with its type and the values it accepts.
func mcpWritablePaths(cfg *config.Config, sample *config.SetConfig) []mcpPathInfo {
	var out []mcpPathInfo

	if sample != nil {
		out = append(out, mcpCollectPaths(reflect.ValueOf(sample).Elem(), mcpSetPathPrefix)...)
	}
	sys := reflect.ValueOf(cfg).Elem()
	for _, root := range []string{"system.mtproto", "system.socks5", "system.logging"} {
		parts := strings.Split(root, ".")
		cur := sys
		ok := true
		for _, p := range parts {
			next, err := mcpFieldByJSONName(cur, p)
			if err != nil {
				ok = false
				break
			}
			cur = next
		}
		if ok {
			out = append(out, mcpCollectPaths(cur, root)...)
		}
	}

	kept := out[:0]
	for _, p := range out {
		if mcpPathIsTargetList(p.Path) {
			continue
		}
		kept = append(kept, p)
	}
	out = kept

	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func mcpCollectPaths(v reflect.Value, prefix string) []mcpPathInfo {
	var out []mcpPathInfo
	if v.Kind() != reflect.Struct {
		return out
	}
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" || f.Tag.Get("mcp") == "deny" {
			continue
		}
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		if name == "-" || name == "" {
			continue
		}
		path := prefix + "." + name
		fv := v.Field(i)
		if fv.Kind() == reflect.Struct {
			out = append(out, mcpCollectPaths(fv, path)...)
			continue
		}
		kind, ok := mcpDescribeKind(f.Type)
		if !ok {
			continue
		}
		options := mcpEnums[path]
		if names := mcpAliasNames(path); names != nil {
			options = names
		}
		if entries, ok := mcpListEntryEnums[path]; ok {
			options = entries
		}
		if r, ok := mcpRanges[path]; ok {
			options = []string{r.String()}
		}
		out = append(out, mcpPathInfo{
			Path:    path,
			Type:    kind,
			Current: mcpFormatCurrent(path, fv),
			Options: options,
		})
	}
	return out
}

type mcpPathInfo struct {
	Path    string   `json:"path"`
	Type    string   `json:"type"`
	Current string   `json:"current,omitempty"`
	Options []string `json:"options,omitempty"`
}

type mcpListPathsIn struct {
	Prefix string `json:"prefix,omitempty" jsonschema:"Optional filter, e.g. 'sets[].tcp' or 'system.mtproto'. Omit to list everything."`
	Set    string `json:"set,omitempty" jsonschema:"Set id or name whose current values should be shown for the sets[] paths. Defaults to the first set."`
}

type mcpListPathsOut struct {
	Paths []mcpPathInfo `json:"paths"`
	Note  string        `json:"note"`
}

type mcpSetValueIn struct {
	Path  string `json:"path" jsonschema:"Setting to change, e.g. sets[video].tcp.seg2delay or system.mtproto.port. Call b4_list_writable_paths for the full list."`
	Value string `json:"value" jsonschema:"New value as a string: 'true'/'false' for booleans, digits for numbers, a comma-separated list for list settings."`
}

type mcpTargetExpansion struct {
	Domains        int      `json:"domain_count"`
	IPs            int      `json:"ip_count"`
	ASNPrefixes    int      `json:"-"`
	EmptyGeoSite   []string `json:"geosite_categories_matching_nothing,omitempty"`
	EmptyGeoIP     []string `json:"geoip_categories_matching_nothing,omitempty"`
	UnresolvedASNs []string `json:"unresolved_asns,omitempty"`
}

func mcpExpansionOf(report targetExpansion) *mcpTargetExpansion {
	return &mcpTargetExpansion{
		Domains:        report.Domains,
		IPs:            report.IPs,
		ASNPrefixes:    report.ASNIPs,
		EmptyGeoSite:   report.EmptyGeoSite,
		EmptyGeoIP:     report.EmptyGeoIP,
		UnresolvedASNs: report.UnresolvedASNs,
	}
}

func mcpASNLabels(ids []string) string {
	labels := make([]string, 0, len(ids))
	for _, id := range ids {
		if canonical, ok := config.NormalizeASN(id); ok {
			id = "AS" + canonical
		}
		labels = append(labels, id)
	}
	return strings.Join(labels, ", ")
}

type mcpSetValueOut struct {
	Path      string              `json:"path"`
	Previous  string              `json:"previous"`
	Current   string              `json:"current"`
	Changed   bool                `json:"changed"`
	Expansion *mcpTargetExpansion `json:"expansion,omitempty"`
	Note      string              `json:"note,omitempty"`
}

type mcpRevertOut struct {
	Reverted    bool   `json:"reverted"`
	Path        string `json:"path,omitempty"`
	RestoredTo  string `json:"restored_to,omitempty"`
	UndoneValue string `json:"undone_value,omitempty"`
	Remaining   int    `json:"remaining_changes"`
	Note        string `json:"note"`
}

func mcpWriteToolDescription() string {
	var sb strings.Builder
	sb.WriteString("Change one b4 setting; the note says if it needs a restart. Address a per-set setting as sets[<id or name>].<path>, e.g. sets[video].tcp.seg2delay.\n")
	sb.WriteString("Call b4_list_writable_paths for the exact paths, types and accepted values rather than guessing, and b4_get_topic for what a setting means before changing it.\n")
	sb.WriteString("Refused here: every credential, the web server, the capture engine, the firewall backend, the packet marks and port exposure. A set's target lists belong to b4_edit_set_targets; its lifecycle to b4_manage_set.\n")
	sb.WriteString("A list setting is replaced wholesale. The result reports the value read back after saving, so changed:false means b4 did not keep it. Undo with b4_revert_last_change.")
	return sb.String()
}

func (api *API) addMCPPathTools(srv *mcp.Server) {
	addTool(srv, &mcp.Tool{
		Name:        "b4_list_writable_paths",
		Title:       "List writable settings",
		Description: "Every setting b4_set_config_value can change, with its type, current value and accepted values. Call this before writing rather than guessing a path, and to say precisely what would have to change when configuration writes are switched off. Read-only.",
		Annotations: mcpReadOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpListPathsIn) (*mcp.CallToolResult, mcpListPathsOut, error) {
		cfg := api.getCfg()

		var sample *config.SetConfig
		if ref := strings.TrimSpace(in.Set); ref != "" {
			if sample = findSetIn(cfg, ref); sample == nil {
				return nil, mcpListPathsOut{}, fmt.Errorf("no set with id or name %q", ref)
			}
		} else if len(cfg.Sets) > 0 {
			sample = cfg.Sets[0]
		}

		paths := mcpWritablePaths(cfg, sample)
		if prefix := strings.TrimSpace(in.Prefix); prefix != "" {
			kept := paths[:0:0]
			for _, p := range paths {
				if strings.HasPrefix(p.Path, prefix) {
					kept = append(kept, p)
				}
			}
			paths = kept
		}

		note := fmt.Sprintf("%d writable settings", len(paths))
		if sample != nil {
			note += fmt.Sprintf("; the sets[] current values are those of set %q, and the same paths apply to any set", sample.Name)
		} else {
			note += "; no sets are configured, so the sets[] paths are not listed"
		}
		return nil, mcpListPathsOut{Paths: paths, Note: note}, nil
	})
}

func (api *API) addMCPWriteTools(srv *mcp.Server) {
	addTool(srv, &mcp.Tool{
		Name:        "b4_set_config_value",
		Title:       "Change a b4 setting",
		Description: mcpWriteToolDescription(),
		Annotations: mcpDestructive,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mcpSetValueIn) (*mcp.CallToolResult, mcpSetValueOut, error) {
		if !api.getCfg().System.WebServer.MCP.AllowWrites {
			return nil, mcpSetValueOut{}, errMCPWritesOff
		}

		canonical, setRef, err := parseMCPWritePath(in.Path)
		if err != nil {
			return nil, mcpSetValueOut{}, err
		}
		if !mcpPathAllowed(canonical) {
			return nil, mcpSetValueOut{}, fmt.Errorf(
				"path %q is not writable: %s", in.Path, mcpDeniedPathHint(canonical))
		}
		if mcpPathIsTargetList(canonical) {
			return nil, mcpSetValueOut{}, fmt.Errorf(
				"%s is edited with b4_edit_set_targets, not here: this tool replaces a list wholesale, and it would skip the entry validation and the cross-set domain handover that tool performs", in.Path)
		}

		mcpWriteMu.Lock()
		defer mcpWriteMu.Unlock()

		oldCfg := api.getCfg()
		newCfg := oldCfg.Clone()

		field, err := mcpResolvePath(newCfg, canonical, setRef)
		if err != nil {
			return nil, mcpSetValueOut{}, err
		}
		if !field.CanSet() {
			return nil, mcpSetValueOut{}, fmt.Errorf("path %q cannot be written", in.Path)
		}

		var set *config.SetConfig
		readRef := setRef
		if strings.HasPrefix(canonical, mcpSetPathPrefix) {
			if set = findSetIn(newCfg, setRef); set != nil && set.Id != "" {
				readRef = set.Id
			}
		}

		wasEnabled := set != nil && set.Enabled
		portOnlyBefore := ""
		if set != nil {
			portOnlyBefore = mcpPortOnlyNote(set)
		}
		previous := mcpFormatCurrent(canonical, field)
		if err := mcpAssignValue(field, canonical, in.Value); err != nil {
			return nil, mcpSetValueOut{}, err
		}
		requested := mcpFormatCurrent(canonical, field)

		if previous == requested {
			return nil, mcpSetValueOut{
				Path: in.Path, Previous: previous, Current: previous, Changed: false,
				Note: "already set to this value; nothing was written",
			}, nil
		}

		if canonical == mcpSetNamePath {
			if err := mcpSetNameRefusal(newCfg, set, requested); err != nil {
				return nil, mcpSetValueOut{}, err
			}
		}

		if err := mcpValidateCandidate(oldCfg, newCfg); err != nil {
			return nil, mcpSetValueOut{}, fmt.Errorf("rejected: %w", err)
		}

		var expansion *mcpTargetExpansion
		if set != nil && ((set.Enabled && !wasEnabled) || mcpPathTouchesTargets(canonical)) {
			report := api.loadTargetsForSetCached(set)
			if mcpPathTouchesTargets(canonical) {
				expansion = mcpExpansionOf(report)
			}
		}

		snapshot := oldCfg.Clone()

		if err := api.mcpSave(oldCfg, newCfg); err != nil {
			return nil, mcpSetValueOut{}, fmt.Errorf("rejected: %w", err)
		}

		current := requested
		if savedField, err := mcpResolvePath(newCfg, canonical, readRef); err == nil {
			current = mcpFormatCurrent(canonical, savedField)
		}
		sideEffects := mcpSaveSideEffects(oldCfg, newCfg, canonical, readRef)

		// Saving pushes the new config to the running subsystems, but two
		// things sit outside that: settings applied to the process itself
		// (log level, timezone, geodata paths), and the firewall rules, which
		// are derived from the config separately and only reach
		// nftables/iptables through PerformSoftRestart. Every REST write path
		// does both.
		api.applyRuntimeChanges(newCfg, oldCfg)
		refreshed := api.PerformSoftRestart(newCfg, oldCfg)

		out := mcpSetValueOut{
			Path: in.Path, Previous: previous, Current: current,
			Changed: current != previous, Expansion: expansion,
		}

		if current == previous {
			out.Note = fmt.Sprintf(
				"not applied: b4 reset %s back to %q while validating the saved configuration, so nothing changed and nothing was recorded for undo. "+
					"Call b4_list_writable_paths for the accepted form of this setting and b4_get_topic for what it means before retrying.",
				in.Path, previous)
			log.Infof("mcp: %s rejected on save, still %s", in.Path, mcpLogValue(in.Path, previous))
			return nil, out, nil
		}

		mcpRecordChange(mcpChange{
			Path: in.Path, Previous: previous, Current: current,
			When: time.Now(), Snapshot: snapshot,
		}, oldCfg, newCfg)

		log.Infof("mcp: %s changed from %s to %s", in.Path, mcpLogValue(in.Path, previous), mcpLogValue(in.Path, current))

		switch {
		case slices.Contains(mcpRestartOnlyPaths, canonical):
			out.Note = "saved, but it takes effect only after b4 restarts: b4 reads this setting at startup. Undo with b4_revert_last_change"
		case refreshed:
			out.Note = "applied live; firewall rules were refreshed to match. Undo with b4_revert_last_change"
		default:
			out.Note = "applied live; no restart required. Undo with b4_revert_last_change"
		}
		if current != requested {
			out.Note = fmt.Sprintf("b4 normalised the value on save: %s is now %q, not the requested %q. ", in.Path, current, requested) + out.Note
		}
		portOnly := ""
		if set != nil {
			if scope := mcpPortOnlyNote(set); scope != portOnlyBefore {
				portOnly = scope
			}
		}
		if portOnly != "" {
			out.Note = out.Note + " " + portOnly + "."
		} else if hint := mcpExpansionNote(expansion); hint != "" {
			out.Note = out.Note + " " + hint
		}
		if sideEffects != "" {
			if !strings.HasSuffix(out.Note, ".") {
				out.Note += "."
			}
			out.Note = out.Note + " " + sideEffects
		}

		return nil, out, nil
	})

	addTool(srv, &mcp.Tool{
		Name:  "b4_revert_last_change",
		Title: "Undo the last b4 setting change",
		Description: "Restore the configuration as it stood before the most recent change made by a b4 MCP tool; the note says if it needs a restart. " +
			"Call this as soon as a change turns out to be wrong. Repeating it walks further back, one change at a time. " +
			"Only changes made through MCP since b4 last started can be undone; edits made in the web interface cannot. " +
			"The undo is refused when the configuration was changed after that change by anything else (the watchdog, the web interface or another tool), because restoring would overwrite that newer change too.",
		Annotations: mcpDestructiveEachCall,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ mcpEmpty) (*mcp.CallToolResult, mcpRevertOut, error) {
		if !api.getCfg().System.WebServer.MCP.AllowWrites {
			return nil, mcpRevertOut{}, errMCPWritesOff
		}

		mcpWriteMu.Lock()
		defer mcpWriteMu.Unlock()

		last, ok := mcpPopChange()
		if !ok {
			return nil, mcpRevertOut{
				Reverted: false,
				Note:     "nothing to undo: no setting has been changed through MCP since b4 started",
			}, nil
		}

		for _, set := range last.Snapshot.Sets {
			api.loadTargetsForSetCached(set)
		}
		var oldCfg *config.Config
		err := api.updateAndPushConfig(func(current *config.Config) (*config.Config, error) {
			live := current.System.WebServer.MCP
			if !live.Enabled || !live.AllowWrites {
				return nil, errMCPWritesOff
			}
			if last.PostRevision != "" && mcpRevision(current) != last.PostRevision {
				return nil, errMCPRevertStale
			}
			if err := mcpExposureRefusal(current, last.Snapshot); err != nil {
				return nil, err
			}
			if !live.AllowActiveProbes {
				if what := mcpStartsProbes(last.Snapshot, current); what != "" {
					return nil, &mcpProbesError{what: what}
				}
			}
			live.AllowedOrigins = append([]string(nil), live.AllowedOrigins...)
			last.Snapshot.System.WebServer.MCP = live
			oldCfg = current
			return last.Snapshot, nil
		})
		if err != nil {
			mcpStripDerivedTargets(last.Snapshot)
			mcpHistory = append(mcpHistory, last)
			var probes *mcpProbesError
			switch {
			case errors.Is(err, errMCPWritesOff):
				return nil, mcpRevertOut{}, errMCPWritesOff
			case errors.Is(err, errMCPRevertStale):
				return nil, mcpRevertOut{}, fmt.Errorf(
					"refusing to undo %s: the configuration was changed after that change (by the watchdog, the web interface or another tool), "+
						"and restoring the configuration from before it would overwrite that newer change as well. Nothing was changed and the change stays on the undo list; "+
						"read the current value and set it back with the matching tool instead",
					last.Path)
			case errors.As(err, &probes):
				return nil, mcpRevertOut{}, fmt.Errorf(
					"refusing to undo %s: it would %s, which makes the router fetch sites on a timer. "+
						"That needs 'Allow active probes', which the user turns on %s; nothing was changed and the change stays on the undo list. %s",
					last.Path, probes.what, mcpSwitchWhere, mcpSwitchRetry)
			}
			return nil, mcpRevertOut{}, fmt.Errorf("could not restore the previous configuration: %w", mcpWithFieldReasons(err))
		}
		if n := len(mcpHistory); n > 0 && mcpHistory[n-1].PostRevision == last.PreRevision {
			mcpHistory[n-1].PostRevision = mcpRevision(last.Snapshot)
		}
		api.applyRuntimeChanges(last.Snapshot, oldCfg)
		api.PerformSoftRestart(last.Snapshot, oldCfg)

		log.Infof("mcp: reverted %s back to %s", last.Path, mcpLogValue(last.Path, last.Previous))
		mcpNoteWrite(last.Path, "MCP reverted "+last.Path)

		applied := "applied live"
		if mcpRestartOnlyChanged(oldCfg, last.Snapshot) {
			applied = "saved, but it takes effect only after b4 restarts: b4 reads this setting at startup"
		}
		return nil, mcpRevertOut{
			Reverted:    true,
			Path:        last.Path,
			RestoredTo:  last.Previous,
			UndoneValue: last.Current,
			Remaining:   len(mcpHistory),
			Note: fmt.Sprintf("%s restored to %q, undoing the change to %q; %s",
				last.Path, last.Previous, last.Current, applied),
		}, nil
	})
}

func mcpRestartOnlyChanged(from, to *config.Config) bool {
	for _, path := range mcpRestartOnlyPaths {
		a, errA := mcpResolvePath(from, path, "")
		b, errB := mcpResolvePath(to, path, "")
		if errA == nil && errB == nil && mcpFormatCurrent(path, a) != mcpFormatCurrent(path, b) {
			return true
		}
	}
	return false
}

func mcpStartsProbes(target, current *config.Config) string {
	if target == nil || current == nil {
		return ""
	}
	want, have := target.System.Checker.Watchdog, current.System.Checker.Watchdog
	if want.Enabled && !have.Enabled {
		return "turn the watchdog master switch on"
	}
	for _, entry := range want.Domains {
		if !mcpWatchdogListHas(have.Domains, entry) {
			return fmt.Sprintf("add %s to the watchdog's global list", entry)
		}
	}
	live := make(map[string]*config.SetConfig, len(current.Sets))
	for _, set := range current.Sets {
		if set != nil {
			live[set.Id] = set
		}
	}
	for _, set := range target.Sets {
		if set == nil {
			continue
		}
		prior := live[set.Id]
		if set.WatchdogActive() && !prior.WatchdogActive() {
			return fmt.Sprintf("start the watchdog of set %q", set.Name)
		}
		if !set.WatchdogActive() {
			continue
		}
		for _, url := range set.Discovery.URLs {
			if prior == nil || !slices.Contains(prior.Discovery.URLs, url) {
				return fmt.Sprintf("add the discovery URL %s to set %q", url, set.Name)
			}
		}
	}
	return ""
}

func mcpWatchdogListHas(list []string, entry string) bool {
	host := watchdog.ExtractDomain(entry)
	for _, d := range list {
		if strings.EqualFold(d, entry) || strings.EqualFold(watchdog.ExtractDomain(d), host) {
			return true
		}
	}
	return false
}
