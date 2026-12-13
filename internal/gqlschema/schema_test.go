package gqlschema

import (
	"encoding/json"
	"strings"
	"testing"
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

func schemaForTest(t *testing.T) *Schema {
	t.Helper()
	var reply map[string]any
	if err := json.Unmarshal([]byte(testSchema), &reply); err != nil {
		t.Fatal(err)
	}
	s, err := Parse(reply["data"].(map[string]any)["__schema"])
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestGraphQLCompletion(t *testing.T) {
	s := schemaForTest(t)
	if got := s.Types["Query"].Field("users").Type.String(); got != "[User!]!" {
		t.Errorf("type = %s", got)
	}
	// | is the caret.
	for _, c := range []struct{ query, want string }{
		{"{ u|", "user users"},
		{"query { us|", "user users"},
		{"query Q($id: ID!) { user(id: $id) { na|", "name nickname"},
		{"query { user(id: 1) { friends { fr|", "friends"},
		{"query { a: user(id: 1) { id } us|", "user users"},
		{"mutation { del|", "deleteUser"},
		{"{ user(i|", "id"},
		{"{ user(id: 1, r|", "role"},
		{"{ user(id: 1 role: A|", "ADMIN"},
		{"query($id: ID!) { user(id: $|", "$id"},
		{"{ users(filter: {a|", "active"},
		{"{ users(filter: {role: US|", "USER"},
		{"{ users(filter: {active: true, r|", "role"},
		{"{ user(id: 1) { ... on U|", "User"},
		{"fragment F on User { nick|", "nickname"},
		{"{ user(id: 1) @include(if: true) { nam|", "name nickname"},
		{"{ user(id: \"a { b\") { nam|", "name nickname"},
		{"# { x\n{ us|", "user users"},
		{"qu|", "query"},
		// Nothing to offer.
		{"{ user(id: 1) { name|", ""},
		{"{ user(id: \"ab|", ""},
		{"{ |", ""},
		{"{ user(id: 1|", ""},
		{"{ nothing { x|", ""},
	} {
		at := strings.IndexByte(c.query, '|')
		text := []rune(c.query[:at] + c.query[at+1:])
		_, items, _ := s.Complete(text, len([]rune(c.query[:at])), false)
		var got []string
		for _, it := range items {
			got = append(got, it.Label)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%q: got %v, want %q", c.query, got, c.want)
		}
	}
	// Ctrl+Space lists everything that fits, argument names with their colon.
	_, items, _ := s.Complete([]rune("{ user("), 7, true)
	if len(items) != 2 || items[0].Insert != "id: " {
		t.Errorf("forced: %+v", items)
	}
}
