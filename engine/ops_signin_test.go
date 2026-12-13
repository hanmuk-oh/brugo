package engine

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// provider is an authorization server whose "case" parameter chooses how it gets to the
// callback; see runner/signin_test.go.
func provider(t *testing.T) *httptest.Server {
	var mu sync.Mutex
	var challenge, redirect, state string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		page := func(body string) { io.WriteString(w, "<!doctype html><body>"+body) }
		back := func() string {
			sep := "?"
			if strings.Contains(redirect, "?") {
				sep = "&"
			}
			return redirect + sep + url.Values{"code": {"the-code"}, "state": {state}}.Encode()
		}
		script := func(js string) { page("<script>" + js + "</script>") }
		switch r.URL.Path {
		case "/authorize":
			q := r.URL.Query()
			challenge, redirect, state = q.Get("code_challenge"), q.Get("redirect_uri"), q.Get("state")
			switch q.Get("case") {
			case "form":
				page(`<form method="post" action="/approve"><input type="hidden" name="user" value="x"></form>`)
			case "direct":
				http.Redirect(w, r, back(), http.StatusFound)
			case "script":
				script(`location.href="` + back() + `"`)
			case "popup":
				script(`window.open("` + back() + `")`)
			case "denied":
				http.Redirect(w, r, redirect+"?error=access_denied", http.StatusFound)
			case "badstate":
				script(`location.href="` + redirect + `?code=the-code&state=other"`)
			case "close":
				page("<!--fake:close-->")
			default:
				page("waiting")
			}
		case "/approve":
			http.Redirect(w, r, back(), http.StatusFound)
		case "/token":
			r.ParseForm()
			sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if r.PostForm.Get("code") != "the-code" || r.PostForm.Get("redirect_uri") != redirect ||
				base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
				w.WriteHeader(400)
				return
			}
			io.WriteString(w, `{"access_token":"secret-token","token_type":"Bearer"}`)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

type client struct {
	t     *testing.T
	in    io.WriteCloser
	lines chan map[string]any
	held  []map[string]any
	seq   int
}

func serve(t *testing.T) *client {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() { Serve(inR, outW); outW.Close() }()
	c := &client{t: t, in: inW, lines: make(chan map[string]any, 100)}
	go func() {
		s := bufio.NewScanner(outR)
		for s.Scan() {
			var m map[string]any
			json.Unmarshal(s.Bytes(), &m)
			c.lines <- m
		}
	}()
	t.Cleanup(func() { inW.Close() })
	return c
}

func (c *client) send(msg map[string]any) int {
	c.seq++
	msg["id"] = c.seq
	b, _ := json.Marshal(msg)
	c.in.Write(append(b, '\n'))
	return c.seq
}

// next is the next message of command id that is an event, or its final reply.
func (c *client) next(id int, event bool) map[string]any {
	c.t.Helper()
	match := func(m map[string]any) bool {
		_, ev := m["event"]
		return m["id"] == float64(id) && ev == event
	}
	for i, m := range c.held {
		if match(m) {
			c.held = append(c.held[:i], c.held[i+1:]...)
			return m
		}
	}
	for {
		select {
		case m := <-c.lines:
			if match(m) {
				return m
			}
			c.held = append(c.held, m)
		case <-time.After(40 * time.Second):
			c.t.Fatal("no message")
		}
	}
}

func signIn(c *client, p *httptest.Server, kind, callback string, more map[string]any) int {
	msg := map[string]any{"op": "oauthToken", "path": "", "window": true, "config": map[string]any{
		"grantType": "authorization_code", "clientId": "id", "pkce": true, "callbackUrl": callback,
		"authorizationUrl": "{{base}}/authorize?case=" + kind, "accessTokenUrl": "{{base}}/token",
	}, "vars": []map[string]any{{"name": "base", "value": p.URL, "enabled": true}}}
	for k, v := range more {
		msg[k] = v
	}
	return c.send(msg)
}

func fails(t *testing.T, reply map[string]any, want string) {
	t.Helper()
	if msg, _ := reply["error"].(string); reply["ok"] != false || !strings.Contains(msg, want) {
		t.Errorf("reply %v, want error %q", reply, want)
	}
}

const invalid = "https://brugo.invalid/callback"

func TestSigninWindow(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("the stand-in browser needs node")
	}
	fake, _ := filepath.Abs(filepath.Join("..", "runner", "testdata", "fake_browser.js"))
	t.Setenv("BRUGO_APP_BROWSER", fake)
	p, c := provider(t), serve(t)
	profile := filepath.Join(t.TempDir(), "profile")
	more := map[string]any{"profile": profile}

	for _, tc := range []struct{ kind, callback, problem string }{
		{"form", invalid, ""},
		{"direct", invalid, ""},
		{"script", invalid + "?tenant=a", ""},
		{"popup", invalid, ""},
		{"direct", "brugo-test://callback", ""},
		{"script", "brugo-test://callback", ""},
		{"form", "", ""},
		{"denied", invalid, "authorization refused: access_denied"},
		{"badstate", invalid, "expected state"},
		{"close", invalid, "window was closed"},
	} {
		id := signIn(c, p, tc.kind, tc.callback, more)
		if ev := c.next(id, true); ev["event"] != "authorize" || ev["result"].(map[string]any)["window"] != "sign-in" {
			t.Fatal(ev)
		}
		reply := c.next(id, false)
		if tc.problem != "" {
			fails(t, reply, tc.problem)
		} else if reply["accessToken"] != "secret-token" || reply["has"] != true {
			t.Error(tc.kind, tc.callback, reply)
		}
	}

	// Cancel, a newer sign-in, and a timeout each end a waiting one.
	id := signIn(c, p, "hang", invalid, more)
	c.next(id, true)
	c.send(map[string]any{"op": "oauthCancel"})
	fails(t, c.next(id, false), "cancelled")
	first := signIn(c, p, "hang", invalid, more)
	c.next(first, true)
	second := signIn(c, p, "direct", invalid, more)
	fails(t, c.next(first, false), "cancelled")
	if reply := c.next(second, false); reply["ok"] != true {
		t.Error(reply)
	}
	id = signIn(c, p, "hang", invalid, map[string]any{"profile": profile, "timeoutMs": 1500})
	fails(t, c.next(id, false), "gave up waiting")

	// Closing the engine takes the window with it.
	id = signIn(c, p, "hang", invalid, more)
	c.next(id, true)
	time.Sleep(time.Second)
	c.in.Close()
	var data []byte
	var err error
	for range 100 {
		if data, err = os.ReadFile(filepath.Join(profile, "fake.log")); err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(data), "\nclosed") == strings.Count(string(data), "start ") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if starts, closed := strings.Count(string(data), "start "), strings.Count(string(data), "\nclosed"); starts != closed {
		t.Errorf("%d browsers started, %d closed", starts, closed)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "unwatched ") {
			t.Error("a popup ran before it was watched")
		}
		if strings.HasPrefix(line, "requested ") && strings.Contains(line, "code=the-code") {
			t.Error("the code was sent to the callback")
		}
		if strings.HasPrefix(line, "start ") && (!strings.Contains(line, "--remote-debugging-pipe") || strings.Contains(line, "authorize")) {
			t.Error("command line:", line)
		}
	}

	t.Setenv("BRUGO_APP_BROWSER", filepath.Join(t.TempDir(), "no-such-browser"))
	c = serve(t)
	id = signIn(c, p, "form", invalid, nil)
	fails(t, c.next(id, false), "can't start the browser")
}

func TestSigninSystemBrowser(t *testing.T) {
	t.Setenv("BRUGO_APP_BROWSER", "none")
	p, c := provider(t), serve(t)
	for _, tc := range []struct {
		more map[string]any
		want string
	}{
		{nil, "neither was found"},
		{map[string]any{"window": false}, `"In-app window" in Preferences`},
		{map[string]any{"window": false, "envBrowser": true}, "unset BRUGO_BROWSER"},
	} {
		fails(t, c.next(signIn(c, p, "direct", invalid, tc.more), false), tc.want)
	}
	id := signIn(c, p, "direct", "", nil)
	result := c.next(id, true)["result"].(map[string]any)
	if !strings.Contains(result["note"].(string), "system browser") {
		t.Error(result)
	}
	// The browser: follow to the provider and on to the loopback callback.
	resp, err := http.Get(result["url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if reply := c.next(id, false); reply["accessToken"] != "secret-token" {
		t.Error(reply)
	}
	args := map[string]any{"op": "oauthStatus", "config": map[string]any{"accessTokenUrl": p.URL + "/token"}}
	if reply := c.next(c.send(args), false); reply["has"] != true {
		t.Error(reply)
	}
	args["op"] = "oauthClear"
	if reply := c.next(c.send(args), false); reply["has"] != false {
		t.Error(reply)
	}
}

// A callback brugo can't listen for is finished by pasting the address the browser ended at,
// which is checked like one that arrives by itself.
func TestSigninPaste(t *testing.T) {
	p, c := provider(t), serve(t)
	fails(t, c.next(c.send(map[string]any{"op": "oauthPaste", "address": "https://app.invalid/cb?code=x"}), false), "no sign-in is waiting")
	for _, callback := range []string{"https://app.invalid/cb", ""} {
		id := signIn(c, p, "direct", callback, map[string]any{"window": false, "paste": true})
		result := c.next(id, true)["result"].(map[string]any)
		if (result["paste"] == true) != (callback != "") {
			t.Error(callback, result)
		}
		u, err := url.Parse(result["url"].(string))
		if err != nil {
			t.Fatal(err)
		}
		// The browser: the provider sends it to the callback, which nothing serves.
		stop := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := stop.Get(u.String())
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		back := resp.Header.Get("Location")
		for _, tc := range []struct{ address, want string }{
			{"https://elsewhere.invalid/cb?code=the-code&state=" + u.Query().Get("state"), "not the callback"},
			{result["redirect"].(string), "not the callback"},
			{result["redirect"].(string) + "?code=the-code&state=other", "expected state"},
		} {
			fails(t, c.next(c.send(map[string]any{"op": "oauthPaste", "address": tc.address}), false), tc.want)
		}
		if reply := c.next(c.send(map[string]any{"op": "oauthPaste", "address": "  " + back + "\n"}), false); reply["ok"] != true {
			t.Fatal(reply)
		}
		if reply := c.next(id, false); reply["accessToken"] != "secret-token" {
			t.Fatal(reply)
		}
		args := map[string]any{"op": "oauthClear", "config": map[string]any{"accessTokenUrl": p.URL + "/token"}}
		c.next(c.send(args), false)
	}
	// A refusal that carries the state ends the sign-in.
	id := signIn(c, p, "direct", "myapp://cb", map[string]any{"window": false, "paste": true})
	result := c.next(id, true)["result"].(map[string]any)
	u, _ := url.Parse(result["url"].(string))
	c.send(map[string]any{"op": "oauthPaste", "address": "myapp://cb?error=access_denied&state=" + u.Query().Get("state")})
	fails(t, c.next(id, false), "access_denied")
}
