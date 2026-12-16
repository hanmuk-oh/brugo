package tui

import (
	"slices"
	"strings"
	"testing"
)

func TestEditorCommand(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "nano -w")
	for _, c := range []struct {
		pref string
		want []string
	}{
		{"", []string{"nano", "-w"}},
		{"code", []string{"code", "--wait"}},
		{"code -w", []string{"code", "-w"}},
		{`"/opt/My Editor/ed" -x`, []string{"/opt/My Editor/ed", "-x"}},
	} {
		if got := editorCommand(c.pref); !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.pref, got, c.want)
		}
	}
}

func TestEditorPreference(t *testing.T) {
	m, _ := setup(t)
	m.openPrefs()
	for range prefList() {
		press(m, "down")
	}
	press(m, "enter", "down", "enter") // the second choice is VS Code
	if m.cfg.Prefs.Editor != "code --wait" {
		t.Fatalf("editor = %q", m.cfg.Prefs.Editor)
	}
	if !strings.Contains(shown(m), "VS Code") {
		t.Fatalf("the row does not name the editor:\n%s", shown(m))
	}
	// "Other command…" asks for one.
	press(m, "enter")
	for range editorChoices() {
		press(m, "down")
	}
	press(m, "enter")
	if m.modal == nil || !m.modal.input {
		t.Fatalf("no question for the command:\n%s", shown(m))
	}
}
