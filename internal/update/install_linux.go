//go:build linux

package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// DetectTarget inspects the running Linux executable directory to see if it can
// replace itself without elevation.
func DetectTarget() Target {
	exe, err := os.Executable()
	if err != nil {
		return Target{CanReplace: false, Stuck: "dev"}
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)
	if !IsDirWritable(dir) {
		return Target{
			CanReplace: false,
			Stuck:      "not-writable",
			StuckDir:   dir,
			ExePath:    exe,
		}
	}
	return Target{
		CanReplace: true,
		ExePath:    exe,
	}
}

func stageDarwinDMG(context.Context, string, string) (string, error) {
	return "", errors.New("DMG staging is only supported on macOS")
}

// ApplyAndRelaunch atomically replaces the running Linux binary via same-directory
// temporary file + os.Rename, then launches a detached shell helper that waits for
// the current process to exit before exec'ing the updated binary.
func ApplyAndRelaunch(stagedPath string, target Target, showWindow bool) error {
	if !target.CanReplace || target.ExePath == "" {
		return errors.New("current installation cannot be replaced automatically")
	}
	exe := target.ExePath
	tmp := exe + ".new"
	if err := CopyFile(stagedPath, tmp, 0o755); err != nil {
		return fmt.Errorf("copy new executable: %w", err)
	}
	if err := os.Rename(tmp, exe); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace executable: %w", err)
	}
	_ = os.RemoveAll(filepath.Dir(stagedPath))

	launchExe := exe
	if appImage := os.Getenv("APPIMAGE"); appImage != "" {
		if fi, err := os.Stat(appImage); err == nil && !fi.IsDir() {
			launchExe = appImage
		}
	}
	args := relaunchArgs(os.Args[1:], showWindow)
	script := linuxRelaunchScript(os.Getpid(), launchExe, args)
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// CleanupOld removes leftover .new / .old binaries created by prior updates.
func CleanupOld() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	_ = os.Remove(exe + ".new")
	_ = os.Remove(exe + ".old")
}
