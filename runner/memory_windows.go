package runner

import (
	"syscall"
	"time"
	"unsafe"
)

var getProcessMemoryInfo = syscall.NewLazyDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

// ResidentMemory is brugo's own working set in bytes, 0 if unknown.
func ResidentMemory() uint64 {
	var c struct {
		cb, pageFaults uint32
		peakWorkingSet, workingSet, peakPaged, paged, peakNonPaged, nonPaged,
		pagefile, peakPagefile uintptr
	}
	c.cb = uint32(unsafe.Sizeof(c))
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0
	}
	if ok, _, _ := getProcessMemoryInfo.Call(uintptr(self), uintptr(unsafe.Pointer(&c)), uintptr(c.cb)); ok == 0 {
		return 0
	}
	return uint64(c.workingSet)
}

// CPUTime is how long brugo has run on the processor, all threads together, 0 if unknown.
func CPUTime() time.Duration {
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0
	}
	var created, exited, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(self, &created, &exited, &kernel, &user) != nil {
		return 0
	}
	// These are spans, not dates: a count of 100 ns ticks.
	ticks := func(f syscall.Filetime) int64 { return int64(f.HighDateTime)<<32 | int64(f.LowDateTime) }
	return time.Duration(ticks(kernel)+ticks(user)) * 100
}
