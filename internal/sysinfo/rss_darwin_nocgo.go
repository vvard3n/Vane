//go:build darwin && !cgo

package sysinfo

func processTreeRSS() (uint64, bool) { return 0, false }
