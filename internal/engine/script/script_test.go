package script

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

func kv(name, value string) model.KV { return model.KV{Name: name, Value: value, Enabled: true} }

type jar struct{ cookies []map[string]any }

func (j *jar) For(string) []map[string]any { return j.cookies }
func (j *jar) Set(_ string, c map[string]any) error {
	j.cookies = append(j.cookies, c)
	return nil
}
func (j *jar) Delete(_, name string) error {
	var keep []map[string]any
	for _, c := range j.cookies {
		if c["key"] != name {
			keep = append(keep, c)
		}
	}
	j.cookies = keep
	return nil
}
func (j *jar) Clear() error { j.cookies = nil; return nil }

func newContext(logs *[]string) *Context {
	return &Context{
		Vars: &model.Scopes{
			Env:     map[string]any{"host": "example.com", "n": float64(5)},
			Process: map[string]string{"SECRET": "s3"},
		},
		Req: &model.HTTPRequest{Method: "POST", URL: "http://u@example.com:81/a/:id?x=1", TimeoutMs: 1000,
			Headers: []model.KV{kv("Content-Type", "application/json"), kv("X-A", "1")},
			Body:    []byte(`{"name":"kim"}`)},
		Res: &model.HTTPResponse{Status: 200, StatusText: "OK", DurationMs: 12.4, URL: "http://example.com/a",
			Headers: []model.KV{kv("content-type", "application/json"), kv("set-cookie", "a=1"), kv("x-r", "1"), kv("x-r", "2")},
			Body:    []byte(`{"id":7,"items":[{"v":1},{"v":2}],"name":"kim"}`)},
		EnvName: "dev", CollectionName: "col", RequestName: "get it", Tags: []string{"smoke"},
		PathParams: []model.KV{kv("id", "42")},
		Cookies:    &jar{},
		Log: func(level, text string) {
			if logs != nil {
				*logs = append(*logs, level+": "+text)
			}
		},
	}
}

// Each script holds tests that must pass, as they do under Bruno.
func TestScripts(t *testing.T) {
	cases := map[string]string{
		"res": `
			test("status", () => { expect(res.getStatus()).to.equal(200); expect(res.status).to.eql(200); expect(res.statusText).to.equal('OK') });
			test("body", () => { expect(res.body.id).to.equal(7); expect(res.getBody().items).to.have.lengthOf(2) });
			test("query", () => { expect(res('items.v')).to.deep.equal([1,2]); expect(res('items[?].v', i => i.v > 1)).to.eql([2]); expect(res('..v')).to.eql([1,2]) });
			test("headers", () => { expect(res.getHeader('Content-Type')).to.equal('application/json'); expect(res.headers['x-r']).to.equal('1, 2');
				expect(res.headers['set-cookie']).to.eql(['a=1']); expect(res.headerList.get('X-R')).to.equal('2') });
			test("meta", () => { expect(res.getResponseTime()).to.equal(12); expect(res.getUrl()).to.equal('http://example.com/a'); expect(res.getSize().body).to.equal(47) });
			test("jsonBody", () => { expect(res.getBody()).to.have.jsonBody('items[0].v', 1); expect(res.body).to.be.json });`,
		"req": `
			test("read", () => {
				expect(req.getMethod()).to.equal('POST'); expect(req.url).to.contain('/a/:id');
				expect(req.getHost()).to.equal('example.com:81'); expect(req.getPath()).to.equal('/a/42'); expect(req.getQueryString()).to.equal('x=1');
				expect(req.getHeader('X-A')).to.equal('1'); expect(req.getHeader('x-a')).to.be.undefined; expect(req.headerList.get('x-a')).to.equal('1');
				expect(req.body).to.eql({name:'kim'}); expect(req.getBody({raw:true})).to.equal('{"name":"kim"}');
				expect(req.getTimeout()).to.equal(1000); expect(req.getName()).to.equal('get it'); expect(req.getTags()).to.eql(['smoke']);
			});`,
		"bru": `
			test("info", () => { expect(bru.getEnvName()).to.equal('dev'); expect(bru.getCollectionName()).to.equal('col');
				expect(bru.getProcessEnv('SECRET')).to.equal('s3'); expect(bru.isSafeMode()).to.be.true });
			test("vars", () => {
				bru.setVar('a', {b: [1], d: new Date(0), u: undefined});
				expect(bru.getVar('a')).to.eql({b:[1], d:'1970-01-01T00:00:00.000Z'});
				expect(bru.hasVar('a')).to.be.true; bru.deleteVar('a'); expect(bru.getVar('a')).to.be.undefined;
				expect(bru.getEnvVar('n')).to.equal(5); expect(bru.getAllEnvVars()).to.have.property('host');
				expect(() => bru.setVar('bad name', 1)).to.throw('contains invalid characters');
				bru.setCollectionVar('c', 1); expect(bru.getCollectionVar('c')).to.equal(1);
			});
			test("iteration", () => { bru.runner.iterationData.set('k', 1); expect(bru.runner.iterationData.get()).to.eql({k:1}); expect(bru.runner.iterationIndex).to.equal(0) });`,
		"async": `
			const order = [];
			setTimeout(() => order.push('t'), 5);
			await bru.sleep(20);
			await new Promise(r => setTimeout(r, 1));
			test("order", () => expect(order).to.eql(['t']));
			test("async test", async () => { await bru.sleep(1); expect(1).to.equal(1) });
			const r = await bru.sendRequest({url: 'http://x/ok', method: 'post', data: {a: 1}});
			test("send", () => { expect(r.status).to.equal(200); expect(r.data.method).to.equal('POST'); expect(r.data.body).to.equal('{"a":1}') });
			let failure;
			await bru.sendRequest('http://x/404', (err, res) => { failure = [err.status, err.message, res] });
			test("callback", () => expect(failure).to.eql([404, 'Request failed with status code 404', null]));
			try { await bru.sendRequest('http://x/down') } catch (e) { failure = e.message }
			test("reject", () => expect(failure).to.equal('refused'));
			const other = await bru.runRequest('a/b');
			test("run", () => expect(other.data).to.eql({path: 'a/b'}));
			const missing = await bru.runRequest('nope');
			test("run missing", () => expect(missing).to.eql({message: 'no such request'}));
			const [x, y] = await Promise.all([bru.sendRequest('http://x/ok'), bru.sendRequest('http://x/ok')]);
			test("parallel", () => expect(x.status + y.status).to.equal(400));`,
		"libraries": `
			const _ = require('lodash'), CryptoJS = require('crypto-js'), uuid = require('uuid'), m = require('moment');
			const { expect: e2 } = require('chai');
			test("lodash", () => expect(_.chunk([1,2,3], 2)).to.eql([[1,2],[3]]));
			test("crypto", () => {
				expect(CryptoJS.SHA256('abc').toString()).to.equal('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
				expect(CryptoJS.HmacSHA1('a', 'k').toString(CryptoJS.enc.Base64)).to.be.a('string');
				const c = CryptoJS.AES.encrypt('hi', 'pw').toString();
				expect(CryptoJS.AES.decrypt(c, 'pw').toString(CryptoJS.enc.Utf8)).to.equal('hi');
			});
			test("uuid", () => { expect(uuid.validate(uuid.v4())).to.be.true; expect(uuid.v5('a', uuid.v5.DNS)).to.have.lengthOf(36) });
			test("moment", () => { expect(m.utc(0).format('YYYY-MM-DD')).to.equal('1970-01-01'); expect(moment).to.equal(m) });
			test("base64", () => { expect(require('btoa')('hi')).to.equal('aGk='); expect(atob('aGk=')).to.equal('hi'); e2(btoa('é')).to.equal('6Q==') });
			test("unknown", () => expect(() => require('fs')).to.throw('Cannot find module fs'));
			test("local", () => expect(require('./lib/add')(1, 2)).to.equal(3));
			test("outside", () => expect(() => require('../x')).to.throw('outside the collection'));`,
		"cookies": `
			await bru.cookies.jar().setCookie('http://x', 'sid', 'abc');
			const got = await bru.cookies.jar().getCookie('http://x', 'sid');
			test("jar", () => { expect(got.value).to.equal('abc'); expect(bru.cookies.get('sid')).to.equal('abc') });
			await bru.cookies.jar().deleteCookie('http://x', 'sid');
			test("deleted", () => expect(bru.cookies.has('sid')).to.be.false);`,
	}
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "lib"), 0o755)
	os.WriteFile(filepath.Join(dir, "lib", "add.js"), []byte("module.exports = (a, b) => a + b"), 0o644)
	for name, code := range cases {
		t.Run(name, func(t *testing.T) {
			c := newContext(nil)
			c.CollectionPath = dir
			c.Send = func(_ context.Context, r *model.HTTPRequest) (*model.HTTPResponse, error) {
				if strings.HasSuffix(r.URL, "/down") {
					return nil, errors.New("refused")
				}
				status := 200
				if strings.HasSuffix(r.URL, "/404") {
					status = 404
				}
				b, _ := json.Marshal(map[string]any{"method": r.Method, "body": string(r.Body)})
				return &model.HTTPResponse{Status: status, Body: b}, nil
			}
			c.Run = func(_ context.Context, path string) (*model.HTTPResponse, error) {
				if path == "nope" {
					return nil, errors.New("no such request")
				}
				return &model.HTTPResponse{Status: 200, Body: []byte(`{"path":"` + path + `"}`)}, nil
			}
			out := Run(context.Background(), code, c)
			if out.Error != "" {
				t.Fatal(out.Error)
			}
			if len(out.Tests) == 0 {
				t.Fatal("no tests ran")
			}
			for _, c := range out.Tests {
				if c.Status != "pass" {
					t.Errorf("%s: %s", c.Description, *c.Error)
				}
			}
		})
	}
}

func TestChanges(t *testing.T) {
	var logs []string
	c := newContext(&logs)
	out := Run(context.Background(), `
		req.setUrl('http://h/{{x}}'); req.setMethod('PUT'); req.setTimeout(5); req.setMaxRedirects(0);
		req.setHeader('X-A', '2'); req.setHeader('X-B', 3); req.deleteHeader('Content-Type');
		req.setBody({z: 1});
		bru.setEnvVar('host', 'example.com'); bru.setGlobalEnvVar('g', 1, {persist: true});
		bru.setNextRequest(null); bru.runner.skipRequest(); bru.runner.stopExecution();
		console.log('a', 1, {b: 'c', d: [undefined]}, undefined);
		console.warn(new Error('boom'));
		test('fails', () => expect(1).to.equal(2));
		test('throws', () => { throw new Error('bad') });
		throw new Error('after')`, c)
	if out.Error != "after" || !out.SkipRequest || !out.StopExecution || out.NextRequest == nil || *out.NextRequest != "" {
		t.Errorf("outcome %+v", out)
	}
	if out.EnvChanged || !out.GlobalChanged || len(out.PersistGlobal) != 1 {
		t.Errorf("env %v global %v persist %v", out.EnvChanged, out.GlobalChanged, out.PersistGlobal)
	}
	if len(out.Tests) != 2 || *out.Tests[0].Error != "expected 1 to equal 2" || *out.Tests[1].Error != "bad" {
		t.Errorf("tests %+v", out.Tests)
	}
	r := c.Req
	headers, _ := json.Marshal(r.Headers)
	if r.URL != "http://h/{{x}}" || r.Method != "PUT" || r.TimeoutMs != 5 || *r.MaxRedirects != 0 || string(r.Body) != `{"z":1}` {
		t.Errorf("request %+v", r)
	}
	// Content-Type was deleted, so setBody sent the object as JSON and said so.
	want := `[{"name":"X-A","value":"2","enabled":true},{"name":"X-B","value":"3","enabled":true},{"name":"content-type","value":"application/json","enabled":true}]`
	if string(headers) != want {
		t.Errorf("headers %s", headers)
	}
	wantLogs := []string{"log: a 1 { b: 'c', d: [ null ] } null", "warn: Error: boom"}
	if strings.Join(logs, "\n") != strings.Join(wantLogs, "\n") {
		t.Errorf("logs %q", logs)
	}

	if out := Run(context.Background(), `res.setBody({ok: true}); bru.setVar('seen', [res.body.id, res.getBody().ok])`, c); out.Error != "" {
		t.Fatal(out.Error)
	}
	if got, _ := json.Marshal(c.Vars.Runtime["seen"]); string(got) != "[7,true]" || string(c.Res.Body) != `{"ok":true}` {
		t.Errorf("setBody %s %s", got, c.Res.Body)
	}
}

func TestErrors(t *testing.T) {
	for code, want := range map[string]string{
		"const = 1":                "SyntaxError",
		"nothing.here":             "nothing is not defined",
		"throw 'text'":             "text",
		"function f() { f() } f()": "",
		"await bru.runRequest('x'); require('axios')": "Cannot find module axios",
	} {
		out := Run(context.Background(), code, newContext(nil))
		if out.Error == "" || !strings.Contains(out.Error, want) {
			t.Errorf("%q: %q", code, out.Error)
		}
	}
}

func TestAssert(t *testing.T) {
	// expression, "operator operand", passes under Bruno
	cases := []struct {
		expr, value string
		pass        bool
	}{
		{"res.status", "eq 200", true},
		{"res.status", "200", true},
		{"res.status", `eq "200"`, false},
		{"res.status", "neq 201", true},
		{"res.status", "gt 199", true},
		{"res.status", "gte 200", true},
		{"res.status", "lt 200", false},
		{"res.status", "lte 200", true},
		{"res.status", "in 200, 201", true},
		{"res.status", "notIn [200, 201]", false},
		{"res.body.name", "contains im", true},
		{"res.body.name", "notContains z", true},
		{"res.body.items", "length 2", true},
		{"res.body.name", "matches /^k/", true},
		{"res.body.name", "notMatches ^z", true},
		{"res.body.name", "startsWith ki", true},
		{"res.body.name", "endsWith im", true},
		{"res.status", "between 100, 299", true},
		{"res.body.items", "isEmpty", false},
		{"res.body.items", "isNotEmpty", true},
		{"null", "isNull", true},
		{"res.body.none", "isUndefined", true},
		{"res.body.id", "isDefined", true},
		{"res.body.id", "isTruthy", false},
		{"res.body.id > 1", "isTruthy", true},
		{"res.body.id < 1", "isFalsy", true},
		{"res.body", "isJson", true},
		{"res.body.id", "isNumber", true},
		{"res.body.name", "isString", true},
		{"res.body.id", "isBoolean", false},
		{"res.body.items", "isArray", true},
		{"res.body.items.map(i => i.v)[1]", "eq 2", true},
		{"res('items[0].v')", "eq 1", true},
		{"res.body.name", "eq kim", true},
		{"res.body.name", `eq 'kim'`, true},
		{"n", "eq 5", true},
		{"res.body.id", "eq ${n + 2}", false}, // a template literal is a string
		{"res.body.no.such", "eq 1", false},
		{"res.getHeader('content-type')", "contains json", true},
		{"bru.getEnvVar('host')", "eq example.com", true},
	}
	var list []model.KV
	for _, c := range cases {
		list = append(list, kv(c.expr, c.value))
	}
	list = append(list, model.KV{Name: "off", Value: "eq 1"})
	c := newContext(nil)
	got := Assert(context.Background(), list, c)
	if len(got) != len(cases) {
		t.Fatalf("%d checks", len(got))
	}
	for i, check := range got {
		if (check.Status == "pass") != cases[i].pass {
			msg := ""
			if check.Error != nil {
				msg = *check.Error
			}
			t.Errorf("%s %s: %s %s", check.LhsExpr, check.RhsExpr, check.Status, msg)
		}
	}
	if e := *got[2].Error; e != "expected 200 to equal '200'" {
		t.Errorf("message %q", e)
	}
	out := Run(context.Background(), `const r = await bru.getAssertionResults(); test('s', () => expect(r.summary.total).to.equal(40))`, c)
	if len(out.Tests) != 1 || out.Tests[0].Status != "pass" {
		t.Errorf("assertion results %+v %s", out.Tests, out.Error)
	}
}

func TestEval(t *testing.T) {
	for expr, want := range map[string]string{
		"res.body.id":                         "7",
		"res.body.items.map(x => x.v)":        "[1,2]",
		"res.body.name + '-' + n":             `"kim-5"`,
		"res.body.none":                       "null",
		"res('items.v')":                      "[1,2]",
		"bru.getEnvVar('host')":               `"example.com"`,
		"({a: res.status, b: res.body.name})": `{"a":200,"b":"kim"}`,
	} {
		v, err := Eval(context.Background(), expr, newContext(nil))
		got, _ := json.Marshal(v)
		if err != nil || string(got) != want {
			t.Errorf("%s = %s, %v", expr, got, err)
		}
	}
	if _, err := Eval(context.Background(), "res.body.no.such", newContext(nil)); err == nil {
		t.Error("no error")
	}
}

func TestCancel(t *testing.T) {
	for _, code := range []string{
		"while (true) {}",
		"await bru.sleep(1); while (true) {}",
		"test('x', () => { while (true) {} })",
		"test('x', async () => { await bru.sleep(1); for (;;) {} })",
		"try { while (true) {} } finally { while (true) {} }",
		"await bru.sleep(60000)",
		"await bru.sendRequest('http://x')",
		"const tick = async () => { while (true) await null }; await tick()",
	} {
		c := newContext(nil)
		c.Send = func(ctx context.Context, _ *model.HTTPRequest) (*model.HTTPResponse, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		start := time.Now()
		out := Run(ctx, code, c)
		cancel()
		if !strings.Contains(out.Error, "deadline") || time.Since(start) > 3*time.Second {
			t.Errorf("%s: %q after %v", code, out.Error, time.Since(start))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	got := Assert(ctx, []model.KV{kv("(() => { while (true) {} })()", "eq 1"), kv("1", "eq 1")}, newContext(nil))
	if len(got) != 2 || got[0].Status != "fail" || got[1].Status != "fail" {
		t.Errorf("assert %+v", got)
	}
	if _, err := Eval(ctx, "1", newContext(nil)); err == nil {
		t.Error("eval after deadline")
	}
}
