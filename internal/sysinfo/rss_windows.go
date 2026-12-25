//go:build windows

package sysinfo

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

var k32GetProcessMemoryInfo = windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

func processTreeRSS() (uint64, bool) {
	root := os.Getpid()
	children := map[int][]int{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err == nil {
		var pe windows.ProcessEntry32
		pe.Size = uint32(unsafe.Sizeof(pe))
		if err := windows.Process32First(snap, &pe); err == nil {
			for {
				children[int(pe.ParentProcessID)] = append(children[int(pe.ParentProcessID)], int(pe.ProcessID))
				if err := windows.Process32Next(snap, &pe); err != nil {
					break
				}
			}
		}
		_ = windows.CloseHandle(snap)
	}

	var total uint64
	for _, pid := range collectDescendants(root, children) {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if err != nil {
			continue
		}
		var c processMemoryCounters
		c.cb = uint32(unsafe.Sizeof(c))
		ok, _, _ := k32GetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&c)), uintptr(c.cb))
		_ = windows.CloseHandle(h)
		if ok != 0 {
			total += uint64(c.workingSetSize)
		}
	}
	return total, total > 0
}
