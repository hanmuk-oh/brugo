package ui

import (
	"fmt"
	"image"
	"image/color"
	"io"
	"slices"
	"strings"
	"time"
	"weak"

	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// The page of a WebSocket or gRPC request: the request line, the editor and the live log.

// streamPage replaces requestPage once the draft of a stream request is loaded.
func (u *UI) streamPage(gtx C, p *page) D {
	d, l := p.draft, p.stream()
	u.streamUpdate(gtx, p)
	items := []layout.FlexChild{
		layout.Rigid(func(gtx C) D { return u.streamLine(gtx, p) }),
	}
	if d.typ == typeGRPC {
		items = append(items, layout.Rigid(vgap(8)), layout.Rigid(func(gtx C) D { return u.methodLine(gtx, p) }))
		if l.methodsErr != "" {
			items = append(items, layout.Rigid(vgap(4)), layout.Rigid(func(gtx C) D {
				lb := material.Label(u.th, fsSmall, "Methods: "+l.methodsErr)
				lb.Color, lb.MaxLines = colFail, 2
				return lb.Layout(gtx)
			}))
		}
	}
	items = append(items,
		layout.Rigid(u.diskBanner(p)),
		layout.Rigid(vgap(8)),
		layout.Flexed(1, func(gtx C) D {
			u.split.ratio = u.cfg.Split
			before := u.split.ratio
			dims := u.split.layout(gtx, u.cfg.Stacked,
				func(gtx C) D {
					return layout.Inset{Right: 4, Bottom: 4}.Layout(gtx, func(gtx C) D { return u.editorPane(gtx, p) })
				},
				func(gtx C) D {
					return layout.Inset{Left: 4, Top: 4}.Layout(gtx, func(gtx C) D { return u.streamLog(gtx, p) })
				})
			if u.split.ratio != before && before != 0 {
				u.cfg.Split = u.split.ratio
			} else if u.cfg.Split == 0 {
				u.cfg.Split = u.split.ratio
			}
			return dims
		}),
	)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
}

// streamUpdate handles the request line's buttons and keeps the gRPC method list current.
func (u *UI) streamUpdate(gtx C, p *page) {
	d, l := p.draft, p.stream()
	for {
		ev, ok := d.url.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			u.streamSend(p.key)
		}
	}
	if u.sendBtn.Clicked(gtx) || l.send.Clicked(gtx) {
		u.streamSend(p.key)
	}
	if l.connect.Clicked(gtx) {
		if l.state == streamIdle {
			u.streamConnect(p, -1, nil)
		} else {
			u.streamDisconnect(p)
		}
	}
	if l.abandon.Clicked(gtx) {
		u.streamDisconnect(p)
	}
	if l.finish.Clicked(gtx) && l.state == streamOpen {
		u.engine.StreamHalfClose(l.conn)
	}
	if d.typ == typeGRPC {
		if l.reload.Clicked(gtx) {
			u.reloadMethods(p)
		}
		// Not while the URL is being typed.
		if d.url.Text() != "" && !gtx.Focused(&d.url) && l.loadedFor != u.methodsKey(d) {
			u.loadMethods(p)
		}
	}
	if l.sendWhenLoaded {
		l.sendWhenLoaded = false
		u.streamSend(p.key)
	}
}

// badge is the request type in a tinted box.
func (u *UI) badge(text string, c color.NRGBA) layout.Widget {
	return func(gtx C) D {
		bg := c
		bg.A = 0x28
		content, dims := record(gtx, u.label(fsBody, text, c, font.Font{Typeface: codeFaces, Weight: font.Bold}))
		size := image.Pt(dims.Size.X+2*gtx.Dp(10), max(gtx.Dp(ctlH), dims.Size.Y))
		frame(gtx, size, radCtl, bg, color.NRGBA{})
		at(gtx, size.Sub(dims.Size).Div(2), content)
		return D{Size: size}
	}
}

func (u *UI) streamLine(gtx C, p *page) D {
	d, l := p.draft, p.stream()
	ws := d.typ == typeWS
	items := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			if ws {
				return u.badge("WS", methodColor("WS"))(gtx)
			}
			return u.badge("gRPC", methodColor("GRPC"))(gtx)
		}),
		layout.Rigid(gap(8)),
		layout.Flexed(1, func(gtx C) D {
			return u.box(gtx, &d.url, func(gtx C) D {
				hint := "ws://…"
				if !ws {
					hint = "grpc://localhost:50051"
				}
				e := material.Editor(u.th, &d.url, hint)
				e.TextSize, e.Font, e.Color, e.HintColor = codeSp(13), monoFont, colFg, colMuted
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				dims := e.Layout(gtx)
				u.completion(gtx, &d.url, langNone)
				return dims
			})
		}),
		layout.Rigid(gap(8)),
		layout.Rigid(u.saveButton(p)),
		layout.Rigid(gap(6)),
	}
	button := func(b *widget.Clickable, label string, primary, enabled bool) {
		items = append(items, layout.Rigid(u.button(b, label, primary, enabled)), layout.Rigid(gap(6)))
	}
	send := func(enabled bool) {
		items = append(items, layout.Rigid(u.push(&u.sendBtn, "Send", btnStyle{kind: btnPrimary, trail: playIcon}, enabled)), layout.Rigid(gap(6)))
	}
	switch {
	case ws:
		label := "Connect"
		switch l.state {
		case streamConnecting:
			label = "Cancel"
		case streamOpen:
			label = "Disconnect"
		}
		button(&l.connect, label, false, true)
		send(l.state != streamConnecting)
	case l.state == streamIdle:
		send(true)
	default:
		if d.clientStreams() {
			button(&l.finish, "End stream", false, l.state == streamOpen)
		}
		button(&l.abandon, "Cancel call", false, true)
	}
	items = items[:len(items)-1] // no gap after the last button
	return addressLine(gtx, items, 2)
}

const (
	reflectionSource = "Server reflection"
	chooseProto      = "Choose file…"
)

// methodLine picks the gRPC method and where its description comes from.
func (u *UI) methodLine(gtx C, p *page) D {
	d, l := p.draft, p.stream()
	s := d.stream
	names := make([]string, len(l.methods))
	for i, m := range l.methods {
		names[i] = strings.TrimPrefix(m.Path, "/")
	}
	sources := []string{reflectionSource}
	sources = append(sources, l.protoFiles...)
	if s.protoPath != "" && !slices.Contains(l.protoFiles, s.protoPath) {
		sources = append(sources, s.protoPath)
	}
	sources = append(sources, chooseProto)

	items := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			selected := slices.IndexFunc(l.methods, func(m runner.GrpcMethod) bool { return m.Path == d.method })
			none := "Choose a method"
			switch {
			case l.loading:
				none = "Loading methods…"
			case selected < 0 && d.method != "":
				none = strings.TrimPrefix(d.method, "/")
			}
			gtx.Constraints.Min.X = 0
			// The "none" entry doubles as the label of a method that isn't in the list.
			dims, i, ok := u.dropdown(gtx, &l.methodDD, "METHOD", none, names, selected)
			if ok && i >= 0 {
				d.method, s.methodType = l.methods[i].Path, l.methods[i].Type
			}
			return dims
		}),
		layout.Rigid(gap(8)),
		layout.Rigid(func(gtx C) D {
			kind := s.methodType
			if m := l.method(d.method); m != nil {
				kind = m.Type
			}
			if kind == "" {
				return D{}
			}
			return layout.Inset{Right: 8}.Layout(gtx, u.label(fsSmall, kind, colMuted, font.Font{}))
		}),
		layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
		layout.Rigid(func(gtx C) D {
			current := 0
			if s.protoPath != "" {
				current = slices.Index(sources, s.protoPath)
			}
			gtx.Constraints.Min.X = 0
			l.protoDD.alignLeft = false
			dims, i, ok := u.dropdown(gtx, &l.protoDD, "PROTO", "", sources, current)
			if ok {
				switch sources[i] {
				case reflectionSource:
					s.protoPath = ""
				case chooseProto:
					u.choosePath(false, func(path string) { s.protoPath = u.relativeToCollection(path) })
				default:
					s.protoPath = sources[i]
				}
			}
			return dims
		}),
		layout.Rigid(gap(6)),
		layout.Rigid(u.button(&l.reload, "Reload", false, !l.loading)),
	}
	row := func(items []layout.FlexChild) layout.FlexChild {
		return layout.Rigid(func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...) })
	}
	if !narrow(gtx, 480) {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
	}
	// Method and kind above, the source of the description and Reload below.
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, row(items[:3]), layout.Rigid(vgap(headGap)), row(items[4:]))
}

// messageEditor is the Message tab: the list of messages and the selected one.
func (u *UI) messageEditor(gtx C, p *page) D {
	d, l := p.draft, p.stream()
	s := d.stream
	ws := d.typ == typeWS
	multi := ws || d.clientStreams()
	if s.add.Clicked(gtx) {
		s.addMessage("{}")
	}
	for i, m := range s.msgs {
		if m.chip.Clicked(gtx) {
			s.sel = i
		}
	}
	if s.del.Clicked(gtx) && len(s.msgs) > 1 {
		delete(u.spans, weak.Make(&s.current().content))
		s.remove(s.sel)
	}
	msg := s.current()
	if !multi {
		msg = s.msgs[0]
	}
	lang := langNone
	switch msg.typ {
	case "json":
		lang = langJSON
	case "xml":
		lang = langXML
	}
	if s.prettify.Clicked(gtx) {
		u.prettifyInto(&msg.content)
	}
	var sample string
	if m := l.method(d.method); m != nil && !ws {
		sample = m.Sample
	}
	if s.sample.Clicked(gtx) && sample != "" {
		msg.content.SetText(sample)
	}
	canSend := l.state == streamOpen && multi
	if s.sendOne.Clicked(gtx) && canSend {
		u.engine.StreamSend(l.conn, msg.content.Text(), msg.typ)
	}

	var rows []layout.FlexChild
	if multi {
		s.chips.Axis = layout.Horizontal
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return material.List(u.th, &s.chips).Layout(gtx, len(s.msgs), func(gtx C, i int) D {
						if i >= len(s.msgs) {
							return D{}
						}
						return u.chip(&s.msgs[i].chip, s.label(i), i == s.sel)(gtx)
					})
				}),
				layout.Rigid(gap(6)),
				layout.Rigid(u.addButton(&s.add, "Message")),
			)
		}), layout.Rigid(vgap(6)))
	}
	rows = append(rows,
		layout.Rigid(func(gtx C) D {
			var items []layout.FlexChild
			var extra []layout.Widget // what follows the name
			add := func(w layout.Widget) {
				extra = append(extra, w)
				items = append(items, layout.Rigid(gap(4)), layout.Rigid(w))
			}
			button := func(b *widget.Clickable, label string) { add(u.compact(b, label)) }
			if multi {
				items = append(items, layout.Flexed(1, func(gtx C) D { return u.input(gtx, &msg.name, s.label(s.sel)) }))
			} else {
				items = append(items, layout.Flexed(1, u.label(fsSmall, "MESSAGE", colMuted, boldFont)))
			}
			if ws {
				add(func(gtx C) D {
					gtx.Constraints.Min.X = 0
					return u.choice(&s.typeDD, "", wsMsgTypes, wsMsgTypeLabels, msg.typ, func(v string) { msg.typ = v })(gtx)
				})
			}
			if sample != "" {
				button(&s.sample, "Sample")
			}
			if msg.typ == "json" {
				button(&s.prettify, "Prettify")
			}
			if multi && len(s.msgs) > 1 {
				button(&s.del, "Delete")
			}
			if canSend {
				add(u.button(&s.sendOne, "Send message", true, true))
			}
			if !narrow(gtx, 420) {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
			}
			// The name (or title) keeps a line of its own, and the tools flow under it.
			var tools []layout.Widget
			for _, w := range extra {
				tools = append(tools, func(gtx C) D { return layout.Inset{Right: sp1, Top: sp1}.Layout(gtx, w) })
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items[0]) }),
				layout.Rigid(func(gtx C) D { return u.tabRow(gtx, tools) }),
			)
		}),
		layout.Rigid(vgap(6)),
		layout.Flexed(1, func(gtx C) D {
			return u.code(gtx, &msg.content, "Message", lang)
		}),
	)
	if !multi && len(s.msgs) > 1 {
		rows = append(rows, layout.Rigid(vgap(4)), layout.Rigid(u.para(fsSmall,
			fmt.Sprintf("Only the first of %d messages is used by a %s method.", len(s.msgs), s.methodType), colMuted, font.Font{})))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// chip is one entry of a horizontal pick-one list.
func (u *UI) chip(b *widget.Clickable, label string, active bool) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Right: sp1}.Layout(gtx, func(gtx C) D {
			return b.Layout(gtx, func(gtx C) D {
				bg, fg := color.NRGBA{}, colMuted
				switch {
				case active:
					bg, fg = colRow, colFg
				case b.Hovered():
					bg, fg = colHover, colFg
				}
				gtx.Constraints.Min = image.Point{}
				content, dims := record(gtx, oneLine(u.th, fsSmall, label, fg))
				size := image.Pt(dims.Size.X+2*gtx.Dp(10), max(gtx.Dp(chipH), dims.Size.Y))
				frame(gtx, size, radCtl, bg, color.NRGBA{})
				at(gtx, size.Sub(dims.Size).Div(2), content)
				return D{Size: size}
			})
		})
	}
}

func (u *UI) wsSettingsEditor(d *draft) layout.Widget {
	return func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			u.field("Timeout (ms)", func(gtx C) D { return u.input(gtx, &d.timeout, "for the handshake; 0 = none") }),
			u.field("Keep alive (ms)", func(gtx C) D { return u.input(gtx, &d.stream.keepAlive, "ping interval; 0 = off") }),
		)
	}
}

// ---- the log ----

const (
	showEverything = iota
	showSent
	showReceived
)

func (l *liveStream) visible() []*logEntry {
	if l.filter == showEverything {
		return l.log
	}
	want := "out"
	if l.filter == showReceived {
		want = "in"
	}
	var out []*logEntry
	for _, e := range l.log {
		if e.ev.Type == want {
			out = append(out, e)
		}
	}
	return out
}

// stateLine says whether the connection is up, or how the call ended.
func (u *UI) stateLine(gtx C, p *page) D {
	d, l := p.draft, p.stream()
	text, col := "Not connected", colMuted
	switch {
	case l.state == streamConnecting:
		text, col = "Connecting…", colWarn
	case l.state == streamOpen && d.typ == typeGRPC:
		text, col = "Call in progress", colWarn
	case l.state == streamOpen:
		text, col = "Connected", colPass
	case d.typ == typeGRPC && l.status != nil:
		text, col = fmt.Sprintf("%d %s", l.status.Code, l.status.Name), colPass
		if l.status.Code != 0 {
			col = colFail
		}
	case d.typ == typeGRPC:
		text = "Not run yet"
	case !l.ended.IsZero():
		text = "Disconnected"
	}
	items := []fitItem{{text: text, w: func(gtx C) D {
		return textRow(gtx,
			layout.Rigid(u.dot(col)),
			layout.Rigid(gap(8)),
			layout.Rigid(u.label(fsBody, text, col, boldFont)),
		)
	}}}
	if !l.started.IsZero() {
		end := l.ended
		if end.IsZero() {
			end = gtx.Now
		}
		took := elapsed(end.Sub(l.started))
		items = append(items, fitItem{w: u.label(fsBody, took, colMuted, font.Font{}), text: took, drop: 2})
	}
	if l.sent+l.received > 0 {
		items = append(items, fitItem{drop: 1, text: fmt.Sprintf("%d sent, %d received", l.sent, l.received), w: func(gtx C) D {
			return textRow(gtx,
				layout.Rigid(icon(11, arrowUp(colCyan))), layout.Rigid(gap(3)),
				layout.Rigid(u.label(fsBody, fmt.Sprint(l.sent), colCyan, font.Font{})),
				layout.Rigid(gap(sp2)),
				layout.Rigid(icon(11, arrowDown(colPass))), layout.Rigid(gap(3)),
				layout.Rigid(u.label(fsBody, fmt.Sprint(l.received), colPass, font.Font{})))
		}})
	}
	if l.clear.Clicked(gtx) {
		for _, e := range l.log {
			delete(u.spans, weak.Make(e.view))
		}
		l.clearLog()
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min.Y = 0
			return u.fitRow(gtx, 14, items, "", "")
		}),
		layout.Rigid(u.compact(&l.clear, "Clear")))
}

func elapsed(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%d ms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.1f s", d.Seconds())
	}
	return fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60)
}

func (u *UI) streamLog(gtx C, p *page) D {
	d, l := p.draft, p.stream()
	for i := range l.tabBtns {
		if l.tabBtns[i].Clicked(gtx) {
			l.tab = i
		}
		if l.filterBtns[i].Clicked(gtx) {
			l.filter = i
		}
	}
	names := []string{"Messages", fmt.Sprintf("Headers (%d)", len(l.headers))}
	if d.typ == typeGRPC {
		names = []string{"Messages", fmt.Sprintf("Metadata (%d)", len(l.headers)), fmt.Sprintf("Trailers (%d)", len(l.trailers))}
	}
	l.tab = min(l.tab, len(names)-1)
	var bar []layout.Widget
	for i, n := range names {
		bar = append(bar, u.tabButton(&l.tabBtns[i], n, i == l.tab))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.stateLine(gtx, p) }),
		layout.Rigid(vgap(6)),
		layout.Rigid(func(gtx C) D { return l.strip.layout(u, gtx, bar, l.tab) }),
		layout.Rigid(hline),
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
				switch l.tab {
				case 1:
					return u.headerTable(gtx, l, l.headers)
				case 2:
					return u.headerTable(gtx, l, l.trailers)
				}
				return u.messageLog(gtx, l)
			})
		}),
	)
}

func (u *UI) headerTable(gtx C, l *liveStream, headers []runner.Header) D {
	if len(headers) == 0 {
		return u.para(fsBody, "Nothing received", colMuted, font.Font{})(gtx)
	}
	return material.List(u.th, &u.content).Layout(gtx, len(headers), func(gtx C, i int) D {
		if i >= len(headers) {
			return D{}
		}
		return layout.Inset{Bottom: 3}.Layout(gtx, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(u.monoLabel(headers[i].Key+": ", colCyan)),
				layout.Flexed(1, u.monoLabel(headers[i].Value, colFg)))
		})
	})
}

func (u *UI) messageLog(gtx C, l *liveStream) D {
	entries := l.visible()
	filters := func(gtx C) D {
		var items []layout.FlexChild
		for i, n := range []string{"All", "Sent", "Received"} {
			items = append(items, layout.Rigid(u.chip(&l.filterBtns[i], n, l.filter == i)))
		}
		return layout.Flex{}.Layout(gtx, items...)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(filters),
		layout.Rigid(vgap(6)),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return border(gtx, func(gtx C) D {
				return layout.UniformInset(4).Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min = gtx.Constraints.Max
					if len(entries) == 0 {
						return layout.UniformInset(8).Layout(gtx, u.para(fsBody, "No messages yet", colMuted, font.Font{}))
					}
					return material.List(u.th, &l.list).Layout(gtx, len(entries), func(gtx C, i int) D {
						if i >= len(entries) {
							return D{}
						}
						return u.logRow(gtx, entries[i])
					})
				})
			})
		}),
	)
}

// mark is the icon and colour of an event.
func mark(ev runner.StreamEvent) (glyphFn, color.NRGBA) {
	switch ev.Type {
	case "out":
		return arrowUp, colCyan
	case "in":
		return arrowDown, colPass
	case "error":
		return closeIcon, colFail
	case "status":
		if ev.Code != 0 {
			return closeIcon, colFail
		}
		return checkIcon, colPass
	case "open":
		return smallDot, colPass
	case "close":
		return smallDot, colWarn
	}
	return smallDot, colMuted
}

// smallDot is a dot half the size of the other marks in its column.
func smallDot(c color.NRGBA) func(C, int) {
	return func(gtx C, px int) {
		paint.FillShape(gtx.Ops, c, clip.Ellipse(image.Rect(px/4, px/4, px-px/4, px-px/4)).Op(gtx.Ops))
	}
}

func (u *UI) logRow(gtx C, e *logEntry) D {
	ev := e.ev
	expandable := ev.Type == "in" || ev.Type == "out" || ev.Type == "error" || len(ev.Headers) > 0 ||
		(ev.Type == "status" && ev.Text != "")
	if e.click.Clicked(gtx) && expandable {
		e.open = !e.open
	}
	if e.copy.Clicked(gtx) {
		text, _ := detail(ev)
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
		u.summary = "Copied"
	}
	sym, col := mark(ev)
	head := func(gtx C) D {
		return row(gtx, &e.click, e.open, 6, func(gtx C) D {
			mono := func(text string, c color.NRGBA, size unit.Sp) layout.Widget {
				return func(gtx C) D {
					lb := material.Label(u.th, codeSp(size), text)
					lb.Font, lb.Color, lb.MaxLines = monoFont, c, 1
					return lb.Layout(gtx)
				}
			}
			textColor := colFg
			switch ev.Type {
			case "error":
				textColor = colFail
			case "info", "connecting", "upgrade", "metadata", "open", "close":
				textColor = colMuted
			}
			arrow := func(gtx C) D {
				switch {
				case !expandable:
					return D{}
				case e.open:
					return icon(9, chevronDown(colMuted))(gtx)
				}
				return icon(9, chevronRight(colMuted))(gtx)
			}
			// In a narrow pane the message keeps the room of the time, then of the size.
			timed, sized := !narrow(gtx, 300), !narrow(gtx, 220)
			return textRow(gtx,
				layout.Rigid(fixedWidth(18, icon(11, sym(col)))),
				layout.Rigid(func(gtx C) D {
					if !timed {
						return D{}
					}
					return layout.Inset{Right: 10}.Layout(gtx, mono(time.UnixMilli(ev.At).Format("15:04:05.000"), colMuted, 11))
				}),
				layout.Flexed(1, mono(e.preview, textColor, 12.5)),
				layout.Rigid(func(gtx C) D {
					if !sized || ev.Type != "in" && ev.Type != "out" {
						return D{}
					}
					return layout.Inset{Left: 8}.Layout(gtx, u.label(fsCaption, humanBytes(ev.Size), colMuted, font.Font{}))
				}),
				layout.Rigid(gap(8)),
				layout.Rigid(fixedWidth(10, arrow)),
			)
		})
	}
	if !e.open {
		return head(gtx)
	}
	e.expand()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(head),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: 24, Right: 8, Top: 4, Bottom: 8}.Layout(gtx, func(gtx C) D {
				return card(gtx, colPanel, radCtl, func(gtx C) D {
					return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
						gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
						return layout.Flex{Alignment: layout.Start}.Layout(gtx,
							layout.Flexed(1, func(gtx C) D { return u.codeText(gtx, e.view, "", e.lang) }),
							layout.Rigid(gap(8)),
							layout.Rigid(u.compact(&e.copy, "Copy")),
						)
					})
				})
			})
		}),
	)
}
