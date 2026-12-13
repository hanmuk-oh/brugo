package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/hanmuk-oh/brugo/config"
	"github.com/hanmuk-oh/brugo/runner"
)

type harness struct {
	u      *UI
	router input.Router
	ops    op.Ops
	held   bool
}

func newHarness(t testing.TB) *harness {
	t.Helper()
	t.Setenv("BRU_NODE", "/nonexistent/node") // no sidecar needed for UI tests
	e := runner.NewEngine("/nonexistent/bru")
	t.Cleanup(e.Close)
	h := &harness{u: New(NewTheme(), e, filepath.Join("..", "..", "examples", "sample-api"), nil, nil)}
	h.frame()
	return h
}

func (h *harness) frame() {
	h.ops.Reset()
	gtx := layout.Context{
		Ops:         &h.ops,
		Now:         time.Now(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1200, 800)),
		Source:      h.router.Source(),
	}
	h.u.Layout(gtx)
	h.router.Frame(gtx.Ops)
}

func (h *harness) press(name key.Name, mods key.Modifiers) {
	h.router.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	h.frame()
}

func TestOpensSampleAndSelectsFirstRequest(t *testing.T) {
	h := newHarness(t)
	if h.u.col == nil || h.u.col.Name != "Sample API" {
		t.Fatalf("collection not opened: %+v", h.u.col)
	}
	if h.u.selected != "auth/login.yml" {
		t.Errorf("selected = %q", h.u.selected)
	}
	if h.u.env() != "local" {
		t.Errorf("default env = %q, want local", h.u.env())
	}
}

func TestArrowKeysMoveSelection(t *testing.T) {
	h := newHarness(t)
	h.press(key.NameDownArrow, 0)
	if h.u.selected != "users" {
		t.Fatalf("after ↓ selected = %q, want users", h.u.selected)
	}
	h.press(key.NameUpArrow, 0)
	if h.u.selected != "auth/login.yml" {
		t.Fatalf("after ↑ selected = %q", h.u.selected)
	}
}

func TestCollapsedFolderHidesChildren(t *testing.T) {
	h := newHarness(t)
	before := len(h.u.visible())
	h.u.collapsed["users"] = true
	after := len(h.u.visible())
	if before-after != 7 { // Admin, User stats + 5 requests
		t.Fatalf("visible %d -> %d", before, after)
	}
}

func TestFilterShowsMatchingRequestsOnly(t *testing.T) {
	h := newHarness(t)
	h.u.filter.SetText("user")
	for _, i := range h.u.visible() {
		if h.u.col.Nodes[i].IsDir {
			t.Fatalf("folder %q shown while filtering", h.u.col.Nodes[i].Name)
		}
	}
	if n := len(h.u.visible()); n != 11 { // the OAuth samples match by URL (userinfo)
		t.Fatalf("filter 'user' matched %d, want 11", n)
	}
}

func TestCtrlEnterStartsRun(t *testing.T) {
	h := newHarness(t)
	h.press(key.NameReturn, key.ModShortcut)
	if !h.u.Running() {
		t.Fatal("Ctrl+Enter did not start a run")
	}
	h.u.WaitRun() // fallback engine with a bogus bru binary fails fast
	if h.u.Running() {
		t.Fatal("run did not finish")
	}
	if h.u.tab != TabLog && !runner.Native() { // the Go engine runs without bru
		t.Errorf("a run with no results should switch to the Log tab")
	}
}

func TestOpeningAnotherCollectionDropsOldRun(t *testing.T) {
	h := newHarness(t)
	h.press(key.NameReturn, key.ModShortcut)
	done := h.u.runDone
	h.u.filter.SetText("user")
	h.u.Open(filepath.Join("..", "..", "examples", "sample-api"))
	<-done
	h.frame()
	if h.u.Running() || h.u.summary != "" || h.u.log != "" || h.u.filter.Text() != "" {
		t.Fatalf("stale run leaked: running=%v summary=%q log=%q", h.u.Running(), h.u.summary, h.u.log)
	}
}

func TestGlobalEnvironmentSelection(t *testing.T) {
	ws := t.TempDir()
	for _, f := range []string{"workspace.yml", "environments/dev.yml", "environments/prod.yml"} {
		p := filepath.Join(ws, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("BRUGO_WORKSPACE", ws)
	h := newHarness(t)
	if len(h.u.globalEnvs) != 2 || h.u.globalEnv() != "" {
		t.Fatalf("globals=%v selected=%q", h.u.globalEnvs, h.u.globalEnv())
	}
	h.u.setGlobalEnv(1)
	h.u.Open(filepath.Join("..", "..", "examples", "sample-api"))
	if h.u.globalEnv() != "prod" {
		t.Errorf("selection lost on reopen: %q", h.u.globalEnv())
	}
	h.u.colDD.open = true
	h.frame()
	h.press(key.NameEscape, 0)
	if h.u.colDD.open {
		t.Error("Esc did not close the dropdown")
	}
}

func TestSelectionsAreRememberedPerCollection(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BRU_NODE", "/nonexistent/node")
	e := runner.NewEngine("/nonexistent/bru")
	t.Cleanup(e.Close)
	sample := filepath.Join("..", "..", "examples", "sample-api")

	u := New(NewTheme(), e, sample, nil, config.Load(dir))
	u.setEnv(-1)
	again := New(NewTheme(), e, sample, nil, config.Load(dir))
	if again.env() != "" {
		t.Errorf("env = %q, want the remembered 'none'", again.env())
	}
	// Started from somewhere without a collection: the last one comes back.
	elsewhere := New(NewTheme(), e, ".", nil, config.Load(dir))
	if elsewhere.col == nil || elsewhere.col.Name != "Sample API" {
		t.Fatalf("last collection not reopened: %+v", elsewhere.col)
	}
}
