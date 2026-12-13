package tui

// A key/value table: on/off box, two cells, delete button, "add row", and a bulk text mode.
//
// It edits a string of lines, "name: value"; "//" in front turns a row off and "/" marks a
// path parameter. A host keeps that string and hands it over:
//
//	t := newKVTable("env", "Name", "Value")
//	lines := t.view(m, text, w, h, focused)      // exactly h lines, w wide
//	cmd, used := t.key(msg, &text)               // unused keys are the host's
//	used = t.click(m, msg, &text)                // msg hit one of the table's zones
//	t.wheel(delta, text)
//	cmd = t.update(msg, &text)                   // pastes and cursor blinks
//
// Set t.bulk to edit the lines as text (view, key and update then use the table's own editor).
// kvParse and kvJoin convert between the string and rows.

import (
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type kvItem struct {
	Name, Value string
	Off, Path   bool
}

// splitLine cuts "name: value". The first ": " wins, so that names may hold a colon.
func splitLine(s string) (name, value string) {
	if n, v, ok := strings.Cut(s, ": "); ok {
		return n, v
	}
	if n, ok := strings.CutSuffix(s, ":"); ok {
		return n, ""
	}
	n, v, _ := strings.Cut(s, ":")
	return n, v
}

// kvParse is the rows of text: one a line.
func kvParse(text string) []kvItem {
	if text == "" {
		return nil
	}
	var out []kvItem
	for _, s := range strings.Split(text, "\n") {
		it := kvItem{}
		s = strings.TrimLeft(s, " ")
		if rest, ok := strings.CutPrefix(s, "//"); ok {
			s, it.Off = strings.TrimLeft(rest, " "), true
		} else if rest, ok := strings.CutPrefix(s, "/"); ok {
			s, it.Path = rest, true
		}
		it.Name, it.Value = splitLine(s)
		out = append(out, it)
	}
	return out
}

func kvJoin(items []kvItem) string {
	out := make([]string, len(items))
	for i, it := range items {
		p := ""
		if it.Off {
			p = "//"
		} else if it.Path {
			p = "/"
		}
		out[i] = p + it.Name + ": " + it.Value
	}
	return strings.Join(out, "\n")
}

type kvTable struct {
	id    string    // zone prefix, unique on screen
	heads [2]string // column titles
	radio bool      // only one row can be on
	bulk  bool

	row, col, top int // row is an index into the items; len(items) is "add row"
	in            textinput.Model
	loaded        string // the cell the input holds
	ta            textarea.Model
	taOn          bool

	x, y, w int // where the edited cell was drawn, within the view
}

func newKVTable(id, name, value string) *kvTable {
	t := &kvTable{id: id, heads: [2]string{name, value}, col: 0, in: textinput.New()}
	t.in.Prompt = ""
	t.in.Focus()
	return t
}

// reset puts the cursor back on the first cell, for when the table shows other text.
func (t *kvTable) reset() { t.row, t.col, t.top, t.loaded = 0, 0, 0, "" }

// order is the rows as drawn: the ordinary ones, "add row" (-1), then path parameters.
func (t *kvTable) order(items []kvItem) []int {
	var out, paths []int
	for i, it := range items {
		if it.Path {
			paths = append(paths, i)
		} else {
			out = append(out, i)
		}
	}
	return append(append(out, -1), paths...)
}

func (t *kvTable) adding(items []kvItem) bool { return t.row < 0 || t.row >= len(items) }

// load fills the input with the cell under the cursor.
func (t *kvTable) load(items []kvItem) {
	if t.adding(items) {
		t.row, t.loaded = len(items), ""
		return
	}
	it := items[t.row]
	if it.Path {
		t.col = 1
	}
	s := it.Name
	if t.col == 1 {
		s = it.Value
	}
	id := strconv.Itoa(t.row) + "." + strconv.Itoa(t.col)
	if id != t.loaded || t.in.Value() != clean(s) {
		t.in.SetValue(clean(s))
		t.in.CursorEnd()
		t.loaded = id
	}
}

// store writes the input back into the cell, if it was changed there.
func (t *kvTable) store(items []kvItem, text *string) {
	if t.adding(items) {
		return
	}
	p := &items[t.row].Name
	if t.col == 1 {
		p = &items[t.row].Value
	}
	if v := t.in.Value(); v != clean(*p) {
		*p = v
		*text = kvJoin(items)
	}
}

func (t *kvTable) add(text *string) {
	items := kvParse(*text)
	items = append(items, kvItem{Off: t.radio && slices.ContainsFunc(items, func(i kvItem) bool { return !i.Off })})
	*text = kvJoin(items)
	t.row, t.col, t.loaded = len(items)-1, 0, ""
}

func (t *kvTable) toggle(i int, text *string) {
	items := kvParse(*text)
	if i < 0 || i >= len(items) || items[i].Path {
		return
	}
	items[i].Off = !items[i].Off
	if t.radio && !items[i].Off {
		for j := range items {
			items[j].Off = j != i
		}
	}
	*text = kvJoin(items)
}

func (t *kvTable) remove(i int, text *string) {
	items := kvParse(*text)
	if i < 0 || i >= len(items) || items[i].Path {
		return
	}
	*text = kvJoin(slices.Delete(items, i, i+1))
	t.loaded = ""
}

// move steps the cursor along the drawn order.
func (t *kvTable) move(delta int, items []kvItem) {
	order := t.order(items)
	at := slices.Index(order, t.row)
	if t.adding(items) {
		at = slices.Index(order, -1)
	}
	at = max(min(at+delta, len(order)-1), 0)
	t.row = order[at]
	if t.row < 0 {
		t.row = len(items)
	}
}

func (t *kvTable) key(msg tea.KeyPressMsg, text *string) (tea.Cmd, bool) {
	if t.bulk {
		return t.update(msg, text), true
	}
	items := kvParse(*text)
	t.load(items)
	k, adding := msg.String(), t.adding(items)
	switch k {
	case "up":
		t.move(-1, items)
	case "down":
		t.move(1, items)
	case "enter":
		switch {
		case adding:
			t.add(text)
		case t.col == 0:
			t.col = 1
		case t.row == len(items)-1 && !items[t.row].Path:
			t.add(text)
		default:
			t.col = 0
			t.move(1, items)
		}
	case "tab":
		switch {
		case adding:
			return nil, false
		case t.col == 0:
			t.col = 1
		case t.row == len(items)-1:
			return nil, false
		default:
			t.col = 0
			t.move(1, items)
		}
	case "shift+tab":
		switch {
		case !adding && t.col == 1 && !items[t.row].Path:
			t.col = 0
		case t.row == t.order(items)[0] || len(items) == 0:
			return nil, false
		default:
			t.move(-1, items)
			t.col = 1
		}
	case "ctrl+t":
		t.toggle(t.row, text)
	case "ctrl+d":
		t.remove(t.row, text)
	default:
		if adding {
			switch {
			case k == "space":
				t.add(text)
			case msg.Text != "": // typing on "add row" adds one
				t.add(text)
				return t.key(msg, text)
			default:
				return nil, false
			}
			return nil, true
		}
		switch {
		case k == "left" && t.in.Position() == 0 && t.col == 1 && !items[t.row].Path:
			t.col = 0
		case k == "right" && t.in.Position() == len([]rune(t.in.Value())) && t.col == 0:
			t.col = 1
			t.load(items)
			t.in.CursorStart()
		case msg.Text != "" || slices.Contains([]string{"backspace", "delete", "left", "right", "home", "end",
			"ctrl+a", "ctrl+e", "ctrl+k", "ctrl+u", "ctrl+w", "ctrl+v", "ctrl+left", "ctrl+right", "alt+backspace"}, k):
			var cmd tea.Cmd
			t.in, cmd = t.in.Update(msg)
			t.store(items, text)
			return cmd, true
		default:
			return nil, false
		}
	}
	t.load(kvParse(*text))
	return nil, true
}

func (t *kvTable) update(msg tea.Msg, text *string) tea.Cmd {
	var cmd tea.Cmd
	if t.bulk {
		t.editor(*text)
		t.ta, cmd = t.ta.Update(msg)
		if t.ta.Value() != clean(*text) {
			*text = t.ta.Value()
		}
		return cmd
	}
	items := kvParse(*text)
	t.load(items)
	t.in, cmd = t.in.Update(msg)
	t.store(items, text)
	return cmd
}

// editor is the bulk mode's text area, holding text.
func (t *kvTable) editor(text string) {
	if !t.taOn {
		t.ta, t.taOn = textarea.New(), true
		t.ta.Prompt, t.ta.ShowLineNumbers, t.ta.CharLimit, t.ta.MaxHeight, t.ta.MaxWidth = "", false, 0, 0, 0
		t.ta.Focus()
	}
	if t.ta.Value() != clean(text) {
		t.ta.SetValue(clean(text))
	}
}

func (t *kvTable) wheel(delta int, text string) {
	if t.bulk {
		scroll(&t.ta, delta)
		return
	}
	items := kvParse(text)
	step := 1
	if delta < 0 {
		step = -1
	}
	t.move(step, items)
}

// click acts on a click on one of the table's zones and reports whether it was one.
func (t *kvTable) click(m *Model, msg tea.MouseClickMsg, text *string) bool {
	if t.bulk {
		return false
	}
	if m.in(t.id+"add", msg) {
		t.add(text)
		t.load(kvParse(*text))
		return true
	}
	items := kvParse(*text)
	for i := range items {
		n := strconv.Itoa(i)
		switch {
		case m.in(t.id+"on"+n, msg):
			t.toggle(i, text)
		case m.in(t.id+"del"+n, msg):
			t.remove(i, text)
		case m.in(t.id+"name"+n, msg), m.in(t.id+"value"+n, msg):
			t.row, t.col = i, 0
			id := t.id + "name" + n
			if m.in(t.id+"value"+n, msg) {
				t.col, id = 1, t.id+"value"+n
			}
			t.loaded = ""
			t.load(items)
			if x, _ := m.z.Get(id).Pos(msg); lipgloss.Width(t.in.Value()) < t.in.Width() {
				t.in.SetCursor(runeAt(t.in.Value(), x))
			}
			return true
		default:
			continue
		}
		t.load(kvParse(*text))
		return true
	}
	return false
}

// view draws h lines of width w: the titles, then the rows.
func (t *kvTable) view(m *Model, text string, w, h int, focused bool) []string {
	if t.bulk {
		t.editor(text)
		t.ta.SetWidth(w)
		t.ta.SetHeight(h)
		return strings.Split(t.ta.View(), "\n")
	}
	items := kvParse(text)
	if focused {
		t.load(items)
	}
	nameW := max((w-8)*2/5, 8)
	valueW := max(w-8-nameW, 8)
	out := []string{muted.Render(pad("    "+t.heads[0], 4+nameW) + " " + t.heads[1])}

	type drawn struct {
		row  int // item, -1 "add row", -2 the path heading
		text string
	}
	var rows []drawn
	at, heading := 0, false
	cell := func(i, col, width int, s string) string {
		if focused && i == t.row && col == t.col {
			t.in.SetWidth(width - 1)
			return m.z.Mark(t.id+[]string{"name", "value"}[col]+strconv.Itoa(i), pad(t.in.View(), width))
		}
		s = pad(clean(s), width)
		if items[i].Off {
			s = muted.Render(s)
		}
		return m.z.Mark(t.id+[]string{"name", "value"}[col]+strconv.Itoa(i), lipgloss.NewStyle().Underline(s == pad("", width)).Render(s))
	}
	for _, i := range t.order(items) {
		if i < 0 {
			s := "+ Add row"
			if focused && t.adding(items) {
				s, at = chosen.Render(s), len(rows)
			} else {
				s = muted.Render(s)
			}
			rows = append(rows, drawn{-1, "    " + m.z.Mark(t.id+"add", s)})
			continue
		}
		it := items[i]
		if it.Path && !heading {
			heading = true
			rows = append(rows, drawn{-2, muted.Render("Path params (from the URL)")})
		}
		if i == t.row {
			at = len(rows)
		}
		n := strconv.Itoa(i)
		box, del := "[x]", muted.Render("✕")
		if it.Off {
			box = "[ ]"
		}
		if t.radio {
			box = "(•)"
			if it.Off {
				box = "( )"
			}
		}
		var name string
		if it.Path {
			box, del, name = "   ", " ", pad(":"+clean(it.Name), nameW)
		} else {
			box, del, name = m.z.Mark(t.id+"on"+n, box), m.z.Mark(t.id+"del"+n, del), cell(i, 0, nameW, it.Name)
		}
		rows = append(rows, drawn{i, box + " " + name + " " + cell(i, 1, valueW, it.Value) + " " + del})
	}
	body := max(h-1, 1)
	t.top = max(min(t.top, at, len(rows)-body), at-body+1, 0)
	for k := t.top; k < len(rows) && k < t.top+body; k++ {
		if rows[k].row == t.row && !t.adding(items) {
			t.x, t.y, t.w = 4, 1+k-t.top, nameW
			if t.col == 1 {
				t.x, t.w = 5+nameW, valueW
			}
		}
		out = append(out, rows[k].text)
	}
	for len(out) < h {
		out = append(out, "")
	}
	return out[:h]
}
