//go:build linux

package netif

import (
	"net"
	"net/netip"
	"os"
	"strings"
)

func probePlatformDirectRoute(preferredIF string) DirectRoute {
	targetIF := strings.TrimSpace(preferredIF)

	if targetIF == "" {
		if rawRoute, err := os.ReadFile("/proc/net/route"); err == nil {
			valid := activeLinuxPhysicalSet()
			for _, cand := range parseLinuxProcNetRoute(string(rawRoute)) {
				if valid[cand] {
					targetIF = cand
					break
				}
			}
		}
		if targetIF == "" {
			targetIF = pickFallbackPhysicalInterface("linux")
		}
	}

	var dns []netip.Addr
	seen := make(map[netip.Addr]struct{})
	// Read systemd-resolved's real upstream file first (bypasses 127.0.0.53 stub),
	// then fall back to /etc/resolv.conf.
	for _, p := range []string{"/run/systemd/resolve/resolv.conf", "/etc/resolv.conf"} {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, addr := range parseResolvConf(string(raw)) {
			if _, ok := seen[addr]; !ok {
				seen[addr] = struct{}{}
				dns = append(dns, addr)
			}
		}
	}

	return DirectRoute{
		InterfaceName: targetIF,
		DNSServers:    dns,
	}
}

func activeLinuxPhysicalSet() map[string]bool {
	out := make(map[string]bool)
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if _, _, ok := isUsablePhysicalInterface("linux", iface); ok {
			out[iface.Name] = true
		}
	}
	return out
}
