package ui

import (
	"fmt"
	"image"
	"time"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget/material"
)

// statusBar is the bottom line: the collection, what is happening, and on which engine.
func (u *UI) statusBar(gtx C) D {
	height := gtx.Dp(26)
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, height))
	paint.FillShape(gtx.Ops, colPanel, clip.Rect{Max: gtx.Constraints.Max}.Op())

	msg, msgCol := u.summary, colFg
	if u.run != nil {
		msg = fmt.Sprintf("Running %s · %.1fs", u.runLabel, time.Since(u.runStart).Seconds())
		msgCol = colAccent
	}
	name := ""
	if u.col != nil {
		name = u.col.Name
	}
	status := u.engine.Status()
	dot := colPass
	switch {
	case status == "starting engine…":
		dot = colMuted
	case !u.engine.Resident():
		dot = colWarn
	}

	line := func(txt string) material.LabelStyle {
		l := material.Label(u.th, fsSmall, txt)
		l.MaxLines = 1
		return l
	}
	// The texts differ in kind (links, a dot and its label) and must share a baseline, so the
	// row is laid out at its own height and then centred in the bar.
	row, dims := record(gtx, func(gtx C) D {
		gtx.Constraints.Min.Y = 0
		// A narrow window keeps the room for the message.
		u.engineWidth = gtx.Dp(340)
		if narrow(gtx, 760) {
			u.engineWidth, name = gtx.Dp(90), ""
		}
		return layout.Inset{Left: sp3, Right: sp3}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if name == "" {
						return D{}
					}
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(300))
					gtx.Constraints.Min.X = 0
					l := line(name)
					l.Color = colMuted
					return layout.Inset{Right: 16}.Layout(gtx, l.Layout)
				}),
				layout.Rigid(func(gtx C) D {
					if u.run == nil {
						return D{}
					}
					return layout.Inset{Right: 6}.Layout(gtx, icon(11, spinnerIcon(colAccent)))
				}),
				layout.Flexed(1, func(gtx C) D {
					l := line(msg)
					l.Color = msgCol
					return u.elided(gtx, &u.msgHover, l, msg)
				}),
				layout.Rigid(gap(16)),
				layout.Rigid(u.varsStatus),
				layout.Rigid(gap(16)),
				layout.Rigid(u.toolButtons),
				layout.Rigid(gap(16)),
				layout.Rigid(func(gtx C) D { return u.engineStatus(gtx, status, dot) }),
			)
		})
	})
	at(gtx, image.Pt(0, (height-dims.Size.Y)/2), row)
	return D{Size: image.Pt(gtx.Constraints.Max.X, height)}
}
