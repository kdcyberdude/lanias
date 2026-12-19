package proxy

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/kdcyberdude/lanias/internal/peer"
)

// Server is the local HTTP reverse proxy, disambiguation router, and Hub UI server.
type Server struct {
	mu        sync.RWMutex
	plan      peer.ClusterPlan
	transport *http.Transport
}

// New creates a new proxy Server.
func New() *Server {
	return &Server{
		transport: &http.Transport{
			Proxy: nil,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:          128,
			MaxIdleConnsPerHost:   32,
			IdleConnTimeout:       90 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
			// Leave DisableCompression=true so SSE/chunked/gzip streams pass through untouched.
			DisableCompression: true,
		},
	}
}

// UpdatePlan atomically swaps the active routing table and hub directory snapshot.
func (s *Server) UpdatePlan(plan peer.ClusterPlan) {
	s.mu.Lock()
	s.plan = plan
	s.mu.Unlock()
}

// Snapshot returns the current ClusterPlan.
func (s *Server) Snapshot() peer.ClusterPlan {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.plan
}

// ServeHTTP routes incoming HTTP/WebSocket/SSE requests by Host header.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	incomingHostHeader := r.Host
	hostKey := normalizeHost(incomingHostHeader)

	plan := s.Snapshot()

	// Internal Hub live-refresh JSON API (accessible on hub.local or direct IP).
	if r.URL.Path == "/__lanias/api/services" {
		s.serveHubAPI(w, plan)
		return
	}

	route, ok := plan.Routes[hostKey]
	if !ok {
		// If someone visits the LAN IP directly (e.g., http://192.168.1.10) or localhost,
		// show the Hub dashboard directly; for an unknown *.local slug, show a helpful 404/Hub.
		if isDirectIPOrLocalhost(hostKey) || hostKey == "" || hostKey == "hub.local" {
			s.serveHubHTML(w, plan, "")
			return
		}
		w.WriteHeader(http.StatusNotFound)
		s.serveHubHTML(w, plan, hostKey)
		return
	}

	switch route.Kind {
	case peer.RouteKindHub:
		s.serveHubHTML(w, plan, "")
	case peer.RouteKindDisambiguate:
		s.serveDisambiguationHTML(w, route)
	case peer.RouteKindProxy:
		s.serveReverseProxy(w, r, route, incomingHostHeader, plan.Self.IP)
	default:
		http.Error(w, "unknown route", http.StatusBadGateway)
	}
}

func (s *Server) serveReverseProxy(w http.ResponseWriter, r *http.Request, route peer.Route, incomingHostHeader, selfIP string) {
	targetAddr := route.TargetAddr
	if targetAddr == "" && route.TargetPort > 0 {
		targetAddr = fmt.Sprintf("127.0.0.1:%d", route.TargetPort)
	}
	targetURL := &url.URL{
		Scheme: "http",
		Host:   targetAddr,
	}

	targetPort := route.TargetPort
	if targetPort <= 0 {
		if _, pStr, err := net.SplitHostPort(targetAddr); err == nil {
			_, _ = fmt.Sscanf(pStr, "%d", &targetPort)
		}
	}
	upstreamHostHeader := fmt.Sprintf("localhost:%d", targetPort)
	if targetPort <= 0 {
		upstreamHostHeader = targetAddr
	}

	rp := &httputil.ReverseProxy{
		Transport:     s.transport,
		FlushInterval: -1, // Immediate flushing for SSE and streaming dashboards
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(targetURL)
			// Rewrite outgoing Host to localhost:<targetPort> so Vite, Webpack, Next.js,
			// Django, and Jupyter never reject LAN requests with "Invalid Host header".
			pr.Out.Host = upstreamHostHeader

			// Set standard forwarding headers for apps that care about external host/client IP.
			pr.SetXForwarded()
			pr.Out.Header.Set("X-Forwarded-Host", incomingHostHeader)
			pr.Out.Header.Set("X-Forwarded-Proto", "http")

			// Rewrite Origin header when it matches the incoming .local host so
			// WebSocket & CSRF checks in Jupyter/Vite/Django accept the proxied request.
			if origin := pr.In.Header.Get("Origin"); origin != "" {
				if parsed, err := url.Parse(origin); err == nil {
					if normalizeHost(parsed.Host) == normalizeHost(incomingHostHeader) {
						parsed.Scheme = "http"
						parsed.Host = upstreamHostHeader
						pr.Out.Header.Set("Origin", parsed.String())
					}
				}
			}

			// Preserve Upgrade/Connection headers for WebSocket tunneling (Go's ReverseProxy
			// inspects outreq.Header for Upgrade and performs native 101 bidirectional copy).
			if upg := pr.In.Header.Get("Upgrade"); upg != "" {
				pr.Out.Header.Set("Upgrade", upg)
				pr.Out.Header.Set("Connection", "Upgrade")
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			// Rewrite Location redirects pointing to localhost/127.0.0.1/[::1]/0.0.0.0/<selfIP>:<targetPort>
			// back to http://<incomingHostHeader>/... so multi-page auth/login redirects stay on .local.
			if loc := resp.Header.Get("Location"); loc != "" {
				if rewritten, changed := rewriteLocationHeader(loc, incomingHostHeader, targetPort, selfIP); changed {
					resp.Header.Set("Location", rewritten)
				}
			}

			// Strip Domain=localhost / Domain=127.0.0.1 from Set-Cookie so browser binds cookie to <slug>.local.
			if cookies := resp.Header.Values("Set-Cookie"); len(cookies) > 0 {
				for i, c := range cookies {
					cookies[i] = rewriteSetCookie(c)
				}
				resp.Header["Set-Cookie"] = cookies
			}
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, err error) {
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			rw.WriteHeader(http.StatusBadGateway)
			_, _ = fmt.Fprintf(rw,
				`<!doctype html><html><head><meta charset="utf-8"><title>Upstream Unavailable — lanias</title>`+
					`<style>body{font-family:system-ui,sans-serif;background:#0b0e14;color:#e6edf3;display:grid;place-items:center;min-height:100vh;margin:0}`+
					`.card{background:#131822;border:1px solid #263042;border-radius:12px;padding:28px 32px;max-width:480px}`+
					`a{color:#58a6ff;text-decoration:none}code{background:#1d2534;padding:2px 6px;border-radius:5px}</style></head>`+
					`<body><div class="card"><h2>Service Unavailable</h2>`+
					`<p><code>%s</code> could not reach local upstream <code>%s</code>.</p>`+
					`<p>The app may be restarting or stopped. <a href="http://hub.local">Open LAN Hub &rarr;</a></p></div></body></html>`,
				htmlEscape(incomingHostHeader), htmlEscape(targetAddr),
			)
		},
	}

	rp.ServeHTTP(w, r)
}

func (s *Server) serveHubAPI(w http.ResponseWriter, plan peer.ClusterPlan) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		HubLeaderHostTag string                `json:"hub_leader_host_tag"`
		HubLeaderIP      string                `json:"hub_leader_ip"`
		Nodes            []peer.NodeSummary    `json:"nodes"`
		Services         []peer.DirectoryEntry `json:"services"`
	}{
		HubLeaderHostTag: plan.HubLeaderHostTag,
		HubLeaderIP:      plan.HubLeaderIP,
		Nodes:            plan.Nodes,
		Services:         plan.Directory,
	})
}

func rewriteLocationHeader(loc, incomingHostHeader string, targetPort int, selfIP string) (string, bool) {
	u, err := url.Parse(loc)
	if err != nil || u.Host == "" {
		return loc, false
	}
	if u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https" {
		return loc, false
	}

	host, port := splitHostAndPort(u.Host)
	hostLower := strings.ToLower(strings.Trim(host, "[]"))

	isLocalTarget := hostLower == "localhost" ||
		hostLower == "127.0.0.1" ||
		hostLower == "::1" ||
		hostLower == "0.0.0.0" ||
		(selfIP != "" && hostLower == strings.ToLower(selfIP))

	if !isLocalTarget {
		return loc, false
	}
	// If upstream explicitly specified a different port than targetPort, don't clobber it.
	if port != "" && targetPort > 0 && port != fmt.Sprintf("%d", targetPort) {
		return loc, false
	}

	u.Scheme = "http"
	u.Host = incomingHostHeader
	return u.String(), true
}

func rewriteSetCookie(cookie string) string {
	parts := strings.Split(cookie, ";")
	out := make([]string, 0, len(parts))
	for i, part := range parts {
		trimmed := strings.TrimSpace(part)
		if i > 0 {
			lower := strings.ToLower(trimmed)
			if strings.HasPrefix(lower, "domain=") {
				dom := strings.TrimPrefix(lower, "domain=")
				dom = strings.TrimPrefix(dom, ".")
				if dom == "localhost" || dom == "127.0.0.1" {
					continue
				}
			}
		}
		out = append(out, part)
	}
	return strings.Join(out, ";")
}

func normalizeHost(hostHeader string) string {
	h := strings.TrimSpace(strings.ToLower(hostHeader))
	if h == "" {
		return ""
	}
	host, _ := splitHostAndPort(h)
	return strings.TrimSuffix(strings.Trim(host, "[]"), ".")
}

func splitHostAndPort(hostport string) (string, string) {
	if strings.HasPrefix(hostport, "[") {
		if h, p, err := net.SplitHostPort(hostport); err == nil {
			return h, p
		}
		return strings.Trim(hostport, "[]"), ""
	}
	if strings.Count(hostport, ":") == 1 {
		if h, p, err := net.SplitHostPort(hostport); err == nil {
			return h, p
		}
	}
	return hostport, ""
}

func isDirectIPOrLocalhost(host string) bool {
	if host == "localhost" {
		return true
	}
	return net.ParseIP(host) != nil
}
