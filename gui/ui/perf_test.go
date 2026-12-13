package ui

import (
	"runtime"
	"testing"
	"time"

	"github.com/hanmuk-oh/brugo/runner"
)

func TestMeasureCPU(t *testing.T) {
	var d devtools
	at := time.Now()
	d.measureCPU(at, time.Second, runner.Memory{PID: 7, CPU: 2_000_000})
	if d.ownLoad >= 0 || d.engineLoad >= 0 {
		t.Fatalf("one sample gave a load: %v %v", d.ownLoad, d.engineLoad)
	}
	// Over a second: one processor fully busy for brugo, half of one for the engine.
	d.measureCPU(at.Add(time.Second), 2*time.Second, runner.Memory{PID: 7, CPU: 2_500_000})
	n := float64(runtime.NumCPU())
	if d.ownLoad != 100/n || d.engineLoad != 50/n {
		t.Fatalf("loads %v %v on %v processors", d.ownLoad, d.engineLoad, n)
	}
	// A restarted engine counts from nothing again.
	d.measureCPU(at.Add(2*time.Second), 2*time.Second, runner.Memory{PID: 8, CPU: 1000})
	if d.ownLoad != 0 || d.engineLoad >= 0 {
		t.Fatalf("after a restart: %v %v", d.ownLoad, d.engineLoad)
	}
}
