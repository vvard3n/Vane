//go:build darwin && cgo

package sysinfo

/*
#include <libproc.h>
#include <stdint.h>

static uint64_t vaneProcRSS(int pid) {
	struct proc_taskinfo info;
	int n = proc_pidinfo(pid, PROC_PIDTASKINFO, 0, &info, sizeof(info));
	if (n != (int)sizeof(info)) {
		return 0;
	}
	return (uint64_t)info.pti_resident_size;
}
*/
import "C"

import (
	"os"

	"golang.org/x/sys/unix"
)

func processTreeRSS() (uint64, bool) {
	root := os.Getpid()
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		rss := uint64(C.vaneProcRSS(C.int(root)))
		return rss, rss > 0
	}
	children := make(map[int][]int, len(all))
	for _, p := range all {
		pid := int(p.Proc.P_pid)
		ppid := int(p.Eproc.Ppid)
		children[ppid] = append(children[ppid], pid)
	}
	var total uint64
	for _, pid := range collectDescendants(root, children) {
		total += uint64(C.vaneProcRSS(C.int(pid)))
	}
	return total, total > 0
}
