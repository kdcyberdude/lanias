package scanner

import (
	"bytes"
	"context"
	"errors"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// ProbeResult is the result of a one-shot HTTP GET / web-interface probe.
type ProbeResult struct {
	IsHTTP        bool // True when the service is a browser-accessible web interface (or any HTTP if IncludeAllHTTP)
	IsWebUI       bool // True specifically when the endpoint serves a genuine HTML web UI / Basic Auth / web login redirect
	HTMLTitle     string
	ConnectFailed bool
}

var (
	htmlCommentRe   = regexp.MustCompile(`(?s)<!--.*?-->`)
	titleRe         = regexp.MustCompile(`(?is)<title[^>]*>([^<]*)</title>`)
	spaceCollapseRe = regexp.MustCompile(`\s+`)
)

// ProbeHTTP executes a fast one-shot HTTP GET / probe against addr (host:port)
// with the given timeout (default 450ms), verifying that the target is a real
// browser-accessible HTML web interface (following at most 1 same-host redirect
// for apps like Jupyter, Grafana, Prometheus, or SwarmUI that redirect / -> /login or /tree).
func ProbeHTTP(ctx context.Context, addr string, timeout time.Duration) ProbeResult {
	return probeHTTPWithMode(ctx, addr, timeout, false)
}

func probeHTTPWithMode(ctx context.Context, addr string, timeout time.Duration, includeAllHTTP bool) ProbeResult {
	if timeout <= 0 {
		timeout = 450 * time.Millisecond
	}

	// Allow slightly more total time only if we take a single same-host redirect hop.
	totalTimeout := timeout
	if totalTimeout < 600*time.Millisecond {
		totalTimeout = 600 * time.Millisecond
	}
	probeCtx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()

	dialer := &net.Dialer{Timeout: timeout}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: timeout,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   totalTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			// Handle at most 1 controlled redirect manually below.
			return http.ErrUseLastResponse
		},
	}

	resp, err := doProbeRequest(probeCtx, client, "http://"+addr+"/", addr)
	if err != nil {
		var opErr *net.OpError
		connectFailed := errors.As(err, &opErr) && opErr.Op == "dial"
		return ProbeResult{ConnectFailed: connectFailed}
	}

	res := evaluateResponse(probeCtx, client, addr, resp, includeAllHTTP, true)
	return res
}

func doProbeRequest(ctx context.Context, client *http.Client, rawURL, addr string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "lanias-probe/1.0")
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.5")
	// Use localhost:<port> as Host so strict dev servers (Vite/Next/Django/Jupyter) respond cleanly.
	if _, port, err := net.SplitHostPort(addr); err == nil {
		req.Host = "localhost:" + port
	}
	return client.Do(req)
}

func evaluateResponse(ctx context.Context, client *http.Client, addr string, resp *http.Response, includeAllHTTP, allowOneRedirect bool) ProbeResult {
	defer resp.Body.Close()

	// Confirm valid HTTP/1.x (or HTTP/2) response.
	if resp.ProtoMajor < 1 || resp.StatusCode < 100 || resp.StatusCode > 599 {
		return ProbeResult{}
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	isHTMLContentType := strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml")

	// Handle 3xx redirects (e.g. Jupyter / -> /tree, Grafana / -> /login, SwarmUI / -> /Text2Image, Prometheus / -> /graph).
	if allowOneRedirect && resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loc := strings.TrimSpace(resp.Header.Get("Location"))
		if loc != "" {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			baseURL, _ := url.Parse("http://" + addr + "/")
			targetURL, err := baseURL.Parse(loc)
			if err == nil {
				if isSameLocalTarget(baseURL, targetURL) && targetURL.Scheme == "http" {
					// Follow exactly 1 same-host redirect hop to verify it lands on a real HTML page
					// and capture its real <title>.
					nextResp, err := doProbeRequest(ctx, client, targetURL.String(), addr)
					if err == nil {
						return evaluateResponse(ctx, client, addr, nextResp, includeAllHTTP, false)
					}
				} else if looksLikeAuthRedirect(targetURL) {
					return ProbeResult{IsHTTP: true, IsWebUI: true}
				}
			}
		}
		if includeAllHTTP {
			return ProbeResult{IsHTTP: true}
		}
		return ProbeResult{}
	}

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	trimmed := bytes.TrimSpace(body)

	// 2xx: Must serve real, non-empty HTML content to qualify as a website/web UI.
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		looksHTML := looksLikeHTMLDocument(trimmed, isHTMLContentType)
		if looksHTML {
			return ProbeResult{
				IsHTTP:    true,
				IsWebUI:   true,
				HTMLTitle: extractHTMLTitle(string(body)),
			}
		}
		if includeAllHTTP {
			return ProbeResult{IsHTTP: true}
		}
		return ProbeResult{}
	}

	// 401 Unauthorized: Accept ONLY browser Basic Auth prompts or HTML login pages;
	// reject JSON/empty API 401 responses (e.g. ZeroTier, internal IDE bridges, REST APIs).
	if resp.StatusCode == http.StatusUnauthorized {
		wwwAuth := strings.ToLower(strings.TrimSpace(resp.Header.Get("WWW-Authenticate")))
		if strings.HasPrefix(wwwAuth, "basic") || (isHTMLContentType && looksLikeHTMLDocument(trimmed, true)) {
			return ProbeResult{
				IsHTTP:    true,
				IsWebUI:   true,
				HTMLTitle: extractHTMLTitle(string(body)),
			}
		}
		if includeAllHTTP {
			return ProbeResult{IsHTTP: true}
		}
		return ProbeResult{}
	}

	// Reject 400, 403, 404, 405, 426, 5xx (APIs, DevTools Protocol, WebSocket-only bridges,
	// gRPC/HTTPS-only ports, worker RPC servers) unless IncludeAllHTTP is explicitly enabled.
	if includeAllHTTP {
		return ProbeResult{IsHTTP: true}
	}
	return ProbeResult{}
}

// looksLikeHTMLDocument verifies that a response body is genuine HTML rather than
// an empty response, JSON blob, or bare plain-text status string.
func looksLikeHTMLDocument(trimmed []byte, hasHTMLContentType bool) bool {
	if len(trimmed) == 0 {
		return false
	}
	// Reject JSON payloads even if mislabeled as text/html.
	if trimmed[0] == '{' || trimmed[0] == '[' {
		return false
	}

	lowerPrefix := trimmed
	if len(lowerPrefix) > 2048 {
		lowerPrefix = lowerPrefix[:2048]
	}
	sample := strings.ToLower(string(lowerPrefix))

	if hasHTMLContentType {
		// Must contain at least one HTML structural/markup tag.
		for _, marker := range []string{
			"<!doctype", "<html", "<head", "<body", "<title",
			"<div", "<main", "<app", "<script", "<link", "<meta",
			"<h1", "<h2", "<form", "<table", "<nav", "<section", "<p>", "<p ",
		} {
			if strings.Contains(sample, marker) {
				return true
			}
		}
		return false
	}

	// If Content-Type was omitted, only accept unmistakable HTML documents.
	return strings.HasPrefix(sample, "<!doctype html") || strings.HasPrefix(sample, "<html")
}

func isSameLocalTarget(base, target *url.URL) bool {
	if base == nil || target == nil {
		return false
	}
	if strings.EqualFold(base.Host, target.Host) {
		return true
	}
	bHost, bPort, _ := net.SplitHostPort(base.Host)
	tHost, tPort, err := net.SplitHostPort(target.Host)
	if err != nil {
		tHost = target.Host
		tPort = "80"
	}
	if bPort == "" {
		bPort = "80"
	}
	if bPort != tPort {
		return false
	}
	isLoop := func(h string) bool {
		h = strings.ToLower(strings.Trim(h, "[]"))
		return h == "localhost" || h == "127.0.0.1" || h == "::1" || h == bHost
	}
	return isLoop(tHost)
}

func looksLikeAuthRedirect(u *url.URL) bool {
	if u == nil {
		return false
	}
	lower := strings.ToLower(u.Path + "?" + u.RawQuery)
	for _, kw := range []string{"login", "signin", "sign-in", "oauth", "authorize", "sso", "auth"} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func extractHTMLTitle(body string) string {
	clean := htmlCommentRe.ReplaceAllString(body, "")
	m := titleRe.FindStringSubmatch(clean)
	if len(m) < 2 {
		return ""
	}
	t := html.UnescapeString(m[1])
	t = spaceCollapseRe.ReplaceAllString(t, " ")
	t = strings.TrimSpace(t)
	if len(t) > 120 {
		t = t[:120]
	}
	return t
}
