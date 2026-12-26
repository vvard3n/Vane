package uninstall

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFoldersSafetyGuards(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".config", "vane")
	logs := filepath.Join(home, "Library", "Logs", "vane")
	cache := filepath.Join(home, ".cache", "vane")
	legacy := filepath.Join(home, "Library", "Application Support", "Vane")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}

	origHome := userHomeDirFn
	origCfg := configDirFn
	origLegacy := legacyConfigDirFn
	origLogs := logsDirFn
	origCache := cacheDirFn
	origSys := systemCacheDirsFn
	t.Cleanup(func() {
		userHomeDirFn = origHome
		configDirFn = origCfg
		legacyConfigDirFn = origLegacy
		logsDirFn = origLogs
		cacheDirFn = origCache
		systemCacheDirsFn = origSys
	})

	userHomeDirFn = func() (string, error) { return home, nil }
	configDirFn = func() (string, error) { return cfg, nil }
	legacyConfigDirFn = func() (string, error) { return legacy, nil }
	logsDirFn = func() (string, error) { return logs, nil }
	cacheDirFn = func() (string, error) { return cache, nil }
	// Inject unsafe paths alongside valid nested path to verify guards.
	systemCacheDirsFn = func() []string {
		return []string{
			"/",
			home,
			"relative/dir",
			filepath.Join(cache, "nested"), // covered by cache parent
		}
	}

	got := Folders()
	for _, forbidden := range []string{"/", home, "relative/dir", filepath.Join(cache, "nested")} {
		if slices.Contains(got, forbidden) {
			t.Fatalf("Folders() must not contain %q, got %v", forbidden, got)
		}
	}
	for _, want := range []string{cfg, legacy, logs, cache} {
		if !slices.Contains(got, want) {
			t.Fatalf("Folders() missing %q, got %v", want, got)
		}
	}
}

func TestRunKeepDataAndFullUninstall(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".config", "vane")
	logs := filepath.Join(home, "logs")
	cache := filepath.Join(home, "cache")
	for _, d := range []string{cfg, logs, cache} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "file.txt"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	origHome := userHomeDirFn
	origCfg := configDirFn
	origLegacy := legacyConfigDirFn
	origLogs := logsDirFn
	origCache := cacheDirFn
	origSys := systemCacheDirsFn
	origAuto := autostartOff
	t.Cleanup(func() {
		userHomeDirFn = origHome
		configDirFn = origCfg
		legacyConfigDirFn = origLegacy
		logsDirFn = origLogs
		cacheDirFn = origCache
		systemCacheDirsFn = origSys
		autostartOff = origAuto
	})

	userHomeDirFn = func() (string, error) { return home, nil }
	configDirFn = func() (string, error) { return cfg, nil }
	legacyConfigDirFn = func() (string, error) { return filepath.Join(home, "nonexistent-legacy"), nil }
	logsDirFn = func() (string, error) { return logs, nil }
	cacheDirFn = func() (string, error) { return cache, nil }
	systemCacheDirsFn = func() []string { return nil }
	autoCalled := false
	autostartOff = func() error { autoCalled = true; return nil }

	// KeepData preserves directories.
	rep := Run(true)
	if rep.Failed() || !autoCalled {
		t.Fatalf("unexpected Run(true) report: failed=%v autoCalled=%v", rep.Failed(), autoCalled)
	}
	if _, err := os.Stat(cfg); err != nil {
		t.Fatalf("expected cfg preserved with keepData=true: %v", err)
	}

	// Full Run deletes directories.
	rep = Run(false)
	if rep.Failed() {
		t.Fatalf("unexpected Run(false) failure: %v", rep.Says())
	}
	for _, d := range []string{cfg, logs, cache} {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Fatalf("expected %s deleted, got %v", d, err)
		}
	}
}

func TestAfterExitAndDataAfterExitAndFailures(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".config", "vane")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}

	origHome := userHomeDirFn
	origCfg := configDirFn
	origLegacy := legacyConfigDirFn
	origLogs := logsDirFn
	origCache := cacheDirFn
	origSys := systemCacheDirsFn
	origAlive := isAlive
	origStart := startAfter
	origAuto := autostartOff
	t.Cleanup(func() {
		userHomeDirFn = origHome
		configDirFn = origCfg
		legacyConfigDirFn = origLegacy
		logsDirFn = origLogs
		cacheDirFn = origCache
		systemCacheDirsFn = origSys
		isAlive = origAlive
		startAfter = origStart
		autostartOff = origAuto
	})

	userHomeDirFn = func() (string, error) { return home, nil }
	configDirFn = func() (string, error) { return cfg, nil }
	legacyConfigDirFn = func() (string, error) { return "", errors.New("none") }
	logsDirFn = func() (string, error) { return "", errors.New("none") }
	cacheDirFn = func() (string, error) { return "", errors.New("none") }
	systemCacheDirsFn = func() []string { return nil }

	checks := 0
	isAlive = func(int) bool {
		checks++
		return checks < 2
	}
	rep := AfterExit(12345, time.Second)
	if rep.Failed() {
		t.Fatalf("AfterExit failed: %v", rep.Says())
	}
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Fatalf("expected cfg deleted by AfterExit")
	}

	var launchedArgs []string
	startAfter = func(cmd *exec.Cmd) error {
		launchedArgs = cmd.Args
		return nil
	}
	if err := DataAfterExit(); err != nil {
		t.Fatalf("DataAfterExit: %v", err)
	}
	if len(launchedArgs) < 4 || launchedArgs[1] != "uninstall" || launchedArgs[2] != "--data-after" {
		t.Fatalf("unexpected DataAfterExit args: %v", launchedArgs)
	}

	autostartOff = func() error { return errors.New("denied") }
	failRep := Run(true)
	if !failRep.Failed() || !strings.Contains(strings.Join(failRep.Says(), "\n"), "! removed open at login: denied") {
		t.Fatalf("expected failure recorded in Report, got %v", failRep.Says())
	}
}

func TestRemoveDataWithRetrySucceedsAfterTransientLock(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".config", "vane")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}

	origHome := userHomeDirFn
	origCfg := configDirFn
	origLegacy := legacyConfigDirFn
	origLogs := logsDirFn
	origCache := cacheDirFn
	origSys := systemCacheDirsFn
	origRm := removeAllFn
	t.Cleanup(func() {
		userHomeDirFn = origHome
		configDirFn = origCfg
		legacyConfigDirFn = origLegacy
		logsDirFn = origLogs
		cacheDirFn = origCache
		systemCacheDirsFn = origSys
		removeAllFn = origRm
	})

	userHomeDirFn = func() (string, error) { return home, nil }
	configDirFn = func() (string, error) { return cfg, nil }
	legacyConfigDirFn = func() (string, error) { return "", errors.New("none") }
	logsDirFn = func() (string, error) { return "", errors.New("none") }
	cacheDirFn = func() (string, error) { return "", errors.New("none") }
	systemCacheDirsFn = func() []string { return nil }

	attempts := 0
	removeAllFn = func(p string) error {
		attempts++
		if attempts < 3 {
			return errors.New("file in use")
		}
		return os.RemoveAll(p)
	}

	rep := removeDataWithRetry(500*time.Millisecond, 10*time.Millisecond)
	if rep.Failed() {
		t.Fatalf("expected retry to succeed, got %v", rep.Says())
	}
	if attempts != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts)
	}
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Fatalf("expected cfg deleted after retry")
	}
}
