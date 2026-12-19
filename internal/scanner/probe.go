package scanner

import (
	"context"
	"errors"
	"html"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// ProbeResult is the result of a single HTTP GET / probe.
type ProbeResult struct {
	IsHTTP        bool
	HTMLTitle     string
	ConnectFailed bool
}

var htmlCommentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
var titleRe = regexp.MustCompile(`(?is)<title[^>]*>([^<]*)</title>`)
var spaceCollapseRe = regexp.MustCompile(`\s+`)

// ProbeHTTP executes a single fast HTTP GET / request against addr (host:port)
// with the given timeout (e.g., 450ms), confirming valid HTTP/1.x response and
// extracting the HTML <title> when Content-Type contains text/html.
func ProbeHTTP(ctx context.Context, addr string, timeout time.Duration) ProbeResult {
	if timeout <= 0 {
		timeout = 450 * time.Millisecond
	}

	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	dialer := &net.Dialer{Timeout: timeout}
	transport := &http.Transport{
		DialContext:         dialer.DialContext,
		DisableKeepAlives:   true,
		ResponseHeaderTimeout: timeout,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			// Strictly one HTTP request per (PID, Port) — never chase redirects.
			return http.ErrUseLastResponse
		},
	}

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, "http://"+addr+"/", nil)
	if err != nil {
		return ProbeResult{ConnectFailed: true}
	}
	req.Header.Set("User-Agent", "lanias-probe/1.0")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	// Use localhost:<port> as Host so strict dev servers (Vite/Next/Django) respond cleanly.
	if _, port, err := net.SplitHostPort(addr); err == nil {
		req.Host = "localhost:" + port
	}

	resp, err := client.Do(req)
	if err != nil {
		var opErr *net.OpError
		connectFailed := errors.As(err, &opErr) && opErr.Op == "dial"
		return ProbeResult{ConnectFailed: connectFailed}
	}
	defer resp.Body.Close()

	// Confirm valid HTTP/1.x (or HTTP/2) response.
	if resp.ProtoMajor < 1 || resp.StatusCode < 100 || resp.StatusCode > 599 {
		return ProbeResult{}
	}

	res := ProbeResult{IsHTTP: true}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml") {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		res.HTMLTitle = extractHTMLTitle(string(body))
	}
	return res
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
