package ui

import (
	"fmt"
	"image"
	"math"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
)

// Zoom scales the whole window, like a browser: Ctrl with +, - and 0, or Ctrl+wheel.

const (
	minZoom, maxZoom, zoomStep = 0.5, 2.5, 0.1
)

func (u *UI) zoom() float32 {
	if z := u.cfg.Zoom; z > 0 {
		return float32(min(max(z, minZoom), maxZoom))
	}
	return 1
}

func (u *UI) setZoom(z float64) {
	z = math.Round(min(max(z, minZoom), maxZoom)*10) / 10
	u.cfg.Zoom = z
	if z == 1 {
		u.cfg.Zoom = 0
	}
	u.saveConfig()
	u.summary = fmt.Sprintf("Zoom %.0f%%", z*100)
}

func (u *UI) zoomBy(steps int) { u.setZoom(float64(u.zoom()) + float64(steps)*zoomStep) }

func (u *UI) resetZoom() { u.setZoom(1) }

// applyZoom scales the frame's units; call before anything is laid out.
func (u *UI) applyZoom(gtx *C) {
	z := u.zoom()
	gtx.Metric.PxPerDp *= z
	gtx.Metric.PxPerSp *= z
}

func (u *UI) zoomKeys(gtx C) {
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: "+", Required: key.ModShortcut, Optional: key.ModShift},
			key.Filter{Name: "=", Required: key.ModShortcut, Optional: key.ModShift},
			key.Filter{Name: "-", Required: key.ModShortcut},
			key.Filter{Name: "0", Required: key.ModShortcut},
			key.Filter{Name: key.NameCtrl, Optional: key.ModCtrl},
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		switch {
		case !ok:
		case e.Name == key.NameCtrl:
			u.ctrlDown = e.State == key.Press
			gtx.Execute(op.InvalidateCmd{})
		case e.State != key.Press:
		case e.Name == "-":
			u.zoomBy(-1)
			gtx.Execute(op.InvalidateCmd{})
		case e.Name == "0":
			u.resetZoom()
			gtx.Execute(op.InvalidateCmd{})
		default:
			u.zoomBy(1)
			gtx.Execute(op.InvalidateCmd{})
		}
	}
}

// zoomWheel takes the wheel while Ctrl is held. It is laid out over everything, and only then,
// so that lists keep the wheel otherwise.
func (u *UI) zoomWheel(gtx C) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &u.ctrlDown, Kinds: pointer.Scroll,
			ScrollY: pointer.ScrollRange{Min: -1000, Max: 1000}})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		if !e.Modifiers.Contain(key.ModCtrl) {
			u.ctrlDown = false // its release went to another window
		} else if e.Scroll.Y < 0 {
			u.zoomBy(1)
		} else if e.Scroll.Y > 0 {
			u.zoomBy(-1)
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	if !u.ctrlDown {
		return
	}
	pass := pointer.PassOp{}.Push(gtx.Ops)
	area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	event.Op(gtx.Ops, &u.ctrlDown)
	area.Pop()
	pass.Pop()
}

// zoomBadge shows the zoom in the status bar while it isn't 100%; a click resets it.
func (u *UI) zoomBadge(gtx C) D {
	if u.zoomBtn.Clicked(gtx) {
		u.resetZoom()
		gtx.Execute(op.InvalidateCmd{})
	}
	if u.zoom() == 1 {
		return D{}
	}
	return u.zoomBtn.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		return layout.Inset{Left: sp2, Right: sp2}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(u.label(fsSmall, fmt.Sprintf("%.0f%%", u.zoom()*100), colAccent, font.Font{})),
				layout.Rigid(gap(5)),
				layout.Rigid(icon(8, closeIcon(colAccent))),
			)
		})
	})
}
