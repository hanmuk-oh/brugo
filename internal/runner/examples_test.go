package runner

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The sample collection, run against the sample server: whatever brugo can send passes.
func TestSampleCollection(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "sample-server.exe")
	if out, err := exec.Command("go", "build", "-C", filepath.Join("..", "..", "examples", "sample-server"), "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("building the sample server: %v\n%s", err, out)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	server := exec.Command(bin, "-addr", addr)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Process.Kill(); server.Wait() })
	for i := 0; ; i++ {
		if res, err := http.Get("http://" + addr + "/users"); err == nil {
			res.Body.Close()
			break
		} else if i > 100 {
			t.Fatal("the sample server did not start:", err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(filepath.Join("..", "..", "examples", "sample-api"))); err != nil {
		t.Fatal(err)
	}
	envFile := filepath.Join(root, "environments", "local.yml")
	env, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envFile, []byte(strings.ReplaceAll(string(env), "127.0.0.1:8080", addr)), 0o644); err != nil {
		t.Fatal(err)
	}

	// what cannot pass, and why
	expected := map[string]string{
		"users/get-missing-user.yml":             "an example of a failing assertion",
		"oauth2/authorization-code.yml":          "needs a sign-in",
		"oauth2/pkce.yml":                        "needs a sign-in",
		"oauth2/pkce-window.yml":                 "needs a sign-in",
		"auth/not-in-brugo/digest.yml":           "brugo has no digest",
		"auth/not-in-brugo/ntlm.yml":             "brugo has no NTLM",
		"auth/not-in-brugo/wsse.yml":             "brugo has no WSSE",
		"auth/not-in-brugo/oauth1.yml":           "brugo has no OAuth 1.0",
		"auth/not-in-brugo/akamai-edgegrid.yml":  "brugo has no EdgeGrid",
		"auth/not-in-brugo/aws-signature-v4.yml": "brugo has no AWS signing",
		"auth/not-in-brugo/oauth2-implicit.yml":  "brugo has no implicit grant",
	}

	e := NewEngine()
	t.Cleanup(e.Close)
	e.Open(root, "local")
	done := runSync(t, e, "", true)
	if len(done.Results) < 70 {
		t.Fatalf("only %d requests ran: %s\n%s", len(done.Results), done.Summary, done.Log)
	}
	for rel, res := range done.Results {
		why, failing := expected[rel]
		switch {
		case !res.Passed && !failing:
			t.Errorf("%s: %d %s %+v", rel, res.Status, res.Error, res.Checks)
		case res.Passed && failing:
			t.Errorf("%s passes, though it was listed as failing (%s)", rel, why)
		}
	}
}
