package ui

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/io/key"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// open selects rel and waits until its editor is loaded.
func (h *harness) open(t *testing.T, rel string) *page {
	t.Helper()
	h.u.selected = rel
	h.frame()
	h.u.waitOps()
	h.frame()
	p := h.u.pageFor(rel)
	if p == nil || p.draft == nil {
		t.Fatalf("no editor for %q: %+v %s", rel, p, h.u.summary)
	}
	return p
}

func newLiveRequest(t *testing.T) (*harness, *page) {
	t.Helper()
	h := liveHarness(t)
	h.u.newRequest("")
	h.answer("Ping")
	return h, h.open(t, "Ping.yml")
}

func read(t *testing.T, path ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestURLAndParamsStayInSync(t *testing.T) {
	h, p := newLiveRequest(t)
	d := p.draft
	d.url.SetText("http://x/users/:id?a=1&b=2")
	h.frame()
	if len(d.params) != 2 || len(d.pathParams) != 1 || d.pathParams[0].key.Text() != "id" {
		t.Fatalf("from URL: %d query, %d path", len(d.params), len(d.pathParams))
	}
	d.params[0].val.SetText("9")
	h.frame()
	if got := d.url.Text(); got != "http://x/users/:id?a=9&b=2" {
		t.Fatalf("row edit: %s", got)
	}
	d.params[1].on.Value = false
	h.frame()
	if got := d.url.Text(); got != "http://x/users/:id?a=9" {
		t.Fatalf("unticked row: %s", got)
	}
	d.params = d.params[1:]
	h.frame()
	if got := d.url.Text(); got != "http://x/users/:id" {
		t.Fatalf("deleted row: %s", got)
	}
}

func TestEditSaveReload(t *testing.T) {
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	if d.dirty || u.unsaved() != 0 {
		t.Fatal("a freshly opened request is not dirty")
	}
	d.method = "POST"
	d.url.SetText("http://x/items?q=1")
	d.headers = append(d.headers, newRow("X-Test", "yes", true, nil))
	d.setBodyMode("json")
	d.body.SetText(`{"a":1}`)
	d.authMode = "bearer"
	d.auth["bearer.token"].SetText("{{token}}")
	d.preVars = append(d.preVars, newRow("who", "me", true, nil))
	d.asserts = append(d.asserts, newRow("res.status", "eq 200", true, nil))
	d.tests.SetText("test(\"ok\", () => {});")
	d.docs.SetText("# Ping")
	d.follow.Value = false
	d.timeout.SetText("1500")
	h.frame()
	if u.unsaved() != 1 {
		t.Fatal("edits must mark the tab unsaved")
	}
	h.press("S", key.ModShortcut)
	u.waitOps()
	h.frame()
	if d.dirty {
		t.Fatalf("still dirty after save: %s", u.summary)
	}
	file := read(t, u.col.Root, "Ping.yml")
	for _, want := range []string{"POST", "http://x/items?q=1", "X-Test", `{"a":1}`, "{{token}}", "who", "res.status", "test(", "# Ping", "1500"} {
		if !strings.Contains(file, want) {
			t.Errorf("file is missing %q:\n%s", want, file)
		}
	}

	u.pages = nil
	d = h.open(t, "Ping.yml").draft
	if d.method != "POST" || d.bodyMode != "json" || d.authMode != "bearer" || d.follow.Value ||
		d.timeout.Text() != "1500" || len(d.preVars) != 1 || len(d.asserts) != 1 || len(d.params) != 1 || d.dirty {
		t.Fatalf("reloaded: %s %s %s follow=%v timeout=%q dirty=%v", d.method, d.bodyMode, d.authMode, d.follow.Value, d.timeout.Text(), d.dirty)
	}
}

func TestFolderAndCollectionSettings(t *testing.T) {
	h := liveHarness(t)
	u := h.u
	u.newFolder("")
	h.answer("Users")
	for _, c := range []struct{ key, file string }{{"Users", "Users/folder.yml"}, {collectionSel, "opencollection.yml"}} {
		d := h.open(t, c.key).draft
		d.headers = append(d.headers, newRow("X-From", "settings", true, nil))
		d.docs.SetText("about this")
		h.press("S", key.ModShortcut)
		u.waitOps()
		file := read(t, u.col.Root, filepath.FromSlash(c.file))
		if !strings.Contains(file, "X-From") || !strings.Contains(file, "about this") {
			t.Errorf("%s not saved (%s):\n%s", c.file, u.summary, file)
		}
	}
}

func TestSendUsesUnsavedEdits(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		io.WriteString(w, r.Method+" "+r.URL.Path+" "+r.Header.Get("X-Test")+" "+string(b))
	}))
	defer srv.Close()
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	d.method = "PUT"
	d.url.SetText(srv.URL + "/unsaved")
	d.headers = append(d.headers, newRow("X-Test", "hdr", true, nil))
	d.setBodyMode("text")
	d.body.SetText("payload")
	h.frame()
	h.press(key.NameReturn, key.ModShortcut)
	h.u.WaitRun()
	h.frame()
	r := u.results["Ping.yml"]
	if r == nil || string(r.Body) != "PUT /unsaved hdr payload" {
		t.Fatalf("result: %+v (%s)", r, u.summary)
	}
	if strings.Contains(read(t, u.col.Root, "Ping.yml"), "unsaved") {
		t.Fatal("sending must not save")
	}
}

func TestTabsFollowRenameAndAskBeforeDiscarding(t *testing.T) {
	h, p := newLiveRequest(t)
	u := h.u
	p.draft.url.SetText("http://kept")
	h.frame()
	u.renameItem("Ping.yml")
	h.answer("Pong")
	h.frame()
	u.waitOps()
	h.frame()
	moved := u.pageFor("Pong.yml")
	if moved == nil || u.pageFor("Ping.yml") != nil || moved.draft == nil || moved.draft.url.Text() != "http://kept" {
		t.Fatalf("rename with unsaved edits: %+v %s", moved, u.summary)
	}

	moved.draft.url.SetText("http://dirty")
	h.press("W", key.ModShortcut)
	if u.modal == nil || u.pageFor("Pong.yml") == nil {
		t.Fatal("closing a dirty tab must ask")
	}
	h.answer("")
	if len(u.pages) != 0 {
		t.Fatalf("tab still open: %d", len(u.pages))
	}
}

func TestChangeOnDisk(t *testing.T) {
	h, p := newLiveRequest(t)
	u := h.u
	path := filepath.Join(u.col.Root, "Ping.yml")
	outside := func(url string) {
		s := read(t, path)
		s = strings.Replace(s, "url: "+urlIn(s), "url: "+url, 1)
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		u.Focus()
		h.frame()
		u.waitOps()
		h.frame()
	}
	outside("http://outside-1")
	if got := p.draft.url.Text(); got != "http://outside-1" {
		t.Fatalf("clean tab must reload, url = %q", got)
	}
	p.draft.url.SetText("http://mine")
	outside("http://outside-2")
	if p.draft.url.Text() != "http://mine" || !p.draft.diskChanged {
		t.Fatalf("dirty tab must keep edits and warn: %q %v", p.draft.url.Text(), p.draft.diskChanged)
	}
}

func urlIn(s string) string {
	_, rest, _ := strings.Cut(s, "url: ")
	line, _, _ := strings.Cut(rest, "\n")
	return line
}

func TestShotEditor(t *testing.T) {
	if _, ok := os.LookupEnv("BRUGO_SHOT"); !ok {
		t.Skip("set BRUGO_SHOT to take screenshots")
	}
	h2, p := newLiveRequest(t)
	d := p.draft
	d.method = "POST"
	d.url.SetText("http://127.0.0.1:8799/users?page=1&limit=20")
	h2.shot(t, "editor-params")
	p.section = 1
	d.setBodyMode("json")
	d.body.SetText("{\n  \"name\": \"Ada\"\n}")
	h2.shot(t, "editor-body")
	p.section = 3
	d.authMode = "basic"
	h2.shot(t, "editor-auth")
	h2.u.results["Ping.yml"] = &runner.Result{Status: 200, StatusText: "OK", DurationMs: 12, Passed: true,
		Body: `{"users":[{"id":1,"name":"Ada","admin":true,"note":null,"token":"` + strings.Repeat("abcdef", 30) + `"}],"total":1}`}
	h2.shot(t, "response-pretty")
	p.section = 2
	h2.u.cfg.Stacked = true
	h2.shot(t, "editor-stacked")
}

func TestGraphQLRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"data":{"got":%s}}`, b)
	}))
	defer srv.Close()
	h := liveHarness(t)
	u := h.u
	u.newRequest("")
	u.create.typ, u.create.method = "graphql-request", "POST"
	h.answer("Gql")
	d := h.open(t, "Gql.yml").draft
	if d.typ != "graphql-request" || d.method != "POST" || sections(d)[0].id != "query" || d.dirty {
		t.Fatalf("new GraphQL request: %s %s dirty=%v", d.typ, d.method, d.dirty)
	}
	d.url.SetText(srv.URL + "/graphql")
	d.body.SetText("query($id: ID!) { user(id: $id) { name } }")
	d.gqlVars.SetText(`{"id": 7}`)
	h.press("S", key.ModShortcut)
	u.waitOps()
	u.pages = nil
	d = h.open(t, "Gql.yml").draft
	if d.typ != "graphql-request" || !strings.Contains(d.body.Text(), "user(id: $id)") || d.gqlVars.Text() != `{"id": 7}` {
		t.Fatalf("reloaded: %s %q %q\n%s", d.typ, d.body.Text(), d.gqlVars.Text(), read(t, u.col.Root, "Gql.yml"))
	}
	h.press(key.NameReturn, key.ModShortcut)
	h.u.WaitRun()
	h.frame()
	r := u.results["Gql.yml"]
	if r == nil || !strings.Contains(r.Body, "user(id: $id)") || !strings.Contains(r.Body, `"id": 7`) {
		t.Fatalf("sent: %+v (%s)", r, u.summary)
	}
	h.shot(t, "graphql")

	d.setType("http-request")
	h.press("S", key.ModShortcut)
	u.waitOps()
	u.pages = nil
	if d = h.open(t, "Gql.yml").draft; d.typ != "http-request" || d.bodyMode != "none" {
		t.Fatalf("back to HTTP: %s %s", d.typ, d.bodyMode)
	}
}

func TestPrettify(t *testing.T) {
	got, ok := prettyJSON(`{"a":{{n}},"b":"x {{y}} z"}`)
	if want := "{\n  \"a\": {{n}},\n  \"b\": \"x {{y}} z\"\n}"; !ok || got != want {
		t.Errorf("json: %q", got)
	}
	if _, ok := prettyJSON("{nope"); ok {
		t.Error("invalid JSON must be left alone")
	}
	in := `query Q($id: ID!, $n: Int = 3) { user(id: $id, n: $n) { name, posts @skip(if: false) { id } ...F ... on Admin { role } } } fragment F on User { age }`
	want := `query Q($id: ID!, $n: Int = 3) {
  user(id: $id, n: $n) {
    name
    posts @skip(if: false) {
      id
    }
    ...F
    ... on Admin {
      role
    }
  }
}

fragment F on User {
  age
}`
	if got := prettyGraphQL(in); got != want {
		t.Errorf("graphql:\n%s", got)
	}
}

func TestTokenize(t *testing.T) {
	src := "{\"k\": \"v\", \"n\": -1.5, \"b\": true}"
	var got []string
	for _, s := range tokenize(langJSON, src) {
		if s.col != synPunct {
			got = append(got, string([]rune(src)[s.start:s.end]))
		}
	}
	if want := `"k"|"v"|"n"|-1.5|"b"|true`; strings.Join(got, "|") != want {
		t.Errorf("%v", got)
	}
	for _, lang := range []int{langJSON, langGraphQL, langJS, langXML} {
		for _, s := range []string{"\"open", "'", "`a\nb", "/* x", "<a b='", "{{", "#", "\\"} {
			end := 0
			for _, sp := range tokenize(lang, s) {
				if sp.start < end || sp.end > len([]rune(s)) {
					t.Errorf("lang %d %q: bad span %+v", lang, s, sp)
				}
				end = sp.end
			}
		}
	}
}

func TestURLSplitSkipsVariables(t *testing.T) {
	base, q := splitURL("{{host}}/a/{{?User id}}/{{#x}}?q={{?a&b=c}}&z=1#frag")
	if base != "{{host}}/a/{{?User id}}/{{#x}}" || q != "q={{?a&b=c}}&z=1" {
		t.Fatalf("%q %q", base, q)
	}
	got := parseQuery(q)
	if len(got) != 2 || got[0] != (pair{"q", "{{?a&b=c}}"}) || got[1] != (pair{"z", "1"}) {
		t.Fatalf("%+v", got)
	}
}
