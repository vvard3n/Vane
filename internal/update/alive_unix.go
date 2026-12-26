//go:build !windows

package update

import (
	"errors"
	"syscall"
)

// Alive reports whether the process with pid is still running.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || !errors.Is(err, syscall.ESRCH)
}
