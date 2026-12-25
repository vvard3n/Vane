//go:build nogui

package gui

import (
	"fmt"

	"vane/internal/tunnel"
)

// RunDesktop falls back to Web UI mode when compiled with -tags nogui (e.g. headless Linux / Docker).
func RunDesktop(mgr *tunnel.Manager, version string, _ bool) error {
	fmt.Println("Built with -tags nogui; starting headless Web UI mode instead.")
	return RunWeb(mgr, "127.0.0.1:10809", version)
}
