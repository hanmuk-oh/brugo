package ui

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/hanmuk-oh/brugo/config"
	"github.com/hanmuk-oh/brugo/runner"
)

// streamServer runs the runner package's WebSocket and gRPC test server.
func streamServer(t *testing.T) (ws, grpc string) {
	t.Helper()
	cli, err := runner.LocateCLI(runner.BruBin())
	if err != nil {
		t.Skip("bru CLI not available:", err)
	}
	cmd := exec.Command("node", filepath.Join("..", "..", "runner", "testdata", "stream_server.js"), cli)
	cmd.Stderr = os.Stderr
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Skip("node not available:", err)
	}
	t.Cleanup(func() { stdin.Close(); _ = cmd.Wait() })
	var p struct{ WS, GRPC int }
	line, err := bufio.NewReader(stdout).ReadBytes('\n')
	if err != nil || json.Unmarshal(line, &p) != nil {
		t.Fatalf("test server: %q %v", line, err)
	}
	return fmt.Sprintf("ws://127.0.0.1:%d", p.WS), fmt.Sprintf("127.0.0.1:%d", p.GRPC)
}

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
	ws, _ := streamServer(t)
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

func TestGRPCRequest(t *testing.T) {
	if runner.Native() {
		t.Skip("the Go engine does not do gRPC")
	}
	_, grpc := streamServer(t)
	h := liveHarness(t)
	u := h.u
	p := h.newStream(t, typeGRPC, "Greet")
	d := p.draft
	if d.typ != typeGRPC || d.dirty || u.node("Greet.yml").Method != "GRPC" {
		t.Fatalf("new gRPC request: %s dirty=%v %+v", d.typ, d.dirty, u.node("Greet.yml"))
	}
	l := p.stream()
	d.url.SetText(grpc)
	h.wait(t, "reflection", func() bool { return len(l.methods) == 4 && !l.loading })
	h.shot(t, "grpc-methods")
	l.methodDD.open = true
	h.shot(t, "grpc-method-menu")
	l.methodDD.open = false

	d.method, d.stream.methodType = "/greet.v1.Greeter/SayHello", "unary"
	d.stream.msgs[0].content.SetText("{\n  \"name\": \"Ada\"\n}")
	d.headers = append(d.headers, newRow("authorization", "Bearer abc", true, nil))
	h.save(t)
	file := read(t, u.col.Root, "Greet.yml")
	for _, want := range []string{"type: grpc", "method: /greet.v1.Greeter/SayHello", "methodType: unary", "name: authorization", "Ada"} {
		if !strings.Contains(file, want) {
			t.Errorf("file is missing %q:\n%s", want, file)
		}
	}
	u.pages = nil
	p = h.open(t, "Greet.yml")
	d, l = p.draft, p.stream()
	if d.dirty || d.method != "/greet.v1.Greeter/SayHello" {
		t.Fatalf("reloaded: dirty=%v method=%q", d.dirty, d.method)
	}
	h.wait(t, "methods again", func() bool { return len(l.methods) == 4 })

	h.press(key.NameReturn, key.ModShortcut)
	h.wait(t, "the reply", func() bool { return l.status != nil && l.state == streamIdle })
	if l.status.Name != "OK" || !strings.Contains(logText(l), `"message":"Hello Ada"`) || !strings.Contains(logText(l), "Bearer abc") {
		t.Fatalf("unary:\n%s", logText(l))
	}
	for _, e := range l.log {
		if e.ev.Type == "in" {
			e.open = true
		}
	}
	h.shot(t, "grpc-unary")
	l.tab = 2
	h.shot(t, "grpc-trailers")
	l.tab = 0

	// Bidirectional: start, send, end.
	d.method, d.stream.methodType = "/greet.v1.Greeter/Chat", "bidi-streaming"
	d.stream.msgs[0].content.SetText(`{"name":"one"}`)
	d.stream.addMessage(`{"name":"two"}`)
	d.stream.sel = 0
	l.clearLog()
	h.press(key.NameReturn, key.ModShortcut)
	h.wait(t, "the stream", func() bool { return l.state == streamOpen })
	h.press(key.NameReturn, key.ModShortcut)
	h.wait(t, "the first answer", func() bool { return l.received == 1 })
	d.stream.sel = 1
	h.press(key.NameReturn, key.ModShortcut)
	h.wait(t, "the second answer", func() bool { return l.received == 2 })
	h.shot(t, "grpc-bidi")
	u.engine.StreamHalfClose(l.conn)
	h.wait(t, "the end", func() bool { return l.state == streamIdle && l.status != nil })
	if l.status.Name != "OK" {
		t.Fatalf("bidi:\n%s", logText(l))
	}

	// An error status.
	d.method, d.stream.methodType = "/greet.v1.Greeter/SayHello", "unary"
	d.stream.msgs = d.stream.msgs[:1]
	d.stream.sel = 0
	d.stream.msgs[0].content.SetText(`{"name":"fail"}`)
	l.clearLog()
	h.press(key.NameReturn, key.ModShortcut)
	h.wait(t, "the error", func() bool { return l.status != nil && l.state == streamIdle })
	if l.status.Name != "NOT_FOUND" {
		t.Fatalf("error:\n%s", logText(l))
	}
	h.shot(t, "grpc-error")
}

func TestStreamThemesAndDialog(t *testing.T) {
	if _, ok := os.LookupEnv("BRUGO_SHOT"); !ok {
		t.Skip("set BRUGO_SHOT to take screenshots")
	}
	ws, grpc := streamServer(t)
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
	if runner.Native() {
		return // the Go engine does not do gRPC
	}

	g := h.newStream(t, typeGRPC, "Light greet")
	g.draft.url.SetText(grpc)
	gl := g.stream()
	h.wait(t, "reflection", func() bool { return len(gl.methods) == 4 })
	g.draft.method, g.draft.stream.methodType = "/greet.v1.Greeter/LotsOfReplies", "server-streaming"
	g.draft.stream.msgs[0].content.SetText("{\n  \"name\": \"Ada\",\n  \"times\": 3\n}")
	h.press(key.NameReturn, key.ModShortcut)
	h.wait(t, "replies", func() bool { return gl.status != nil && gl.state == streamIdle })
	h.shot(t, "light-grpc")
	h.click(100, 200, pointer.ButtonSecondary)
	h.shot(t, "light-menu")
	u.cfg.Prefs = config.Preferences{}
	u.applyPrefs()
}
