//go:build !darwin && !linux && !windows

package netif

import (
	"runtime"
	"strings"
)

func probePlatformDirectRoute(preferredIF string) DirectRoute {
	targetIF := strings.TrimSpace(preferredIF)
	if targetIF == "" {
		targetIF = pickFallbackPhysicalInterface(runtime.GOOS)
	}
	return DirectRoute{InterfaceName: targetIF}
}
