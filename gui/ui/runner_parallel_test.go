package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"github.com/hanmuk-oh/brugo/internal/config"
)

func TestRunnerParallel(t *testing.T) {
	h := runnerHarness(t)
	u := h.u
	dir := t.TempDir()
	u.cfg = config.Load(dir)
	s := h.openRun("")
	u.toggleParallel("")
	u.toggleParallel("users")
	h.frame()
	if got := u.cfg.Parallel[u.col.Root]; !slices.Equal(got, []string{"", "users"}) {
		t.Fatalf("saved %v", got)
	}
	if p := u.screenPlan(); !slices.Equal(p.Parallel, []string{"", "users"}) || p.Concurrency != 8 {
		t.Fatalf("plan %+v", p)
	}
	s.concurrency.SetText("3")
	h.frame()
	if u.cfg.Concurrency != 3 || u.screenPlan().Concurrency != 3 {
		t.Fatalf("concurrency %d", u.cfg.Concurrency)
	}
	s.concurrency.SetText("0")
	if s.invalid() == "" {
		t.Fatal("0 parallel requests accepted")
	}
	s.concurrency.SetText("3")
	h.shot(t, "parallel-config")
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(67, 188)})
	h.shot(t, "parallel-tooltip")

	// Up and down take a request past a subfolder that stays together.
	order := s.chosen()
	health := s.picks[len(s.picks)-1]
	s.move(health, -1)
	if got := s.chosen(); got[0] != "health.yml" || len(got) != len(order) {
		t.Fatalf("moved: %v", got)
	}
	s.move(health, 1)
	if got := s.chosen(); !slices.Equal(got, order) {
		t.Fatalf("moved back: %v", got)
	}

	// The slowest request is first in the tree: rows keep that place although it finishes last.
	p := filepath.Join(u.col.Root, "users", "admin", "stats.yml")
	text := strings.Replace(read(t, p), "/stats", "/stats-late", 1) +
		"\nruntime:\n  scripts:\n    - type: before-request\n      code: await bru.sleep(700);\n"
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	s.iterations.SetText("2")
	h.frame()
	u.startPlan(u.screenPlan())
	h.finishRun()
	one := "Admin stats 200, List users 200, Get missing user 404, Health check 200"
	if got := rowNames(s.rows); got != one+", "+one {
		t.Fatalf("rows: %s (%s)", got, u.summary)
	}
	h.shot(t, "parallel-results")

	// Stopping early leaves the rows in tree order too.
	s.iterations.SetText("1")
	s.bail.Value = true
	s.concurrency.SetText("1")
	s.results = false
	h.frame()
	u.startPlan(u.screenPlan())
	h.finishRun()
	if got, want := rowNames(s.rows), "Admin stats 200, List users 200, Get missing user 404, Health check skipped"; got != want {
		t.Fatalf("bail: %s", got)
	}

	// The choice is remembered for the collection, whichever folder is run.
	u.closeRunner()
	u.runs = nil
	u.cfg = config.Load(dir)
	if s = h.openRun("users"); !s.parallel["users"] {
		t.Fatalf("forgotten: %v", s.parallel)
	}
}
