package netif

import (
	"encoding/binary"
	"net"
	"strings"
)

// resolvePacketTarget picks the UDP listen network/address family matching addr.
func resolvePacketTarget(network, addr string) (listenNet, listenAddr string, isIPv6 bool) {
	if remote, err := net.ResolveUDPAddr(network, addr); err == nil && remote.IP != nil {
		if remote.IP.To4() == nil {
			return "udp6", "[::]:0", true
		}
	}
	return "udp4", "0.0.0.0:0", false
}

// interfaceSourceIP returns the first non-loopback, non-link-local IPv4 or IPv6
// address assigned to iface.
func interfaceSourceIP(iface *net.Interface, wantIPv6 bool) (net.IP, bool) {
	if iface == nil {
		return nil, false
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return nil, false
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() {
			continue
		}
		ip4 := ipNet.IP.To4()
		if !wantIPv6 && ip4 != nil {
			return ip4, true
		}
		if wantIPv6 && ip4 == nil {
			return ipNet.IP, true
		}
	}
	return nil, false
}

// encodeWindowsIPv4UnicastIF encodes an interface index in network byte order
// (big-endian) as required by Winsock IP_UNICAST_IF.
func encodeWindowsIPv4UnicastIF(ifIndex uint32) [4]byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], ifIndex)
	return b
}

// encodeWindowsIPv6UnicastIF encodes an interface index in host byte order
// (little-endian on Windows x86/arm64) as required by Winsock IPV6_UNICAST_IF.
func encodeWindowsIPv6UnicastIF(ifIndex uint32) [4]byte {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], ifIndex)
	return b
}

// isIgnoredVirtualInterface reports whether a network interface name should be
// hidden from the physical interface picker on the given OS.
func isIgnoredVirtualInterface(goos, name string) bool {
	prefixes := []string{
		"awdl", "llw", "anpi", "ap", "gif", "stf", "XHC", "utun", "ipsec", "bridge",
	}
	if goos == "linux" {
		prefixes = append(prefixes,
			"veth", "docker", "br-", "virbr", "cni", "flannel", "tun", "tap", "wg", "tailscale",
		)
	}
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
