package runner

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// browserProfile is a folder for a browser's profile. The browser may still be writing into it
// when the test ends, so it is removed again for a while instead of once.
func browserProfile(t *testing.T) string {
	dir, err := os.MkdirTemp("", "brugo-signin-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; i < 50; i++ {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Logf("left %s behind", dir)
	})
	return filepath.Join(dir, "signin-profile")
}

// signinProvider is an authorization server whose "case" parameter chooses how it gets to the
// callback, plus a callback server that must never be asked for anything.
type signinProvider struct {
	*httptest.Server
	mu        sync.Mutex
	challenge string
	redirect  string
	state     string
	callback  *httptest.Server
	hits      []string // requests that reached the callback server
}

func newSigninProvider(t *testing.T, tls bool) *signinProvider {
	p := &signinProvider{}
	p.callback = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.hits = append(p.hits, r.URL.Path)
	}))
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		page := func(body string) { io.WriteString(w, "<!doctype html><title>test sign-in</title><body>"+body) }
		back := func(code string) string {
			sep := "?"
			if strings.Contains(p.redirect, "?") {
				sep = "&"
			}
			return p.redirect + sep + url.Values{"code": {code}, "state": {p.state}}.Encode()
		}
		switch r.URL.Path {
		case "/authorize":
			q := r.URL.Query()
			p.challenge, p.redirect, p.state = q.Get("code_challenge"), q.Get("redirect_uri"), q.Get("state")
			script := func(js string) { page("<script>" + js + "</script>") }
			switch q.Get("case") {
			case "", "form": // a sign-in page that is submitted
				page(`<form method="post" action="/approve"><input type="hidden" name="user" value="x"></form><script>document.forms[0].submit()</script>`)
			case "direct": // already signed in: redirected at once
				http.Redirect(w, r, back("the-code"), http.StatusFound)
			case "script":
				script(`location.href="` + back("the-code") + `"`)
			case "popup":
				script(`window.open("` + back("the-code") + `")`)
			case "iframe": // only the window itself counts
				page(`<iframe src="` + back("frame-code") + `"></iframe><script>setTimeout(function(){location.href="` + back("the-code") + `"},500)</script>`)
			case "denied":
				http.Redirect(w, r, p.redirect+"?error=access_denied&state="+url.QueryEscape(p.state), http.StatusFound)
			case "badstate":
				script(`location.href="` + p.redirect + `?code=the-code&state=someone-elses"`)
			case "close":
				page("<!--fake:close--><script>window.close()</script>")
			default:
				page("waiting")
			}
		case "/approve":
			http.Redirect(w, r, back("the-code"), http.StatusFound)
		case "/token":
			r.ParseForm()
			sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if r.PostForm.Get("code") != "the-code" || r.PostForm.Get("redirect_uri") != p.redirect ||
				base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge {
				w.WriteHeader(400)
				io.WriteString(w, `{"error":"invalid_grant"}`)
				return
			}
			io.WriteString(w, `{"access_token":"secret-token","token_type":"Bearer"}`)
		}
	})
	if tls {
		p.Server = httptest.NewTLSServer(handler)
	} else {
		p.Server = httptest.NewServer(handler)
	}
	t.Cleanup(func() { p.Close(); p.callback.Close() })
	return p
}

type signIn struct {
	window   string // the browser announced
	note     string
	link     string
	out      map[string]any
	err      error
	announce chan struct{}
	done     chan struct{}
}

// startSignIn begins a sign-in the way the UI does; extra overrides the message.
func startSignIn(e *Engine, p *signinProvider, kind, callback string, extra map[string]any) *signIn {
	s := &signIn{announce: make(chan struct{}), done: make(chan struct{})}
	args := map[string]any{"path": "", "window": true, "config": map[string]any{
		"grantType": "authorization_code", "clientId": "brugo-test", "pkce": true, "callbackUrl": callback,
		"authorizationUrl": p.URL + "/authorize?case=" + kind, "accessTokenUrl": p.URL + "/token",
		"credentialsId": "t", "credentialsPlacement": "body",
	}}
	for k, v := range extra {
		args[k] = v
	}
	e.Stream("oauthToken", args, func(_ string, data map[string]any) {
		s.window, _ = data["window"].(string)
		s.note, _ = data["note"].(string)
		s.link, _ = data["url"].(string)
		close(s.announce)
	}, func(out map[string]any, err error) {
		s.out, s.err = out, err
		close(s.done)
	})
	return s
}

func (s *signIn) wait(t *testing.T) *signIn {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(60 * time.Second):
		t.Fatal("the sign-in did not end")
	}
	return s
}

func signinEngine(t *testing.T) *Engine {
	e := liveEngine(t)
	e.Open(requests(t, nil), "")
	return e
}

// checkQuiet fails if a code, token or callback address was written to the console.
func checkQuiet(t *testing.T, e *Engine) {
	t.Helper()
	lines, _ := e.Console()
	for _, l := range lines {
		for _, s := range []string{"the-code", "secret-token", "code=", "state="} {
			if strings.Contains(l.Text, s) {
				t.Errorf("logged: %q", l.Text)
			}
		}
	}
}

// signinCases runs every way of reaching the callback through one browser.
func signinCases(t *testing.T, e *Engine, extra map[string]any, standIn bool) {
	p := newSigninProvider(t, false)
	loopback := p.callback.URL + "/cb"
	const invalid = "https://brugo.invalid/callback"
	for _, c := range []struct{ name, kind, callback, problem string }{
		{"submitted form, unresolvable callback", "form", invalid, ""},
		{"redirected at once", "direct", invalid, ""},
		{"redirect to a live server", "form", loopback, ""},
		{"script to a live server", "script", loopback, ""},
		{"script, unresolvable", "script", invalid, ""},
		{"popup", "popup", loopback, ""},
		{"frame is not the window", "iframe", invalid, ""},
		{"app scheme redirect", "direct", "brugo-test://callback", ""},
		{"app scheme script", "script", "brugo-test://callback", ""},
		{"no callback URL", "form", "", ""},
		{"callback with a query", "form", invalid + "?tenant=a", ""},
		{"refused", "denied", invalid, "authorization refused: access_denied"},
		{"wrong state", "badstate", loopback, "expected state"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p.mu.Lock()
			p.hits = nil
			p.mu.Unlock()
			s := startSignIn(e, p, c.kind, c.callback, extra).wait(t)
			if s.window == "" || s.link != "" {
				t.Fatalf("announced window=%q link=%q", s.window, s.link)
			}
			switch {
			case c.problem == "" && (s.err != nil || s.out["accessToken"] != "secret-token"):
				t.Errorf("%v %v", s.out, s.err)
			case c.problem != "" && (s.err == nil || !strings.Contains(s.err.Error(), c.problem)):
				t.Errorf("error = %v, want %q", s.err, c.problem)
			}
			p.mu.Lock()
			defer p.mu.Unlock()
			// The frame's own request is the one that may get through.
			if len(p.hits) > 0 {
				t.Errorf("the callback server was asked for %v", p.hits)
			}
		})
	}

	ends := func(name, kind string, more map[string]any, act func(), problem string) {
		t.Run(name, func(t *testing.T) {
			args := map[string]any{}
			for k, v := range extra {
				args[k] = v
			}
			for k, v := range more {
				args[k] = v
			}
			s := startSignIn(e, p, kind, invalid, args)
			select {
			case <-s.announce:
			case <-time.After(30 * time.Second):
				t.Fatal("nothing announced")
			}
			if act != nil {
				time.Sleep(1500 * time.Millisecond)
				act()
			}
			if s.wait(t); s.err == nil || !strings.Contains(s.err.Error(), problem) {
				t.Errorf("error = %v, want %q", s.err, problem)
			}
		})
	}
	cancel := func() { e.Stream("oauthCancel", nil, nil, func(map[string]any, error) {}) }
	ends("cancel", "hang", nil, cancel, "cancelled")
	ends("timeout", "hang", map[string]any{"timeoutMs": 2000}, nil, "gave up waiting")
	// A real browser won't let a script close its own window, so only the stand-in does this.
	if standIn {
		ends("window closed", "close", map[string]any{"timeoutMs": 20000}, nil, "window was closed")
	}

	t.Run("a new sign-in replaces the waiting one", func(t *testing.T) {
		first := startSignIn(e, p, "hang", invalid, extra)
		<-first.announce
		time.Sleep(time.Second)
		second := startSignIn(e, p, "form", invalid, extra).wait(t)
		if first.wait(t); first.err == nil || !strings.Contains(first.err.Error(), "cancelled") {
			t.Errorf("first: %v", first.err)
		}
		if second.err != nil {
			t.Errorf("second: %v", second.err)
		}
	})
	checkQuiet(t, e)
}

func TestSigninWindowStandIn(t *testing.T) {
	fake, err := filepath.Abs(filepath.Join("testdata", "fake_browser.js"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BRUGO_APP_BROWSER", fake)
	e := signinEngine(t)
	profile := filepath.Join(t.TempDir(), "signin-profile")
	signinCases(t, e, map[string]any{"profile": profile}, true)

	b, err := os.ReadFile(filepath.Join(profile, "fake.log"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(b)
	if strings.Contains(log, "unwatched ") {
		t.Error("a popup ran before it was watched")
	}
	for _, line := range strings.Split(log, "\n") {
		// The one callback request that may go out is the frame's.
		if strings.HasPrefix(line, "requested ") && strings.Contains(line, "code=the-code") {
			t.Errorf("the code was sent to the callback: %s", line)
		}
		if strings.HasPrefix(line, "start ") {
			f := strings.Fields(line)
			if !strings.Contains(line, "--remote-debugging-pipe") || strings.Contains(line, "remote-debugging-port") ||
				strings.Contains(line, "authorize") {
				t.Errorf("command line: %s", line)
			}
			pid, _ := strconv.Atoi(f[1])
			if alive(pid) {
				t.Errorf("browser %d is still running", pid)
			}
		}
	}

	t.Run("no profile folder", func(t *testing.T) {
		tmp := t.TempDir()
		p := newSigninProvider(t, false)
		t.Setenv("TMPDIR", tmp)
		s := startSignIn(e, p, "form", "https://brugo.invalid/callback", nil).wait(t)
		if s.err != nil {
			t.Fatal(s.err)
		}
	})

	t.Run("a program that is not there", func(t *testing.T) {
		t.Setenv("BRUGO_APP_BROWSER", filepath.Join(t.TempDir(), "no-such-browser"))
		e := signinEngine(t)
		s := startSignIn(e, newSigninProvider(t, false), "form", "https://brugo.invalid/callback", nil).wait(t)
		if s.err == nil || !strings.Contains(s.err.Error(), "can't start the browser") {
			t.Errorf("error = %v", s.err)
		}
	})
}

func TestSigninWithoutAWindow(t *testing.T) {
	t.Setenv("BRUGO_APP_BROWSER", "none")
	e := signinEngine(t)
	p := newSigninProvider(t, false)
	const invalid = "https://brugo.invalid/callback"
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{nil, "neither was found"},
		{map[string]any{"window": false}, `"In-app window" in Preferences`},
		{map[string]any{"window": false, "envBrowser": true}, "unset BRUGO_BROWSER"},
	} {
		s := startSignIn(e, p, "form", invalid, c.args).wait(t)
		if s.err == nil || !strings.Contains(s.err.Error(), "callback URL must be") || !strings.Contains(s.err.Error(), c.want) {
			t.Errorf("%v: %v", c.args, s.err)
		}
	}
	// The window is wanted and missing: the system browser and a loopback callback, and say so.
	s := startSignIn(e, p, "form", "", nil)
	<-s.announce
	if s.window != "" || !strings.Contains(s.link, "redirect_uri=http%3A%2F%2F127.0.0.1%3A") || !strings.Contains(s.note, "system browser") {
		t.Errorf("window=%q note=%q link=%q", s.window, s.note, s.link)
	}
	e.Stream("oauthCancel", nil, nil, func(map[string]any, error) {})
	s.wait(t)
}

// The real thing, without a window on screen. It needs Edge or Chrome.
func TestSigninWindowHeadless(t *testing.T) {
	t.Setenv("BRUGO_APP_BROWSER", "")
	e := signinEngine(t)
	profile := browserProfile(t)
	headless := map[string]any{"headless": true, "profile": profile}

	// Without a browser an empty callback still announces (the system browser's loopback).
	probe := newSigninProvider(t, false)
	s := startSignIn(e, probe, "hang", "", headless)
	select {
	case <-s.announce:
	case <-time.After(30 * time.Second):
		t.Fatal("nothing announced")
	}
	e.Stream("oauthCancel", nil, nil, func(map[string]any, error) {})
	s.wait(t)
	if s.window == "" {
		t.Skip("no Edge or Chrome on this machine")
	}
	t.Log("browser:", s.window)
	signinCases(t, e, headless, false)

	t.Run("self-signed certificate", func(t *testing.T) {
		p := newSigninProvider(t, true)
		args := map[string]any{"headless": true, "profile": profile, "timeoutMs": 8000}
		s := startSignIn(e, p, "form", "https://brugo.invalid/callback", args).wait(t)
		if s.err == nil || !strings.Contains(s.err.Error(), "gave up waiting") {
			t.Errorf("with verification on: %v", s.err)
		}
		e.SetPrefs(Prefs{Insecure: true})
		defer e.SetPrefs(Prefs{})
		s = startSignIn(e, p, "form", "https://brugo.invalid/callback", args).wait(t)
		if s.err != nil {
			t.Errorf("with verification off: %v", s.err)
		}
	})

	t.Run("brugo goes away", func(t *testing.T) {
		s := startSignIn(e, probe, "hang", "https://brugo.invalid/callback", headless)
		<-s.announce
		time.Sleep(2 * time.Second)
		e.Close()
		s.wait(t)
		// Windows can't remove a folder a process still has files open in.
		var err error
		for range 50 {
			if err = os.RemoveAll(profile); err == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Error(fmt.Errorf("the browser is still there: %w", err))
	})
}
