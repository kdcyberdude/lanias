package peer

import "time"

// ServiceRecord describes a single web service hosted on a lanias node.
type ServiceRecord struct {
	PID           int       `json:"pid"`
	Port          int       `json:"port"`
	TargetAddr    string    `json:"target_addr,omitempty"` // local-only proxy target (e.g. 127.0.0.1:6006)
	BaseSlug      string    `json:"base_slug"`             // e.g. "tb"
	EffectiveSlug string    `json:"effective_slug"`        // e.g. "tb", "tb-run1", "tb1"
	HostAlias     string    `json:"host_alias"`            // e.g. "tb-mac", "tb-srv", "tb1-srv"
	ProcessName   string    `json:"process_name"`
	Cmdline       string    `json:"cmdline,omitempty"`
	CWD           string    `json:"cwd,omitempty"`
	HTMLTitle     string    `json:"html_title,omitempty"`
	FirstSeen     time.Time `json:"first_seen"`
}

// NodeSnapshot is the JSON payload returned by GET /__lanias/peers on port 7319.
type NodeSnapshot struct {
	HostTag       string          `json:"host_tag"`
	Hostname      string          `json:"hostname"`
	IP            string          `json:"ip"`
	PeerPort      int             `json:"peer_port"`
	ProxyPort     int             `json:"proxy_port"`
	UptimeSeconds int64           `json:"uptime_seconds"`
	Version       string          `json:"version,omitempty"`
	Services      []ServiceRecord `json:"services"`
}

// RouteKind distinguishes direct proxy routes, disambiguation pages, and the central hub.
type RouteKind string

const (
	RouteKindProxy        RouteKind = "proxy"
	RouteKindDisambiguate RouteKind = "disambiguate"
	RouteKindHub          RouteKind = "hub"
)

// DisambigItem is an entry rendered on a cross-machine/multi-instance disambiguation page.
type DisambigItem struct {
	HostTag     string `json:"host_tag"`
	Hostname    string `json:"hostname"`
	NodeIP      string `json:"node_ip"`
	Port        int    `json:"port"`
	FQDN        string `json:"fqdn"` // e.g. "tb-mac.local"
	URL         string `json:"url"`  // e.g. "http://tb-mac.local"
	ProcessName string `json:"process_name"`
	HTMLTitle   string `json:"html_title,omitempty"`
	CWD         string `json:"cwd,omitempty"`
}

// Route defines how the local reverse proxy handles a given Host header.
type Route struct {
	Kind       RouteKind      `json:"kind"`
	FQDN       string         `json:"fqdn"`
	Slug       string         `json:"slug,omitempty"`
	TargetAddr string         `json:"target_addr,omitempty"`
	TargetPort int            `json:"target_port,omitempty"`
	Service    *ServiceRecord `json:"service,omitempty"`
	Choices    []DisambigItem `json:"choices,omitempty"`
}

// DirectoryEntry represents one unified service row for http://hub.local and `lanias ls`.
type DirectoryEntry struct {
	BaseSlug      string    `json:"base_slug"`
	EffectiveSlug string    `json:"effective_slug"`
	PrimaryFQDN   string    `json:"primary_fqdn"`
	PrimaryURL    string    `json:"primary_url"`
	HostFQDN      string    `json:"host_fqdn"`
	HostURL       string    `json:"host_url"`
	Colliding     bool      `json:"colliding"`
	Category      string    `json:"category,omitempty"`  // "app" (primary) or "pool" (auto-grouped ephemeral/replica swarm)
	GroupKey      string    `json:"group_key,omitempty"` // e.g. "hard250@kd" for pool entries
	HostTag       string    `json:"host_tag"`
	Hostname      string    `json:"hostname"`
	NodeIP        string    `json:"node_ip"`
	Port          int       `json:"port"`
	ProcessName   string    `json:"process_name"`
	HTMLTitle     string    `json:"html_title,omitempty"`
	CWD           string    `json:"cwd,omitempty"`
	IsLocal       bool      `json:"is_local"`
	FirstSeen     time.Time `json:"first_seen"`
}

// NodeSummary describes a node participating in the LAN cluster.
type NodeSummary struct {
	HostTag       string `json:"host_tag"`
	Hostname      string `json:"hostname"`
	IP            string `json:"ip"`
	ServiceCount  int    `json:"service_count"`
	UptimeSeconds int64  `json:"uptime_seconds"`
	IsLocal       bool   `json:"is_local"`
	IsHubLeader   bool   `json:"is_hub_leader"`
}

// ClusterPlan is the deterministic routing & mDNS publication plan for this node.
type ClusterPlan struct {
	Self             NodeSnapshot     `json:"self"`
	Nodes            []NodeSummary    `json:"nodes"`
	IsHubLeader      bool             `json:"is_hub_leader"`
	HubLeaderIP      string           `json:"hub_leader_ip"`
	HubLeaderHostTag string           `json:"hub_leader_host_tag"`
	PublishHostnames []string         `json:"publish_hostnames"` // strictly two-label "<name>.local"
	Routes           map[string]Route `json:"routes"`            // keyed by lowercase "<name>.local"
	Directory        []DirectoryEntry `json:"directory"`
}
