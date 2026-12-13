package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestLayoutTogglesBetweenStackedAndSideBySide(t *testing.T) {
	m, _ := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	below := func() bool {
		_, y := zoneXY(t, m, "res:0")
		_, ry := zoneXY(t, m, "url")
		return y > ry+2
	}
	if !below() {
		t.Fatal("80 columns should stack at first")
	}
	m.send(nil)
	wait(t, m)
	key(m, 'v', tea.ModAlt)
	if below() || m.cfg.Stacked {
		t.Fatalf("not side by side:\n%s", shown(m))
	}
	fitsIn(t, m, 80, 24)
	// Everything is still there to click.
	for _, id := range []string{"send", "save", "url", "method", "request", "tab:Params", "tabnext", "res:3", "copy", "respfind"} {
		if x, _ := zoneXY(t, m, id); x >= 80 {
			t.Fatalf("%s at %d", id, x)
		}
	}
	wantOnScreen(t, m, "200 OK")
	click(t, m, "tabnext", 1, 0)
	if m.reqTab != "Auth" {
		t.Fatal(m.reqTab)
	}
	key(m, 'v', tea.ModAlt)
	if !below() || !m.cfg.Stacked {
		t.Fatal("not stacked again")
	}
}

func TestSideBySideFollowsTheAppWhenWide(t *testing.T) {
	m, _ := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	if !m.layout().side {
		t.Fatal("the app's default is side by side")
	}
	m.cfg.Stacked = true
	if m.layout().side {
		t.Fatal("stacked in the app")
	}
}

func TestResizeByKeysAndDragging(t *testing.T) {
	m, _ := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	was := m.layout()
	key(m, '=', tea.ModAlt)
	if l := m.layout(); l.reqH != was.reqH+1 || m.cfg.Split == 0 {
		t.Fatalf("req %d was %d, split %v", l.reqH, was.reqH, m.cfg.Split)
	}
	key(m, '-', tea.ModAlt)
	if l := m.layout(); l.reqH != was.reqH {
		t.Fatalf("req %d was %d", l.reqH, was.reqH)
	}
	key(m, 'k', tea.ModAlt)
	if l := m.layout(); l.treeW != was.treeW+2 || m.cfg.Splits["tui.tree"] == 0 {
		t.Fatalf("tree %d was %d", l.treeW, was.treeW)
	}
	key(m, 'j', tea.ModAlt)
	if l := m.layout(); l.treeW != was.treeW {
		t.Fatalf("tree %d was %d", l.treeW, was.treeW)
	}
	// The dividers can be dragged.
	l := m.layout()
	y := 2 + l.reqH - 1 // the request's bottom edge, under the header and the tabs
	press1(m, l.treeW+10, y)
	motion(m, l.treeW+10, y+3)
	release(m, l.treeW+10, y+3)
	if got := m.layout().reqH; got != l.reqH+3 {
		t.Fatalf("req %d was %d", got, l.reqH)
	}
	press1(m, l.treeW-1, 5)
	motion(m, l.treeW+5, 5)
	release(m, l.treeW+5, 5)
	if got := m.layout().treeW; got != l.treeW+6 {
		t.Fatalf("tree %d was %d", got, l.treeW)
	}
	fitsIn(t, m, 80, 24)
	m.cfg.Split = 0
	key(m, 'v', tea.ModAlt)
	l = m.layout()
	press1(m, l.treeW+l.reqW-1, 8)
	motion(m, l.treeW+l.reqW+1, 8)
	release(m, l.treeW+l.reqW+1, 8)
	if got := m.layout().reqW; got <= l.reqW {
		t.Fatalf("req width %d was %d", got, l.reqW)
	}
	fitsIn(t, m, 80, 24)
}

func TestEveryLayoutFits(t *testing.T) {
	m, _ := setup(t)
	m.send(nil)
	wait(t, m)
	m.setFocus(focusURL)
	press(m, "x")
	for _, size := range [][2]int{{80, 24}, {100, 30}, {160, 40}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for range 2 {
			key(m, 'v', tea.ModAlt)
			fitsIn(t, m, size[0], size[1])
			for range 20 {
				key(m, '=', tea.ModAlt)
			}
			fitsIn(t, m, size[0], size[1])
			for range 40 {
				key(m, '-', tea.ModAlt)
			}
			fitsIn(t, m, size[0], size[1])
			for range 30 {
				key(m, 'k', tea.ModAlt)
			}
			fitsIn(t, m, size[0], size[1])
			for range 30 {
				key(m, 'j', tea.ModAlt)
			}
			fitsIn(t, m, size[0], size[1])
		}
	}
}

// The editor's corner is where selection and completion take it to be.
func TestEditorOriginMatchesTheScreen(t *testing.T) {
	m, _ := setup(t)
	m.setTab("Tests")
	for _, size := range []int{80, 160} {
		m.Update(tea.WindowSizeMsg{Width: size, Height: 30})
		for range 2 {
			key(m, 'v', tea.ModAlt)
			x, y := zoneXY(t, m, "editor")
			if ox, oy := m.editorOrigin(); ox != x || oy != y {
				t.Fatalf("at %d side %v: origin %d,%d drawn %d,%d", size, m.layout().side, ox, oy, x, y)
			}
		}
	}
}
