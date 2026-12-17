package tui

import (
	"slices"
	"strings"
	"unicode"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

// command is one line of the palette: something to do, or a request to go to.
type command struct {
	title, detail string
	request       bool
	node          collection.Node // of a request
	tags          []string
	do            func() tea.Cmd
}

type palette struct {
	input      textinput.Model
	all, shown []command
	at, top    int

	x, y, w, rows int // where it was last drawn
}

func (m *Model) commands() []command {
	var out []command
	add := func(title, keys string, do func() tea.Cmd) {
		out = append(out, command{title: title, detail: keys, do: do})
	}
	run := func(f func()) func() tea.Cmd { return func() tea.Cmd { f(); return nil } }
	if m.doc() != nil {
		add("Send Request", "^R", run(func() { m.send(nil) }))
		add("Save", "^S", run(func() {
			if m.pane != nil {
				m.pane.save(false)
				return
			}
			m.save(m.cur)
		}))
		add("Change Method…", "Alt+M", run(m.methodDrop))
		add("Copy Response Tab", "^Y", m.copyBody)
		add("Edit in External Editor", "^O", m.external)
	}
	add("New Request…", "n", m.newRequest)
	add("New GraphQL Request…", "", func() tea.Cmd { return m.newRequestOf(1) })
	add("New WebSocket Request…", "", func() tea.Cmd { return m.newRequestOf(2) })
	add("New Folder…", "N", m.newFolder)
	if rel := m.sel; m.node(rel) != nil {
		add("Rename…", "r", func() tea.Cmd { return m.askRename(rel) })
		add("Delete…", "d", run(func() { m.askDelete(rel) }))
	}
	add("Edit .env", "F6", m.openDotEnv)
	add("Environment: none", "e", run(func() { m.setEnv(-1) }))
	for i, e := range m.col.Envs {
		add("Environment: "+e, "e", run(func() { m.setEnv(i) }))
	}
	if m.workspace != "" {
		add("Global Environment: none", "E", run(func() { m.setGlobal("") }))
		for _, e := range m.globals {
			add("Global Environment: "+e, "E", run(func() { m.setGlobal(e) }))
		}
	}
	add("Reload from Disk", "^L", run(m.reloadAll))
	add("Check for Updates", "", func() tea.Cmd { m.status = "Looking for updates…"; return checkForUpdate })
	add("Reset Runtime Variables", "", run(func() {
		m.eng.ResetVars()
		m.status = "Runtime variables cleared"
	}))
	for _, source := range commandSources {
		out = append(out, source(m)...)
	}
	add("Quit", "^Q", m.quit)
	m.syncTags()
	for _, n := range m.col.Nodes {
		if !n.IsDir {
			detail := strings.TrimRight(n.Method+"  "+n.Rel+"  "+m.tagNote(n.Rel), " ")
			out = append(out, command{title: n.Name, detail: detail, request: true, node: n, tags: m.tags[n.Rel],
				do: run(func() { m.reveal(n.Rel) })})
		}
	}
	return out
}

// reveal opens a request and the folders that hide it.
func (m *Model) reveal(rel string) {
	for dir := range m.collapsed {
		if under(rel, dir) {
			delete(m.collapsed, dir)
		}
	}
	m.pick(rel)
	m.setFocus(focusTree)
}

// score is how well text matches query, letters in order; lower is better.
func score(text, query string) (int, bool) {
	t := []rune(strings.ToLower(text))
	n, at := 0, 0
	for _, q := range strings.ToLower(query) {
		if unicode.IsSpace(q) {
			continue
		}
		i := slices.Index(t[at:], q)
		if i < 0 {
			return 0, false
		}
		n, at = n+i, at+i+1
	}
	if i := strings.Index(strings.ToLower(text), strings.ToLower(query)); i >= 0 {
		n = i - 1000 // the words as typed beat scattered letters
	}
	return n, true
}

// filter keeps what the typed text selects; a leading ">" means commands only.
func (p *palette) filter() {
	q, commands := strings.CutPrefix(p.input.Value(), ">")
	q = strings.TrimLeft(q, "> ") // a second ">" typed out of habit
	q = strings.TrimSpace(q)
	type hit struct {
		c command
		n int
	}
	if strings.HasPrefix(q, "#") && !commands { // tags, exactly
		p.byTag(q)
		return
	}
	var hits []hit
	for _, c := range p.all {
		if commands && c.request {
			continue
		}
		if n, ok := score(c.title, q); ok {
			hits = append(hits, hit{c, n})
		} else if n, ok := score(c.detail+" "+c.title, q); ok {
			hits = append(hits, hit{c, n + 2000})
		}
	}
	if q != "" {
		slices.SortStableFunc(hits, func(a, b hit) int { return a.n - b.n })
	}
	p.shown, p.at, p.top = p.shown[:0], 0, 0
	for _, h := range hits {
		p.shown = append(p.shown, h.c)
	}
}

func (p *palette) byTag(q string) {
	var known []string
	for _, c := range p.all {
		known = append(known, c.tags...)
	}
	query := collection.ParseQuery(q, known)
	p.shown, p.at, p.top = p.shown[:0], 0, 0
	for _, c := range p.all {
		if c.request && query.Match(c.node, c.tags) {
			p.shown = append(p.shown, c)
		}
	}
}

// openPalette starts with the given text; ">" shows commands only.
func (m *Model) openPalette(text string) tea.Cmd {
	m.commit()
	m.drop, m.filtering = nil, nil
	p := &palette{input: textinput.New(), all: m.commands()}
	p.input.Prompt = ""
	p.input.Placeholder = "Search requests and commands"
	p.input.SetValue(text)
	p.input.CursorEnd()
	p.filter()
	m.pal = p
	return p.input.Focus()
}

func (m *Model) runCommand(i int) tea.Cmd {
	p := m.pal
	if i < 0 || i >= len(p.shown) {
		return nil
	}
	m.pal = nil
	return p.shown[i].do()
}

func (m *Model) paletteKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.pal
	switch msg.String() {
	case "esc", "ctrl+p", "ctrl+c":
		m.pal = nil
	case "up":
		p.at = max(p.at-1, 0)
	case "down":
		p.at = max(min(p.at+1, len(p.shown)-1), 0)
	case "enter":
		return m.runCommand(p.at)
	default:
		was := p.input.Value()
		var cmd tea.Cmd
		p.input, cmd = p.input.Update(msg)
		if p.input.Value() != was {
			p.filter()
		}
		return cmd
	}
	return nil
}

func (m *Model) paletteClick(msg tea.MouseClickMsg) tea.Cmd {
	p := m.pal
	row := msg.Y - p.y - 3 // border, input, rule
	inside := msg.X >= p.x && msg.X < p.x+p.w
	if msg.Button == tea.MouseLeft && inside && row >= 0 && row < p.rows {
		return m.runCommand(p.top + row)
	}
	if !inside || msg.Y < p.y || msg.Y >= p.y+p.rows+4 {
		m.pal = nil
	}
	return nil
}

func (m *Model) paletteView(screen string) string {
	p := m.pal
	height := strings.Count(screen, "\n") + 1
	p.w = min(70, m.w-4)
	p.x, p.y = max((m.w-p.w)/2, 0), 1
	p.rows = max(min(14, height-p.y-5), 1)
	p.top = max(min(p.top, p.at), p.at-p.rows+1)
	p.input.SetWidth(p.w - 6)

	lines := []string{" " + p.input.View(), muted.Render(strings.Repeat("─", p.w-2))}
	for i := p.top; i < p.top+p.rows; i++ {
		s := ""
		switch {
		case i < len(p.shown):
			c := p.shown[i]
			left := " " + clean(c.title)
			right := muted.Render(clean(c.detail) + " ")
			right = cut(right, (p.w-2)/2)
			s = pad(left, p.w-3-lipgloss.Width(right)) + " " + right
			if i == p.at {
				s = chosen.Render(ansi.Strip(s))
			}
		case i == 0:
			s = muted.Render(" Nothing matches")
		}
		lines = append(lines, s)
	}
	return splice(screen, p.x, p.y, box(lines, p.w, len(lines)+2, true))
}
