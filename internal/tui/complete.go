package tui

// The completion list under the cursor: {{variable}} names after "{{", in scripts what the
// desktop app offers (package jscomplete), and in a GraphQL query what its schema allows.
// Ctrl+Space opens it anywhere.
//
// It works on any box that can say what it holds: a textBox. For a text area of another
// screen, implement completable with areaBox:
//
//	func (s *myScreen) textBox() (textBox, bool) {
//		return areaBox("my.script", &s.ta, x, y, jscomplete.ModeTests, ""), true
//	}
//
// where x, y is the screen cell of the area's top left corner.
//
// Only names of variables are listed: a value may be a secret, and .env's always are.

import (
	"encoding/json"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/hanmuk-oh/brugo/internal/gqlschema"
	"github.com/hanmuk-oh/brugo/internal/jscomplete"
)

type textBox struct {
	id    string
	text  []rune
	caret int
	js    string // the jscomplete mode of a script, "" for other text
	path  string // the request or folder whose variables apply, "" = the collection
	// gql completes a GraphQL query.
	gql *gqlschema.Schema
	// replace puts s where text[from:to] is and leaves the cursor at from+end, with the
	// runes from from+start selected if the box can.
	replace func(from, to int, s string, start, end int)
	cell    func() (x, y int) // where the cursor is on screen
}

// completable is a screen with a box to complete in.
type completable interface{ textBox() (textBox, bool) }

type completion struct {
	target string
	start  int // where the typed prefix begins
	prefix string
	braces bool // the prefix follows "{{"
	gql    bool // the items are the GraphQL schema's
	items  []jscomplete.Suggestion
	at     int
	top    int
	vars   []jscomplete.Suggestion // the variables of the request
	asked  bool
	forced bool
	closed bool // Esc closed it for this prefix

	x, y, w, rows int // where it was last drawn
}

// areaBox is the textBox of a text area whose top left corner is at x, y on screen.
func areaBox(id string, ta *textarea.Model, x, y int, js, path string) textBox {
	lines := strings.Split(ta.Value(), "\n")
	caret := ta.Column()
	for i := 0; i < ta.Line() && i < len(lines); i++ {
		caret += len([]rune(lines[i])) + 1
	}
	return textBox{
		id: id, text: []rune(ta.Value()), caret: caret, js: js, path: path,
		replace: func(from, to int, s string, start, end int) {
			for range to - from {
				*ta, _ = ta.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
			}
			ta.InsertString(s)
			moveToOffset(ta, from+end)
			if start < end {
				selectBack(ta, from+start)
			}
		},
		cell: func() (int, int) {
			row := 0
			for i := range ta.Height() {
				if p := ta.PositionAt(0, i); p.Row < ta.Line() || p.Row == ta.Line() && p.Col <= ta.Column() {
					row = i
				}
			}
			return x + ta.LineInfo().CharOffset, y + row
		},
	}
}

func moveToOffset(ta *textarea.Model, at int) {
	row := 0
	for _, l := range strings.Split(ta.Value(), "\n") {
		if n := len([]rune(l)); at > n {
			at, row = at-n-1, row+1
			continue
		}
		break
	}
	moveTo(ta, row, at)
}

// selectBack selects from the given offset to the cursor. The text area only takes a
// selection by screen cell, so the two cells are looked for.
func selectBack(ta *textarea.Model, from int) {
	row, col := ta.Line(), ta.Column()
	moveToOffset(ta, from)
	fr, fc := ta.Line(), ta.Column()
	moveTo(ta, row, col)
	find := func(r, c int) (int, int, bool) {
		for y := range ta.Height() {
			for x := range ta.Width() + 1 {
				if p := ta.PositionAt(x, y); p.Row == r && p.Col == c {
					return x, y, true
				}
			}
		}
		return 0, 0, false
	}
	ax, ay, a := find(fr, fc)
	bx, by, b := find(row, col)
	if a && b {
		ta.BeginSelection(ax, ay)
		ta.ExtendSelection(bx, by)
		ta.EndSelection()
	}
}

// lineBox is the textBox of a one-line box holding v with the cursor at col.
func lineBox(id string, v string, col int, js, path string, set func(v string, col int), cell func() (int, int)) textBox {
	r := []rune(v)
	col = max(min(col, len(r)), 0)
	return textBox{id: id, text: r, caret: col, js: js, path: path, cell: cell,
		replace: func(from, to int, s string, _, end int) {
			set(string(r[:from])+s+string(r[to:]), from+end)
		}}
}

// cellOf is the column of the cursor in a box w wide holding v.
func cellOf(v string, col, w int) int {
	r := []rune(v)
	return min(lipgloss.Width(string(r[:max(min(col, len(r)), 0)])), max(w-1, 0))
}

var scriptModes = map[string]string{"Pre": jscomplete.ModePre, "Post": jscomplete.ModePost, "Tests": jscomplete.ModeTests}

// typingIn is the box being typed in.
func (m *Model) typingIn() (textBox, bool) {
	if m.modal != nil || m.pal != nil || m.drop != nil || m.filtering != nil {
		return textBox{}, false
	}
	if m.screen != nil {
		if s, ok := m.screen.(completable); ok {
			return s.textBox()
		}
		return textBox{}, false
	}
	if m.pane != nil {
		if m.focus == focusTree {
			return textBox{}, false
		}
		return m.pane.textBox()
	}
	if m.doc() == nil {
		return textBox{}, false
	}
	l := m.layout()
	ex, ey := m.editorOrigin()
	id := m.cur + "|" + m.reqTab
	switch {
	case m.focus == focusURL:
		return lineBox(m.cur+"|url", m.url.Value(), m.url.Position(), "", m.cur,
			func(v string, col int) {
				m.url.SetValue(v)
				m.url.SetCursor(col)
				m.commitTyped()
			},
			func() (int, int) { return l.treeW + 10 + cellOf(m.url.Value(), m.url.Position(), m.url.Width()), 3 }), true
	case m.focus != focusEditor:
	case m.table() != nil:
		t := m.ed.table
		items := kvParse(*m.tabText())
		if t.adding(items) {
			break
		}
		js := ""
		if m.reqTab == "Assert" && t.col == 0 {
			js = jscomplete.ModeAssert
		}
		return tableBox(t, id, js, m.cur, ex, ey, m.tabText(), m.synced), true
	case m.isForm():
		d := m.formData()
		if b, ok := formBox(m.ed.form, d, id, m.cur, ex, ey); ok {
			return b, true
		}
	case m.field() != nil:
		b := areaBox(id, &m.ta, ex, ey, scriptModes[m.reqTab], m.cur)
		b.gql = m.querySchema()
		put := b.replace
		b.replace = func(from, to int, s string, start, end int) {
			put(from, to, s, start, end)
			m.commitTyped()
		}
		return b, true
	}
	return textBox{}, false
}

// tableBox is the cell being edited of a table whose top left corner is at x, y.
func tableBox(t *kvTable, id, js, path string, x, y int, text *string, after func()) textBox {
	return lineBox(id+"|"+t.loaded, t.in.Value(), t.in.Position(), js, path,
		func(v string, col int) {
			t.in.SetValue(v)
			t.in.SetCursor(col)
			t.store(kvParse(*text), text)
			after()
		},
		func() (int, int) { return x + t.x + cellOf(t.in.Value(), t.in.Position(), t.w), y + t.y })
}

// formBox is the text row under a form's cursor.
func formBox(f *fieldForm, d formData, id, path string, x, y int) (textBox, bool) {
	r, ok := f.input(d)
	if !ok || !r.typed() {
		return textBox{}, false
	}
	return lineBox(id+"|"+r.key, f.in.Value(), f.in.Position(), "", path,
		func(v string, col int) {
			f.in.SetValue(v)
			f.in.SetCursor(col)
			d.set(r.key, v)
		},
		func() (int, int) {
			cx, cy := f.cell()
			return x + cx, y + cy
		}), true
}

func isNameRune(r rune) bool { return r == '_' || r == '-' || r == '.' || r == '$' || isWordRune(r) }

func isWordRune(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127
}

// completionAt finds what is being typed at caret.
func completionAt(text []rune, caret int, forced bool) (start int, braces, ok bool) {
	caret = min(max(caret, 0), len(text))
	for i := caret; i >= 2; i-- {
		if c := text[i-1]; c == '}' || c == '\n' {
			break
		}
		if text[i-1] == '{' && text[i-2] == '{' {
			return i, true, true
		}
	}
	if !forced {
		return 0, false, false
	}
	for start = caret; start > 0 && isNameRune(text[start-1]); start-- {
	}
	return start, false, true
}

// mergeVariables puts the unsaved variables before the known ones and in place of those they
// would replace. One that a run would not use, a runtime variable having its name, is left out.
func mergeVariables(draft, known []jscomplete.Suggestion) []jscomplete.Suggestion {
	source := map[string]string{}
	for _, v := range known {
		source[v.Label] = v.Source
	}
	var out []jscomplete.Suggestion
	seen := map[string]bool{}
	for _, v := range draft {
		if s, ok := source[v.Label]; ok && jscomplete.Outranks(s, v.Source) {
			continue
		}
		if !seen[v.Label] {
			seen[v.Label] = true
			out = append(out, v)
		}
	}
	for _, v := range known {
		if !seen[v.Label] {
			seen[v.Label] = true
			out = append(out, v)
		}
	}
	return out
}

// variables are the names defined for path, the unsaved ones of its Vars tab first.
func (m *Model) variables(path string) []jscomplete.Suggestion {
	var out, draft []jscomplete.Suggestion
	add := func(name, source string) {
		if name != "" {
			out = append(out, jscomplete.Suggestion{Label: name, Source: source})
		}
	}
	if d := m.docs[path]; d != nil {
		for _, l := range parseLines(d.f.VarsPre) {
			if l.on {
				add(l.name, "request")
			}
		}
	}
	draft, out = out, nil
	reply, err := m.eng.Call("completions", map[string]any{"path": path})
	if err != nil {
		m.status = err.Error()
		return mergeVariables(draft, nil)
	}
	for _, v := range listOf(reply["variables"]) {
		add(str(v["name"]), str(v["source"]))
	}
	funcs, _ := reply["functions"].([]any)
	var names []string
	for _, f := range funcs {
		names = append(names, "$"+str(f))
	}
	slices.Sort(names)
	for _, n := range names {
		add(n, "function")
	}
	return mergeVariables(draft, out)
}

// matches lists names that start with prefix first.
func matches(all []jscomplete.Suggestion, prefix string) []jscomplete.Suggestion {
	want := strings.ToLower(prefix)
	var head, tail []jscomplete.Suggestion
	for _, s := range all {
		switch n := strings.ToLower(s.Label); {
		case strings.HasPrefix(n, want) || strings.HasPrefix(strings.TrimPrefix(n, "$"), want):
			head = append(head, s)
		case strings.Contains(n, want):
			tail = append(tail, s)
		}
	}
	return append(head, tail...)
}

// jsContext is what script completion knows: the last response of the request.
func (m *Model) jsContext(mode, path string) jscomplete.Context {
	c := jscomplete.Context{Mode: mode}
	r := m.results[path]
	if r == nil {
		return c
	}
	if len(r.Body) <= 4<<20 && json.Unmarshal([]byte(r.Body), &c.Body) != nil {
		c.Body = nil
	}
	for _, h := range r.Headers {
		c.Headers = append(c.Headers, strings.ToLower(h.Key))
	}
	slices.Sort(c.Headers)
	c.Headers = slices.Compact(c.Headers)
	return c
}

var scriptGetter = map[string]string{
	"runtime": "bru.getVar", "env": "bru.getEnvVar", "global": "bru.getGlobalEnvVar",
	"collection": "bru.getCollectionVar", "folder": "bru.getFolderVar", "request": "bru.getRequestVar",
}

// complete opens, narrows or closes the list to suit what is before the cursor.
func (m *Model) complete(forced bool) {
	b, ok := m.typingIn()
	if !ok {
		m.comp = nil
		return
	}
	c := m.comp
	if c == nil || c.target != b.id {
		c = &completion{target: b.id}
	}
	forced = forced || c.forced
	start, braces, ok := completionAt(b.text, b.caret, forced && b.js == "")
	var items []jscomplete.Suggestion
	vars := func() []jscomplete.Suggestion {
		if !c.asked {
			c.vars, c.asked = m.variables(b.path), true
		}
		return c.vars
	}
	gql := false
	if b.gql != nil && !braces {
		if at, found, has := b.gql.Complete(b.text, b.caret, forced); has {
			start, items, gql = at, found, true
		}
	}
	switch {
	case gql:
	case ok:
		items = matches(vars(), string(b.text[start:b.caret]))
		for i := range items {
			items[i].Insert = items[i].Label
		}
	case b.js != "":
		res, found := jscomplete.Suggest(m.jsContext(b.js, b.path), b.text, b.caret, forced)
		start, items = res.Start, res.Items
		if forced && !res.Member && b.js != jscomplete.ModeAssert {
			// Variables, as the code that reads them.
			start = res.Start
			for _, v := range matches(vars(), res.Prefix) {
				if get := scriptGetter[v.Source]; get != "" {
					v.Insert = get + `("` + v.Label + `")`
					items = append(items, v)
					found = true
				}
			}
		}
		if !found {
			items = nil
		}
	}
	if len(items) == 0 {
		m.comp = nil
		return
	}
	if c.closed && c.start == start && !forced {
		m.comp = c
		return
	}
	prefix := string(b.text[min(start, b.caret):b.caret])
	if c.start != start || c.prefix != prefix {
		c.at, c.top = 0, 0
	}
	c.start, c.prefix, c.braces, c.items, c.forced, c.closed = start, prefix, braces, items, forced, false
	c.at, c.gql = max(min(c.at, len(items)-1), 0), gql
	m.comp = c
}

func (m *Model) completing() bool { return m.comp != nil && !m.comp.closed && len(m.comp.items) > 0 }

// afterKey keeps the list in step with the box once a key has been handled.
func (m *Model) afterKey(was textBox, had bool) {
	b, ok := m.typingIn()
	switch {
	case !ok:
		m.comp = nil
	case had && was.id == b.id && string(was.text) != string(b.text):
		if m.comp != nil && m.comp.target == b.id && m.comp.closed && b.js != "" {
			m.comp.closed = false
		}
		m.complete(false)
	case m.comp != nil && m.comp.target != b.id:
		m.comp = nil
	case m.completing() && had && b.caret != was.caret:
		m.complete(false)
	}
}

// completionKey gives the open list its keys, and Ctrl+Space opens it.
func (m *Model) completionKey(k string) bool {
	if k == "ctrl+space" {
		if _, ok := m.typingIn(); ok {
			m.comp = nil
			m.complete(true)
			return true
		}
	}
	if !m.completing() {
		return false
	}
	c := m.comp
	switch k {
	case "up":
		c.at = (c.at + len(c.items) - 1) % len(c.items)
	case "down":
		c.at = (c.at + 1) % len(c.items)
	case "enter", "tab":
		m.accept(c.at)
	case "esc":
		c.closed, c.forced = true, false
	default:
		return false
	}
	return true
}

// accept replaces the typed prefix with suggestion i.
func (m *Model) accept(i int) {
	b, ok := m.typingIn()
	c := m.comp
	m.comp = nil
	if !ok || c == nil || i < 0 || i >= len(c.items) || b.caret < c.start {
		return
	}
	it := c.items[i]
	from := max(c.start-it.Back, 0)
	to := b.caret
	s, start, end := it.Insert, 0, 0
	switch {
	case c.gql:
		end = len([]rune(s))
		start = end
	case c.braces:
		if strings.HasPrefix(string(b.text[to:]), "}}") {
			to += 2
		}
		s += "}}"
		end = len([]rune(s))
		start = end
	case b.js != "":
		s, start, end = jscomplete.WithIndent(s, jscomplete.LineIndent(b.text, from))
	default:
		s = "{{" + s + "}}"
		end = len([]rune(s))
		start = end
	}
	// A box only takes back what is before its cursor.
	if to > b.caret {
		s = strings.TrimSuffix(s, "}}")
		b.replace(from, b.caret, s, len([]rune(s))+2, len([]rune(s))+2)
		return
	}
	b.replace(from, to, s, start, end)
}

// completionView draws the list under the cursor, or above it when there is no room.
func (m *Model) completionView(screen string) string {
	if !m.completing() {
		return screen
	}
	c := m.comp
	b, ok := m.typingIn()
	if !ok || b.id != c.target {
		return screen
	}
	height := strings.Count(screen, "\n") + 1
	x, y := b.cell()
	width, doc := 0, ""
	for _, s := range c.items {
		width = max(width, lipgloss.Width(clean(s.Label))+lipgloss.Width(s.Source)+5)
	}
	if it := c.items[c.at]; it.Doc != "" {
		doc = it.Doc
	} else {
		doc = it.Detail
	}
	width = max(width, lipgloss.Width(doc)+3)
	c.w = min(max(width, 24), 64, m.w)
	foot := 0
	if doc != "" {
		foot = 1
	}
	room := func(rows int) int { return max(min(len(c.items), 6, rows-foot-2), 1) }
	below, above := height-y-1, y
	c.x = max(min(x, m.w-c.w), 0)
	if below >= room(below)+foot+2 && (below >= 6 || below >= above) {
		c.rows, c.y = room(below), y+1
	} else {
		c.rows = room(above)
		c.y = max(y-c.rows-foot-2, 0)
	}
	c.top = max(min(c.top, c.at, len(c.items)-c.rows), c.at-c.rows+1, 0)
	var list []string
	for i := c.top; i < c.top+c.rows && i < len(c.items); i++ {
		s := c.items[i]
		right := muted.Render(clean(s.Source) + " ")
		row := pad(" "+clean(s.Label), c.w-2-lipgloss.Width(right)) + right
		if i == c.at {
			row = chosen.Render(stripped(row))
		}
		list = append(list, row)
	}
	if foot > 0 {
		list = append(list, muted.Render(" "+clean(oneLine(doc))))
	}
	return splice(screen, c.x, c.y, box(list, c.w, len(list)+2, true))
}

// completionClick takes a suggestion under the mouse; a click elsewhere closes the list.
func (m *Model) completionClick(msg tea.MouseClickMsg) bool {
	if !m.completing() {
		m.comp = nil
		return false
	}
	c := m.comp
	row := msg.Y - c.y - 1
	if msg.Button == tea.MouseLeft && msg.X >= c.x && msg.X < c.x+c.w && row >= 0 && row < c.rows {
		m.accept(c.top + row)
		return true
	}
	m.comp = nil
	return false
}
