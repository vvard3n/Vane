//go:build darwin

package sysinfo

import "os/exec"

func openPath(path string) error  { return exec.Command("/usr/bin/open", path).Start() }
func openURL(rawURL string) error { return exec.Command("/usr/bin/open", rawURL).Start() }
