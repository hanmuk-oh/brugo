package ui

import (
	"image"
	"strings"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// form is a modal with several fields. Submitting keeps it open while submit returns an error.
type form struct {
	fields     []*formField
	choices    []string // exclusive options above the fields
	choice     int
	choiceBtns []widget.Clickable
	note       func() string // live hint under the fields
	err        string
	focused    bool
	modal      *modal // to bring it back when a job it started fails
}

type formField struct {
	label, hint string
	ed          widget.Editor
	browse      pickMode // pickOpen = no Browse button
	btn         widget.Clickable
}

func newField(label, hint, value string) *formField {
	f := &formField{label: label, hint: hint}
	f.ed.SingleLine, f.ed.Submit = true, true
	f.ed.SetText(value)
	f.ed.SetCaret(f.ed.Len(), f.ed.Len())
	return f
}

func (f *formField) value() string { return strings.TrimSpace(f.ed.Text()) }

func (u *UI) form(title, message, ok string, danger bool, f *form, submit func() error) {
	f.choiceBtns = make([]widget.Clickable, len(f.choices))
	m := &modal{title: title, message: message, ok: ok, danger: danger, width: 560}
	f.modal = m
	u.mgr.form = f
	m.body = func(gtx C) D { return u.formBody(gtx, f) }
	m.onOK = func(string) {
		f.err = ""
		if err := submit(); err != nil {
			f.err = err.Error()
			u.modal = m
		}
	}
	u.modal = m
}

func (u *UI) formBody(gtx C, f *form) D {
	var items []layout.FlexChild
	if len(f.choices) > 0 {
		items = append(items, layout.Rigid(func(gtx C) D {
			var w []layout.Widget
			for i := range f.choices {
				if f.choiceBtns[i].Clicked(gtx) {
					f.choice = i
				}
				w = append(w, u.tabButton(&f.choiceBtns[i], f.choices[i], f.choice == i))
			}
			return u.tabRow(gtx, w)
		}), layout.Rigid(vgap(8)))
	}
	for i, fl := range f.fields {
		if !f.focused && i == 0 {
			f.focused = true
			gtx.Execute(key.FocusCmd{Tag: &fl.ed})
		}
		for {
			ev, ok := fl.ed.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok {
				defer u.submitModal()
			}
		}
		if fl.btn.Clicked(gtx) {
			u.browseField(fl)
		}
		items = append(items,
			layout.Rigid(u.label(fsCaption, strings.ToUpper(fl.label), colMuted, boldFont)),
			layout.Rigid(vgap(headGap)),
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D { return u.input(gtx, &fl.ed, fl.hint) }),
					layout.Rigid(func(gtx C) D {
						if fl.browse == pickOpen {
							return D{}
						}
						return layout.Inset{Left: 8}.Layout(gtx, u.button(&fl.btn, "Browse…", false, true))
					}),
				)
			}),
			layout.Rigid(vgap(blockGap)),
		)
	}
	if f.note != nil {
		items = append(items, layout.Rigid(u.para(fsSmall, f.note(), colMuted, font.Font{})))
	}
	if f.err != "" {
		items = append(items, layout.Rigid(vgap(6)), layout.Rigid(u.para(fsBody, f.err, colFail, font.Font{})))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
}

// progress is a modal that shows the latest lines of a running job.
func (u *UI) progress(title, message string, lines func() []string) *modal {
	m := &modal{title: title, message: message, width: 560}
	m.body = func(gtx C) D {
		return area(gtx, func(gtx C) D {
			gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, gtx.Dp(110))
			var items []layout.FlexChild
			all := lines()
			for _, line := range all[max(len(all)-6, 0):] {
				items = append(items, layout.Rigid(func(gtx C) D {
					l := material.Label(u.th, fsSmall, line)
					l.Color, l.Font, l.MaxLines = colMuted, monoFont, 1
					return l.Layout(gtx)
				}))
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
		})
	}
	u.modal = m
	return m
}

// report lists what a finished job left out.
func (u *UI) report(title, message string, lines []string) {
	const most = 8
	if len(lines) > most {
		lines = append(lines[:most:most], "…")
	}
	u.modal = &modal{title: title, message: message, width: 560}
	u.modal.body = func(gtx C) D {
		var items []layout.FlexChild
		for _, l := range lines {
			items = append(items, layout.Rigid(u.para(fsBody, "• "+l, colFg, font.Font{})))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
	}
}
