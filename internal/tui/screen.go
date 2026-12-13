package tui

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// A screen takes over the main area (under the header): an editor, a list, a tool. Each
// feature lives in its own file and needs nothing from the rest of the package but this:
//
//   - implement screen and open it with m.show(s);
//   - add its palette entries with register() in an init function;
//   - report work done in the background with m.post;
//   - mark what can be clicked with m.z.Mark and test it with m.in.
//
// Dialogs (m.prompt, m.confirm), dropdowns (m.openDrop) and the palette draw over screens.
type screen interface {
	view(w, h int) string // the main area, exactly w×h (use box)
	key(msg tea.KeyPressMsg) tea.Cmd
	click(msg tea.MouseClickMsg) tea.Cmd
	wheel(delta int)
	update(msg tea.Msg) tea.Cmd // pastes, cursor blinks and the screen's own messages
}

// A screen with unsaved work implements this: Esc and quitting then ask first.
type unsaved interface{ dirty() bool }

func (m *Model) show(s screen) {
	m.commit()
	if u, ok := m.screen.(unsaved); ok && m.screen != s && u.dirty() {
		m.confirm("Discard the unsaved changes?", func() tea.Cmd { m.screen = nil; m.show(s); return nil })
		return
	}
	m.screen, m.dockFocus = s, false
	if sz, ok := s.(interface{ resize(w, h int) }); ok {
		l := m.layout()
		w, h, _ := m.screenSize(s, l)
		sz.resize(w, h)
	}
}

// closeScreen leaves the screen, asking first if work would be lost.
func (m *Model) closeScreen() {
	if u, ok := m.screen.(unsaved); ok && u.dirty() {
		m.confirm("Discard the unsaved changes?", func() tea.Cmd { m.screen = nil; return nil })
		return
	}
	m.screen = nil
}

// commandSources list the palette entries of the features.
var commandSources []func(*Model) []command

func register(f func(m *Model) []command) { commandSources = append(commandSources, f) }

type postMsg struct{ f func() tea.Cmd }

// post runs f on the UI goroutine; safe to call from any other.
func (m *Model) post(f func()) {
	events := m.events
	events <- postMsg{func() tea.Cmd { f(); return nil }}
}

// picker is the scrolling, clickable list most screens need.
type picker struct {
	id      string // zone prefix, unique on screen
	at, top int
}

// view draws n rows of the list into h lines of width w; row(i) is the text of one.
func (p *picker) view(m *Model, n, w, h int, row func(i int) string) []string {
	p.at = max(min(p.at, n-1), 0)
	p.top = max(min(p.top, p.at, n-h), p.at-h+1, 0)
	out := make([]string, 0, h)
	for i := p.top; i < n && i < p.top+h; i++ {
		s := pad(row(i), w)
		if i == p.at {
			s = chosen.Render(stripped(s))
		}
		out = append(out, m.z.Mark(p.id+strconv.Itoa(i), s))
	}
	for len(out) < h {
		out = append(out, strings.Repeat(" ", max(w, 0)))
	}
	return out
}

// key moves the cursor; it reports whether the key was one of its own.
func (p *picker) key(k string, n int) bool {
	switch k {
	case "up", "k":
		p.at--
	case "down", "j":
		p.at++
	case "pgup":
		p.at -= 10
	case "pgdown":
		p.at += 10
	case "home":
		p.at = 0
	case "end":
		p.at = n - 1
	default:
		return false
	}
	p.at = max(min(p.at, n-1), 0)
	return true
}

// click moves the cursor to the clicked row and returns it.
func (p *picker) click(m *Model, msg tea.MouseClickMsg, n int) (int, bool) {
	for i := p.top; i < n; i++ {
		if m.in(p.id+strconv.Itoa(i), msg) {
			p.at = i
			return i, true
		}
	}
	return 0, false
}

func (p *picker) wheel(delta, n int) { p.at = max(min(p.at+delta, n-1), 0) }
