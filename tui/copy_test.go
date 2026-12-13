package tui

import (
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// Copy takes the tab that is shown, not always the body.
func TestCopyFollowsTheTab(t *testing.T) {
	m, _ := setup(t)
	press(m, "ctrl+r")
	wait(t, m)
	m.setFocus(focusResp)
	copied := func() string {
		cmd := m.copyBody()
		if cmd == nil {
			t.Fatal(m.status)
		}
		return fmt.Sprint(cmd())
	}
	body := copied()
	m.Update(tea.KeyPressMsg{Code: '2', Mod: tea.ModAlt})
	if h := copied(); h == body || m.status != "Copied the response headers" {
		t.Fatalf("%q %q", m.status, h)
	}
}

// Alt+Y takes the URL or the request tab while the request has the focus.
func TestCopyFromTheRequest(t *testing.T) {
	m, _ := setup(t)
	copied := func() string {
		_, cmd := m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModAlt})
		if cmd == nil {
			return ""
		}
		return fmt.Sprint(cmd())
	}
	m.setFocus(focusURL)
	if got := copied(); got != "{{base}}/health" {
		t.Fatalf("%q %q", got, m.status)
	}
	m.setTab("Docs")
	m.doc().f.Docs = "the docs"
	m.showDoc()
	m.setFocus(focusEditor)
	if got := copied(); got != "the docs" || m.status != "Copied Docs" {
		t.Fatalf("%q %q", got, m.status)
	}
}
