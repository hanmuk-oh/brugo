package ui

import (
	"image"
	"strings"

	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// fitItem is one fact of a fitRow. When the row is too narrow, items with the highest drop go
// first; drop 0 always stays, ending in "…" if it must.
type fitItem struct {
	w    layout.Widget
	text string // what it says, for the tooltip
	drop int
}

// fitTail is the last, least important fact of a fitRow: it takes what room is left, and is
// left out when that is not enough to make sense of it.
const fitTail = unit.Dp(96)

// fitRow lays facts out on one line and one baseline. It never wraps: what does not fit is
// shortened or left out, and the pointer on the row then shows everything.
func (u *UI) fitRow(gtx C, space unit.Dp, items []fitItem, tail, tailText string) D {
	room, between := gtx.Constraints.Max.X, gtx.Dp(space)
	measure := func(w layout.Widget, max int) (op.CallOp, D) {
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(max, gtx.Constraints.Max.Y)}
		return record(g, w)
	}
	calls, sizes := make([]op.CallOp, len(items)), make([]D, len(items))
	shown := make([]bool, len(items))
	total, cut := -between, false
	for i, it := range items {
		calls[i], sizes[i] = measure(it.w, 1<<20)
		shown[i] = true
		total += sizes[i].Size.X + between
	}
	for total > room {
		worst := -1
		for i, it := range items {
			if shown[i] && it.drop > 0 && (worst < 0 || it.drop > items[worst].drop) {
				worst = i
			}
		}
		if worst < 0 {
			break
		}
		shown[worst], cut = false, true
		total -= sizes[worst].Size.X + between
	}
	// What has to stay shares the room in order.
	x := 0
	for i := range items {
		if !shown[i] {
			continue
		}
		if left := max(room-x, 0); sizes[i].Size.X > left {
			calls[i], sizes[i] = measure(items[i].w, left)
			cut = true
		}
		x += sizes[i].Size.X + between
	}
	var tailCall op.CallOp
	var tailDims D
	tailX := x
	if tail != "" {
		if left := room - x; left >= gtx.Dp(fitTail) && !cut {
			l := u.monoLine(codeSp(12), tail, colMuted)
			full, natural := measure(l, 1<<20)
			tailCall, tailDims = full, natural
			if natural.Size.X > left {
				tailCall, tailDims = measure(l, left)
				cut = true
			}
		} else {
			cut = true
		}
	}

	ascent, descent := 0, 0
	each := func(f func(x int, call op.CallOp, d D)) {
		x := 0
		for i := range items {
			if shown[i] {
				f(x, calls[i], sizes[i])
				x += sizes[i].Size.X + between
			}
		}
		if tailDims.Size.X > 0 {
			f(tailX, tailCall, tailDims)
		}
	}
	each(func(_ int, _ op.CallOp, d D) {
		ascent, descent = max(ascent, d.Size.Y-d.Baseline), max(descent, d.Baseline)
	})
	size := image.Pt(room, ascent+descent)

	// The hover area is under the items, so that they keep their clicks.
	hovered := u.rowHover.Update(gtx.Source)
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	u.rowHover.Add(gtx.Ops)
	pass.Pop()
	area.Pop()
	each(func(x int, call op.CallOp, d D) {
		at(gtx, image.Pt(x, ascent-(d.Size.Y-d.Baseline)), call)
	})
	if cut && hovered {
		var all []string
		for _, it := range items {
			all = append(all, it.text)
		}
		if tail != "" {
			all = append(all, tailText)
		}
		u.tooltip(gtx, image.Pt(size.X, size.Y), true, strings.Join(all, "  ·  "))
	}
	return D{Size: size, Baseline: descent}
}

// elided lays out a one-line label; if it had to be cut, the pointer on it shows all of it,
// above, as this is for the foot of the window.
func (u *UI) elided(gtx C, hover *gesture.Hover, l material.LabelStyle, full string) D {
	free := gtx
	free.Constraints = layout.Constraints{Max: image.Pt(1<<20, gtx.Constraints.Max.Y)}
	_, natural := record(free, l.Layout)
	hovered := hover.Update(gtx.Source)
	dims := l.Layout(gtx)
	if natural.Size.X <= gtx.Constraints.Max.X {
		return dims
	}
	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	hover.Add(gtx.Ops)
	area.Pop()
	if hovered {
		u.tooltip(gtx, image.Pt(0, -gtx.Dp(sp2)), false, full)
	}
	return dims
}
