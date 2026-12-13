package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// ErrReadOnly is returned by file operations when the resident engine isn't available.
var ErrReadOnly = errors.New("editing needs the resident engine (bru internals not available)")

// Canceler stops an in-flight run.
type Canceler interface{ Cancel() }

// Engine runs requests. It starts the resident sidecar in the background and falls back to
// spawning `bru run` per run if the sidecar can't be started (e.g. bru internals changed).
type Engine struct {
	bru string

	mu       sync.Mutex
	sc       *sidecar
	fallback string        // reason, once the sidecar is unavailable
	ready    chan struct{} // closed once the latest start has settled
	closed   bool
	cliDir   string
	missing  Info // what was found when the sidecar could not be started
	root     string
	env      string

	workspace, globalEnv string

	prefs   *Prefs
	session session
}

func NewEngine(bru string) *Engine {
	e := &Engine{bru: bru, ready: make(chan struct{})}
	go e.start(e.ready)
	return e
}

func (e *Engine) start(ready chan struct{}) {
	defer close(ready)
	var (
		cli string
		sc  *sidecar
		err error
	)
	if Native() {
		sc, err = startNative()
	} else if cli, err = LocateCLI(e.bru); err == nil {
		sc, err = startSidecar(cli)
	}
	var missing Info
	if err != nil {
		missing = probe(e.bru, cli)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cliDir, e.missing = cli, missing
	if err != nil {
		debugf("resident engine unavailable, falling back to bru CLI: %v", err)
		e.fallback = err.Error()
		return
	}
	if e.closed {
		sc.close()
		return
	}
	debugf("resident engine ready (cli %s, bru %s)", cli, sc.version)
	e.sc = sc
	sc.listen(e.session.console)
	e.sendPrefs()
	if e.root != "" {
		sc.call(map[string]any{"op": "open", "root": e.root, "env": e.env}, nil, nil)
	}
	if e.globalEnv != "" {
		sc.call(e.globalEnvMsg(), nil, nil)
	}
}

// Restart stops the sidecar and starts a new one with the same collection, environments and
// preferences. Runtime variables, typed secrets, tokens and connections are lost with the old
// one. It does nothing while a start is still under way.
func (e *Engine) Restart() {
	e.mu.Lock()
	defer e.mu.Unlock()
	select {
	case <-e.ready:
	default:
		return
	}
	if e.closed {
		return
	}
	if e.sc != nil {
		e.sc.close()
	}
	e.sc, e.fallback = nil, ""
	e.ready = make(chan struct{})
	go e.start(e.ready)
}

// wait blocks until the engine has started or given up.
func (e *Engine) wait() {
	e.mu.Lock()
	ready := e.ready
	e.mu.Unlock()
	<-ready
}

// Status describes the active engine for the UI.
func (e *Engine) Status() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	select {
	case <-e.ready:
	default:
		return "starting engine…"
	}
	if e.sc != nil && !e.sc.isDead() {
		if Native() {
			return "brugo engine"
		}
		return "resident engine · bru " + e.sc.version
	}
	if e.fallback != "" {
		return "bru CLI per run (" + e.fallback + ")"
	}
	return "bru CLI per run (engine stopped)"
}

// Resident reports whether runtime variables persist between runs.
func (e *Engine) Resident() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sc != nil && !e.sc.isDead()
}

func (e *Engine) Open(root, env string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.root, e.env = root, env
	if e.sc != nil {
		e.sc.call(map[string]any{"op": "open", "root": root, "env": env}, nil, nil)
	}
}

func (e *Engine) SetEnv(env string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.env = env
	if e.sc != nil {
		e.sc.call(map[string]any{"op": "env", "env": env}, nil, nil)
	}
}

func (e *Engine) globalEnvMsg() map[string]any {
	return map[string]any{"op": "globalEnv", "workspace": e.workspace, "env": e.globalEnv}
}

// SetGlobalEnv selects a workspace environment ("" = none).
func (e *Engine) SetGlobalEnv(workspace, name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.workspace, e.globalEnv = workspace, name
	if e.sc != nil {
		e.sc.call(e.globalEnvMsg(), nil, nil)
	}
}

func (e *Engine) ResetVars() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sc != nil {
		e.sc.call(map[string]any{"op": "resetVars"}, nil, nil)
	}
}

type engineRun struct {
	mu        sync.Mutex
	cancelled bool
	inner     func()
}

func (r *engineRun) Cancel() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cancelled = true
	if r.inner != nil {
		r.inner()
	}
}

func (r *engineRun) setInner(f func()) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inner = f
	if r.cancelled {
		f()
	}
	return !r.cancelled
}

// Run executes target ("" = whole collection). onResult is called as each request finishes;
// done is called exactly once at the end. Both are called from background goroutines.
func (e *Engine) Run(target string, recursive bool, onResult func(string, *Result), done func(Done)) Canceler {
	return e.RunDraft(target, recursive, nil, onResult, done)
}

// RunDraft is Run with an optional unsaved request (filestore JSON) used instead of the file on
// disk for a single-request run. The fallback engine ignores the draft.
func (e *Engine) RunDraft(target string, recursive bool, draft map[string]any, onResult func(string, *Result), done func(Done)) Canceler {
	return e.RunPrompted(target, recursive, draft, nil, onResult, done)
}

// RunPrompted is RunDraft with answers for the `{{?name}}` variables.
func (e *Engine) RunPrompted(target string, recursive bool, draft map[string]any, prompts map[string]string, onResult func(string, *Result), done func(Done)) Canceler {
	run := &engineRun{}
	t0 := time.Now()
	onResult = e.session.recording(onResult)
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
			if !run.setInner(func() {}) {
				done(Done{Summary: "Cancelled"})
				return
			}
			flags, environ := e.execPrefs()
			er := startExec(e.bru, root, env, target, recursive, append(extra, flags...), environ, func(d Done) {
				e.session.text(d.Log)
				for k, v := range d.Results {
					onResult(k, v)
				}
				done(d)
			})
			run.setInner(er.Cancel)
			return
		}

		results := map[string]*Result{}
		var mu sync.Mutex
		// Cancelled while the engine was starting: it must not run against whatever is open now.
		if !run.setInner(func() { sc.call(map[string]any{"op": "cancel"}, nil, nil) }) {
			done(Done{Summary: "Cancelled"})
			return
		}
		msg := map[string]any{"op": "run", "target": target, "recursive": recursive}
		if draft != nil {
			msg["draft"] = draft
		}
		if prompts != nil {
			msg["prompts"] = prompts
		}
		sc.call(msg,
			func(r reply) {
				rel, res, err := ParseResult(r.Result)
				if err != nil {
					return
				}
				if !res.Skipped { // reported to the caller only, for the timeline
					mu.Lock()
					results[rel] = res
					mu.Unlock()
				}
				onResult(rel, res)
			},
			func(r reply) {
				mu.Lock()
				d := Done{Results: results, Log: StripANSI(r.Log), Wall: time.Since(t0), Vars: r.Vars, Prompts: r.Prompts}
				mu.Unlock()
				switch {
				case r.Cancelled:
					d.Summary = "Cancelled · " + Summarize(d.Results)
				case r.Ok != nil && !*r.Ok:
					d.Summary = "Error: " + r.Error
				default:
					d.Summary = Summarize(d.Results)
				}
				done(d)
			})
	}()
	return run
}

// Call runs a sidecar file operation synchronously and returns its reply fields.
func (e *Engine) Call(op string, args map[string]any) (map[string]any, error) {
	e.wait()
	e.mu.Lock()
	sc := e.sc
	e.mu.Unlock()
	if sc == nil || sc.isDead() {
		return nil, ErrReadOnly
	}
	msg := map[string]any{"op": op}
	for k, v := range args {
		msg[k] = v
	}
	ch := make(chan reply, 1)
	sc.call(msg, nil, func(r reply) { ch <- r })
	select {
	case r := <-ch:
		if r.Ok == nil || !*r.Ok {
			return nil, errors.New(r.Error)
		}
		out := map[string]any{}
		if len(r.raw) > 0 {
			if err := json.Unmarshal(r.raw, &out); err != nil {
				return nil, err
			}
		}
		return out, nil
	case <-time.After(15 * time.Second):
		return nil, fmt.Errorf("%s timed out", op)
	}
}

// Close stops the sidecar.
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	if e.sc != nil {
		e.sc.close()
	}
}

func (e *Engine) String() string { return fmt.Sprintf("Engine(%s)", e.Status()) }
