package tui

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// No test may open a browser.
func init() { openBrowser = func(string) error { return errors.New("tests open nothing") } }

// mockProvider runs the sample server, which the oauth2 examples are written for.
func mockProvider(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "sample-server.exe")
	if out, err := exec.Command("go", "build", "-C", "../../examples/sample-server", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("building the sample server: %v\n%s", err, out)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	cmd := exec.Command(bin, "-addr", addr)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	base := "http://" + addr + "/sample"
	for range 200 {
		if resp, err := http.Get(base + "/health"); err == nil {
			resp.Body.Close()
			return base
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the sample server did not start")
	return ""
}

// approve is the person at the sign-in page: it allows, and returns where the browser is sent.
func approve(t *testing.T, link string) string {
	u, err := url.Parse(link)
	if err != nil {
		t.Error(err)
		return ""
	}
	form := u.Query()
	form.Set("username", "kevin")
	form.Set("password", "hunter2")
	form.Set("decision", "allow")
	u.RawQuery = ""
	stop := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := stop.PostForm(u.String(), form)
	if err != nil {
		t.Error(err)
		return ""
	}
	resp.Body.Close()
	return resp.Header.Get("Location")
}

func signinSetup(t *testing.T, callback string) *Model {
	t.Helper()
	base := mockProvider(t)
	m, root := setup(t)
	write(t, root, "me.yml", `info:
  name: Me
  type: http
  seq: 3

http:
  method: GET
  url: "`+base+`/oauth/userinfo"
  auth:
    type: oauth2
    flow: authorization_code
    authorizationUrl: "`+base+`/oauth/authorize"
    accessTokenUrl: "`+base+`/oauth/token"
    callbackUrl: "`+callback+`"
    credentials:
      clientId: brugo-pkce
      placement: body
    scope: photo offline_access
    pkce: {}
`)
	m.reloadAll()
	m.open("me.yml")
	at80(t, m)
	m.setTab("Auth")
	if !m.fetchable() {
		t.Fatalf("not fetchable: %q %q", m.doc().f.Auth, m.status)
	}
	return m
}

func signedIn(t *testing.T, m *Model) {
	t.Helper()
	waitFor(t, m, func() bool { return m.tok.busy == "" })
	if !strings.Contains(m.tok.summary, "Token held") {
		t.Fatalf("%q", m.tok.summary)
	}
	press(m, "ctrl+r")
	wait(t, m)
	wantOnScreen(t, m, "200 OK", "authorization_code")
}

func TestOAuthSignInOnLocalhost(t *testing.T) {
	m := signinSetup(t, "")
	opened := make(chan string, 1)
	was := openBrowser
	t.Cleanup(func() { openBrowser = was })
	openBrowser = func(link string) error {
		opened <- link
		go func() {
			resp, err := http.Get(approve(t, link)) // the redirect to brugo
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
		}()
		return nil
	}
	click(t, m, "tokget", 1, 0)
	signedIn(t, m)
	q, _ := url.Parse(<-opened)
	for _, k := range []string{"state", "code_challenge", "redirect_uri", "client_id", "scope"} {
		if q.Query().Get(k) == "" {
			t.Errorf("the link lost %s: %s", k, q)
		}
	}
	if m.modal != nil {
		t.Error("asked to paste though the callback arrived")
	}
}

func TestOAuthSignInByPasting(t *testing.T) {
	m := signinSetup(t, "https://brugo.invalid/callback")
	links := make(chan string, 2)
	was := openBrowser
	t.Cleanup(func() { openBrowser = was })
	openBrowser = func(link string) error { links <- link; return nil }
	click(t, m, "tokget", 1, 0)
	waitFor(t, m, func() bool { return m.tok.link != "" })
	wantOnScreen(t, m, "Paste the address")
	fits24(t, m)
	press(m, "esc")
	wantOnScreen(t, m, "Open", "Copy link", "Paste URL", "Cancel")
	fits24(t, m)
	click(t, m, "tokopen", 1, 0)
	if a, b := <-links, <-links; a != b || a != m.tok.link {
		t.Fatal("Open didn't reopen the page")
	}
	click(t, m, "tokpaste", 1, 0)
	m.Update(paste("https://brugo.invalid/callback?code=x&state=forged"))
	press(m, "enter")
	waitFor(t, m, func() bool { return strings.Contains(m.status, "expected state") })
	back := approve(t, m.tok.link)
	click(t, m, "tokpaste", 1, 0)
	m.Update(paste(back))
	press(m, "enter")
	signedIn(t, m)
	if m.modal != nil || m.tok.link != "" {
		t.Fatal("still waiting")
	}
}

func TestBrowserCommandsNeedNoShell(t *testing.T) {
	for _, c := range []struct {
		goos, own string
		wsl       bool
		first     string
	}{
		{"linux", "", true, "/mnt/c/Windows/System32/rundll32.exe"},
		{"linux", "", false, "xdg-open"},
		{"linux", "firefox", true, "firefox"},
		{"windows", "", false, "rundll32"},
		{"darwin", "", false, "open"},
	} {
		got := browserCommands(c.goos, c.wsl, c.own)
		if len(got) == 0 || got[0][0] != c.first {
			t.Errorf("%+v: %v", c, got)
		}
		for _, cmd := range got {
			if slices.ContainsFunc(cmd, func(a string) bool { return a == "-c" || a == "/c" }) || strings.Contains(cmd[0], "cmd.exe") {
				t.Errorf("a shell would read the & of a link: %v", cmd)
			}
		}
	}
	if openSystem("file:///etc/passwd") == nil {
		t.Error("opened something that is not a web page")
	}
}

func paste(s string) tea.PasteMsg { return tea.PasteMsg{Content: s} }
