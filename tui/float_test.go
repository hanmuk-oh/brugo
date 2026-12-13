package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestRunWindowWithDevtools(t *testing.T) {
	m, _ := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 36})
	m.setFocus(focusTree)
	press(m, "ctrl+p", "run collection", "enter")
	if _, ok := m.screen.(*runScreen); !ok {
		t.Fatalf("no runner: %T", m.screen)
	}
	wantOnScreen(t, m, "Run ·", "GET Health") // the tree shows behind the window
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 36})
	m.Update(tea.KeyPressMsg{Code: tea.KeyF12})
	if m.dock == nil || m.screen == nil {
		t.Fatalf("the drawer replaced the runner: %T", m.screen)
	}
	wantOnScreen(t, m, "Run ·", "Console", "Network")
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 36})
	if !m.dockFocus {
		t.Fatal("the drawer should have the keys")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModAlt})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModAlt})
	if !m.dockFocus {
		t.Fatal("Alt+Down does not go back in")
	}
	press(m, "esc")
	if m.dock != nil || m.screen == nil {
		t.Fatal("Esc in the drawer closes only the drawer")
	}
	press(m, "esc")
	if m.screen != nil {
		t.Fatal("runner still open")
	}
}
