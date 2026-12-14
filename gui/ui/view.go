package ui

import (
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// The right-hand side: open tabs and the page of the selected one.

func record(gtx C, w layout.Widget) (op.CallOp, D) {
	m := op.Record(gtx.Ops)
	dims := w(gtx)
	return m.Stop(), dims
}

func at(gtx C, p image.Point, call op.CallOp) {
	off := op.Offset(p).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
}

func (u *UI) detail(gtx C) D {
	p := u.current()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: sp3, Right: sp3, Top: 6}.Layout(gtx, u.pageStrip)
		}),
		layout.Flexed(1, func(gtx C) D {
			if p == nil || p != u.pageFor(u.selected) {
				p = u.current() // a tab was clicked or closed this frame
			}
			return pagePad.Layout(gtx, func(gtx C) D {
				if p == nil {
					return u.para(fsBody, "Select a request", colMuted, font.Font{})(gtx)
				}
				if u.kindOf(p.key) == kindRequest {
					return u.requestPage(gtx, p)
				}
				return u.folderPage(gtx, p)
			})
		}),
	)
}

// saveButton is shown for every editable page; it lights up when there is something to save.
func (u *UI) saveButton(p *page) layout.Widget {
	return func(gtx C) D {
		if p.draft == nil {
			return D{}
		}
		if u.saveBtn.Clicked(gtx) {
			u.save(p)
		}
		return u.button(&u.saveBtn, "Save", false, p.draft.dirty)(gtx)
	}
}

// diskBanner offers to reload a file that changed under unsaved edits.
func (u *UI) diskBanner(p *page) layout.Widget {
	return func(gtx C) D {
		d := p.draft
		if d == nil || !d.diskChanged {
			return D{}
		}
		if d.reloadBtn.Clicked(gtx) {
			p.draft = nil
			u.load(p)
		}
		if d.keepBtn.Clicked(gtx) {
			d.diskChanged, d.diskHash = false, hashFile(u.fileOf(p.key))
		}
		return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, u.para(fsBody, "This file changed on disk while you were editing it.", colWarn, font.Font{})),
				layout.Rigid(u.button(&d.reloadBtn, "Load from disk", false, true)),
				layout.Rigid(gap(6)),
				layout.Rigid(u.button(&d.keepBtn, "Keep mine", false, true)),
			)
		})
	}
}

// requestLine is method, URL, Save and Send.
func (u *UI) requestLine(gtx C, p *page) D {
	n := u.node(p.key)
	d := p.draft
	if d != nil {
		for {
			ev, ok := d.url.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok {
				u.Run(n.Rel, false)
			}
		}
		u.syncURL(gtx, d)
	}
	if u.sendBtn.Clicked(gtx) {
		u.Run(n.Rel, false)
	}
	items := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			if d == nil {
				return D{}
			}
			d.typeDD.alignLeft = true
			return u.choice(&d.typeDD, "", requestTypes, requestTypeLabels, d.typ, d.setType)(gtx)
		}),
		layout.Rigid(gap(6)),
		layout.Rigid(func(gtx C) D {
			if d == nil {
				return u.label(fsTitle, n.Method, methodColor(n.Method), font.Font{Typeface: codeFaces, Weight: font.Bold})(gtx)
			}
			d.methodDD.alignLeft, d.methodDD.colorOf = true, methodColor
			gtx.Constraints.Min.X = 0
			dims, i, ok := u.dropdown(gtx, &d.methodDD, "", "", methods, indexOf(methods, d.method))
			if ok {
				d.method = methods[i]
			}
			return dims
		}),
		layout.Rigid(gap(8)),
		layout.Flexed(1, func(gtx C) D {
			if d == nil {
				l := material.Label(u.th, fsBody, n.URL)
				l.Font, l.MaxLines, l.TextSize = monoFont, 1, codeSp(13)
				return l.Layout(gtx)
			}
			return u.box(gtx, &d.url, func(gtx C) D {
				e := material.Editor(u.th, &d.url, "https://…")
				e.TextSize, e.Font, e.Color, e.HintColor = codeSp(13), monoFont, colFg, colMuted
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				dims := e.Layout(gtx)
				u.varOverlay(gtx, &d.url, codeSp(13), monoFont, dims)
				u.completion(gtx, &d.url, langNone)
				return dims
			})
		}),
		layout.Rigid(gap(8)),
		layout.Rigid(u.saveButton(p)),
		layout.Rigid(gap(6)),
		layout.Rigid(u.push(&u.sendBtn, "Send", btnStyle{kind: btnPrimary, trail: playIcon}, u.run == nil)),
	}
	return addressLine(gtx, items, 4)
}

// addressLine lays out the row of a request's address, which is items[at]. In a narrow pane
// the address takes a line of its own, under the buttons.
func addressLine(gtx C, items []layout.FlexChild, at int) D {
	row := func(gtx C, items []layout.FlexChild) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
	}
	if !narrow(gtx, 440) {
		return row(gtx, items)
	}
	address := items[at]
	rest := append(slices.Clone(items[:at]), layout.Flexed(1, func(gtx C) D {
		return D{Size: image.Pt(gtx.Constraints.Min.X, 0)}
	}))
	rest = append(rest, items[at+2:]...) // without the gap after the address
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return row(gtx, rest) }),
		layout.Rigid(vgap(headGap)),
		layout.Rigid(func(gtx C) D { return row(gtx, []layout.FlexChild{address}) }),
	)
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

func (u *UI) requestPage(gtx C, p *page) D {
	if p.draft != nil {
		p.draft.refreshDirty()
	}
	if u.layoutBtn.Clicked(gtx) {
		u.toggleLayout()
	}
	if p.draft != nil && p.draft.isStream() {
		return u.streamPage(gtx, p)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.requestLine(gtx, p) }),
		layout.Rigid(u.diskBanner(p)),
		layout.Rigid(vgap(8)),
		layout.Flexed(1, func(gtx C) D {
			if p.draft == nil {
				msg := "Loading…"
				if p.failed != "" {
					msg = "Editing isn't available: " + p.failed
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(u.para(fsBody, msg, colMuted, font.Font{})),
					layout.Rigid(vgap(8)),
					layout.Flexed(1, func(gtx C) D { return u.responsePane(gtx, p.key) }),
				)
			}
			u.split.ratio = u.cfg.Split
			before := u.split.ratio
			dims := u.split.layout(gtx, u.cfg.Stacked,
				func(gtx C) D {
					return layout.Inset{Right: sp1, Bottom: sp1}.Layout(gtx, func(gtx C) D { return u.editorPane(gtx, p) })
				},
				func(gtx C) D {
					return layout.Inset{Left: sp1, Top: sp1}.Layout(gtx, func(gtx C) D { return u.responsePane(gtx, p.key) })
				})
			if u.split.ratio != before && before != 0 {
				u.cfg.Split = u.split.ratio // saved with the window size on exit
			} else if u.cfg.Split == 0 {
				u.cfg.Split = u.split.ratio
			}
			return dims
		}),
	)
}

// responsePane shows the last response of key, or the older one picked in History.
func (u *UI) responsePane(gtx C, key string) D {
	if u.extra.saved.latestBtn.Clicked(gtx) {
		u.savedFor(key).view = nil
	}
	return u.resultPane(gtx, u.paneResult(key), key)
}

// resultPane shows r, a response of the request key.
func (u *UI) resultPane(gtx C, r *runner.Result, key string) D {
	u.show(r)
	var saved *savedList // nil on the Runner screen, which shows the results of its run
	if !u.runnerShown() {
		saved = u.savedFor(key)
	} else if u.tab == TabHistory {
		u.tab = TabBody
	}
	var children []layout.FlexChild
	if saved != nil && saved.view != nil {
		children = append(children, layout.Rigid(u.oldBanner(saved.view)))
	}
	if r == nil {
		msg, more := "Not run yet — press Send or Ctrl+Enter", u.log != "" || len(u.sends(key)) > 0
		if u.sse[key] != nil {
			msg, more = "Receiving events…", true
		}
		if saved != nil {
			more = more || len(saved.items) > 0
			switch {
			case saved.view != nil && saved.view.broken:
				msg = "This response couldn't be read from the history"
			case saved.view != nil || !saved.loaded || len(saved.items) > 0 && !saved.items[len(saved.items)-1].broken:
				msg = "Loading…"
			}
		}
		children = append(children, layout.Rigid(u.para(fsBody, msg, colMuted, font.Font{})))
		if more {
			children = append(children, layout.Rigid(vgap(8)), layout.Rigid(u.tabs(r, key)),
				layout.Rigid(u.responseTools(r, key)), layout.Flexed(1, u.responseContent(r, key)))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
	// A response from an earlier session says when it was received.
	when := ""
	if saved != nil && saved.view == nil && u.results[key] == nil && !r.Started.IsZero() {
		when = "sent " + sentAt(r.Started)
	}

	children = append(children, layout.Rigid(func(gtx C) D { return u.responseSummary(gtx, r, when) }))
	if r.Error != "" {
		children = append(children, layout.Rigid(vgap(6)), layout.Rigid(u.para(fsBody, "Error: "+r.Error, colFail, font.Font{})))
	}
	children = append(children, layout.Rigid(vgap(12)), layout.Rigid(u.tabs(r, key)),
		layout.Rigid(u.responseTools(r, key)), layout.Flexed(1, u.responseContent(r, key)))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// responseSummary is the line above a response: status, time, size, checks and address.
func (u *UI) responseSummary(gtx C, r *runner.Result, when string) D {
	var items []fitItem
	add := func(drop int, size unit.Sp, txt string, c color.NRGBA, f font.Font) {
		items = append(items, fitItem{w: u.label(size, txt, c, f), text: txt, drop: drop})
	}
	if r.Status > 0 {
		add(0, fsTitle, fmt.Sprintf("%d %s", r.Status, r.StatusText), statusColor(r.Status), boldFont)
	}
	add(2, fsBody, fmt.Sprintf("%.0f ms", r.DurationMs), colMuted, font.Font{})
	if r.Status > 0 {
		add(3, fsBody, humanBytes(max(r.Size, len(r.Bytes))), colMuted, font.Font{})
	}
	if len(r.Checks) > 0 {
		items = append(items, fitItem{w: u.checkSummary(r.Checks), text: summarizeChecks(r.Checks), drop: 1})
	}
	if r.Stopped != "" {
		add(1, fsBody, "stream stopped: "+r.Stopped, colWarn, font.Font{})
	}
	if when != "" {
		add(4, fsBody, when, colWarn, font.Font{})
	}
	return u.fitRow(gtx, 14, items, r.URL, r.URL)
}

// folderPage is a folder's or the collection's settings, plus what running it gave.
func (u *UI) folderPage(gtx C, p *page) D {
	if p.draft != nil {
		p.draft.refreshDirty()
	}
	title, sub, prefix := u.col.Name, "Collection settings", ""
	if n := u.node(p.key); n != nil {
		title, sub, prefix = n.Name, n.Rel+"/", n.Rel+"/"
	}
	if u.sendBtn.Clicked(gtx) {
		u.Run(strings.TrimSuffix(prefix, "/"), true)
	}
	ok, bad, total := 0, 0, 0
	for _, m := range u.col.Nodes {
		if m.IsDir || !strings.HasPrefix(m.Rel, prefix) {
			continue
		}
		total++
		if r := u.results[m.Rel]; r != nil {
			if r.Passed {
				ok++
			} else {
				bad++
			}
		}
	}
	label := "Run folder"
	if prefix == "" {
		label = "Run collection"
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, u.label(fsTitle, title, colFg, boldFont)),
				layout.Rigid(u.saveButton(p)),
				layout.Rigid(gap(6)),
				layout.Rigid(u.buttonWith(&u.sendBtn, playIcon, label, true, u.run == nil)),
			)
		}),
		layout.Rigid(vgap(4)),
		layout.Rigid(func(gtx C) D {
			return textRow(gtx,
				layout.Rigid(u.label(fsSmall, sub, colMuted, font.Font{})),
				layout.Rigid(gap(14)),
				layout.Rigid(u.label(fsSmall, fmt.Sprintf("%d requests", total), colFg, font.Font{})),
				layout.Rigid(gap(10)),
				layout.Rigid(u.label(fsSmall, fmt.Sprintf("%d passed", ok), colPass, font.Font{})),
				layout.Rigid(gap(10)),
				layout.Rigid(u.label(fsSmall, fmt.Sprintf("%d failed", bad), colFail, font.Font{})),
			)
		}),
		layout.Rigid(u.diskBanner(p)),
		layout.Rigid(vgap(10)),
		layout.Flexed(1, func(gtx C) D {
			switch {
			case p.draft != nil:
				return u.editorPane(gtx, p)
			case p.failed != "":
				return u.para(fsBody, "Editing isn't available: "+p.failed, colMuted, font.Font{})(gtx)
			}
			return u.para(fsBody, "Loading…", colMuted, font.Font{})(gtx)
		}),
	)
}

// treeKeys are the keys that belong to the sidebar; editors keep them while they have focus.
func (u *UI) treeKeys() []key.Filter {
	return []key.Filter{
		{Focus: &u.treeTag, Name: key.NameUpArrow},
		{Focus: &u.treeTag, Name: key.NameDownArrow},
		{Focus: &u.treeTag, Name: key.NameF2},
		{Focus: &u.treeTag, Name: key.NameDeleteForward},
	}
}
