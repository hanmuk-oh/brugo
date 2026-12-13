package tui

// The saved messages of a WebSocket request (add, rename, delete, their type) and its connection
// settings. Each change is written to the file at once, with the request's other unsaved edits,
// as saving a message is.

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

var (
	wsTypes     = []string{"json", "xml", "text"}
	wsTypeNames = []string{"JSON", "XML", "Text"}
)

// writeWS saves the request with change made to it.
func (m *Model) writeWS(l *liveStream, change func(item map[string]any)) bool {
	d := m.docs[l.rel]
	if d == nil {
		return false
	}
	m.commit()
	item := collection.JSONCopy(d.f.apply(d.item))
	change(item)
	if _, err := m.eng.Call("writeItem", map[string]any{"path": l.rel, "item": item}); err != nil {
		m.status = "Save failed: " + err.Error()
		return false
	}
	fresh, err := m.read(l.rel)
	if err != nil {
		m.status = err.Error()
		return false
	}
	m.docs[l.rel] = fresh
	if m.cur == l.rel {
		m.showDoc()
	}
	m.status = "Saved"
	m.reload()
	return true
}

// changeMessages rewrites the list of messages and shows the one change points at. What is in
// the box is saved first.
func (m *Model) changeMessages(l *liveStream, ensure bool, change func(list []any, at int) ([]any, int)) {
	if l.dirty() || ensure && l.msg >= len(m.savedMessages(l.rel)) {
		m.saveMessage(l)
		if l.dirty() {
			return // it couldn't be saved
		}
	}
	at := l.msg
	if m.writeWS(l, func(item map[string]any) {
		body := ensureMap(ensureMap(item, "request"), "body")
		list, _ := body["ws"].([]any)
		list, at = change(list, at)
		if len(list) > 1 {
			for i, x := range list {
				if msg, ok := x.(map[string]any); ok {
					msg["selected"] = i == at
				}
			}
		}
		body["mode"], body["ws"] = "ws", append([]any{}, list...)
	}) {
		m.loadMessage(l, at)
	}
}

func (m *Model) addMessage(l *liveStream) {
	m.changeMessages(l, false, func(list []any, _ int) ([]any, int) {
		list = append(list, map[string]any{"name": "message " + strconv.Itoa(len(list)+1), "type": "json", "content": ""})
		return list, len(list) - 1
	})
}

func (m *Model) renameMessage(l *liveStream) tea.Cmd {
	list := m.savedMessages(l.rel)
	name := messageName(list, l.msg)
	return m.prompt("Rename message", name, func(s string) {
		m.changeMessages(l, true, func(list []any, at int) ([]any, int) {
			if msg, ok := list[at].(map[string]any); ok {
				msg["name"] = s
			}
			return list, at
		})
	})
}

func (m *Model) deleteMessage(l *liveStream) {
	list := m.savedMessages(l.rel)
	if l.msg >= len(list) {
		m.loadMessage(l, max(len(list)-1, 0)) // a message not saved yet: just drop it
		return
	}
	m.confirm(clean("Delete message \""+messageName(list, l.msg)+"\"?"), func() tea.Cmd {
		l.was = l.compose.Value() // what is typed goes with it
		m.changeMessages(l, false, func(list []any, at int) ([]any, int) {
			list = slices.Delete(list, at, at+1)
			return list, max(min(at, len(list)-1), 0)
		})
		return nil
	})
}

func (m *Model) setMessageType(l *liveStream, typ string) {
	m.changeMessages(l, true, func(list []any, at int) ([]any, int) {
		if msg, ok := list[at].(map[string]any); ok {
			msg["type"] = typ
		}
		return list, at
	})
}

// streamSettings edits the timeout and keep-alive interval of the connection.
func (m *Model) streamSettings(l *liveStream) {
	d := m.docs[l.rel]
	if d == nil {
		return
	}
	settings := mapOf(d.item, "settings")
	number := func(k string) string {
		if v := scalar(settings[k]); v != "0" {
			return v
		}
		return ""
	}
	timeout := newColField("Timeout (ms)", number("timeout"), "0 = no limit", pickNothing)
	keep := newColField("Keep alive (ms)", number("keepAliveInterval"), "ping interval, 0 = off", pickNothing)
	f := &colForm{title: "WebSocket connection settings", fields: []*colField{timeout, keep}}
	f.note = func() string { return "Used from the next connection on." }
	f.ok = func() error {
		read := func(x *colField) (int, error) {
			s := strings.TrimSpace(x.value())
			if s == "" {
				return 0, nil
			}
			n, err := strconv.Atoi(s)
			if err != nil || n < 0 {
				return 0, errors.New("enter milliseconds as a whole number")
			}
			return n, nil
		}
		t, err := read(timeout)
		if err != nil {
			return err
		}
		k, err := read(keep)
		if err != nil {
			return err
		}
		if !m.writeWS(l, func(item map[string]any) {
			s := ensureMap(item, "settings")
			s["timeout"], s["keepAliveInterval"] = t, k
		}) {
			return errors.New(m.status)
		}
		f.cancel()
		return nil
	}
	m.openForm(f)
}

// editButtons are the second row of the connection screen.
func (s *wsScreen) editButtons() []zbutton {
	m, l := s.m, s.l
	do := func(f func()) func() tea.Cmd { return func() tea.Cmd { f(); return nil } }
	typ := m.msgType(l)
	if i := slices.Index(wsTypes, typ); i >= 0 {
		typ = wsTypeNames[i]
	}
	return []zbutton{
		{"wsadd", "Add M-a", do(func() { m.addMessage(l) })},
		{"wsrename", "Rename M-r", func() tea.Cmd { return m.renameMessage(l) }},
		{"wsdelete", "Delete M-d", do(func() { m.deleteMessage(l) })},
		{"wstype", clean(typ) + " ▾ M-t", do(func() {
			m.openDrop("wstype", wsTypeNames, slices.Index(wsTypes, m.msgType(l)), func(i int) { m.setMessageType(l, wsTypes[i]) })
		})},
		{"wssettings", "Settings M-s", do(func() { m.streamSettings(l) })},
	}
}

func (s *wsScreen) editKey(k string) (tea.Cmd, bool) {
	id := map[string]string{"alt+a": "wsadd", "alt+r": "wsrename", "alt+d": "wsdelete", "alt+t": "wstype", "alt+s": "wssettings"}[k]
	for _, b := range s.editButtons() {
		if b.id == id {
			return b.do(), true
		}
	}
	return nil, false
}
