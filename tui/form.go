package tui

// A small form over a screen: lines of input and tick boxes.

import (
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

type formField struct {
	label       string
	input       textinput.Model
	box, on     bool // a tick box, and whether it is ticked
	secret      bool // masked unless the form reveals
	orig, shown string
	was         bool
}

// value is what was typed; an untouched field keeps its exact original.
func (f *formField) value() string {
	if f.input.Value() == f.shown {
		return f.orig
	}
	return strings.ReplaceAll(f.input.Value(), "⏎", "\n")
}

func textField(label, value string) *formField {
	f := &formField{label: label, input: textinput.New(), orig: value}
	f.input.Prompt = ""
	f.input.SetValue(strings.ReplaceAll(clean(value), "\n", "⏎"))
	f.input.CursorEnd()
	f.shown = f.input.Value()
	return f
}

func tickField(label string, on bool) *formField {
	return &formField{label: label, box: true, on: on, was: on}
}

type inputForm struct {
	m            *Model
	title, note  string
	fields       []*formField
	at           int
	reveal       bool
	save, cancel func()
}

func (f *inputForm) dirty() bool {
	for _, x := range f.fields {
		if x.on != x.was || (!x.box && x.input.Value() != x.shown) {
			return true
		}
	}
	return false
}

func (f *inputForm) focus(i int) tea.Cmd {
	f.at = (i + len(f.fields)) % len(f.fields)
	var cmd tea.Cmd
	for j, x := range f.fields {
		if j == f.at && !x.box {
			cmd = x.input.Focus()
		} else if !x.box {
			x.input.Blur()
		}
	}
	return cmd
}

func (f *inputForm) leave() {
	if f.dirty() {
		f.m.confirm("Discard what was typed?", func() tea.Cmd { f.cancel(); return nil })
		return
	}
	f.cancel()
}

func (f *inputForm) key(msg tea.KeyPressMsg) tea.Cmd {
	cur := f.fields[f.at]
	switch k := msg.String(); {
	case k == "esc":
		f.leave()
	case k == "enter":
		f.save()
	case k == "tab" || k == "down":
		return f.focus(f.at + 1)
	case k == "shift+tab" || k == "up":
		return f.focus(f.at - 1)
	case cur.box:
		if k == "space" {
			cur.on = !cur.on
		}
	default:
		return f.update(msg)
	}
	return nil
}

func (f *inputForm) update(msg tea.Msg) tea.Cmd {
	cur := f.fields[f.at]
	if cur.box {
		return nil
	}
	var cmd tea.Cmd
	cur.input, cmd = cur.input.Update(msg)
	return cmd
}

func (f *inputForm) click(msg tea.MouseClickMsg) tea.Cmd {
	switch {
	case f.m.in("form:ok", msg):
		f.save()
	case f.m.in("form:cancel", msg):
		f.leave()
	default:
		for i, x := range f.fields {
			if f.m.in("field:"+strconv.Itoa(i), msg) {
				if x.box {
					x.on = !x.on
				}
				return f.focus(i)
			}
		}
	}
	return nil
}

func (f *inputForm) view(w, h int) string {
	m := f.m
	out := []string{" " + accent.Render(clean(f.title)), ""}
	for i, x := range f.fields {
		label := pad(x.label, 12)
		if i == f.at {
			label = accent.Render(label)
		} else {
			label = muted.Render(label)
		}
		v := ""
		if x.box {
			v = "[ ]"
			if x.on {
				v = "[x]"
			}
		} else {
			x.input.EchoMode = textinput.EchoNormal
			if x.secret && !f.reveal {
				x.input.EchoMode = textinput.EchoPassword
			}
			x.input.SetWidth(max(w-18, 1))
			v = x.input.View()
		}
		out = append(out, m.z.Mark("field:"+strconv.Itoa(i), " "+label+" "+pad(v, w-16)))
	}
	out = append(out, "", " "+m.z.Mark("form:ok", button.Render("OK ⏎"))+" "+
		m.z.Mark("form:cancel", button.Render("Cancel Esc"))+muted.Render("  Tab next · Space ticks"))
	if f.note != "" {
		out = append(out, "", " "+muted.Render(f.note))
	}
	return box(out, w, h, true)
}

// buttons draws a row of them; ids are prefix:name.
func (m *Model) buttons(prefix string, namesAndLabels ...string) string {
	s := ""
	for i := 0; i < len(namesAndLabels); i += 2 {
		s += " " + m.z.Mark(prefix+":"+namesAndLabels[i], button.Render(namesAndLabels[i+1]))
	}
	return s
}
