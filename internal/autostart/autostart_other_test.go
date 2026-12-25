//go:build !darwin && !windows

package autostart

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAutostartLifecycleUnix(t *testing.T) {
	if !Supported() {
		t.Skip("nogui build does not support autostart")
	}
	tmp := t.TempDir()
	origExec := executable
	t.Cleanup(func() { executable = origExec })

	t.Setenv("XDG_CONFIG_HOME", tmp)
	appBin := filepath.Join(tmp, "vane")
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

	if err := Set(false); err != nil {
		t.Fatalf("Set(false): %v", err)
	}
	if got := Enabled(); got != Off {
		t.Fatalf("expected Off after Set(false), got %q", got)
	}
}
