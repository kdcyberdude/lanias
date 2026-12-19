//go:build darwin

package mdns

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/kdcyberdude/lanias/internal/peer"
)

type managedProc struct {
	cmd  *exec.Cmd
	ip   string
	done chan struct{}
}

func startManagedProc(name string, args ...string) (*managedProc, error) {
	cmd := exec.Command(name, args...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	// Isolate child in its own process group so termination is clean.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	mp := &managedProc{
		cmd:  cmd,
		done: make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(mp.done)
	}()
	return mp, nil
}

func (m *managedProc) alive() bool {
	if m == nil {
		return false
	}
	select {
	case <-m.done:
		return false
	default:
		return true
	}
}

func (m *managedProc) stop() {
	if m == nil || m.cmd == nil || m.cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-m.cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-m.done:
		return
	case <-time.After(300 * time.Millisecond):
		_ = syscall.Kill(-m.cmd.Process.Pid, syscall.SIGKILL)
		<-m.done
	}
}

type darwinPublisher struct {
	mu        sync.Mutex
	proxyPort int
	procs     map[string]*managedProc // fqdn -> dns-sd -P process
	peerProc  *managedProc
	peerKey   string
	closed    bool

	browseCancel context.CancelFunc
	peersMu      sync.RWMutex
	peerMap      map[string]peer.Endpoint // instance -> endpoint
}

func newPlatformPublisher(proxyPort int) Publisher {
	ctx, cancel := context.WithCancel(context.Background())
	p := &darwinPublisher{
		proxyPort:    proxyPort,
		procs:        make(map[string]*managedProc),
		browseCancel: cancel,
		peerMap:      make(map[string]peer.Endpoint),
	}
	go p.browseLoop(ctx)
	return p
}

// Sync manages Apple Bonjour proxy registrations via:
//   dns-sd -P <slug> _http._tcp local <proxyPort> <slug>.local <LAN_IP>
func (p *darwinPublisher) Sync(hostnames []string, ip string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}

	desired := make(map[string]bool, len(hostnames))
	for _, h := range hostnames {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" {
			desired[h] = true
		}
	}

	// Stop removed, dead, or stale-IP registrations.
	for fqdn, mp := range p.procs {
		if !desired[fqdn] || mp.ip != ip || !mp.alive() {
			mp.stop()
			delete(p.procs, fqdn)
		}
	}

	if ip == "" || ip == "127.0.0.1" {
		return nil
	}

	// Start new registrations.
	for fqdn := range desired {
		if _, exists := p.procs[fqdn]; exists {
			continue
		}
		slugName := strings.TrimSuffix(fqdn, ".local")
		mp, err := startManagedProc(
			"dns-sd", "-P",
			slugName,
			"_http._tcp",
			"local",
			strconv.Itoa(p.proxyPort),
			fqdn,
			ip,
		)
		if err != nil {
			continue
		}
		mp.ip = ip
		p.procs[fqdn] = mp
	}
	return nil
}

func (p *darwinPublisher) AnnouncePeer(instanceName, hostTag, ip string, peerPort int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || ip == "" || peerPort <= 0 {
		return nil
	}

	key := fmt.Sprintf("%s|%s|%s|%d", instanceName, hostTag, ip, peerPort)
	if p.peerProc != nil && p.peerKey == key && p.peerProc.alive() {
		return nil
	}
	if p.peerProc != nil {
		p.peerProc.stop()
		p.peerProc = nil
	}

	mp, err := startManagedProc(
		"dns-sd", "-R",
		instanceName,
		"_lanias._tcp",
		"local",
		strconv.Itoa(peerPort),
		"host="+hostTag,
		"ip="+ip,
	)
	if err != nil {
		return err
	}
	mp.ip = ip
	p.peerProc = mp
	p.peerKey = key
	return nil
}

func (p *darwinPublisher) DiscoverPeers(ctx context.Context) ([]peer.Endpoint, error) {
	p.peersMu.RLock()
	defer p.peersMu.RUnlock()

	eps := make([]peer.Endpoint, 0, len(p.peerMap))
	for _, ep := range p.peerMap {
		eps = append(eps, ep)
	}
	return eps, nil
}

func (p *darwinPublisher) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	if p.browseCancel != nil {
		p.browseCancel()
	}
	procs := p.procs
	p.procs = nil
	peerProc := p.peerProc
	p.peerProc = nil
	p.mu.Unlock()

	for _, mp := range procs {
		mp.stop()
	}
	if peerProc != nil {
		peerProc.stop()
	}
	return nil
}

// browseLoop runs `dns-sd -B _lanias._tcp local` continuously to track peers joining/leaving.
func (p *darwinPublisher) browseLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		p.runBrowseOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (p *darwinPublisher) runBrowseOnce(ctx context.Context) {
	cmd := exec.CommandContext(ctx, "dns-sd", "-B", "_lanias._tcp", "local")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		return
	}
	defer func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		_ = cmd.Wait()
	}()

	sc := bufio.NewScanner(stdout)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		// Format: Timestamp A/R Flags if Domain Service Type Instance Name
		// e.g. 16:30:01.123  Add        2   6 local.   _lanias._tcp.   lanias-srv
		fields := strings.Fields(line)
		if len(fields) < 7 {
			continue
		}
		action := fields[1]
		if action != "Add" && action != "Rmv" {
			continue
		}
		instance := strings.Join(fields[6:], " ")
		if action == "Rmv" {
			p.peersMu.Lock()
			delete(p.peerMap, instance)
			p.peersMu.Unlock()
			continue
		}
		go p.resolveDarwinPeer(ctx, instance)
	}
}

var (
	darwinReachedRe = regexp.MustCompile(`can be reached at\s+([^\s:]+):(\d+)`)
	darwinIPTxtRe   = regexp.MustCompile(`\bip=([0-9]+\.[0-9]+\.[0-9]+\.[0-9]+)`)
)

func (p *darwinPublisher) resolveDarwinPeer(ctx context.Context, instance string) {
	lookupCtx, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
	defer cancel()

	cmd := exec.CommandContext(lookupCtx, "dns-sd", "-L", instance, "_lanias._tcp", "local")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		return
	}
	defer func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		_ = cmd.Wait()
	}()

	var host string
	port := 7319
	var ip string

	sc := bufio.NewScanner(stdout)
	for sc.Scan() {
		line := sc.Text()
		if m := darwinReachedRe.FindStringSubmatch(line); len(m) == 3 {
			host = strings.TrimSuffix(m[1], ".")
			if parsedPort, err := strconv.Atoi(m[2]); err == nil && parsedPort > 0 {
				port = parsedPort
			}
		}
		if m := darwinIPTxtRe.FindStringSubmatch(line); len(m) == 2 {
			ip = m[1]
			break
		}
		if host != "" && strings.Contains(line, "host=") {
			break
		}
	}

	if ip == "" && host != "" {
		if addrs, err := net.DefaultResolver.LookupIP(lookupCtx, "ip4", host); err == nil && len(addrs) > 0 {
			ip = addrs[0].String()
		}
	}
	if ip == "" {
		return
	}

	p.peersMu.Lock()
	p.peerMap[instance] = peer.Endpoint{IP: ip, Port: port}
	p.peersMu.Unlock()
}
