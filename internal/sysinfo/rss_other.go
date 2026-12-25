//go:build !darwin && !linux && !windows

package sysinfo

func processTreeRSS() (uint64, bool) { return 0, false }
