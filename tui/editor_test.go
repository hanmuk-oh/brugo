package tui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// echo is a server that answers with what it was sent.
func echo(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"access_token":"tok-123","token_type":"Bearer","expires_in":3600}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, r.Method+" "+r.URL.RequestURI()+"\nauth="+r.Header.Get("Authorization")+"\n"+string(b))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func alt(m *Model, c rune) { m.Update(tea.KeyPressMsg{Code: c, Mod: tea.ModAlt}) }

func at80(t *testing.T, m *Model) {
	t.Helper()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
}

func fits24(t *testing.T, m *Model) {
	t.Helper()
	lines := strings.Split(m.render(), "\n")
	if len(lines) > 24 {
		t.Errorf("%d lines:\n%s", len(lines), shown(m))
	}
	for i, l := range lines {
		if w := lipgloss.Width(l); w > 80 {
			t.Errorf("line %d is %d wide:\n%s", i, w, shown(m))
		}
	}
}

func TestEveryTabFitsAndCanBeClicked(t *testing.T) {
	m, _ := setup(t)
	at80(t, m)
	for _, name := range m.tabs() {
		click(t, m, "tab:"+name, 0, 0)
		if m.reqTab != name {
			t.Fatalf("%s: on %s", name, m.reqTab)
		}
		fits24(t, m)
	}
	m.doc().f.BodyMode = "graphql"
	for _, name := range m.tabs() {
		m.setTab(name)
		m.render()
		wantOnScreen(t, m, "Send ^R")
		fits24(t, m)
	}
}

func TestParamsTable(t *testing.T) {
	m, root := setup(t)
	at80(t, m)
	click(t, m, "tab:Params", 0, 0)
	click(t, m, "kvadd", 0, 0)
	press(m, "q", "enter", "one two", "enter", "z", "enter", "2")
	if m.url.Value() != "{{base}}/health?q=one two&z=2" {
		t.Fatalf("url %q, params %q", m.url.Value(), m.doc().f.Params)
	}
	wantOnScreen(t, m, "[x] q", "Value", "+ Add row")
	click(t, m, "kvon0", 1, 0)
	if m.url.Value() != "{{base}}/health?z=2" || m.doc().f.Params != "//q: one two\nz: 2" {
		t.Fatalf("off: url %q, params %q", m.url.Value(), m.doc().f.Params)
	}
	click(t, m, "kvdel1", 0, 0)
	if m.url.Value() != "{{base}}/health" || m.doc().f.Params != "//q: one two" {
		t.Fatalf("delete: url %q, params %q", m.url.Value(), m.doc().f.Params)
	}
	// The URL drives the table, path parameters in a section of their own.
	click(t, m, "url", 0, 0)
	m.url.CursorEnd()
	press(m, "/:id?k=v")
	wantOnScreen(t, m, "Path params", ":id", "k")
	m.setFocus(focusEditor)
	m.ed.table.row, m.ed.table.col = 2, 1
	press(m, "42")
	press(m, "ctrl+s")
	if got := read(t, root, "health.yml"); !strings.Contains(got, "42") || !strings.Contains(got, "one two") || !strings.Contains(got, "k=v") {
		t.Fatalf("%q\n%s", m.status, got)
	}
	// Bulk edit and back.
	click(t, m, "bulk", 1, 0)
	wantOnScreen(t, m, "//q: one two", "/id: 42", "Table")
	click(t, m, "bulk", 1, 0)
	wantOnScreen(t, m, "Bulk edit", "Path params")
	fits24(t, m)
}

func TestVarsAssertDocsAndSettingsAreSavedAndUsed(t *testing.T) {
	m, root := setup(t)
	at80(t, m)
	m.setTab("Vars")
	m.setFocus(focusEditor)
	press(m, "v", "enter", "7")
	click(t, m, "mode", 1, 0)
	pickItem(t, m, 1)
	m.setFocus(focusEditor)
	press(m, "got", "enter", "res.status")
	m.setTab("Assert")
	m.setFocus(focusEditor)
	press(m, "res.status", "enter", "eq 200")
	m.setTab("Docs")
	press(m, "Read me")
	m.setTab("Settings")
	click(t, m, "form:0", labelWidth, 0) // URL encoding off
	click(t, m, "form:3", labelWidth, 0)
	for range 10 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	press(m, "5000", "down", "smoke, fast")
	fits24(t, m)
	m.setFocus(focusURL)
	m.url.CursorEnd()
	press(m, "?v={{v}}", "ctrl+r")
	wait(t, m)
	wantOnScreen(t, m, "v=7", "2/2 passed")
	press(m, "ctrl+s")
	got := read(t, root, "health.yml")
	for _, want := range []string{"v={{v}}", "res.status", "eq", "Read me", "encodeUrl: false", "timeout: 5000", "smoke", "fast", "got", "expect(res.getStatus())"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q missing: %q\n%s", want, m.status, got)
		}
	}
	m.setTab("Settings")
	m.doc().f.Tags = "bad,tag!"
	press(m, "ctrl+s")
	if !strings.Contains(m.status, "tags use") {
		t.Fatalf("%q", m.status)
	}
}

func TestMultipartAndFileBodies(t *testing.T) {
	m, root := setup(t)
	at80(t, m)
	base := echo(t)
	write(t, root, "up.txt", "from the file")
	m.url.SetValue(base + "/up")
	m.doc().f.Method = "POST"
	m.setTab("Body")
	click(t, m, "mode", 1, 0)
	pickItem(t, m, 6)
	m.setFocus(focusEditor)
	press(m, "note", "enter", "hi", "enter", "doc", "enter", "@file(up.txt)")
	press(m, "ctrl+r")
	wait(t, m)
	wantOnScreen(t, m, "POST /up")
	if body := m.results[m.cur].Body; !strings.Contains(body, "hi") || !strings.Contains(body, "from the file") {
		t.Fatalf("%q", body)
	}
	press(m, "ctrl+s")
	if got := read(t, root, "health.yml"); !strings.Contains(got, "multipart") || !strings.Contains(got, "up.txt") {
		t.Fatal(got)
	}
	m.setMode("file")
	m.setFocus(focusEditor)
	press(m, "up.txt")
	press(m, "ctrl+r")
	wait(t, m)
	if body := m.results[m.cur].Body; !strings.HasSuffix(body, "from the file") {
		t.Fatalf("%q, %q", body, m.doc().f.Body)
	}
	wantOnScreen(t, m, "(•)")
	press(m, "ctrl+s")
	if got := read(t, root, "health.yml"); !strings.Contains(got, "file") || !strings.Contains(got, "selected: true") {
		t.Fatal(got)
	}
}

func TestOAuthClientCredentials(t *testing.T) {
	m, _ := setup(t)
	at80(t, m)
	base := echo(t)
	m.url.SetValue(base + "/api")
	m.setTab("Auth")
	m.setMode("oauth2")
	m.setFocus(focusEditor)
	// Grant type is a choice, the rest is typed.
	press(m, "down", base+"/token", "down", "client", "down", "s3cret")
	if v := values(m.doc().f.Auth); v["accessTokenUrl"] != base+"/token" || v["clientId"] != "client" || v["clientSecret"] != "s3cret" {
		t.Fatalf("%q", m.doc().f.Auth)
	}
	if strings.Contains(shown(m), "s3cret") {
		t.Fatal("the secret is on screen")
	}
	click(t, m, "reveal", 1, 0)
	wantOnScreen(t, m, "s3cret", "Get token")
	fits24(t, m)
	click(t, m, "tokget", 1, 0)
	waitFor(t, m, func() bool { return m.tok.busy == "" })
	if !strings.Contains(m.tok.summary, "Token held") {
		t.Fatalf("%q", m.tok.summary)
	}
	press(m, "ctrl+r")
	wait(t, m)
	wantOnScreen(t, m, "auth=Bearer tok-123")
	click(t, m, "tokclear", 1, 0)
	waitFor(t, m, func() bool { return m.tok.busy == "" })
	if m.tok.summary != "No token" {
		t.Fatalf("%q", m.tok.summary)
	}
}

func TestAuthModesAreThoseOfTheEngine(t *testing.T) {
	got := strings.Join(authModes(), " ")
	if got != "inherit none basic bearer apikey oauth2" {
		t.Fatal(got)
	}
}

func TestClone(t *testing.T) {
	m, root := setup(t)
	m.setFocus(focusTree)
	press(m, "ctrl+p", ">clone", "enter")
	if m.cur != "Health copy.yml" {
		t.Fatalf("cur %q, %q", m.cur, m.status)
	}
	write(t, root, "api/folder.yml", "info:\n  name: api\n  type: folder\n")
	write(t, root, "api/ping.yml", "info:\n  name: Ping\n  type: http\n\nhttp:\n  method: GET\n  url: x\n")
	m.reloadAll()
	m.clone("api")
	if _, err := os.Stat(filepath.Join(root, "api copy", "ping.yml")); err != nil {
		t.Fatal(err, m.status)
	}
}

func TestGenerateCode(t *testing.T) {
	m, _ := setup(t)
	at80(t, m)
	m.Update(tea.KeyPressMsg{Code: tea.KeyF10})
	wantOnScreen(t, m, "Generate code", "curl --request GET", "/health", "Copy c")
	click(t, m, "lang:2", 0, 0)
	wantOnScreen(t, m, "import requests")
	fits24(t, m)
	press(m, "c")
	if m.status != "Copied the code" {
		t.Fatal(m.status)
	}
	press(m, "esc")
	if m.screen != nil {
		t.Fatal("still open")
	}
}

func TestVariableCompletion(t *testing.T) {
	m, root := setup(t)
	write(t, root, ".env", "API_KEY=hidden-value\n")
	at80(t, m)
	m.setFocus(focusURL)
	m.url.SetValue("")
	press(m, "{", "{")
	if !m.completing() {
		t.Fatal("no list")
	}
	wantOnScreen(t, m, "base", "env")
	fits24(t, m)
	press(m, "ba", "enter")
	if m.url.Value() != "{{base}}" || m.doc().f.URL != "{{base}}" {
		t.Fatalf("%q", m.url.Value())
	}
	press(m, "{", "{", "API")
	wantOnScreen(t, m, "process.env.API_KEY")
	if strings.Contains(shown(m), "hidden-value") {
		t.Fatal("a .env value is on screen")
	}
	press(m, "esc")
	if m.completing() {
		t.Fatal("still open")
	}
	// Ctrl+Space and the mouse, in an editor.
	m.setTab("Docs")
	m.setFocus(focusEditor)
	press(m, "see ")
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModCtrl})
	if !m.completing() {
		t.Fatal("no list on ctrl+space")
	}
	m.render()
	m.Update(tea.MouseClickMsg{X: m.comp.x + 2, Y: m.comp.y + 1, Button: tea.MouseLeft})
	if m.doc().f.Docs != "see {{base}}" {
		t.Fatalf("%q", m.doc().f.Docs)
	}
	// And in a table cell.
	m.setTab("Headers")
	m.setFocus(focusEditor)
	press(m, "x-a", "enter", "{", "{", "bas", "tab")
	if m.doc().f.Headers != "x-a: {{base}}" {
		t.Fatalf("%q", m.doc().f.Headers)
	}
}

func TestScriptCompletion(t *testing.T) {
	m, _ := setup(t)
	at80(t, m)
	press(m, "ctrl+r")
	wait(t, m)
	m.setTab("Pre")
	m.setFocus(focusEditor)
	press(m, "bru.setEnvV")
	wantOnScreen(t, m, "setEnvVar(")
	fits24(t, m)
	press(m, "enter")
	if m.doc().f.Pre != `bru.setEnvVar("name", "value")` || m.ta.SelectedText() != "name" {
		t.Fatalf("%q selected %q", m.doc().f.Pre, m.ta.SelectedText())
	}
	press(m, "k") // typing replaces the placeholder
	if m.doc().f.Pre != `bru.setEnvVar("k", "value")` {
		t.Fatalf("%q", m.doc().f.Pre)
	}
	// The response's keys in tests.
	m.doc().f.Tests = ""
	m.setTab("Tests")
	m.setFocus(focusEditor)
	press(m, "res.body.sta")
	press(m, "tab")
	if m.doc().f.Tests != "res.body.status" {
		t.Fatalf("%q", m.doc().f.Tests)
	}
	// Assertion expressions in the table.
	m.setTab("Assert")
	m.setFocus(focusEditor)
	press(m, "res.getSt")
	if m.completing() {
		t.Fatal("calls are not for assertions")
	}
}

func TestUndoRedo(t *testing.T) {
	m, _ := setup(t)
	m.setTab("Docs")
	m.setFocus(focusEditor)
	press(m, "one two")
	press(m, "ctrl+z")
	if m.doc().f.Docs != "one " {
		t.Fatalf("%q", m.doc().f.Docs)
	}
	alt(m, 'z')
	if m.doc().f.Docs != "one two" {
		t.Fatalf("redo %q", m.doc().f.Docs)
	}
	m.setFocus(focusURL)
	press(m, "?a", "ctrl+z")
	if m.url.Value() != "{{base}}/health" || m.doc().dirty() && m.doc().f.URL != "{{base}}/health" {
		t.Fatalf("url %q", m.url.Value())
	}
	m.setTab("Headers")
	m.setFocus(focusEditor)
	press(m, "h", "ctrl+z")
	if m.doc().f.Headers != "" {
		t.Fatalf("table %q", m.doc().f.Headers)
	}
}

func TestMouseDragSelects(t *testing.T) {
	m, _ := setup(t)
	at80(t, m)
	m.setTab("Docs")
	m.doc().f.Docs = "hello world"
	m.showDoc()
	m.setFocus(focusEditor)
	x, y := m.editorOrigin()
	click(t, m, "editor", 0, 0)
	m.Update(tea.MouseMotionMsg{X: x + 5, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: x + 5, Y: y, Button: tea.MouseLeft})
	if m.ta.SelectedText() != "hello" {
		t.Fatalf("%q", m.ta.SelectedText())
	}
	press(m, "ctrl+y")
	if m.status != "Copied the selection" {
		t.Fatal(m.status)
	}
	press(m, "J")
	if m.doc().f.Docs != "J world" {
		t.Fatalf("%q", m.doc().f.Docs)
	}
}

func TestCollectionSettingsUseTablesAndCompletion(t *testing.T) {
	m, root := setup(t)
	at80(t, m)
	press(m, "ctrl+p", ">collection settings", "enter")
	s := m.pane
	press(m, "x-env", "enter", "{", "{", "bas", "enter")
	if s.now.text[0] != "x-env: {{base}}" {
		t.Fatalf("%q", s.now.text[0])
	}
	wantOnScreen(t, m, "[x] x-env", "+ Add row", "Bulk edit")
	click(t, m, "setkvon0", 1, 0)
	click(t, m, "setbulk", 1, 0)
	wantOnScreen(t, m, "//x-env: {{base}}", "Table")
	click(t, m, "setbulk", 1, 0)
	s.setTab("Pre")
	press(m, "bru.setV", "enter")
	s.commit()
	if s.now.text[4] != `bru.setVar("name", "value")` {
		t.Fatalf("%q", s.now.text[4])
	}
	press(m, "ctrl+z")
	s.commit()
	if s.now.text[4] != "bru.setV" {
		t.Fatalf("undo %q", s.now.text[4])
	}
	s.setTab("Auth")
	click(t, m, "setmode", 1, 0)
	wantOnScreen(t, m, "oauth2")
	pickItem(t, m, 4)
	wantOnScreen(t, m, "Grant Type", "Access Token URL")
	fits24(t, m)
	press(m, "down", "http://t/token", "ctrl+s")
	got := read(t, root, "opencollection.yml")
	for _, want := range []string{"x-env", "oauth2", "http://t/token", "bru.setV"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q missing: %q\n%s", want, m.status, got)
		}
	}
}

// waitFor feeds the model what is posted until ok.
func waitFor(t *testing.T, m *Model, ok func() bool) {
	t.Helper()
	for !ok() {
		select {
		case msg := <-m.events:
			m.Update(msg)
		case <-time.After(10 * time.Second):
			t.Fatal("no answer")
		}
	}
}
