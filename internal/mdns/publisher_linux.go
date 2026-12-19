//go:build linux

package mdns

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os/exec"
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

type linuxAvahiPublisher struct {
	mu           sync.Mutex
	proxyPort    int
	procs        map[string]*managedProc
	peerProc     *managedProc
	peerKey      string
	hasBrowse    bool
	fallbackPeer *FallbackPublisher
	closed       bool
}

func newPlatformPublisher(proxyPort int) Publisher {
	if _, err := exec.LookPath("avahi-publish"); err != nil {
		return NewFallbackPublisher(proxyPort)
	}
	_, browseErr := exec.LookPath("avahi-browse")
	pub := &linuxAvahiPublisher{
		proxyPort: proxyPort,
		procs:     make(map[string]*managedProc),
		hasBrowse: browseErr == nil,
	}
	if !pub.hasBrowse {
		pub.fallbackPeer = NewFallbackPublisher(proxyPort)
	}
	return pub
}

// Sync publishes each two-label .local hostname via `avahi-publish -a -R <slug>.local <LAN_IP>`.
func (p *linuxAvahiPublisher) Sync(hostnames []string, ip string) error {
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

	for fqdn, mp := range p.procs {
		if !desired[fqdn] || mp.ip != ip || !mp.alive() {
			mp.stop()
			delete(p.procs, fqdn)
		}
	}

	if ip == "" || ip == "127.0.0.1" {
		return nil
	}

	for fqdn := range desired {
		if _, exists := p.procs[fqdn]; exists {
			continue
		}
		mp, err := startManagedProc("avahi-publish", "-a", "-R", fqdn, ip)
		if err != nil {
			continue
		}
		mp.ip = ip
		p.procs[fqdn] = mp
	}
	return nil
}

func (p *linuxAvahiPublisher) AnnouncePeer(instanceName, hostTag, ip string, peerPort int) error {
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
		"avahi-publish", "-s",
		instanceName,
		"_lanias._tcp",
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

func (p *linuxAvahiPublisher) DiscoverPeers(ctx context.Context) ([]peer.Endpoint, error) {
	if !p.hasBrowse {
		if p.fallbackPeer != nil {
			return p.fallbackPeer.DiscoverPeers(ctx)
		}
		return nil, nil
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	out, err := exec.CommandContext(cmdCtx, "avahi-browse", "-rtpk", "_lanias._tcp").Output()
	if err != nil && len(out) == 0 {
		return nil, nil
	}

	return parseAvahiBrowseOutput(out), nil
}

func parseAvahiBrowseOutput(out []byte) []peer.Endpoint {
	seen := make(map[string]peer.Endpoint)
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		// Resolved parsable line format:
		// =;eth0;IPv4;lanias-mac;_lanias._tcp;local;mac.local;192.168.1.10;7319;"host=mac" "ip=192.168.1.10"
		if !strings.HasPrefix(line, "=;") {
			continue
		}
		parts := strings.Split(line, ";")
		if len(parts) < 9 {
			continue
		}
		ip := strings.TrimSpace(parts[7])
		port, err := strconv.Atoi(strings.TrimSpace(parts[8]))
		if err != nil || port <= 0 {
			port = 7319
		}
		if parsed := net.ParseIP(ip); parsed == nil || parsed.To4() == nil {
			// Try extracting IPv4 from TXT record field if resolved address was IPv6.
			if len(parts) >= 10 {
				if idx := strings.Index(parts[9], "ip="); idx >= 0 {
					rest := parts[9][idx+3:]
					rest = strings.TrimLeft(rest, `"`)
					for i := 0; i < len(rest); i++ {
						if rest[i] == '"' || rest[i] == ' ' {
							rest = rest[:i]
							break
						}
					}
					if p4 := net.ParseIP(rest); p4 != nil && p4.To4() != nil {
						ip = p4.To4().String()
					}
				}
			}
		}
		if p4 := net.ParseIP(ip); p4 != nil && p4.To4() != nil {
			ip = p4.To4().String()
			seen[ip] = peer.Endpoint{IP: ip, Port: port}
		}
	}

	eps := make([]peer.Endpoint, 0, len(seen))
	for _, ep := range seen {
		eps = append(eps, ep)
	}
	return eps
}

func (p *linuxAvahiPublisher) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	procs := p.procs
	p.procs = nil
	peerProc := p.peerProc
	p.peerProc = nil
	fb := p.fallbackPeer
	p.fallbackPeer = nil
	p.mu.Unlock()

	for _, mp := range procs {
		mp.stop()
	}
	if peerProc != nil {
		peerProc.stop()
	}
	if fb != nil {
		_ = fb.Close()
	}
	return nil
}
