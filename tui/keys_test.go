package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestLetterShortcuts(t *testing.T) {
	m, _ := setup(t)
	m.setFocus(focusTree)

	press(m, "?")
	if !strings.Contains(shown(m), "Keyboard shortcuts") {
		t.Fatalf("no help:\n%s", shown(m))
	}
	press(m, "esc", "n")
	if m.modal == nil || !m.modal.input {
		t.Fatalf("n asks no name:\n%s", shown(m))
	}
	press(m, "esc", "/")
	if m.pal == nil {
		t.Fatal("/ opens no palette")
	}
	press(m, "esc", "2")
	if m.reqTab != m.tabs()[1] {
		t.Fatalf("tab = %q", m.reqTab)
	}

	// While typing, the letters are text.
	m.setFocus(focusURL)
	before := m.url.Value()
	press(m, "n?")
	if m.url.Value() != before+"n?" || m.screen != nil || m.modal != nil {
		t.Fatalf("url = %q", m.url.Value())
	}
}

// Alt+P steps through the open requests, so the collection's pages have their own key.
func TestCollectionPagesKey(t *testing.T) {
	m, _ := setup(t)
	m.showSettings("")
	m.focusPane()
	before := shown(m)
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModAlt})
	if shown(m) == before {
		t.Fatalf("Alt+C does nothing:\n%s", before)
	}
}

func TestPaletteStartsWithCommands(t *testing.T) {
	m, _ := setup(t)
	press(m, "ctrl+p")
	if m.pal.input.Value() != ">" || len(m.pal.shown) == 0 || m.pal.shown[0].request {
		t.Fatalf("%q", m.pal.input.Value())
	}
}

func TestTabMenuAndNewRequestKinds(t *testing.T) {
	m, root := setup(t)
	press(m, "esc", "n", "tab")
	wantOnScreen(t, m, "New GraphQL request")
	press(m, "Query", "enter")
	if b := read(t, root, "Query.yml"); !strings.Contains(b, "type: graphql") {
		t.Fatalf("%q", b)
	}
	m.selectPage("health.yml")
	m.pin("Query.yml")
	x, y := zoneXY(t, m, "page:0")
	m.Update(tea.MouseClickMsg{X: x + 1, Y: y, Button: tea.MouseRight})
	wantOnScreen(t, m, "Close others", "Close all")
}

func TestNumbersFollowTheFocus(t *testing.T) {
	m, _ := setup(t)
	m.setFocus(focusResp)
	tab := m.reqTab
	press(m, "2")
	if respTabs[m.resTab] != "Headers" || m.reqTab != tab {
		t.Fatalf("%s %s", respTabs[m.resTab], m.reqTab)
	}
	m.Update(tea.KeyPressMsg{Code: '3', Mod: tea.ModAlt})
	if respTabs[m.resTab] != "Tests" || m.reqTab != tab {
		t.Fatalf("%s %s", respTabs[m.resTab], m.reqTab)
	}
}

func TestResizeKeys(t *testing.T) {
	m, _ := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	m.setFocus(focusTree)
	before := m.layout()
	press(m, "+")
	if after := m.layout(); after.reqH <= before.reqH && after.reqW <= before.reqW {
		t.Fatalf("+ does not grow the request: %+v -> %+v", before, after)
	}
	press(m, "-", ">")
	if after := m.layout(); after.reqW >= before.reqW {
		t.Fatalf("> does not widen the tree: %+v -> %+v", before, after)
	}
}

// Tab indents in a text box, so Alt with an arrow is the way out of it.
func TestAltArrowsMoveTheFocus(t *testing.T) {
	m, _ := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m.setTab("Docs")
	m.setFocus(focusEditor)
	arrow := func(code rune, want focus) {
		t.Helper()
		m.Update(tea.KeyPressMsg{Code: code, Mod: tea.ModAlt})
		if m.focus != want {
			t.Fatalf("focus %d, want %d", m.focus, want)
		}
	}
	arrow(tea.KeyUp, focusURL)
	arrow(tea.KeyDown, focusEditor)
	arrow(tea.KeyDown, focusResp)
	arrow(tea.KeyLeft, focusTree)
	arrow(tea.KeyRight, focusEditor)
	if m.doc().f.Docs != "" {
		t.Fatalf("typed into the box: %q", m.doc().f.Docs)
	}
}

// The URL has the whole line up to the buttons.
func TestURLTakesItsRoom(t *testing.T) {
	m, _ := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.render()
	if m.url.Width() < 25 {
		t.Fatalf("URL box is %d wide:\n%s", m.url.Width(), shown(m))
	}
}

func TestTreePaging(t *testing.T) {
	m, _ := setup(t)
	m.setFocus(focusTree)
	vis := m.visible()
	press(m, "end")
	if m.sel != vis[len(vis)-1].Rel {
		t.Fatalf("end: %q", m.sel)
	}
	press(m, "home")
	if m.sel != vis[0].Rel {
		t.Fatalf("home: %q", m.sel)
	}
	press(m, "pgdown")
	if m.sel != vis[len(vis)-1].Rel { // fewer rows than a page
		t.Fatalf("pgdown: %q", m.sel)
	}
}

// Alt with a number picks a tab on the screens that have tabs too.
func TestNumberKeysOnScreens(t *testing.T) {
	m, _ := setup(t)
	alt := func(c rune) { m.Update(tea.KeyPressMsg{Code: c, Mod: tea.ModAlt}) }
	m.setFocus(focusTree)
	press(m, "c")
	s, ok := m.screen.(*codeScreen)
	if !ok {
		t.Fatalf("%T", m.screen)
	}
	alt('3')
	if s.lang != 2 {
		t.Fatalf("code language %d", s.lang)
	}
	press(m, "esc")
	m.openDevtools(false)
	alt('2')
	if !m.dock.network {
		t.Fatal("not on Network")
	}
}
