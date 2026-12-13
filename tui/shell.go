package tui

// The frame around a request: its open tabs, the split, dragging, and what each collection
// keeps while another one is open.

import tea "charm.land/bubbletea/v2"

type shell struct {
	pages      []string // tabs, the requests kept open
	bar        [2]int   // the tabs last drawn: from, to
	dragged    *treeDrag
	divider    *dividerDrag
	stashed    map[string]*colState // other collections, by root
	drafts     map[string]savedTab  // unsaved edits found in the session
	otherTabs  []savedTab           // the desktop app's settings tabs, written back as they were
	sessionWas string
}

// shellKey takes the keys of the tabs, the layout and the tree's order.
func (m *Model) shellKey(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	m.dragged = nil
	switch msg.String() {
	case "alt+n", "ctrl+pgdown":
		m.stepPage(1)
	case "alt+p", "ctrl+pgup":
		m.stepPage(-1)
	case "alt+w":
		if m.pane == nil {
			m.closePage(m.cur)
		}
	case "alt+v":
		m.toggleLayout()
	case "alt+=", "alt++", "alt+shift+=":
		m.growRequest(1)
	case "alt+-":
		m.growRequest(-1)
	case "alt+k":
		m.growTree(2)
	case "alt+j":
		m.growTree(-2)
	default:
		return nil, m.focus == focusTree && m.moveKey(msg.String())
	}
	return nil, true
}

// shellClick takes the clicks on the tabs and on the dividers.
func (m *Model) shellClick(msg tea.MouseClickMsg) (tea.Cmd, bool) {
	if msg.Button == tea.MouseRight {
		return nil, m.pane == nil && m.pageClick(msg)
	}
	if msg.Button != tea.MouseLeft {
		return nil, false
	}
	if m.pane == nil && m.pageClick(msg) {
		return nil, true
	}
	return nil, m.grabDivider(msg)
}

func (m *Model) mouseMotion(msg tea.Mouse) {
	switch {
	case m.divider != nil:
		m.dragDivider(msg)
	case m.dragged != nil:
		m.dragTree(msg)
	}
}

func (m *Model) mouseRelease(msg tea.Mouse) {
	switch {
	case m.divider != nil:
		m.divider = nil
		m.saveConfig()
	case m.dragged != nil:
		m.dropTree(msg)
	}
}

func init() {
	register(func(m *Model) []command {
		do := func(title, keys string, f func()) command {
			return command{title: title, detail: keys, do: func() tea.Cmd { f(); return nil }}
		}
		out := []command{
			do("Layout: Toggle Side by Side", "Alt+V", m.toggleLayout),
			do("Tab: Next", "Alt+N", func() { m.stepPage(1) }),
			do("Tab: Previous", "Alt+P", func() { m.stepPage(-1) }),
			do("Tab: Close", "Alt+W", func() { m.closePage(m.cur) }),
			do("Tab: Close Others", "", m.closeOtherPages),
		}
		if rel := m.sel; m.node(rel) != nil {
			out = append(out,
				do("Move Up", "Shift+Up, K", func() { m.moveStep(rel, -1) }),
				do("Move Down", "Shift+Down, J", func() { m.moveStep(rel, 1) }),
				do("Move to Folder…", "", func() { m.moveDrop(rel) }))
		}
		return out
	})
}
