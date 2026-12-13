package tui

// WebSocket requests: a connection per request, its log and the message being written. They
// stay open while other things are looked at, and end when the collection is left.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

const (
	streamIdle = iota
	streamConnecting
	streamOpen
)

// What a log may hold: entries, bytes of one and bytes of them all.
const (
	wsKeep  = 500
	wsText  = 16 << 10
	wsBytes = 2 << 20
)

type wsEntry struct {
	at              time.Time
	typ, line, text string
}

type liveStream struct {
	rel, conn      string
	state          int
	log            []wsEntry
	bytes          int
	sent, received int
	list           picker
	follow         bool

	compose textarea.Model
	msg     int    // the saved message in the box
	was     string // its text as saved
	pending string // to send once the connection is open

	mu    sync.Mutex
	queue []runner.StreamEvent
}

func (l *liveStream) dirty() bool { return l.compose.Value() != l.was }

func (m *Model) isStream(rel string) bool {
	n := m.node(rel)
	return n != nil && (strings.EqualFold(n.Method, "ws") || strings.EqualFold(n.Method, "grpc"))
}

func (m *Model) isWS(rel string) bool {
	n := m.node(rel)
	return n != nil && strings.EqualFold(n.Method, "ws")
}

// sendStream is Send for a WebSocket or gRPC request.
func (m *Model) sendStream() {
	if !m.isWS(m.cur) {
		m.status = "gRPC requests can't be sent from the terminal yet"
		if runner.Lacks("grpc") {
			m.status = "gRPC isn't supported by brugo's engine"
		}
		return
	}
	if l := m.openStream(); l != nil {
		m.streamSend(l)
	}
}

// savedMessages are the request's messages as the file has them.
func (m *Model) savedMessages(rel string) []map[string]any {
	d := m.docs[rel]
	if d == nil {
		return nil
	}
	return listOf(mapOf(mapOf(d.item, "request"), "body")["ws"])
}

func messageName(list []map[string]any, i int) string {
	if i < len(list) {
		if s := strings.TrimSpace(str(list[i]["name"])); s != "" {
			return clean(s)
		}
	}
	return "message " + strconv.Itoa(i+1)
}

func (m *Model) loadMessage(l *liveStream, i int) {
	list := m.savedMessages(l.rel)
	l.msg = max(min(i, len(list)), 0)
	text := ""
	if l.msg < len(list) {
		text = str(list[l.msg]["content"])
	}
	l.compose.SetValue(clean(text))
	l.was = l.compose.Value()
	l.compose.MoveToBegin()
}

// openStream shows the connection screen of the current request.
func (m *Model) openStream() *liveStream {
	if m.doc() == nil || !m.isWS(m.cur) {
		return nil
	}
	m.commit()
	l := m.live[m.cur]
	if l == nil {
		l = &liveStream{rel: m.cur, follow: true, compose: textarea.New(), list: picker{id: "wslog"}}
		c := &l.compose
		c.Prompt, c.ShowLineNumbers, c.CharLimit, c.MaxHeight, c.MaxWidth = "", false, 0, 0, 0
		sel := slices.IndexFunc(m.savedMessages(m.cur), func(x map[string]any) bool { on, _ := x["selected"].(bool); return on })
		m.loadMessage(l, max(sel, 0))
		m.live[m.cur] = l
	}
	l.compose.Focus()
	m.enterScreen(&wsScreen{m: m, l: l})
	return l
}

func (m *Model) msgType(l *liveStream) string {
	if list := m.savedMessages(l.rel); l.msg < len(list) {
		if t := str(list[l.msg]["type"]); t != "" {
			return t
		}
	}
	return "json"
}

// streamSend sends what is in the box, connecting first if need be.
func (m *Model) streamSend(l *liveStream) {
	text := l.compose.Value()
	switch l.state {
	case streamOpen:
		if text != "" {
			m.eng.StreamSend(l.conn, text, m.msgType(l))
		}
	case streamConnecting:
		m.status = "Still connecting"
	default:
		m.connect(l, nil, text)
	}
}

func (m *Model) connect(l *liveStream, prompts map[string]string, send string) {
	if l.state != streamIdle {
		return
	}
	m.commit()
	d := m.docs[l.rel]
	if d == nil {
		var err error
		if d, err = m.read(l.rel); err != nil {
			m.status = err.Error()
			return
		}
		m.docs[l.rel] = d
	}
	m.conns++
	conn := "tui" + strconv.Itoa(m.conns)
	l.conn, l.state, l.pending = conn, streamConnecting, send
	l.mu.Lock()
	l.queue = nil
	l.mu.Unlock()
	req := runner.StreamRequest{Conn: conn, Path: l.rel, Send: -1, Prompts: prompts}
	if d.dirty() {
		req.Draft = d.f.apply(d.item)
	}
	// The engine's reader calls these: they must never wait for the screen, which may itself
	// be waiting for the engine.
	m.eng.Connect("wsConnect", req,
		func(ev runner.StreamEvent) {
			l.mu.Lock()
			l.queue = append(l.queue, ev)
			if n := len(l.queue) - wsKeep; n > 0 {
				l.queue = slices.Delete(l.queue, 0, n)
			}
			first := len(l.queue) == 1
			l.mu.Unlock()
			if first {
				go m.post(func() { m.takeEvents(l, conn) })
			}
		},
		func(done runner.StreamDone) {
			go m.post(func() {
				m.takeEvents(l, conn)
				if l.conn != conn {
					return
				}
				l.state = streamIdle
				if done.Error != "" {
					l.note("error", done.Error)
				}
				if len(done.Prompts) > 0 {
					m.askValues(done.Prompts, map[string]string{}, func(v map[string]string) { m.connect(l, v, send) })
				}
			})
		})
}

// askValues asks for the {{?name}} variables one after another.
func (m *Model) askValues(names []string, got map[string]string, then func(map[string]string)) {
	if len(got) == 0 {
		names = slices.Compact(slices.Sorted(slices.Values(names)))
	}
	m.prompt("Value for "+clean(names[len(got)]), "", func(v string) {
		got[names[len(got)]] = v
		if len(got) < len(names) {
			m.askValues(names, got, then)
			return
		}
		then(got)
	})
}

func (m *Model) takeEvents(l *liveStream, conn string) {
	l.mu.Lock()
	events := l.queue
	if l.conn != conn {
		events = nil
	} else {
		l.queue = nil
	}
	l.mu.Unlock()
	for _, ev := range events {
		l.add(ev)
		if ev.Type == "open" && l.pending != "" {
			m.eng.StreamSend(l.conn, l.pending, m.msgType(l))
			l.pending = ""
		}
	}
}

func (l *liveStream) add(ev runner.StreamEvent) {
	switch ev.Type {
	case "open":
		l.state = streamOpen
	case "close":
		l.state = streamIdle
	case "out":
		l.sent++
	case "in":
		l.received++
	}
	text := ev.Text
	switch {
	case len(ev.Headers) > 0:
		for _, h := range ev.Headers {
			text += "\n" + h.Key + ": " + h.Value
		}
	case ev.Type == "close":
		text = strings.TrimSpace(fmt.Sprintf("Disconnected · %d %s", ev.Code, ev.Text))
	case (ev.Type == "in" || ev.Type == "out") && !ev.Binary && len(text) <= wsText:
		var b bytes.Buffer
		if json.Indent(&b, []byte(text), "", "  ") == nil {
			text = b.String()
		}
	}
	if ev.Truncated {
		text += "\n… (shortened)"
	}
	l.note(ev.Type, text)
}

// note adds a line to the log, keeping it small.
func (l *liveStream) note(typ, text string) {
	if len(text) > wsText {
		text = strings.ToValidUTF8(text[:wsText], "") + "\n… (shortened)"
	}
	text = strings.Clone(clean(text))
	line := text
	if len(line) > 400 {
		line = strings.ToValidUTF8(line[:400], "") + "…"
	}
	line = strings.Join(strings.Fields(line), " ")
	at := len(l.log) - 1
	l.follow = l.list.at >= at
	l.log = append(l.log, wsEntry{time.Now(), typ, line, text})
	l.bytes += len(text)
	for len(l.log) > wsKeep || l.bytes > wsBytes {
		l.bytes -= len(l.log[0].text)
		l.log = slices.Delete(l.log, 0, 1)
		l.list.at--
	}
	if l.follow {
		l.list.at = len(l.log) - 1
	}
}

func (l *liveStream) clear() {
	l.log, l.bytes, l.sent, l.received, l.list.at, l.list.top = nil, 0, 0, 0, 0, 0
}

func (m *Model) disconnect(l *liveStream) {
	if l.state != streamIdle {
		m.eng.StreamClose(l.conn)
		l.pending = ""
	}
}

// dropStreams ends the connections of rel and of everything under it; "" is all of them.
func (m *Model) dropStreams(rel string) {
	for r, l := range m.live {
		if rel == "" || under(r, rel) {
			m.disconnect(l)
			l.conn = "" // nothing more is taken from it
			delete(m.live, r)
		}
	}
}

func (m *Model) saveMessage(l *liveStream) {
	d := m.docs[l.rel]
	if d == nil {
		return
	}
	m.commit()
	item := d.f.apply(d.item)
	body := ensureMap(ensureMap(item, "request"), "body")
	list, _ := body["ws"].([]any)
	if l.msg < len(list) {
		if x, ok := list[l.msg].(map[string]any); ok && l.dirty() {
			x["content"] = l.compose.Value()
		}
	} else {
		list = append(list, map[string]any{"name": "message " + strconv.Itoa(len(list)+1), "type": "json", "content": l.compose.Value()})
		l.msg = len(list) - 1
	}
	body["mode"], body["ws"] = "ws", list
	if _, err := m.eng.Call("writeItem", map[string]any{"path": l.rel, "item": item}); err != nil {
		m.status = "Save failed: " + err.Error()
		return
	}
	d.item, d.saved, l.was = item, d.f, l.compose.Value()
	m.written(l.rel, d)
	m.status = "Saved"
	m.reload()
}

type wsScreen struct {
	m       *Model
	l       *liveStream
	logKeys bool // the keys move in the log rather than type
}

const composeH = 4

func (s *wsScreen) resize(w, h int) {
	s.l.compose.SetWidth(w - 2)
	s.l.compose.SetHeight(composeH)
}

func (s *wsScreen) buttons() []zbutton {
	m, l := s.m, s.l
	toggle := "Connect ^T"
	if l.state != streamIdle {
		toggle = "Disconnect ^T"
	}
	list := m.savedMessages(l.rel)
	return []zbutton{
		{"wstoggle", toggle, func() tea.Cmd {
			if l.state == streamIdle {
				m.connect(l, nil, "")
			} else {
				m.disconnect(l)
			}
			return nil
		}},
		{"wssend", "Send ^R", func() tea.Cmd { m.streamSend(l); return nil }},
		{"wssave", "Save ^S", func() tea.Cmd { m.saveMessage(l); return nil }},
		{"wsmsg", cut(messageName(list, l.msg), 14) + " ▾", func() tea.Cmd { s.messageDrop(); return nil }},
		{"wsclear", "Clear ^L", func() tea.Cmd { l.clear(); return nil }},
		{"wsclose", "✕", func() tea.Cmd { m.closeScreen(); return nil }},
	}
}

func (s *wsScreen) messageDrop() {
	list := s.m.savedMessages(s.l.rel)
	var items []string
	for i := range list {
		items = append(items, messageName(list, i))
	}
	items = append(items, "+ new message")
	s.m.openDrop("wsmsg", items, s.l.msg, func(i int) {
		load := func() tea.Cmd { s.m.loadMessage(s.l, i); return nil }
		if s.l.dirty() {
			s.m.confirm("Discard the unsaved message?", load)
			return
		}
		load()
	})
}

func (s *wsScreen) view(w, h int) string {
	m, l := s.m, s.l
	name, url := l.rel, ""
	if n := m.node(l.rel); n != nil {
		name = n.Name
	}
	if d := m.docs[l.rel]; d != nil {
		url = d.f.URL
	}
	state := muted.Render("not connected")
	switch l.state {
	case streamConnecting:
		state = accent.Render("connecting…")
	case streamOpen:
		state = lipgloss.NewStyle().Foreground(cOK).Render("connected")
	}
	mark := ""
	if l.dirty() {
		mark = accent.Render(" ●")
	}
	out := []string{
		" " + accent.Render(cut(clean(name), w/2)) + "  " + state + muted.Render(fmt.Sprintf("  %d sent · %d received", l.sent, l.received)),
		" " + muted.Render(cut(clean(url), w-4)),
		m.zoneButtons(s.buttons()),
		m.zoneButtons(s.editButtons()),
	}
	rows := max(h-2-len(out)-1-composeH, 1)
	list := l.list.view(m, len(l.log), w-2, rows, func(i int) string {
		e := l.log[i]
		arrow, c := "·", cMuted
		switch e.typ {
		case "in":
			arrow, c = "←", cOK
		case "out":
			arrow, c = "→", cPut
		case "error":
			arrow, c = "✗", cFail
		}
		return " " + muted.Render(e.at.Format("15:04:05")) + " " + lipgloss.NewStyle().Foreground(c).Render(arrow) + " " + e.line
	})
	out = append(out, list...)
	hint := " Message" + mark + muted.Render("  Tab: the log · Enter: new line · Alt+M: saved messages")
	if s.logKeys {
		hint = " Message" + mark + muted.Render("  ↑↓ pick · Enter: whole entry · Tab: the message")
	}
	out = append(out, cut(hint, w-2))
	out = append(out, strings.Split(m.z.Mark("wscompose", l.compose.View()), "\n")...)
	return box(out, w, h, true)
}

func (s *wsScreen) detail() {
	if i := s.l.list.at; i >= 0 && i < len(s.l.log) {
		e := s.l.log[i]
		s.m.reader(e.typ+" · "+e.at.Format("15:04:05"), e.text)
	}
}

func (s *wsScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	m, l := s.m, s.l
	if cmd, ok := s.editKey(msg.String()); ok {
		return cmd
	}
	switch k := msg.String(); k {
	case "esc":
		m.closeScreen()
		return nil
	case "ctrl+t":
		return s.buttons()[0].do()
	case "ctrl+r", "f5":
		m.streamSend(l)
		return nil
	case "ctrl+s":
		m.saveMessage(l)
		return nil
	case "ctrl+l":
		l.clear()
		return nil
	case "alt+m":
		s.messageDrop()
		return nil
	case "tab", "shift+tab":
		s.logKeys = !s.logKeys
		if s.logKeys {
			l.compose.Blur()
			return nil
		}
		return l.compose.Focus()
	default:
		if s.logKeys {
			if k == "enter" {
				s.detail()
			} else {
				l.list.key(k, len(l.log))
			}
			return nil
		}
	}
	return s.update(msg)
}

func (s *wsScreen) update(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	s.l.compose, cmd = s.l.compose.Update(msg)
	return cmd
}

func (s *wsScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	for _, row := range [][]zbutton{s.buttons(), s.editButtons()} {
		if cmd, ok := s.m.zoneClick(row, msg); ok {
			return cmd
		}
	}
	at := s.l.list.at
	if i, ok := s.l.list.click(s.m, msg, len(s.l.log)); ok {
		s.logKeys = true
		s.l.compose.Blur()
		if i == at {
			s.detail()
		}
		return nil
	}
	if s.m.in("wscompose", msg) {
		s.logKeys = false
		cmd := s.l.compose.Focus()
		x, y := s.m.z.Get("wscompose").Pos(msg)
		place(&s.l.compose, x, y)
		return cmd
	}
	return nil
}

func (s *wsScreen) wheel(delta int) { s.l.list.wheel(delta, len(s.l.log)) }

func init() {
	register(func(m *Model) []command {
		if !m.isWS(m.cur) {
			return nil
		}
		return []command{{title: "WebSocket: Connection and Messages", detail: "^R", do: func() tea.Cmd { m.openStream(); return nil }}}
	})
}
