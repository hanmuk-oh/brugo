package runner

import (
	"strings"
	"testing"
)

func TestParseReport(t *testing.T) {
	src := `[{"results":[{"test":{"filename":"a/b.yml"},"status":"pass","error":null,
	  "request":{"method":"GET","url":"http://x"},
	  "response":{"status":404,"statusText":"NF","headers":{"x":"1","n":2},"data":{"k":1}},
	  "runDuration":0.12,"testResults":[{"description":"t","status":"pass"}],
	  "assertionResults":[{"lhsExpr":"res.status","rhsExpr":"eq 200","status":"fail","error":"expected 404 to equal 200"}]}],
	  "summary":{"totalRequests":1,"failedRequests":1}}]`
	res, sum := ParseReport([]byte(src))
	r := res["a/b.yml"]
	if r == nil {
		t.Fatalf("missing result: %v", res)
	}
	if r.Passed {
		t.Error("a failed assertion must fail the request even though bru says pass")
	}
	if r.Status != 404 || len(r.Checks) != 2 || r.Checks[1].Pass {
		t.Errorf("unexpected result: %+v", r)
	}
	if !strings.Contains(r.Body, `"k": 1`) {
		t.Errorf("body not pretty-printed: %q", r.Body)
	}
	if len(r.Headers) != 2 || r.Headers[0].Key != "n" || r.Headers[0].Value != "2" {
		t.Errorf("headers: %+v", r.Headers)
	}
	if !strings.HasPrefix(sum, "1 requests") {
		t.Errorf("summary: %q", sum)
	}
}

func TestPrettyBodyJSONString(t *testing.T) {
	if got := prettyBody([]byte(`"{\"a\":[1]}"`)); got != "{\n  \"a\": [\n    1\n  ]\n}" {
		t.Errorf("got %q", got)
	}
	if got := prettyBody([]byte(`"<html>"`)); got != "<html>" {
		t.Errorf("got %q", got)
	}
}

func TestStripANSI(t *testing.T) {
	if got := StripANSI("\x1b[32mok\x1b[0m"); got != "ok" {
		t.Errorf("got %q", got)
	}
}

func TestPrettyBodyIndentsXML(t *testing.T) {
	if got := prettyBody([]byte(`"<a><b>1</b></a>"`)); got != "<a>\n  <b>1</b>\n</a>" {
		t.Errorf("got %q", got)
	}
}
