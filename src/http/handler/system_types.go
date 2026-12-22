package handler

type VersionInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
}

type RestartResponse struct {
	Success        bool   `json:"success"`
	Message        string `json:"message"`
	ServiceManager string `json:"service_manager"`
	RestartCommand string `json:"restart_command,omitempty"`
}

type SystemInfo struct {
	ServiceManager string `json:"service_manager"`
	OS             string `json:"os"`
	Arch           string `json:"arch"`
	CanRestart     bool   `json:"can_restart"`
	IsDocker       bool   `json:"is_docker"`
}

type UpdateRequest struct {
	Version string `json:"version,omitempty"`
}

type UpdateResponse struct {
	Success        bool   `json:"success"`
	Message        string `json:"message"`
	ServiceManager string `json:"service_manager"`
	UpdateCommand  string `json:"update_command,omitempty"`
}

type DiagnosticsResponse struct {
	Success bool        `json:"success"`
	Data    Diagnostics `json:"data"`
}

type Diagnostics struct {
	System    DiagSystem     `json:"system"`
	B4        DiagB4         `json:"b4"`
	Kernel    DiagKernel     `json:"kernel"`
	Tools     DiagTools      `json:"tools"`
	Network   DiagNetwork    `json:"network"`
	Engine    DiagEngine     `json:"engine"`
	Firewall  DiagFirewall   `json:"firewall"`
	Geodata   DiagGeodata    `json:"geodata"`
	Upstreams []DiagUpstream `json:"upstreams,omitempty"`
	Storage   []DiagMount    `json:"storage"`
	Paths     DiagPaths      `json:"paths"`
}

type DiagUpstream struct {
	SetID               string `json:"set_id"`
	SetName             string `json:"set_name"`
	Upstream            string `json:"upstream"`
	FailOpen            bool   `json:"fail_open"`
	Reachable           bool   `json:"reachable"`
	ConsecutiveFailures int64  `json:"consecutive_failures,omitempty"`
	LastError           string `json:"last_error,omitempty"`
	LastFailure         string `json:"last_failure,omitempty"`
	LastSuccess         string `json:"last_success,omitempty"`
}

type DiagSystem struct {
	Hostname string `json:"hostname"`
	Distro   string `json:"distro,omitempty"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Kernel   string `json:"kernel"`
	CPUCores int    `json:"cpu_cores"`
	MemTotal uint64 `json:"mem_total_mb"`
	MemAvail uint64 `json:"mem_avail_mb"`
	IsDocker bool   `json:"is_docker"`
}

type DiagB4 struct {
	Version        string `json:"version"`
	Commit         string `json:"commit"`
	BuildDate      string `json:"build_date"`
	ServiceManager string `json:"service_manager"`
	ConfigPath     string `json:"config_path"`
	Running        bool   `json:"running"`
	PID            int    `json:"pid,omitempty"`
	MemoryMB       string `json:"memory_mb,omitempty"`
	Uptime         string `json:"uptime,omitempty"`
	BinaryReplaced bool   `json:"binary_replaced,omitempty"`
	HeapInuse      uint64 `json:"heap_inuse"`
	HeapSys        uint64 `json:"heap_sys"`
	Goroutines     int    `json:"goroutines"`
	OSThreads      int    `json:"os_threads"`
	OpenFDs        int    `json:"open_fds"`
	NumGC          uint32 `json:"num_gc"`
}

type DiagPaths struct {
	Binary   string `json:"binary"`
	Config   string `json:"config"`
	ErrorLog string `json:"error_log,omitempty"`
	Geosite  string `json:"geosite,omitempty"`
	Geoip    string `json:"geoip,omitempty"`
	DataDir  string `json:"data_dir,omitempty"`
}

type DiagNetwork struct {
	Interfaces []DiagInterface `json:"interfaces"`
}

type DiagInterface struct {
	Name      string   `json:"name"`
	MAC       string   `json:"mac,omitempty"`
	Addrs     []string `json:"addrs,omitempty"`
	Up        bool     `json:"up"`
	MTU       int      `json:"mtu"`
	Monitored bool     `json:"monitored"`
	Leaving   uint64   `json:"packets_leaving"`
	Arriving  uint64   `json:"packets_arriving"`
}

type DiagEngine struct {
	Mode       string   `json:"mode"`
	StartError string   `json:"start_error,omitempty"`
	TUN        *DiagTUN `json:"tun,omitempty"`
}

type DiagTUN struct {
	Running          bool     `json:"running"`
	DeviceName       string   `json:"device_name"`
	DeviceUp         bool     `json:"device_up"`
	MTU              int      `json:"mtu,omitempty"`
	Address          string   `json:"address,omitempty"`
	AddressV6        string   `json:"address_v6,omitempty"`
	OutInterface     string   `json:"out_interface,omitempty"`
	OutGateway       string   `json:"out_gateway,omitempty"`
	ResolvedSrc      string   `json:"resolved_src,omitempty"`
	Capture          string   `json:"capture,omitempty"`
	LocalOnly        bool     `json:"local_only,omitempty"`
	RouteTable       int      `json:"route_table,omitempty"`
	ReplyCapture     bool     `json:"reply_capture"`
	PacketsForwarded uint64   `json:"packets_forwarded"`
	ForwardErrors    uint64   `json:"forward_errors"`
	SteerConflicts   []string `json:"steer_conflicts,omitempty"`
	IPv6Dropped      uint64   `json:"ipv6_dropped"`

	CaptureRules         *int   `json:"capture_rules,omitempty"`
	CaptureRulesExpected *int   `json:"capture_rules_expected,omitempty"`
	CaptureRestores      int    `json:"capture_restores,omitempty"`
	LastCaptureRestore   string `json:"last_capture_restore,omitempty"`

	skipTables bool
}

type DiagFirewall struct {
	Backend                string          `json:"backend"`
	NFQueueWorks           bool            `json:"nfqueue_works"`
	NFQueueTakenBy         string          `json:"nfqueue_taken_by,omitempty"`
	NFQueueInstances       []string        `json:"nfqueue_instances,omitempty"`
	FlowOffload            string          `json:"flow_offload"`
	FlowOffloadGuard       int             `json:"flow_offload_guard,omitempty"`
	FlowOffloadSafe        bool            `json:"flow_offload_safe"`
	BridgeNetfilter        []string        `json:"bridge_netfilter,omitempty"`
	BridgeNetfilterSafe    bool            `json:"bridge_netfilter_safe"`
	BridgeNetfilterSysctls []string        `json:"bridge_netfilter_sysctls,omitempty"`
	BridgeNetfilterAttrs   []string        `json:"bridge_netfilter_attrs,omitempty"`
	RuleGroups             []DiagRuleGroup `json:"rule_groups,omitempty"`

	RulesRestores    int64  `json:"rules_restores,omitempty"`
	LastRulesRestore string `json:"last_rules_restore,omitempty"`

	DNSQueryCopy *DiagDNSQueryCopy `json:"dns_query_copy,omitempty"`

	Routing *DiagRouting `json:"routing,omitempty"`
}

type DiagDNSQueryCopy struct {
	Group                  int               `json:"group"`
	Placements             map[string]string `json:"placements,omitempty"`
	Listening              bool              `json:"listening"`
	Error                  string            `json:"error,omitempty"`
	Copies                 uint64            `json:"copies"`
	CopiesLost             uint64            `json:"copies_lost"`
	CopiesIgnored          uint64            `json:"copies_ignored"`
	ClaimsAnswer           uint64            `json:"claims_answer"`
	ClaimsDrop             uint64            `json:"claims_drop"`
	ClaimsQuiet            uint64            `json:"claims_quiet"`
	ClaimsRefused          uint64            `json:"claims_refused"`
	ClaimsLive             uint64            `json:"claims_live"`
	RepliesReplaced        uint64            `json:"replies_replaced"`
	RepliesReplaceFallback uint64            `json:"replies_replace_fallback"`
	RepliesDropped         uint64            `json:"replies_dropped"`
	RepliesQuiet           uint64            `json:"replies_quiet"`
	RepliesFailedOpen      uint64            `json:"replies_failed_open"`
	Injections             uint64            `json:"injections"`
	ExpiredUnanswered      uint64            `json:"expired_unanswered"`
}

type DiagRouting struct {
	Sets          int                `json:"sets"`
	Installed     int                `json:"installed"`
	Backend       string             `json:"backend,omitempty"`
	MissingTool   string             `json:"missing_tool,omitempty"`
	IPSetUnusable string             `json:"ipset_unusable,omitempty"`
	Error         string             `json:"error,omitempty"`
	SetErrors     []DiagRoutingError `json:"set_errors,omitempty"`
	FailingSince  string             `json:"failing_since,omitempty"`
	LastAttempt   string             `json:"last_attempt,omitempty"`
	NextRetry     string             `json:"next_retry,omitempty"`
}

type DiagRoutingError struct {
	ID    string `json:"id"`
	Set   string `json:"set"`
	Error string `json:"error"`
}

type DiagRuleGroup struct {
	Title string   `json:"title"`
	Rules []string `json:"rules"`
}

type DiagGeodata struct {
	GeositeConfigured bool     `json:"geosite_configured"`
	GeositePath       string   `json:"geosite_path,omitempty"`
	GeositeSize       string   `json:"geosite_size,omitempty"`
	GeoipConfigured   bool     `json:"geoip_configured"`
	GeoipPath         string   `json:"geoip_path,omitempty"`
	GeoipSize         string   `json:"geoip_size,omitempty"`
	TotalDomains      int      `json:"total_domains"`
	TotalIPs          int      `json:"total_ips"`
	ASN               *DiagASN `json:"asn,omitempty"`
}

type DiagKernel struct {
	Modules      []DiagModule     `json:"modules"`
	Capabilities []DiagCapability `json:"capabilities,omitempty"`
}

type DiagModule struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type DiagCapability struct {
	Name      string   `json:"name"`
	Available bool     `json:"available"`
	Missing   []string `json:"missing,omitempty"`
	Packages  []string `json:"packages,omitempty"`
	Reasons   []string `json:"reasons,omitempty"`
	Detail    string   `json:"detail,omitempty"`
	Hint      string   `json:"hint,omitempty"`
}

type DiagTools struct {
	Firewall   []DiagTool `json:"firewall"`
	Required   []DiagTool `json:"required"`
	Optional   []DiagTool `json:"optional"`
	SearchPath string     `json:"search_path,omitempty"`
}

type DiagTool struct {
	Name    string `json:"name"`
	Found   bool   `json:"found"`
	Detail  string `json:"detail,omitempty"`
	Version string `json:"version,omitempty"`
}

type DiagMount struct {
	Path      string `json:"path"`
	Available string `json:"available"`
	Writable  bool   `json:"writable"`
}
