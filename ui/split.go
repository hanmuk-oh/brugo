package ui

import (
	"cmp"
	"image"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// split is two panes with a draggable divider.
//
// The divider's pointer area is placed in the split's own coordinates, never offset with the
// handle: a mouse reports several moves between two frames, and positions relative to a handle
// that only moves on the next frame would add the same distance again for each of them.
type split struct {
	ratio float32 // share of the first pane
	// width, when set, keeps the first pane that wide instead, whatever the window does.
	width unit.Dp
	gap   unit.Dp // room between the panes, 0 = 7
	keep  func()  // called when a drag that moved the divider ends

	drag  gesture.Drag
	hover gesture.Hover
	grab  float32 // pointer minus divider at the press
	moved bool
	over  bool // tag of the cursor overlay
}

const (
	minPaneW, minPaneH           = unit.Dp(200), unit.Dp(90)
	minSide, maxSide, minBesides = unit.Dp(220), unit.Dp(640), unit.Dp(400)
)

// place keeps the divider where both panes stay usable.
func (s *split) place(gtx C, vertical bool, at, avail int) int {
	if s.width > 0 {
		lo := gtx.Dp(minSide)
		hi := max(min(gtx.Dp(maxSide), avail-gtx.Dp(minBesides)), lo)
		return min(max(at, lo), hi, avail)
	}
	least := gtx.Dp(minPaneW)
	if vertical {
		least = gtx.Dp(minPaneH)
	}
	least = min(least, avail*2/5)
	return min(max(at, least), avail-least)
}

func (s *split) layout(gtx C, vertical bool, first, second layout.Widget) D {
	size := gtx.Constraints.Max
	total := size.X
	axis, cursor := gesture.Horizontal, pointer.CursorColResize
	if vertical {
		total, axis, cursor = size.Y, gesture.Vertical, pointer.CursorRowResize
	}
	if s.width == 0 && s.ratio <= 0 {
		s.ratio = 0.5
	}
	gap := gtx.Dp(cmp.Or(s.gap, 7))
	avail := max(total-gap, 0)
	at := int(s.ratio*float32(avail) + 0.5)
	if s.width > 0 {
		at = gtx.Dp(s.width)
	}
	at = s.place(gtx, vertical, at, avail)

	coord := func(e pointer.Event) float32 {
		if vertical {
			return e.Position.Y
		}
		return e.Position.X
	}
	for {
		e, ok := s.drag.Update(gtx.Metric, gtx.Source, axis)
		if !ok {
			break
		}
		switch e.Kind {
		case pointer.Press:
			s.grab, s.moved = coord(e)-float32(at), false
		case pointer.Drag:
			to := s.place(gtx, vertical, int(coord(e)-s.grab+0.5), avail)
			if to == at || avail == 0 {
				continue
			}
			at, s.moved = to, true
			if s.width > 0 {
				s.width = unit.Dp(float32(at) / gtx.Metric.PxPerDp)
			} else {
				s.ratio = float32(at) / float32(avail)
			}
		case pointer.Release, pointer.Cancel:
			if s.moved && s.keep != nil {
				s.keep()
			}
			s.moved = false
		}
	}
	lit := s.hover.Update(gtx.Source) || s.drag.Dragging()

	// along is the rectangle from a to b across the split, on the axis being dragged.
	along := func(a, b int) image.Rectangle {
		if vertical {
			return image.Rect(0, a, size.X, b)
		}
		return image.Rect(a, 0, b, size.Y)
	}
	pane := func(a, b int, w layout.Widget) {
		r := along(a, b)
		t := op.Offset(r.Min).Push(gtx.Ops)
		area := clip.Rect{Max: r.Size()}.Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(r.Size())
		w(g)
		area.Pop()
		t.Pop()
	}
	pane(0, at, first)
	pane(at+gap, total, second)

	mid := at + gap/2
	if lit {
		paint.FillShape(gtx.Ops, colAccent, clip.Rect(along(mid-gtx.Dp(1), mid+gtx.Dp(2))).Op())
	} else {
		paint.FillShape(gtx.Ops, colBorder, clip.Rect(along(mid, mid+gtx.Dp(1))).Op())
	}
	// The hit area is wider than the gap. Beside a sidebar it reaches further to the right,
	// where there is only padding, than over the tree and its scrollbar.
	before, after := gtx.Dp(2), gtx.Dp(2)
	if s.width > 0 {
		before, after = gtx.Dp(3), gtx.Dp(7)
	}
	area := clip.Rect(along(at-before, at+gap+after)).Push(gtx.Ops)
	cursor.Add(gtx.Ops)
	s.drag.Add(gtx.Ops)
	s.hover.Add(gtx.Ops)
	area.Pop()

	if s.drag.Dragging() { // the cursor stays while the pointer is off the handle
		m := op.Record(gtx.Ops)
		pass := pointer.PassOp{}.Push(gtx.Ops)
		all := clip.Rect(image.Rect(-1<<14, -1<<14, 1<<14, 1<<14)).Push(gtx.Ops)
		cursor.Add(gtx.Ops)
		event.Op(gtx.Ops, &s.over)
		all.Pop()
		pass.Pop()
		op.Defer(gtx.Ops, m.Stop())
	}
	return D{Size: size}
}

// splitShare is the remembered share of a divider, or def.
func (u *UI) splitShare(name string, def float32) float32 {
	if r := u.cfg.Splits[name]; r > 0 && r < 1 {
		return r
	}
	return def
}

// remember keeps a divider's share in the settings under name.
func (u *UI) remember(s *split, name string, def float32) {
	s.ratio = u.splitShare(name, def)
	s.keep = func() {
		if u.cfg.Splits == nil {
			u.cfg.Splits = map[string]float32{}
		}
		u.cfg.Splits[name] = s.ratio
		u.saveConfig()
	}
}
