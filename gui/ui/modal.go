package ui

import (
	"image"
	"strings"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// modal is a centred dialog over a dimmed window: a title, optional text, an optional field,
// custom content and up to two buttons.
type modal struct {
	title, message string
	field          *widget.Editor // nil = no input
	hint           string
	ok             string // primary button, "" = none
	danger         bool
	onOK           func(value string)
	onCancel       func()        // the Cancel button or Escape
	body           layout.Widget // extra content below the message
	width          unit.Dp

	okBtn, cancel widget.Clickable
	scrim         widget.Clickable
	focused       bool
	list          widget.List // the body, where the window is too short for it
}

// prompt asks for one line of text.
func (u *UI) prompt(title, value, ok string, onOK func(string)) {
	ed := &widget.Editor{SingleLine: true, Submit: true}
	ed.SetText(value)
	ed.SetCaret(ed.Len(), 0)
	u.modal = &modal{title: title, field: ed, ok: ok, onOK: onOK}
}

// confirm asks before doing something; danger colours the button red.
func (u *UI) confirm(title, message, ok string, danger bool, onOK func()) {
	u.modal = &modal{title: title, message: message, ok: ok, danger: danger, onOK: func(string) { onOK() }}
}

func (u *UI) submitModal() {
	m := u.modal
	if m == nil || m.ok == "" {
		return
	}
	value := ""
	if m.field != nil {
		value = strings.TrimSpace(m.field.Text())
		if value == "" {
			return
		}
	}
	u.modal = nil
	if m.onOK != nil {
		m.onOK(value)
	}
}

func (u *UI) layoutModal(gtx C) {
	m := u.modal
	if m == nil {
		return
	}
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape}, key.Filter{Name: key.NameReturn})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			if e.Name == key.NameEscape {
				u.modal = nil
				if m.onCancel != nil {
					m.onCancel()
				}
				return
			}
			u.submitModal()
		}
	}
	if m.field != nil {
		if !m.focused {
			m.focused = true
			gtx.Execute(key.FocusCmd{Tag: m.field})
		}
		for {
			ev, ok := m.field.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok {
				u.submitModal()
			}
		}
	}
	if m.okBtn.Clicked(gtx) {
		u.submitModal()
	}
	if m.cancel.Clicked(gtx) {
		u.modal = nil
		if m.onCancel != nil {
			m.onCancel()
		}
	}
	if u.modal != m {
		return
	}

	// The scrim swallows clicks on everything underneath.
	m.scrim.Layout(gtx, func(gtx C) D {
		paint.FillShape(gtx.Ops, colScrim, clip.Rect{Max: gtx.Constraints.Max}.Op())
		return D{Size: gtx.Constraints.Max}
	})
	width := m.width
	if width == 0 {
		width = 440
	}
	layout.Center.Layout(gtx, func(gtx C) D {
		w := min(gtx.Dp(width), gtx.Constraints.Max.X-gtx.Dp(32))
		gtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, gtx.Constraints.Max.Y-gtx.Dp(32))}
		return swallow(gtx, m, func(gtx C) D {
			return surface(gtx, radCard, func(gtx C) D {
				return layout.UniformInset(20).Layout(gtx, func(gtx C) D { return u.modalBody(gtx, m) })
			})
		})
	})
}

func (u *UI) modalBody(gtx C, m *modal) D {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	items := []layout.FlexChild{layout.Rigid(u.label(fsTitle, m.title, colFg, boldFont))}
	if m.message != "" {
		items = append(items, layout.Rigid(vgap(8)), layout.Rigid(u.para(fsBody, m.message, colMuted, font.Font{})))
	}
	if m.field != nil {
		items = append(items, layout.Rigid(vgap(14)), layout.Rigid(func(gtx C) D { return u.input(gtx, m.field, m.hint) }))
	}
	if m.body != nil {
		items = append(items, layout.Rigid(vgap(12)), layout.Rigid(func(gtx C) D {
			if gtx.Constraints.Max.Y >= gtx.Dp(420) {
				return m.body(gtx)
			}
			gtx.Constraints.Max.Y = max(gtx.Constraints.Max.Y-gtx.Dp(18+ctlH), 0)
			gtx.Constraints.Min.Y = 0
			m.list.Axis = layout.Vertical
			return material.List(u.th, &m.list).Layout(gtx, 1, func(gtx C, _ int) D { return m.body(gtx) })
		}))
	}
	items = append(items, layout.Rigid(vgap(18)), layout.Rigid(func(gtx C) D {
		buttons := []layout.FlexChild{
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
		}
		cancel := "Cancel"
		if m.ok == "" {
			cancel = "Close"
		}
		buttons = append(buttons, layout.Rigid(u.button(&m.cancel, cancel, false, true)))
		if m.ok != "" {
			kind := btnPrimary
			if m.danger {
				kind = btnDanger
			}
			buttons = append(buttons, layout.Rigid(gap(sp2)), layout.Rigid(u.push(&m.okBtn, m.ok, btnStyle{kind: kind}, true)))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, buttons...)
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
}
