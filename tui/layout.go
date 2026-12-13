package tui

// Where the panes are: the request above the response or beside it, and the two dividers.
// The settings are the desktop app's (stacked, split); the tree's width is in columns here.

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type layout struct {
	treeW, rightW, mainH     int
	reqW, reqH, respW, respH int
	side                     bool
	dockH                    int // the dev tools drawer under it all
}

const (
	treeKey = "tui.tree" // columns of the tree
	sideKey = "tui.side" // side by side was chosen here, even where it is tight

	minTree = 16
	minSide = 26 // a pane beside another
	wideFor = 90 // from here on side by side is the default, as in the app
)

func (m *Model) layout() layout {
	l := layout{treeW: min(max(m.w/4, 20), 36), mainH: max(m.h-2, 16), dockH: m.dockRows()}
	l.mainH -= l.dockH
	if v := int(m.cfg.Splits[treeKey]); v > 0 {
		l.treeW = v
	}
	l.treeW = max(min(l.treeW, m.w-44), minTree)
	l.rightW = max(m.w-l.treeW, 40)
	l.side = !m.cfg.Stacked && l.rightW >= 2*minSide && (l.rightW >= wideFor || m.cfg.Splits[sideKey] > 0)

	high := l.mainH - 1 // the tabs
	share := m.cfg.Split
	if share <= 0 || share >= 1 {
		share = 0.55
		if l.side {
			share = 0.5
		}
	}
	if l.side {
		l.reqH, l.respH = high, high
		l.reqW = max(min(int(float32(l.rightW)*share+0.5), l.rightW-minSide), minSide)
		l.respW = l.rightW - l.reqW
		return l
	}
	l.reqW, l.respW = l.rightW, l.rightW
	l.reqH = max(min(int(float32(high)*share+0.5), high-6), 9)
	l.respH = high - l.reqH
	return l
}

// A narrow pane puts the buttons and the tabs on more lines.
func (l layout) narrowReq() bool  { return l.reqW < 52 }
func (l layout) narrowResp() bool { return l.respW < 44 }

// reqHead and respHead count the lines above the editor and above the response.
func (l layout) reqHead() int {
	if l.narrowReq() {
		return 4
	}
	return 3
}

func (l layout) respHead() int {
	if l.narrowResp() {
		return 3
	}
	return 2
}

func (m *Model) relayout() {
	m.resize(m.w, m.h)
}

func (m *Model) setSplit(key string, v float32) {
	if m.cfg.Splits == nil {
		m.cfg.Splits = map[string]float32{}
	}
	m.cfg.Splits[key] = v
}

func (m *Model) toggleLayout() {
	if m.layout().side {
		m.cfg.Stacked = true
		delete(m.cfg.Splits, sideKey)
	} else {
		m.cfg.Stacked = false
		m.setSplit(sideKey, 1)
		if !m.layout().side {
			m.status = "Too narrow to put them side by side: narrow the tree (Alt+J)"
		}
	}
	m.saveConfig()
	m.relayout()
}

// shareRequest gives the request pane `cells` rows, or columns when side by side.
func (m *Model) shareRequest(cells int) {
	l := m.layout()
	total := l.mainH - 1
	if l.side {
		total = l.rightW
	}
	m.cfg.Split = min(max(float32(cells)/float32(total), 0.01), 0.99)
	// What is kept is what could be shown.
	if now := m.layout(); l.side {
		m.cfg.Split = float32(now.reqW) / float32(total)
	} else {
		m.cfg.Split = float32(now.reqH) / float32(total)
	}
	m.relayout()
}

func (m *Model) growRequest(by int) {
	if l := m.layout(); l.side {
		m.shareRequest(l.reqW + 2*by)
	} else {
		m.shareRequest(l.reqH + by)
	}
	m.saveConfig()
}

func (m *Model) setTreeWidth(w int) {
	m.setSplit(treeKey, float32(max(w, minTree)))
	m.setSplit(treeKey, float32(m.layout().treeW))
	m.relayout()
}

func (m *Model) growTree(by int) {
	m.setTreeWidth(m.layout().treeW + by)
	m.saveConfig()
}

type dividerDrag struct {
	tree       bool
	x, y, size int // where it was pressed, and the size then
}

// grabDivider takes hold of the border the mouse is on: two cells wide, the edges of the
// boxes on either side of it.
func (m *Model) grabDivider(msg tea.MouseClickMsg) bool {
	l := m.layout()
	if m.screen != nil || msg.Y < 1 || msg.Y > l.mainH {
		return false
	}
	d := &dividerDrag{x: msg.X, y: msg.Y}
	switch {
	case msg.X == l.treeW-1 || (msg.X == l.treeW && msg.Y > 1):
		d.tree, d.size = true, l.treeW
	case m.pane != nil || msg.X < l.treeW || msg.Y < 2:
		return false
	case l.side && (msg.X == l.treeW+l.reqW-1 || msg.X == l.treeW+l.reqW):
		d.size = l.reqW
	case !l.side && (msg.Y == 1+l.reqH || msg.Y == 2+l.reqH):
		d.size = l.reqH
	default:
		return false
	}
	m.divider = d
	return true
}

func (m *Model) dragDivider(msg tea.Mouse) {
	d := m.divider
	switch {
	case d.tree:
		m.setTreeWidth(d.size + msg.X - d.x)
	case m.layout().side:
		m.shareRequest(d.size + msg.X - d.x)
	default:
		m.shareRequest(d.size + msg.Y - d.y)
	}
}

// join puts the two panes together.
func (l layout) join(request, response string) string {
	if l.side {
		return lipgloss.JoinHorizontal(lipgloss.Top, request, response)
	}
	return strings.Join([]string{request, response}, "\n")
}

// focusToward moves the focus to the part that lies that way on the screen.
func (m *Model) focusToward(dir string) tea.Cmd {
	// The drawer lies under whatever has nothing else below it.
	bottom := m.focus == focusTree || m.pane != nil || m.focus == focusResp || (m.focus == focusEditor && m.layout().side)
	if dir == "down" && bottom && m.dockRows() > 0 {
		m.commit()
		m.dockFocus = true
		return nil
	}
	if m.pane != nil {
		switch {
		case dir == "left":
			return m.setFocus(focusTree)
		case dir == "right":
			return m.focusPane()
		}
		return nil
	}
	side, to := m.layout().side, m.focus
	switch {
	case m.focus == focusTree:
		if dir == "right" {
			to = focusEditor
		}
	case dir == "left":
		to = focusTree
		if side && m.focus == focusResp {
			to = focusEditor
		}
	case dir == "right":
		if side {
			to = focusResp
		}
	case dir == "up":
		if m.focus == focusEditor {
			to = focusURL
		} else if m.focus == focusResp && !side {
			to = focusEditor
		}
	case dir == "down":
		if m.focus == focusURL {
			to = focusEditor
		} else if m.focus == focusEditor && !side {
			to = focusResp
		}
	}
	if to == m.focus {
		return nil
	}
	return m.setFocus(to)
}
