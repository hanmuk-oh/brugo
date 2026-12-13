package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// The live side of a WebSocket or gRPC tab: its connection and what was said over it. None of
// it is saved, and closing the tab (or switching collections) disconnects.

type streamState int

const (
	streamIdle streamState = iota
	streamConnecting
	streamOpen
)

// maxLogEntries bounds a connection's log; the oldest go first.
const maxLogEntries = 1000

type logEntry struct {
	ev      runner.StreamEvent
	preview string
	open    bool
	click   widget.Clickable
	copy    widget.Clickable
	view    *widget.Editor // the expanded text, made when first opened
	lang    int
}

type liveStream struct {
	conn  string
	state streamState
	log   []*logEntry

	headers, trailers []runner.Header // of the response
	strip             hstrip          // the response tabs
	status            *runner.StreamEvent
	sent, received    int
	started, ended    time.Time

	list                                  widget.List
	tab, filter                           int
	tabBtns, filterBtns                   [3]widget.Clickable
	connect, send, clear, finish, abandon widget.Clickable

	// gRPC
	methods        []runner.GrpcMethod
	protoFiles     []string
	methodsErr     string
	loading        bool
	loadedFor      string // what methods were loaded for
	promptAnswers  map[string]string
	methodDD       dropdown
	protoDD        dropdown
	reload         widget.Clickable
	sendWhenLoaded bool
}

func newLiveStream() *liveStream {
	l := &liveStream{}
	l.list.Axis, l.list.ScrollToEnd = layout.Vertical, true
	l.methodDD = dropdown{alignLeft: true, valueWidth: 380, menuWidth: 420}
	l.protoDD = dropdown{alignLeft: true, valueWidth: 220, menuWidth: 320}
	return l
}

func (p *page) stream() *liveStream {
	if p.live == nil {
		p.live = newLiveStream()
	}
	return p.live
}

var connCounter int

// streamSend is Send for a WebSocket or gRPC request: connect or call, or send the selected
// message over the connection that is open.
func (u *UI) streamSend(key string) {
	p := u.pageFor(key)
	if p == nil || p.draft == nil {
		u.selected = key
		if p = u.current(); p != nil {
			p.stream().sendWhenLoaded = true
		}
		return
	}
	d, l := p.draft, p.stream()
	if !d.isStream() {
		return
	}
	msg := d.stream.current()
	switch {
	case d.typ == typeWS && l.state == streamOpen:
		u.engine.StreamSend(l.conn, msg.content.Text(), msg.typ)
	case d.typ == typeWS && l.state == streamIdle:
		u.streamConnect(p, d.stream.sel, nil)
	case d.typ == typeGRPC && l.state == streamIdle:
		if d.method == "" {
			u.summary = "Choose a gRPC method first"
			return
		}
		send := 0
		if d.clientStreams() {
			send = d.stream.sel
		}
		u.streamConnect(p, send, nil)
	case d.typ == typeGRPC && d.clientStreams():
		u.engine.StreamSend(l.conn, msg.content.Text(), "json")
	}
}

func (u *UI) streamRequest(p *page) runner.StreamRequest {
	req := runner.StreamRequest{Path: p.key, Send: -1}
	if d := p.draft; d != nil {
		if d.refreshDirty(); d.dirty {
			req.Draft = d.applyCopy()
		}
	}
	return req
}

// streamConnect opens the connection; send is the message to send first, -1 for none.
func (u *UI) streamConnect(p *page, send int, prompts map[string]string) {
	l := p.stream()
	if u.col == nil || p.draft == nil || l.state != streamIdle {
		return
	}
	connCounter++
	conn := fmt.Sprintf("s%d", connCounter)
	l.conn, l.state, l.status, l.headers, l.trailers = conn, streamConnecting, nil, nil, nil
	l.started, l.ended = time.Now(), time.Time{}
	u.live = append(u.live, p)

	req := u.streamRequest(p)
	req.Conn, req.Send, req.Prompts = conn, send, prompts
	op := "wsConnect"
	if p.draft.typ == typeGRPC {
		op = "grpcStart"
	}

	// A busy connection can deliver thousands of events a second: hand them over in batches.
	var mu sync.Mutex
	var queued []runner.StreamEvent
	take := func() {
		mu.Lock()
		events := queued
		queued = nil
		mu.Unlock()
		if l.conn == conn {
			for _, ev := range events {
				l.add(ev)
			}
		}
	}
	u.engine.Connect(op, req,
		func(ev runner.StreamEvent) {
			mu.Lock()
			queued = append(queued, ev)
			first := len(queued) == 1
			mu.Unlock()
			if first {
				u.post(take)
			}
		},
		func(d runner.StreamDone) {
			u.post(func() {
				take()
				if l.conn != conn {
					return
				}
				l.state, l.ended = streamIdle, time.Now()
				if len(d.Prompts) > 0 {
					u.askPrompts(d.Prompts, func(v map[string]string) { u.streamConnect(p, send, v) })
				}
				if d.Error != "" {
					l.add(runner.StreamEvent{Type: "error", At: time.Now().UnixMilli(), Text: d.Error})
				}
			})
		})
}

func (u *UI) streamDisconnect(p *page) {
	if l := p.live; l != nil && l.state != streamIdle {
		u.engine.StreamClose(l.conn)
	}
}

// streamEscape disconnects the tab in view; it reports whether there was anything to stop.
func (u *UI) streamEscape() bool {
	p := u.pageFor(u.selected)
	if p == nil || p.live == nil || p.live.state == streamIdle {
		return false
	}
	u.streamDisconnect(p)
	return true
}

// streamSweep disconnects tabs that are gone.
func (u *UI) streamSweep() {
	u.live = slices.DeleteFunc(u.live, func(p *page) bool {
		if p.live == nil || p.live.state == streamIdle {
			return true
		}
		if slices.Contains(u.pages, p) {
			return false
		}
		u.streamDisconnect(p)
		return true
	})
}

// add records an event.
func (l *liveStream) add(ev runner.StreamEvent) {
	switch ev.Type {
	case "open":
		l.state = streamOpen
	case "upgrade":
		l.headers = ev.Headers
	case "metadata":
		l.headers = ev.Headers
	case "status":
		status := ev
		l.status, l.trailers, l.state = &status, ev.Headers, streamIdle
		l.ended = time.UnixMilli(ev.At)
	case "out":
		l.sent++
	case "in":
		l.received++
	case "close":
		l.state = streamIdle
	}
	l.log = append(l.log, &logEntry{ev: ev, preview: preview(ev)})
	if n := len(l.log) - maxLogEntries; n > 0 {
		l.log = slices.Delete(l.log, 0, n)
	}
}

func (l *liveStream) clearLog() {
	l.log, l.sent, l.received, l.status, l.headers, l.trailers = nil, 0, 0, nil, nil, nil
	if l.state == streamIdle {
		l.started, l.ended = time.Time{}, time.Time{}
	}
}

// preview is an event on one line.
func preview(ev runner.StreamEvent) string {
	text := ev.Text
	switch ev.Type {
	case "close":
		text = fmt.Sprintf("Disconnected · %d", ev.Code)
		if ev.Text != "" {
			text += " " + ev.Text
		}
	case "status":
		text = fmt.Sprintf("%d %s", ev.Code, ev.Name)
		if ev.Text != "" {
			text += " · " + ev.Text
		}
	case "in", "out":
		var compact bytes.Buffer
		if !ev.Binary && json.Compact(&compact, []byte(ev.Text)) == nil {
			text = compact.String()
		}
	}
	const limit = 400
	if len(text) > limit {
		text = strings.ToValidUTF8(text[:limit], "") + "…"
	}
	return strings.Join(strings.Fields(text), " ")
}

// shownText bounds what an expanded entry lays out; Copy still gives everything.
const shownText = 32 << 10

// detail is the expanded form of an event and how to colour it.
func detail(ev runner.StreamEvent) (string, int) {
	var b strings.Builder
	if len(ev.Headers) > 0 {
		for _, h := range ev.Headers {
			b.WriteString(h.Key + ": " + h.Value + "\n")
		}
		return strings.TrimRight(b.String(), "\n"), langNone
	}
	if ev.Type == "status" || ev.Type == "close" {
		return ev.Text, langNone
	}
	if !ev.Binary {
		if s, ok := prettyJSON(ev.Text); ok && json.Valid([]byte(ev.Text)) {
			return s, langJSON
		}
		if strings.HasPrefix(strings.TrimSpace(ev.Text), "<") {
			return ev.Text, langXML
		}
	}
	return ev.Text, langNone
}

// expand makes the read-only view of an entry.
func (e *logEntry) expand() {
	if e.view != nil {
		return
	}
	text, lang := detail(e.ev)
	cut := len(text) > shownText
	if cut {
		text = strings.ToValidUTF8(text[:shownText], "")
	}
	lines := strings.SplitAfterN(text, "\n", 401)
	if len(lines) > 400 {
		text, cut = strings.Join(lines[:400], ""), true
	}
	if cut || e.ev.Truncated {
		text += "\n… (shortened)"
	}
	e.view, e.lang = &widget.Editor{ReadOnly: true}, lang
	e.view.SetText(text)
}

// ---- gRPC methods ----

// methodsKey changes when the methods on offer may have.
func (u *UI) methodsKey(d *draft) string {
	return lines(d.url.Text(), d.stream.protoPath, u.env(), u.globalEnv())
}

// loadMethods asks what the server or proto file offers.
func (u *UI) loadMethods(p *page) {
	l, d := p.stream(), p.draft
	if l.loading || d == nil || u.col == nil {
		return
	}
	key := u.methodsKey(d)
	l.loading, l.loadedFor, l.methodsErr = true, key, ""
	req := u.streamRequest(p)
	req.Prompts = l.promptAnswers
	gen := u.gen
	go func() {
		info, err := u.engine.GrpcMethods(req)
		u.post(func() {
			l.loading = false
			if gen != u.gen {
				return
			}
			l.methods, l.protoFiles = info.Methods, info.ProtoFiles
			switch {
			case err != nil:
				l.methodsErr = err.Error()
			case len(info.Prompts) > 0 && d.url.Text() != "":
				l.methodsErr = "Press Reload to answer this request's prompt variables"
				l.loadedFor = key
			default:
				l.methodsErr = info.Error
			}
		})
	}()
}

// reloadMethods is the Reload button: it asks for prompt variables when they are needed.
func (u *UI) reloadMethods(p *page) {
	l := p.stream()
	req := u.streamRequest(p)
	req.Prompts = l.promptAnswers
	gen := u.gen
	l.loading = true
	go func() {
		info, err := u.engine.GrpcMethods(req)
		u.post(func() {
			l.loading = false
			if gen != u.gen {
				return
			}
			l.methods, l.protoFiles, l.methodsErr = info.Methods, info.ProtoFiles, info.Error
			l.loadedFor = u.methodsKey(p.draft)
			if err != nil {
				l.methodsErr = err.Error()
			}
			if len(info.Prompts) > 0 {
				u.askPrompts(info.Prompts, func(v map[string]string) {
					l.promptAnswers = v
					u.reloadMethods(p)
				})
			}
		})
	}()
}

// relativeToCollection writes a chosen file the way the Bruno app does: relative when it can.
func (u *UI) relativeToCollection(path string) string {
	if rel, err := filepath.Rel(u.col.Root, path); err == nil {
		return filepath.ToSlash(rel)
	}
	return path
}

// method is the loaded description of the chosen gRPC method, or nil.
func (l *liveStream) method(path string) *runner.GrpcMethod {
	for i := range l.methods {
		if l.methods[i].Path == path {
			return &l.methods[i]
		}
	}
	return nil
}
