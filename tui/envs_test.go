package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func read(t *testing.T, root, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func openCommand(t *testing.T, m *Model, query string) {
	t.Helper()
	press(m, "ctrl+p", ">"+query, "enter")
	if m.screen == nil {
		t.Fatalf("no screen for %q: %q", query, m.status)
	}
}

func fits(t *testing.T, m *Model) {
	t.Helper()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	lines := strings.Split(m.render(), "\n")
	if len(lines) > 24 {
		t.Errorf("%d lines:\n%s", len(lines), shown(m))
	}
	for i, l := range lines {
		if w := lipgloss.Width(l); w > 80 {
			t.Errorf("line %d is %d wide", i, w)
		}
	}
}

func TestEnvEditorAddsEditsAndSaves(t *testing.T) {
	m, root := setup(t)
	openCommand(t, m, "environments")
	wantOnScreen(t, m, "local", "base")
	press(m, "a")
	press(m, "who", "tab", "me", "enter")
	press(m, "a", "pw", "tab", "hunter2", "tab", "tab", " ", "enter")
	if s := shown(m); strings.Contains(s, "hunter2") {
		t.Fatalf("secret shown:\n%s", s)
	}
	press(m, "v")
	wantOnScreen(t, m, "hunter2")
	press(m, "ctrl+s")
	text := read(t, root, "environments/local.yml")
	if !strings.Contains(text, "who") || !strings.Contains(text, "me") || strings.Contains(text, "hunter2") {
		t.Fatalf("%q\n%s", m.status, text)
	}
	if m.screen.(unsaved).dirty() {
		t.Fatal("still unsaved")
	}
	press(m, "esc")
	if m.screen != nil {
		t.Fatal("still open")
	}
	m.setFocus(focusURL)
	press(m, "?w={{who}}{{pw}}", "ctrl+r")
	wait(t, m)
	wantOnScreen(t, m, "w=mehunter2")
}

func TestEnvToggleRemoveAndUnsaved(t *testing.T) {
	m, root := setup(t)
	before := read(t, root, "environments/local.yml")
	openCommand(t, m, "environments")
	press(m, "tab", " ", "esc")
	wantOnScreen(t, m, "Discard")
	press(m, "n", "ctrl+q")
	wantOnScreen(t, m, "lose unsaved")
	press(m, "n")
	openCommand(t, m, "environments") // opening another screen must ask too
	wantOnScreen(t, m, "Discard")
	press(m, "n")
	if read(t, root, "environments/local.yml") != before {
		t.Fatal("written without saving")
	}
	press(m, "delete", "ctrl+s")
	if s := read(t, root, "environments/local.yml"); strings.Contains(s, "base") {
		t.Fatalf("not removed: %q\n%s", m.status, s)
	}
}

func TestEnvSaveConflictAsks(t *testing.T) {
	m, root := setup(t)
	openCommand(t, m, "environments")
	press(m, "tab", " ")
	other := "name: local\nvariables:\n  - name: other\n    value: x\n"
	write(t, root, "environments/local.yml", other)
	press(m, "ctrl+s")
	wantOnScreen(t, m, "Overwrite")
	press(m, "n")
	if read(t, root, "environments/local.yml") != other {
		t.Fatal("overwritten")
	}
}

func TestEnvCreateDuplicateRenameDelete(t *testing.T) {
	m, root := setup(t)
	openCommand(t, m, "environments")
	press(m, "n", "qa", "enter")
	read(t, root, "environments/qa.yml")
	press(m, "c")
	m.modalInput.SetValue("qa2")
	press(m, "enter")
	read(t, root, "environments/qa2.yml")
	press(m, "D", "y")
	if _, err := os.Stat(filepath.Join(root, "environments/qa2.yml")); !os.IsNotExist(err) {
		t.Fatalf("still there: %q", m.status)
	}
	s := m.screen.(*envScreen)
	s.show(0, "local")
	press(m, "R")
	m.modalInput.SetValue("home")
	press(m, "enter")
	if m.env() != "home" || s.name != "home" {
		t.Fatalf("env %q shown %q: %q", m.env(), s.name, m.status)
	}
}

func TestGlobalEnvEditor(t *testing.T) {
	ws := t.TempDir()
	write(t, ws, "workspace.yml", "opencollection: 1.0.0\ninfo:\n  name: ws\n  type: workspace\n")
	write(t, ws, "environments/shared.yml", "name: shared\nvariables:\n  - name: who\n    value: globe\n")
	t.Setenv("BRUGO_WORKSPACE", ws)
	m, _ := setup(t)
	openCommand(t, m, "environments")
	press(m, "]")
	wantOnScreen(t, m, "shared", "globe")
	press(m, "a", "extra", "tab", "1", "enter", "ctrl+s")
	if s := read(t, ws, "environments/shared.yml"); !strings.Contains(s, "extra") {
		t.Fatalf("%q\n%s", m.status, s)
	}
}

func TestEnvMouseAndFit(t *testing.T) {
	m, root := setup(t)
	click(t, m, "env", 2, 0)
	pickItem(t, m, 2)
	if _, ok := m.screen.(*envScreen); !ok {
		t.Fatalf("no editor")
	}
	fits(t, m)
	click(t, m, "envvar0", 1, 0) // the checkbox
	click(t, m, "envbtn:save", 1, 0)
	if s := read(t, root, "environments/local.yml"); !strings.Contains(s, "disabled: true") && !strings.Contains(s, "enabled: false") {
		t.Fatalf("%q\n%s", m.status, s)
	}
	click(t, m, "envbtn:add", 1, 0)
	fits(t, m)
	click(t, m, "form:cancel", 1, 0)
	click(t, m, "envbtn:close", 1, 0)
	if m.screen != nil {
		t.Fatal("still open")
	}
}
