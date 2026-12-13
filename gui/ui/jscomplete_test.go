package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"
	"gioui.org/widget"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/jscomplete"
)

const sampleBody = `{"name":"Ada","items":[{"id":1}],"content-type":"x","user":{"id":7}}`

func testContext(mode string) jscomplete.Context {
	c := jscomplete.Context{Mode: mode, Headers: []string{"content-type", "date"}}
	json.Unmarshal([]byte(sampleBody), &c.Body)
	return c
}

func labels(list []suggestion) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = s.Label
	}
	return out
}

// Every insertion offered is run in bru's sandbox: an assertion may fail, but nothing may be
// unknown or throw.
func TestSuggestionsRunInBru(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, sampleBody)
	}))
	t.Cleanup(srv.Close)
	h, p := newLiveRequest(t)
	d := p.draft

	script := func(mode string) (string, int) {
		c := testContext(mode)
		var code []string
		add := func(receiver string, list []jscomplete.Suggestion) {
			for _, s := range list {
				text := receiver + s.Insert
				if receiver != "" && s.Back == 0 {
					text = receiver + "." + s.Insert
				}
				text = strings.ReplaceAll(text, jscomplete.SelMark, "")
				if s.Label == "runner" || strings.Contains(text, "runRequest") {
					continue // needs what follows it, or an existing request
				}
				if strings.Contains(text, "skipRequest") && mode == jscomplete.ModePre {
					text = "expect(typeof bru.runner.skipRequest).to.equal(\"function\")"
				}
				code = append(code, text)
			}
		}
		add("", jscomplete.TopLevel(c))
		for _, chain := range []string{"req", "bru", "bru runner", "console", "assert", "res", "res body",
			"res body items", "res body user", "res headers", "res getBody ()"} {
			segs := strings.Fields(chain)
			receiver := strings.ReplaceAll(strings.Join(segs, "."), ".()", "()")
			add(receiver, jscomplete.MembersOf(c, segs))
		}
		// Every word of a chai chain after every word it may follow.
		seen := map[string]bool{}
		var walk func(text string, words []string)
		walk = func(text string, words []string) {
			last := ""
			if len(words) > 0 {
				last = words[len(words)-1]
			}
			if seen[last] {
				return
			}
			seen[last] = true
			for _, x := range jscomplete.ChainMembers(words) {
				next := text + "." + strings.ReplaceAll(x.Insert, jscomplete.SelMark, "")
				word, _, call := strings.Cut(x.Insert, "(")
				code = append(code, next)
				switch {
				case strings.HasPrefix(x.Insert, "to."):
				case call:
					walk(next, append(slices.Clone(words), word, "()"))
				default:
					walk(next, append(slices.Clone(words), word))
				}
			}
		}
		walk("expect(res.body)", nil)
		if mode == jscomplete.ModePre {
			for i := range code {
				code[i] = strings.ReplaceAll(code[i], "expect(res.body)", "expect(req.getUrl())")
			}
		}
		for _, e := range jscomplete.PostmanNames() {
			name := []rune(e)
			got, ok := jscomplete.Suggest(c, name, len(name), true)
			if ok {
				add("", got.Items[:1])
			}
		}
		for _, name := range []string{"pm.test", "pm.expect"} {
			got, ok := jscomplete.Suggest(c, []rune(name), len(name), true)
			if !ok {
				t.Fatalf("%s: nothing", name)
			}
			add("", got.Items[len(got.Items)-1:])
		}
		// There is no pm in the sandbox: this is why its names are translated.
		code = append(code, `expect(typeof pm).to.equal("undefined")`, `expect(typeof postman).to.equal("undefined")`)
		var b strings.Builder
		for i, line := range code {
			if strings.HasPrefix(line, "test(") {
				fmt.Fprintf(&b, "%s\n", line)
				continue
			}
			fmt.Fprintf(&b, "test(%q, function () {\n  try {\n    %s;\n  } catch (e) {\n    if (e.name !== \"AssertionError\") throw new Error(%q + \": \" + e.message);\n  }\n});\n",
				fmt.Sprint(i), line, line)
		}
		return b.String(), len(code)
	}

	for _, mode := range []string{jscomplete.ModePre, jscomplete.ModeTests, jscomplete.ModePost} {
		src, n := script(mode)
		ed := map[string]*widget.Editor{jscomplete.ModePre: &d.pre, jscomplete.ModePost: &d.post, jscomplete.ModeTests: &d.tests}[mode]
		d.pre.SetText("")
		d.post.SetText("")
		d.tests.SetText("")
		ed.SetText(src)
		r := h.send(t, p, srv.URL)
		if r == nil || r.Error != "" || r.Status != 200 {
			t.Fatalf("%s: %+v", mode, r)
		}
		if len(r.Checks) < n {
			t.Errorf("%s: %d results for %d Suggestions", mode, len(r.Checks), n)
		}
		for _, c := range r.Checks {
			// The made-up chains may fail an assertion outside the wrapper (snippets).
			if !c.Pass && !strings.Contains(c.Msg, "expected") {
				t.Errorf("%s: %s", mode, c.Msg)
			}
		}
		t.Logf("%s: %d Suggestions ran", mode, n)
	}

	// The assertion expressions.
	d.pre.SetText("")
	d.post.SetText("")
	d.tests.SetText("")
	c := testContext(jscomplete.ModeAssert)
	var exprs []string
	for _, s := range jscomplete.TopLevel(c) {
		exprs = append(exprs, s.Insert)
	}
	for _, chain := range []string{"res", "req", "res body", "res body user", "res headers"} {
		for _, s := range jscomplete.MembersOf(c, strings.Fields(chain)) {
			if strings.Contains(s.Insert, jscomplete.SelMark) {
				continue
			}
			receiver := strings.ReplaceAll(chain, " ", ".")
			if s.Back == 0 {
				receiver += "."
			}
			exprs = append(exprs, receiver+s.Insert)
		}
	}
	for _, x := range exprs {
		if x == `res.headers["content-type"]` || x == "res.headers.date" || !strings.HasPrefix(x, "req.body") {
			d.asserts = append(d.asserts, newRow(x, "isDefined", true, nil))
		}
	}
	r := h.send(t, p, srv.URL)
	if r == nil || len(r.Checks) != len(d.asserts) {
		t.Fatalf("assertions: %d rows, %+v", len(d.asserts), r)
	}
	for _, c := range r.Checks {
		if !c.Pass {
			t.Errorf("assert: %s", c.Msg)
		}
	}
}

// focusOn puts the keyboard in ed with the caret at the end.
func (h *harness) focusOn(ed *widget.Editor) {
	h.frame()
	h.router.Source().Execute(key.FocusCmd{Tag: ed})
	ed.SetCaret(ed.Len(), ed.Len())
	h.frame()
	h.frame()
}

// write inserts into the focused editor, as typing does.
func (h *harness) write(ed *widget.Editor, s string) {
	ed.Insert(s)
	h.frame()
	h.u.waitOps()
	h.frame()
}

func TestCodeCompletionInEditors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, sampleBody)
	}))
	t.Cleanup(srv.Close)
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	h.send(t, p, srv.URL)
	section := func(id string) {
		t.Helper()
		page := u.pageFor(u.selected)
		page.section = slices.IndexFunc(sections(page.draft), func(s section) bool { return s.id == id })
		h.frame()
	}

	section("tests")
	h.focusOn(&d.tests)
	h.write(&d.tests, "pm.response.to.have.status(200)")
	if !u.complete.open {
		t.Fatal("no list after a pm expression")
	}
	h.shot(t, "code-pm")
	h.press(key.NameReturn, 0)
	if got := d.tests.Text(); got != "expect(res.getStatus()).to.equal(200)" || u.complete.open {
		t.Fatalf("pm: %q open=%v", got, u.complete.open)
	}

	// A snippet keeps the line's indentation and selects its placeholder.
	d.tests.SetText("if (true) {\n  ")
	h.focusOn(&d.tests)
	h.write(&d.tests, "test")
	h.press(key.NameTab, 0)
	want := "if (true) {\n  test(\"name\", function () {\n    \n  });"
	if got := d.tests.Text(); got != want || d.tests.SelectedText() != "name" {
		t.Fatalf("snippet: %q selected %q", got, d.tests.SelectedText())
	}

	d.tests.SetText("")
	h.focusOn(&d.tests)
	h.write(&d.tests, "res.body.")
	h.shot(t, "code-body")
	if !u.complete.open || u.complete.items[0].Insert != `["content-type"]` {
		t.Fatalf("body keys: %v", labels(u.complete.items))
	}
	h.press(key.NameReturn, 0)
	if got := d.tests.Text(); got != `res.body["content-type"]` {
		t.Fatalf("bracket key: %q", got)
	}

	// The arrows move through the code without opening anything.
	d.tests.SetText("res.\nx")
	h.focusOn(&d.tests)
	d.tests.SetCaret(4, 4)
	h.frame()
	h.frame()
	if u.complete.open {
		t.Fatal("moving the caret must not open the list")
	}
	h.press(key.NameSpace, key.ModShortcut)
	u.waitOps()
	h.frame()
	if !u.complete.open || u.complete.items[0].Label != "status" {
		t.Fatalf("Ctrl+Space: %v", labels(u.complete.items))
	}
	h.press(key.NameEscape, 0)

	section("script")
	h.focusOn(&d.post)
	h.write(&d.post, "bru.setEnv")
	h.press(key.NameReturn, 0)
	if got := d.post.Text(); got != `bru.setEnvVar("name", "value")` || d.post.SelectedText() != "name" {
		t.Fatalf("post script: %q", got)
	}

	section("assert")
	d.asserts = []*kvRow{newRow("", "eq 200", true, nil)}
	h.focusOn(&d.asserts[0].key)
	h.write(&d.asserts[0].key, "res.body.us")
	h.shot(t, "code-assert")
	h.press(key.NameReturn, 0)
	if got := d.asserts[0].key.Text(); got != "res.body.user" {
		t.Fatalf("assert: %q", got)
	}

	// Folder and collection settings use the same editors.
	for _, key_ := range []string{collectionSel, "folder"} {
		if key_ == "folder" {
			u.newFolder("")
			h.answer("Users")
			key_ = "Users"
		}
		u.selected = key_
		h.frame()
		u.waitOps()
		h.frame()
		page := u.pageFor(key_)
		if page == nil || page.draft == nil {
			t.Fatalf("no settings page for %q", key_)
		}
		section("tests")
		h.focusOn(&page.draft.tests)
		h.write(&page.draft.tests, "res.getSt")
		if !u.complete.open {
			t.Fatalf("%q: no completion in its tests", key_)
		}
		h.press(key.NameReturn, 0)
		if got := page.draft.tests.Text(); got != "res.getStatus()" {
			t.Fatalf("%q: %q", key_, got)
		}
	}
}

func TestNewline(t *testing.T) {
	for _, c := range []struct{ in, want string }{ // | is the caret
		{"abc|", "abc\n|"},
		{"  abc|", "  abc\n  |"},
		{"  if (x) {|", "  if (x) {\n    |"},
		{"a = [|", "a = [\n  |"},
		{"f(|", "f(\n  |"},
		{"  x = {|}", "  x = {\n    |\n  }"},
		{"{  |  }", "{  \n  |\n}"},
		{"(|]", "(\n  |]"},
		{"\tif {|}", "\tif {\n\t\t|\n\t}"},
		{"  a|   b", "  a\n  |b"},
		{"  |a", "  \n  |a"},
		{"|", "\n|"},
	} {
		at := len([]rune(c.in[:strings.Index(c.in, "|")]))
		text := []rune(strings.Replace(c.in, "|", "", 1))
		to, insert, caret := newline(text, at, at)
		out := []rune(string(text[:at]) + insert + string(text[to:]))
		if got := string(out[:at+caret]) + "|" + string(out[at+caret:]); got != c.want {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
	}
}

func TestAutoIndentInEditor(t *testing.T) {
	h, p := newLiveRequest(t)
	d := p.draft
	p.section = slices.IndexFunc(sections(d), func(s section) bool { return s.id == "tests" })
	d.tests.SetText("")
	h.focusOn(&d.tests)
	h.write(&d.tests, "test(x, () => {}")
	d.tests.SetCaret(d.tests.Len()-1, d.tests.Len()-1)
	h.press(key.NameReturn, 0)
	if got := d.tests.Text(); got != "test(x, () => {\n  \n}" {
		t.Fatalf("between braces: %q", got)
	}
	h.write(&d.tests, "a")
	h.press(key.NameReturn, key.ModShift)
	if got := d.tests.Text(); got != "test(x, () => {\n  a\n  \n}" {
		t.Fatalf("keeps the indentation: %q", got)
	}
	h.press("Z", key.ModShortcut)
	if got := d.tests.Text(); got != "test(x, () => {\n  a\n}" {
		t.Fatalf("undo: %q", got)
	}
	h.press("Z", key.ModShortcut)
	h.press("Z", key.ModShortcut)
	if got := d.tests.Text(); got != "test(x, () => {}" {
		t.Fatalf("undo of Enter between braces is one step: %q", got)
	}
	h.press("Z", key.ModShortcut|key.ModShift)
	if got := d.tests.Text(); got != "test(x, () => {\n  \n}" {
		t.Fatalf("redo: %q", got)
	}
}

func TestDotEnvKeys(t *testing.T) {
	dir := t.TempDir()
	env := "# c\r\nA=1\r\nexport B = 'two'\r\nC: three\r\nEMPTY=\r\nD=4\r\nKEY=\"-----\r\nHIDDEN=inside\r\n-----\"\r\n  E.f-g=`x\r\ny=z`\r\nA=again\r\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(collection.DotEnvKeys(dir), " "); got != "A B C D E.f-g EMPTY KEY" {
		t.Errorf("keys: %s", got)
	}
}

func TestProcessEnvInEnvironmentValues(t *testing.T) {
	got := make(chan http.Header, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got <- r.Header }))
	t.Cleanup(srv.Close)
	h, p := newLiveRequest(t)
	u := h.u
	root := u.col.Root
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("API_HOST=hidden-value-1\nOTHER=hidden-value-2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	u.engine.Call("dotenv", nil)
	u.openEnvs()
	u.newEnv()
	h.answer("dev")
	u.waitOps()
	h.frame()
	row := newEnvRow("host", "", true, false)
	u.envs.draft.rows = append(u.envs.draft.rows, row)

	for typed, want := range map[string]string{
		"{{process.env.":     "{{process.env.API_HOST}}",
		"x {{process.env.OT": "x {{process.env.OTHER}}",
		"process.env.AP":     "{{process.env.API_HOST}}",
	} {
		row.val.SetText("")
		h.focusOn(&row.val)
		h.write(&row.val, typed)
		if !u.complete.open {
			t.Fatalf("%q: no list", typed)
		}
		for _, s := range u.complete.items {
			if strings.Contains(s.Label+s.Detail+s.Insert, "hidden-value") {
				t.Fatalf("%q: a .env value in the list: %+v", typed, s)
			}
		}
		h.shot(t, "env-process")
		h.press(key.NameReturn, 0)
		if got := row.val.Text(); got != want {
			t.Fatalf("%q: %q, want %q", typed, got, want)
		}
	}

	// What is inserted is what bru fills in.
	row.val.SetText("{{process.env.API_HOST}}")
	h.frame()
	u.saveEnv()
	u.waitOps()
	u.closeEnvs()
	u.envIdx = slices.Index(u.col.Envs, "dev")
	u.engine.SetEnv("dev")
	p.draft.headers = append(p.draft.headers, newRow("x-host", "{{host}}", true, nil))
	h.send(t, p, srv.URL)
	if v := (<-got).Get("x-host"); v != "hidden-value-1" {
		t.Fatalf("interpolated: %q", v)
	}
}
