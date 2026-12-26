package sysinfo

import (
	"fmt"
	"net/url"
	"runtime"
	"strings"
)

// OpenPath opens a local directory or file in the system file manager.
func OpenPath(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("path cannot be empty")
	}
	return openPath(path)
}

// OpenURL validates that rawURL uses an allowed scheme before passing it to the OS.
func OpenURL(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return fmt.Errorf("URL cannot be empty")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	if !allowedURLScheme(u.Scheme, runtime.GOOS) {
		return fmt.Errorf("disallowed URL scheme %q", u.Scheme)
	}
	return openURL(rawURL)
}

func allowedURLScheme(scheme, goos string) bool {
	switch strings.ToLower(scheme) {
	case "https", "http":
		return true
	case "x-apple.systempreferences":
		return goos == "darwin"
	case "ms-settings":
		return goos == "windows"
	default:
		return false
	}
}
