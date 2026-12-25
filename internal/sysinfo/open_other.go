//go:build !darwin && !windows

package sysinfo

import "os/exec"

func openPath(path string) error  { return exec.Command("xdg-open", path).Start() }
func openURL(rawURL string) error { return exec.Command("xdg-open", rawURL).Start() }
