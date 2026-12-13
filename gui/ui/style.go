package ui

// The design tokens every screen draws with, and the controls built from them: buttons, the
// framed box of a field, raised surfaces and check boxes.

import (
	"math"

	"gioui.org/f32"
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Spacing.
const (
	sp1 unit.Dp = 4
	sp2 unit.Dp = 8
	sp3 unit.Dp = 12
	sp4 unit.Dp = 16
	sp5 unit.Dp = 24
)

// Sizes. Everything that is clicked or typed into is ctlH high.
const (
	ctlH    unit.Dp = 30
	chipH   unit.Dp = 24
	ctlPad  unit.Dp = 12 // left and right of a button's content
	radSm   unit.Dp = 4
	radCtl  unit.Dp = 6
	radCard unit.Dp = 10
	iconSz  unit.Dp = 12
)

// Vertical rhythm between stacked things.
const (
	headGap  = sp2 // a label or a column head, then what it names
	blockGap = sp3 // one block, then the next label or block
	addGap   = sp2 // the last row of a list, then its Add button
	areaPad  = sp3 // inside the frame of multi-line text
)

// area is the frame of multi-line text, with the padding every one of them has.
func area(gtx C, w layout.Widget) D {
	return border(gtx, func(gtx C) D { return layout.UniformInset(areaPad).Layout(gtx, w) })
}

// addBelow is the Add button under the rows of a list, which end with sp1 of their own.
func (u *UI) addBelow(b *widget.Clickable, txt string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: addGap - sp1}.Layout(gtx, u.addButton(b, txt))
	}
}

// narrow says that less than dp of width is on offer, so that a row has to make do.
func narrow(gtx C, dp unit.Dp) bool { return gtx.Constraints.Max.X < gtx.Dp(dp) }

// textRow lays out texts that differ in size or face on one baseline; small marks stand on it
// too. Controls with a frame don't belong in it: they are centred beside it.
func textRow(gtx C, items ...layout.FlexChild) D {
	return layout.Flex{Alignment: layout.Baseline}.Layout(gtx, items...)
}

// Type scale, for the default interface font.
const (
	fsCaption unit.Sp = 11 // group headings, method names, badges
	fsSmall   unit.Sp = 12 // secondary facts
	fsBody    unit.Sp = 13
	fsTitle   unit.Sp = 16
	fsDisplay unit.Sp = 22
)

// pagePad surrounds the content of every screen.
var pagePad = layout.Inset{Left: sp4, Right: sp4, Top: 10, Bottom: sp2}

var semiBold = font.Font{Weight: font.SemiBold}

// glyphFn is a vector icon: it takes its colour and returns what draws it px wide.
type glyphFn = func(color.NRGBA) func(C, int)

type btnKind int

const (
	btnSecondary btnKind = iota
	btnPrimary           // the one thing a screen is for
	btnDanger
	btnGhost // no frame until the pointer is on it
)

type btnStyle struct {
	kind        btnKind
	small       bool // chipH high, for buttons inside a row
	lead, trail glyphFn
	tint        *color.NRGBA // of the icons; nil = the label's colour
}

// controlColors is the look of a control in its current state.
func controlColors(kind btnKind, enabled, hovered, pressed bool) (bg, edge, fg color.NRGBA) {
	if !enabled {
		if kind == btnGhost {
			return color.NRGBA{}, color.NRGBA{}, colFaint
		}
		return colPanel, colBorder, colFaint
	}
	switch kind {
	case btnPrimary, btnDanger:
		bg, fg = colAccent, colOnAccent
		if kind == btnDanger {
			bg = colFail
		}
		switch {
		case pressed:
			bg = mix(bg, color.NRGBA{A: 0xff}, 0.16)
		case hovered:
			bg = mix(bg, colFg, 0.12)
		}
		return bg, bg, fg
	case btnGhost:
		fg = colFg
		switch {
		case pressed:
			bg = colRow
		case hovered:
			bg = colHover
		}
		return bg, color.NRGBA{}, fg
	}
	bg, edge, fg = colCtl, colCtlBorder, colFg
	switch {
	case pressed:
		bg = colRow
	case hovered:
		bg, edge = colCtlHover, mix(colCtlBorder, colFg, 0.18)
	}
	return bg, edge, fg
}

// mix is a moved by t towards b.
func mix(a, b color.NRGBA, t float32) color.NRGBA {
	m := func(x, y uint8) uint8 { return uint8(float32(x) + (float32(y)-float32(x))*t + 0.5) }
	return color.NRGBA{R: m(a.R, b.R), G: m(a.G, b.G), B: m(a.B, b.B), A: a.A}
}

// ring paints a border of width w just inside rect, which has corners of radius r. It is a
// filled shape, not a stroke: a stroke straddles the edge, so that clipping to the widget's
// bounds (every clickable does) thinned the straight sides and left the corners heavy.
func ring(ops *op.Ops, rect image.Rectangle, r, w int, c color.NRGBA) {
	const q = 4 * (math.Sqrt2 - 1) / 3 // control points of a quarter circle
	var p clip.Path
	p.Begin(ops)
	contour := func(rect image.Rectangle, r int, reverse bool) {
		x0, y0, x1, y1 := float32(rect.Min.X), float32(rect.Min.Y), float32(rect.Max.X), float32(rect.Max.Y)
		n := float32(max(min(r, rect.Dx()/2, rect.Dy()/2), 0))
		k := n * (1 - q)
		pt := f32.Pt
		if !reverse { // clockwise
			p.MoveTo(pt(x0+n, y0))
			p.LineTo(pt(x1-n, y0))
			p.CubeTo(pt(x1-k, y0), pt(x1, y0+k), pt(x1, y0+n))
			p.LineTo(pt(x1, y1-n))
			p.CubeTo(pt(x1, y1-k), pt(x1-k, y1), pt(x1-n, y1))
			p.LineTo(pt(x0+n, y1))
			p.CubeTo(pt(x0+k, y1), pt(x0, y1-k), pt(x0, y1-n))
			p.LineTo(pt(x0, y0+n))
			p.CubeTo(pt(x0, y0+k), pt(x0+k, y0), pt(x0+n, y0))
		} else { // the other way round: a hole
			p.MoveTo(pt(x0+n, y0))
			p.CubeTo(pt(x0+k, y0), pt(x0, y0+k), pt(x0, y0+n))
			p.LineTo(pt(x0, y1-n))
			p.CubeTo(pt(x0, y1-k), pt(x0+k, y1), pt(x0+n, y1))
			p.LineTo(pt(x1-n, y1))
			p.CubeTo(pt(x1-k, y1), pt(x1, y1-k), pt(x1, y1-n))
			p.LineTo(pt(x1, y0+n))
			p.CubeTo(pt(x1, y0+k), pt(x1-k, y0), pt(x1-n, y0))
			p.LineTo(pt(x0+n, y0))
		}
		p.Close()
	}
	contour(rect, r, false)
	contour(rect.Inset(w), r-w, true)
	paint.FillShape(ops, c, clip.Outline{Path: p.End()}.Op())
}

// frame paints a rounded box with a hairline edge; a colour with no alpha is left out.
func frame(gtx C, size image.Point, r unit.Dp, bg, edge color.NRGBA) {
	rect := image.Rectangle{Max: size}
	rr := gtx.Dp(r)
	if bg.A != 0 {
		paint.FillShape(gtx.Ops, bg, clip.UniformRRect(rect, rr).Op(gtx.Ops))
	}
	if edge.A != 0 {
		ring(gtx.Ops, rect, rr, gtx.Dp(1), edge)
	}
}

// push is the button behind every button of the app. It is as wide as its content, or as the
// minimum width asked of it, and ctlH high. txt "" makes it a square holding the icon.
func (u *UI) push(b *widget.Clickable, txt string, s btnStyle, enabled bool) layout.Widget {
	return func(gtx C) D {
		if !enabled {
			gtx = gtx.Disabled()
		}
		return b.Layout(gtx, func(gtx C) D {
			semantic.Button.Add(gtx.Ops)
			// A button clicked last keeps the keyboard, which shows like the pointer on it.
			bg, edge, fg := controlColors(s.kind, enabled, b.Hovered() || gtx.Focused(b), b.Pressed())
			minW := gtx.Constraints.Min.X
			gtx.Constraints.Min = image.Point{}
			tint := fg
			if s.tint != nil && enabled {
				tint = *s.tint
			}
			var items []layout.FlexChild
			add := func(w layout.Widget) {
				if len(items) > 0 {
					items = append(items, layout.Rigid(gap(6)))
				}
				items = append(items, layout.Rigid(w))
			}
			if s.lead != nil {
				sz := iconSz
				if txt == "" {
					sz = 14
				}
				add(icon(sz, s.lead(tint)))
			}
			if txt != "" {
				add(func(gtx C) D {
					size := fsBody
					if s.small {
						size = fsSmall
					}
					l := material.Label(u.th, size, txt)
					l.Color, l.MaxLines = fg, 1
					return l.Layout(gtx)
				})
			}
			if s.trail != nil {
				add(icon(iconSz, s.trail(tint)))
			}
			content, dims := record(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
			})
			pad, high, grow := ctlPad, ctlH, sp2
			if s.small {
				pad, high, grow = sp2, chipH, sp1
			}
			size := image.Pt(max(dims.Size.X+2*gtx.Dp(pad), minW), max(gtx.Dp(high), dims.Size.Y+gtx.Dp(grow)))
			if txt == "" {
				size.X = max(size.Y, minW)
			}
			frame(gtx, size, radCtl, bg, edge)
			origin := size.Sub(dims.Size).Div(2)
			at(gtx, origin, content)
			return D{Size: size, Baseline: dims.Baseline + size.Y - dims.Size.Y - origin.Y}
		})
	}
}

// button is a text button: primary or secondary.
func (u *UI) button(b *widget.Clickable, txt string, primary, enabled bool) layout.Widget {
	s := btnStyle{}
	if primary {
		s.kind = btnPrimary
	}
	return u.push(b, txt, s, enabled)
}

// buttonWith is a button with an icon before its text.
func (u *UI) buttonWith(b *widget.Clickable, lead glyphFn, txt string, primary, enabled bool) layout.Widget {
	s := btnStyle{lead: lead}
	if primary {
		s.kind = btnPrimary
	}
	return u.push(b, txt, s, enabled)
}

// addButton adds a row to the list above it; it keeps its own width.
func (u *UI) addButton(b *widget.Clickable, txt string) layout.Widget {
	return func(gtx C) D {
		gtx.Constraints.Min.X = 0
		return u.push(b, txt, btnStyle{lead: plusIcon}, true)(gtx)
	}
}

// smallIcon is an action at the end of a row: an icon alone, framed only under the pointer.
// hot is its colour then.
func (u *UI) smallIcon(b *widget.Clickable, draw glyphFn, hot *color.NRGBA, enabled bool) layout.Widget {
	return func(gtx C) D {
		if !enabled {
			gtx = gtx.Disabled()
		}
		return b.Layout(gtx, func(gtx C) D {
			semantic.Button.Add(gtx.Ops)
			size := image.Pt(gtx.Dp(chipH), gtx.Dp(chipH))
			col := colMuted
			switch {
			case !enabled:
				col = mix(colBg, colFaint, 0.6)
			case b.Pressed():
				col = *hot
				frame(gtx, size, radSm, colRow, color.NRGBA{})
			case b.Hovered():
				col = *hot
				frame(gtx, size, radSm, colHover, color.NRGBA{})
			}
			iconAt(gtx, size, iconSz-2, draw(col))
			return D{Size: size}
		})
	}
}

// iconAt draws an icon in the middle of a box of the given size.
func iconAt(gtx C, box image.Point, sz unit.Dp, draw func(C, int)) {
	px := gtx.Dp(sz)
	off := op.Offset(box.Sub(image.Pt(px, px)).Div(2)).Push(gtx.Ops)
	draw(gtx, px)
	off.Pop()
}

// box frames a one-line field: ctlH high (more when its text wraps), lit while tag has the
// keyboard.
func (u *UI) box(gtx C, tag event.Tag, w layout.Widget) D {
	pad := gtx.Dp(10)
	inner := gtx
	inner.Constraints.Max.X = max(gtx.Constraints.Max.X-2*pad, 0)
	inner.Constraints.Min = image.Pt(max(gtx.Constraints.Min.X-2*pad, 0), 0)
	content, dims := record(inner, w)
	size := image.Pt(dims.Size.X+2*pad, max(gtx.Dp(ctlH), dims.Size.Y+gtx.Dp(sp2)))
	edge := colCtlBorder
	if tag != nil && gtx.Focused(tag) {
		edge = colAccent
	}
	frame(gtx, size, radCtl, colBg, edge)
	top := (size.Y - dims.Size.Y) / 2
	if dims.Baseline > 0 && dims.Size.Y <= size.Y {
		// One line stands where the words of a button do: fonts differ in how much room
		// they keep above and below, so centring the line box would not line them up.
		ref := inner
		ref.Constraints.Min = image.Point{}
		_, word := record(ref, u.label(fsBody, "H", colFg, font.Font{}))
		top = max((size.Y-word.Size.Y)/2+word.Size.Y-word.Baseline-(dims.Size.Y-dims.Baseline), 0)
	}
	at(gtx, image.Pt(pad, top), content)
	return D{Size: size, Baseline: dims.Baseline + size.Y - dims.Size.Y - top}
}

// surface is the raised panel of menus, pop-ups and dialogs.
func surface(gtx C, r unit.Dp, w layout.Widget) D {
	content, dims := record(gtx, w)
	frame(gtx, dims.Size, r, colCard, colCtlBorder)
	content.Add(gtx.Ops)
	return dims
}

type checkState int

const (
	checkOff checkState = iota
	checkOn
	checkSome // part of a group: a dash
)

// checkGlyph is the box of a check box, or the ring of a radio button.
func checkGlyph(gtx C, state checkState, round, enabled, hovered bool) D {
	slot := image.Pt(gtx.Dp(22), gtx.Dp(22))
	px := gtx.Dp(16)
	off := op.Offset(slot.Sub(image.Pt(px, px)).Div(2)).Push(gtx.Ops)
	defer off.Pop()
	size := image.Pt(px, px)
	r := radSm
	if round {
		r = 8
	}
	edge, fill, mark := mix(colCtlBorder, colMuted, 0.6), colBg, colOnAccent
	if hovered {
		edge = colFg
	}
	if state != checkOff {
		edge, fill = colAccent, colAccent
	}
	if !enabled {
		edge, mark = colCtlBorder, colFaint
		fill = colPanel
	}
	if round {
		frame(gtx, size, r, colBg, edge)
		if state != checkOff {
			dot := image.Rectangle{Max: size}.Inset(gtx.Dp(4))
			paint.FillShape(gtx.Ops, edge, clip.Ellipse(dot).Op(gtx.Ops))
		}
		return D{Size: slot}
	}
	frame(gtx, size, r, fill, edge)
	switch state {
	case checkOn:
		iconAt(gtx, size, 12, checkIcon(mark))
	case checkSome:
		iconAt(gtx, size, 10, minusIcon(mark))
	}
	return D{Size: slot}
}

// checkBox is a check box with an optional label after it.
func (u *UI) checkBox(b *widget.Bool, label string) layout.Widget {
	return func(gtx C) D {
		hovered := b.Hovered()
		return b.Layout(gtx, func(gtx C) D {
			semantic.CheckBox.Add(gtx.Ops)
			state := checkOff
			if b.Value {
				state = checkOn
			}
			gtx.Constraints.Min = image.Point{}
			glyph := func(gtx C) D { return checkGlyph(gtx, state, false, gtx.Enabled(), hovered) }
			if label == "" {
				return glyph(gtx)
			}
			var text D
			dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(glyph),
				layout.Rigid(gap(6)),
				layout.Rigid(func(gtx C) D {
					text = u.label(fsBody, label, colFg, font.Font{})(gtx)
					return text
				}),
			)
			// The row's baseline is the label's, not the foot of the box.
			dims.Baseline = text.Baseline + dims.Size.Y - text.Size.Y - (dims.Size.Y-text.Size.Y)/2
			return dims
		})
	}
}

// radio is one of a set of exclusive round boxes.
func (u *UI) radio(e *widget.Enum, key string) layout.Widget {
	return func(gtx C) D {
		return e.Layout(gtx, key, func(gtx C) D {
			semantic.RadioButton.Add(gtx.Ops)
			state := checkOff
			if e.Value == key {
				state = checkOn
			}
			hovered, ok := e.Hovered()
			return checkGlyph(gtx, state, true, gtx.Enabled(), ok && hovered == key)
		})
	}
}
