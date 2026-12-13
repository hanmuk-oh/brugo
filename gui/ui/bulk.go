package ui

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
)

// Bulk edit: rows as `name:value` lines, `//` in front for disabled ones (as in Bruno).

type bulkState struct {
	on          bool
	toggle      widget.Clickable
	ed          widget.Editor
	read, shown string // editor text last parsed, and the rows it stood for
}

func serializeBulk(rows []*kvRow) string {
	var out []string
	for _, r := range rows {
		k, v := r.key.Text(), r.val.Text()
		if k == "" && v == "" {
			continue
		}
		line := k + ":" + v
		if !r.on.Value {
			line = "//" + line
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// parseBulk reads the lines back, keeping the hidden fields of rows that keep their name.
func parseBulk(text string, old []*kvRow) []*kvRow {
	byName := map[string][]*kvRow{}
	for _, r := range old {
		byName[r.key.Text()] = append(byName[r.key.Text()], r)
	}
	var rows []*kvRow
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		rest, disabled := strings.CutPrefix(line, "//")
		rest = strings.TrimSpace(rest)
		if rest == "" {
			continue
		}
		name, value, _ := strings.Cut(rest, ":")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		var orig map[string]any
		if same := byName[name]; len(same) > 0 {
			orig, byName[name] = same[0].orig, same[1:]
		}
		rows = append(rows, newRow(name, value, !disabled, orig))
	}
	return rows
}

// bulkTable is a titled table that can switch to text. changed is called after the text edits
// the rows.
func (u *UI) bulkTable(d *draft, id, title string, rows *[]*kvRow, add *widget.Clickable, changed func()) []layout.Widget {
	b := d.bulks[id]
	if b == nil {
		b = &bulkState{}
		d.bulks[id] = b
	}
	head := func(gtx C) D {
		if b.toggle.Clicked(gtx) {
			b.on = !b.on
			if b.on {
				b.read = serializeBulk(*rows)
				b.shown = b.read
				b.ed.SetText(b.read)
			}
		}
		label := "Bulk edit"
		if b.on {
			label = "Key/value edit"
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, u.label(fsSmall, title, colMuted, boldFont)),
			layout.Rigid(u.button(&b.toggle, label, false, true)),
		)
	}
	body := func(gtx C) D {
		if !b.on {
			return u.table(rows, add, "name", "value")(gtx)
		}
		apply := func() bool {
			t := b.ed.Text()
			if t == b.read {
				return false
			}
			*rows = parseBulk(t, *rows)
			b.read, b.shown = t, serializeBulk(*rows)
			if changed != nil {
				changed()
			}
			return true
		}
		if s := serializeBulk(*rows); !apply() && s != b.shown { // e.g. the URL was edited
			b.ed.SetText(s)
			b.read, b.shown = s, s
		}
		dims := area(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			gtx.Constraints.Min.Y = gtx.Dp(140)
			return u.codeText(gtx, &b.ed, "name:value\n//disabled:value", langNone)
		})
		// Typing is applied as soon as the editor has it: a Ctrl+S may be the next event.
		if apply() {
			gtx.Execute(op.InvalidateCmd{})
		}
		return dims
	}
	return []layout.Widget{head, body}
}

// paramsChanged rewrites the URL after the query rows were replaced wholesale.
func (d *draft) paramsChanged() {
	d.syncURLFromParams()
	d.paramCount = len(d.params)
	for _, r := range d.params {
		r.wasOn, r.syncKey, r.syncVal = r.on.Value, r.key.Text(), r.val.Text()
	}
}
