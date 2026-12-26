//go:build darwin

package netif

import (
	"context"
	"net"
	"os/exec"
	"strings"
	"time"
)

func probePlatformDirectRoute(preferredIF string) DirectRoute {
	targetIF := strings.TrimSpace(preferredIF)

	if targetIF == "" {
		if rawNWI, err := runScutil("--nwi"); err == nil {
			byName := activeDarwinPhysicalSet()
			for _, cand := range parseScutilNWI(rawNWI) {
				if byName[cand] {
					targetIF = cand
					break
				}
			}
		}
		if targetIF == "" {
			targetIF = pickFallbackPhysicalInterface("darwin")
		}
	}

	route := DirectRoute{InterfaceName: targetIF}
	if rawDNS, err := runScutil("--dns"); err == nil {
		route.DNSServers = parseScutilScopedDNS(rawDNS, targetIF)
	}
	return route
}

func activeDarwinPhysicalSet() map[string]bool {
	out := make(map[string]bool)
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if _, _, ok := isUsablePhysicalInterface("darwin", iface); ok {
			out[iface.Name] = true
		}
	}
	return out
}

func runScutil(arg string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "/usr/sbin/scutil", arg).Output()
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
