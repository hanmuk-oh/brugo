package ui

import (
	"image"
	"slices"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
)

// Key/value rows: reordering, and the value cells that are more than a text field.

type rowExtra struct {
	up, down, pick, plain widget.Clickable

	// assertions: val holds "operator value"; these edit its two halves
	opDD     dropdown
	arg      widget.Editor
	op       string
	composed string
	parsed   bool
}

type valueCell func(gtx C, r *kvRow) D

// rowsTable edits key/value rows. add == nil means the rows are fixed (path params). key is
// the share of the width the name gets.
func (u *UI) rowsTable(rows *[]*kvRow, add *widget.Clickable, key float32, keyHint string, value valueCell) layout.Widget {
	return func(gtx C) D {
		if add != nil && add.Clicked(gtx) {
			*rows = append(*rows, newRow("", "", true, nil))
		}
		for i, r := range *rows {
			if r.del.Clicked(gtx) {
				*rows = slices.Delete(slices.Clone(*rows), i, i+1)
				break
			}
			up, down := r.up.Clicked(gtx), r.down.Clicked(gtx)
			if up {
				moveRow(*rows, i, i-1)
			}
			if down {
				moveRow(*rows, i, i+1)
			}
			if up || down {
				gtx.Execute(op.InvalidateCmd{}) // the URL follows on the next frame
			}
		}
		arrows := !narrow(gtx, 300)
		stacked := narrow(gtx, 260) // too little for two columns: the value goes under the name
		var children []layout.FlexChild
		for i, r := range *rows {
			children = append(children, layout.Rigid(func(gtx C) D {
				return layout.Inset{Bottom: sp1}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(u.checkBox(&r.on, "")),
						layout.Rigid(gap(sp1)),
						layout.Flexed(1, func(gtx C) D {
							name := func(gtx C) D {
								r.key.ReadOnly = r.fixedKey
								return u.input(gtx, &r.key, keyHint)
							}
							val := func(gtx C) D { return value(gtx, r) }
							if stacked {
								gtx.Constraints.Min.X = gtx.Constraints.Max.X
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(name), layout.Rigid(vgap(sp1)), layout.Rigid(val), layout.Rigid(vgap(sp1)))
							}
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(key, name), layout.Rigid(gap(4)), layout.Flexed(1-key, val))
						}),
						layout.Rigid(func(gtx C) D {
							if add == nil {
								return D{}
							}
							del := layout.Rigid(u.smallIcon(&r.del, closeIcon, &colFail, true))
							if !arrows {
								return layout.Flex{}.Layout(gtx, del)
							}
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(u.smallIcon(&r.up, arrowUp, &colFg, i > 0)),
								layout.Rigid(u.smallIcon(&r.down, arrowDown, &colFg, i < len(*rows)-1)),
								del,
							)
						}),
					)
				})
			}))
		}
		if add != nil {
			children = append(children, layout.Rigid(u.addBelow(add, "Add")))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
}

func moveRow(rows []*kvRow, i, j int) {
	if j < 0 || j >= len(rows) {
		return
	}
	rows[i], rows[j] = rows[j], rows[i]
	// Order alone is invisible to syncURL, which compares row by row: make it rewrite the URL.
	rows[i].wasOn = !rows[i].on.Value
}

func (u *UI) textValue(hint string) valueCell {
	return func(gtx C, r *kvRow) D {
		r.val.ReadOnly = r.readOnly
		return u.input(gtx, &r.val, hint)
	}
}

// ---- multipart rows: a value is text or a file ----

func (r *kvRow) isFile() bool { return str(r.orig["type"]) == "file" }

// setOrig changes a preserved field without touching the map the row was loaded from.
func (r *kvRow) setOrig(typ string, value any) {
	m := map[string]any{}
	for k, v := range r.orig {
		m[k] = v
	}
	m["type"], m["value"] = typ, value
	r.orig = m
}

func (r *kvRow) setFile(path string) {
	r.setOrig("file", []any{path})
	r.readOnly = true
	r.showPath(path)
	if strings.TrimSpace(r.key.Text()) == "" {
		r.key.SetText("file")
	}
}

// showPath fills the value with a path, scrolled to the file name.
func (r *kvRow) showPath(path string) {
	r.val.SetText(path)
	r.val.SetCaret(r.val.Len(), r.val.Len())
}

// compact is a button for inside a table row, where width is short.
func (u *UI) compact(b *widget.Clickable, label string) layout.Widget {
	return func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		return u.push(b, label, btnStyle{}, true)(gtx)
	}
}

func (r *kvRow) setText() {
	r.setOrig("text", "")
	r.readOnly = false
	r.val.SetText("")
}

func (u *UI) multipartValue() valueCell {
	return func(gtx C, r *kvRow) D {
		if r.pick.Clicked(gtx) {
			u.choosePath(false, r.setFile)
		}
		if r.plain.Clicked(gtx) {
			r.setText()
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D { return u.textValue("value")(gtx, r) }),
			layout.Rigid(gap(4)),
			layout.Rigid(u.compact(&r.pick, "File…")),
			layout.Rigid(func(gtx C) D {
				if !r.isFile() {
					return D{}
				}
				return layout.Inset{Left: 4}.Layout(gtx, u.compact(&r.plain, "Text"))
			}),
		)
	}
}

// ---- assertion rows: an operator dropdown and its operand ----

var assertOps = []string{"eq", "neq", "gt", "gte", "lt", "lte", "in", "notIn", "contains", "notContains",
	"length", "matches", "notMatches", "startsWith", "endsWith", "between",
	"isEmpty", "isNotEmpty", "isNull", "isUndefined", "isDefined", "isTruthy", "isFalsy",
	"isJson", "isNumber", "isString", "isBoolean", "isArray"}

var assertLabels = func() []string {
	out := slices.Clone(assertOps)
	out[0], out[1] = "equals", "notEquals"
	return out
}()

func unaryOp(op string) bool { return strings.HasPrefix(op, "is") }

// parseAssert splits a stored assertion like the Bruno app does: no known operator means eq.
func parseAssert(s string) (op, arg string) {
	op, arg, _ = strings.Cut(s, " ")
	switch {
	case !slices.Contains(assertOps, op):
		return "eq", s
	case unaryOp(op):
		return op, ""
	}
	return op, arg
}

func composeAssert(op, arg string) string {
	if unaryOp(op) {
		return op
	}
	return op + " " + arg
}

func (u *UI) assertValue() valueCell {
	return func(gtx C, r *kvRow) D {
		if !r.parsed || r.val.Text() != r.composed { // loaded, or changed from elsewhere
			r.parsed, r.composed = true, r.val.Text()
			var arg string
			r.op, arg = parseAssert(r.composed)
			r.arg.SingleLine = true
			r.arg.SetText(arg)
		}
		set := func() {
			r.composed = composeAssert(r.op, r.arg.Text())
			r.val.SetText(r.composed)
		}
		// Typing is applied right after the field has drawn: a Ctrl+S may be the next event.
		typed := func() {
			prev, was := parseAssert(r.composed)
			if r.op == prev && !unaryOp(r.op) && r.arg.Text() != was {
				set()
				gtx.Execute(op.InvalidateCmd{})
			}
		}
		operator := func(gtx C) D {
			r.opDD.alignLeft = true
			dims, i, ok := u.dropdown(gtx, &r.opDD, "", "", assertLabels, slices.Index(assertOps, r.op))
			if ok {
				r.op = assertOps[i]
				set()
			}
			return dims
		}
		value := func(gtx C) D {
			if unaryOp(r.op) {
				return D{Size: image.Pt(gtx.Constraints.Min.X, 0)}
			}
			dims := u.input(gtx, &r.arg, "value")
			typed()
			return dims
		}
		if narrow(gtx, 170) { // side by side, neither could be read
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
					return operator(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					if unaryOp(r.op) {
						return D{}
					}
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Inset{Top: sp1}.Layout(gtx, value)
				}),
			)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(fixedWidth(112, func(gtx C) D {
				gtx.Constraints.Min = image.Point{}
				return operator(gtx)
			})),
			layout.Flexed(1, value),
		)
	}
}
