package ui

import (
	"image"
	"strings"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Ctrl+F in any multi-line text: a find panel over its top right corner.

type editorFind struct {
	focused, on       *widget.Editor // the text last focused; the one being searched
	query             widget.Editor
	grab              bool // focus the query field
	prev, next, close widget.Clickable

	text, q  string // what matches were found in and for
	matches  []match
	cur      int
	jump     bool
	settle   int  // frames in which the text may still be scrolled clear of the panel
	panelTag bool // keeps clicks off the text underneath
}

func (u *UI) openEditorFind(ed *widget.Editor) {
	f := &u.find
	f.on, f.grab, f.text, f.q = ed, true, "", ""
	f.query.SingleLine = true
	f.query.SetCaret(f.query.Len(), 0) // typing replaces the last query
}

func (f *editorFind) step(by int) {
	if n := len(f.matches); n > 0 {
		f.cur = (f.cur + by + n) % n
		f.jump = true
	}
}

// findKeys runs before the window's shortcuts, which would otherwise take Ctrl+F and Esc.
func (u *UI) findKeys(gtx C) {
	f := &u.find
	if u.modal != nil || u.palette != nil {
		return
	}
	if ed := f.focused; ed != nil {
		for {
			ev, ok := gtx.Event(key.Filter{Focus: ed, Name: "F", Required: key.ModShortcut})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				if ed == &u.resp.ed {
					u.openFind() // the response body has its own, which also covers huge ones
				} else {
					u.openEditorFind(ed)
				}
				gtx.Execute(op.InvalidateCmd{})
			}
		}
	}
	if f.on == nil {
		return
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &f.query, Name: key.NameReturn, Optional: key.ModShift},
			key.Filter{Focus: &f.query, Name: key.NameEnter, Optional: key.ModShift},
			key.Filter{Focus: &f.query, Name: key.NameEscape})
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch {
		case e.Name == key.NameEscape:
			gtx.Execute(key.FocusCmd{Tag: f.on})
			f.on = nil
		case e.Modifiers.Contain(key.ModShift):
			f.step(-1)
		default:
			f.step(1)
		}
		gtx.Execute(op.InvalidateCmd{})
		if f.on == nil {
			return
		}
	}
}

// codeText is codeEditor with the find panel floating over its top right corner while this
// editor is being searched. The text doesn't move for it.
func (u *UI) codeText(gtx C, ed *widget.Editor, hint string, lang int) D {
	f := &u.find
	if f.on != ed || !u.updateFind(gtx, ed) {
		return u.codeEditor(gtx, ed, hint, lang)
	}
	var cur match
	if len(f.matches) > 0 {
		cur = f.matches[min(f.cur, len(f.matches)-1)]
		if f.jump {
			ed.SetCaret(cur.end, cur.start) // selected, and scrolled into view
			f.settle = 2                    // then out from under the panel
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	f.jump = false
	panel, size := record(gtx, func(gtx C) D {
		return u.findPanel(gtx, &f.panelTag, gtx.Constraints.Max.X, &f.query, f.count(), &f.prev, &f.next, &f.close, len(f.matches) > 0)
	})
	dims := u.codeEditor(gtx, ed, hint, lang)
	paintMatches(gtx, ed, dims.Size, f.matches, cur)

	// Right of it stays the scrollbar; the box around the editor has room above.
	at0 := image.Pt(max(dims.Size.X-size.Size.X-gtx.Dp(8), 0), -gtx.Dp(4))
	if len(f.matches) > 0 {
		at0.Y += clearMatch(gtx, ed, cur, image.Rectangle{Min: at0, Max: at0.Add(size.Size)}, f.settle > 0)
	}
	f.settle = max(f.settle-1, 0)
	// A block shorter than the panel, inside a list, would have the next one drawn over it.
	over := dims.Size.Y < at0.Y+size.Size.Y && u.modal == nil && u.palette == nil && u.popup == nil && !u.engineInfo.open
	m := op.Record(gtx.Ops)
	at(gtx, at0, panel)
	if call := m.Stop(); over {
		op.Defer(gtx.Ops, call)
	} else {
		call.Add(gtx.Ops)
	}
	if f.grab {
		f.grab = false
		gtx.Execute(key.FocusCmd{Tag: &f.query})
	}
	return dims
}

// matchBounds is the box around a match, in the editor's coordinates; empty when out of view.
func matchBounds(ed *widget.Editor, m match) image.Rectangle {
	var r image.Rectangle
	for _, reg := range ed.Regions(m.start, m.end, nil) {
		r = r.Union(reg.Bounds)
	}
	return r
}

// clearMatch keeps the current match out from under the panel, which covers r. After a jump
// the text is scrolled down when it can be; where it can't, as on the first lines, the result
// is how far the panel has to be lowered instead.
func clearMatch(gtx C, ed *widget.Editor, cur match, r image.Rectangle, jumped bool) int {
	hit := matchBounds(ed, cur)
	if !hit.Overlaps(r) {
		return 0
	}
	need := r.Max.Y + gtx.Dp(2) - hit.Min.Y
	if s, ok := scrollOf(ed); ok && jumped && int(s.off.Int()) >= need {
		s.off.SetInt(s.off.Int() - int64(need))
		gtx.Execute(op.InvalidateCmd{})
		return 0
	}
	return hit.Max.Y + gtx.Dp(2) - r.Min.Y
}

// updateFind handles the panel's input and searches. It is false once the panel is closed.
func (u *UI) updateFind(gtx C, ed *widget.Editor) bool {
	f := &u.find
	for {
		if _, ok := f.query.Update(gtx); !ok {
			break
		}
	}
	if f.close.Clicked(gtx) {
		f.on = nil
		gtx.Execute(key.FocusCmd{Tag: ed})
		gtx.Execute(op.InvalidateCmd{})
		return false
	}
	if f.prev.Clicked(gtx) {
		f.step(-1)
	}
	if f.next.Clicked(gtx) {
		f.step(1)
	}
	if text, q := ed.Text(), f.query.Text(); text != f.text || q != f.q {
		f.jump = q != f.q && q != ""
		f.text, f.q = text, q
		f.matches, f.cur = findMatches(wholeText(text), q), 0
	}
	return true
}

func (f *editorFind) count() string {
	s := findState{matches: f.matches, cur: f.cur}
	s.ed.SetText(strings.Repeat("x", min(f.query.Len(), 1)))
	return s.count()
}

// findPanel is the small floating find bar, at most avail wide. Nothing under it gets the
// pointer.
func (u *UI) findPanel(gtx C, tag *bool, avail int, query *widget.Editor, count string, prev, next, closeBtn *widget.Clickable, any bool) D {
	width := max(min(gtx.Dp(300), avail-gtx.Dp(sp4)), min(gtx.Dp(150), avail))
	g := gtx
	g.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, gtx.Dp(80))}
	col := colMuted
	if count == "No matches" {
		col = colFail
	}
	m := op.Record(gtx.Ops)
	dims := swallow(g, tag, func(gtx C) D {
		return surface(gtx, radCtl, func(gtx C) D {
			return layout.UniformInset(3).Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D { return u.findInput(gtx, query) }),
					layout.Rigid(func(gtx C) D {
						// A narrow pane has no room for the count; a failed search turns the field red.
						if width < gtx.Dp(220) || count == "" {
							return D{}
						}
						return layout.Inset{Left: 6, Right: 2}.Layout(gtx, u.label(fsCaption, count, col, font.Font{}))
					}),
					layout.Rigid(gap(2)),
					layout.Rigid(u.smallIcon(prev, arrowUp, &colFg, any)),
					layout.Rigid(u.smallIcon(next, arrowDown, &colFg, any)),
					layout.Rigid(u.smallIcon(closeBtn, closeIcon, &colFail, true)),
				)
			})
		})
	})
	call := m.Stop()
	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	pointer.CursorDefault.Add(gtx.Ops)
	semantic.DescriptionOp(findPanelName).Add(gtx.Ops)
	area.Pop()
	call.Add(gtx.Ops)
	return dims
}

// findPanelName tells the panel apart from what it floats over.
const findPanelName = "Find panel"

// findInput is the panel's field, lower than the fields of a form.
func (u *UI) findInput(gtx C, ed *widget.Editor) D {
	height := gtx.Dp(chipH)
	size := image.Pt(gtx.Constraints.Max.X, height)
	edge := colCtlBorder
	if gtx.Focused(ed) {
		edge = colAccent
	}
	frame(gtx, size, radSm, colBg, edge)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(max(size.X-gtx.Dp(12), 0), height)}
	g.Constraints.Min.X = g.Constraints.Max.X
	content, dims := record(g, func(gtx C) D {
		e := material.Editor(u.th, ed, "Find")
		e.TextSize, e.Color, e.HintColor = fsSmall, colFg, colMuted
		d := e.Layout(gtx)
		u.completion(gtx, ed, langNone)
		return d
	})
	at(gtx, image.Pt(gtx.Dp(6), (height-dims.Size.Y)/2), content)
	return D{Size: size}
}
