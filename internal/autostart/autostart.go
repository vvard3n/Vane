// Package autostart opens Vane in the tray at user login.
// The OS record (LaunchAgent on macOS, HKCU Run value on Windows, XDG desktop
// entry on Linux) is the single source of truth so UI state cannot drift.
package autostart

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Arg starts Vane minimized to the menu bar / system tray at login.
const Arg = "tray"

// LoginItemsURL opens macOS System Settings › General › Login Items.
const LoginItemsURL = "x-apple.systempreferences:com.apple.LoginItems-Settings.extension"

// WindowsStartupAppsURL opens Windows Settings › Apps › Startup.
const WindowsStartupAppsURL = "ms-settings:startupapps"

// State reflects whether Vane will actually open at login.
type State string

const (
	Off           State = "off"
	On            State = "on"
	NeedsAllowing State = "allow"
)

// executable is overridable in tests.
var executable = os.Executable

// Supported reports whether this build supports managing OS login autostart.
func Supported() bool { return guiBuild }

// Enabled inspects the system's autostart record.
func Enabled() State {
	if !enabled() {
		return Off
	}
	if heldBack() {
		return NeedsAllowing
	}
	return On
}

// Set enables or disables opening Vane at login.
func Set(on bool) error {
	if !on {
		return disable()
	}
	if !guiBuild {
		return errors.New("当前无界面构建不支持设置开机自启")
	}
	exe, err := self()
	if err != nil {
		return err
	}
	return enable(exe)
}

// Refresh updates an existing autostart entry if its format changed; it never enables it.
func Refresh() error { return refresh() }

func self() (string, error) {
	if p := os.Getenv("APPIMAGE"); p != "" {
		return p, nil
	}
	exe, err := executable()
	if err != nil {
		return "", err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	if strings.Contains(exe, "/AppTranslocation/") {
		return "", errors.New("请先将 Vane 移至「应用程序」目录后再开启开机自启")
	}
	return exe, nil
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".vane-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}
