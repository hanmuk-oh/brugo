package ui

import (
	"image"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
)

// hstrip is a row of tabs that never wraps: what doesn't fit scrolls sideways, with the wheel
// or the arrows at the ends. The arrows are drawn over the row, so it keeps its height.
type hstrip struct {
	off         int
	shown       int // the active item last brought into view, plus one
	width       int // of the view when it was
	left, right widget.Clickable
}

// layout draws the items; active is the one to keep in view (-1 = none).
func (s *hstrip) layout(u *UI, gtx C, items []layout.Widget, active int) D {
	view := gtx.Constraints.Max.X
	calls := make([]op.CallOp, len(items))
	xs := make([]int, len(items)+1)
	height := 0
	for i, w := range items {
		free := gtx
		free.Constraints = layout.Constraints{Max: image.Pt(1<<20, gtx.Constraints.Max.Y)}
		call, dims := record(free, w)
		calls[i], xs[i+1] = call, xs[i]+dims.Size.X
		height = max(height, dims.Size.Y)
	}
	total := xs[len(items)]
	end := max(total-view, 0)
	arrow := gtx.Dp(20)

	for {
		ev, ok := gtx.Event(pointer.Filter{Target: s, Kinds: pointer.Scroll,
			ScrollX: pointer.ScrollRange{Min: -s.off, Max: max(end-s.off, 0)},
			ScrollY: pointer.ScrollRange{Min: -s.off, Max: max(end-s.off, 0)},
		})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			s.off += int(e.Scroll.X + e.Scroll.Y)
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if s.left.Clicked(gtx) {
		s.off -= view * 2 / 3
		gtx.Execute(op.InvalidateCmd{})
	}
	if s.right.Clicked(gtx) {
		s.off += view * 2 / 3
		gtx.Execute(op.InvalidateCmd{})
	}
	if active >= 0 && active < len(items) && (s.shown != active+1 || s.width != view) {
		s.shown, s.width = active+1, view
		if xs[active]-arrow < s.off {
			s.off = xs[active] - arrow
		} else if xs[active+1]+arrow > s.off+view {
			s.off = xs[active+1] + arrow - view
		}
	}
	s.off = max(min(s.off, end), 0)

	size := image.Pt(view, height)
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, s) // the items are inside this area, so their wheel events reach it
	for i, call := range calls {
		at(gtx, image.Pt(xs[i]-s.off, 0), call)
	}
	if end == 0 {
		return D{Size: size}
	}

	side := func(b *widget.Clickable, sym glyphFn, x int) {
		defer op.Offset(image.Pt(x, 0)).Push(gtx.Ops).Pop()
		g := gtx
		g.Constraints = layout.Exact(image.Pt(arrow, height))
		b.Layout(g, func(gtx C) D {
			paint.FillShape(gtx.Ops, colBg, clip.Rect{Max: gtx.Constraints.Max}.Op())
			col := colMuted
			if b.Hovered() {
				col = colFg
			}
			return layout.Center.Layout(gtx, icon(10, sym(col)))
		})
	}
	if s.off > 0 {
		side(&s.left, chevronLeft, 0)
	}
	if s.off < end {
		side(&s.right, chevronRight, view-arrow)
	}
	return D{Size: size}
}
