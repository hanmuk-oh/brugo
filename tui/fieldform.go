package tui

// A short form edited in place: text, toggle and choice rows, one a line. The request's Auth
// and Settings tabs and the folder and collection Auth tab use it.

import (
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type formRow struct {
	key, label string
	choices    []string
	toggle     bool
	secret     bool
}

// authRows are the rows of the fields of mode that apply to what text holds.
func authRows(mode, text string) []formRow {
	var out []formRow
	for _, f := range visible(mode, text) {
		out = append(out, formRow{f.key, f.label, f.choices, f.toggle, f.secret})
	}
	return out
}

// formData is what a form shows now. scope names it, so that the input knows when it changed.
type formData struct {
	scope string
	rows  []formRow
	empty string // shown when there are no rows
	get   func(key string) string
	set   func(key, value string)
}

type fieldForm struct {
	id      string // zone prefix
	at, top int
	y       int // row of the cursor as drawn
	in      textinput.Model
	loaded  string
	reveal  bool // show secrets
}

func newFieldForm(id string) *fieldForm {
	f := &fieldForm{id: id, in: textinput.New()}
	f.in.Prompt = ""
	f.in.Focus()
	return f
}

const labelWidth = 19

func (r formRow) typed() bool { return !r.toggle && r.choices == nil }

// input is the row under the cursor, with the input filled with its value.
func (f *fieldForm) input(d formData) (formRow, bool) {
	f.at = max(min(f.at, len(d.rows)-1), 0)
	if len(d.rows) == 0 {
		return formRow{}, false
	}
	r := d.rows[f.at]
	if !r.typed() {
		return r, true
	}
	key := d.scope + "|" + r.key
	if v := clean(d.get(r.key)); key != f.loaded || f.in.Value() != v {
		f.loaded = key
		f.in.SetValue(v)
		f.in.CursorEnd()
	}
	f.in.EchoMode = textinput.EchoNormal
	if r.secret && !f.reveal && !strings.HasPrefix(f.in.Value(), "{{") {
		f.in.EchoMode = textinput.EchoPassword
	}
	return r, true
}

// flip turns a toggle over, or steps a choice.
func flip(d formData, r formRow, delta int) {
	v := d.get(r.key)
	if r.toggle {
		d.set(r.key, strconv.FormatBool(v != "true"))
	} else if n := len(r.choices); n > 0 {
		i := slices.Index(r.choices, v)
		d.set(r.key, r.choices[((i+delta)%n+n)%n])
	}
}

func (f *fieldForm) drop(m *Model, d formData, r formRow) {
	m.openDrop(f.id+"choice", r.choices, slices.Index(r.choices, d.get(r.key)), func(i int) { d.set(r.key, r.choices[i]) })
}

func (f *fieldForm) key(m *Model, d formData, msg tea.KeyPressMsg) (tea.Cmd, bool) {
	r, ok := f.input(d)
	if !ok {
		return nil, false
	}
	k := msg.String()
	switch k {
	case "up":
		f.at = max(f.at-1, 0)
	case "down":
		f.at = min(f.at+1, len(d.rows)-1)
	case "tab":
		if f.at == len(d.rows)-1 {
			return nil, false
		}
		f.at++
	case "enter":
		switch {
		case r.choices != nil:
			f.drop(m, d, r)
		case r.toggle:
			flip(d, r, 1)
		default:
			f.at = min(f.at+1, len(d.rows)-1)
		}
	default:
		if !r.typed() {
			switch k {
			case "space", "right":
				flip(d, r, 1)
			case "left":
				flip(d, r, -1)
			default:
				return nil, msg.Text != ""
			}
			return nil, true
		}
		if msg.Text == "" && !slices.Contains(editKeys, k) {
			return nil, false
		}
		return f.update(d, msg), true
	}
	return nil, true
}

// editKeys are the keys a one-line input acts on, besides those that type something.
var editKeys = []string{"backspace", "delete", "left", "right", "home", "end",
	"ctrl+a", "ctrl+e", "ctrl+k", "ctrl+u", "ctrl+w", "ctrl+v", "ctrl+left", "ctrl+right", "alt+backspace"}

// update takes keys, pastes and cursor blinks for the input.
func (f *fieldForm) update(d formData, msg tea.Msg) tea.Cmd {
	r, ok := f.input(d)
	if !ok || !r.typed() {
		return nil
	}
	was := f.in.Value()
	var cmd tea.Cmd
	f.in, cmd = f.in.Update(msg)
	if v := f.in.Value(); v != was {
		d.set(r.key, v)
	}
	return cmd
}

func (f *fieldForm) view(m *Model, d formData, w, h int, focused bool) []string {
	if focused {
		f.input(d)
	}
	f.at = max(min(f.at, len(d.rows)-1), 0)
	f.top = max(min(f.top, f.at, len(d.rows)-h), f.at-h+1, 0)
	var out []string
	for i := f.top; i < len(d.rows) && i < f.top+h; i++ {
		r := d.rows[i]
		cur := focused && i == f.at
		label := muted.Render(pad(" "+r.label, labelWidth))
		if cur {
			label = accent.Render(pad("›"+r.label, labelWidth))
			f.y = len(out)
		}
		v := clean(d.get(r.key))
		vw := w - labelWidth - 1
		switch {
		case r.toggle:
			box := "[ ]"
			if v == "true" {
				box = "[x]"
			}
			v = box
		case r.choices != nil:
			v = button.Render(v + " ▾")
			if cur {
				v = m.z.Mark(f.id+"choice", v)
			}
		case cur:
			f.in.SetWidth(vw - 1)
			v = f.in.View()
		case r.secret && !f.reveal && v != "" && !strings.HasPrefix(v, "{{"):
			v = "••••••"
		}
		out = append(out, m.z.Mark(f.id+strconv.Itoa(i), label+pad(v, vw)))
	}
	if len(d.rows) == 0 {
		out = append(out, muted.Render(" "+d.empty))
	}
	for len(out) < h {
		out = append(out, "")
	}
	return out
}

// click acts on a click on one of the form's rows and reports whether it was one.
func (f *fieldForm) click(m *Model, d formData, msg tea.MouseClickMsg) bool {
	for i := f.top; i < len(d.rows); i++ {
		id := f.id + strconv.Itoa(i)
		if !m.in(id, msg) {
			continue
		}
		f.at = i
		x, _ := m.z.Get(id).Pos(msg)
		r, _ := f.input(d)
		switch {
		case x < labelWidth:
		case r.toggle:
			flip(d, r, 1)
		case r.choices != nil:
			m.render() // so that the list opens under this row
			f.drop(m, d, r)
		case lipgloss.Width(f.in.Value()) < f.in.Width():
			f.in.SetCursor(runeAt(f.in.Value(), x-labelWidth))
		}
		return true
	}
	return false
}

func (f *fieldForm) wheel(delta int, d formData) {
	step := 1
	if delta < 0 {
		step = -1
	}
	f.at = max(min(f.at+step, len(d.rows)-1), 0)
}

// cell is where the input's cursor is, from the form's top left corner.
func (f *fieldForm) cell() (x, y int) {
	return labelWidth + cellOf(f.in.Value(), f.in.Position(), f.in.Width()), f.y
}

// emptyAuth says why an auth mode has no fields.
func emptyAuth(mode string) string {
	switch {
	case mode == "inherit":
		return "Uses the auth of the folder or the collection"
	case mode == "none":
		return "No authentication"
	case !slices.Contains(authModes(), mode):
		return "brugo can't send this auth type; it is kept as it is"
	}
	return "No settings for this auth type"
}
