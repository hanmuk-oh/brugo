package report

import (
	"strings"
	"testing"
	"time"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

func render(t *testing.T, info Info, items []Item, secrets ...string) string {
	t.Helper()
	var b strings.Builder
	if err := HTML(&b, info, items, secrets); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func want(t *testing.T, page string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(page, p) {
			t.Errorf("the report lacks %q", p)
		}
	}
}

func without(t *testing.T, page string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(page, p) {
			t.Errorf("the report shows %q", p)
		}
	}
}

func result(passed bool, body string) *runner.Result {
	return &runner.Result{
		Passed: passed, Status: 200, Method: "GET", URL: "http://api/x", DurationMs: 95,
		Headers: []runner.Header{{Key: "content-type", Value: "application/json"}, {Key: "x-trace", Value: "trace-" + body}},
		Body:    body,
		Checks:  []runner.Check{{Pass: passed, Msg: "res.status eq 200", Assertion: true}},
	}
}

func TestSaysWhatWasRunAndHowItWent(t *testing.T) {
	page := render(t, Info{
		Collection: "Payments", Environment: "staging", RunBy: "qa", Version: "v1.2.3",
		Commit: "a1b2c3d", Dirty: true, Started: time.Date(2026, 12, 14, 15, 20, 0, 0, time.UTC), Took: 1500 * time.Millisecond,
	}, []Item{
		{Name: "Get one", Path: "pay/get.yml", Method: "GET", Result: result(true, "ok")},
		{Name: "Create", Path: "pay/create.yml", Method: "POST", Result: result(false, "bad")},
		{Name: "Delete", Path: "pay/delete.yml", Method: "DELETE", Result: &runner.Result{Skipped: true, StatusText: "stopped after the first failure"}},
	})
	want(t, page, "<!doctype html>", "Payments", "staging", "qa", "v1.2.3", "a1b2c3d", "uncommitted changes",
		"2026-12-14 15:20", "1 passed", "1 failed", "1 skipped", "Get one", "Create", "Delete",
		"res.status eq 200", "stopped after the first failure", "95 ms")
}

func TestOnlyFailedRequestsCarryWhatWasSentAndReceived(t *testing.T) {
	ok, bad := result(true, "PASSEDBODY"), result(false, "FAILEDBODY")
	bad.ReqBody, bad.ReqHeaders = "SENTBODY", []runner.Header{{Key: "x-sent", Value: "SENTHEADER"}}
	ok.ReqBody = "QUIETBODY"
	page := render(t, Info{}, []Item{{Name: "a", Result: ok}, {Name: "b", Result: bad}})
	want(t, page, "FAILEDBODY", "trace-FAILEDBODY", "SENTBODY", "SENTHEADER")
	without(t, page, "PASSEDBODY", "QUIETBODY")
}

func TestSecretsAreMasked(t *testing.T) {
	r := result(false, `{"password": "pw-in-json", "access_token":"tok-in-json", "name":"Ada", "echo":"kept-secret-value"}`)
	r.URL = "http://bob:urlpass@api/x?api_key=key-in-query&page=2"
	r.ReqHeaders = []runner.Header{{Key: "Authorization", Value: "Basic hdr-secret"}, {Key: "X-Api-Key", Value: "hdr-key"}}
	r.Headers = append(r.Headers, runner.Header{Key: "Set-Cookie", Value: "sid=cookie-secret"})
	r.ReqBody = "grant_type=password&client_secret=form-secret"
	r.Error = "refused kept-secret-value"
	r.Checks = []runner.Check{{Msg: "expected 'kept-secret-value' with Bearer abcdefghijklmnop and eyJhbGci.eyJzdWIi.c2ln"}}
	page := render(t, Info{}, []Item{{Name: "a", Result: r}}, "kept-secret-value", "1")
	want(t, page, "Ada", "page=2", "grant_type=password", "••••••")
	without(t, page, "pw-in-json", "tok-in-json", "urlpass", "key-in-query", "hdr-secret", "hdr-key",
		"cookie-secret", "form-secret", "kept-secret-value", "abcdefghijklmnop", "eyJhbGci")
}

func TestContentIsEscapedAndCut(t *testing.T) {
	r := result(false, "<script>alert(1)</script>"+strings.Repeat("한", 100_000))
	page := render(t, Info{}, []Item{{Name: "<img>", Result: r}})
	without(t, page, "<script>alert", "<img>")
	want(t, page, "&lt;script&gt;", "cut")
	if len(page) > 300<<10 {
		t.Errorf("%d KB of report for one response", len(page)>>10)
	}
}

func TestContentStopsAfterManyFailures(t *testing.T) {
	var items []Item
	for range maxDetailed + 5 {
		items = append(items, Item{Name: "a", Result: result(false, "BODY")})
	}
	page := render(t, Info{}, items)
	if n := strings.Count(page, "<details"); n != maxDetailed {
		t.Errorf("%d failures carry content, want %d", n, maxDetailed)
	}
}

func TestSecretsFromTheVariables(t *testing.T) {
	v := func(source, name, value string, secret bool) any {
		return map[string]any{"source": source, "name": name, "value": value, "secret": secret}
	}
	got := Secrets(map[string]any{"variables": []any{
		v("env", "host", "http://api", false), v("env", "pin", "987654", true), v("runtime", "authToken", "abc123xyz", false),
		v(".env", "process.env.DB", "s3cretpw", false), v(".env", "process.env.URL", "http://db", false),
	}})
	if strings.Join(got, ",") != "987654,abc123xyz,s3cretpw" {
		t.Errorf("%v", got)
	}
}
