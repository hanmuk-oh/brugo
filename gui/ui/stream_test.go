package ui

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/hanmuk-oh/brugo/internal/config"
	"github.com/hanmuk-oh/brugo/internal/runner/wstest"
)

// wait draws frames, taking background events, until ok.
func (h *harness) wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	timeout := time.After(20 * time.Second)
	for {
		h.frame()
		if ok() {
			return
		}
		select {
		case f := <-h.u.events:
			f()
		case <-time.After(20 * time.Millisecond):
		case <-timeout:
			t.Fatalf("timed out waiting for %s (%s)", what, h.u.summary)
		}
	}
}

func logText(l *liveStream) string {
	var b strings.Builder
	for _, e := range l.log {
		fmt.Fprintf(&b, "%s %s\n", e.ev.Type, e.preview)
	}
	return b.String()
}

func (h *harness) newStream(t *testing.T, typ, name string) *page {
	t.Helper()
	h.u.newRequest("")
	h.u.create.typ, h.u.create.picked = typ, true
	h.answer(name)
	return h.open(t, name+".yml")
}

func (h *harness) save(t *testing.T) {
	t.Helper()
	h.press("S", key.ModShortcut)
	h.u.waitOps()
	h.frame()
}

func TestWebSocketRequest(t *testing.T) {
	ws := "ws://" + wstest.Start(t)
	h := liveHarness(t)
	u := h.u
	p := h.newStream(t, typeWS, "Chat")
	d := p.draft
	if d.typ != typeWS || d.dirty || sections(d)[0].id != "message" || u.node("Chat.yml").Method != "WS" {
		t.Fatalf("new WebSocket request: %s dirty=%v %+v", d.typ, d.dirty, u.node("Chat.yml"))
	}
	h.shot(t, "ws-new")

	d.url.SetText(ws + "/chat")
	d.headers = append(d.headers, newRow("x-custom", "brugo", true, nil))
	d.stream.msgs[0].content.SetText("{\n  \"type\": \"hello\",\n  \"n\": 1\n}")
	d.stream.addMessage("plain text")
	d.stream.msgs[1].typ = "text"
	d.stream.msgs[1].name.SetText("goodbye")
	d.stream.sel = 0
	d.timeout.SetText("5000")
	h.save(t)
	if d.dirty {
		t.Fatalf("still dirty after save: %s", u.summary)
	}
	file := read(t, u.col.Root, "Chat.yml")
	for _, want := range []string{"type: websocket", "/chat", "x-custom", "title: goodbye", "type: text", "selected: true", "timeout: 5000"} {
		if !strings.Contains(file, want) {
			t.Errorf("file is missing %q:\n%s", want, file)
		}
	}
	// Reloaded from disk, nothing is lost and nothing looks edited.
	u.pages = nil
	p = h.open(t, "Chat.yml")
	d = p.draft
	if d.dirty || len(d.stream.msgs) != 2 || d.stream.sel != 0 || d.stream.label(1) != "goodbye" || d.timeout.Text() != "5000" {
		t.Fatalf("reloaded: dirty=%v %d messages sel=%d", d.dirty, len(d.stream.msgs), d.stream.sel)
	}

	// Ctrl+Enter connects and sends the selected message.
	l := p.stream()
	h.press(key.NameReturn, key.ModShortcut)
	h.wait(t, "the echo", func() bool { return l.received >= 2 })
	if l.state != streamOpen || l.sent != 1 || !strings.Contains(logText(l), `in {"type":"hello","n":1}`) {
		t.Fatalf("after connecting: %v\n%s", l.state, logText(l))
	}
	// Send again, over the same connection, with unsaved edits.
	d.stream.msgs[0].content.SetText(`{"type":"again"}`)
	h.press(key.NameReturn, key.ModShortcut)
	h.wait(t, "the second echo", func() bool { return l.received >= 3 })
	for _, e := range l.log {
		if e.ev.Type == "in" {
			e.open = true
			break
		}
	}
	h.shot(t, "ws-connected")

	l.tab = 1
	h.shot(t, "ws-headers")
	if header := len(l.headers); header == 0 {
		t.Error("no handshake headers")
	}
	l.tab = 0

	p.section = 1
	h.shot(t, "ws-request-headers")
	p.section = 3
	h.shot(t, "ws-settings")
	p.section = 2
	h.shot(t, "ws-auth")
	p.section = 0

	// Esc disconnects.
	h.press(key.NameEscape, 0)
	h.wait(t, "the close", func() bool { return l.state == streamIdle })
	if !strings.Contains(logText(l), "close Disconnected · 1000") {
		t.Errorf("log:\n%s", logText(l))
	}

	// Closing the tab disconnects too.
	h.press(key.NameReturn, key.ModShortcut)
	h.wait(t, "reconnected", func() bool { return l.state == streamOpen })
	d.stream.msgs[0].content.SetText("{}")
	d.refreshDirty()
	h.save(t)
	u.closePage(p)
	h.wait(t, "the close after closing the tab", func() bool { return l.state == streamIdle })
}

func TestStreamThemesAndDialog(t *testing.T) {
	if _, ok := os.LookupEnv("BRUGO_SHOT"); !ok {
		t.Skip("set BRUGO_SHOT to take screenshots")
	}
	ws := "ws://" + wstest.Start(t)
	h := liveHarness(t)
	u := h.u
	u.newRequest("")
	h.shot(t, "new-dialog")
	u.create.typ, u.create.picked = typeWS, true
	h.shot(t, "new-dialog-ws")
	u.modal = nil

	u.cfg.Prefs = config.Preferences{Theme: "light"}
	u.applyPrefs()
	p := h.newStream(t, typeWS, "Light chat")
	p.draft.url.SetText(ws + "/light")
	h.press(key.NameReturn, key.ModShortcut)
	l := p.stream()
	h.wait(t, "echo", func() bool { return l.received >= 2 })
	l.log[len(l.log)-1].open = true
	h.shot(t, "light-ws")
	u.cfg.Stacked = true
	h.shot(t, "light-ws-stacked")
	u.cfg.Stacked = false
}
