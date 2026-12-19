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
