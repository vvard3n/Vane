//go:build windows

package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// DetectTarget inspects the running Windows executable directory to see if it can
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

// ApplyAndRelaunch renames the running Windows executable to .old, moves the new
// binary into place (rolling back on error), and launches the updated process.
func ApplyAndRelaunch(stagedPath string, target Target, _ bool) error {
	if !target.CanReplace || target.ExePath == "" {
		return errors.New("current installation cannot be replaced automatically")
	}
	exe := target.ExePath
	oldPath := exe + ".old"
	_ = os.Remove(oldPath)

	swapSrc := stagedPath
	if filepath.Dir(stagedPath) != filepath.Dir(exe) {
		tmp := exe + ".new"
		if err := CopyFile(stagedPath, tmp, 0o755); err != nil {
			return fmt.Errorf("copy new executable: %w", err)
		}
		swapSrc = tmp
	}

	if err := os.Rename(exe, oldPath); err != nil {
		if swapSrc != stagedPath {
			_ = os.Remove(swapSrc)
		}
		return fmt.Errorf("backup running executable: %w", err)
	}
	if err := os.Rename(swapSrc, exe); err != nil {
		_ = os.Rename(oldPath, exe)
		if swapSrc != stagedPath {
			_ = os.Remove(swapSrc)
		}
		return fmt.Errorf("move updated executable into place: %w", err)
	}
	_ = os.RemoveAll(filepath.Dir(stagedPath))

	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Start()
}

// CleanupOld removes the leftover .old binary from the previous update.
func CleanupOld() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	_ = os.Remove(exe + ".old")
	_ = os.Remove(exe + ".new")
}
