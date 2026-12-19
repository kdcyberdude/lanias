package mdns

import (
	"errors"
	"net"
	"strings"
)

// PrimaryLANIPv4 dynamically detects the primary active LAN IPv4 address.
// If preferredIface is non-empty, that interface is inspected first.
func PrimaryLANIPv4(preferredIface string) (string, error) {
	if preferredIface != "" {
		if ip, ok := ifaceIPv4(preferredIface); ok {
			return ip, nil
		}
	}

	// Fast, zero-packet kernel route lookup for the active outbound interface.
	for _, probe := range []string{"1.1.1.1:80", "192.0.2.1:80"} {
		conn, err := net.Dial("udp4", probe)
		if err == nil {
			localAddr, ok := conn.LocalAddr().(*net.UDPAddr)
			_ = conn.Close()
			if ok && localAddr.IP != nil {
				if v4 := localAddr.IP.To4(); v4 != nil && !v4.IsLoopback() && !v4.IsLinkLocalUnicast() {
					return v4.String(), nil
				}
			}
		}
	}

	// Fallback: scan active non-loopback interfaces, preferring private LAN subnets.
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", err
	}

	var fallback string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if isVirtualInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ip := extractIPv4(addr)
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			if ip.IsPrivate() {
				return ip.String(), nil
			}
			if fallback == "" {
				fallback = ip.String()
			}
		}
	}

	if fallback != "" {
		return fallback, nil
	}
	return "", errors.New("no active LAN IPv4 interface found")
}

func ifaceIPv4(name string) (string, bool) {
	iface, err := net.InterfaceByName(name)
	if err != nil || iface.Flags&net.FlagUp == 0 {
		return "", false
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return "", false
	}
	for _, addr := range addrs {
		if ip := extractIPv4(addr); ip != nil && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
			return ip.String(), true
		}
	}
	return "", false
}

func extractIPv4(addr net.Addr) net.IP {
	switch v := addr.(type) {
	case *net.IPNet:
		return v.IP.To4()
	case *net.IPAddr:
		return v.IP.To4()
	default:
		return nil
	}
}

func isVirtualInterface(name string) bool {
	lower := strings.ToLower(name)
	prefixes := []string{
		"docker", "br-", "veth", "virbr", "cni", "flannel", "cali",
		"utun", "tun", "tap", "wg", "tailscale", "awdl", "llw", "bridge", "lo",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	return false
}
