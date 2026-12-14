package engine

// The OAuth 2.0 token operations: signing in, and showing and clearing what is held.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/hanmuk-oh/brugo/internal/engine/format"
	"github.com/hanmuk-oh/brugo/internal/engine/httpx"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

// The code that knows environments, collection files and preferences sets these two, so that
// token operations see what a run sees. Neither is called with the session locked.
var (
	// signinScopes is every variable visible at a request or folder ("" = the collection);
	// vars are the editor's unsaved request variables.
	signinScopes = func(s *Session, path string, vars []model.KV) (*model.Scopes, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		out := &model.Scopes{Process: map[string]string{}, Runtime: map[string]any{}, Request: map[string]any{}}
		for _, kv := range os.Environ() {
			k, v, _ := strings.Cut(kv, "=")
			out.Process[k] = v
		}
		if s.Root != "" {
			if data, err := os.ReadFile(s.Root + "/.env"); err == nil {
				for k, v := range format.ParseDotEnv(data) {
					out.Process[k] = v
				}
			}
		}
		for k, v := range s.Runtime {
			out.Runtime[k] = v
		}
		for _, kv := range vars {
			if kv.Enabled && kv.Name != "" {
				out.Request[kv.Name] = kv.Value
			}
		}
		return out, nil
	}
	// signinOptions is how a request to the token URL is sent: preferences, and the
	// collection's proxy and client certificates.
	signinOptions = func(s *Session, tokenURL string, vars *model.Scopes) (httpx.Options, error) {
		return httpx.Options{ProxyMode: "system"}, nil
	}
)

type signin struct {
	store *httpx.TokenStore
	mu    sync.Mutex
	stop  context.CancelFunc // of the sign-in that is waiting
	wait  *pasteWait         // the sign-in that takes a pasted callback address, if any
}

// pasteWait is a sign-in that can be answered by the address the browser was sent to.
type pasteWait struct {
	flow   *httpx.AuthFlow
	answer chan callback
}

type callback struct {
	code string
	err  error
}

// expect makes w the sign-in that paste answers; done takes it back.
func (v *signin) expect(w *pasteWait) (done func()) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.wait = w
	return func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.wait == w {
			v.wait = nil
		}
	}
}

// paste answers the waiting sign-in with the callback's address, checked as one that arrives
// by itself is. The address holds the code, so no error repeats it.
func (v *signin) paste(address string) error {
	v.mu.Lock()
	w := v.wait
	v.mu.Unlock()
	if w == nil {
		return errors.New("no sign-in is waiting for an address")
	}
	address = strings.TrimSpace(address)
	if !w.flow.Matches(address) {
		return fmt.Errorf("that is not the callback address: it should start with %s and carry the code", w.flow.Redirect)
	}
	got, err := url.Parse(address)
	if err != nil {
		return errors.New("the callback is not a URL")
	}
	code, err := w.flow.Code(address)
	if err != nil && got.Query().Get("state") != w.flow.State {
		return err // not this sign-in's answer: keep waiting
	}
	select {
	case w.answer <- callback{code, err}:
	default:
	}
	return nil
}

// signinOf is the session's tokens and sign-in; it locks s.mu itself.
func signinOf(s *Session) *signin {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.State["oauth"].(*signin)
	if !ok {
		v = &signin{store: httpx.NewTokenStore()}
		s.State["oauth"] = v
	}
	return v
}

// tokenStore is the session's OAuth 2.0 tokens, which runs use too.
func tokenStore(s *Session) *httpx.TokenStore { return signinOf(s).store }

func (v *signin) cancel() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.stop != nil {
		v.stop()
		v.stop = nil
	}
}

// begin replaces the waiting sign-in: there is one at a time.
func (v *signin) begin() (context.Context, context.CancelFunc) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.stop != nil {
		v.stop()
	}
	ctx, stop := context.WithCancel(context.Background())
	v.stop = stop
	return ctx, stop
}

type tokenMessage struct {
	Path       string
	Config     map[string]any
	Vars       []model.KV
	Window     bool
	EnvBrowser bool
	Paste      bool // the caller can send the callback's address with oauthPaste
	Profile    string
	Headless   bool
	TimeoutMs  int
}

type tokenCall struct {
	msg    tokenMessage
	root   string
	config httpx.OAuthConfig
	signin *signin
	scopes *model.Scopes
}

func readTokenCall(s *Session, c *Call) (*tokenCall, error) {
	t := &tokenCall{signin: signinOf(s)}
	if err := c.Bind(&t.msg); err != nil {
		return nil, err
	}
	var err error
	if t.scopes, err = signinScopes(s, t.msg.Path, t.msg.Vars); err != nil {
		return nil, err
	}
	s.mu.Lock()
	t.root = s.Root
	s.mu.Unlock()
	t.config = httpx.ParseOAuthConfig(t.msg.Config, t.scopes)
	// The buttons of the Auth tab put the client in the body unless told otherwise.
	if t.config.CredentialsPlacement == "" {
		t.config.CredentialsPlacement = "body"
	}
	return t, nil
}

func (t *tokenCall) status() (map[string]any, error) {
	b, err := json.Marshal(t.signin.store.Status(t.root, t.config))
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	return out, json.Unmarshal(b, &out)
}

func tokenOp(do func(s *Session, c *Call, t *tokenCall) error) Handler {
	return func(s *Session, c *Call) (map[string]any, error) {
		t, err := readTokenCall(s, c)
		if err != nil {
			return nil, err
		}
		if do != nil {
			if err := do(s, c, t); err != nil {
				return nil, err
			}
		}
		return t.status()
	}
}

func init() {
	registerAsync("oauthStatus", tokenOp(nil))
	registerAsync("oauthToken", tokenOp(getToken))
	registerAsync("oauthRefresh", tokenOp(func(s *Session, _ *Call, t *tokenCall) error {
		endpoint := t.config.RefreshTokenURL
		if endpoint == "" {
			endpoint = t.config.AccessTokenURL
		}
		o, err := signinOptions(s, endpoint, t.scopes)
		if err != nil {
			return err
		}
		return t.signin.store.Refresh(context.Background(), t.root, t.config, o)
	}))
	register("oauthClear", tokenOp(func(_ *Session, _ *Call, t *tokenCall) error {
		t.signin.store.Clear(t.root, t.config)
		return nil
	}))
	register("oauthCancel", func(s *Session, _ *Call) (map[string]any, error) {
		signinOf(s).cancel()
		return nil, nil
	})
	register("oauthPaste", func(s *Session, c *Call) (map[string]any, error) {
		var msg struct{ Address string }
		if err := c.Bind(&msg); err != nil {
			return nil, err
		}
		return nil, signinOf(s).paste(msg.Address)
	})
	closers = append(closers, func(s *Session) { signinOf(s).cancel() })
}

func getToken(s *Session, c *Call, t *tokenCall) error {
	if t.config.AccessTokenURL == "" {
		return errors.New("Access Token URL is required")
	}
	if t.config.ClientID == "" {
		return errors.New("Client ID is required")
	}
	o, err := signinOptions(s, t.config.AccessTokenURL, t.scopes)
	if err != nil {
		return err
	}
	if t.config.GrantType != "authorization_code" {
		return t.signin.store.Fetch(context.Background(), t.root, t.config, o)
	}
	// Says what is wrong with the Authorization URL before anything is opened.
	if _, err := httpx.Authorize(t.config, ""); err != nil {
		return err
	}
	ctx, done := t.signin.begin()
	defer done()
	browser, found := httpx.Browser{}, false
	if t.msg.Window {
		browser, found = httpx.FindBrowser()
	}
	var flow *httpx.AuthFlow
	var code string
	if found {
		flow, code, err = windowCode(ctx, c, t, browser, o.Insecure)
	} else {
		flow, code, err = loopbackCode(ctx, c, t)
	}
	if err != nil {
		return err
	}
	return t.signin.store.Exchange(context.Background(), t.root, flow, code, o)
}

func windowCode(ctx context.Context, c *Call, t *tokenCall, browser httpx.Browser, insecure bool) (*httpx.AuthFlow, string, error) {
	redirect := t.config.CallbackURL
	if redirect == "" {
		// Nothing has to listen there: the window never requests it.
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, "", err
		}
		redirect = "http://" + l.Addr().String() + "/callback"
		l.Close()
	}
	if u, err := url.Parse(redirect); err != nil || u.Scheme == "" {
		return nil, "", errors.New("the callback URL is not a URL")
	}
	flow, err := httpx.Authorize(t.config, redirect)
	if err != nil {
		return nil, "", err
	}
	timeout := 5 * time.Minute
	if t.msg.TimeoutMs > 0 {
		timeout = time.Duration(t.msg.TimeoutMs) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c.Event("authorize", map[string]any{"result": map[string]any{"window": browser.Name}})
	window, err := httpx.OpenWindow(ctx, browser, flow.URL, httpx.WindowOptions{
		Profile: t.msg.Profile, Headless: t.msg.Headless, Insecure: insecure, Matches: flow.Matches})
	if err != nil {
		return nil, "", err
	}
	defer window.Close()
	address, err := window.Wait(ctx)
	if err != nil {
		return nil, "", err
	}
	code, err := flow.Code(address)
	return flow, code, err
}

// loopbackCode is the system browser's way: the UI opens the address and brugo listens. A
// caller that can paste may answer instead, and is the only way for a callback URL brugo
// can't listen on.
func loopbackCode(ctx context.Context, c *Call, t *tokenCall) (*httpx.AuthFlow, string, error) {
	listener, err := httpx.Listen(t.config.CallbackURL)
	note := ""
	if t.msg.Window {
		note = "No Edge or Chrome was found, so the system browser is used."
	}
	var flow *httpx.AuthFlow
	switch {
	case err == nil:
		defer listener.Close()
		flow, err = listener.Authorize(t.config)
	case t.msg.Paste && t.config.CallbackURL != "":
		if u, bad := url.Parse(t.config.CallbackURL); bad != nil || u.Scheme == "" {
			return nil, "", errors.New("the callback URL is not a URL")
		}
		if !errors.Is(err, httpx.ErrCallbackURL) {
			note = err.Error()
		}
		flow, err = httpx.Authorize(t.config, t.config.CallbackURL)
	case errors.Is(err, httpx.ErrCallbackURL):
		otherwise := `For other callback URLs, set OAuth sign-in to "In-app window" in Preferences.`
		if t.msg.Window {
			otherwise = "Other callback URLs need Edge or Chrome for the in-app window, and neither was found."
		} else if t.msg.EnvBrowser {
			otherwise = "For other callback URLs, unset BRUGO_BROWSER to use the in-app window."
		}
		return nil, "", errors.New(err.Error() + ". " + otherwise)
	}
	if err != nil {
		return nil, "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	answer := make(chan callback, 1)
	if t.msg.Paste {
		defer t.signin.expect(&pasteWait{flow, answer})()
	}
	c.Event("authorize", map[string]any{"result": map[string]any{"url": flow.URL, "redirect": flow.Redirect, "note": note, "paste": listener == nil}})
	heard := make(chan callback, 1)
	if listener != nil {
		go func() {
			code, err := listener.Wait(ctx)
			heard <- callback{code, err}
		}()
	}
	var got callback
	select {
	case got = <-answer:
	case got = <-heard:
	case <-ctx.Done():
		got.err = errors.New("cancelled")
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			got.err = errors.New("gave up waiting for the browser after 5 minutes")
		}
	}
	return flow, got.code, got.err
}
