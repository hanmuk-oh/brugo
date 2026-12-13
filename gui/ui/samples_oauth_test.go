package ui

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
)

// The OAuth samples work against the sample server as shipped, the one with a callback that
// only a sign-in window can receive through the stand-in browser.
func TestSampleOAuth(t *testing.T) {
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
	base := "http://" + addr + "/sample"
	for i := 0; ; i++ {
		if res, err := http.Get(base + "/health"); err == nil {
			res.Body.Close()
			break
		} else if i == 100 {
			t.Fatal("the sample server did not start:", err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	fake, err := filepath.Abs(filepath.Join("..", "..", "internal", "runner", "testdata", "fake_browser.js"))
	if err != nil {
		t.Fatal(err)
	}
	h := liveHarness(t)
	u := h.u
	copyFile := func(name string) {
		b, err := os.ReadFile(filepath.Join("..", "..", "internal", "testdata", "sample-api", "oauth2", name))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(b), "{{baseUrl}}", base)
		text = strings.ReplaceAll(text, "{{username}}", "kevin")
		text = strings.ReplaceAll(text, "{{password}}", "hunter2")
		if err := os.WriteFile(filepath.Join(u.col.Root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	u.tokens.open = func(link string) error { // the browser: sign in by pressing Allow
		go func() {
			q, err := url.Parse(link)
			if err != nil {
				return
			}
			form := q.Query()
			form.Set("username", "kevin")
			form.Set("password", "hunter2")
			form.Set("decision", "allow")
			res, err := http.PostForm(base+"/oauth/authorize", form)
			if err == nil {
				io.Copy(io.Discard, res.Body)
				res.Body.Close()
			}
		}()
		return nil
	}

	for _, s := range []struct {
		file, grant string
		signIn      bool
	}{
		{"pkce.yml", "authorization_code", true},
		{"authorization-code.yml", "authorization_code", true},
		{"client-credentials.yml", "client_credentials", false},
		{"password.yml", "password", false},
		{"pkce-window.yml", "authorization_code", true},
	} {
		if s.file == "pkce-window.yml" {
			// The engine reads the variable when it starts.
			t.Setenv("BRUGO_APP_BROWSER", fake)
			u.engine.Restart()
		}
		copyFile(s.file)
		u.reload()
		u.waitJobs()
		p := h.open(t, s.file)
		if s.signIn {
			u.tokenOp("oauthToken", u.tokenArgs(p.draft), "busy")
			u.waitJobs()
			h.frame()
			if u.tokens.err != "" {
				t.Fatalf("%s: %s", s.file, u.tokens.err)
			}
		}
		h.press(key.NameReturn, key.ModShortcut)
		u.WaitRun()
		h.frame()
		r := u.results[s.file]
		if r == nil || !strings.Contains(string(r.Body), `"grant_type": "`+s.grant+`"`) {
			t.Fatalf("%s: %+v %s\n%s", s.file, r, u.summary, u.log)
		}
		if strings.HasPrefix(s.file, "pkce") && !strings.Contains(string(r.Body), `"pkce": true`) {
			t.Errorf("PKCE was not used: %s", r.Body)
		}
	}
}
