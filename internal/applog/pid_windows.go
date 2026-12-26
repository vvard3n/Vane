//go:build windows

package applog

import (
	"errors"

	"golang.org/x/sys/windows"
)

const stillActive = 259

func pidState(pid int) int {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return procGone
		}
		return procUnknown
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return procUnknown
	}
	if code == stillActive {
		return procRuns
	}
	return procGone
}
