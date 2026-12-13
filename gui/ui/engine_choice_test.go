package ui

import (
	"os"
	"testing"

	"github.com/hanmuk-oh/brugo/runner"
)

func TestChooseEngine(t *testing.T) {
	t.Setenv("BRUGO_ENGINE", "")
	t.Cleanup(func() { runner.UseBrunoCLI(false) })
	h := newHarness(t) // neither node nor bru can be found
	u := h.u
	u.engine.Call("ping", nil)

	u.chooseEngine(1)
	h.answer("") // the running engine holds state, so it asks
	u.engine.Call("ping", nil)
	if u.cfg.Engine != "node" || u.engine.Info().State != runner.EnginePerRun {
		t.Fatalf("Bruno CLI: saved %q, %+v", u.cfg.Engine, u.engine.Info())
	}

	u.chooseEngine(0)
	u.engine.Call("ping", nil)
	if in := u.engine.Info(); u.cfg.Engine != "" || in.State != runner.EngineResident || in.PID != os.Getpid() {
		t.Fatalf("brugo engine: saved %q, %+v", u.cfg.Engine, in)
	}
}

func TestPerformanceCountsTheGoEngineOnce(t *testing.T) {
	d := &devtools{own: 100, ownLoad: 2, engineLoad: 2,
		engine: runner.Memory{RSS: 100, PID: os.Getpid()}}
	if mem, cpu, separate := d.totals(); mem != 100 || cpu != 2 || separate {
		t.Errorf("in process: %d %v %v", mem, cpu, separate)
	}
	d.engine = runner.Memory{RSS: 50, PID: os.Getpid() + 1}
	if mem, cpu, separate := d.totals(); mem != 150 || cpu != 4 || !separate {
		t.Errorf("Node process: %d %v %v", mem, cpu, separate)
	}
}
