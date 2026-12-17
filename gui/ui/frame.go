package ui

import (
	"image"
	"image/color"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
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

// WindowControls is what a window without a system frame needs done for it on X11, where Gio
// leaves moving, sizing, minimizing and maximizing to the window manager's frame. Resize takes a
// _NET_WM_MOVERESIZE direction: 0 top left, 1 top, 2 top right, 3 right, 4 bottom right,
// 5 bottom, 6 bottom left, 7 left.
type WindowControls interface {
	Move()
	Resize(direction int)
	Minimize()
	SetMaximized(on bool)
	Maximized() bool
}

type windowFrame struct {
	ctl                      WindowControls // nil where the platform does it (Windows, Wayland)
	canMaximize              bool           // double click on the bar maximizes (not in dialogs)
	lastPress                time.Duration
	dragTag                  bool
	edges                    [8]bool // tags of the resize edges
	own                      bool    // the window has no system title bar
	maximized                bool
	height                   int // of the title bar, this frame
	action                   system.Action
	minBtn, maxBtn, closeBtn widget.Clickable
}

// UseOwnFrame makes the top bar the title bar, for a window opened without decorations.
func (u *UI) UseOwnFrame() { u.frame.own = true }

// UseControls is UseOwnFrame for an X11 window, whose frame was removed by c.
func (u *UI) UseControls(c WindowControls) {
	u.frame.own, u.frame.ctl, u.frame.canMaximize = true, c, true
	u.frame.maximized = c.Maximized()
}

// RefreshMaximized asks the window manager whether the window is maximized now.
func (u *UI) RefreshMaximized() {
	if c := u.frame.ctl; c != nil {
		u.frame.maximized = c.Maximized()
	}
}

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
	u.frame.dragArea(gtx, image.Pt(gtx.Constraints.Max.X, dims.Size.Y))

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
	f.resizeEdges(gtx)
	if f.minBtn.Clicked(gtx) {
		if f.ctl != nil {
			f.ctl.Minimize()
		} else {
			f.action = system.ActionMinimize
		}
	}
	if f.maxBtn.Clicked(gtx) {
		if f.ctl != nil {
			f.toggleMaximize()
		} else if f.maximized {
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

// dragArea makes the area of this size, at the origin, move the window when it is pressed, and
// a double click on it (X11) maximize it. Controls drawn after it stay clickable.
func (f *windowFrame) dragArea(gtx C, size image.Point) {
	drag := clip.Rect{Max: size}.Push(gtx.Ops)
	defer drag.Pop()
	c := f.ctl
	if c == nil {
		system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
		return
	}
	event.Op(gtx.Ops, &f.dragTag)
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &f.dragTag, Kinds: pointer.Press})
		if !ok {
			return
		}
		if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonPrimary) {
			if e.Time-f.lastPress > 0 && e.Time-f.lastPress < 400*time.Millisecond && f.canMaximize {
				f.lastPress = 0
				f.toggleMaximize()
			} else {
				f.lastPress = e.Time
				c.Move()
			}
		}
	}
}

func (f *windowFrame) toggleMaximize() {
	f.maximized = !f.maximized
	f.ctl.SetMaximized(f.maximized)
}

// resizeEdges are the strips along the window's edges that start a resize, for a window
// whose frame is gone.
func (f *windowFrame) resizeEdges(gtx C) {
	if f.ctl == nil || f.maximized {
		return
	}
	w, h := gtx.Constraints.Max.X, gtx.Constraints.Max.Y
	e, c := gtx.Dp(4), gtx.Dp(10)
	for i, r := range []struct {
		area image.Rectangle
		dir  int
		cur  pointer.Cursor
	}{
		{image.Rect(0, 0, c, c), 0, pointer.CursorNorthWestResize},
		{image.Rect(c, 0, w-c, e), 1, pointer.CursorNorthResize},
		{image.Rect(w-c, 0, w, c), 2, pointer.CursorNorthEastResize},
		{image.Rect(w-e, c, w, h-c), 3, pointer.CursorEastResize},
		{image.Rect(w-c, h-c, w, h), 4, pointer.CursorSouthEastResize},
		{image.Rect(c, h-e, w-c, h), 5, pointer.CursorSouthResize},
		{image.Rect(0, h-c, c, h), 6, pointer.CursorSouthWestResize},
		{image.Rect(0, c, e, h-c), 7, pointer.CursorWestResize},
	} {
		st := clip.Rect(r.area).Push(gtx.Ops)
		event.Op(gtx.Ops, &f.edges[i])
		r.cur.Add(gtx.Ops)
		st.Pop()
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &f.edges[i], Kinds: pointer.Press})
			if !ok {
				break
			}
			if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonPrimary) {
				f.ctl.Resize(r.dir)
			}
		}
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
