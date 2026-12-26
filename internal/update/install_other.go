//go:build !darwin && !windows && !linux

package update

import (
	"context"
	"errors"
)

// DetectTarget returns a conservative non-replaceable target on unsupported platforms.
func DetectTarget() Target {
	return Target{CanReplace: false, Stuck: "dev"}
}

func stageDarwinDMG(context.Context, string, string) (string, error) {
	return "", errors.New("DMG staging is only supported on macOS")
}

// ApplyAndRelaunch is unsupported on this platform.
func ApplyAndRelaunch(string, Target, bool) error {
	return errors.New("automatic self-update is not supported on this platform")
}

// CleanupOld is a no-op on unsupported platforms.
func CleanupOld() {}
