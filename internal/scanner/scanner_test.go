package scanner

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestBlocklistAndOneShotProbeCache(t *testing.T) {
	var probeCalls atomic.Int32
	currentListeners := []RawListener{
		{PID: 100, Port: 22, BindIP: "0.0.0.0", ProcessName: "sshd"},
		{PID: 101, Port: 5432, BindIP: "127.0.0.1", ProcessName: "postgres"},
		{PID: 102, Port: 5000, BindIP: "0.0.0.0", ProcessName: "ControlCenter"},
		{PID: 103, Port: 7000, BindIP: "0.0.0.0", ProcessName: "rapportd"},
		{PID: 200, Port: 5000, BindIP: "127.0.0.1", ProcessName: "python3", Cmdline: "flask run"},
		{PID: 201, Port: 6006, BindIP: "127.0.0.1", ProcessName: "tensorboard"},
		{PID: 202, Port: 9999, BindIP: "127.0.0.1", ProcessName: "custom-rpc"},
	}

	sc := New(Options{
		ProbeTimeout: 200 * time.Millisecond,
		ListFunc: func(ctx context.Context) ([]RawListener, error) {
			return currentListeners, nil
		},
		ProbeFunc: func(ctx context.Context, addr string, timeout time.Duration) ProbeResult {
			probeCalls.Add(1)
			if addr == "127.0.0.1:9999" {
				return ProbeResult{IsHTTP: false}
			}
			return ProbeResult{IsHTTP: true, HTMLTitle: "Mock App"}
		},
	})

	ctx := context.Background()

	// Tick 1: should probe only the 3 non-blocked listeners (5000 flask, 6006 tb, 9999 rpc).
	svcs, err := sc.Scan(ctx)
	if err != nil {
		t.Fatalf("Scan #1 failed: %v", err)
	}
	if len(svcs) != 2 {
		t.Fatalf("Scan #1 returned %d services, want 2 (flask on 5000 and tb on 6006)", len(svcs))
	}
	if got := probeCalls.Load(); got != 3 {
		t.Fatalf("Scan #1 probe calls = %d, want 3", got)
	}

	// Tick 2 & Tick 3: zero additional probes (no log spam!).
	for i := 2; i <= 3; i++ {
		svcs, err = sc.Scan(ctx)
		if err != nil {
			t.Fatalf("Scan #%d failed: %v", i, err)
		}
		if len(svcs) != 2 {
			t.Fatalf("Scan #%d returned %d services, want 2", i, len(svcs))
		}
		if got := probeCalls.Load(); got != 3 {
			t.Fatalf("Scan #%d caused extra HTTP probes! total=%d, want 3", i, got)
		}
	}

	// Remove PID 201 (6006), then scan -> evicted from cache.
	currentListeners = []RawListener{
		{PID: 200, Port: 5000, BindIP: "127.0.0.1", ProcessName: "python3"},
	}
	svcs, err = sc.Scan(ctx)
	if err != nil {
		t.Fatalf("Scan #4 failed: %v", err)
	}
	if len(svcs) != 1 {
		t.Fatalf("Scan #4 returned %d services, want 1", len(svcs))
	}

	// Re-add port 6006 with new PID 301 -> should probe once.
	currentListeners = append(currentListeners, RawListener{
		PID: 301, Port: 6006, BindIP: "127.0.0.1", ProcessName: "tensorboard",
	})
	svcs, err = sc.Scan(ctx)
	if err != nil {
		t.Fatalf("Scan #5 failed: %v", err)
	}
	if len(svcs) != 2 {
		t.Fatalf("Scan #5 returned %d services, want 2", len(svcs))
	}
	if got := probeCalls.Load(); got != 4 {
		t.Fatalf("Scan #5 probe calls = %d, want 4", got)
	}
}

func TestProbeHTTPRealServerAndNonHTTP(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>  TensorBoard &amp; Metrics </title></head><body>hi</body></html>`))
	}))
	defer srv.Close()

	_, portStr, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)

	res := ProbeHTTP(context.Background(), net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 450*time.Millisecond)
	if !res.IsHTTP {
		t.Fatalf("expected IsHTTP=true for httptest server")
	}
	if res.HTMLTitle != "TensorBoard & Metrics" {
		t.Fatalf("HTMLTitle = %q, want %q", res.HTMLTitle, "TensorBoard & Metrics")
	}
	if hits.Load() != 1 {
		t.Fatalf("expected exactly 1 HTTP request, got %d", hits.Load())
	}

	// Verify HTML comments mentioning <title> do not pollute extracted title.
	commentHTML := `<!-- avoid duplicate <title> tags. --><title data-sm>OpenCode</title>`
	if got := extractHTMLTitle(commentHTML); got != "OpenCode" {
		t.Fatalf("extractHTMLTitle with comment = %q, want %q", got, "OpenCode")
	}

	// Non-HTTP raw TCP server sending non-HTTP bytes should be rejected cleanly.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Write([]byte("SSH-2.0-OpenSSH_9.0\r\n"))
	}()

	nonHTTP := ProbeHTTP(context.Background(), ln.Addr().String(), 450*time.Millisecond)
	if nonHTTP.IsHTTP {
		t.Fatalf("expected IsHTTP=false for raw SSH banner socket")
	}
}

func TestProbeHTTPWebInterfaceFiltering(t *testing.T) {
	tests := []struct {
		name      string
		handler   http.HandlerFunc
		wantOK    bool
		wantTitle string
	}{
		{
			name: "real HTML website 200 OK",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte(`<!doctype html><html><head><title>Mental Map</title></head><body><div id="app"></div></body></html>`))
			},
			wantOK:    true,
			wantTitle: "Mental Map",
		},
		{
			name: "web app redirecting / to /Text2Image",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/" {
					http.Redirect(w, r, "/Text2Image", http.StatusFound)
					return
				}
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte(`<html><head><title>SwarmUI</title></head><body>ok</body></html>`))
			},
			wantOK:    true,
			wantTitle: "SwarmUI",
		},
		{
			name: "HTTP Basic Auth web dashboard",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("WWW-Authenticate", `Basic realm="Dashboard"`)
				w.WriteHeader(http.StatusUnauthorized)
			},
			wantOK: true,
		},
		{
			name: "JSON 404 API rejected",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"detail":"Not Found"}`))
			},
			wantOK: false,
		},
		{
			name: "empty 404 text/html (Chrome DevTools) rejected",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(http.StatusNotFound)
			},
			wantOK: false,
		},
		{
			name: "JSON 401 API (ZeroTier / IDE bridge) rejected",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			},
			wantOK: false,
		},
		{
			name: "JSON 200 REST API rejected",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"status":"ok"}`))
			},
			wantOK: false,
		},
		{
			name: "plain text 200 metrics/status rejected",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/plain")
				_, _ = w.Write([]byte("Ollama is running"))
			},
			wantOK: false,
		},
		{
			name: "400 Bad Request HTTPS-only port rejected",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "Client sent an HTTP request to an HTTPS server.", http.StatusBadRequest)
			},
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()

			res := ProbeHTTP(context.Background(), srv.Listener.Addr().String(), 450*time.Millisecond)
			if res.IsHTTP != tc.wantOK {
				t.Fatalf("ProbeHTTP().IsHTTP = %v, want %v", res.IsHTTP, tc.wantOK)
			}
			if tc.wantTitle != "" && res.HTMLTitle != tc.wantTitle {
				t.Fatalf("ProbeHTTP().HTMLTitle = %q, want %q", res.HTMLTitle, tc.wantTitle)
			}
		})
	}
}

func TestBlocklistDesktopAndSidecarProcesses(t *testing.T) {
	sc := New(Options{})
	blocked := []RawListener{
		{PID: 1, Port: 9222, ProcessName: "Brave Browser", Cmdline: "/Applications/Brave Browser.app/Contents/MacOS/Brave Browser"},
		{PID: 2, Port: 34291, ProcessName: "chrome-headless", Cmdline: "chrome-headless --remote-debugging-port=34291"},
		{PID: 3, Port: 63146, ProcessName: "language_server", Cmdline: "/Applications/Antigravity.app/Contents/Resources/bin/language_server"},
		{PID: 4, Port: 42887, ProcessName: "node", CWD: "/home/kd/.gemini/antigravity/builtin/plugins/swarm/sidecars/swarm_board"},
		{PID: 5, Port: 9993, ProcessName: "zerotier-one"},
		{PID: 6, Port: 20241, ProcessName: "cloudflared"},
		{PID: 7, Port: 8000, ProcessName: "UnrealEditor"},
	}
	for _, l := range blocked {
		if !sc.IsIgnored(l) {
			t.Errorf("expected listener %+v to be ignored", l)
		}
	}

	allowed := []RawListener{
		{PID: 10, Port: 8080, ProcessName: "node", Cmdline: "node server.mjs", CWD: "/Users/kd/Desktop/proj/mentalmap"},
		{PID: 11, Port: 49374, ProcessName: "opencode", Cmdline: "/Users/kd/.opencode/bin/opencode serve", CWD: "/Users/kd"},
		{PID: 12, Port: 7801, ProcessName: "SwarmUI", CWD: "/alex/luxe/SwarmUI"},
	}
	for _, l := range allowed {
		if sc.IsIgnored(l) {
			t.Errorf("expected real web app listener %+v NOT to be ignored", l)
		}
	}
}
