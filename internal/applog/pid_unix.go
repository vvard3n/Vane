//go:build !windows

package applog

import (
	"errors"
	"syscall"
)

func pidState(pid int) int {
	switch err := syscall.Kill(pid, 0); {
	case err == nil:
		return procRuns
	case errors.Is(err, syscall.ESRCH):
		return procGone
	default:
		return procUnknown
	}
}
