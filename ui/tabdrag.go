package ui

import (
	"image"
	"slices"

	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// Request tabs are reordered by dragging; a bar shows where the tab will land.

type tabDrag struct {
	p      *page
	start  float32
	active bool
	to     int // index to insert before, counted before the tab leaves its place
}

// tabInsert is where a tab dropped at x goes, given the widths of all tabs.
func tabInsert(widths []int, x int) int {
	left := 0
	for i, w := range widths {
		if x < left+w/2 {
			return i
		}
		left += w
	}
	return len(widths)
}

// moveTab moves the tab at from so that it comes before what is now at to.
func moveTab(pages []*page, from, to int) []*page {
	p := pages[from]
	out := slices.Delete(slices.Clone(pages), from, from+1)
	if to > from {
		to--
	}
	return slices.Insert(out, min(max(to, 0), len(out)), p)
}

// dragTab follows the drag gesture of tab i.
func (u *UI) dragTab(gtx C, i int) {
	p := u.pages[i]
	for {
		e, ok := p.drag.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			break
		}
		switch e.Kind {
		case pointer.Press:
			u.tabDrag = tabDrag{p: p, start: e.Position.X, to: i}
		case pointer.Drag:
			d := &u.tabDrag
			if d.p != p {
				continue
			}
			if dx := e.Position.X - d.start; !d.active && (dx > float32(gtx.Dp(8)) || dx < -float32(gtx.Dp(8))) {
				d.active = true
				u.selected = p.key
			}
			if d.active {
				widths, x := make([]int, len(u.pages)), int(e.Position.X)
				for j, q := range u.pages {
					widths[j] = max(q.width, p.width/2) // never drawn: a guess
					if j < i {
						x += widths[j]
					}
				}
				d.to = tabInsert(widths, x)
			}
		case pointer.Release:
			if d := u.tabDrag; d.p == p && d.active {
				// The list is being laid out: reorder a copy, shown from the next frame.
				u.tabMove = &[2]int{i, d.to}
				gtx.Execute(op.InvalidateCmd{})
			}
			u.tabDrag = tabDrag{}
		case pointer.Cancel:
			u.tabDrag = tabDrag{}
		}
	}
}

// dragArea makes tab draggable and marks the drop position next to it.
func (u *UI) dragArea(gtx C, i int, tab layout.Widget) D {
	p := u.pages[i]
	u.dragTab(gtx, i)
	call, dims := record(gtx, tab)
	p.width = dims.Size.X

	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	call.Add(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	p.drag.Add(gtx.Ops)
	pass.Pop()
	area.Pop()

	if d := u.tabDrag; d.active {
		bar := gtx.Dp(2)
		mark := func(x int) {
			paint.FillShape(gtx.Ops, colAccent, clip.Rect(image.Rect(x, 0, x+bar, dims.Size.Y)).Op())
		}
		switch {
		case d.to == i:
			mark(0)
		case d.to == len(u.pages) && i == len(u.pages)-1:
			mark(dims.Size.X - bar)
		}
	}
	return dims
}
