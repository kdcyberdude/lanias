package proxy

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kdcyberdude/lanias/internal/peer"
)

func TestReverseProxyMultiPageHeadersRedirectsAndCookies(t *testing.T) {
	var seenHost, seenXFH, seenOrigin, seenPath, seenQuery string

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHost = r.Host
		seenXFH = r.Header.Get("X-Forwarded-Host")
		seenOrigin = r.Header.Get("Origin")
		seenPath = r.URL.Path
		seenQuery = r.URL.RawQuery

		switch r.URL.Path {
		case "/login":
			// Redirect using localhost:<port> to verify Location rewriting
			http.SetCookie(w, &http.Cookie{
				Name:   "sid",
				Value:  "abc123",
				Domain: "localhost",
				Path:   "/",
			})
			w.Header().Set("Location", fmt.Sprintf("http://127.0.0.1:%s/dashboard?welcome=1", portOf(r.Host)))
			w.WriteHeader(http.StatusFound)
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			flusher, ok := w.(http.Flusher)
			if !ok {
				http.Error(w, "no flusher", 500)
				return
			}
			_, _ = w.Write([]byte("data: chunk1\n\n"))
			flusher.Flush()
			_, _ = w.Write([]byte("data: chunk2\n\n"))
			flusher.Flush()
		default:
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("ok:" + r.URL.Path))
		}
	}))
	defer upstream.Close()

	_, portStr, _ := net.SplitHostPort(upstream.Listener.Addr().String())
	targetPort, _ := strconv.Atoi(portStr)

	px := New()
	px.UpdatePlan(peer.ClusterPlan{
		Self: peer.NodeSnapshot{HostTag: "mac", IP: "192.168.1.10", ProxyPort: 80},
		Routes: map[string]peer.Route{
			"app.local": {
				Kind:       peer.RouteKindProxy,
				FQDN:       "app.local",
				Slug:       "app",
				TargetAddr: upstream.Listener.Addr().String(),
				TargetPort: targetPort,
			},
			"hub.local": {
				Kind: peer.RouteKindHub,
				FQDN: "hub.local",
				Slug: "hub",
			},
			"tb.local": {
				Kind: peer.RouteKindDisambiguate,
				FQDN: "tb.local",
				Slug: "tb",
				Choices: []peer.DisambigItem{
					{HostTag: "mac", URL: "http://tb-mac.local", FQDN: "tb-mac.local", Port: 6006, ProcessName: "tensorboard"},
					{HostTag: "srv", URL: "http://tb-srv.local", FQDN: "tb-srv.local", Port: 6006, ProcessName: "tensorboard"},
				},
			},
		},
		Directory: []peer.DirectoryEntry{
			{PrimaryFQDN: "app.local", PrimaryURL: "http://app.local", HostFQDN: "app-mac.local", HostTag: "mac", Port: targetPort, ProcessName: "node"},
		},
		Nodes: []peer.NodeSummary{
			{HostTag: "mac", IP: "192.168.1.10", ServiceCount: 1, IsLocal: true, IsHubLeader: true},
		},
	})

	proxySrv := httptest.NewServer(px)
	defer proxySrv.Close()

	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 1. Multi-page route + Host header rewrite + Origin rewrite + X-Forwarded-Host
	req, _ := http.NewRequest(http.MethodGet, proxySrv.URL+"/pages/metrics?range=7d", nil)
	req.Host = "app.local"
	req.Header.Set("Origin", "http://app.local")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("proxy request failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK || string(body) != "ok:/pages/metrics" {
		t.Fatalf("unexpected response: status=%d body=%q", resp.StatusCode, string(body))
	}
	wantHost := fmt.Sprintf("localhost:%d", targetPort)
	if seenHost != wantHost {
		t.Fatalf("upstream Host = %q, want %q", seenHost, wantHost)
	}
	if seenXFH != "app.local" {
		t.Fatalf("upstream X-Forwarded-Host = %q, want app.local", seenXFH)
	}
	if seenOrigin != "http://"+wantHost {
		t.Fatalf("upstream Origin = %q, want http://%s", seenOrigin, wantHost)
	}
	if seenPath != "/pages/metrics" || seenQuery != "range=7d" {
		t.Fatalf("path/query mismatch: %q ? %q", seenPath, seenQuery)
	}

	// 2. Redirect Location rewriting + Set-Cookie Domain stripping
	req2, _ := http.NewRequest(http.MethodGet, proxySrv.URL+"/login", nil)
	req2.Host = "app.local"
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatalf("redirect request failed: %v", err)
	}
	resp2.Body.Close()

	if resp2.StatusCode != http.StatusFound {
		t.Fatalf("status = %d, want 302", resp2.StatusCode)
	}
	if gotLoc := resp2.Header.Get("Location"); gotLoc != "http://app.local/dashboard?welcome=1" {
		t.Fatalf("Location = %q, want http://app.local/dashboard?welcome=1", gotLoc)
	}
	if sc := resp2.Header.Get("Set-Cookie"); strings.Contains(strings.ToLower(sc), "domain=localhost") {
		t.Fatalf("expected Domain=localhost stripped from Set-Cookie, got %q", sc)
	}

	// 3. SSE streaming
	req3, _ := http.NewRequest(http.MethodGet, proxySrv.URL+"/events", nil)
	req3.Host = "app.local"
	resp3, err := client.Do(req3)
	if err != nil {
		t.Fatalf("SSE request failed: %v", err)
	}
	sseBody, _ := io.ReadAll(resp3.Body)
	resp3.Body.Close()
	if !strings.Contains(string(sseBody), "data: chunk1") || !strings.Contains(string(sseBody), "data: chunk2") {
		t.Fatalf("unexpected SSE body: %q", string(sseBody))
	}

	// 4. Disambiguation page rendering
	req4, _ := http.NewRequest(http.MethodGet, proxySrv.URL+"/", nil)
	req4.Host = "tb.local"
	resp4, err := client.Do(req4)
	if err != nil {
		t.Fatalf("disambig request failed: %v", err)
	}
	disBody, _ := io.ReadAll(resp4.Body)
	resp4.Body.Close()
	if resp4.StatusCode != http.StatusOK || !strings.Contains(string(disBody), "http://tb-mac.local") || !strings.Contains(string(disBody), "http://tb-srv.local") {
		t.Fatalf("disambiguation page missing expected links: status=%d", resp4.StatusCode)
	}

	// 5. Hub UI and JSON API
	req5, _ := http.NewRequest(http.MethodGet, proxySrv.URL+"/", nil)
	req5.Host = "hub.local"
	resp5, err := client.Do(req5)
	if err != nil {
		t.Fatalf("hub request failed: %v", err)
	}
	hubBody, _ := io.ReadAll(resp5.Body)
	resp5.Body.Close()
	if resp5.StatusCode != http.StatusOK || !strings.Contains(string(hubBody), "lanias") || !strings.Contains(string(hubBody), "app.local") || !strings.Contains(string(hubBody), "btn-open") {
		t.Fatalf("hub UI missing expected content or Open button")
	}
}

func TestReverseProxyWebSocketUpgradePassthrough(t *testing.T) {
	// Raw HTTP/1.1 WebSocket upgrade echo backend (zero external dependencies).
	wsBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "expected websocket upgrade", http.StatusBadRequest)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "hijack unsupported", http.StatusInternalServerError)
			return
		}
		conn, bufrw, err := hj.Hijack()
		if err != nil {
			return
		}
		defer conn.Close()

		_, _ = bufrw.WriteString("HTTP/1.1 101 Switching Protocols\r\n" +
			"Upgrade: websocket\r\n" +
			"Connection: Upgrade\r\n" +
			"Sec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n")
		_ = bufrw.Flush()

		line, err := bufrw.ReadString('\n')
		if err != nil {
			return
		}
		_, _ = bufrw.WriteString("echo:" + line)
		_ = bufrw.Flush()
	}))
	defer wsBackend.Close()

	_, portStr, _ := net.SplitHostPort(wsBackend.Listener.Addr().String())
	targetPort, _ := strconv.Atoi(portStr)

	px := New()
	px.UpdatePlan(peer.ClusterPlan{
		Routes: map[string]peer.Route{
			"ws.local": {
				Kind:       peer.RouteKindProxy,
				FQDN:       "ws.local",
				TargetAddr: wsBackend.Listener.Addr().String(),
				TargetPort: targetPort,
			},
		},
	})
	proxySrv := httptest.NewServer(px)
	defer proxySrv.Close()

	conn, err := net.DialTimeout("tcp", proxySrv.Listener.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("dial proxy failed: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))

	rawReq := "GET /ws HTTP/1.1\r\n" +
		"Host: ws.local\r\n" +
		"Connection: Upgrade\r\n" +
		"Upgrade: websocket\r\n" +
		"Sec-WebSocket-Version: 13\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n"
	if _, err := conn.Write([]byte(rawReq)); err != nil {
		t.Fatalf("write upgrade request failed: %v", err)
	}

	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read status line failed: %v", err)
	}
	if !strings.Contains(statusLine, "101 Switching Protocols") {
		t.Fatalf("expected 101 Switching Protocols, got %q", statusLine)
	}
	// Consume response headers until empty line.
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read headers failed: %v", err)
		}
		if line == "\r\n" {
			break
		}
	}

	// Verify bidirectional tunneled payload after upgrade.
	if _, err := conn.Write([]byte("hello-ws\n")); err != nil {
		t.Fatalf("write tunneled data failed: %v", err)
	}
	reply, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read tunneled echo failed: %v", err)
	}
	if reply != "echo:hello-ws\n" {
		t.Fatalf("tunneled echo = %q, want %q", reply, "echo:hello-ws\n")
	}
}

func portOf(hostport string) string {
	_, p, err := net.SplitHostPort(hostport)
	if err != nil {
		return "80"
	}
	return p
}
