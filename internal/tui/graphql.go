package tui

// GraphQL: the schema of a request's endpoint, completion from it in the query, and a screen
// that browses its documentation. What the schema says is package gqlschema.

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/hanmuk-oh/brugo/internal/gqlschema"
)

// gqlState is the schema of one request and where its documentation is open.
type gqlState struct {
	schema  *gqlschema.Schema
	err     string
	loading bool
	seq     int

	trail   []gqlschema.Ref // empty = the start page
	search  textinput.Model
	at, top int
}

func (m *Model) isGraphQL() bool {
	d := m.doc()
	return d != nil && m.pane == nil && d.f.BodyMode == "graphql"
}

// gqlState is the current request's.
func (m *Model) gqlState() *gqlState {
	key := m.col.Root + "|" + m.cur
	g := m.ed.gql[key]
	if g == nil {
		g = &gqlState{search: textinput.New()}
		g.search.Prompt, g.search.Placeholder = "", "types and fields"
		g.search.Focus()
		if m.ed.gql == nil {
			m.ed.gql = map[string]*gqlState{}
		}
		m.ed.gql[key] = g
	}
	return g
}

// loadSchema introspects the request's endpoint, sent the way the request would be.
func (m *Model) loadSchema() {
	if !m.isGraphQL() {
		return
	}
	m.commit()
	d, g := m.doc(), m.gqlState()
	if g.loading {
		return
	}
	g.seq++
	seq := g.seq
	g.loading, g.err = true, ""
	m.status = "Loading the schema…"
	events := m.events
	args := map[string]any{"path": m.cur, "draft": d.f.apply(d.item)}
	m.eng.Stream("gqlSchema", args, nil, func(out map[string]any, err error) {
		var s *gqlschema.Schema
		if err == nil {
			s, err = gqlschema.Parse(out["schema"])
		}
		events <- postMsg{func() tea.Cmd {
			if seq != g.seq {
				return nil
			}
			g.loading = false
			if err != nil {
				g.err = clean(err.Error())
				m.status = "Couldn't load the schema: " + g.err
				return nil
			}
			g.schema, g.trail, g.at, g.top = s, nil, 0, 0
			m.status = "Schema loaded: " + strconv.Itoa(len(s.Names)) + " types"
			return nil
		}}
	})
}

// openDocs shows the documentation browser, loading the schema if there is none.
func (m *Model) openDocs() {
	if !m.isGraphQL() {
		return
	}
	g := m.gqlState()
	if g.schema == nil && !g.loading {
		m.loadSchema()
	}
	m.show(&docsScreen{m: m, g: g})
}

// querySchema is what completes the query editor, if this is it and a schema is loaded.
func (m *Model) querySchema() *gqlschema.Schema {
	if !m.isGraphQL() || m.reqTab != "Body" {
		return nil
	}
	return m.gqlState().schema
}

var placeholder = regexp.MustCompile(`\{\{[^{}]*\}\}`)

// gqlButtons adds the schema's buttons to the line under the tabs and returns its note.
func (m *Model) gqlButtons(add func(id, label string)) string {
	g := m.gqlState()
	label := "Schema"
	switch {
	case g.loading:
		label = "Loading…"
	case g.schema != nil:
		label = "Reload"
	}
	add("gqlload", label)
	add("gqldocs", "Docs")
	if m.reqTab == "GqlVars" {
		if v := strings.TrimSpace(m.doc().f.GQLVars); v != "" && !json.Valid([]byte(placeholder.ReplaceAllString(v, "0"))) {
			return "not valid JSON"
		}
		return "JSON variables"
	}
	switch {
	case g.schema != nil:
		return "schema ✓ · Alt+S docs"
	case g.err != "":
		return g.err
	}
	return "Alt+S loads it"
}

func init() {
	register(func(m *Model) []command {
		if !m.isGraphQL() {
			return nil
		}
		return []command{
			{title: "GraphQL: Load Schema", do: func() tea.Cmd { m.loadSchema(); return nil }},
			{title: "GraphQL: Schema Docs", detail: "Alt+S", do: func() tea.Cmd { m.openDocs(); return nil }},
		}
	})
}

// ---------------------------------------------------------------- the documentation screen

type docsScreen struct {
	m    *Model
	g    *gqlState
	rows int // of the list as last drawn
}

func (s *docsScreen) query() string { return strings.TrimSpace(s.g.search.Value()) }

func (s *docsScreen) lines() []gqlschema.Line {
	g := s.g
	switch {
	case g.schema == nil:
		return nil
	case s.query() != "":
		return g.schema.Search(s.query())
	case len(g.trail) > 0:
		return g.schema.Page(g.trail[len(g.trail)-1])
	}
	return g.schema.Page(gqlschema.Ref{})
}

// selectable reports whether the cursor stops on a line: a link, or one with more to read.
func selectable(l gqlschema.Line) bool { return l.To != nil || l.Note != "" }

// settle puts the cursor on a line that takes it, looking from at in direction by.
func (s *docsScreen) settle(lines []gqlschema.Line, at, by int) {
	at = max(min(at, len(lines)-1), 0)
	for _, dir := range []int{by, -by} {
		for i := at; i >= 0 && i < len(lines); i += dir {
			if selectable(lines[i]) {
				s.g.at = i
				return
			}
		}
	}
	s.g.at = at
}

func (s *docsScreen) title() string {
	g := s.g
	if n := len(g.trail); n > 0 && s.query() == "" {
		t := g.trail[n-1]
		if t.Field != "" {
			return t.Type + "." + t.Field
		}
		return t.Type
	}
	return "Schema"
}

func (s *docsScreen) buttons() []zbutton {
	return []zbutton{
		{"gdback", "Back ←", func() tea.Cmd { s.back(); return nil }},
		{"gdload", "Reload ^R", func() tea.Cmd { s.reload(); return nil }},
		{"gdclose", "Close Esc", func() tea.Cmd { s.m.screen = nil; return nil }},
	}
}

func (s *docsScreen) reload() {
	s.m.loadSchema()
}

func (s *docsScreen) back() {
	g := s.g
	switch {
	case g.search.Value() != "":
		g.search.SetValue("")
	case len(g.trail) > 0:
		g.trail = g.trail[:len(g.trail)-1]
	default:
		return
	}
	g.at, g.top = 0, 0
}

func (s *docsScreen) open(i int) {
	lines := s.lines()
	if i < 0 || i >= len(lines) || lines[i].To == nil {
		return
	}
	s.g.trail = append(s.g.trail, *lines[i].To)
	s.g.search.SetValue("")
	s.g.at, s.g.top = 0, 0
}

var roleStyles = map[gqlschema.Role]lipgloss.Style{
	gqlschema.Name:     lipgloss.NewStyle().Foreground(cPut),
	gqlschema.Punct:    muted,
	gqlschema.TypeName: accent,
	gqlschema.Value:    lipgloss.NewStyle().Foreground(cOK),
	gqlschema.Warning:  lipgloss.NewStyle().Foreground(cFail),
}

func docRow(l gqlschema.Line) string {
	if l.Head != "" {
		return " " + muted.Bold(true).Render(l.Head)
	}
	out := "  "
	for _, p := range l.Parts {
		out += roleStyles[p.Role].Render(strings.ReplaceAll(clean(p.Text), "\n", " "))
	}
	if l.Note != "" {
		if len(l.Parts) > 0 {
			out += "  "
		}
		out += muted.Render(clean(oneLine(l.Note)))
	}
	return out
}

// noteRows is the room kept under the list for the selected line's description.
const noteRows = 3

func (s *docsScreen) view(w, h int) string {
	m, g, in := s.m, s.g, w-2
	state := ""
	if g.loading {
		state = muted.Render("  loading…")
	}
	g.search.SetWidth(max(in-12, 10))
	out := []string{
		" " + accent.Render(cut(clean(s.title()), in-14)) + state,
		m.zoneButtons(s.buttons()),
		muted.Render(" search: ") + g.search.View(),
	}
	s.rows = max(h-2-len(out)-noteRows-1, 1)
	lines := s.lines()
	if g.schema == nil {
		if g.err != "" {
			wrapped := lipgloss.NewStyle().Width(in - 2).Render("Couldn't load the schema: " + g.err)
			for _, l := range strings.Split(wrapped, "\n") {
				out = append(out, " "+lipgloss.NewStyle().Foreground(cFail).Render(l))
			}
		}
		return box(out, w, h, true)
	}
	s.settle(lines, g.at, 1)
	g.top = max(min(g.top, g.at, len(lines)-s.rows), g.at-s.rows+1, 0)
	// A section title right above the cursor stays with it.
	if g.top > 0 && g.top == g.at && lines[g.top-1].Head != "" && s.rows > 1 {
		g.top--
	}
	for i := g.top; i < g.top+s.rows; i++ {
		row := ""
		if i < len(lines) {
			row = pad(docRow(lines[i]), in)
			if i == g.at && selectable(lines[i]) {
				row = chosen.Render(ansi.Strip(row))
			}
			row = m.z.Mark("gd:"+strconv.Itoa(i), row)
		}
		out = append(out, row)
	}
	out = append(out, muted.Render(strings.Repeat("─", in)))
	if g.at < len(lines) && lines[g.at].Note != "" {
		wrapped := strings.Split(lipgloss.NewStyle().Width(in-2).Render(clean(lines[g.at].Note)), "\n")
		if len(wrapped) > noteRows {
			wrapped = wrapped[:noteRows]
			wrapped[noteRows-1] = cut(wrapped[noteRows-1], in-4) + " …"
		}
		for _, l := range wrapped {
			out = append(out, " "+l)
		}
	}
	return box(out, w, h, true)
}

func (s *docsScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	g := s.g
	lines := s.lines()
	switch msg.String() {
	case "esc":
		if g.search.Value() != "" {
			s.back()
		} else {
			s.m.screen = nil
		}
	case "up":
		s.settle(lines, g.at-1, -1)
	case "down":
		s.settle(lines, g.at+1, 1)
	case "pgup":
		s.settle(lines, g.at-s.rows, -1)
	case "pgdown":
		s.settle(lines, g.at+s.rows, 1)
	case "enter":
		s.open(g.at)
	case "right":
		if g.search.Position() < len([]rune(g.search.Value())) {
			return s.update(msg)
		}
		s.open(g.at)
	case "left", "backspace":
		if g.search.Value() != "" {
			return s.update(msg)
		}
		s.back()
	case "ctrl+r", "f5":
		s.reload()
	default:
		return s.update(msg)
	}
	return nil
}

func (s *docsScreen) update(msg tea.Msg) tea.Cmd {
	g := s.g
	was := g.search.Value()
	var cmd tea.Cmd
	g.search, cmd = g.search.Update(msg)
	if g.search.Value() != was {
		g.at, g.top = 0, 0
	}
	return cmd
}

func (s *docsScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	if msg.Button != tea.MouseLeft {
		return nil
	}
	if cmd, ok := s.m.zoneClick(s.buttons(), msg); ok {
		return cmd
	}
	for i := s.g.top; i < s.g.top+s.rows; i++ {
		if s.m.in("gd:"+strconv.Itoa(i), msg) {
			if lines := s.lines(); i < len(lines) && selectable(lines[i]) {
				s.g.at = i
				s.open(i)
			}
			return nil
		}
	}
	return nil
}

func (s *docsScreen) wheel(delta int) {
	by := 1
	if delta < 0 {
		by = -1
	}
	s.settle(s.lines(), s.g.at+delta, by)
}
