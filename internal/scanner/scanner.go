package scanner

import (
	"context"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
)

// RawListener represents a listening TCP socket discovered from the OS.
type RawListener struct {
	PID         int
	Port        int
	BindIP      string // e.g., "127.0.0.1", "0.0.0.0", "::1", "::", or a specific LAN IP
	ProcessName string
	Cmdline     string
	CWD         string
}

// DiscoveredService represents a verified HTTP web service running locally.
type DiscoveredService struct {
	PID         int
	Port        int
	TargetAddr  string // host:port used by the local reverse proxy (e.g., "127.0.0.1:6006")
	BindIP      string
	ProcessName string
	Cmdline     string
	CWD         string
	HTMLTitle   string
	FirstSeen   time.Time
}

// ProbeKey uniquely identifies a process+port pair for the one-shot probe cache.
type ProbeKey struct {
	PID  int
	Port int
}

type probeCacheEntry struct {
	isHTTP     bool
	targetAddr string
	htmlTitle  string
	firstSeen  time.Time
}

// Options configures Scanner behavior.
type Options struct {
	ProbeTimeout    time.Duration
	IgnorePorts     []int
	IgnoreProcesses []string
	IncludeAllHTTP  bool
	// ListFunc overrides OS socket enumeration (for tests).
	ListFunc func(ctx context.Context) ([]RawListener, error)
	// ProbeFunc overrides HTTP probing (for tests).
	ProbeFunc func(ctx context.Context, addr string, timeout time.Duration) ProbeResult
}

var defaultIgnoredPorts = map[int]bool{
	22:    true, // SSH
	53:    true, // DNS
	80:    true, // lanias HTTP proxy
	443:   true, // HTTPS
	445:   true, // SMB
	631:   true, // CUPS
	3306:  true, // MySQL
	5432:  true, // PostgreSQL
	6379:  true, // Redis
	7319:  true, // lanias peer control API
	27017: true, // MongoDB
}

var defaultIgnoredProcesses = map[string]bool{
	"lanias":            true,
	"controlcenter":     true,
	"rapportd":          true,
	"airplayxpchelper":  true,
	"mdnsresponder":     true,
	"launchd":           true,
	"sharingd":          true,
	"identityservicesd": true,
	"apsd":              true,
	"remoted":           true,
	"windowserver":      true,
	"usereventagent":    true,
	"loginwindow":       true,
	"systemd":           true,
	"systemd-resolve":   true,
	"systemd-resolved":  true,
	"avahi-daemon":      true,
	"sshd":              true,
	"cupsd":             true,
	"smbd":              true,
	"nmbd":              true,
	"rpcbind":           true,
	"dnsmasq":           true,
	"postgres":          true,
	"postmaster":        true,
	"mysqld":            true,
	"mariadbd":          true,
	"redis-server":          true,
	"mongod":                true,
	"memcached":             true,
	// Browsers & headless browser DevTools endpoints
	"brave browser":         true,
	"google chrome":         true,
	"chromium":              true,
	"chrome":                true,
	"chrome-headless":       true,
	"chrome-headless-shell": true,
	"firefox":               true,
	"safari":                true,
	"arc":                   true,
	"msedge":                true,
	"chromedriver":          true,
	"geckodriver":           true,
	// Desktop IDEs, helpers & language servers
	"antigravity":           true,
	"antigravity helper":    true,
	"language_server":       true,
	"code":                  true,
	"code helper":           true,
	"cursor":                true,
	"cursor helper":         true,
	"windsurf":              true,
	"zed":                   true,
	"slack":                 true,
	"discord":               true,
	"spotify":               true,
	"figma":                 true,
	// VPN, tunnel & engine internal daemons
	"zerotier-one":          true,
	"tailscaled":            true,
	"cloudflared":           true,
	"zenserver":             true,
	"unrealeditor":          true,
	"ollama":                true,
	"containerd":            true,
	"dockerd":               true,
	"kubelet":               true,
	"coredns":               true,
	"etcd":                  true,
}

// Scanner watches local TCP listeners and performs a single HTTP probe per new (PID, Port).
type Scanner struct {
	mu              sync.Mutex
	cache           map[ProbeKey]probeCacheEntry
	probeTimeout    time.Duration
	ignoredPorts    map[int]bool
	ignoredProcs    map[string]bool
	listFunc        func(ctx context.Context) ([]RawListener, error)
	probeFunc       func(ctx context.Context, addr string, timeout time.Duration) ProbeResult
}

// New creates a Scanner with default blocklists and an in-memory one-shot probe cache.
func New(opts Options) *Scanner {
	timeout := opts.ProbeTimeout
	if timeout <= 0 {
		timeout = 450 * time.Millisecond
	}

	ignoredPorts := make(map[int]bool, len(defaultIgnoredPorts)+len(opts.IgnorePorts))
	for p := range defaultIgnoredPorts {
		ignoredPorts[p] = true
	}
	for _, p := range opts.IgnorePorts {
		ignoredPorts[p] = true
	}

	ignoredProcs := make(map[string]bool, len(defaultIgnoredProcesses)+len(opts.IgnoreProcesses))
	for name := range defaultIgnoredProcesses {
		ignoredProcs[name] = true
	}
	for _, name := range opts.IgnoreProcesses {
		ignoredProcs[strings.ToLower(strings.TrimSpace(name))] = true
	}

	listFn := opts.ListFunc
	if listFn == nil {
		listFn = listOSListeners
	}
	probeFn := opts.ProbeFunc
	if probeFn == nil {
		includeAll := opts.IncludeAllHTTP
		probeFn = func(ctx context.Context, addr string, timeout time.Duration) ProbeResult {
			return probeHTTPWithMode(ctx, addr, timeout, includeAll)
		}
	}

	return &Scanner{
		cache:        make(map[ProbeKey]probeCacheEntry),
		probeTimeout: timeout,
		ignoredPorts: ignoredPorts,
		ignoredProcs: ignoredProcs,
		listFunc:     listFn,
		probeFunc:    probeFn,
	}
}

// IsIgnored reports whether a listener should be skipped by port/process blocklists.
func (s *Scanner) IsIgnored(l RawListener) bool {
	if l.Port <= 0 || l.Port > 65535 {
		return true
	}
	if s.ignoredPorts[l.Port] {
		return true
	}
	proc := strings.ToLower(strings.TrimSpace(l.ProcessName))
	if proc != "" && s.ignoredProcs[proc] {
		return true
	}
	// macOS AirPlay Receiver, IDE helpers, and browser helpers (lsof truncates long names).
	for _, prefix := range []string{
		"controlce",
		"airplay",
		"antigrav",
		"language_server",
		"chrome-headless",
		"brave browser",
		"google chrome",
		"code helper",
		"cursor helper",
	} {
		if strings.HasPrefix(proc, prefix) {
			return true
		}
	}

	// Exclude internal desktop app bundles, browser remote-debugging, and IDE/agent sidecars.
	cmdLower := strings.ToLower(l.Cmdline)
	cwdLower := strings.ToLower(l.CWD)
	if strings.HasPrefix(l.Cmdline, "/Applications/") && strings.Contains(l.Cmdline, ".app/Contents/") {
		return true
	}
	for _, marker := range []string{
		"--remote-debugging-port",
		"--host_bridge_url",
		"--enable_sidecars",
		"--override_ide_name",
		"/.gemini/antigravity/",
		"/.gemini/config/plugins/",
		"/sidecars/",
		"/.vscode-server/",
		"/.cursor-server/",
	} {
		if strings.Contains(cmdLower, marker) || strings.Contains(cwdLower, marker) {
			return true
		}
	}

	return false
}

// Scan polls the OS listening socket table, probes only newly seen (PID, Port) pairs,
// evicts closed sockets from cache, and returns all active verified HTTP services.
func (s *Scanner) Scan(ctx context.Context) ([]DiscoveredService, error) {
	raw, err := s.listFunc(ctx)
	if err != nil {
		return nil, err
	}

	// Deduplicate by (PID, Port), preferring IPv4 loopback/wildcard bind addresses.
	byKey := make(map[ProbeKey]RawListener, len(raw))
	for _, l := range raw {
		if s.IsIgnored(l) {
			continue
		}
		key := ProbeKey{PID: l.PID, Port: l.Port}
		if existing, ok := byKey[key]; ok {
			if bindPriority(l.BindIP) > bindPriority(existing.BindIP) {
				byKey[key] = l
			}
		} else {
			byKey[key] = l
		}
	}

	// Identify keys that are not yet cached so we probe outside the mutex.
	s.mu.Lock()
	var toProbe []RawListener
	for key, l := range byKey {
		if _, ok := s.cache[key]; !ok {
			toProbe = append(toProbe, l)
		}
	}
	s.mu.Unlock()

	// Probe newly seen (PID, Port) entries concurrently with bounded concurrency.
	type probedItem struct {
		key   ProbeKey
		entry probeCacheEntry
	}
	results := make([]probedItem, len(toProbe))
	if len(toProbe) > 0 {
		sem := make(chan struct{}, 8)
		var wg sync.WaitGroup
		for i, l := range toProbe {
			wg.Add(1)
			go func(idx int, listener RawListener) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				target, res := s.probeListener(ctx, listener)
				results[idx] = probedItem{
					key: ProbeKey{PID: listener.PID, Port: listener.Port},
					entry: probeCacheEntry{
						isHTTP:     res.IsHTTP,
						targetAddr: target,
						htmlTitle:  res.HTMLTitle,
						firstSeen:  time.Now(),
					},
				}
			}(i, l)
		}
		wg.Wait()
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, item := range results {
		s.cache[item.key] = item.entry
	}

	// Evict keys that are no longer listening so recycled PIDs/ports get re-probed cleanly.
	for key := range s.cache {
		if _, alive := byKey[key]; !alive {
			delete(s.cache, key)
		}
	}

	var services []DiscoveredService
	for key, l := range byKey {
		entry, ok := s.cache[key]
		if !ok || !entry.isHTTP {
			continue
		}
		services = append(services, DiscoveredService{
			PID:         l.PID,
			Port:        l.Port,
			TargetAddr:  entry.targetAddr,
			BindIP:      l.BindIP,
			ProcessName: l.ProcessName,
			Cmdline:     l.Cmdline,
			CWD:         l.CWD,
			HTMLTitle:   entry.htmlTitle,
			FirstSeen:   entry.firstSeen,
		})
	}

	sort.Slice(services, func(i, j int) bool {
		if services[i].Port != services[j].Port {
			return services[i].Port < services[j].Port
		}
		return services[i].PID < services[j].PID
	})

	return services, nil
}

func (s *Scanner) probeListener(ctx context.Context, l RawListener) (string, ProbeResult) {
	candidates := probeAddresses(l.BindIP, l.Port)
	for _, addr := range candidates {
		res := s.probeFunc(ctx, addr, s.probeTimeout)
		if res.IsHTTP {
			return addr, res
		}
		// If the host answered with non-HTTP bytes (not a dial/connect failure),
		// don't probe alternate addresses.
		if !res.ConnectFailed {
			return addr, res
		}
	}
	if len(candidates) > 0 {
		return candidates[0], ProbeResult{}
	}
	return "", ProbeResult{}
}

func probeAddresses(bindIP string, port int) []string {
	p := itoa(port)
	ip := strings.Trim(strings.TrimSpace(bindIP), "[]")

	switch ip {
	case "", "*", "0.0.0.0":
		return []string{net.JoinHostPort("127.0.0.1", p)}
	case "127.0.0.1":
		return []string{net.JoinHostPort("127.0.0.1", p)}
	case "::":
		return []string{net.JoinHostPort("127.0.0.1", p), net.JoinHostPort("::1", p)}
	case "::1":
		return []string{net.JoinHostPort("::1", p), net.JoinHostPort("127.0.0.1", p)}
	default:
		// Bound to a specific LAN IP (e.g. 192.168.1.42): try 127.0.0.1 first only if loopback,
		// otherwise try 127.0.0.1 then fallback to bound LAN IP (per spec).
		return []string{net.JoinHostPort("127.0.0.1", p), net.JoinHostPort(ip, p)}
	}
}

func bindPriority(ip string) int {
	switch strings.Trim(ip, "[]") {
	case "127.0.0.1":
		return 4
	case "0.0.0.0", "*":
		return 3
	case "::", "::1":
		return 2
	default:
		return 1
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
