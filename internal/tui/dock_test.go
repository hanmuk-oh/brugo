package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestDevtoolsDrawer(t *testing.T) {
	m, _ := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.setFocus(focusTree)
	above := m.layout().mainH
	press(m, "`")
	l := m.layout()
	if m.screen != nil || l.dockH == 0 || l.mainH+l.dockH != above {
		t.Fatalf("no drawer: %+v", l)
	}
	wantOnScreen(t, m, "GET Health", "Send ^R", "Console", "Network") // the request stays in sight
	fits(t, m)
	press(m, "tab")
	if !m.dock.network {
		t.Fatal("Tab does not switch")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModAlt})
	if m.dockFocus || m.dock == nil {
		t.Fatal("Alt+Up should leave it open")
	}
	m.setFocus(focusTree)
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModAlt})
	if !m.dockFocus {
		t.Fatal("Alt+Down from the tree does not go back in")
	}
	m.dockFocus = false
	m.setFocus(focusURL)
	for range 3 { // URL, request, response, then the drawer
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModAlt})
	}
	if !m.dockFocus {
		t.Fatalf("not in the drawer: focus %d", m.focus)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF12})
	if m.dock != nil || m.layout().mainH != m.h-2 {
		t.Fatal("still open")
	}

	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20}) // too short for a drawer
	m.openDevtools(false)
	if m.screen == nil || m.dock != nil {
		t.Fatal("a short window shows it whole")
	}
}
