package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveReport(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	h := runnerHarness(t)
	u := h.u
	u.openRunner("")
	h.frame()
	u.startPlan(u.screenPlan())
	for u.run != nil {
		(<-u.events)()
	}
	h.frame()
	// The failed response is not the one on screen, so its body is on disk.
	for _, row := range u.runs.rows {
		if !row.result.Passed {
			row.result.Body += strings.Repeat(" ", smallBody)
			row.result.Raw = row.result.Body
			u.bodies.park(row.result)
			if !row.result.Away {
				t.Fatal("the body is still in memory")
			}
		}
	}
	u.saveReport()
	if u.modal == nil || !strings.HasPrefix(u.modal.field.Text(), os.Getenv("HOME")) || !strings.HasSuffix(u.modal.field.Text(), ".html") {
		t.Fatalf("default path: %+v", u.modal)
	}
	to := filepath.Join(os.Getenv("HOME"), "run.html")
	opened := stubOpen(t)
	h.answer(to)
	u.waitOps()
	if *opened != to {
		t.Errorf("opened %q, want the saved report", *opened)
	}
	page := read(t, to)
	for _, want := range []string{"3 passed", "1 failed", "List users", "Get missing user", "res.status", "/missing", "Grace"} {
		if !strings.Contains(page, want) {
			t.Errorf("the report lacks %q (%s)", want, u.summary)
		}
	}
	if n := strings.Count(page, "<details"); n != 1 {
		t.Errorf("%d requests carry content, want the failed one", n)
	}
	for _, row := range u.runs.rows {
		if !row.result.Passed && !row.result.Away {
			t.Error("the body read for the report stayed in memory")
		}
	}
}

func stubOpen(t *testing.T) *string {
	var opened string
	was := openFile
	openFile = func(path string) error { opened = path; return nil }
	t.Cleanup(func() { openFile = was })
	return &opened
}

func TestSaveReportThroughTheSystemDialog(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	to := filepath.Join(home, "picked.html")
	var offered string
	cancel := true
	was := saveDialog
	saveDialog = func(_ uintptr, _, path string) (string, bool, error) {
		offered = path
		if cancel {
			return "", false, nil
		}
		return to, true, nil
	}
	t.Cleanup(func() { saveDialog = was })
	opened := stubOpen(t)

	h := runnerHarness(t)
	u := h.u
	u.openRunner("")
	h.frame()
	u.startPlan(u.screenPlan())
	for u.run != nil {
		(<-u.events)()
	}
	save := func() {
		u.saveReport()
		for u.picking {
			(<-u.events)()
		}
		u.waitOps()
	}

	save()
	if !strings.HasPrefix(offered, home) || !strings.HasSuffix(offered, ".html") || u.modal != nil || *opened != "" {
		t.Fatalf("cancelled: offered %q, opened %q, modal %v", offered, *opened, u.modal != nil)
	}
	cancel = false
	save()
	if !strings.Contains(read(t, to), "3 passed") || *opened != to {
		t.Fatalf("saved and opened %q: %s", *opened, u.summary)
	}
}
