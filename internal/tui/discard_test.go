package tui

import "testing"

func TestDiscardUnsavedChanges(t *testing.T) {
	m, _ := setup(t)
	m.setFocus(focusURL)
	press(m, "?x=1")
	click(t, m, "discard", 1, 0)
	wantOnScreen(t, m, "Discard the changes")
	press(m, "n")
	if !m.doc().dirty() {
		t.Fatal("discarded without a yes")
	}
	click(t, m, "discard", 1, 0)
	press(m, "y")
	if m.doc().dirty() || m.url.Value() != "{{base}}/health" || m.doc().f.Params != "" {
		t.Fatalf("still %q %q", m.url.Value(), m.doc().f.Params)
	}

	m.setFocus(focusTree)
	press(m, "ctrl+p", ">collection settings", "enter")
	m.pane.setTab("Docs")
	press(m, "typed")
	click(t, m, "setdiscard", 1, 0)
	press(m, "y")
	if m.pane == nil || m.pane.dirty() {
		t.Fatal("settings still unsaved")
	}
}
