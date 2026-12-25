//go:build windows

package sysinfo

import "golang.org/x/sys/windows"

func openPath(path string) error  { return shellOpen(path) }
func openURL(rawURL string) error { return shellOpen(rawURL) }

func shellOpen(target string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}
