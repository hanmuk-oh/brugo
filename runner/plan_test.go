package runner

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type planRun struct {
	steps []string // "rel#iteration status"
	res   []*Result
	done  PlanDone
}

func runPlanSync(t *testing.T, e *Engine, p Plan, onStart func(Canceler)) planRun {
	t.Helper()
	var out planRun
	ch := make(chan PlanDone, 1)
	ready := make(chan struct{})
	var c Canceler
	c = e.RunPlan(p, func(s Step) {
		<-ready
		if s.Result == nil {
			if onStart != nil {
				onStart(c)
			}
			return
		}
		state := "passed"
		switch {
		case s.Result.Skipped:
			state = "skipped"
		case !s.Result.Passed:
			state = "failed"
		}
		out.steps = append(out.steps, s.Rel+"#"+strconv.Itoa(s.Iteration)+" "+state)
		out.res = append(out.res, s.Result)
	}, func(d PlanDone) { ch <- d })
	close(ready)
	select {
	case out.done = <-ch:
	case <-time.After(60 * time.Second):
		t.Fatal("plan timed out")
	}
	return out
}

func planEngine(t *testing.T) (*Engine, string) {
	t.Helper()
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	srv := testServer()
	t.Cleanup(srv.Close)
	root := writeCollection(t, srv.URL)
	e := NewEngine(BruBin())
	t.Cleanup(e.Close)
	e.Open(root, "local")
	return e, root
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func scripted(name, script string) string {
	return "info:\n  name: " + name + "\n  type: http\n\nhttp:\n  method: POST\n  url: \"{{baseUrl}}/login\"\n\n" +
		"runtime:\n  scripts:\n    - type: after-response\n      code: |-\n        " + script + "\n"
}

func TestPlanOrderIterationsAndBail(t *testing.T) {
	e, root := planEngine(t)

	// The given order, not the collection's: me runs before login has set the token.
	p := Plan{Paths: []string{"me.yml", "login.yml"}, Iterations: 2}
	got := runPlanSync(t, e, p, nil)
	want := []string{"me.yml#0 failed", "login.yml#0 passed", "me.yml#1 passed", "login.yml#1 passed"}
	if !slices.Equal(got.steps, want) || got.done.Halt != "" || got.done.Error != "" {
		t.Fatalf("steps %v, done %+v", got.steps, got.done)
	}
	if got.done.Vars["token"] != "s3cret" {
		t.Errorf("vars %v", got.done.Vars)
	}
	if c := got.res[0].Checks; len(c) != 1 || !c[0].Assertion {
		t.Errorf("checks %+v", c)
	}

	e.ResetVars()
	p.StopOnFail = true
	got = runPlanSync(t, e, p, nil)
	if !slices.Equal(got.steps, []string{"me.yml#0 failed"}) || got.done.Halt != HaltFailure {
		t.Fatalf("bail: %v %+v", got.steps, got.done)
	}

	write(t, root, "count.yml", scripted("Count", `bru.setVar("seen", bru.runner.iterationIndex + "/" + bru.runner.totalIterations);`))
	got = runPlanSync(t, e, Plan{Paths: []string{"count.yml"}, Iterations: 3}, nil)
	if got.done.Vars["seen"] != "2/3" {
		t.Errorf("iteration seen by scripts: %v %+v", got.done.Vars["seen"], got.done)
	}
}

func TestPlanScriptsSteer(t *testing.T) {
	e, root := planEngine(t)
	write(t, root, "jump.yml", scripted("Jump", `bru.setNextRequest("Me");`))
	write(t, root, "stop.yml", scripted("Stop", `bru.runner.stopExecution();`))
	write(t, root, "skip.yml", "info:\n  name: Skip\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{baseUrl}}/me\"\n\n"+
		"runtime:\n  scripts:\n    - type: before-request\n      code: bru.runner.skipRequest();\n")

	got := runPlanSync(t, e, Plan{Paths: []string{"skip.yml", "jump.yml", "login.yml", "me.yml"}}, nil)
	want := []string{"skip.yml#0 skipped", "jump.yml#0 passed", "me.yml#0 failed"}
	if !slices.Equal(got.steps, want) {
		t.Fatalf("jump and skip: %v %+v", got.steps, got.done)
	}
	got = runPlanSync(t, e, Plan{Paths: []string{"stop.yml", "login.yml"}, Iterations: 2}, nil)
	if !slices.Equal(got.steps, []string{"stop.yml#0 passed"}) || got.done.Halt != HaltScript {
		t.Fatalf("stopExecution: %v %+v", got.steps, got.done)
	}
}

func TestPlanCancelDuringDelay(t *testing.T) {
	e, _ := planEngine(t)
	starts := 0
	t0 := time.Now()
	got := runPlanSync(t, e, Plan{Paths: []string{"login.yml", "me.yml"}, Delay: 30 * time.Second}, func(c Canceler) {
		starts++
		time.AfterFunc(500*time.Millisecond, c.Cancel)
	})
	if starts != 1 || got.done.Halt != HaltCancelled || time.Since(t0) > 15*time.Second {
		t.Fatalf("starts %d, %v, %+v after %v", starts, got.steps, got.done, time.Since(t0))
	}
}

func TestPlanTags(t *testing.T) {
	e, root := planEngine(t)
	write(t, root, "area/folder.yml", "info:\n  name: area\n  type: folder\n  tags:\n    - area\n")
	write(t, root, "area/a.yml", "info:\n  name: A\n  type: http\n  tags:\n    - smoke\n\nhttp:\n  method: GET\n  url: \"{{baseUrl}}/me\"\n")
	tags, err := e.Tags()
	if err != nil {
		t.Fatal(err)
	}
	list := tags["area/a.yml"]
	slices.Sort(list)
	if strings.Join(list, ",") != "area,smoke" || len(tags) != 1 {
		t.Fatalf("tags %v", tags)
	}
}

func TestPlanWithoutResidentEngine(t *testing.T) {
	if Native() {
		t.Skip("the Go engine has no bru CLI to fall back to")
	}
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	srv := testServer()
	defer srv.Close()
	root := writeCollection(t, srv.URL)
	t.Setenv("BRU_NODE", "/nonexistent/node")
	e := NewEngine(BruBin())
	defer e.Close()
	e.Open(root, "local")
	got := runPlanSync(t, e, Plan{Paths: []string{"me.yml", "login.yml"}, StopOnFail: true}, nil)
	if e.Resident() || got.done.Halt != HaltFailure || !slices.Equal(got.steps, []string{"me.yml#0 failed", "login.yml#0 skipped"}) {
		t.Fatalf("%v %+v", got.steps, got.done)
	}
}
