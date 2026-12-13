package cli

import (
	"bytes"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const secret = "s3cr3t-token-value"

func put(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func request(name, seq, url, want, extra string) string {
	return "info:\n  name: " + name + "\n  type: http\n  seq: " + seq + "\n" + extra +
		"\nhttp:\n  method: GET\n  url: \"{{base}}" + url + "\"\n  headers:\n    - name: Authorization\n      value: \"Token {{token}}\"\n" +
		"\nruntime:\n  assertions:\n    - expression: res.status\n      operator: eq\n      value: \"" + want + "\"\n"
}

// sample is a small collection against a server that wants the token.
func sample(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Token "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/missing" {
			w.WriteHeader(http.StatusNotFound)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"echo":"` + secret + `"}`))
	}))
	t.Cleanup(srv.Close)
	root := t.TempDir()
	put(t, root, "opencollection.yml", "opencollection: 1.0.0\n\ninfo:\n  name: CI sample\n  version: \"1\"\n")
	put(t, root, "environments/ci.yml", "name: ci\nvariables:\n  - name: base\n    value: "+srv.URL+"\n  - secret: true\n    name: token\n")
	put(t, root, "users/folder.yml", "info:\n  name: Users\n  type: folder\n  seq: 1\n")
	put(t, root, "users/list.yml", request("List", "1", "/users", "200", "  tags:\n    - smoke\n"))
	put(t, root, "users/admin/stats.yml", request("Stats", "1", "/stats", "200", ""))
	put(t, root, "health.yml", request("Health", "1", "/health", "200", ""))
	return root
}

func run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := Run(args, &out, &errs)
	return code, out.String() + errs.String()
}

func token(root string, more ...string) []string {
	return append([]string{root, "--env", "ci", "--env-var", "token=" + secret}, more...)
}

func TestRunAllPass(t *testing.T) {
	code, out := run(t, token(sample(t))...)
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	for _, want := range []string{"CI sample", "users/list", "users/admin/stats", "health", "3 requests: 3 passed, 0 failed", "tests 3/3"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

type suites struct {
	Tests    int `xml:"tests,attr"`
	Failures int `xml:"failures,attr"`
	Errors   int `xml:"errors,attr"`
	Skipped  int `xml:"skipped,attr"`
	Suites   []struct {
		Name  string `xml:"name,attr"`
		Cases []struct {
			Name    string `xml:"name,attr"`
			Failure *struct {
				Message string `xml:"message,attr"`
			} `xml:"failure"`
			Error   *struct{} `xml:"error"`
			Skipped *struct{} `xml:"skipped"`
		} `xml:"testcase"`
	} `xml:"testsuite"`
}

func junit(t *testing.T, path string) (s suites, text string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := xml.Unmarshal(b, &s); err != nil {
		t.Fatalf("%v:\n%s", err, b)
	}
	return s, string(b)
}

func TestRunFailureAndReports(t *testing.T) {
	root := sample(t)
	put(t, root, "users/missing.yml", request("Missing", "2", "/missing", "200", ""))
	put(t, root, "down.yml", strings.Replace(request("Down", "2", "/x", "200", ""), "{{base}}", "http://127.0.0.1:1", 1))
	out := t.TempDir()
	xmlPath, htmlPath := filepath.Join(out, "results", "junit.xml"), filepath.Join(out, "report.html")
	code, printed := run(t, token(root, "--reporter-junit", xmlPath, "--reporter-html", htmlPath)...)
	if code != 1 {
		t.Fatalf("exit %d:\n%s", code, printed)
	}
	if !strings.Contains(printed, "✗") || !strings.Contains(printed, "res.status") || !strings.Contains(printed, "3 passed, 2 failed") {
		t.Errorf("output:\n%s", printed)
	}
	s, text := junit(t, xmlPath)
	if len(s.Suites) != 5 || s.Failures < 1 || s.Errors != 1 || s.Tests < 5 {
		t.Errorf("junit counts %d suites, %d tests, %d failures, %d errors:\n%s", len(s.Suites), s.Tests, s.Failures, s.Errors, text)
	}
	page, err := os.ReadFile(htmlPath)
	if err != nil || !strings.Contains(string(page), "Missing") {
		t.Fatalf("html: %v", err)
	}
	for name, s := range map[string]string{"output": printed, "junit": text, "html": string(page)} {
		if strings.Contains(s, secret) {
			t.Errorf("the secret is in the %s", name)
		}
	}
}

func TestRunChoosesRequests(t *testing.T) {
	root := sample(t)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{filepath.Join(root, "users")}, "1 requests: 1 passed"}, // not its subfolders
		{[]string{filepath.Join(root, "users"), "-r"}, "2 requests: 2 passed"},
		{[]string{filepath.Join(root, "health.yml")}, "1 requests: 1 passed"},
		{[]string{root, "--tags", "smoke"}, "1 requests: 1 passed"},
		{[]string{root, "--exclude-tags", "smoke"}, "2 requests: 2 passed"},
		{[]string{root, "--iteration-count", "2"}, "6 requests: 6 passed"},
	} {
		code, out := run(t, append(c.args, "--env", "ci", "--env-var", "token="+secret)...)
		if code != 0 || !strings.Contains(out, c.want) {
			t.Errorf("%v: exit %d, want %q:\n%s", c.args[1:], code, c.want, out)
		}
	}

	t.Chdir(filepath.Join(root, "users")) // paths are from where one stands
	if code, out := run(t, "list.yml", "--env", "ci", "--env-var", "token="+secret); code != 0 || !strings.Contains(out, "1 requests: 1 passed") {
		t.Errorf("from inside: exit %d:\n%s", code, out)
	}
}

func TestRunBail(t *testing.T) {
	root := sample(t) // without the token every request fails
	code, out := run(t, root, "--env", "ci", "--bail")
	if code != 1 || !strings.Contains(out, "3 requests: 0 passed, 1 failed, 2 skipped") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}

// What can't be run must not look like a pass.
func TestRunRefuses(t *testing.T) {
	root := sample(t)
	asks := sample(t)
	put(t, asks, "ask.yml", request("Ask", "3", "/{{?which}}", "200", ""))
	for want, args := range map[string][]string{
		"no environment":  {root, "--env", "nope"},
		"not a Bruno":     {t.TempDir()},
		"no such file":    {filepath.Join(root, "nope")},
		"which":           {asks, "--env", "ci"},
		"No requests":     {root, "--tags", "nothing"},
		"NAME=VALUE":      {root, "--env-var", "token"},
		"flag provided":   {root, "--nope"},
		"at least 1":      {root, "--iteration-count", "0"},
		"same collection": {root, asks},
	} {
		code, out := run(t, args...)
		if code != 2 || !strings.Contains(out, want) {
			t.Errorf("%v: exit %d, want 2 and %q:\n%s", args, code, want, out)
		}
	}
}

func TestRunShowsScriptOutput(t *testing.T) {
	root := sample(t)
	put(t, root, "health.yml", request("Health", "1", "/health", "200", "")+
		"  scripts:\n    - type: after-response\n      code: console.log(\"got \" + res.body.echo);\n")
	code, out := run(t, token(root)...)
	// The engine's own "→ name" lines would only say the progress again.
	if code != 0 || !strings.Contains(out, "got ") || strings.Contains(out, secret) || strings.Contains(out, "→") {
		t.Errorf("exit %d:\n%s", code, out)
	}
}
