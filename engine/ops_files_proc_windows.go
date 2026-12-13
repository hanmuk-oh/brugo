package engine

import (
	"syscall"
	"time"
	"unsafe"
)

var statsMemoryInfo = syscall.NewLazyDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

// statsProcess is this process's working set in bytes and processor time, 0 where unknown.
func statsProcess() (rss uint64, cpu time.Duration) {
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, 0
	}
	var c struct {
		cb, pageFaults uint32
		peakWorkingSet, workingSet, peakPaged, paged, peakNonPaged, nonPaged,
		pagefile, peakPagefile uintptr
	}
	c.cb = uint32(unsafe.Sizeof(c))
	if ok, _, _ := statsMemoryInfo.Call(uintptr(self), uintptr(unsafe.Pointer(&c)), uintptr(c.cb)); ok != 0 {
		rss = uint64(c.workingSet)
	}
	var created, exited, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(self, &created, &exited, &kernel, &user) == nil {
		// These are spans, not dates: counts of 100 ns ticks.
		ticks := func(f syscall.Filetime) int64 { return int64(f.HighDateTime)<<32 | int64(f.LowDateTime) }
		cpu = time.Duration(ticks(kernel)+ticks(user)) * 100
	}
	return rss, cpu
}
