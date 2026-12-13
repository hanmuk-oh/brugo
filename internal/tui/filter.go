package tui

// Narrowing the tree by method and tag: "Filter" at the head of the tree (or f) opens a panel
// beside it, and what is ticked stays in a line over the tree once the panel is closed.

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

type filterPanel struct {
	search  []rune // narrows the tags listed
	at, top int    // the option the cursor is on, the first line shown
}

// filterOption is a line of the panel that can be ticked.
type filterOption struct {
	name string // a method or a tag
	tag  bool
	n    int // requests with it
}

func (m *Model) openFilter() {
	m.commit()
	m.syncTags()
	m.filtering = &filterPanel{}
}

// filterOptions are the methods, then the tags that match what was typed.
func (m *Model) filterOptions() []filterOption {
	var out []filterOption
	for _, c := range collection.Methods(m.col.Nodes) {
		out = append(out, filterOption{name: c.Method, n: c.N})
	}
	want := strings.ToLower(string(m.filtering.search))
	for _, t := range m.tagNames {
		if !strings.Contains(strings.ToLower(t), want) {
			continue
		}
		o := filterOption{name: t, tag: true}
		for _, tags := range m.tags {
			if slices.Contains(tags, t) {
				o.n++
			}
		}
		out = append(out, o)
	}
	return out
}

func (m *Model) tick(o filterOption) {
	if o.tag {
		m.filter.ToggleTag(o.name)
	} else {
		m.filter.ToggleMethod(o.name)
	}
	m.treeTop = 0
}

func (m *Model) clearFilter() {
	m.filter.Clear()
	m.treeTop = 0
}

func (m *Model) filterKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.filtering
	opts := m.filterOptions()
	typed := false
	switch k := msg.String(); k {
	case "esc", "tab":
		m.filtering = nil
		return nil
	case "up":
		p.at--
	case "down":
		p.at++
	case "pgup":
		p.at -= 10
	case "pgdown":
		p.at += 10
	case "home":
		p.at = 0
	case "end":
		p.at = len(opts) - 1
	case "enter", "space":
		if p.at < len(opts) {
			m.tick(opts[p.at])
		}
	case "ctrl+x":
		m.clearFilter()
	case "ctrl+u":
		p.search, typed = nil, true
	case "backspace":
		if len(p.search) > 0 {
			p.search, typed = p.search[:len(p.search)-1], true
		}
	case "ctrl+c", "ctrl+q":
		m.filtering = nil
		return m.quit()
	default:
		for _, r := range msg.Text {
			if unicode.IsPrint(r) {
				p.search, typed = append(p.search, r), true
			}
		}
	}
	if typed { // to the first tag found, so that space ticks it
		opts = m.filterOptions()
		p.at = max(slices.IndexFunc(opts, func(o filterOption) bool { return o.tag }), 0)
		p.top = 0
	}
	p.at = max(min(p.at, len(opts)-1), 0)
	return nil
}

// filterClick ticks the line under the mouse; a click outside the panel only closes it.
func (m *Model) filterClick(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button == tea.MouseLeft {
		for i, o := range m.filterOptions() {
			if m.in("flt:"+strconv.Itoa(i), msg) {
				m.filtering.at = i
				m.tick(o)
				return nil
			}
		}
		if m.in("fltclear", msg) {
			m.clearFilter()
			return nil
		}
		if m.in("flt", msg) {
			return nil
		}
	}
	m.filtering = nil
	return nil
}

func (m *Model) filterWheel(delta int) {
	m.filtering.at = max(min(m.filtering.at+delta/3, len(m.filterOptions())-1), 0)
}

// filterWindow draws the panel beside the tree, so that what a tick leaves is in sight.
func (m *Model) filterWindow(screen string) string {
	p := m.filtering
	if p == nil {
		return screen
	}
	opts := m.filterOptions()
	p.at = max(min(p.at, len(opts)-1), 0)
	l := m.layout()
	w := min(40, m.w)
	in := w - 4

	var lines []string
	cursor, section := 0, ""
	for i, o := range opts {
		if head := map[bool]string{false: "METHOD", true: "TAGS"}[o.tag]; head != section {
			section = head
			lines = append(lines, muted.Bold(true).Render(head))
		}
		box := "[ ] "
		if o.tag && m.filter.HasTag(o.name) || !o.tag && m.filter.HasMethod(o.name) {
			box = "[x] "
		}
		count := strconv.Itoa(o.n)
		s := pad(box+clean(o.name), in-len(count)-1) + " " + count
		switch {
		case i == p.at:
			s, cursor = chosen.Render(s), len(lines)
		case !o.tag:
			s = box + methodStyle(o.name).Render(clean(o.name)) + s[len(box)+len(o.name):]
		}
		lines = append(lines, m.z.Mark("flt:"+strconv.Itoa(i), s))
	}
	if len(m.tagNames) > 0 && len(p.search) > 0 && (len(opts) == 0 || !opts[len(opts)-1].tag) {
		lines = append(lines, muted.Render("No tag like that"))
	}

	// Scroll with the cursor; the line above it may be its heading.
	rows := max(min(len(lines), l.mainH-6), 1)
	p.top = max(min(p.top, cursor-1, len(lines)-rows), cursor-rows+1, 0)

	find := muted.Render("Type to find a tag")
	if len(p.search) > 0 {
		find = "Find: " + clean(string(p.search)) + chosen.Render(" ")
	}
	out := append([]string{find}, lines[p.top:p.top+rows]...)
	foot := muted.Render("space tick · esc close")
	if m.filter.Active() {
		clearing := m.z.Mark("fltclear", accent.Render("Clear ^x"))
		foot = pad(foot, in-lipgloss.Width(clearing)) + clearing
	}
	out = append(out, foot)

	panel := m.z.Mark("flt", padded(out, w, len(out)+2, true))
	return splice(screen, max(min(l.treeW, m.w-w), 0), 1, panel)
}

// filterButton is the word at the head of the tree that opens the panel.
func (m *Model) filterButton() string {
	if n := len(m.filter.Picked()); n > 0 {
		return m.z.Mark("filter", accent.Render("Filter "+strconv.Itoa(n)))
	}
	return m.z.Mark("filter", muted.Render("Filter"))
}

// filterLines is how many lines the ticked filters take above the tree.
func (m *Model) filterLines() int {
	m.syncTags()
	if m.filter.Active() {
		return 1
	}
	return 0
}

// filterLine names what is ticked; pressing it clears it.
func (m *Model) filterLine(w int) string {
	s := cut(clean(strings.Join(m.filter.Picked(), " ")), w-2)
	return m.z.Mark("unfilter", accent.Render(s)+muted.Render(" ✕"))
}

// filtered lists the requests that pass, their folders written into the names.
func (m *Model) filtered() []collection.Node {
	var out []collection.Node
	for _, n := range m.col.Nodes {
		if n.IsDir || !m.filter.Match(n, m.tags[n.Rel]) {
			continue
		}
		if dir := path.Dir(n.Rel); dir != "." {
			n.Name = dir + "/" + n.Name
		}
		n.Depth = 0
		out = append(out, n)
	}
	return out
}

func init() {
	register(func(m *Model) []command {
		out := []command{{title: "Filter Requests…", detail: "by method and tag · f", do: func() tea.Cmd { m.openFilter(); return nil }}}
		if m.filter.Active() {
			out = append(out, command{title: "Show All Requests", do: func() tea.Cmd { m.clearFilter(); return nil }})
		}
		return out
	})
}
