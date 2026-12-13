package ui

import (
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// brugo's own window frame, as in VS Code: the top bar is the title bar, with the minimize,
// maximize and close buttons at its right end.

const winButtonWidth = unit.Dp(46)

type windowFrame struct {
	own                      bool // the window has no system title bar
	maximized                bool
	height                   int // of the title bar, this frame
	action                   system.Action
	minBtn, maxBtn, closeBtn widget.Clickable
}

// UseOwnFrame makes the top bar the title bar, for a window opened without decorations.
func (u *UI) UseOwnFrame() { u.frame.own = true }

// TakeWindowAction returns what a window button asked for, once. The window performs it
// after the frame has been handed over.
func (u *UI) TakeWindowAction() system.Action {
	a := u.frame.action
	u.frame.action = 0
	return a
}

// titleBar is the top bar, leaving room for the window buttons and dragging the window by
// whatever in it isn't a control.
func (u *UI) titleBar(gtx C) D {
	if !u.frame.own {
		return u.topBar(gtx)
	}
	buttons := 3 * gtx.Dp(winButtonWidth)
	g := gtx
	g.Constraints.Max.X -= buttons
	g.Constraints.Min.X = min(g.Constraints.Min.X, g.Constraints.Max.X)
	call, dims := record(g, u.topBar)
	u.frame.height = dims.Size.Y

	// Under the controls: their own areas are on top, so they stay clickable.
	drag := clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}.Push(gtx.Ops)
	system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
	drag.Pop()

	bar := clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}.Push(gtx.Ops)
	paint.ColorOp{Color: colPanel}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	bar.Pop()
	call.Add(gtx.Ops)
	return D{Size: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}
}

// windowButtons is drawn over everything, dialogs included.
func (u *UI) windowButtons(gtx C) {
	f := &u.frame
	if !f.own {
		return
	}
	if f.minBtn.Clicked(gtx) {
		f.action = system.ActionMinimize
	}
	if f.maxBtn.Clicked(gtx) {
		if f.maximized {
			f.action = system.ActionUnmaximize
		} else {
			f.action = system.ActionMaximize
		}
	}
	if f.closeBtn.Clicked(gtx) {
		f.action = system.ActionClose
	}
	if f.action != 0 {
		gtx.Execute(op.InvalidateCmd{})
	}

	w := gtx.Dp(winButtonWidth)
	x := gtx.Constraints.Max.X - 3*w
	for _, b := range []struct {
		click *widget.Clickable
		icon  func(*op.Ops, f32.Point, float32, color.NRGBA, color.NRGBA)
		close bool
	}{{&f.minBtn, minimizeIcon, false}, {&f.maxBtn, maximizeIcon, false}, {&f.closeBtn, winCloseIcon, true}} {
		off := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(w, f.height))
		b.click.Layout(g, func(gtx C) D {
			bg, fg := colPanel, colFg
			if b.click.Hovered() {
				bg = colHover
				if b.close {
					bg, fg = rgb(0xc4202b), rgb(0xffffff)
				}
			}
			paint.FillShape(gtx.Ops, bg, clip.Rect{Max: gtx.Constraints.Max}.Op())
			icon := b.icon
			if b.click == &f.maxBtn && f.maximized {
				icon = restoreIcon
			}
			center := f32.Pt(float32(w)/2, float32(f.height)/2)
			icon(gtx.Ops, center, float32(gtx.Dp(10)), fg, bg)
			return D{Size: gtx.Constraints.Max}
		})
		off.Pop()
		x += w
	}
}

func box(ops *op.Ops, x0, y0, x1, y1 float32, c color.NRGBA) {
	paint.FillShape(ops, c, clip.Rect(image.Rect(int(x0), int(y0), int(x1), int(y1))).Op())
}

// outline is a one pixel square.
func outline(ops *op.Ops, x, y, side float32, c color.NRGBA) {
	box(ops, x, y, x+side, y+1, c)
	box(ops, x, y+side-1, x+side, y+side, c)
	box(ops, x, y, x+1, y+side, c)
	box(ops, x+side-1, y, x+side, y+side, c)
}

func minimizeIcon(ops *op.Ops, at f32.Point, size float32, fg, _ color.NRGBA) {
	box(ops, at.X-size/2, at.Y, at.X+size/2, at.Y+1, fg)
}

func maximizeIcon(ops *op.Ops, at f32.Point, size float32, fg, _ color.NRGBA) {
	outline(ops, at.X-size/2, at.Y-size/2, size, fg)
}

func restoreIcon(ops *op.Ops, at f32.Point, size float32, fg, bg color.NRGBA) {
	s := size * 0.8
	outline(ops, at.X-size/2+size-s, at.Y-size/2, s, fg)
	box(ops, at.X-size/2, at.Y-size/2+size-s, at.X-size/2+s, at.Y+size/2, bg)
	outline(ops, at.X-size/2, at.Y-size/2+size-s, s, fg)
}

func winCloseIcon(ops *op.Ops, at f32.Point, size float32, fg, _ color.NRGBA) {
	h := size / 2
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(f32.Pt(at.X-h, at.Y-h))
	p.LineTo(f32.Pt(at.X+h, at.Y+h))
	p.MoveTo(f32.Pt(at.X+h, at.Y-h))
	p.LineTo(f32.Pt(at.X-h, at.Y+h))
	paint.FillShape(ops, fg, clip.Stroke{Path: p.End(), Width: 1.2}.Op())
}
