package mdns

import (
	"context"

	"github.com/kdcyberdude/lanias/internal/peer"
)

// Publisher manages mDNS/DNS-SD announcements for local .local hostnames and
// _lanias._tcp peer discovery across macOS (Bonjour) and Linux (Avahi / pure-Go fallback).
type Publisher interface {
	// Sync reconciles published two-label .local hostnames to point to ip.
	Sync(hostnames []string, ip string) error
	// AnnouncePeer publishes this daemon's _lanias._tcp service record.
	AnnouncePeer(instanceName, hostTag, ip string, peerPort int) error
	// DiscoverPeers returns currently discovered remote lanias peer endpoints.
	DiscoverPeers(ctx context.Context) ([]peer.Endpoint, error)
	// Close cleanly terminates all child processes and network listeners.
	Close() error
}

// NewPublisher creates the platform-native mDNS publisher.
func NewPublisher(proxyPort int) Publisher {
	if proxyPort <= 0 {
		proxyPort = 80
	}
	return newPlatformPublisher(proxyPort)
}
