package ui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// runnerHarness is a live collection with two folders, tags, a passing and a failing test.
func runnerHarness(t *testing.T) *harness {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			select {
			case <-r.Context().Done():
			case <-time.After(20 * time.Second):
			}
		}
		if r.URL.Path == "/missing" {
			w.WriteHeader(http.StatusNotFound)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + `","users":[{"id":1,"name":"Ada"},{"id":2,"name":"Grace"}]}`))
	}))
	t.Cleanup(srv.Close)
	h := liveHarness(t)
	request := func(rel, name, seq, url, tags, extra string) {
		body := "info:\n  name: " + name + "\n  type: http\n  seq: " + seq + "\n" + tags +
			"\nhttp:\n  method: GET\n  url: \"" + srv.URL + url + "\"\n" + extra
		p := filepath.Join(h.u.col.Root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ok := "\nruntime:\n  assertions:\n    - expression: res.status\n      operator: eq\n      value: \"200\"\n" +
		"  scripts:\n    - type: tests\n      code: |-\n        test(\"returns users\", () => { expect(res.body.users.length).to.equal(2); });\n"
	folder := filepath.Join(h.u.col.Root, "users")
	_ = os.MkdirAll(folder, 0o755)
	_ = os.WriteFile(filepath.Join(folder, "folder.yml"), []byte("info:\n  name: Users\n  type: folder\n  seq: 1\n"), 0o644)
	request("users/list.yml", "List users", "1", "/users", "  tags:\n    - smoke\n", ok)
	request("users/missing.yml", "Get missing user", "2", "/missing", "  tags:\n    - negative\n", ok)
	request("users/admin/stats.yml", "Admin stats", "1", "/stats", "  tags:\n    - smoke\n    - slowish\n", "")
	request("health.yml", "Health check", "1", "/health", "", ok)
	h.u.reload()
	h.frame()
	return h
}

// openRun opens the Runner as the menus do and waits for the tags.
func (h *harness) openRun(dir string) *runnerScreen {
	h.u.Run(dir, true)
	h.u.waitOps()
	h.frame()
	return h.u.runs
}

func (h *harness) finishRun() {
	h.u.WaitRun()
	h.u.waitOps()
	h.frame()
}

func rowNames(rows []*runRow) string {
	var out []string
	for _, r := range rows {
		_, _, status, _ := r.outcome()
		out = append(out, r.name+" "+status)
	}
	return strings.Join(out, ", ")
}

func TestRunnerScreen(t *testing.T) {
	h := runnerHarness(t)
	u := h.u
	h.press(key.NameReturn, key.ModShortcut|key.ModShift)
	u.waitOps()
	h.frame()
	s := u.runs
	if !u.runnerShown() || u.Running() || s.dir != "" {
		t.Fatalf("Ctrl+Shift+Enter must open the Runner without running: %+v", s)
	}
	all := []string{"users/admin/stats.yml", "users/list.yml", "users/missing.yml", "health.yml"}
	if got := s.chosen(); !slices.Equal(got, all) {
		t.Fatalf("chosen %v (%v)", got, s.tagsErr)
	}
	if got := s.allTags(); !slices.Equal(got, []string{"negative", "slowish", "smoke"}) {
		t.Fatalf("tags %v %v", got, s.tagsErr)
	}

	s.tagState["smoke"], s.tagState["slowish"] = tagInclude, tagExclude
	if got := s.chosen(); !slices.Equal(got, []string{"users/list.yml"}) {
		t.Fatalf("by tags: %v", got)
	}
	s.tagState["smoke"], s.tagState["slowish"] = tagAny, tagAny
	s.subfolders.Value = false
	if got := s.chosen(); !slices.Equal(got, []string{"health.yml"}) {
		t.Fatalf("without subfolders: %v", got)
	}
	s.subfolders.Value = true
	s.move(s.picks[3], -1)
	s.picks[0].on.Value = false
	u.reload() // the chosen order and ticks survive a reload
	h.frame()
	want := []string{"users/list.yml", "health.yml", "users/missing.yml"}
	if got := s.chosen(); !slices.Equal(got, want) {
		t.Fatalf("after reorder: %v", got)
	}
	h.shot(t, "runner-config")

	h.press(key.NameReturn, key.ModShortcut)
	if !u.Running() || !s.results {
		t.Fatal("Ctrl+Enter did not start the run")
	}
	h.finishRun()
	if got, want := rowNames(s.rows), "List users 200, Health check 200, Get missing user 404"; got != want {
		t.Fatalf("rows: %s (%s)", got, u.summary)
	}
	c := s.count()
	if c.passed != 2 || c.failed != 1 || c.skipped != 0 || c.tests != 3 || c.testsOK != 3 || c.asserts != 3 || c.assertsOK != 2 {
		t.Fatalf("count %+v", c)
	}
	if u.results["users/list.yml"] == nil || len(u.sends("users/list.yml")) != 1 || !strings.Contains(u.summary, "1 failed") {
		t.Fatalf("results must reach the rest of the app: %q", u.summary)
	}
	h.shot(t, "runner-results")
	s.filter = showFailed
	if got := rowNames(s.filtered()); got != "Get missing user 404" {
		t.Fatalf("failed filter: %s", got)
	}
	s.filter = showPassed
	if len(s.filtered()) != 2 {
		t.Fatalf("passed filter: %s", rowNames(s.filtered()))
	}
	s.filter = showAll
	h.press(key.NameDownArrow, 0)
	h.press(key.NameDownArrow, 0)
	h.press(key.NameDownArrow, 0)
	if s.selected != s.rows[2] || u.shownResult("users/missing.yml") != s.rows[2].result {
		t.Fatalf("selection: %+v", s.selected)
	}
	h.shot(t, "runner-detail")

	h.press(key.NameEscape, 0) // deselect
	h.press(key.NameEscape, 0) // close
	if u.runnerShown() {
		t.Fatal("Esc did not close the Runner")
	}
	h.shot(t, "runner-closed")

	s = h.openRun("users")
	if s.dir != "users" || s.results || len(s.chosen()) != 3 {
		t.Fatalf("folder: %+v %v", s.dir, s.chosen())
	}
	s.iterations.SetText("2")
	s.bail.Value = true
	h.frame()
	u.startPlan(u.screenPlan())
	h.finishRun()
	if got, want := rowNames(s.rows), "Admin stats 200, List users 200, Get missing user 404, "+
		"Admin stats skipped, List users skipped, Get missing user skipped"; got != want {
		t.Fatalf("bail: %s", got)
	}
	if s.done.Halt != runner.HaltFailure {
		t.Fatalf("halt %q", s.done.Halt)
	}
	h.shot(t, "runner-bail")

	s.bail.Value = false
	s.plan.StopOnFail = false
	u.runAgain()
	h.finishRun()
	if c := s.count(); c.passed != 4 || c.failed != 2 || c.skipped != 0 {
		t.Fatalf("run again: %+v %s", c, rowNames(s.rows))
	}
	s.selected = s.rows[4]
	h.shot(t, "runner-iterations")
	s.selected = nil
	s.results = false
	h.shot(t, "runner-folder-config")
}

func TestRunnerCancel(t *testing.T) {
	h := runnerHarness(t)
	u := h.u
	p := filepath.Join(u.col.Root, "health.yml")
	text := strings.Replace(read(t, p), "/health", "/slow", 1)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	s := h.openRun("")
	u.startPlan(u.screenPlan())
	for start := time.Now(); len(s.rows) < 4 || s.rows[3].result != nil; {
		select {
		case f := <-u.events:
			f()
		case <-time.After(10 * time.Millisecond):
		}
		if time.Since(start) > 15*time.Second {
			t.Fatalf("slow request never started: %s", rowNames(s.rows))
		}
	}
	h.shot(t, "runner-running")

	// Requests can be opened while a run is going.
	h.press(key.NameEscape, 0) // cancels first, like elsewhere
	h.finishRun()
	if s.running || s.done.Halt != runner.HaltCancelled || s.rows[3].result == nil || !s.rows[3].result.Skipped {
		t.Fatalf("cancel: %+v %s", s.done, rowNames(s.rows))
	}
	if !strings.HasPrefix(u.summary, "Cancelled") || !u.runnerShown() {
		t.Fatalf("summary %q", u.summary)
	}
	h.shot(t, "runner-cancelled")
}

func TestRunnerBrowsingDuringRun(t *testing.T) {
	h := runnerHarness(t)
	u := h.u
	s := h.openRun("")
	s.delay.SetText("20000")
	u.startPlan(u.screenPlan())
	u.closeRunner()
	h.frame()
	t0 := time.Now()
	h.open(t, "health.yml")
	if time.Since(t0) > 10*time.Second {
		t.Fatal("opening a request waited for the run")
	}
	u.run.Cancel()
	h.finishRun()
}

func TestRunAllHeadless(t *testing.T) {
	h := runnerHarness(t)
	h.u.RunAll()
	h.u.WaitRun()
	h.frame()
	if h.u.runnerShown() || h.u.Running() || len(h.u.results) != 4 {
		t.Fatalf("results %d (%s)", len(h.u.results), h.u.summary)
	}
}
