package tui

import (
	"encoding/json"
	"reflect"
	"testing"
)

func item(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

const sample = `{"type":"http-request","name":"x","uid":"keep","request":{"method":"GET","url":"{{u}}/users/:id?a=1",
"headers":[{"name":"X-A","value":"1","enabled":true,"description":"kept"},{"name":"X-B","value":"2","enabled":false}],
"params":[{"name":"a","value":"1","type":"query","enabled":true},{"name":"id","value":"7","type":"path","enabled":true}],
"auth":{"mode":"bearer","bearer":{"token":"{{t}}"}},"body":{"mode":"none"},"vars":{"req":[{"name":"v","value":"1"}]}}}`

func TestFieldsShowTheRequest(t *testing.T) {
	f := loadFields(item(t, sample))
	want := fields{Method: "GET", URL: "{{u}}/users/:id?a=1", Params: "a: 1\n/id: 7", Headers: "X-A: 1\n//X-B: 2",
		BodyMode: "none", AuthMode: "bearer", Auth: "token: {{t}}", VarsPre: "v: 1",
		Settings: "encodeUrl: true\nfollowRedirects: true\nmaxRedirects: 5\ntimeout: inherit"}
	if !reflect.DeepEqual(f, want) {
		t.Fatalf("got %#v", f)
	}
}

func TestApplyKeepsWhatIsNotShown(t *testing.T) {
	in := item(t, sample)
	f := loadFields(in)
	f.Headers = "X-A: 9\nX-C: 3"
	out := f.apply(in)
	req := out["request"].(map[string]any)
	h := req["headers"].([]any)[0].(map[string]any)
	if h["value"] != "9" || h["description"] != "kept" || len(req["headers"].([]any)) != 2 {
		t.Fatalf("headers %v", req["headers"])
	}
	if out["uid"] != "keep" || req["vars"] == nil {
		t.Fatalf("lost fields: %v", out)
	}
	if in["request"].(map[string]any)["headers"].([]any)[0].(map[string]any)["value"] != "1" {
		t.Fatal("apply changed its input")
	}
}

func TestURLAndParamsFollowEachOther(t *testing.T) {
	f := loadFields(item(t, sample))
	g := f
	g.Params = "a: 2\n//b: 3\nc: 4\n/id: 7"
	g.sync(f)
	if g.URL != "{{u}}/users/:id?a=2&c=4" {
		t.Fatalf("url %q", g.URL)
	}
	h := f
	h.URL = "{{u}}/users/:id?z=5"
	h.sync(f)
	if h.Params != "z: 5\n/id: 7" {
		t.Fatalf("params %q", h.Params)
	}
}

func TestBodyAndScripts(t *testing.T) {
	in := item(t, sample)
	f := loadFields(in)
	f.BodyMode, f.Body, f.Tests, f.Pre = "json", `{"a":1}`, "test('x', function () {})", "bru.setVar('a', 1)"
	got := loadFields(f.apply(in))
	if got.Body != f.Body || got.BodyMode != "json" || got.Tests != f.Tests || got.Pre != f.Pre {
		t.Fatalf("%#v", got)
	}
	f.BodyMode, f.Body = "formUrlEncoded", "k: v\n//off: 1"
	got = loadFields(f.apply(in))
	if got.Body != f.Body {
		t.Fatalf("form body %q", got.Body)
	}
}

const rich = `{"type":"http-request","name":"x","seq":3,"tags":["smoke"],"settings":{"encodeUrl":false,"timeout":100,"followRedirects":true,"maxRedirects":2,"keepAliveInterval":9},
"request":{"method":"POST","url":"{{u}}/a","headers":[],"params":[],
"auth":{"mode":"oauth2","oauth2":{"grantType":"client_credentials","accessTokenUrl":"u","tokenSource":"id_token"},"basic":{"username":"kept"}},
"body":{"mode":"multipartForm","json":"{\"other\":1}","multipartForm":[{"name":"t","value":"a\nb","type":"text","enabled":true,"uid":"u1"},
{"name":"f","value":["x.png","y.png"],"type":"file","contentType":"image/png","enabled":false,"uid":"u2"}],
"file":[{"filePath":"C:\\a.bin","contentType":"a/b","selected":true,"uid":"f1"},{"filePath":"b.txt","selected":false}]},
"vars":{"req":[{"name":"v","value":"line1\nline2","enabled":true,"local":true}],"res":[{"name":"r","value":"res.body.id","enabled":true}]},
"assertions":[{"name":"res.status","value":"eq 200","enabled":true,"uid":"a1"}],"docs":"# Hi\n\tindented"}}`

func TestEveryPartShowsAsText(t *testing.T) {
	f := loadFields(item(t, rich))
	for _, c := range [][2]string{
		{f.Body, "t: a⏎b\n//f: @file(x.png|y.png) @contentType(image/png)"},
		{f.VarsPre, "v: line1⏎line2"}, {f.VarsPost, "r: res.body.id"}, {f.Assert, "res.status: eq 200"},
		{f.Docs, "# Hi\n\tindented"}, {f.Tags, "smoke"},
		{f.Settings, "encodeUrl: false\nfollowRedirects: true\nmaxRedirects: 2\ntimeout: 100"},
	} {
		if c[0] != c[1] {
			t.Errorf("%q, want %q", c[0], c[1])
		}
	}
}

func get(v any, path ...any) any {
	for _, p := range path {
		switch p := p.(type) {
		case string:
			v = v.(map[string]any)[p]
		case int:
			v = v.([]any)[p]
		}
	}
	return v
}

func TestApplyWritesOnlyWhatWasEdited(t *testing.T) {
	in := item(t, rich)
	f := loadFields(in)
	if !reflect.DeepEqual(f.apply(in), in) {
		t.Fatalf("an untouched request changed: %v", f.apply(in))
	}
	f.Body += "\nn: new"
	f.VarsPre += "\nw: 1"
	f.VarsPost = "r: res.body.id2"
	f.Assert = "res.status: eq 201\nres.body.a: isDefined "
	f.Docs = "new docs"
	f.Settings = setValue(f.Settings, "timeout", "250")
	f.Tags = "smoke, slow"
	f.Auth = setValue(f.Auth, "clientId", "me")
	out := f.apply(in)
	for _, c := range []struct {
		got, want any
	}{
		{get(out, "request", "body", "multipartForm", 0, "value"), "a\nb"},
		{get(out, "request", "body", "multipartForm", 0, "uid"), "u1"},
		{get(out, "request", "body", "multipartForm", 1, "value"), []any{"x.png", "y.png"}},
		{get(out, "request", "body", "multipartForm", 2, "value"), "new"},
		{get(out, "request", "body", "json"), `{"other":1}`},
		{get(out, "request", "vars", "req", 0, "value"), "line1\nline2"},
		{get(out, "request", "vars", "req", 0, "local"), true},
		{get(out, "request", "vars", "res", 0, "value"), "res.body.id2"},
		{get(out, "request", "assertions", 0, "uid"), "a1"},
		{get(out, "request", "assertions", 1, "name"), "res.body.a"},
		{get(out, "request", "docs"), "new docs"},
		{get(out, "settings", "timeout"), 250},
		{get(out, "settings", "encodeUrl"), false},
		{get(out, "settings", "keepAliveInterval"), 9.0},
		{get(out, "tags", 1), "slow"},
		{get(out, "request", "auth", "oauth2", "clientId"), "me"},
		{get(out, "request", "auth", "oauth2", "tokenSource"), "id_token"},
		{get(out, "request", "auth", "basic", "username"), "kept"},
	} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%#v, want %#v", c.got, c.want)
		}
	}
}

func TestFileBodyLines(t *testing.T) {
	in := item(t, rich)
	f := loadFields(in)
	f.BodyMode, f.Body = "file", bodyText(mapOf(mapOf(in, "request"), "body"), "file")
	if f.Body != "C:\\a.bin: a/b\n//b.txt: " {
		t.Fatalf("%q", f.Body)
	}
	f.Body = "//C:\\a.bin: a/b\nb.txt: \nc.json: "
	out := f.apply(in)
	files := get(out, "request", "body", "file").([]any)
	if get(files, 0, "uid") != "f1" || get(files, 0, "selected") != false || get(files, 1, "selected") != true ||
		get(files, 2, "selected") != false || get(files, 2, "contentType") != "application/json" {
		t.Fatalf("%v", files)
	}
}

func TestPathParamsFollowTheURL(t *testing.T) {
	f := fields{URL: "a/:id", Params: "/id: 7"}
	g := f
	g.URL = "a/:id/b/:n?q=1"
	g.sync(f)
	if g.Params != "q: 1\n/id: 7\n/n: " {
		t.Fatalf("%q", g.Params)
	}
}
