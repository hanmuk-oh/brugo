package tui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/coder/websocket"
)

// pump feeds the model background messages until ok.
func pump(t *testing.T, m *Model, what string, ok func() bool) {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for !ok() {
		select {
		case msg := <-m.events:
			m.Update(msg)
		case <-deadline:
			t.Fatalf("timed out waiting for %s:\n%s", what, shown(m))
		}
	}
}

func echoServer(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.Write(context.Background(), websocket.MessageText, []byte("welcome\x1b[2J"))
		for {
			typ, data, err := c.Read(context.Background())
			if err != nil {
				return
			}
			c.Write(context.Background(), typ, append([]byte("echo:"), data...))
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func wsSetup(t *testing.T) (*Model, string) {
	t.Helper()
	url := echoServer(t)
	m, root := setup(t)
	write(t, root, "chat.yml", "info:\n  name: Chat\n  type: websocket\n  seq: 3\n\nwebsocket:\n  url: "+url+
		"/chat\n  message:\n    type: text\n    data: hello there\n")
	m.reload()
	m.open("chat.yml")
	return m, root
}

func TestWebSocketConnectSendDisconnect(t *testing.T) {
	m, _ := wsSetup(t)
	wantOnScreen(t, m, "WS", "Connect ^R")
	if m.field() != nil && m.reqTab == "Body" {
		t.Fatal("the message list must not be editable as a text body")
	}
	press(m, "ctrl+r")
	l := m.live["chat.yml"]
	if l == nil {
		t.Fatalf("no connection: %s", m.status)
	}
	pump(t, m, "the echo", func() bool { return l.received >= 2 })
	wantOnScreen(t, m, "connected", "welcome", "echo:hello there", "Disconnect")
	if strings.Contains(m.render(), "\x1b[2J") {
		t.Fatal("escape passed through")
	}

	l.compose.SetValue("again")
	press(m, "ctrl+r")
	pump(t, m, "the second echo", func() bool { return l.received >= 3 })
	wantOnScreen(t, m, "echo:again")

	// Leaving the screen keeps the connection.
	press(m, "esc")
	if m.screen != nil || l.state != streamOpen {
		t.Fatalf("screen %v state %v", m.screen, l.state)
	}
	m.openStream()
	click(t, m, "wstoggle", 1, 0)
	pump(t, m, "the close", func() bool { return l.state == streamIdle })
	wantOnScreen(t, m, "Disconnected")

	click(t, m, "wsclear", 1, 0)
	if len(l.log) != 0 {
		t.Fatal("log not cleared")
	}
}

func TestWebSocketDetailAndSaveMessage(t *testing.T) {
	m, root := wsSetup(t)
	m.openStream()
	l := m.live["chat.yml"]
	click(t, m, "wstoggle", 1, 0)
	pump(t, m, "the greeting", func() bool { return l.received >= 1 })
	press(m, "tab", "enter")
	if _, ok := m.screen.(*readerScreen); !ok {
		t.Fatalf("no detail: %T", m.screen)
	}
	press(m, "esc", "tab")
	l.compose.SetValue("kept for next time")
	if m.dirtyCount() != 1 {
		t.Fatal("an edited message must count as unsaved")
	}
	press(m, "ctrl+s")
	b, _ := os.ReadFile(filepath.Join(root, "chat.yml"))
	if !strings.Contains(string(b), "kept for next time") || m.dirtyCount() != 0 {
		t.Fatalf("status %q, file:\n%s", m.status, b)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if n := len(strings.Split(m.render(), "\n")); n > 24 {
		t.Fatalf("%d lines:\n%s", n, shown(m))
	}
	// Deleting the request drops its connection.
	m.screen = nil
	m.remove("chat.yml")
	if m.live["chat.yml"] != nil {
		t.Fatal("still there")
	}
}

func TestWebSocketLogIsBounded(t *testing.T) {
	l := &liveStream{}
	for range wsKeep + 50 {
		l.note("in", strings.Repeat("x", wsText*2))
	}
	total := 0
	for _, e := range l.log {
		total += len(e.text)
	}
	if len(l.log) > wsKeep || total > wsBytes {
		t.Fatalf("%d entries, %d bytes", len(l.log), total)
	}
}

func TestWebSocketURLSaveAndRenameKeepMessages(t *testing.T) {
	m, root := wsSetup(t)
	m.setFocus(focusURL)
	m.url.SetValue(m.url.Value() + "2")
	press(m, "ctrl+s")
	b, _ := os.ReadFile(filepath.Join(root, "chat.yml"))
	for _, want := range []string{"type: websocket", "/chat2", "hello there"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("status %q, no %q in:\n%s", m.status, want, b)
		}
	}
	m.openStream()
	m.live["chat.yml"].compose.SetValue("typed before renaming")
	m.screen = nil
	m.rename("chat.yml", "Talk")
	b, err := os.ReadFile(filepath.Join(root, m.sel))
	if err != nil || !strings.Contains(string(b), "typed before renaming") {
		t.Fatalf("%v %q\n%s", err, m.status, b)
	}
}
