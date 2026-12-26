package applog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStartStopAndPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	t.Setenv("XDG_STATE_HOME", "")

	logPath, err := Start("1.2.3", "desktop")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(Stop)

	if Current() != logPath {
		t.Fatalf("Current() = %q, want %q", Current(), logPath)
	}
	Running()
	marker := markPath(filepath.Dir(logPath), os.Getpid())
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("expected run marker at %s: %v", marker, err)
	}

	_, _ = Output().Write([]byte("hello authorization Bearer secret-token-12345678\n"))
	Quitting()
	Stop()

	if Current() != "" {
		t.Fatalf("expected Current() empty after Stop, got %q", Current())
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("expected run marker removed after Stop, got %v", err)
	}

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "vane 1.2.3 started (desktop") {
		t.Fatalf("missing startup line in log: %q", text)
	}
	if strings.Contains(text, "secret-token-12345678") {
		t.Fatalf("expected bearer token scrubbed, got %q", text)
	}
	if !strings.Contains(text, "Bearer …") {
		t.Fatalf("expected scrubbed Bearer marker, got %q", text)
	}
}

func TestRotationAtLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, Name)
	f, err := open(path, 64)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer f.Close()

	if _, err := f.Write([]byte(strings.Repeat("a", 50) + "\n")); err != nil {
		t.Fatalf("write 1: %v", err)
	}
	if _, err := f.Write([]byte(strings.Repeat("b", 30) + "\n")); err != nil {
		t.Fatalf("write 2 (rotate): %v", err)
	}
	oldPath := filepath.Join(dir, OldName)
	oldData, err := os.ReadFile(oldPath)
	if err != nil {
		t.Fatalf("read rotated old log: %v", err)
	}
	if !strings.Contains(string(oldData), strings.Repeat("a", 50)) {
		t.Fatalf("unexpected rotated content: %q", string(oldData))
	}
	curData, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read current log: %v", err)
	}
	if !strings.Contains(string(curData), strings.Repeat("b", 30)) {
		t.Fatalf("unexpected current content: %q", string(curData))
	}
}

func TestScrubSecretsAndControlChars(t *testing.T) {
	in := "msg \x1b[31mred\x1b[0m password=mySecret123 psk=topsecret cookie=abc123 sk-ant-abcdefghijklmno\n"
	out := string(scrub([]byte(in)))
	if strings.Contains(out, "\x1b") {
		t.Fatalf("expected escape char stripped, got %q", out)
	}
	for _, secret := range []string{"mySecret123", "topsecret", "abc123", "abcdefghijklmno"} {
		if strings.Contains(out, secret) {
			t.Fatalf("secret %q leaked in %q", secret, out)
		}
	}
}

func TestUnendedRunDetection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	t.Setenv("XDG_STATE_HOME", "")

	origProcState := procState
	procState = func(pid int) int {
		if pid == 999991 {
			return procGone
		}
		return procRuns
	}
	t.Cleanup(func() { procState = origProcState })

	logPath, err := Path()
	if err != nil {
		t.Fatalf("Path: %v", err)
	}
	dir := filepath.Dir(logPath)
	markRun(dir, runMark{
		PID:     999991,
		Version: "1.0.0",
		How:     "desktop",
		Started: time.Now().Add(-time.Minute),
	})

	_, err = Start("1.0.1", "desktop")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer Stop()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if !strings.Contains(string(data), "pid 999991") || !strings.Contains(string(data), "ended without quitting") {
		t.Fatalf("expected unended run report in log, got %q", string(data))
	}
	if _, err := os.Stat(markPath(dir, 999991)); !os.IsNotExist(err) {
		t.Fatalf("expected stale marker removed")
	}
}
