//go:build darwin

package autostart

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAutostartLifecycleDarwin(t *testing.T) {
	if !Supported() {
		t.Skip("nogui build does not support autostart")
	}
	tmp := t.TempDir()
	origExec := executable
	origDir := launchAgentsDir
	origStatus := legacyStatus
	t.Cleanup(func() {
		executable = origExec
		launchAgentsDir = origDir
		legacyStatus = origStatus
	})

	launchAgentsDir = func() string { return tmp }
	legacyStatus = func(string) int { return smEnabled }

	contentsDir := filepath.Join(tmp, "Vane & Co.app", "Contents")
	macOSDir := filepath.Join(contentsDir, "MacOS")
	if err := os.MkdirAll(macOSDir, 0o755); err != nil {
		t.Fatal(err)
	}
	info := `<?xml version="1.0" encoding="UTF-8"?><plist><dict><key>CFBundleIdentifier</key><string>local.vane.app</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(contentsDir, "Info.plist"), []byte(info), 0o644); err != nil {
		t.Fatal(err)
	}
	appBin := filepath.Join(macOSDir, "Vane")
	if err := os.WriteFile(appBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	executable = func() (string, error) { return appBin, nil }

	if got := Enabled(); got != Off {
		t.Fatalf("expected Off initially, got %q", got)
	}
	if err := Set(true); err != nil {
		t.Fatalf("Set(true): %v", err)
	}
	if got := Enabled(); got != On {
		t.Fatalf("expected On after Set(true), got %q", got)
	}
	if err := Refresh(); err != nil {
		t.Fatalf("Refresh(): %v", err)
	}

	b, err := os.ReadFile(record())
	if err != nil {
		t.Fatalf("read plist: %v", err)
	}
	text := string(b)
	if !strings.Contains(text, "Vane &amp; Co.app") {
		t.Fatalf("expected XML-escaped path in plist:\n%s", text)
	}
	if !strings.Contains(text, "<key>AssociatedBundleIdentifiers</key>") || !strings.Contains(text, "local.vane.app") {
		t.Fatalf("expected AssociatedBundleIdentifiers in plist:\n%s", text)
	}
	legacyStatus = func(string) int { return smRequiresApproval }
	if got := Enabled(); got != NeedsAllowing {
		t.Fatalf("expected NeedsAllowing when SMAppService requires approval, got %q", got)
	}

	if err := Set(false); err != nil {
		t.Fatalf("Set(false): %v", err)
	}
	if got := Enabled(); got != Off {
		t.Fatalf("expected Off after Set(false), got %q", got)
	}
}
