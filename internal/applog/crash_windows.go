//go:build windows

package applog

import (
	"os"
	"runtime/debug"
	"sync"

	"golang.org/x/sys/windows"
)

var (
	errOnce sync.Once
	errNone bool
	errWas  windows.Handle
	errMu   sync.Mutex
	errDup  windows.Handle
)

func stderrless() bool {
	errOnce.Do(func() {
		h, err := windows.GetStdHandle(windows.STD_ERROR_HANDLE)
		errWas = h
		if err != nil || h == 0 || h == windows.InvalidHandle {
			errNone = true
			return
		}
		switch t, err := windows.GetFileType(h); {
		case err != nil || t == windows.FILE_TYPE_UNKNOWN:
			errNone = true
		case t == windows.FILE_TYPE_CHAR:
			var mode uint32
			errNone = windows.GetConsoleMode(h, &mode) != nil
		}
	})
	return errNone
}

func crashTo(f *os.File) {
	if !stderrless() {
		_ = debug.SetCrashOutput(f, debug.CrashOptions{})
		return
	}
	errMu.Lock()
	defer errMu.Unlock()
	_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
	next, dup := errWas, windows.Handle(0)
	if f != nil {
		p := windows.CurrentProcess()
		if err := windows.DuplicateHandle(p, windows.Handle(f.Fd()), p, &dup, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
			_ = debug.SetCrashOutput(f, debug.CrashOptions{})
			dup = 0
		} else {
			next = dup
		}
	}
	_ = windows.SetStdHandle(windows.STD_ERROR_HANDLE, next)
	if errDup != 0 {
		_ = windows.CloseHandle(errDup)
	}
	errDup = dup
}
