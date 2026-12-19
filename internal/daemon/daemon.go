package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/kdcyberdude/lanias/internal/config"
	"github.com/kdcyberdude/lanias/internal/mdns"
	"github.com/kdcyberdude/lanias/internal/peer"
	"github.com/kdcyberdude/lanias/internal/proxy"
	"github.com/kdcyberdude/lanias/internal/scanner"
	"github.com/kdcyberdude/lanias/internal/slug"
)

// Daemon coordinates port scanning, slug assignment, peer discovery/sync,
// mDNS publication, and the local reverse proxy on port 80.
type Daemon struct {
	cfg       config.Config
	version   string
	hostname  string
	hostTag   string
	scanner   *scanner.Scanner
	syncer    *peer.Syncer
	publisher mdns.Publisher
	proxySrv  *proxy.Server
	logger    *log.Logger
}

// New constructs a Daemon from the given configuration.
func New(cfg config.Config, version string, logger *log.Logger) *Daemon {
	if logger == nil {
		logger = log.New(os.Stdout, "[lanias] ", log.LstdFlags)
	}

	hostname, _ := os.Hostname()
	hostTag := cfg.HostTag
	if hostTag == "" {
		hostTag = slug.HostTag(hostname)
	} else {
		hostTag = slug.Normalize(hostTag)
	}

	ignorePorts := append([]int(nil), cfg.IgnorePorts...)
	ignorePorts = append(ignorePorts, cfg.ProxyPort, cfg.PeerPort)

	sc := scanner.New(scanner.Options{
		ProbeTimeout:    time.Duration(cfg.ProbeTimeoutMs) * time.Millisecond,
		IgnorePorts:     ignorePorts,
		IgnoreProcesses: cfg.IgnoreProcesses,
		IncludeAllHTTP:  cfg.IncludeAllHTTP,
	})

	return &Daemon{
		cfg:       cfg,
		version:   version,
		hostname:  hostname,
		hostTag:   hostTag,
		scanner:   sc,
		syncer:    peer.NewSyncer(cfg.StaticPeers, cfg.PeerPort),
		publisher: mdns.NewPublisher(cfg.ProxyPort),
		proxySrv:  proxy.New(),
		logger:    logger,
	}
}

// Run starts the HTTP proxy (:80), peer control API (:7319), and discovery loop,
// blocking until ctx is cancelled, then gracefully cleaning up all resources.
func (d *Daemon) Run(ctx context.Context) error {
	defer func() {
		if err := d.publisher.Close(); err != nil {
			d.logger.Printf("mDNS cleanup warning: %v", err)
		}
	}()

	peerAddr := fmt.Sprintf("0.0.0.0:%d", d.cfg.PeerPort)
	peerLn, err := net.Listen("tcp", peerAddr)
	if err != nil {
		return fmt.Errorf("failed to bind peer API on %s: %w", peerAddr, err)
	}
	peerHTTP := &http.Server{
		Handler:           d.syncer.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	proxyAddr := fmt.Sprintf("0.0.0.0:%d", d.cfg.ProxyPort)
	proxyLn, err := net.Listen("tcp", proxyAddr)
	if err != nil {
		_ = peerLn.Close()
		return fmt.Errorf("failed to bind HTTP reverse proxy on %s (root/sudo required for port 80): %w", proxyAddr, err)
	}
	proxyHTTP := &http.Server{
		Handler:           d.proxySrv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 2)
	go func() {
		if err := peerHTTP.Serve(peerLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("peer API server error: %w", err)
		}
	}()
	go func() {
		if err := proxyHTTP.Serve(proxyLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("proxy server error: %w", err)
		}
	}()

	d.logger.Printf("started (version=%s host=%s tag=%s proxy=:%d peer=:%d)",
		d.version, d.hostname, d.hostTag, d.cfg.ProxyPort, d.cfg.PeerPort)

	// Run initial tick immediately so services and hub.local appear right away.
	d.tick(ctx)

	pollEvery := time.Duration(d.cfg.PollIntervalMs) * time.Millisecond
	if pollEvery < 500*time.Millisecond {
		pollEvery = 2500 * time.Millisecond
	}
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()

	var runErr error
	for {
		select {
		case <-ctx.Done():
			d.logger.Printf("shutting down...")
			goto shutdown
		case err := <-errCh:
			runErr = err
			goto shutdown
		case <-ticker.C:
			d.tick(ctx)
		}
	}

shutdown:
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = proxyHTTP.Shutdown(shutdownCtx)
	_ = peerHTTP.Shutdown(shutdownCtx)
	return runErr
}

func (d *Daemon) tick(ctx context.Context) {
	ip, err := mdns.PrimaryLANIPv4(d.cfg.Interface)
	if err != nil || ip == "" {
		ip = "127.0.0.1"
	}

	// 1. Scan local listening HTTP services (one-shot probe per new PID+Port).
	discovered, err := d.scanner.Scan(ctx)
	if err != nil {
		d.logger.Printf("scan warning: %v", err)
	}

	inputs := make([]peer.LocalServiceInput, 0, len(discovered))
	for _, svc := range discovered {
		inputs = append(inputs, peer.LocalServiceInput{
			PID:         svc.PID,
			Port:        svc.Port,
			TargetAddr:  svc.TargetAddr,
			ProcessName: svc.ProcessName,
			Cmdline:     svc.Cmdline,
			CWD:         svc.CWD,
			HTMLTitle:   svc.HTMLTitle,
			FirstSeen:   svc.FirstSeen,
		})
	}
	localRecords := peer.AssignLocalSlugs(d.hostTag, inputs, d.cfg.PortAliases)

	selfSnap := peer.NodeSnapshot{
		HostTag:   d.hostTag,
		Hostname:  d.hostname,
		IP:        ip,
		PeerPort:  d.cfg.PeerPort,
		ProxyPort: d.cfg.ProxyPort,
		Version:   d.version,
		Services:  localRecords,
	}
	d.syncer.UpdateSelf(selfSnap)

	// 2. Announce _lanias._tcp and discover peers on the LAN.
	instanceName := fmt.Sprintf("lanias-%s-%s", d.hostTag, strings.ReplaceAll(ip, ".", "-"))
	_ = d.publisher.AnnouncePeer(instanceName, d.hostTag, ip, d.cfg.PeerPort)

	if eps, err := d.publisher.DiscoverPeers(ctx); err == nil {
		d.syncer.SetDiscoveredEndpoints(eps)
	}

	// 3. Poll peers and compute deterministic ClusterPlan (hub leader + collisions).
	peerSnaps := d.syncer.PollPeers(ctx)
	plan := peer.ResolveCluster(selfSnap, peerSnaps)

	// 4. Update proxy routes, control status API, and mDNS records.
	d.proxySrv.UpdatePlan(plan)
	d.syncer.UpdatePlan(plan)
	if err := d.publisher.Sync(plan.PublishHostnames, ip); err != nil {
		d.logger.Printf("mDNS sync warning: %v", err)
	}
}
