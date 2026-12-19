package peer

import (
	"context"
	"net"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestSameMachineLogdirCollisionAndFallback(t *testing.T) {
	// Scenario A: Two TensorBoards on srv with distinct --logdir paths
	recs := AssignLocalSlugs("srv", []LocalServiceInput{
		{PID: 10, Port: 6006, TargetAddr: "127.0.0.1:6006", ProcessName: "tensorboard", Cmdline: "tensorboard --logdir /runs/run1"},
		{PID: 11, Port: 6007, TargetAddr: "127.0.0.1:6007", ProcessName: "tensorboard", Cmdline: "tensorboard --logdir /runs/akshar"},
	}, nil)

	if len(recs) != 2 {
		t.Fatalf("got %d records, want 2", len(recs))
	}
	if recs[0].EffectiveSlug != "tb-run1" || recs[0].HostAlias != "tb-run1-srv" {
		t.Fatalf("rec[0] = %+v, want EffectiveSlug=tb-run1 HostAlias=tb-run1-srv", recs[0])
	}
	if recs[1].EffectiveSlug != "tb-akshar" || recs[1].HostAlias != "tb-akshar-srv" {
		t.Fatalf("rec[1] = %+v, want EffectiveSlug=tb-akshar HostAlias=tb-akshar-srv", recs[1])
	}

	self := NodeSnapshot{HostTag: "srv", Hostname: "ubuntu-server", IP: "192.168.1.20", ProxyPort: 80, Services: recs}
	plan := ResolveCluster(self, nil)

	// Expect tb-run1.local and tb-akshar.local direct proxy routes, plus tb.local disambiguation!
	if r, ok := plan.Routes["tb-run1.local"]; !ok || r.Kind != RouteKindProxy || r.TargetPort != 6006 {
		t.Fatalf("expected direct proxy route for tb-run1.local, got %+v (ok=%v)", r, ok)
	}
	if r, ok := plan.Routes["tb-akshar.local"]; !ok || r.Kind != RouteKindProxy || r.TargetPort != 6007 {
		t.Fatalf("expected direct proxy route for tb-akshar.local, got %+v (ok=%v)", r, ok)
	}
	if r, ok := plan.Routes["tb.local"]; !ok || r.Kind != RouteKindDisambiguate || len(r.Choices) != 2 {
		t.Fatalf("expected disambiguation route for tb.local with 2 choices, got %+v", r)
	}

	// Scenario B: Two TensorBoards with NO distinguishing logdir/cwd -> fallback tb1-srv.local, tb2-srv.local
	anon := AssignLocalSlugs("srv", []LocalServiceInput{
		{PID: 20, Port: 6006, TargetAddr: "127.0.0.1:6006", ProcessName: "tensorboard", Cmdline: "tensorboard --port 6006"},
		{PID: 21, Port: 6007, TargetAddr: "127.0.0.1:6007", ProcessName: "tensorboard", Cmdline: "tensorboard --port 6007"},
	}, nil)
	if anon[0].HostAlias != "tb1-srv" || anon[1].HostAlias != "tb2-srv" {
		t.Fatalf("expected fallback host aliases tb1-srv and tb2-srv, got %q and %q", anon[0].HostAlias, anon[1].HostAlias)
	}
}

func TestCrossMachineCollisionAndHubLeader(t *testing.T) {
	macServices := AssignLocalSlugs("mac", []LocalServiceInput{
		{PID: 100, Port: 6006, TargetAddr: "127.0.0.1:6006", ProcessName: "tensorboard", Cmdline: "tensorboard --logdir ./a"},
		{PID: 101, Port: 3000, TargetAddr: "127.0.0.1:3000", ProcessName: "node", PackageName: "my-portal-app"},
	}, nil)
	srvServices := AssignLocalSlugs("srv", []LocalServiceInput{
		{PID: 200, Port: 6006, TargetAddr: "127.0.0.1:6006", ProcessName: "tensorboard", Cmdline: "tensorboard --logdir ./b"},
		{PID: 201, Port: 8888, TargetAddr: "127.0.0.1:8888", ProcessName: "python3", Cmdline: "jupyter-lab"},
	}, nil)

	macNode := NodeSnapshot{HostTag: "mac", Hostname: "MacBook-Pro", IP: "192.168.1.10", ProxyPort: 80, Services: macServices}
	srvNode := NodeSnapshot{HostTag: "srv", Hostname: "linux-srv", IP: "192.168.1.20", ProxyPort: 80, Services: srvServices}

	macPlan := ResolveCluster(macNode, []NodeSnapshot{srvNode})
	srvPlan := ResolveCluster(srvNode, []NodeSnapshot{macNode})

	// 1. Lowest IP (mac: 192.168.1.10) must be hub leader; srv must NOT publish hub.local.
	if !macPlan.IsHubLeader {
		t.Fatalf("expected mac (192.168.1.10) to be hub leader")
	}
	if srvPlan.IsHubLeader {
		t.Fatalf("expected srv (192.168.1.20) NOT to be hub leader")
	}
	assertContains(t, macPlan.PublishHostnames, "hub.local")
	assertNotContains(t, srvPlan.PublishHostnames, "hub.local")

	// 2. Unique services across LAN get bare <slug>.local on their owner.
	assertContains(t, macPlan.PublishHostnames, "portal.local")
	assertContains(t, macPlan.PublishHostnames, "portal-mac.local")
	assertNotContains(t, srvPlan.PublishHostnames, "portal.local")

	assertContains(t, srvPlan.PublishHostnames, "jup.local")
	assertContains(t, srvPlan.PublishHostnames, "jup-srv.local")
	assertNotContains(t, macPlan.PublishHostnames, "jup.local")

	// 3. Colliding service "tb" across mac & srv:
	//    - Both keep direct host-qualified tb-mac.local and tb-srv.local.
	//    - ONLY lowest IP (mac) publishes bare tb.local, mapped to RouteKindDisambiguate!
	assertContains(t, macPlan.PublishHostnames, "tb-mac.local")
	assertContains(t, macPlan.PublishHostnames, "tb.local")
	assertContains(t, srvPlan.PublishHostnames, "tb-srv.local")
	assertNotContains(t, srvPlan.PublishHostnames, "tb.local")

	tbRoute, ok := macPlan.Routes["tb.local"]
	if !ok || tbRoute.Kind != RouteKindDisambiguate {
		t.Fatalf("expected mac tb.local route to be disambiguate, got %+v", tbRoute)
	}
	if len(tbRoute.Choices) != 2 {
		t.Fatalf("expected 2 disambiguation choices for tb.local, got %d", len(tbRoute.Choices))
	}
	if tbRoute.Choices[0].URL != "http://tb-mac.local" || tbRoute.Choices[1].URL != "http://tb-srv.local" {
		t.Fatalf("unexpected disambiguation choices: %+v", tbRoute.Choices)
	}

	// 4. Strict two-label .local hostname rule on every single published name.
	for _, fqdn := range append(macPlan.PublishHostnames, srvPlan.PublishHostnames...) {
		if !IsValidTwoLabelLocal(fqdn) || strings.Count(fqdn, ".") != 1 {
			t.Fatalf("invalid multi-label or malformed .local hostname published: %q", fqdn)
		}
	}

	// 5. Unified directory contains all 4 services on both nodes.
	if len(macPlan.Directory) != 4 || len(srvPlan.Directory) != 4 {
		t.Fatalf("expected 4 directory entries on both nodes, got mac=%d srv=%d", len(macPlan.Directory), len(srvPlan.Directory))
	}
}

func TestSyncerPeerPolling(t *testing.T) {
	remoteSyncer := NewSyncer(nil, 7319)
	remoteSyncer.UpdateSelf(NodeSnapshot{
		HostTag:  "gpu",
		Hostname: "linux-gpu",
		IP:       "127.0.0.1",
		Services: []ServiceRecord{{Port: 6006, BaseSlug: "tb", EffectiveSlug: "tb", HostAlias: "tb-gpu", TargetAddr: "127.0.0.1:6006"}},
	})
	ts := httptest.NewServer(remoteSyncer.Handler())
	defer ts.Close()

	host, portStr, _ := net.SplitHostPort(ts.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)

	localSyncer := NewSyncer(nil, 7319)
	localSyncer.UpdateSelf(NodeSnapshot{HostTag: "mac", IP: "192.168.1.10"})
	localSyncer.SetDiscoveredEndpoints([]Endpoint{{IP: host, Port: port}})

	peers := localSyncer.PollPeers(context.Background())
	if len(peers) != 1 {
		t.Fatalf("expected 1 polled peer, got %d", len(peers))
	}
	if peers[0].HostTag != "gpu" || len(peers[0].Services) != 1 {
		t.Fatalf("unexpected peer snapshot: %+v", peers[0])
	}
	// Local-only TargetAddr must be stripped over the wire.
	if peers[0].Services[0].TargetAddr != "" {
		t.Fatalf("expected remote TargetAddr to be stripped, got %q", peers[0].Services[0].TargetAddr)
	}
}

func TestAutoGroupedEphemeralPoolCategory(t *testing.T) {
	// 4 anonymous replicas on the same machine (e.g. parallel RL/eval environments)
	// plus 1 regular app and 2 logdir-differentiated TensorBoards.
	recs := AssignLocalSlugs("kd", []LocalServiceInput{
		{PID: 1, Port: 8877, TargetAddr: "127.0.0.1:8877", ProcessName: "python3", CWD: "/proj/task_atlas"},
		{PID: 2, Port: 6006, TargetAddr: "127.0.0.1:6006", ProcessName: "tensorboard", Cmdline: "tensorboard --logdir /runs/run1"},
		{PID: 3, Port: 6007, TargetAddr: "127.0.0.1:6007", ProcessName: "tensorboard", Cmdline: "tensorboard --logdir /runs/akshar"},
		{PID: 10, Port: 35189, TargetAddr: "127.0.0.1:35189", ProcessName: "python", CWD: "/proj/hard250"},
		{PID: 11, Port: 35845, TargetAddr: "127.0.0.1:35845", ProcessName: "python", CWD: "/proj/hard250"},
		{PID: 12, Port: 36533, TargetAddr: "127.0.0.1:36533", ProcessName: "python", CWD: "/proj/hard250"},
		{PID: 13, Port: 36679, TargetAddr: "127.0.0.1:36679", ProcessName: "python", CWD: "/proj/hard250"},
	}, nil)

	plan := ResolveCluster(NodeSnapshot{HostTag: "kd", IP: "192.168.1.68", ProxyPort: 80, Services: recs}, nil)

	poolCount := 0
	appCount := 0
	for _, entry := range plan.Directory {
		if entry.BaseSlug == "hard250" {
			if entry.Category != "pool" || entry.GroupKey != "hard250@kd" {
				t.Fatalf("expected hard250 replica to be category=pool group=hard250@kd, got %+v", entry)
			}
			poolCount++
		} else {
			if entry.Category != "app" {
				t.Fatalf("expected primary service %q to be category=app, got %q", entry.PrimaryFQDN, entry.Category)
			}
			appCount++
		}
	}
	if poolCount != 4 || appCount != 3 {
		t.Fatalf("expected 4 pool entries and 3 app entries, got pool=%d app=%d", poolCount, appCount)
	}
}

func assertContains(t *testing.T, list []string, want string) {
	t.Helper()
	for _, s := range list {
		if s == want {
			return
		}
	}
	t.Fatalf("expected %v to contain %q", list, want)
}

func assertNotContains(t *testing.T, list []string, forbidden string) {
	t.Helper()
	for _, s := range list {
		if s == forbidden {
			t.Fatalf("expected %v NOT to contain %q", list, forbidden)
		}
	}
}
