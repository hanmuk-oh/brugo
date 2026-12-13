package ui

import (
	"io"
	"strings"

	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/hanmuk-oh/brugo/internal/codegen"
)

// Code generation from a prepared request (what the engine would send).

// generateCode prepares the request and shows it as code.
func (u *UI) generateCode(rel string) {
	u.call("prepare", map[string]any{"path": rel}, func(out map[string]any) {
		req := codegen.From(mapOf(out, "request"))
		var (
			chips   = make([]widget.Clickable, len(codegen.Langs))
			copyBtn widget.Clickable
			listing textView
			lang    = 0
		)
		u.modal = &modal{title: "Generate Code", width: 720, body: func(gtx C) D {
			for i := range chips {
				if chips[i].Clicked(gtx) {
					lang = i
				}
			}
			code := req.Code(codegen.Langs[lang])
			if copyBtn.Clicked(gtx) {
				gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(code))})
			}
			bar := []layout.FlexChild{}
			for i, name := range codegen.Langs {
				bar = append(bar, layout.Rigid(u.tabButton(&chips[i], name, i == lang)))
			}
			bar = append(bar,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(u.button(&copyBtn, "Copy", false, true)))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, bar...) }),
				layout.Rigid(vgap(8)),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(340))
					gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
					return u.codeBlock(gtx, &listing, splitLines(code))
				}),
			)
		}}
	})
}

// codeBlock is a bordered, scrolling monospace listing.
func (u *UI) codeBlock(gtx C, tv *textView, lines []string) D {
	return area(gtx, func(gtx C) D {
		return u.textView(gtx, tv, strings.Join(lines, "\n"), false, func() [][]seg { return plainLines(lines, false) })
	})
}
