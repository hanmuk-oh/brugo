package ui

import (
	"runtime"
	"testing"
	"time"
)

func TestMeasureCPU(t *testing.T) {
	var d devtools
	at := time.Now()
	d.measureCPU(at, time.Second)
	if d.ownLoad >= 0 {
		t.Fatalf("one sample gave a load: %v", d.ownLoad)
	}
	// Over a second, one processor fully busy.
	d.measureCPU(at.Add(time.Second), 2*time.Second)
	if n := float64(runtime.NumCPU()); d.ownLoad != 100/n {
		t.Fatalf("load %v on %v processors", d.ownLoad, n)
	}
}
