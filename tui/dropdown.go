package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// dropdown is a list that opens under the button (a zone) it belongs to.
type dropdown struct {
	anchor  string
	items   []string
	current int // the value in use, marked ✓
	at      int // highlighted
	pick    func(int)
	then    func(int) tea.Cmd // instead of pick, for choices that start something

	x, y, w, top, rows int // where it was last drawn
}

func (m *Model) openDrop(anchor string, items []string, current int, pick func(int)) {
	m.commit()
	m.drop = &dropdown{anchor: anchor, items: items, current: current, at: max(current, 0), pick: pick}
}

func (m *Model) envDrop() {
	items := append(slices.Clone(m.col.Envs), "no environment", "edit environments…")
	cur := m.envIdx
	if cur < 0 {
		cur = len(m.col.Envs)
	}
	m.openDrop("env", items, cur, func(i int) {
		if i > len(m.col.Envs) {
			m.openEnvs()
			return
		}
		if i == len(m.col.Envs) {
			i = -1
		}
		m.setEnv(i)
	})
}

func (m *Model) methodDrop() {
	if d := m.doc(); d != nil && !m.isStream(m.cur) {
		m.openDrop("method", methods, slices.Index(methods, d.f.Method), func(i int) { d.f.Method = methods[i] })
	}
}

func (m *Model) modeDrop() {
	if list, cur := m.modes(); list != nil {
		m.openDrop("mode", list, slices.Index(list, cur), func(i int) { m.setMode(list[i]) })
	}
}

// openMenu shows a context menu with its corner at x, y.
func (m *Model) openMenu(x, y int, items []menuItem) {
	m.commit()
	labels := make([]string, len(items))
	for i, it := range items {
		labels[i] = it.label
	}
	m.drop = &dropdown{items: labels, current: -1, x: x, y: y,
		then: func(i int) tea.Cmd { return items[i].do() }}
}

func (m *Model) choose(i int) tea.Cmd {
	d := m.drop
	m.drop = nil
	if d.then != nil {
		return d.then(i)
	}
	d.pick(i)
	return nil
}

func (m *Model) dropKey(k string) tea.Cmd {
	d := m.drop
	switch k {
	case "up", "k":
		d.at = max(d.at-1, 0)
	case "down", "j":
		d.at = min(d.at+1, len(d.items)-1)
	case "enter", "space":
		return m.choose(d.at)
	default:
		m.drop = nil
	}
	return nil
}

// dropClick picks the entry under the mouse; a click anywhere else only closes the list.
func (m *Model) dropClick(msg tea.MouseClickMsg) tea.Cmd {
	d := m.drop
	row := msg.Y - d.y - 1
	if msg.Button == tea.MouseLeft && msg.X >= d.x && msg.X < d.x+d.w && row >= 0 && row < d.rows {
		return m.choose(d.top + row)
	}
	m.drop = nil
	return nil
}

// overlay draws the open dropdown over the screen.
func (m *Model) overlay(screen string) string {
	d := m.drop
	if d == nil {
		return screen
	}
	out := strings.Split(screen, "\n")
	width := 0
	for _, it := range d.items {
		width = max(width, lipgloss.Width(clean(it)))
	}
	d.w = min(max(width+6, 14), m.w)
	if d.anchor != "" {
		if z := m.z.Get(d.anchor); !z.IsZero() {
			d.x, d.y = z.StartX, z.EndY+1
		}
	}
	d.x = max(min(d.x, m.w-d.w), 0)
	if d.anchor == "" { // a menu moves up rather than lose entries at the bottom
		d.y = max(min(d.y, len(out)-len(d.items)-2), 0)
	}
	d.rows = max(min(len(d.items), len(out)-d.y-2), 1)
	d.top = max(min(d.top, d.at), d.at-d.rows+1)

	var list []string
	for i := d.top; i < d.top+d.rows && i < len(d.items); i++ {
		mark := "  "
		if i == d.current {
			mark = "✓ "
		}
		s := pad(" "+mark+clean(d.items[i]), d.w-2)
		if i == d.at {
			s = chosen.Render(s)
		}
		list = append(list, s)
	}
	return splice(screen, d.x, d.y, box(list, d.w, len(list)+2, true))
}

// splice draws block over screen with its top left corner at x, y.
func splice(screen string, x, y int, block string) string {
	out := strings.Split(screen, "\n")
	for i, s := range strings.Split(block, "\n") {
		if y+i >= len(out) {
			break
		}
		line := out[y+i]
		left := ansi.Truncate(line, x, "")
		left += strings.Repeat(" ", max(x-lipgloss.Width(left), 0))
		out[y+i] = left + "\x1b[m" + s + "\x1b[m" + ansi.TruncateLeft(line, x+lipgloss.Width(s), "")
	}
	return strings.Join(out, "\n")
}
