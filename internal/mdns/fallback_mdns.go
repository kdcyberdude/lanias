package mdns

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/kdcyberdude/lanias/internal/peer"
)

const (
	mdnsMulticastAddr = "224.0.0.251:5353"
	dnsTypeA          = 1
	dnsTypePTR        = 12
	dnsTypeTXT        = 16
	dnsTypeSRV        = 33
	dnsTypeANY        = 255
	dnsClassIN        = 1
	dnsClassFlush     = 0x8001
	laniasServiceType = "_lanias._tcp.local"
)

// FallbackPublisher is a zero-dependency pure-Go multicast DNS responder & peer browser
// used on Linux hosts where Avahi tools are not installed.
type FallbackPublisher struct {
	mu           sync.RWMutex
	proxyPort    int
	hostnames    map[string]bool
	ip           net.IP
	peerInstance string
	peerHostTag  string
	peerPort     int
	peers        map[string]discoveredFallbackPeer

	conn   *net.UDPConn
	cancel context.CancelFunc
	closed bool
}

type discoveredFallbackPeer struct {
	ep       peer.Endpoint
	lastSeen time.Time
}

// NewFallbackPublisher creates and starts the pure-Go multicast DNS responder.
func NewFallbackPublisher(proxyPort int) *FallbackPublisher {
	if proxyPort <= 0 {
		proxyPort = 80
	}
	fp := &FallbackPublisher{
		proxyPort: proxyPort,
		hostnames: make(map[string]bool),
		peers:     make(map[string]discoveredFallbackPeer),
	}
	fp.start()
	return fp
}

func (f *FallbackPublisher) start() {
	addr, err := net.ResolveUDPAddr("udp4", mdnsMulticastAddr)
	if err != nil {
		return
	}
	conn, err := net.ListenMulticastUDP("udp4", nil, addr)
	if err != nil {
		return
	}
	_ = conn.SetReadBuffer(65536)

	ctx, cancel := context.WithCancel(context.Background())
	f.conn = conn
	f.cancel = cancel

	go f.readLoop(ctx, conn, addr)
}

func (f *FallbackPublisher) Sync(hostnames []string, ip string) error {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	var v4 net.IP
	if parsed != nil {
		v4 = parsed.To4()
	}

	f.mu.Lock()
	f.ip = v4
	next := make(map[string]bool, len(hostnames))
	for _, h := range hostnames {
		h = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
		if h != "" {
			next[h] = true
		}
	}
	f.hostnames = next
	conn := f.conn
	f.mu.Unlock()

	// Send unsolicited mDNS announcements for newly published hostnames.
	if conn != nil && v4 != nil {
		dst, err := net.ResolveUDPAddr("udp4", mdnsMulticastAddr)
		if err == nil {
			for h := range next {
				if pkt := buildAResponsePacket(h, v4, 120); len(pkt) > 0 {
					_, _ = conn.WriteToUDP(pkt, dst)
				}
			}
		}
	}
	return nil
}

func (f *FallbackPublisher) AnnouncePeer(instanceName, hostTag, ip string, peerPort int) error {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	var v4 net.IP
	if parsed != nil {
		v4 = parsed.To4()
	}

	f.mu.Lock()
	f.peerInstance = instanceName
	f.peerHostTag = hostTag
	f.peerPort = peerPort
	if v4 != nil {
		f.ip = v4
	}
	conn := f.conn
	f.mu.Unlock()

	if conn != nil && v4 != nil && peerPort > 0 {
		if dst, err := net.ResolveUDPAddr("udp4", mdnsMulticastAddr); err == nil {
			if pkt := buildPeerResponsePacket(instanceName, hostTag, v4, peerPort); len(pkt) > 0 {
				_, _ = conn.WriteToUDP(pkt, dst)
			}
		}
	}
	return nil
}

func (f *FallbackPublisher) DiscoverPeers(ctx context.Context) ([]peer.Endpoint, error) {
	f.mu.RLock()
	conn := f.conn
	selfIP := ""
	if f.ip != nil {
		selfIP = f.ip.String()
	}
	f.mu.RUnlock()

	// Send a lightweight PTR query for _lanias._tcp.local.
	if conn != nil {
		if dst, err := net.ResolveUDPAddr("udp4", mdnsMulticastAddr); err == nil {
			if q := buildQueryPacket(laniasServiceType, dnsTypePTR); len(q) > 0 {
				_, _ = conn.WriteToUDP(q, dst)
			}
		}
	}

	now := time.Now()
	f.mu.Lock()
	defer f.mu.Unlock()
	var eps []peer.Endpoint
	for k, p := range f.peers {
		if now.Sub(p.lastSeen) > 30*time.Second {
			delete(f.peers, k)
			continue
		}
		if p.ep.IP != "" && p.ep.IP != selfIP {
			eps = append(eps, p.ep)
		}
	}
	return eps, nil
}

func (f *FallbackPublisher) Close() error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil
	}
	f.closed = true
	cancel := f.cancel
	conn := f.conn
	f.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		return conn.Close()
	}
	return nil
}

func (f *FallbackPublisher) readLoop(ctx context.Context, conn *net.UDPConn, mcastDst *net.UDPAddr) {
	buf := make([]byte, 4096)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		if n < 12 {
			continue
		}
		f.handlePacket(buf[:n], src, conn, mcastDst)
	}
}

func (f *FallbackPublisher) handlePacket(pkt []byte, src *net.UDPAddr, conn *net.UDPConn, mcastDst *net.UDPAddr) {
	flags := binary.BigEndian.Uint16(pkt[2:4])
	isResponse := (flags & 0x8000) != 0
	qdCount := int(binary.BigEndian.Uint16(pkt[4:6]))
	anCount := int(binary.BigEndian.Uint16(pkt[6:8]))
	arCount := int(binary.BigEndian.Uint16(pkt[10:12]))

	if isResponse {
		f.parsePeerResponse(pkt, qdCount, anCount+arCount)
		return
	}

	offset := 12
	for i := 0; i < qdCount; i++ {
		name, next, ok := decodeDNSName(pkt, offset)
		if !ok || next+4 > len(pkt) {
			return
		}
		qtype := binary.BigEndian.Uint16(pkt[next : next+2])
		qclass := binary.BigEndian.Uint16(pkt[next+2 : next+4])
		offset = next + 4

		unicastResp := (qclass & 0x8000) != 0
		dst := mcastDst
		if unicastResp && src != nil {
			dst = src
		}

		lname := strings.ToLower(strings.TrimSuffix(name, "."))
		f.mu.RLock()
		ip := f.ip
		hasHost := f.hostnames[lname]
		peerInst := f.peerInstance
		peerTag := f.peerHostTag
		peerPort := f.peerPort
		f.mu.RUnlock()

		if ip == nil {
			continue
		}

		if hasHost && (qtype == dnsTypeA || qtype == dnsTypeANY) {
			if resp := buildAResponsePacket(lname, ip, 120); len(resp) > 0 {
				_, _ = conn.WriteToUDP(resp, dst)
			}
		} else if lname == laniasServiceType && (qtype == dnsTypePTR || qtype == dnsTypeANY) && peerPort > 0 {
			if resp := buildPeerResponsePacket(peerInst, peerTag, ip, peerPort); len(resp) > 0 {
				_, _ = conn.WriteToUDP(resp, dst)
			}
		}
	}
}

func (f *FallbackPublisher) parsePeerResponse(pkt []byte, qdCount, rrCount int) {
	offset := 12
	for i := 0; i < qdCount; i++ {
		_, next, ok := decodeDNSName(pkt, offset)
		if !ok || next+4 > len(pkt) {
			return
		}
		offset = next + 4
	}

	var foundLanias bool
	var txtIP string
	var srvPort int
	var aIP string

	for i := 0; i < rrCount; i++ {
		name, next, ok := decodeDNSName(pkt, offset)
		if !ok || next+10 > len(pkt) {
			break
		}
		rtype := binary.BigEndian.Uint16(pkt[next : next+2])
		rdlen := int(binary.BigEndian.Uint16(pkt[next+8 : next+10]))
		rdataStart := next + 10
		if rdataStart+rdlen > len(pkt) {
			break
		}
		rdata := pkt[rdataStart : rdataStart+rdlen]
		offset = rdataStart + rdlen

		lname := strings.ToLower(strings.TrimSuffix(name, "."))
		if strings.Contains(lname, "_lanias._tcp") {
			foundLanias = true
		}

		switch rtype {
		case dnsTypeSRV:
			if len(rdata) >= 6 && strings.Contains(lname, "_lanias._tcp") {
				srvPort = int(binary.BigEndian.Uint16(rdata[4:6]))
			}
		case dnsTypeTXT:
			if strings.Contains(lname, "_lanias._tcp") {
				for pos := 0; pos < len(rdata); {
					l := int(rdata[pos])
					pos++
					if pos+l > len(rdata) {
						break
					}
					kv := string(rdata[pos : pos+l])
					pos += l
					if strings.HasPrefix(kv, "ip=") {
						txtIP = strings.TrimPrefix(kv, "ip=")
					}
				}
			}
		case dnsTypeA:
			if len(rdata) == 4 {
				aIP = net.IPv4(rdata[0], rdata[1], rdata[2], rdata[3]).String()
			}
		}
	}

	if !foundLanias {
		return
	}
	ip := txtIP
	if ip == "" {
		ip = aIP
	}
	if ip == "" {
		return
	}
	if srvPort <= 0 {
		srvPort = 7319
	}

	f.mu.Lock()
	f.peers[ip] = discoveredFallbackPeer{
		ep:       peer.Endpoint{IP: ip, Port: srvPort},
		lastSeen: time.Now(),
	}
	f.mu.Unlock()
}

func buildQueryPacket(name string, qtype uint16) []byte {
	var b []byte
	// Header: ID=0, Flags=0, QDCOUNT=1
	b = append(b, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0)
	b = appendDNSName(b, name)
	b = binary.BigEndian.AppendUint16(b, qtype)
	b = binary.BigEndian.AppendUint16(b, dnsClassIN)
	return b
}

func buildAResponsePacket(fqdn string, ip net.IP, ttl uint32) []byte {
	v4 := ip.To4()
	if v4 == nil {
		return nil
	}
	var b []byte
	// Header: ID=0, Flags=0x8400 (QR=1, AA=1), ANCOUNT=1
	b = append(b, 0, 0, 0x84, 0x00, 0, 0, 0, 1, 0, 0, 0, 0)
	b = appendDNSName(b, fqdn)
	b = binary.BigEndian.AppendUint16(b, dnsTypeA)
	b = binary.BigEndian.AppendUint16(b, dnsClassFlush)
	b = binary.BigEndian.AppendUint32(b, ttl)
	b = binary.BigEndian.AppendUint16(b, 4)
	b = append(b, v4...)
	return b
}

func buildPeerResponsePacket(instance, hostTag string, ip net.IP, port int) []byte {
	v4 := ip.To4()
	if v4 == nil || instance == "" || port <= 0 {
		return nil
	}
	instFQDN := instance + "." + laniasServiceType
	hostFQDN := fmt.Sprintf("lanias-%s.local", hostTag)

	var b []byte
	// Header: QR=1, AA=1, ANCOUNT=4 (PTR, SRV, TXT, A)
	b = append(b, 0, 0, 0x84, 0x00, 0, 0, 0, 4, 0, 0, 0, 0)

	// 1. PTR: _lanias._tcp.local -> <instance>._lanias._tcp.local
	ptrRdata := appendDNSName(nil, instFQDN)
	b = appendDNSName(b, laniasServiceType)
	b = binary.BigEndian.AppendUint16(b, dnsTypePTR)
	b = binary.BigEndian.AppendUint16(b, dnsClassIN)
	b = binary.BigEndian.AppendUint32(b, 120)
	b = binary.BigEndian.AppendUint16(b, uint16(len(ptrRdata)))
	b = append(b, ptrRdata...)

	// 2. SRV
	var srvRdata []byte
	srvRdata = binary.BigEndian.AppendUint16(srvRdata, 0) // priority
	srvRdata = binary.BigEndian.AppendUint16(srvRdata, 0) // weight
	srvRdata = binary.BigEndian.AppendUint16(srvRdata, uint16(port))
	srvRdata = appendDNSName(srvRdata, hostFQDN)
	b = appendDNSName(b, instFQDN)
	b = binary.BigEndian.AppendUint16(b, dnsTypeSRV)
	b = binary.BigEndian.AppendUint16(b, dnsClassFlush)
	b = binary.BigEndian.AppendUint32(b, 120)
	b = binary.BigEndian.AppendUint16(b, uint16(len(srvRdata)))
	b = append(b, srvRdata...)

	// 3. TXT: host=<tag>, ip=<ip>
	var txtRdata []byte
	for _, kv := range []string{"host=" + hostTag, "ip=" + v4.String()} {
		if len(kv) < 255 {
			txtRdata = append(txtRdata, byte(len(kv)))
			txtRdata = append(txtRdata, kv...)
		}
	}
	b = appendDNSName(b, instFQDN)
	b = binary.BigEndian.AppendUint16(b, dnsTypeTXT)
	b = binary.BigEndian.AppendUint16(b, dnsClassFlush)
	b = binary.BigEndian.AppendUint32(b, 120)
	b = binary.BigEndian.AppendUint16(b, uint16(len(txtRdata)))
	b = append(b, txtRdata...)

	// 4. A record
	b = appendDNSName(b, hostFQDN)
	b = binary.BigEndian.AppendUint16(b, dnsTypeA)
	b = binary.BigEndian.AppendUint16(b, dnsClassFlush)
	b = binary.BigEndian.AppendUint32(b, 120)
	b = binary.BigEndian.AppendUint16(b, 4)
	b = append(b, v4...)

	return b
}

func appendDNSName(b []byte, name string) []byte {
	name = strings.TrimSuffix(strings.TrimSpace(name), ".")
	if name == "" {
		return append(b, 0)
	}
	for _, label := range strings.Split(name, ".") {
		if len(label) == 0 || len(label) > 63 {
			continue
		}
		b = append(b, byte(len(label)))
		b = append(b, label...)
	}
	return append(b, 0)
}

func decodeDNSName(pkt []byte, offset int) (string, int, bool) {
	var labels []string
	origNext := -1
	jumped := false
	seen := 0

	for offset < len(pkt) {
		seen++
		if seen > 64 {
			return "", 0, false
		}
		l := int(pkt[offset])
		if l == 0 {
			if !jumped {
				origNext = offset + 1
			}
			return strings.Join(labels, "."), origNext, true
		}
		if (l & 0xC0) == 0xC0 {
			if offset+1 >= len(pkt) {
				return "", 0, false
			}
			ptr := int(binary.BigEndian.Uint16(pkt[offset:offset+2]) & 0x3FFF)
			if !jumped {
				origNext = offset + 2
				jumped = true
			}
			offset = ptr
			continue
		}
		offset++
		if offset+l > len(pkt) {
			return "", 0, false
		}
		labels = append(labels, string(pkt[offset:offset+l]))
		offset += l
	}
	return "", 0, false
}
