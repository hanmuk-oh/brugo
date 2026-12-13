package runner

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func varsByName(t *testing.T, list func() ([]RuntimeVar, error)) map[string]RuntimeVar {
	t.Helper()
	vars, err := list()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]RuntimeVar{}
	for _, v := range vars {
		out[v.Name] = v
	}
	return out
}

const setVarsRequest = `info:
  name: Set
  type: http
  seq: 3

http:
  method: POST
  url: "{{baseUrl}}/login"

runtime:
  scripts:
    - type: before-request
      code: bru.setVar("early", "multi\nline");
    - type: after-response
      code: |-
        bru.setVar("token", res.body.token);
        bru.setVar("user", { id: 7, tags: ["a"] });
        bru.setVar("count", 3);
`

func TestRuntimeVarsListDeleteClear(t *testing.T) {
	e, root := planEngine(t)
	if err := os.WriteFile(filepath.Join(root, "set.yml"), []byte(setVarsRequest), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := varsByName(t, e.RuntimeVars); len(got) != 0 {
		t.Fatalf("new collection has variables: %v", got)
	}
	stamp := e.VarsStamp()
	runSync(t, e, "set.yml", false)
	if e.VarsStamp() == stamp {
		t.Error("a send didn't change the stamp")
	}
	got := varsByName(t, e.RuntimeVars)
	want := map[string]RuntimeVar{
		"early": {Name: "early", Value: "multi\nline", Kind: "string"},
		"token": {Name: "token", Value: "s3cret", Kind: "string"},
		"user":  {Name: "user", Value: `{"id":7,"tags":["a"]}`, Kind: "object"},
		"count": {Name: "count", Value: "3", Kind: "number"},
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s = %+v, want %+v", name, got[name], w)
		}
	}
	left := varsByName(t, func() ([]RuntimeVar, error) { return e.DeleteRuntimeVar("token") })
	if _, ok := left["token"]; ok || len(left) != len(got)-1 {
		t.Fatalf("after delete: %v", left)
	}
	// The deletion is real: a request using the variable no longer gets it.
	if r := runSync(t, e, "me.yml", false).Results["me.yml"]; r == nil || r.Status != 401 {
		t.Fatalf("after deleting token: %+v", r)
	}
	if left := varsByName(t, e.ClearRuntimeVars); len(left) != 0 {
		t.Fatalf("after clear: %v", left)
	}
	// A listing asked for after a reset or another collection sees it.
	runSync(t, e, "set.yml", false)
	e.ResetVars()
	if got := varsByName(t, e.RuntimeVars); len(got) != 0 {
		t.Fatalf("after reset: %v", got)
	}
	runSync(t, e, "set.yml", false)
	e.Open(writeCollection(t, "http://127.0.0.1:1"), "local")
	if got := varsByName(t, e.RuntimeVars); len(got) != 0 {
		t.Fatalf("after switching collection: %v", got)
	}
}

func TestRuntimeVarsDuringARun(t *testing.T) {
	e, root := planEngine(t)
	if err := os.WriteFile(filepath.Join(root, "set.yml"), []byte(setVarsRequest), 0o644); err != nil {
		t.Fatal(err)
	}
	first := make(chan struct{}, 8)
	done := make(chan struct{})
	c := e.RunPlan(Plan{Paths: []string{"set.yml", "me.yml"}, Delay: 30 * time.Second}, func(s Step) {
		if s.Result != nil {
			first <- struct{}{}
		}
	}, func(PlanDone) { close(done) })
	select {
	case <-first:
	case <-time.After(60 * time.Second):
		t.Fatal("no result")
	}
	start := time.Now()
	if got := varsByName(t, e.RuntimeVars); got["token"].Value != "s3cret" || time.Since(start) > 10*time.Second {
		t.Errorf("during the run: %v after %s", got, time.Since(start))
	}
	c.Cancel()
	<-done
}

func TestRuntimeVarsWithoutResidentEngine(t *testing.T) {
	if Native() {
		t.Skip("the Go engine has no bru CLI to fall back to")
	}
	t.Setenv("BRU_NODE", "/nonexistent/node")
	e := NewEngine("/nonexistent/bru")
	defer e.Close()
	if _, err := e.RuntimeVars(); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("err = %v", err)
	}
}
