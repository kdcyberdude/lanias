package peer

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Endpoint identifies a remote lanias peer's control API address.
type Endpoint struct {
	IP   string
	Port int
}

// Syncer exposes this node's control API on TCP :7319 (/__lanias/peers and /__lanias/status)
// and polls discovered peer nodes to maintain fresh peer NodeSnapshots.
type Syncer struct {
	mu           sync.RWMutex
	self         NodeSnapshot
	plan         ClusterPlan
	endpoints    map[string]Endpoint
	peers        map[string]cachedPeer
	staticPeers  []Endpoint
	httpClient   *http.Client
	startTime    time.Time
	peerTimeout  time.Duration
}

type cachedPeer struct {
	snapshot NodeSnapshot
	lastSeen time.Time
}

// NewSyncer initializes a peer Syncer.
func NewSyncer(staticPeers []string, defaultPeerPort int) *Syncer {
	if defaultPeerPort <= 0 {
		defaultPeerPort = 7319
	}
	var parsed []Endpoint
	for _, raw := range staticPeers {
		ep, ok := parseEndpoint(raw, defaultPeerPort)
		if ok {
			parsed = append(parsed, ep)
		}
	}

	return &Syncer{
		endpoints:   make(map[string]Endpoint),
		peers:       make(map[string]cachedPeer),
		staticPeers: parsed,
		startTime:   time.Now(),
		peerTimeout: 12 * time.Second,
		httpClient: &http.Client{
			Timeout: 1500 * time.Millisecond,
		},
	}
}

// UpdateSelf updates the local node snapshot served at /__lanias/peers.
func (s *Syncer) UpdateSelf(snap NodeSnapshot) {
	s.mu.Lock()
	snap.UptimeSeconds = int64(time.Since(s.startTime).Seconds())
	s.self = snap
	s.mu.Unlock()
}

// UpdatePlan stores the latest resolved ClusterPlan served at /__lanias/status.
func (s *Syncer) UpdatePlan(plan ClusterPlan) {
	s.mu.Lock()
	s.plan = plan
	s.mu.Unlock()
}

// SetDiscoveredEndpoints replaces the list of mDNS-discovered peer endpoints.
func (s *Syncer) SetDiscoveredEndpoints(eps []Endpoint) {
	s.mu.Lock()
	defer s.mu.Unlock()

	selfIP := s.self.IP
	next := make(map[string]Endpoint, len(eps)+len(s.staticPeers))
	for _, ep := range s.staticPeers {
		if ep.IP != "" && ep.IP != selfIP {
			next[ep.IP] = ep
		}
	}
	for _, ep := range eps {
		if ep.IP != "" && ep.IP != selfIP {
			next[ep.IP] = ep
		}
	}
	s.endpoints = next
}

// PollPeers queries all known peer endpoints in parallel and returns all fresh peer snapshots.
func (s *Syncer) PollPeers(ctx context.Context) []NodeSnapshot {
	s.mu.RLock()
	selfIP := s.self.IP
	eps := make([]Endpoint, 0, len(s.endpoints)+len(s.staticPeers))
	seen := make(map[string]bool)
	for _, ep := range s.endpoints {
		if ep.IP != "" && ep.IP != selfIP && !seen[ep.IP] {
			seen[ep.IP] = true
			eps = append(eps, ep)
		}
	}
	for _, ep := range s.staticPeers {
		if ep.IP != "" && ep.IP != selfIP && !seen[ep.IP] {
			seen[ep.IP] = true
			eps = append(eps, ep)
		}
	}
	s.mu.RUnlock()

	type fetchResult struct {
		ip   string
		snap NodeSnapshot
		ok   bool
	}

	results := make([]fetchResult, len(eps))
	var wg sync.WaitGroup
	for i, ep := range eps {
		wg.Add(1)
		go func(idx int, target Endpoint) {
			defer wg.Done()
			snap, err := s.fetchPeer(ctx, target)
			if err == nil && snap.HostTag != "" {
				if snap.IP == "" {
					snap.IP = target.IP
				}
				results[idx] = fetchResult{ip: target.IP, snap: snap, ok: true}
			}
		}(i, ep)
	}
	wg.Wait()

	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, r := range results {
		if r.ok {
			s.peers[r.ip] = cachedPeer{snapshot: r.snap, lastSeen: now}
		}
	}

	// Prune stale peers that haven't responded within peerTimeout.
	var active []NodeSnapshot
	for ip, cp := range s.peers {
		if ip == s.self.IP || now.Sub(cp.lastSeen) > s.peerTimeout {
			delete(s.peers, ip)
			continue
		}
		active = append(active, cp.snapshot)
	}
	return active
}

// Handler returns the HTTP handler for the peer control API on port 7319.
func (s *Syncer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/__lanias/peers", s.handlePeers)
	mux.HandleFunc("/__lanias/status", s.handleStatus)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
}

func (s *Syncer) handlePeers(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	snap := s.self
	snap.UptimeSeconds = int64(time.Since(s.startTime).Seconds())
	s.mu.RUnlock()

	// Strip local-only TargetAddr before sharing with remote peers.
	publicSnap := snap
	publicSnap.Services = make([]ServiceRecord, len(snap.Services))
	for i, svc := range snap.Services {
		svc.TargetAddr = ""
		publicSnap.Services[i] = svc
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(publicSnap)
}

func (s *Syncer) handleStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	plan := s.plan
	s.mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(plan)
}

func (s *Syncer) fetchPeer(ctx context.Context, ep Endpoint) (NodeSnapshot, error) {
	port := ep.Port
	if port <= 0 {
		port = 7319
	}
	url := fmt.Sprintf("http://%s/__lanias/peers", net.JoinHostPort(ep.IP, fmt.Sprintf("%d", port)))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return NodeSnapshot{}, err
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return NodeSnapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return NodeSnapshot{}, fmt.Errorf("peer %s returned status %d", ep.IP, resp.StatusCode)
	}
	var snap NodeSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return NodeSnapshot{}, err
	}
	return snap, nil
}

func parseEndpoint(raw string, defaultPort int) (Endpoint, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Endpoint{}, false
	}
	if host, portStr, err := net.SplitHostPort(raw); err == nil {
		var p int
		if _, err := fmt.Sscanf(portStr, "%d", &p); err == nil && p > 0 {
			return Endpoint{IP: host, Port: p}, true
		}
	}
	if ip := net.ParseIP(raw); ip != nil {
		return Endpoint{IP: ip.String(), Port: defaultPort}, true
	}
	return Endpoint{IP: raw, Port: defaultPeerPortOr(defaultPort)}, true
}

func defaultPeerPortOr(p int) int {
	if p <= 0 {
		return 7319
	}
	return p
}
