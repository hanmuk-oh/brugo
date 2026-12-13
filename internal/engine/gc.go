package engine

import (
	"os"
	"runtime/debug"
	"sync"
)

// rnRunGC is the GOGC of a collection run. Every script gets a runtime of its own, which is
// garbage as soon as it is done: with little kept, the default collects far too often. 200 takes
// most of the CPU that a higher value would save, for much less memory.
const rnRunGC = 200

var rnGC struct {
	sync.Mutex
	runs, before int
}

// rnCollectLess raises GOGC until every caller has called its done. A GOGC the user set, and one
// already higher or off, is left alone.
func rnCollectLess() (done func()) {
	if os.Getenv("GOGC") != "" {
		return func() {}
	}
	rnGC.Lock()
	defer rnGC.Unlock()
	if rnGC.runs == 0 {
		rnGC.before = debug.SetGCPercent(rnRunGC)
		if rnGC.before < 0 || rnGC.before > rnRunGC {
			debug.SetGCPercent(rnGC.before)
		}
	}
	rnGC.runs++
	return func() {
		rnGC.Lock()
		defer rnGC.Unlock()
		if rnGC.runs--; rnGC.runs == 0 {
			debug.SetGCPercent(rnGC.before)
			// What the run left behind would otherwise stay until the next collection.
			debug.FreeOSMemory()
		}
	}
}
