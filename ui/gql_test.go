package ui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

const testSchema = `{"data":{"__schema":{
 "queryType":{"name":"Query"},"mutationType":{"name":"Mutation"},"subscriptionType":null,
 "types":[
  {"kind":"OBJECT","name":"Query","fields":[
    {"name":"user","description":"One user by id.","args":[
      {"name":"id","type":{"kind":"NON_NULL","ofType":{"kind":"SCALAR","name":"ID"}}},
      {"name":"role","description":"Only with this role.","type":{"kind":"ENUM","name":"Role"},"defaultValue":"USER"}],
     "type":{"kind":"OBJECT","name":"User"}},
    {"name":"users","args":[{"name":"filter","type":{"kind":"INPUT_OBJECT","name":"Filter"}}],
     "type":{"kind":"NON_NULL","ofType":{"kind":"LIST","ofType":{"kind":"NON_NULL","ofType":{"kind":"OBJECT","name":"User"}}}}}]},
  {"kind":"OBJECT","name":"Mutation","fields":[{"name":"deleteUser","args":[],"type":{"kind":"SCALAR","name":"Boolean"}}]},
  {"kind":"OBJECT","name":"User","description":"Somebody.","interfaces":[],"fields":[
    {"name":"id","args":[],"type":{"kind":"SCALAR","name":"ID"}},
    {"name":"name","args":[],"type":{"kind":"SCALAR","name":"String"}},
    {"name":"nickname","args":[],"type":{"kind":"SCALAR","name":"String"},"isDeprecated":true,"deprecationReason":"Use name."},
    {"name":"friends","args":[{"name":"first","type":{"kind":"SCALAR","name":"Int"}}],"type":{"kind":"LIST","ofType":{"kind":"OBJECT","name":"User"}}}]},
  {"kind":"INPUT_OBJECT","name":"Filter","inputFields":[{"name":"role","type":{"kind":"ENUM","name":"Role"}},{"name":"active","type":{"kind":"SCALAR","name":"Boolean"}}]},
  {"kind":"ENUM","name":"Role","enumValues":[{"name":"ADMIN"},{"name":"USER"}]},
  {"kind":"SCALAR","name":"ID"},{"kind":"SCALAR","name":"String"},{"kind":"SCALAR","name":"Boolean"},{"kind":"SCALAR","name":"Int"},
  {"kind":"OBJECT","name":"__Type","fields":[]}
 ]}}}`

func TestGraphQLSchemaAndDocs(t *testing.T) {
	var authorized []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		authorized = append(authorized, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "Bearer let-me-in" {
			w.WriteHeader(401)
			io.WriteString(w, `{"errors":[{"message":"who are you?"}]}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(b), "__schema") {
			io.WriteString(w, testSchema)
			return
		}
		io.WriteString(w, `{"data":{}}`)
	}))
	defer srv.Close()
	h := liveHarness(t)
	u := h.u
	u.newRequest("")
	u.create.typ, u.create.method = "graphql-request", "POST"
	h.answer("Gql")
	d := h.open(t, "Gql.yml").draft
	d.url.SetText(srv.URL + "/graphql")
	// A script that must not run for introspection, and an unsaved header that must be sent.
	d.pre.SetText(`bru.setVar("ran", "yes")`)
	d.tests.SetText(`bru.setVar("tested", "yes")`)
	d.body.SetText("query {\n  \n}")
	h.frame()

	g := u.gqlFor("Gql.yml")
	u.loadSchema(d)
	u.waitJobs()
	h.frame()
	if g.schema != nil || !strings.Contains(g.err, "401 who are you?") {
		t.Fatalf("without auth: %q", g.err)
	}
	h.click(456, 587, pointer.ButtonPrimary) // the Schema tab
	if !g.docs || u.gqlSplit.ratio > 0.4 {
		t.Fatalf("schema tab: docs=%v ratio=%v", g.docs, u.gqlSplit.ratio)
	}
	u.waitJobs() // opening the tab tries to load
	h.shot(t, "gql-error")

	d.authMode = "bearer"
	d.auth["bearer.token"].SetText("{{key}}")
	d.preVars = append(d.preVars, newRow("key", "let-me-in", true, nil))
	u.loadSchema(d)
	u.waitJobs()
	h.frame()
	if g.schema == nil {
		t.Fatalf("no schema: %s (%v)", g.err, authorized)
	}
	if len(u.vars) != 0 {
		t.Errorf("introspection ran scripts: %v", u.vars)
	}
	if strings.Contains(read(t, u.col.Root, "Gql.yml"), "__schema") {
		t.Error("introspection wrote to the request")
	}
	h.shot(t, "gql-docs-root")

	g.trail = []docRef{{Type: "Query"}}
	h.shot(t, "gql-docs-type")
	g.trail = append(g.trail, docRef{Type: "Query", Field: "user"})
	h.shot(t, "gql-docs-field")
	lines := g.schema.Page(docRef{Type: "Query", Field: "user"})
	var text []string
	for _, l := range lines {
		s := l.Head + l.Note
		for _, p := range l.Parts {
			s += p.Text
		}
		text = append(text, s)
	}
	for _, want := range []string{"user(id, role): User", "One user by id.", "ARGUMENTS", "id: ID!", "Only with this role.role: Role = USER"} {
		if !slices.Contains(text, want) {
			t.Errorf("field page lacks %q: %q", want, text)
		}
	}
	g.search.SetText("nick")
	h.shot(t, "gql-docs-search")
	if m := g.schema.Search("nick"); len(m) != 1 || m[0].To == nil || *m[0].To != (docRef{Type: "User", Field: "nickname"}) {
		t.Errorf("search: %+v", m)
	}
	g.search.SetText("")

	// Completion in the query editor.
	g.docs = false
	h.router.Source().Execute(key.FocusCmd{Tag: &d.body})
	h.frame()
	h.frame()
	d.body.SetCaret(10, 10) // the empty line of the query
	d.body.Insert("us")
	h.frame()
	u.waitOps()
	h.frame()
	if !u.complete.open || len(u.complete.items) != 2 || u.complete.items[0].Label != "user" {
		t.Fatalf("fields: open=%v %+v", u.complete.open, u.complete.items)
	}
	h.shot(t, "gql-complete")
	h.press(key.NameReturn, 0)
	if got := d.body.Text(); got != "query {\n  user\n}" {
		t.Fatalf("accept: %q", got)
	}
	d.body.Insert("(")
	h.frame()
	h.press(key.NameSpace, key.ModShortcut)
	h.typeText(" ")
	if !u.complete.open || u.complete.items[0].Insert != "id: " {
		t.Fatalf("arguments: open=%v %+v %q", u.complete.open, u.complete.items, d.body.Text())
	}
	h.shot(t, "gql-complete-args")
	h.press(key.NameTab, 0)
	if got := d.body.Text(); got != "query {\n  user(id: \n}" {
		t.Fatalf("argument: %q", got)
	}
}
