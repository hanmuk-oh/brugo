package tui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

const testSchema = `{"data":{"__schema":{
 "queryType":{"name":"Query"},"mutationType":null,"subscriptionType":null,
 "types":[
  {"kind":"OBJECT","name":"Query","fields":[
    {"name":"user","description":"One user by id.","args":[
      {"name":"id","type":{"kind":"NON_NULL","ofType":{"kind":"SCALAR","name":"ID"}}}],
     "type":{"kind":"OBJECT","name":"User"}},
    {"name":"users","args":[],"type":{"kind":"LIST","ofType":{"kind":"OBJECT","name":"User"}}}]},
  {"kind":"OBJECT","name":"User","description":"Somebody.","fields":[
    {"name":"id","args":[],"type":{"kind":"SCALAR","name":"ID"}},
    {"name":"nickname","args":[],"type":{"kind":"SCALAR","name":"String"},"isDeprecated":true,"deprecationReason":"Gone."}]},
  {"kind":"SCALAR","name":"ID"},{"kind":"SCALAR","name":"String"}
 ]}}}`

func gqlSetup(t *testing.T) *Model {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer let-me-in" {
			w.WriteHeader(401)
			io.WriteString(w, `{"errors":[{"message":"who are you?"}]}`)
			return
		}
		if strings.Contains(string(b), "__schema") {
			io.WriteString(w, testSchema)
			return
		}
		io.WriteString(w, `{"data":{"said":`+string(b)+`}}`)
	}))
	t.Cleanup(srv.Close)
	m, root := setup(t)
	write(t, root, "environments/local.yml", "name: local\nvariables:\n  - name: gql\n    value: "+srv.URL+"\n  - name: key\n    value: let-me-in\n")
	write(t, root, "gql.yml", "info:\n  name: Gql\n  type: graphql\n  seq: 3\n\ngraphql:\n  method: POST\n  url: \"{{gql}}\"\n  auth:\n    type: bearer\n    token: \"{{key}}\"\n")
	m.reloadAll()
	m.eng.SetEnv("local")
	m.open("gql.yml")
	if m.doc() == nil || m.doc().f.BodyMode != "graphql" {
		t.Fatalf("not a GraphQL request: %q %s", m.cur, m.status)
	}
	at80(t, m)
	m.setTab("Body")
	m.setFocus(focusEditor)
	return m
}

func loaded(t *testing.T, m *Model) {
	t.Helper()
	waitFor(t, m, func() bool { g := m.gqlState(); return !g.loading })
}

func TestGraphQLSchemaLoadAndComplete(t *testing.T) {
	m := gqlSetup(t)
	wantOnScreen(t, m, "Schema", "Docs")
	fits24(t, m)
	click(t, m, "gqlload", 1, 0)
	loaded(t, m)
	if g := m.gqlState(); g.schema == nil {
		t.Fatalf("no schema: %q", g.err)
	}
	press(m, "{", "enter", "us")
	if !m.completing() || len(m.comp.items) != 2 || m.comp.items[0].Label != "user" {
		t.Fatalf("fields: %+v\n%s", m.comp, shown(m))
	}
	fits24(t, m)
	press(m, "enter")
	if got := m.doc().f.Body; got != "{\nuser" {
		t.Fatalf("accept: %q", got)
	}
	press(m, "(")
	key(m, tea.KeySpace, tea.ModCtrl)
	if !m.completing() || m.comp.items[0].Insert != "id: " {
		t.Fatalf("arguments: %+v", m.comp)
	}
	press(m, "tab")
	if got := m.doc().f.Body; got != "{\nuser(id: " {
		t.Fatalf("argument: %q", got)
	}
	// {{variables}} are still what follows two braces.
	press(m, "{{ke")
	if !m.completing() || m.comp.items[0].Label != "key" {
		t.Fatalf("variables: %+v", m.comp)
	}
}

func TestGraphQLDocs(t *testing.T) {
	m := gqlSetup(t)
	press(m, "{")
	key(m, 's', tea.ModAlt) // opens the docs, loading the schema
	loaded(t, m)
	wantOnScreen(t, m, "ROOT TYPES", "Query", "ALL TYPES")
	fits24(t, m)
	press(m, "enter")
	wantOnScreen(t, m, "FIELDS", "user(id): User")
	press(m, "enter")
	wantOnScreen(t, m, "Query.user", "ARGUMENTS", "id: ID!", "One user by id.")
	key(m, tea.KeyBackspace, 0)
	wantOnScreen(t, m, "users: [User]")
	press(m, "nick")
	wantOnScreen(t, m, "User.nickname", "Deprecated. Gone.")
	fits24(t, m)
	press(m, "esc") // clears the search
	wantOnScreen(t, m, "users: [User]")
	click(t, m, "gdback", 1, 0)
	wantOnScreen(t, m, "ROOT TYPES")
	click(t, m, "gd:1", 1, 0)
	wantOnScreen(t, m, "FIELDS")
	press(m, "esc")
	if m.screen != nil || m.doc().f.Body != "{" {
		t.Fatalf("screen %v body %q", m.screen, m.doc().f.Body)
	}
}

func TestGraphQLSchemaErrorAndVariables(t *testing.T) {
	m := gqlSetup(t)
	m.doc().f.Auth = "token: wrong"
	click(t, m, "gqlload", 1, 0)
	loaded(t, m)
	if g := m.gqlState(); g.schema != nil || !strings.Contains(g.err, "401 who are you?") {
		t.Fatalf("%q", g.err)
	}
	wantOnScreen(t, m, "401 who are you?")
	m.setTab("GqlVars")
	m.setFocus(focusEditor)
	press(m, `{"id": `)
	wantOnScreen(t, m, "not valid JSON")
	press(m, "{{key}}}")
	if strings.Contains(shown(m), "not valid JSON") {
		t.Fatal(shown(m))
	}
}
