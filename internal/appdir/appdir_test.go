package appdir

import (
	"path/filepath"
	"testing"
)

func TestConfigDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")

	got, err := ConfigDir()
	if err != nil {
		t.Fatalf("ConfigDir: %v", err)
	}
	want := filepath.Join(home, ".config", "vane")
	if got != want {
		t.Fatalf("ConfigDir() = %q, want %q", got, want)
	}

	xdg := filepath.Join(t.TempDir(), "xdg-cfg")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	got, err = ConfigDir()
	if err != nil {
		t.Fatalf("ConfigDir with XDG_CONFIG_HOME: %v", err)
	}
	want = filepath.Join(xdg, "vane")
	if got != want {
		t.Fatalf("ConfigDir() with XDG_CONFIG_HOME = %q, want %q", got, want)
	}

	// Relative XDG_CONFIG_HOME must be ignored.
	t.Setenv("XDG_CONFIG_HOME", "relative/path")
	got, err = ConfigDir()
	if err != nil {
		t.Fatalf("ConfigDir with relative XDG_CONFIG_HOME: %v", err)
	}
	want = filepath.Join(home, ".config", "vane")
	if got != want {
		t.Fatalf("ConfigDir() with relative XDG_CONFIG_HOME = %q, want %q", got, want)
	}
}

func TestLogsDirForPlatforms(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("XDG_STATE_HOME", "")

	gotDarwin, err := logsDirFor("darwin")
	if err != nil {
		t.Fatalf("logsDirFor(darwin): %v", err)
	}
	if want := filepath.Join(home, "Library", "Logs", "vane"); gotDarwin != want {
		t.Fatalf("darwin logs = %q, want %q", gotDarwin, want)
	}

	gotWinFallback, err := logsDirFor("windows")
	if err != nil {
		t.Fatalf("logsDirFor(windows fallback): %v", err)
	}
	if want := filepath.Join(home, "AppData", "Local", "vane", "logs"); gotWinFallback != want {
		t.Fatalf("windows fallback logs = %q, want %q", gotWinFallback, want)
	}

	localApp := filepath.Join(t.TempDir(), "LocalAppData")
	t.Setenv("LOCALAPPDATA", localApp)
	gotWin, err := logsDirFor("windows")
	if err != nil {
		t.Fatalf("logsDirFor(windows): %v", err)
	}
	if want := filepath.Join(localApp, "vane", "logs"); gotWin != want {
		t.Fatalf("windows logs = %q, want %q", gotWin, want)
	}

	gotLinux, err := logsDirFor("linux")
	if err != nil {
		t.Fatalf("logsDirFor(linux): %v", err)
	}
	if want := filepath.Join(home, ".local", "state", "vane"); gotLinux != want {
		t.Fatalf("linux logs = %q, want %q", gotLinux, want)
	}

	xdgState := filepath.Join(t.TempDir(), "xdg-state")
	t.Setenv("XDG_STATE_HOME", xdgState)
	gotLinuxXDG, err := logsDirFor("linux")
	if err != nil {
		t.Fatalf("logsDirFor(linux xdg): %v", err)
	}
	if want := filepath.Join(xdgState, "vane"); gotLinuxXDG != want {
		t.Fatalf("linux xdg logs = %q, want %q", gotLinuxXDG, want)
	}
}

func TestCacheDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CACHE_HOME", "")

	got, err := CacheDir()
	if err != nil {
		t.Fatalf("CacheDir: %v", err)
	}
	if want := filepath.Join(home, ".cache", "vane"); got != want {
		t.Fatalf("CacheDir() = %q, want %q", got, want)
	}

	xdgCache := filepath.Join(t.TempDir(), "xdg-cache")
	t.Setenv("XDG_CACHE_HOME", xdgCache)
	got, err = CacheDir()
	if err != nil {
		t.Fatalf("CacheDir with XDG_CACHE_HOME: %v", err)
	}
	if want := filepath.Join(xdgCache, "vane"); got != want {
		t.Fatalf("CacheDir() with XDG_CACHE_HOME = %q, want %q", got, want)
	}
}
