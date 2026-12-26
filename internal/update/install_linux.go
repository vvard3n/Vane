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
// temporary file + os.Rename, then launches the new process detached.
func ApplyAndRelaunch(stagedPath string, target Target, _ bool) error {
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

	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// CleanupOld is a no-op on Linux.
func CleanupOld() {}
