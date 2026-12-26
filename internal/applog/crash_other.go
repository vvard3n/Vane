//go:build !windows

package applog

import (
	"os"
	"runtime/debug"
)

func crashTo(f *os.File) { _ = debug.SetCrashOutput(f, debug.CrashOptions{}) }
