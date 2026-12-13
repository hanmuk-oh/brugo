package jscomplete

import (
	"encoding/json"
	"testing"
)

const sampleBody = `{"name":"Ada","items":[{"id":1}],"content-type":"x","user":{"id":7}}`

func testContext(mode string) Context {
	c := Context{Mode: mode, Headers: []string{"content-type", "date"}}
	json.Unmarshal([]byte(sampleBody), &c.Body)
	return c
}

func labels(list []Suggestion) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = s.Label
	}
	return out
}

func TestJSSuggest(t *testing.T) {
	for _, c := range []struct {
		mode, text string
		first      string // label of the first Suggestion, "" = no list
	}{
		{ModeTests, "res.", "status"},
		{ModeTests, "res.getSt", "getStatus()"},
		{ModeTests, "res.body.", `["content-type"]`},
		{ModeTests, "res.body.user.", "id"},
		{ModeTests, "res.body.items[0].", "id"},
		{ModeTests, "res.getBody().us", "user"},
		{ModeTests, "res.headers.", `["content-type"]`},
		{ModeTests, "bru.setV", `setVar("name", "value")`},
		{ModeTests, "bru.runner.", `setNextRequest("name")`},
		{ModeTests, "expect(res.status).", "to"},
		{ModeTests, "expect(res.getHeader(\")\")).to.", `equal(200)`},
		{ModeTests, "expect(x)\n  .to.be.", "ok"},
		{ModeTests, `expect(x).to.have.property("a").`, "that"},
		{ModeTests, "te", "test"},
		{ModePre, "req.getU", "getUrl()"},
		{ModePre, "res.", ""},
		{ModeTests, "const re", ""},
		{ModeTests, "const x = 1.", ""},
		{ModeTests, "// see res.", ""},
		{ModeTests, `test("res.`, ""},
		{ModeTests, "res", ""},        // typed in full: Enter is a new line
		{ModeTests, "res.status", ""}, // the same
		{ModeTests, "return", ""},
		{ModeTests, "foo.", ""},
		{ModeTests, "pm.response.to.have.status", "pm.response.to.have.status(200)"},
		{ModeTests, "pm.response.to.have.status(404)", "pm.response.to.have.status(404)"},
		{ModeTests, "pm.response.to.have.status(200);", ""},
		{ModePre, "pm.response.", ""},
		{ModeAssert, "res.", "status"},
		{ModeAssert, "res.body.u", "user"},
		{ModeAssert, "r", "res.status"},
		{ModeAssert, "res.getStatus().", ""},
	} {
		r := []rune(c.text)
		got, ok := Suggest(testContext(c.mode), r, len(r), false)
		switch {
		case c.first == "" && ok:
			t.Errorf("%s %q: unwanted %v", c.mode, c.text, labels(got.Items))
		case c.first != "" && (!ok || got.Items[0].Label != c.first):
			t.Errorf("%s %q: %v %v, want %s", c.mode, c.text, ok, labels(got.Items), c.first)
		}
	}
}

func TestPostmanTranslations(t *testing.T) {
	for typed, want := range map[string]string{
		"pm.response.to.have.status(200)":         "expect(res.getStatus()).to.equal(200)",
		`pm.response.to.have.status("OK")`:        `expect(res.getStatusText()).to.equal("OK")`,
		"pm.response.to.have.status":              "expect(res.getStatus()).to.equal(200)",
		`pm.response.headers.get("Content-Type")`: `res.getHeader("content-type")`,
		`pm.environment.set("a", f(1))`:           `bru.setEnvVar("a", f(1))`,
		`pm.variables.get("host")`:                `bru.interpolate("{{host}}")`,
		"x = pm.response.json()":                  "res.getBody()",
		`pm.test("ok"`:                            `test("ok"`,
		"pm.expect(res.status)":                   "expect(res.status)",
		`pm.environment.get("na`:                  `bru.getEnvVar("na)`,
	} {
		r := []rune(typed)
		got, ok := Suggest(testContext(ModeTests), r, len(r), false)
		if !ok || got.Items[0].Insert != want || string(r[got.Start:got.Start+2]) != "pm" {
			t.Errorf("%q: %v %+v, want %s", typed, ok, got.Items, want)
		}
	}
}
