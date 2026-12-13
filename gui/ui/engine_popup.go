package ui

// The engine popup, opened from the status bar's bottom right corner.

import (
	"cmp"
	"fmt"
	"image"
	"image/color"
	"io"
	"strings"

	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/runner"
)

type engineView struct {
	open                          bool
	btn, scrim                    widget.Clickable
	restartBtn, copyBtn, closeBtn widget.Clickable
	dd                            dropdown
	list                          widget.List
	panel                         bool // tag that keeps clicks inside the popup
}

// engines are the ones brugo can run requests with: its own, and Bruno's (needs Node).
var engines = []string{"brugo engine", "Bruno CLI"}

func engineIndex() int {
	if runner.Native() {
		return 0
	}
	return 1
}

// chooseEngine switches to engines[i], keeps the choice and restarts.
func (u *UI) chooseEngine(i int) {
	if i == engineIndex() || runner.EngineForced() {
		return
	}
	u.restartWith("Change engine", "Change", "Using "+engines[i], func() {
		runner.UseBrunoCLI(i == 1)
		u.cfg.Engine = ""
		if i == 1 {
			u.cfg.Engine = "node"
		}
		u.saveConfig()
	})
}

// engineStatus is the status bar's engine line; clicking it opens the popup.
func (u *UI) engineStatus(gtx C, status string, dot color.NRGBA) D {
	v := &u.engineInfo
	if v.btn.Clicked(gtx) {
		v.open, v.dd.open = !v.open, false
		gtx.Execute(op.InvalidateCmd{})
	}
	gtx.Constraints.Min.X = 0
	return v.btn.Layout(gtx, func(gtx C) D {
		col := colMuted
		switch {
		case v.open:
			col = colAccent
		case v.btn.Hovered():
			col = colFg
		}
		return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
			layout.Rigid(u.dot(dot)),
			layout.Rigid(gap(6)),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, u.engineWidth)
				l := material.Label(u.th, fsSmall, status)
				l.Color, l.MaxLines = col, 1
				return l.Layout(gtx)
			}),
		)
	})
}

// engineKeys closes the popup with Esc.
func (u *UI) engineKeys(gtx C) {
	v := &u.engineInfo
	if !v.open || u.modal != nil || u.palette != nil {
		return
	}
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			if v.dd.open {
				v.dd.open = false
			} else {
				v.open = false
			}
			gtx.Execute(op.InvalidateCmd{})
		}
	}
}

// engineRows is what the popup says about the engine, as name and value.
func engineRows(in runner.Info) [][2]string {
	mode, state := "Resident (one Node process for every request)", "Running"
	switch in.State {
	case runner.EngineStarting:
		mode, state = "—", "Starting…"
	case runner.EnginePerRun:
		mode, state = "bru run for each send (variables don't carry over)", "Resident engine not running"
	}
	if runner.Native() && in.State == runner.EngineResident {
		return [][2]string{{"State", state}, {"Mode", "brugo's own engine (no Node)"}, {"Version", in.CLIVersion}, {"Last error", cmp.Or(in.Error, "—")}}
	}
	pid := "—"
	if in.PID > 0 {
		pid = fmt.Sprint(in.PID)
	}
	or := func(s string) string { return cmp.Or(s, "—") }
	return [][2]string{
		{"State", state},
		{"Mode", mode},
		{"Bruno CLI", or(in.CLIVersion)},
		{"Node", or(in.NodeVersion)},
		{"Process ID", pid},
		{"bru path", or(in.Bru)},
		{"CLI package", or(in.CLIDir)},
		{"Node path", or(in.Node)},
		{"Last error", or(in.Error)},
	}
}

// restartEngine starts a new engine, asking first when there is something to lose.
func (u *UI) restartEngine() {
	u.restartWith("Restart engine", "Restart", "Engine restarted", func() {})
}

// restartWith applies a change and restarts the engine, once the user agrees to what is lost.
func (u *UI) restartWith(title, yes, summary string, apply func()) {
	do := func() {
		u.waitOps()
		for _, p := range u.live {
			u.streamDisconnect(p)
		}
		apply()
		u.engine.Restart()
		u.resetTokens()
		u.vars = nil
		u.complete.vars, u.complete.secrets, u.complete.loaded, u.complete.key = nil, nil, false, ""
		u.summary = summary
	}
	if !u.engine.Resident() {
		do()
		return
	}
	u.confirm(title, "Runtime variables, values typed for secret variables, OAuth 2.0 tokens "+
		"and open WebSocket or gRPC connections will be lost.", yes, true, do)
}

func (u *UI) layoutEngine(gtx C) {
	v := &u.engineInfo
	if !v.open {
		return
	}
	in := u.engine.Info()
	rows := engineRows(in)
	if v.restartBtn.Clicked(gtx) {
		v.open = false
		u.restartEngine()
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	if v.copyBtn.Clicked(gtx) {
		var b strings.Builder
		for _, r := range rows {
			fmt.Fprintf(&b, "%s: %s\n", r[0], r[1])
		}
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(b.String()))})
		u.summary = "Copied the engine information"
		gtx.Execute(op.InvalidateCmd{})
	}
	if v.scrim.Clicked(gtx) || v.closeBtn.Clicked(gtx) {
		v.open, v.dd.open = false, false
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	window := gtx.Constraints.Max
	v.scrim.Layout(gtx, func(gtx C) D { return D{Size: gtx.Constraints.Max} })

	width := min(gtx.Dp(440), window.X-gtx.Dp(16))
	bottom := gtx.Dp(34) // clear of the status bar
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, max(window.Y-bottom-gtx.Dp(8), 0))}
	dims := swallow(g, &v.panel, func(gtx C) D {
		return surface(gtx, radCtl, func(gtx C) D {
			return layout.UniformInset(14).Layout(gtx, func(gtx C) D { return u.engineBody(gtx, in, rows) })
		})
	})
	call := m.Stop()
	off := op.Offset(image.Pt(window.X-dims.Size.X-gtx.Dp(8), window.Y-dims.Size.Y-bottom)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
}

func (u *UI) engineBody(gtx C, in runner.Info, rows [][2]string) D {
	v := &u.engineInfo
	v.list.Axis = layout.Vertical
	row := func(name string, w layout.Widget) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(fixedWidth(96, u.label(fsSmall, name, colMuted, font.Font{}))),
					layout.Flexed(1, w),
				)
			})
		}
	}
	// A run or a start under way would be cut off.
	ready := u.run == nil && in.State != runner.EngineStarting
	// The other engine can't be picked while one is busy, or when BRUGO_ENGINE decides.
	v.dd.off = func(i int) bool { return i != engineIndex() && (!ready || runner.EngineForced()) }
	items := []layout.Widget{
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(fixedWidth(96, u.label(fsSmall, "Engine", colMuted, font.Font{}))),
				layout.Rigid(func(gtx C) D {
					v.dd.alignLeft, v.dd.valueWidth = true, 200
					gtx.Constraints.Min.X = 0
					d, picked, ok := u.dropdown(gtx, &v.dd, "", "", engines, engineIndex())
					if ok && ready {
						v.open = false
						u.chooseEngine(picked)
						gtx.Execute(op.InvalidateCmd{})
					}
					return d
				}),
			)
		},
		vgap(8),
	}
	for _, r := range rows {
		col := colFg
		if r[0] == "Last error" && in.Error != "" {
			col = colFail
		}
		items = append(items, row(r[0], u.label(fsSmall, r[1], col, font.Font{})))
	}
	restart := "Restart engine"
	if in.State == runner.EnginePerRun {
		restart = "Start resident engine"
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min.Y = 0
			return material.List(u.th, &v.list).Layout(gtx, len(items), func(gtx C, i int) D { return items[i](gtx) })
		}),
		layout.Rigid(vgap(12)),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(u.button(&v.restartBtn, restart, false, ready)),
				layout.Rigid(gap(6)),
				layout.Rigid(u.button(&v.copyBtn, "Copy", false, true)),
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(u.button(&v.closeBtn, "Close", false, true)),
			)
		}),
	)
}
