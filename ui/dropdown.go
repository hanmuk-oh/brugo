package ui

import (
	"cmp"
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// offOpacity is how much of a choice that cannot be made still shows.
const offOpacity = 0.35

type dropdown struct {
	btn, scrim widget.Clickable
	items      []widget.Clickable // [0] is the "none" entry
	list       widget.List
	open       bool
	// An action under the options, such as editing them; "" = none.
	footer    string
	footerBtn widget.Clickable
	footerDo  func()
	alignLeft bool // menu lines up with the button's left edge instead of its right
	// colorOf colours the chosen value, as for request methods; nil = the text colour.
	colorOf func(string) color.NRGBA
	// 0 = the usual widths; long names such as gRPC methods want more.
	valueWidth, menuWidth unit.Dp
	// off greys out option i and keeps it from being picked; nil = all can be.
	off func(i int) bool
}

// dropdown draws "<caption>  value ▾" with a menu below. none names the "nothing selected"
// entry; "" means there is none. It returns the picked option index (-1 = none) when the user
// chooses one.
func (u *UI) dropdown(gtx C, d *dropdown, caption, none string, options []string, selected int) (D, int, bool) {
	first := 0 // items[first:] are the options
	if none != "" {
		first = 1
	}
	if len(d.items) != len(options)+first {
		d.items = make([]widget.Clickable, len(options)+first)
	}
	if d.btn.Clicked(gtx) {
		d.open = !d.open
	}
	if d.scrim.Clicked(gtx) {
		d.open = false
	}
	if d.footerBtn.Clicked(gtx) && d.footerDo != nil {
		d.open = false
		d.footerDo()
		gtx.Execute(op.InvalidateCmd{})
	}
	picked, ok := 0, false
	for i := range d.items {
		if d.items[i].Clicked(gtx) && (i < first || d.off == nil || !d.off(i-first)) {
			picked, ok, d.open = i-first, true, false
		}
	}

	value, valueCol := none, colMuted
	if selected >= 0 && selected < len(options) {
		value, valueCol = options[selected], colFg
		if d.colorOf != nil {
			valueCol = d.colorOf(value)
		}
	}
	dims := d.btn.Layout(gtx, func(gtx C) D {
		bg, edge, _ := controlColors(btnSecondary, true, d.btn.Hovered() || d.open || gtx.Focused(&d.btn), d.btn.Pressed())
		minW := gtx.Constraints.Min.X
		gtx.Constraints.Min = image.Point{}
		content, inner := record(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					// The value gives way first: the arrow stays inside the control.
					gtx.Constraints.Max.X = max(gtx.Constraints.Max.X-gtx.Dp(2*10+sp2+10), 0)
					return textRow(gtx,
						layout.Rigid(func(gtx C) D {
							if caption == "" {
								return D{}
							}
							return layout.Inset{Right: sp2}.Layout(gtx, u.label(fsCaption, caption, colMuted, semiBold))
						}),
						layout.Rigid(func(gtx C) D {
							gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(cmp.Or(d.valueWidth, 130)))
							l := material.Label(u.th, fsBody, value)
							l.Color, l.MaxLines = valueCol, 1
							return l.Layout(gtx)
						}),
					)
				}),
				layout.Rigid(gap(sp2)),
				layout.Rigid(icon(10, chevronDown(colMuted))),
			)
		})
		pad := gtx.Dp(10)
		size := image.Pt(max(inner.Size.X+2*pad, minW), max(gtx.Dp(ctlH), inner.Size.Y+gtx.Dp(sp2)))
		frame(gtx, size, radCtl, bg, edge)
		top := (size.Y - inner.Size.Y) / 2
		at(gtx, image.Pt(pad, top), content)
		return D{Size: size, Baseline: inner.Baseline + size.Y - inner.Size.Y - top}
	})
	if d.open {
		u.menu(gtx, d, none, options, selected, dims.Size)
	}
	return dims, picked, ok
}

// menu draws the open list on top of everything else, with a scrim that closes it.
func (u *UI) menu(gtx C, d *dropdown, none string, options []string, selected int, anchor image.Point) {
	width := gtx.Dp(cmp.Or(d.menuWidth, 230))
	rec := op.Record(gtx.Ops)

	far := 8000
	off := op.Offset(image.Pt(-far, -far)).Push(gtx.Ops)
	sg := gtx
	sg.Constraints = layout.Exact(image.Pt(2*far, 2*far))
	d.scrim.Layout(sg, func(gtx C) D { return D{Size: gtx.Constraints.Min} })
	off.Pop()

	first := len(d.items) - len(options)
	x := anchor.X - width
	if d.alignLeft {
		x = 0
	}
	pos := op.Offset(image.Pt(x, anchor.Y+gtx.Dp(4))).Push(gtx.Ops)
	mg := gtx
	mg.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, gtx.Dp(320))}
	d.list.Axis = layout.Vertical
	surface(mg, radCtl, func(gtx C) D {
		return layout.UniformInset(unit.Dp(4)).Layout(gtx, func(gtx C) D {
			count := len(d.items)
			if d.footer != "" {
				count++
			}
			return material.List(u.th, &d.list).Layout(gtx, count, func(gtx C, i int) D {
				if i == len(d.items) {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D { return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, hline) }),
						layout.Rigid(func(gtx C) D {
							return row(gtx, &d.footerBtn, false, 6, u.label(fsBody, d.footer, colAccent, font.Font{}))
						}),
					)
				}
				name, col := none, colMuted
				if i >= first {
					name, col = options[i-first], colFg
				}
				if i >= first && d.off != nil && d.off(i-first) {
					gtx = gtx.Disabled()
					defer paint.PushOpacity(gtx.Ops, offOpacity).Pop()
				}
				return row(gtx, &d.items[i], i-first == selected, 6, func(gtx C) D {
					l := material.Label(u.th, fsBody, name)
					l.Color, l.MaxLines = col, 1
					return l.Layout(gtx)
				})
			})
		})
	})
	pos.Pop()
	op.Defer(gtx.Ops, rec.Stop())
}

// greyed shows w as something that cannot be chosen.
func greyed(w layout.Widget) layout.Widget {
	return func(gtx C) D {
		defer paint.PushOpacity(gtx.Ops, offOpacity).Pop()
		return w(gtx.Disabled())
	}
}
