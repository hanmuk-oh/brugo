package engine

import (
	"runtime/debug"
	"testing"
)

// Two sessions can run at once: the setting goes back when the last one is over.
func TestOverlappingRunsShareTheGCSetting(t *testing.T) {
	t.Setenv("GOGC", "")
	before := debug.SetGCPercent(50)
	t.Cleanup(func() { debug.SetGCPercent(before) })
	current := func() int {
		p := debug.SetGCPercent(100)
		debug.SetGCPercent(p)
		return p
	}

	first, second := rnCollectLess(), rnCollectLess()
	first()
	if got := current(); got != 200 {
		t.Errorf("with one run left: %d, want 200", got)
	}
	second()
	if got := current(); got != 50 {
		t.Errorf("after both: %d, want 50", got)
	}
}
