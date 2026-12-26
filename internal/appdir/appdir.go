// Package appdir resolves Vane's configuration, log, and cache directories.
package appdir

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
)

// ConfigDir returns Vane's primary configuration directory:
// $XDG_CONFIG_HOME/vane when XDG_CONFIG_HOME is an absolute path,
// otherwise ~/.config/vane.
func ConfigDir() (string, error) {
	if x := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
		return filepath.Join(filepath.Clean(x), "vane"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "vane"), nil
}

// LegacyConfigDir returns Vane's previous configuration directory under os.UserConfigDir()
// (e.g. ~/Library/Application Support/Vane on macOS, %AppData%\Vane on Windows, ~/.config/Vane on Linux).
func LegacyConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Vane"), nil
}

// LogsDir returns Vane's log directory:
//   - darwin: ~/Library/Logs/vane
//   - windows: %LOCALAPPDATA%\vane\logs (fallback ~/AppData/Local/vane/logs)
//   - linux/other: $XDG_STATE_HOME/vane or ~/.local/state/vane
func LogsDir() (string, error) {
	return logsDirFor(runtime.GOOS)
}

func logsDirFor(goos string) (string, error) {
	home, err := os.UserHomeDir()
	switch goos {
	case "darwin":
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Logs", "vane"), nil
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(local) {
			return filepath.Join(filepath.Clean(local), "vane", "logs"), nil
		}
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "AppData", "Local", "vane", "logs"), nil
	default:
		if x := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(x) {
			return filepath.Join(filepath.Clean(x), "vane"), nil
		}
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".local", "state", "vane"), nil
	}
}

// CacheDir returns Vane's cache directory:
// $XDG_CACHE_HOME/vane when XDG_CACHE_HOME is an absolute path, otherwise ~/.cache/vane.
func CacheDir() (string, error) {
	if x := os.Getenv("XDG_CACHE_HOME"); filepath.IsAbs(x) {
		return filepath.Join(filepath.Clean(x), "vane"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cache", "vane"), nil
}

// SystemCacheDirs returns OS-native cache directories used by Vane (current and legacy casing)
// for cleanup during uninstallation.
func SystemCacheDirs() []string {
	d, err := os.UserCacheDir()
	if err != nil || d == "" {
		return nil
	}
	var out []string
	for _, name := range []string{"vane", "Vane"} {
		p := filepath.Join(d, name)
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}
