package engine

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// statsProcess is this process's resident bytes and processor time, 0 where unknown.
func statsProcess() (rss uint64, cpu time.Duration) {
	if b, err := os.ReadFile("/proc/self/statm"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 1 {
			pages, _ := strconv.ParseUint(f[1], 10, 64)
			rss = pages * uint64(os.Getpagesize())
		}
	}
	var u syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &u) == nil {
		cpu = time.Duration(u.Utime.Nano() + u.Stime.Nano())
	}
	return rss, cpu
}
