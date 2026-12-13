package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

func TestSearchInResponse(t *testing.T) {
	m, _ := setup(t)
	press(m, "ctrl+r")
	wait(t, m)
	press(m, "ctrl+f", "O")
	s := m.screen.(*respScreen)
	if len(s.matches) < 2 {
		t.Fatalf("matches %v", s.matches)
	}
	wantOnScreen(t, m, "1 of ")
	if !strings.Contains(m.render(), matchHere.Render("o")) {
		t.Fatalf("current match not highlighted: %q", m.render())
	}
	press(m, "enter")
	wantOnScreen(t, m, "2 of ")
	press(m, "up")
	wantOnScreen(t, m, "1 of ")
	press(m, "up") // wraps around
	if s.cur != len(s.matches)-1 {
		t.Fatalf("cur %d", s.cur)
	}
	click(t, m, "resp:next", 1, 0)
	if s.cur != 0 {
		t.Fatalf("cur %d", s.cur)
	}
	press(m, "zzz")
	wantOnScreen(t, m, "No matches")
	fits80(t, m)
	press(m, "esc") // closes the search
	if s.finding || m.screen == nil {
		t.Fatal("still searching")
	}
	press(m, "esc")
	if m.screen != nil {
		t.Fatal("still open")
	}
}

func TestSearchScrollsToAMatchInALongBody(t *testing.T) {
	m, _ := setup(t)
	body := strings.Repeat("filler\n", 500) + strings.Repeat("긴", 300) + "needle"
	m.results[m.cur] = &runner.Result{Status: 200, Body: body}
	press(m, "ctrl+f", "needle")
	wantOnScreen(t, m, "needle", "1 of 1")
	fits80(t, m)
	wantOnScreen(t, m, "needle")
}

func TestSaveResponseToFile(t *testing.T) {
	m, _ := setup(t)
	press(m, "ctrl+r")
	wait(t, m)
	to := filepath.Join(t.TempDir(), "out.json")
	press(m, "ctrl+f", "esc", "s")
	if m.modal == nil {
		t.Fatalf("no prompt: %s", m.status)
	}
	fits80(t, m)
	m.modalInput.SetValue(to)
	press(m, "enter")
	b, err := os.ReadFile(to)
	// The bytes as received, not the reindented text on screen.
	if err != nil || string(b) != `{"status":"ok","method":"GET","q":""}` {
		t.Fatalf("%q %v %s", b, err, m.status)
	}
	os.WriteFile(to, []byte("old"), 0o644)
	press(m, "s")
	m.modalInput.SetValue(to)
	press(m, "enter")
	wantOnScreen(t, m, "Replace")
	press(m, "n")
	if b, _ := os.ReadFile(to); string(b) != "old" {
		t.Fatalf("overwritten: %q", b)
	}
}

func TestSaveAsExampleSurvivesALaterSave(t *testing.T) {
	m, root := setup(t)
	press(m, "ctrl+r")
	wait(t, m)
	runTitle(t, m, "Save Response as Example…")
	wantOnScreen(t, m, "Save as example")
	m.modalInput.SetValue("Happy path")
	press(m, "enter")
	b, _ := os.ReadFile(filepath.Join(root, "health.yml"))
	if !strings.Contains(string(b), "Happy path") {
		t.Fatalf("status %q, file:\n%s", m.status, b)
	}
	m.url.SetValue("{{base}}/health?later=1")
	m.commitTyped()
	m.save(m.cur)
	b, _ = os.ReadFile(filepath.Join(root, "health.yml"))
	if !strings.Contains(string(b), "Happy path") || !strings.Contains(string(b), "later=1") {
		t.Fatalf("file:\n%s", b)
	}
}

func TestResponseViewCannotDriveTheTerminalAndButtonsOpenIt(t *testing.T) {
	m, _ := setup(t)
	m.open("evil.yml")
	press(m, "ctrl+r")
	wait(t, m)
	click(t, m, "respfind", 1, 0)
	if _, ok := m.screen.(*respScreen); !ok {
		t.Fatal("not opened")
	}
	if s := m.render(); strings.Contains(s, "\x1b]0;") || strings.Contains(s, "\x1b[2J") || strings.Contains(s, "\x07") {
		t.Fatalf("escape passed through: %q", s)
	}
	click(t, m, "resp:back", 1, 0)
	click(t, m, "resphistory", 1, 0)
	if _, ok := m.screen.(*sentScreen); !ok {
		t.Fatal("history not opened")
	}
}
