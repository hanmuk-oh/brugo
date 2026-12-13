package ui

import (
	"runtime/debug"
	"time"
)

// The runtime holds on to freed pages for minutes. Once the window has been still for a while
// they are handed back to the system.

const restAfter = 20 * time.Second

type rester struct{ timer *time.Timer }

// drawn is told of each frame. A still window draws none.
func (r *rester) drawn() {
	if r.timer == nil {
		r.timer = time.AfterFunc(restAfter, func() {
			debug.FreeOSMemory()
		})
	} else {
		r.timer.Reset(restAfter)
	}
}
