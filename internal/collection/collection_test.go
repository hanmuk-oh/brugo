package collection

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestYmlMeta(t *testing.T) {
	src := "info:\n  name: \"Get user\"\n  type: http\n  seq: 3\n  tags:\n    - name: x\n\nhttp:\n  method: post\n  url: \"{{base}}/u?a=b\"\n  headers:\n    - name: url\n      value: nope\n\nruntime:\n  scripts:\n    - type: tests\n      code: |-\n        url: bogus\n"
	m := ymlMeta(src)
	if m.name != "Get user" || m.seq != 3 || m.kind != "http" || m.method != "POST" || m.url != "{{base}}/u?a=b" {
		t.Fatalf("unexpected meta: %+v", m)
	}
}

func TestBruMeta(t *testing.T) {
	src := "meta {\n  name: Get user\n  seq: 3\n}\n\npost {\n  url: {{base}}/u?a=b\n  body: json\n}\n"
	m := bruMeta(src)
	if m.name != "Get user" || m.method != "POST" || m.url != "{{base}}/u?a=b" || m.seq != 3 {
		t.Fatalf("unexpected meta: %+v", m)
	}
}

func TestUnquote(t *testing.T) {
	for in, want := range map[string]string{`"a \"b\""`: `a "b"`, `'it''s'`: "it's", " plain ": "plain"} {
		if got := unquote(in); got != want {
			t.Errorf("unquote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoadSampleCollection(t *testing.T) {
	root, f, ok := FindRoot(filepath.Join("..", "..", "examples", "sample-api", "users"))
	if !ok || f != OpenCollection {
		t.Fatalf("FindRoot failed: %v %v", ok, f)
	}
	c := Load(root, f)
	if c.Name != "Sample API" {
		t.Errorf("name = %q", c.Name)
	}
	if !reflect.DeepEqual(c.Envs, []string{"broken", "local"}) {
		t.Errorf("envs = %v", c.Envs)
	}
	var rows []string
	for _, n := range c.Nodes {
		rows = append(rows, strings.TrimSpace(strings.Repeat("  ", n.Depth)+n.Method+" "+n.Name))
	}
	want := []string{
		"Auth",
		"POST Login",
		"Users",
		"Admin",
		"GET User stats",
		"GET List users",
		"GET Get user",
		"POST Create user",
		"DELETE Delete user",
		"GET Get missing user (expected to fail)",
		"OAuth2",
		"GET Authorization code with PKCE",
		"GET Authorization code (client secret)",
		"GET Client credentials",
		"GET Password grant",
		"GET PKCE with a non-localhost callback",
		"Protocols",
		"GQL GraphQL query",
		"POST SOAP GetUser",
		"GET Server-sent events",
		"GET Echo",
		"WS WebSocket echo",
		"GET Health check",
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(rows, "\n"), strings.Join(want, "\n"))
	}
	if c.Nodes[1].Rel != "auth/login.yml" {
		t.Errorf("rel = %q", c.Nodes[1].Rel)
	}
}
