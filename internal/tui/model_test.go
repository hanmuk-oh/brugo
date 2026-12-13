package tui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/hanmuk-oh/brugo/internal/config"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

func write(t *testing.T, root, name, text string) {
	t.Helper()
	p := filepath.Join(root, name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) (*Model, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/evil" {
			fmt.Fprint(w, "a\x1b]0;pwned\x07b\x1b[2Jc")
			return
		}
		fmt.Fprintf(w, `{"status":"ok","method":%q,"q":%q}`, r.Method, r.URL.RawQuery)
	}))
	t.Cleanup(srv.Close)
	root := t.TempDir()
	write(t, root, "opencollection.yml", "opencollection: 1.0.0\n\ninfo:\n  name: T\n")
	write(t, root, "environments/local.yml", "name: local\nvariables:\n  - name: base\n    value: "+srv.URL+"\n")
	write(t, root, "health.yml", `info:
  name: Health
  type: http
  seq: 1

http:
  method: GET
  url: "{{base}}/health"

runtime:
  scripts:
    - type: tests
      code: |-
        test("ok", function () { expect(res.getStatus()).to.equal(200); });
`)
	write(t, root, "evil.yml", "info:\n  name: Evil\n  type: http\n  seq: 2\n\nhttp:\n  method: GET\n  url: \"{{base}}/evil\"\n")
	eng := runner.NewEngine()
	t.Cleanup(eng.Close)
	m, err := New(eng, config.Load(""), root)
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return m, root
}

func press(m *Model, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg.Code = tea.KeyEnter
		case "tab":
			msg.Code = tea.KeyTab
		case "esc":
			msg.Code = tea.KeyEscape
		case "up":
			msg.Code = tea.KeyUp
		case "down":
			msg.Code = tea.KeyDown
		case "delete":
			msg.Code = tea.KeyDelete
		case "home":
			msg.Code = tea.KeyHome
		case "end":
			msg.Code = tea.KeyEnd
		case "pgdown":
			msg.Code = tea.KeyPgDown
		case "f2":
			msg.Code = tea.KeyF2
		case "f3":
			msg.Code = tea.KeyF3
		case "f6":
			msg.Code = tea.KeyF6
		case "f4":
			msg.Code = tea.KeyF4
		default:
			if c, ok := strings.CutPrefix(k, "ctrl+"); ok {
				msg.Code, msg.Mod = rune(c[0]), tea.ModCtrl
			} else {
				for _, r := range k {
					m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
				}
				continue
			}
		}
		m.Update(msg)
	}
}

// wait feeds the model the engine's messages until the request is done.
func wait(t *testing.T, m *Model) {
	t.Helper()
	for m.running != "" {
		select {
		case msg := <-m.events:
			m.Update(msg)
		case <-time.After(10 * time.Second):
			t.Fatal("no answer")
		}
	}
}

func shown(m *Model) string { return ansi.Strip(m.render()) }

func wantOnScreen(t *testing.T, m *Model, parts ...string) {
	t.Helper()
	s := shown(m)
	for _, p := range parts {
		if !strings.Contains(s, p) {
			t.Fatalf("%q is not on screen:\n%s", p, s)
		}
	}
}

func TestSendShowsResponseAndTests(t *testing.T) {
	m, _ := setup(t)
	wantOnScreen(t, m, "Health", "{{base}}/health", "env: local")
	press(m, "ctrl+r")
	wait(t, m)
	wantOnScreen(t, m, "200 OK", "1/1 passed", `"status"`)
}

func TestUnsavedEditsAreSentAndKept(t *testing.T) {
	m, root := setup(t)
	m.setFocus(focusURL)
	press(m, "?x=1")
	wantOnScreen(t, m, "Save ●")
	press(m, "ctrl+r")
	wait(t, m)
	wantOnScreen(t, m, `"q": "x=1"`)
	m.open("evil.yml")
	m.open("health.yml")
	if m.url.Value() != "{{base}}/health?x=1" || m.doc().f.Params != "x: 1" {
		t.Fatalf("lost: %q %q", m.url.Value(), m.doc().f.Params)
	}
	press(m, "ctrl+s")
	b, _ := os.ReadFile(filepath.Join(root, "health.yml"))
	if !strings.Contains(string(b), "health?x=1") || !strings.Contains(string(b), "expect(res.getStatus())") {
		t.Fatalf("file:\n%s", b)
	}
	if m.doc().dirty() {
		t.Fatal("still unsaved")
	}
}

func TestEditBodyAndSend(t *testing.T) {
	m, _ := setup(t)
	press(m, "esc")
	m.doc().f.Method = "POST"
	m.setTab("Body")
	m.setMode("json")
	m.setFocus(focusEditor)
	press(m, "{", "enter", "}")
	if m.doc().f.BodyMode != "json" || m.doc().f.Body != "{\n}" {
		t.Fatalf("%q %q", m.doc().f.BodyMode, m.doc().f.Body)
	}
	press(m, "ctrl+r")
	wait(t, m)
	wantOnScreen(t, m, `"method": "POST"`)
}

func TestLongBodyIsNotTruncatedByTheEditor(t *testing.T) {
	m, _ := setup(t)
	m.doc().f.BodyMode, m.doc().f.Body = "text", strings.TrimSuffix(strings.Repeat("line\n", 500), "\n")
	m.reqTab = "Body"
	m.showDoc()
	if n := m.ta.LineCount(); n != 500 {
		t.Fatalf("%d lines", n)
	}
}

func TestResponseCannotDriveTheTerminal(t *testing.T) {
	m, _ := setup(t)
	m.open("evil.yml")
	press(m, "ctrl+r")
	wait(t, m)
	if s := m.render(); strings.Contains(s, "\x1b]0;") || strings.Contains(s, "\x1b[2J") || strings.Contains(s, "\x07") {
		t.Fatalf("escape passed through: %q", s)
	}
}

func TestCreateRenameDelete(t *testing.T) {
	m, root := setup(t)
	press(m, "ctrl+n", "Login", "enter")
	if m.cur != "Login.yml" {
		t.Fatalf("cur %q, status %q", m.cur, m.status)
	}
	m.setFocus(focusTree)
	press(m, "f2")
	m.modalInput.SetValue("Sign in")
	press(m, "enter")
	if _, err := os.Stat(filepath.Join(root, m.cur)); err != nil || m.node(m.cur).Name != "Sign in" {
		t.Fatalf("cur %q: %v, status %q", m.cur, err, m.status)
	}
	was := m.cur
	press(m, "delete", "y")
	if _, err := os.Stat(filepath.Join(root, was)); !os.IsNotExist(err) {
		t.Fatalf("still there: %v, status %q", err, m.status)
	}
}

func TestQuitAsksAboutUnsavedEdits(t *testing.T) {
	m, _ := setup(t)
	m.setFocus(focusURL)
	press(m, "x", "ctrl+q")
	wantOnScreen(t, m, "lose unsaved changes")
	press(m, "n")
	if m.modal != nil {
		t.Fatal("still asking")
	}
}

func TestFitsTheWindow(t *testing.T) {
	m, _ := setup(t)
	press(m, "ctrl+r")
	wait(t, m)
	m.open("health.yml")
	m.url.SetValue("http://예시.example/" + strings.Repeat("긴주소", 40))
	for _, size := range [][2]int{{80, 24}, {100, 30}, {200, 60}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		lines := strings.Split(m.render(), "\n")
		if len(lines) > size[1] {
			t.Errorf("%v: %d lines:\n%s", size, len(lines), shown(m))
		}
		for i, l := range lines {
			if w := lipgloss.Width(l); w > size[0] {
				t.Errorf("%v: line %d is %d wide: %q", size, i, w, ansi.Strip(l))
			}
		}
	}
}

// click clicks the left button on the zone, dx/dy cells into it.
func click(t *testing.T, m *Model, id string, dx, dy int) {
	t.Helper()
	// Zones are stored in the background: let those of earlier frames land before forgetting them.
	time.Sleep(5 * time.Millisecond)
	m.z.Clear(id)
	m.render()
	// One zone can be stored before the rest of the frame is, and stale ones removed.
	time.Sleep(5 * time.Millisecond)
	for range 200 {
		if z := m.z.Get(id); !z.IsZero() {
			m.Update(tea.MouseClickMsg{X: z.StartX + dx, Y: z.StartY + dy, Button: tea.MouseLeft})
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("no %q on screen:\n%s", id, shown(m))
}

func TestMouse(t *testing.T) {
	m, _ := setup(t)
	click(t, m, "row:1", 2, 0)
	if m.cur != "evil.yml" {
		t.Fatalf("cur %q", m.cur)
	}
	click(t, m, "row:0", 2, 0)
	click(t, m, "tab:Headers", 1, 0)
	if m.reqTab != "Headers" {
		t.Fatalf("tab %q", m.reqTab)
	}
	click(t, m, "tab:Tests", 1, 0)
	click(t, m, "editor", 4, 0)
	press(m, "X")
	if !strings.HasPrefix(m.doc().f.Tests, "testX(") {
		t.Fatalf("typed at the wrong place: %q", m.doc().f.Tests)
	}
	click(t, m, "send", 1, 0)
	wait(t, m)
	click(t, m, "res:2", 1, 0)
	if m.resTab != 2 {
		t.Fatalf("response tab %d", m.resTab)
	}
}

func TestClickInScrolledEditorKeepsTheView(t *testing.T) {
	m, _ := setup(t)
	var b []string
	for i := range 100 {
		b = append(b, fmt.Sprintf("line %02d", i))
	}
	m.doc().f.BodyMode, m.doc().f.Body = "text", strings.Join(b, "\n")
	m.reqTab = "Body"
	m.showDoc()
	m.setFocus(focusEditor)
	for range 60 {
		press(m, "down")
	}
	top := m.ta.ScrollYOffset()
	if top == 0 {
		t.Fatal("not scrolled")
	}
	click(t, m, "editor", 2, 1)
	if m.ta.ScrollYOffset() != top || m.ta.Line() != top+1 {
		t.Fatalf("top %d -> %d, line %d", top, m.ta.ScrollYOffset(), m.ta.Line())
	}
}

func TestUnsetVariableSaysWhy(t *testing.T) {
	m, _ := setup(t)
	m.setEnv(-1)
	press(m, "ctrl+r")
	wait(t, m)
	wantOnScreen(t, m, "{{base}} has no value", "F4")
}

// pickItem clicks the i-th entry of the open dropdown.
func pickItem(t *testing.T, m *Model, i int) {
	t.Helper()
	m.render()
	if m.drop == nil {
		t.Fatal("no dropdown")
	}
	m.Update(tea.MouseClickMsg{X: m.drop.x + 2, Y: m.drop.y + 1 + i, Button: tea.MouseLeft})
}

func TestEnvironmentDropdown(t *testing.T) {
	m, _ := setup(t)
	click(t, m, "env", 2, 0)
	wantOnScreen(t, m, "✓ local", "no environment")
	pickItem(t, m, 1)
	if m.drop != nil || m.env() != "" {
		t.Fatalf("env %q", m.env())
	}
	press(m, "f4", "up", "enter")
	if m.env() != "local" {
		t.Fatalf("env %q", m.env())
	}
	press(m, "f4", "down", "esc")
	if m.drop != nil || m.env() != "local" {
		t.Fatalf("esc: env %q", m.env())
	}
}

func TestMethodAndTypeDropdowns(t *testing.T) {
	m, _ := setup(t)
	click(t, m, "method", 1, 0)
	pickItem(t, m, 1)
	if m.doc().f.Method != "POST" {
		t.Fatalf("method %q", m.doc().f.Method)
	}
	click(t, m, "mode", 1, 0)
	pickItem(t, m, 1)
	if m.doc().f.BodyMode != "json" {
		t.Fatalf("body %q", m.doc().f.BodyMode)
	}
	click(t, m, "tab:Auth", 1, 0)
	click(t, m, "mode", 1, 0)
	pickItem(t, m, 3)
	if m.doc().f.AuthMode != "bearer" || m.doc().f.Auth != "token: " {
		t.Fatalf("auth %q %q", m.doc().f.AuthMode, m.doc().f.Auth)
	}
}

func TestDropdownSwallowsClicksAndFits(t *testing.T) {
	m, _ := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	click(t, m, "env", 1, 0)
	for i, l := range strings.Split(m.render(), "\n") {
		if w := lipgloss.Width(l); w > 80 {
			t.Errorf("line %d is %d wide: %q", i, w, ansi.Strip(l))
		}
	}
	m.Update(tea.MouseClickMsg{X: 2, Y: 3, Button: tea.MouseLeft}) // a tree row behind it
	if m.drop != nil || m.cur != "health.yml" {
		t.Fatalf("open %v cur %q", m.drop != nil, m.cur)
	}
}

func TestContextMenuOpensAtTheMouse(t *testing.T) {
	m, _ := setup(t)
	click(t, m, "row:1", 3, 0)
	m.render()
	z := m.z.Get("row:1")
	m.Update(tea.MouseClickMsg{X: z.StartX + 3, Y: z.StartY, Button: tea.MouseRight})
	wantOnScreen(t, m, "New request", "Rename", "{{base}}/evil")
	if m.drop == nil || m.drop.y != z.StartY+1 {
		t.Fatalf("menu at %+v, row %d", m.drop, z.StartY)
	}
	press(m, "down", "down", "enter") // Rename
	wantOnScreen(t, m, "Rename", "{{base}}/evil", "Send ^R")
	press(m, "esc")
	click(t, m, "more", 0, 0)
	if m.drop == nil {
		t.Fatal("⋯ didn't open the menu")
	}
}
