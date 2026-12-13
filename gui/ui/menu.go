package ui

import (
	"image"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
)

type menuItem struct {
	label   string
	danger  bool
	sep     bool // a divider above
	checked bool // the one in use
	action  func()
	click   widget.Clickable
}

// popup is a context menu at a window position.
type popup struct {
	at    image.Point
	items []*menuItem
	scrim widget.Clickable
}

func item(label string, action func()) *menuItem { return &menuItem{label: label, action: action} }

// popupAtMouse opens a context menu where the pointer is.
func (u *UI) popupAtMouse(items ...*menuItem) {
	u.popup = &popup{at: u.mouse, items: items}
}

// trackMouse records the pointer position for menus; call before anything reads it.
func (u *UI) trackMouse(gtx C) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &u.mouse, Kinds: pointer.Press | pointer.Move | pointer.Drag | pointer.Release})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			u.mouse = e.Position.Round()
		}
	}
}

// mouseArea feeds trackMouse. It goes on top of everything, transparent to clicks.
func (u *UI) mouseArea(gtx C) {
	u.winSize = gtx.Constraints.Max
	pass := pointer.PassOp{}.Push(gtx.Ops)
	area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	event.Op(gtx.Ops, &u.mouse)
	area.Pop()
	pass.Pop()
}

func (u *UI) layoutPopup(gtx C) {
	p := u.popup
	if p == nil {
		return
	}
	for _, it := range p.items {
		if it.click.Clicked(gtx) {
			u.popup = nil
			it.action()
			gtx.Execute(op.InvalidateCmd{})
			return
		}
	}
	if p.scrim.Clicked(gtx) {
		u.popup = nil
		return
	}
	window := gtx.Constraints.Max
	p.scrim.Layout(gtx, func(gtx C) D { return D{Size: gtx.Constraints.Max} })

	width := gtx.Dp(200)
	m := op.Record(gtx.Ops)
	mg := gtx
	mg.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, window.Y)}
	dims := swallow(mg, p, func(gtx C) D {
		return surface(gtx, radCtl, func(gtx C) D {
			return layout.UniformInset(4).Layout(gtx, func(gtx C) D {
				var children []layout.FlexChild
				for _, it := range p.items {
					if it.sep {
						children = append(children, layout.Rigid(func(gtx C) D {
							return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, hline)
						}))
					}
					children = append(children, layout.Rigid(func(gtx C) D {
						return row(gtx, &it.click, false, 6, func(gtx C) D {
							col := colFg
							if it.danger {
								col = colFail
							}
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, oneLine(u.th, fsBody, it.label, col)),
								layout.Rigid(func(gtx C) D {
									if !it.checked {
										return D{}
									}
									return icon(11, checkIcon(colAccent))(gtx)
								}),
							)
						})
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			})
		})
	})
	call := m.Stop()
	// Keep the menu inside the window.
	pos := image.Pt(max(min(p.at.X, window.X-dims.Size.X-4), 0), max(min(p.at.Y, window.Y-dims.Size.Y-4), 0))
	off := op.Offset(pos).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
}

// swallow stops clicks on w's background from reaching what is behind it.
func swallow(gtx C, tag event.Tag, w layout.Widget) D {
	m := op.Record(gtx.Ops)
	dims := w(gtx)
	call := m.Stop()
	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	event.Op(gtx.Ops, tag)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press}); !ok {
			break
		}
	}
	area.Pop()
	call.Add(gtx.Ops)
	return dims
}
