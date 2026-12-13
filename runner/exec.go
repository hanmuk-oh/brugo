package runner

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// execRun spawns one `bru run` process (fallback engine).
type execRun struct {
	mu        sync.Mutex
	cmd       *exec.Cmd
	cancelled bool
}

func (r *execRun) Cancel() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cancelled = true
	if r.cmd != nil && r.cmd.Process != nil {
		// The whole process tree (bru is often a shell shim around node).
		killTree(r.cmd)
	}
}

var seq atomic.Uint64

// BruBin returns $BRU_BIN or "bru".
func BruBin() string {
	if b := os.Getenv("BRU_BIN"); b != "" {
		return b
	}
	return "bru"
}

func startExec(bru, root, env, target string, recursive bool, extra, environ []string, done func(Done)) *execRun {
	run := &execRun{}
	go func() {
		t0 := time.Now()
		report := filepath.Join(os.TempDir(), fmt.Sprintf("brugo-%d-%d.json", os.Getpid(), seq.Add(1)))
		defer os.Remove(report)

		args := []string{"run"}
		if target != "" {
			args = append(args, target)
		}
		if recursive {
			args = append(args, "-r")
		}
		if env != "" {
			args = append(args, "--env", env)
		}
		args = append(args, extra...)
		args = append(args, "--reporter-json", report)

		// Pdeathsig follows the thread that started bru, so keep it until bru is done.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		cmd := exec.Command(bru, args...)
		cmd.Dir = root
		if len(environ) > 0 {
			cmd.Env = append(os.Environ(), environ...)
		}
		ownGroup(cmd)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out

		run.mu.Lock()
		if run.cancelled {
			run.mu.Unlock()
			done(Done{Summary: "Cancelled", Wall: time.Since(t0)})
			return
		}
		err := cmd.Start()
		if err == nil {
			run.cmd = cmd
		}
		run.mu.Unlock()
		if err != nil {
			done(Done{Summary: fmt.Sprintf("Failed to start %q: %v", bru, err), Wall: time.Since(t0)})
			return
		}
		waitErr := cmd.Wait()

		d := Done{Log: StripANSI(out.String()), Wall: time.Since(t0)}
		if b, err := os.ReadFile(report); err == nil {
			d.Results, _ = ParseReport(b)
			d.Summary = Summarize(d.Results)
		} else {
			run.mu.Lock()
			cancelled := run.cancelled
			run.mu.Unlock()
			var ee *exec.ExitError
			switch {
			case cancelled:
				d.Summary = "Cancelled"
			case errors.As(waitErr, &ee):
				d.Summary = fmt.Sprintf("bru exited (%v) without a report — see Log", ee)
			default:
				d.Summary = "bru produced no report — see Log"
			}
		}
		done(d)
	}()
	return run
}
