package runner

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed sidecar_plan.js
var sidecarPlanJS []byte

func init() { sidecarJS = append(slices.Clip(sidecarJS), sidecarPlanJS...) }

// DefaultConcurrency is how many requests of parallel folders run at once unless a plan says.
const DefaultConcurrency = 8

// Plan is what the Runner screen asks for.
type Plan struct {
	Paths      []string // requests, collection-relative, in the order to run them
	Delay      time.Duration
	Iterations int // the fallback engine runs one
	StopOnFail bool
	Prompts    map[string]string // answers for the `{{?name}}` variables
	// Parallel lists the folders (collection-relative, "" = the collection) whose requests and
	// subfolders all start together; every other folder runs them in order. Paths should be
	// Arrange'd. The fallback engine runs everything in order.
	Parallel    []string
	Concurrency int // requests in flight at once; 0 = DefaultConcurrency
}

// Arrange keeps each subfolder of a parallel folder in one piece, at the place of its first
// request: among siblings that start together order means nothing, but a subfolder split in two
// would run as two groups. Folders that run in order keep the order given.
func Arrange(paths, parallel []string) []string {
	if len(parallel) == 0 {
		return paths
	}
	type unit struct {
		child string // subfolder, "" for a request
		paths []string
	}
	var arrange func(paths []string, dir string) []string
	arrange = func(paths []string, dir string) []string {
		together := slices.Contains(parallel, dir)
		prefix := dir
		if prefix != "" {
			prefix += "/"
		}
		var units []*unit
		byChild := map[string]*unit{}
		for _, p := range paths {
			child, _, deeper := strings.Cut(strings.TrimPrefix(p, prefix), "/")
			if !deeper {
				child = ""
			}
			var u *unit
			switch {
			case child == "":
			case together:
				u = byChild[child]
			case len(units) > 0 && units[len(units)-1].child == child:
				u = units[len(units)-1]
			}
			if u == nil {
				u = &unit{child: child}
				units, byChild[child] = append(units, u), u
			}
			u.paths = append(u.paths, p)
		}
		out := make([]string, 0, len(paths))
		for _, u := range units {
			if u.child != "" {
				u.paths = arrange(u.paths, prefix+u.child)
			}
			out = append(out, u.paths...)
		}
		return out
	}
	return arrange(paths, "")
}

// Step reports one request of a plan: with a nil Result as it starts, then with its outcome.
type Step struct {
	Rel       string
	Iteration int // from 0
	Result    *Result
	// Slot pairs a result with its start, and Order sorts steps as the tree does however they
	// finish. Both are unset without the resident engine.
	Slot  int
	Order []int
}

// Why a plan ended before everything in it had run.
const (
	HaltCancelled = "cancelled"
	HaltFailure   = "failure" // StopOnFail
	HaltScript    = "script"  // bru.runner.stopExecution()
)

type PlanDone struct {
	Halt  string // "" = ran to the end
	Error string
	Log   string
	Vars  map[string]any
	Wall  time.Duration
	// Prompts means nothing was sent: these `{{?name}}`s need answers first.
	Prompts []string
}

// RunPlan runs the requests of p like `bru run` would: scripts may skip, jump
// (bru.setNextRequest) or stop. In parallel folders (see Plan.Parallel) setNextRequest from a
// direct request is ignored and jumps don't cross a parallel folder; stopping (StopOnFail,
// stopExecution) starts nothing new but lets what is in flight finish. step and done are called from background goroutines, done
// exactly once at the end. Without the resident engine the steps only arrive at the end.
func (e *Engine) RunPlan(p Plan, step func(Step), done func(PlanDone)) Canceler {
	run := &engineRun{}
	t0 := time.Now()
	// Every finished step goes into the devtools' network log.
	record, report := e.session.recording(func(string, *Result) {}), step
	step = func(s Step) {
		if s.Result != nil {
			record(s.Rel, s.Result)
		}
		report(s)
	}
	go func() {
		e.wait()
		e.mu.Lock()
		sc, root, env := e.sc, e.root, e.env
		var extra []string
		if e.globalEnv != "" {
			extra = []string{"--global-env", e.globalEnv, "--workspace-path", e.workspace}
		}
		e.mu.Unlock()

		if sc == nil || sc.isDead() {
			e.execPlan(run, root, env, p, extra, step, done)
			return
		}
		cancel := func() { sc.call(map[string]any{"op": "cancel"}, nil, nil) }
		if !run.setInner(func() {}) {
			done(PlanDone{Halt: HaltCancelled})
			return
		}
		run.setInner(cancel)
		msg := map[string]any{"op": "run", "plan": map[string]any{
			"paths": p.Paths, "delay": p.Delay.Milliseconds(), "iterations": p.Iterations, "bail": p.StopOnFail,
			"parallel": p.Parallel, "concurrency": p.Concurrency,
		}}
		if p.Prompts != nil {
			msg["prompts"] = p.Prompts
		}
		sc.call(msg,
			func(r reply) {
				var at struct {
					Rel       string `json:"rel"`
					Iteration int    `json:"iteration"`
					Index     int    `json:"iterationIndex"`
					Slot      int    `json:"slot"`
					Order     []int  `json:"order"`
				}
				if json.Unmarshal(r.Result, &at) != nil {
					return
				}
				if r.Event == "start" {
					// A cancel sent while the run was still queued behind another command was lost.
					if run.isCancelled() {
						cancel()
					}
					step(Step{Rel: at.Rel, Iteration: at.Iteration, Slot: at.Slot, Order: at.Order})
					return
				}
				if rel, res, err := ParseResult(r.Result); err == nil {
					step(Step{Rel: rel, Iteration: at.Index, Result: res, Slot: at.Slot, Order: at.Order})
				}
			},
			func(r reply) {
				var end struct {
					Halt string `json:"halt"`
				}
				_ = json.Unmarshal(r.raw, &end)
				d := PlanDone{Halt: end.Halt, Log: StripANSI(r.Log), Vars: r.Vars, Wall: time.Since(t0), Prompts: r.Prompts}
				switch {
				case r.Cancelled:
					d.Halt = HaltCancelled
				case r.Ok != nil && !*r.Ok:
					d.Error = r.Error
				}
				done(d)
			})
	}()
	return run
}

func (r *engineRun) isCancelled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cancelled
}

func (e *Engine) execPlan(run *engineRun, root, env string, p Plan, extra []string, step func(Step), done func(PlanDone)) {
	if !run.setInner(func() {}) {
		done(PlanDone{Halt: HaltCancelled})
		return
	}
	args := append([]string{}, p.Paths...)
	if p.Delay > 0 {
		args = append(args, "--delay", strconv.FormatInt(p.Delay.Milliseconds(), 10))
	}
	if p.StopOnFail {
		args = append(args, "--bail")
	}
	flags, environ := e.execPrefs()
	er := startExec(e.bru, root, env, "", false, append(append(args, extra...), flags...), environ, func(d Done) {
		e.session.text(d.Log)
		out := PlanDone{Log: d.Log, Wall: d.Wall}
		failed, skipped := false, false
		for _, rel := range p.Paths {
			if r := d.Results[rel]; r != nil {
				step(Step{Rel: rel, Result: r})
				failed = failed || (!r.Skipped && !r.Passed)
				skipped = skipped || r.Skipped
			}
		}
		switch {
		case run.isCancelled():
			out.Halt = HaltCancelled
		case d.Results == nil:
			out.Error = d.Summary
		case p.StopOnFail && failed && skipped:
			out.Halt = HaltFailure
		}
		done(out)
	})
	run.setInner(er.Cancel)
}

// Tags returns each request's tags as bru filters on them: its own and its folders'.
// Requests without any are left out.
func (e *Engine) Tags() (map[string][]string, error) {
	out, err := e.Call("tags", nil)
	if err != nil {
		return nil, err
	}
	tags := map[string][]string{}
	m, _ := out["tags"].(map[string]any)
	for rel, v := range m {
		list, _ := v.([]any)
		for _, t := range list {
			if s, ok := t.(string); ok {
				tags[rel] = append(tags[rel], s)
			}
		}
	}
	return tags, nil
}
