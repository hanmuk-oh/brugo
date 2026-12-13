package ui

import (
	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
)

// Prompt variables, `{{?Question}}`: asked for before a run, like the Bruno app does.

// askPrompts shows one field per question, prefilled with the last answers.
func (u *UI) askPrompts(names []string, send func(map[string]string)) {
	fields := make([]*widget.Editor, len(names))
	for i, n := range names {
		fields[i] = &widget.Editor{SingleLine: true, Submit: true}
		fields[i].SetText(u.promptValues[n])
		fields[i].SetCaret(fields[i].Len(), 0)
	}
	u.modal = &modal{title: "Values for this run", ok: "Send", onOK: func(string) {
		values := map[string]string{}
		for i, n := range names {
			values[n] = fields[i].Text()
			u.promptValues[n] = fields[i].Text()
		}
		send(values)
	}}
	focused := false
	u.modal.body = func(gtx C) D {
		if !focused && len(fields) > 0 {
			focused = true
			gtx.Execute(key.FocusCmd{Tag: fields[0]})
		}
		m := u.modal
		var items []layout.FlexChild
		for i, ed := range fields {
			for {
				ev, ok := ed.Update(gtx)
				if !ok {
					break
				}
				if _, ok := ev.(widget.SubmitEvent); ok && u.modal == m {
					u.submitModal()
				}
			}
			items = append(items,
				layout.Rigid(u.label(fsBody, names[i], colMuted, font.Font{})),
				layout.Rigid(vgap(4)),
				layout.Rigid(func(gtx C) D { return u.input(gtx, ed, "") }),
				layout.Rigid(vgap(10)))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
	}
}
