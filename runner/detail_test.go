package runner

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var blankLines = regexp.MustCompile(`(?m)^[ \t]+$`)

func TestRequestBodySummaries(t *testing.T) {
	for in, want := range map[string]string{
		``:                                     "",
		`"a=1&b=2"`:                            "a=1&b=2",
		`{ "q": 1 }`:                           `{"q":1}`,
		`{"type":"Buffer","data":[1,2,3]}`:     "(binary body, 3 bytes)",
		`{"_overheadLength":1,"_streams":[]}`:  "(multipart form data — the engine doesn't report its contents)",
		`{"fd":3,"_readableState":{"a":true}}`: "(streamed file body — the engine doesn't report its contents)",
	} {
		if got := requestBody([]byte(in)); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

func TestReportWithoutResponseIsReadable(t *testing.T) {
	got, summary := ParseReport([]byte(`[{"results":[{"test":{"filename":"a.yml"},"status":"error","error":"ECONNREFUSED",
		"request":{"method":"GET","url":"http://x"},"response":{"status":"error","data":null}}],
		"summary":{"totalRequests":1,"errorRequests":1}}]`))
	r := got["a.yml"]
	if r == nil || r.Status != 0 || r.Error != "ECONNREFUSED" || r.Passed || r.Skipped {
		t.Fatalf("%+v %s", r, summary)
	}
}

func TestSaveExampleRefusesWhatBruCannotHold(t *testing.T) {
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	root := t.TempDir()
	text := "meta {\n  name: A\n  type: http\n  seq: 1\n}\n\nget {\n  url: http://x\n}\n"
	_ = os.WriteFile(filepath.Join(root, "bruno.json"), []byte(`{"version":"1","name":"T","type":"collection"}`), 0o644)
	_ = os.WriteFile(filepath.Join(root, "a.bru"), []byte(text), 0o644)
	e := NewEngine(BruBin())
	defer e.Close()
	e.Open(root, "")
	_, err := e.Call("saveExample", map[string]any{"path": "a.bru", "name": "x", "response": map[string]any{
		"status": 200, "body": map[string]any{"type": "text", "content": "a\n'''\n}\nb"},
	}})
	if err == nil {
		t.Fatal("expected a refusal")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.bru")); string(b) != text {
		t.Fatalf("file changed:\n%s", b)
	}
}

// Saving an example must keep everything else in the file, in both formats.
func TestSaveExample(t *testing.T) {
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	collections := map[string]map[string]string{
		"a.yml": {
			"opencollection.yml": "opencollection: 1.0.0\n\ninfo:\n  name: T\n",
			"a.yml": `info:
  name: A
  type: http
  seq: 3
  tags:
    - keep-tag

http:
  method: POST
  url: "{{baseUrl}}/a"
  headers:
    - name: X-Keep
      value: "{{token}}"
  body:
    type: json
    data: '{"k":1}'

runtime:
  assertions:
    - expression: res.status
      operator: eq
      value: "200"

docs: keep these docs
`,
		},
		"a.bru": {
			"bruno.json": `{"version":"1","name":"T","type":"collection"}`,
			"a.bru": `meta {
  name: A
  type: http
  seq: 3
  tags: [
    keep-tag
  ]
}

post {
  url: {{baseUrl}}/a
  body: json
  auth: inherit
}

headers {
  X-Keep: {{token}}
}

body:json {
  {"k":1}
}

assert {
  res.status: eq 200
}

docs {
  keep these docs
}
`,
		},
	}
	e := NewEngine(BruBin())
	defer e.Close()
	for request, files := range collections {
		root := t.TempDir()
		for name, text := range files {
			if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		e.Open(root, "")
		body := "{\n  \"ok\": true,\n\n\t\"s\": \"}{ '' 한글\"\n}"
		for i, name := range []string{"200 OK", "again"} {
			out, err := e.Call("saveExample", map[string]any{"path": request, "name": name, "response": map[string]any{
				"status": 200, "statusText": "OK",
				"headers": []any{map[string]any{"name": "content-type", "value": "application/json", "enabled": true}},
				"body":    map[string]any{"type": "json", "content": body},
			}})
			if err != nil {
				t.Fatalf("%s: %v", request, err)
			}
			if n := len(out["examples"].([]any)); n != i+1 {
				t.Fatalf("%s: %d examples", request, n)
			}
		}
		file, err := os.ReadFile(filepath.Join(root, request))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"keep-tag", "X-Keep", "{{token}}", "{{baseUrl}}/a", "res.status", "keep these docs", "200 OK", "again"} {
			if !strings.Contains(string(file), want) {
				t.Errorf("%s is missing %q:\n%s", request, want, file)
			}
		}
		out, err := e.Call("readItem", map[string]any{"path": request})
		if err != nil {
			t.Fatal(err)
		}
		first := out["item"].(map[string]any)["examples"].([]any)[0].(map[string]any)
		res := first["response"].(map[string]any)
		got, _ := res["body"].(map[string]any)["content"].(string)
		if blankLines.ReplaceAllString(got, "") != body { // .bru indents blank lines
			t.Errorf("%s: body came back as %q\n%s", request, got, file)
		}
		if req := first["request"].(map[string]any); req["url"] != "{{baseUrl}}/a" || req["method"] != "POST" {
			t.Errorf("%s: example request %+v", request, req)
		}
	}
}

func TestSaveExampleRefusesGraphQLYml(t *testing.T) {
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	root := t.TempDir()
	text := "info:\n  name: G\n  type: graphql\n  seq: 1\n\ngraphql:\n  method: POST\n  url: http://x\n"
	_ = os.WriteFile(filepath.Join(root, "opencollection.yml"), []byte("opencollection: 1.0.0\n\ninfo:\n  name: T\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "g.yml"), []byte(text), 0o644)
	e := NewEngine(BruBin())
	defer e.Close()
	e.Open(root, "")
	_, err := e.Call("saveExample", map[string]any{"path": "g.yml", "name": "x", "response": map[string]any{"status": 200}})
	if err == nil {
		t.Fatal("expected a refusal")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "g.yml")); string(b) != text {
		t.Fatalf("file changed:\n%s", b)
	}
}
