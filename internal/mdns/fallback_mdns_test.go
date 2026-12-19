package mdns

import (
	"encoding/binary"
	"net"
	"testing"
)

func TestFallbackMDNSPacketEncodingAndPeerParsing(t *testing.T) {
	ip := net.ParseIP("192.168.1.42").To4()
	aPkt := buildAResponsePacket("tb.local", ip, 120)
	if len(aPkt) < 20 {
		t.Fatalf("expected valid A response packet, got len=%d", len(aPkt))
	}
	if flags := binary.BigEndian.Uint16(aPkt[2:4]); flags != 0x8400 {
		t.Fatalf("unexpected flags: 0x%x", flags)
	}
	name, _, ok := decodeDNSName(aPkt, 12)
	if !ok || name != "tb.local" {
		t.Fatalf("decoded name = %q (ok=%v), want tb.local", name, ok)
	}

	// Build a peer announcement packet and verify FallbackPublisher parses it back into an Endpoint.
	peerPkt := buildPeerResponsePacket("lanias-gpu-192-168-1-50", "gpu", net.ParseIP("192.168.1.50").To4(), 7319)
	fp := &FallbackPublisher{
		hostnames: make(map[string]bool),
		peers:     make(map[string]discoveredFallbackPeer),
	}
	fp.parsePeerResponse(peerPkt, 0, 4)

	p, ok := fp.peers["192.168.1.50"]
	if !ok {
		t.Fatalf("expected peer 192.168.1.50 to be parsed from mDNS packet, got %+v", fp.peers)
	}
	if p.ep.Port != 7319 {
		t.Fatalf("peer port = %d, want 7319", p.ep.Port)
	}
}
