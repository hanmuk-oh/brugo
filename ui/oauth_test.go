package ui

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"
)

// authServer is a small OAuth 2.0 provider plus an API that echoes the credentials it gets.
type authServer struct {
	*httptest.Server
	mu        sync.Mutex
	challenge string
	redirect  string
	issued    int
	grants    []string
}

func newAuthServer(t *testing.T) *authServer {
	s := &authServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		switch r.URL.Path {
		case "/authorize":
			q := r.URL.Query()
			if q.Get("response_type") != "code" || q.Get("client_id") != "brugo-test" || q.Get("code_challenge_method") != "S256" {
				http.Error(w, "bad authorize request: "+r.URL.RawQuery, 400)
				return
			}
			s.challenge, s.redirect = q.Get("code_challenge"), q.Get("redirect_uri")
			back := url.Values{"code": {"the-code"}, "state": {q.Get("state")}}
			http.Redirect(w, r, s.redirect+"?"+back.Encode(), http.StatusFound)
		case "/token":
			r.ParseForm()
			grant := r.PostForm.Get("grant_type")
			s.grants = append(s.grants, grant)
			fail := func(why string) {
				w.WriteHeader(400)
				fmt.Fprintf(w, `{"error":"invalid_grant","error_description":%q}`, why)
			}
			switch grant {
			case "authorization_code":
				sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
				if r.PostForm.Get("code") != "the-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != s.challenge {
					fail("code or verifier does not match")
					return
				}
				if r.PostForm.Get("redirect_uri") != s.redirect {
					fail("redirect_uri differs")
					return
				}
			case "refresh_token":
				if r.PostForm.Get("refresh_token") != "refresh-me" {
					fail("unknown refresh token")
					return
				}
			case "client_credentials":
				if r.PostForm.Get("client_secret") != "right" {
					fail("wrong secret")
					return
				}
			}
			s.issued++
			w.Header().Set("Content-Type", "application/json")
			life := 3600
			if s.issued == 1 {
				life = 1 // the first one runs out, to force a refresh
			}
			fmt.Fprintf(w, `{"access_token":"tok-%d","token_type":"Bearer","expires_in":%d,"refresh_token":"refresh-me","scope":"read"}`, s.issued, life)
		default:
			io.WriteString(w, "auth="+r.Header.Get("Authorization"))
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func TestOAuthAuthorizationCode(t *testing.T) {
	srv := newAuthServer(t)
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	var mu sync.Mutex
	var page string
	u.tokens.open = func(link string) error { // the browser
		go func() {
			res, err := http.Get(link)
			if err != nil {
				return
			}
			defer res.Body.Close()
			b, _ := io.ReadAll(res.Body)
			mu.Lock()
			page = string(b)
			mu.Unlock()
		}()
		return nil
	}

	d.url.SetText(srv.URL + "/api")
	d.authMode = "oauth2"
	d.authValue["oauth2.grantType"] = "authorization_code"
	d.preVars = append(d.preVars, newRow("idp", srv.URL, true, nil))
	d.auth["oauth2.authorizationUrl"].SetText("{{idp}}/authorize")
	d.auth["oauth2.accessTokenUrl"].SetText("{{idp}}/token")
	d.auth["oauth2.clientId"].SetText("brugo-test")
	d.auth["oauth2.scope"].SetText("read")
	if d.authValue["oauth2.pkce"] != "true" || d.auth["oauth2.tokenHeaderPrefix"].Text() != "Bearer" {
		t.Fatalf("defaults of a new configuration: pkce=%q prefix=%q", d.authValue["oauth2.pkce"], d.auth["oauth2.tokenHeaderPrefix"].Text())
	}
	d.authValue["oauth2.autoRefreshToken"], d.authCheck["oauth2.autoRefreshToken"].Value = "true", true
	p.section = 3
	h.frame()
	h.press("S", key.ModShortcut)
	u.waitOps()
	h.frame()

	// The file keeps every field.
	u.pages = nil
	p = h.open(t, "Ping.yml")
	d, p.section = p.draft, 3
	file := read(t, u.col.Root, "Ping.yml")
	if d.authValue["oauth2.grantType"] != "authorization_code" || d.authValue["oauth2.pkce"] != "true" ||
		d.authValue["oauth2.autoRefreshToken"] != "true" || d.auth["oauth2.authorizationUrl"].Text() != "{{idp}}/authorize" ||
		d.auth["oauth2.tokenHeaderPrefix"].Text() != "Bearer" || d.dirty {
		t.Fatalf("reloaded: %+v dirty=%v\n%s", d.authValue, d.dirty, file)
	}

	send := func() string {
		t.Helper()
		h.press(key.NameReturn, key.ModShortcut)
		u.WaitRun()
		h.frame()
		r := u.results["Ping.yml"]
		if r == nil {
			t.Fatalf("no result: %s", u.summary)
		}
		return string(r.Body)
	}
	if got := send(); got != "auth=" || !strings.Contains(u.log, "Get token") {
		t.Fatalf("before signing in: %q log=%q", got, u.log)
	}

	op := func(name string) {
		u.tokenOp(name, u.tokenArgs(d), "busy")
		u.waitJobs()
		h.frame()
		u.waitJobs()
		h.frame()
	}
	op("oauthToken")
	if has, _ := u.tokens.status["has"].(bool); !has || u.tokens.status["accessToken"] != "tok-1" {
		t.Fatalf("no token: %v %q", u.tokens.status, u.tokens.err)
	}
	mu.Lock()
	if !strings.Contains(page, "Signed in") {
		t.Errorf("callback page: %q", page)
	}
	mu.Unlock()
	p.list.Position.Offset = 2000
	h.shot(t, "oauth-token")

	time.Sleep(1100 * time.Millisecond) // tok-1 runs out; sending refreshes it
	if got := send(); got != "auth=Bearer tok-2" {
		t.Fatalf("after expiry: %q (%s)", got, u.log)
	}
	if strings.Contains(u.log, "tok-") || strings.Contains(u.log, "refresh-me") {
		t.Errorf("a token was logged: %q", u.log)
	}
	console, _ := u.engine.Console()
	for _, l := range console {
		if strings.Contains(l.Text, "tok-") || strings.Contains(l.Text, "refresh-me") {
			t.Errorf("a token was logged: %q", l.Text)
		}
	}

	op("oauthRefresh")
	if u.tokens.status["accessToken"] != "tok-3" {
		t.Fatalf("refresh: %v %q", u.tokens.status, u.tokens.err)
	}
	u.tokens.show.Value = true
	p.list.Position.Offset = 2000
	h.shot(t, "oauth-token-shown")
	op("oauthClear")
	if has, _ := u.tokens.status["has"].(bool); has {
		t.Fatalf("still there: %v", u.tokens.status)
	}
	if got := send(); got != "auth=" {
		t.Fatalf("after clearing: %q", got)
	}
	if want := "authorization_code|refresh_token|refresh_token"; strings.Join(srv.grants, "|") != want {
		t.Errorf("grants = %v", srv.grants)
	}

	// A provider that says no, and a callback brugo could never receive.
	d.authValue["oauth2.grantType"] = "client_credentials"
	d.auth["oauth2.clientSecret"].SetText("wrong")
	op("oauthToken")
	if !strings.Contains(u.tokens.err, "wrong secret") {
		t.Errorf("error = %q", u.tokens.err)
	}
	d.auth["oauth2.clientSecret"].SetText("right")
	op("oauthToken")
	if u.tokens.status["accessToken"] != "tok-4" {
		t.Errorf("client credentials: %v %q", u.tokens.status, u.tokens.err)
	}
	if got := send(); got != "auth=Bearer tok-4" {
		t.Errorf("client credentials send: %q", got)
	}
	d.authValue["oauth2.grantType"] = "authorization_code"
	d.auth["oauth2.callbackUrl"].SetText("https://example.com/cb")
	op("oauthToken")
	if !strings.Contains(u.tokens.err, "callback URL must be") {
		t.Errorf("error = %q", u.tokens.err)
	}
	p.list.Position.Offset = 2000
	h.shot(t, "oauth-error")

	// Waiting for a browser that never comes back can be cancelled.
	d.auth["oauth2.callbackUrl"].SetText("")
	u.tokens.open = func(string) error { return nil }
	u.tokenOp("oauthToken", u.tokenArgs(d), "Waiting for you to sign in in the browser…")
	for u.tokens.link == "" {
		(<-u.events)()
	}
	if !strings.Contains(u.tokens.link, "redirect_uri=http%3A%2F%2F127.0.0.1%3A") {
		t.Errorf("link = %s", u.tokens.link)
	}
	p.list.Position.Offset = 2000
	h.shot(t, "oauth-waiting")
	u.engine.Stream("oauthCancel", nil, nil, func(map[string]any, error) {})
	u.waitJobs()
	if !strings.Contains(u.tokens.err, "cancelled") {
		t.Errorf("cancel: %q", u.tokens.err)
	}
}

// The usual Bruno setup: the folder or collection has the OAuth settings, requests inherit them.
func TestOAuthInherited(t *testing.T) {
	srv := newAuthServer(t)
	h := liveHarness(t)
	u := h.u
	u.tokens.open = func(link string) error {
		go func() {
			if res, err := http.Get(link); err == nil {
				res.Body.Close()
			}
		}()
		return nil
	}
	u.newFolder("")
	h.answer("Api")
	u.newRequest("Api")
	h.answer("Ping")
	d := h.open(t, "Api/Ping.yml").draft
	d.url.SetText(srv.URL + "/api")
	d.authMode = "inherit"
	h.press("S", key.ModShortcut)
	u.waitOps()

	for i, key_ := range []string{collectionSel, "Api"} {
		p := h.open(t, key_)
		f := p.draft
		f.authMode = "oauth2"
		f.authValue["oauth2.grantType"] = "authorization_code"
		f.auth["oauth2.authorizationUrl"].SetText(srv.URL + "/authorize")
		f.auth["oauth2.accessTokenUrl"].SetText(srv.URL + "/token")
		f.auth["oauth2.clientId"].SetText("brugo-test")
		h.press("S", key.ModShortcut)
		u.waitOps()
		h.frame()
		u.tokenOp("oauthClear", u.tokenArgs(f), "busy")
		u.waitJobs()
		u.tokenOp("oauthToken", u.tokenArgs(f), "busy")
		u.waitJobs()
		want := fmt.Sprintf("tok-%d", i+1)
		if u.tokens.status["accessToken"] != want {
			t.Fatalf("%q: %v %q", key_, u.tokens.status, u.tokens.err)
		}
		h.open(t, "Api/Ping.yml")
		h.press(key.NameReturn, key.ModShortcut)
		u.WaitRun()
		h.frame()
		if r := u.results["Api/Ping.yml"]; r == nil || string(r.Body) != "auth=Bearer "+want {
			t.Fatalf("%q: sent %+v (%s)", key_, r, u.log)
		}
	}
}

// The window is the default; the preference and BRUGO_BROWSER keep to the system browser.
func TestSignInChoice(t *testing.T) {
	h := newHarness(t)
	u := h.u
	choice := func() (any, any) {
		a := u.tokenArgs(newDraft(kindCollection, "", map[string]any{}, map[string]any{}))
		return a["window"], a["envBrowser"]
	}
	if w, env := choice(); w != true || env != false {
		t.Errorf("default: window=%v env=%v", w, env)
	}
	u.cfg.Prefs.SignIn = "system"
	if w, _ := choice(); w != false {
		t.Error("system browser preference ignored")
	}
	u.cfg.Prefs.SignIn = ""
	t.Setenv("BRUGO_BROWSER", "some-browser")
	if w, env := choice(); w != false || env != true {
		t.Errorf("BRUGO_BROWSER: window=%v env=%v", w, env)
	}
}
