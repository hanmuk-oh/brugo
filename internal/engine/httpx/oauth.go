package httpx

// OAuth 2.0 as runner/sidecar_tools.js does it. Tokens are kept in memory only, per collection,
// and neither they nor the authorization code are written anywhere.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

type OAuthParam struct {
	Name, Value, SendIn string // SendIn: headers|body|queryparams
}

// OAuthConfig is a request's OAuth 2.0 settings with their variables filled in.
type OAuthConfig struct {
	GrantType        string // client_credentials|password|authorization_code
	AccessTokenURL   string
	RefreshTokenURL  string
	AuthorizationURL string
	CallbackURL      string
	ClientID         string
	ClientSecret     string
	Username         string
	Password         string
	Scope            string
	State            string
	CredentialsID    string
	// "body" or "basic_auth_header"; "" is the header, except with authorization_code.
	CredentialsPlacement string
	TokenPlacement       string // header|url
	TokenHeaderPrefix    string
	TokenQueryKey        string
	TokenSource          string // access_token|id_token
	PKCE                 bool
	AutoFetchToken       bool
	AutoRefreshToken     bool

	AuthorizationParams, TokenParams, RefreshParams []OAuthParam
}

// ParseOAuthConfig reads model.Auth.OAuth2; vars may be nil if it is filled in already.
func ParseOAuthConfig(m map[string]any, vars *model.Scopes) OAuthConfig {
	str := func(v any) string {
		if vars == nil {
			return text(v)
		}
		return vars.Interpolate(text(v))
	}
	s := func(key string) string { return str(m[key]) }
	on := func(key string, def bool) bool {
		switch v := m[key].(type) {
		case bool:
			return v
		case string:
			return v == "true"
		}
		return def
	}
	c := OAuthConfig{
		GrantType: s("grantType"), AccessTokenURL: s("accessTokenUrl"), RefreshTokenURL: s("refreshTokenUrl"),
		AuthorizationURL: s("authorizationUrl"), CallbackURL: s("callbackUrl"), ClientID: s("clientId"),
		ClientSecret: s("clientSecret"), Username: s("username"), Password: s("password"), Scope: s("scope"),
		State: s("state"), CredentialsID: s("credentialsId"), CredentialsPlacement: s("credentialsPlacement"),
		TokenPlacement: s("tokenPlacement"), TokenHeaderPrefix: s("tokenHeaderPrefix"),
		TokenQueryKey: s("tokenQueryKey"), TokenSource: s("tokenSource"),
		PKCE: on("pkce", false), AutoFetchToken: on("autoFetchToken", true), AutoRefreshToken: on("autoRefreshToken", false),
	}
	extra, _ := m["additionalParameters"].(map[string]any)
	params := func(key string) (out []OAuthParam) {
		list, _ := extra[key].([]any)
		for _, e := range list {
			p, ok := e.(map[string]any)
			if !ok || p["enabled"] == false {
				continue
			}
			if name := str(p["name"]); name != "" {
				out = append(out, OAuthParam{name, str(p["value"]), str(p["sendIn"])})
			}
		}
		return out
	}
	c.AuthorizationParams, c.TokenParams, c.RefreshParams = params("authorization"), params("token"), params("refresh")
	return c
}

// ApplyToken puts a token on a built request, where the settings say.
func ApplyToken(r *model.HTTPRequest, c OAuthConfig, token string) {
	switch {
	case token == "":
	case c.TokenPlacement == "" || c.TokenPlacement == "header":
		setHeader(r, "Authorization", strings.TrimSpace(c.TokenHeaderPrefix+" "+token))
	default:
		key := c.TokenQueryKey
		if key == "" {
			key = "access_token"
		}
		r.URL = sendable(setQuery(r.URL, key, token))
	}
}

// TokenStatus is what the UI shows of a token.
type TokenStatus struct {
	Has         bool   `json:"has"`
	AccessToken string `json:"accessToken,omitempty"`
	TokenType   string `json:"tokenType,omitempty"`
	Scope       string `json:"scope,omitempty"`
	ObtainedAt  int64  `json:"obtainedAt,omitempty"` // Unix ms
	ExpiresAt   int64  `json:"expiresAt,omitempty"`
	Refreshable bool   `json:"refreshable,omitempty"`
}

type token struct {
	access, refresh, id, kind, scope string
	obtained, expires                time.Time // expires is zero if the server did not say
}

func (t *token) expired() bool { return !t.expires.IsZero() && time.Now().After(t.expires) }

func (t *token) use(c OAuthConfig) string {
	if c.TokenSource == "id_token" {
		return t.id
	}
	return t.access
}

type tokenKey struct{ root, url, id string }

func keyOf(root string, c OAuthConfig) tokenKey {
	return tokenKey{root, c.AccessTokenURL, c.CredentialsID}
}

// TokenStore holds the tokens of the collections, by root folder. It is safe for concurrent use.
type TokenStore struct {
	mu     sync.Mutex
	tokens map[tokenKey]*token
}

func NewTokenStore() *TokenStore { return &TokenStore{tokens: map[tokenKey]*token{}} }

func (s *TokenStore) get(root string, c OAuthConfig) *token {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokens[keyOf(root, c)]
}

func (s *TokenStore) put(root string, c OAuthConfig, t *token) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[keyOf(root, c)] = t
}

// Status is the "oauthStatus" reply.
func (s *TokenStore) Status(root string, c OAuthConfig) TokenStatus {
	t := s.get(root, c)
	if t == nil || c.AccessTokenURL == "" {
		return TokenStatus{}
	}
	out := TokenStatus{Has: true, AccessToken: t.use(c), TokenType: t.kind, Scope: t.scope,
		ObtainedAt: t.obtained.UnixMilli(), Refreshable: t.refresh != ""}
	if !t.expires.IsZero() {
		out.ExpiresAt = t.expires.UnixMilli()
	}
	return out
}

// Variables is the {{$oauth2.<id>.access_token}} values of a collection, for Scopes.Runtime.
func (s *TokenStore) Variables(root string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]any{}
	for k, t := range s.tokens {
		if k.root == root && t.access != "" {
			out["$oauth2."+k.id+".access_token"] = t.access
		}
	}
	return out
}

// Clear drops a token ("oauthClear").
func (s *TokenStore) Clear(root string, c OAuthConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tokens, keyOf(root, c))
}

// postGrant sends a grant to a token endpoint, with the TLS and proxy of o. Errors name only
// what the server said was wrong.
func postGrant(ctx context.Context, c OAuthConfig, endpoint string, form url.Values, extra []OAuthParam, o Options) (*token, error) {
	if endpoint == "" {
		return nil, errors.New("Access Token URL is required")
	}
	r := &model.HTTPRequest{Method: "POST", URL: endpoint, TimeoutMs: 30000, Headers: []model.KV{
		{Name: "Content-Type", Value: "application/x-www-form-urlencoded"},
		{Name: "Accept", Value: "application/json"},
	}}
	if !strings.Contains(r.URL, "://") {
		r.URL = "http://" + r.URL
	}
	placement := c.CredentialsPlacement
	if placement == "" && c.GrantType != "authorization_code" {
		placement = "basic_auth_header"
	}
	if placement == "basic_auth_header" {
		setHeader(r, "Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(c.ClientID+":"+c.ClientSecret)))
	} else {
		form.Set("client_id", c.ClientID)
		if c.ClientSecret != "" {
			form.Set("client_secret", c.ClientSecret)
		}
	}
	for _, p := range extra {
		switch p.SendIn {
		case "headers":
			setHeader(r, p.Name, p.Value)
		case "body":
			form.Set(p.Name, p.Value)
		case "queryparams":
			r.URL = setQuery(r.URL, p.Name, p.Value)
		}
	}
	r.Body = []byte(form.Encode())
	o.TimeoutMs, o.NoRedirects, o.Jar = 30000, false, nil
	resp, err := Send(ctx, r, o)
	if err != nil {
		return nil, fmt.Errorf("token request failed: %w", err)
	}
	body := map[string]any{}
	if json.Unmarshal(resp.Body, &body) != nil {
		// Some providers answer form-encoded.
		values, _ := url.ParseQuery(string(resp.Body))
		for k := range values {
			body[k] = values.Get(k)
		}
	}
	str := func(key string) string { s, _ := body[key].(string); return s }
	said := str("error")
	if d := str("error_description"); d != "" {
		said = strings.TrimPrefix(said+": "+d, ": ")
	}
	if resp.Status >= 300 {
		return nil, errors.New(strings.TrimSpace(fmt.Sprintf("token request failed with %d %s", resp.Status, said)))
	}
	if str("error") != "" {
		return nil, fmt.Errorf("token request refused: %s", said)
	}
	t := &token{access: str("access_token"), refresh: str("refresh_token"), id: str("id_token"),
		kind: str("token_type"), scope: str("scope"), obtained: time.Now()}
	if t.access == "" && t.id == "" {
		return nil, fmt.Errorf("no access token in the response (status %d)", resp.Status)
	}
	seconds, _ := body["expires_in"].(float64)
	if s := str("expires_in"); s != "" {
		seconds, _ = strconv.ParseFloat(s, 64)
	}
	if seconds > 0 {
		t.expires = t.obtained.Add(time.Duration(min(seconds, 1e9)) * time.Second)
	}
	return t, nil
}

// Fetch gets a new token by the client_credentials or password grant ("oauthToken"). The
// authorization_code grant goes through Authorize and Exchange instead.
func (s *TokenStore) Fetch(ctx context.Context, root string, c OAuthConfig, o Options) error {
	if c.ClientID == "" {
		return errors.New("Client ID is required")
	}
	form := url.Values{"grant_type": {c.GrantType}}
	switch c.GrantType {
	case "password":
		form.Set("username", c.Username)
		form.Set("password", c.Password)
	case "client_credentials":
	default:
		return fmt.Errorf("unsupported grant type: %s", c.GrantType)
	}
	if strings.TrimSpace(c.Scope) != "" {
		form.Set("scope", c.Scope)
	}
	t, err := postGrant(ctx, c, c.AccessTokenURL, form, c.TokenParams, o)
	if err != nil {
		return err
	}
	s.put(root, c, t)
	return nil
}

// Refresh trades the refresh token for a new token ("oauthRefresh").
func (s *TokenStore) Refresh(ctx context.Context, root string, c OAuthConfig, o Options) error {
	old := s.get(root, c)
	if old == nil || old.refresh == "" {
		return errors.New("there is no refresh token")
	}
	endpoint := c.RefreshTokenURL
	if endpoint == "" {
		endpoint = c.AccessTokenURL
	}
	t, err := postGrant(ctx, c, endpoint, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {old.refresh}}, c.RefreshParams, o)
	if err != nil {
		return err
	}
	if t.refresh == "" { // servers may keep the one they gave
		t.refresh = old.refresh
	}
	s.put(root, c, t)
	return nil
}

// Token is what a send uses: the stored token, refreshed or (for the grants that need no
// person) fetched as the settings allow. It never opens a browser. warning says why there is no
// token, or an old one; the request is sent anyway.
func (s *TokenStore) Token(ctx context.Context, root string, c OAuthConfig, o Options) (value, warning string) {
	t := s.get(root, c)
	if t != nil && !t.expired() {
		return t.use(c), ""
	}
	if t != nil && c.AutoRefreshToken && t.refresh != "" {
		if err := s.Refresh(ctx, root, c, o); err == nil {
			return s.get(root, c).use(c), ""
		} else {
			warning = "OAuth2: refreshing the expired token failed: " + err.Error()
		}
	}
	if c.GrantType != "authorization_code" && c.AutoFetchToken {
		if err := s.Fetch(ctx, root, c, o); err != nil {
			return "", "OAuth2: " + err.Error()
		}
		return s.get(root, c).use(c), ""
	}
	if t == nil {
		return "", `OAuth2: no token for this request yet. Use "Get token" in its Auth tab.`
	}
	if warning == "" {
		warning = `OAuth2: the token has expired. Use "Get token" in the Auth tab.`
	}
	return t.use(c), warning
}

// AuthFlow is one authorization_code sign-in.
type AuthFlow struct {
	URL      string // what the browser opens
	Redirect string // where the authorization server sends it back
	State    string
	verifier string
	config   OAuthConfig
}

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Authorize starts a sign-in that comes back to redirect, with PKCE (S256) if set.
func Authorize(c OAuthConfig, redirect string) (*AuthFlow, error) {
	if c.AuthorizationURL == "" {
		return nil, errors.New("Authorization URL is required")
	}
	u, err := url.Parse(c.AuthorizationURL)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("the Authorization URL must be http or https")
	}
	f := &AuthFlow{Redirect: redirect, State: random(16), config: c}
	if c.State != "" {
		f.State = c.State + "." + f.State
	}
	q := u.Query()
	set := func(k, v string) {
		if v != "" {
			q.Set(k, v)
		}
	}
	set("response_type", "code")
	set("client_id", c.ClientID)
	set("redirect_uri", redirect)
	set("scope", c.Scope)
	set("state", f.State)
	if c.PKCE {
		f.verifier = random(32)
		sum := sha256.Sum256([]byte(f.verifier))
		set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
		set("code_challenge_method", "S256")
	}
	for _, p := range c.AuthorizationParams {
		if p.SendIn == "queryparams" {
			q.Add(p.Name, p.Value)
		}
	}
	u.RawQuery = q.Encode()
	f.URL = u.String()
	return f, nil
}

// Matches reports whether a browser's address is the callback of this sign-in, carrying an
// answer.
func (f *AuthFlow) Matches(address string) bool {
	got, err1 := url.Parse(address)
	want, err2 := url.Parse(f.Redirect)
	if err1 != nil || err2 != nil {
		return false
	}
	// As the web's URL class compares them: a default port and an empty path are not written.
	port := func(u *url.URL) string {
		p := u.Port()
		if u.Scheme == "http" && p == "80" || u.Scheme == "https" && p == "443" {
			return ""
		}
		return p
	}
	path := func(u *url.URL) string {
		if p := u.EscapedPath() + u.Opaque; p != "" || u.Scheme != "http" && u.Scheme != "https" {
			return p
		}
		return "/"
	}
	q := got.Query()
	return got.Scheme == want.Scheme && strings.EqualFold(got.Hostname(), want.Hostname()) && port(got) == port(want) &&
		path(got) == path(want) && (q.Has("code") || q.Has("error"))
}

// Code reads the authorization code from the callback's address, checking the state.
func (f *AuthFlow) Code(address string) (string, error) {
	got, err := url.Parse(address)
	if err != nil {
		return "", errors.New("the callback is not a URL")
	}
	q := got.Query()
	// Some providers leave the state off a refusal; a code is only taken with it.
	if q.Get("state") != f.State && !(q.Get("error") != "" && !q.Has("state")) {
		return "", errors.New("the callback did not carry the expected state, so the sign-in was stopped")
	}
	return codeOf(q)
}

func codeOf(q url.Values) (string, error) {
	if e := q.Get("error"); e != "" {
		if why := q.Get("error_description"); why != "" {
			e += ": " + why
		}
		return "", fmt.Errorf("authorization refused: %s", e)
	}
	if code := q.Get("code"); code != "" {
		return code, nil
	}
	return "", errors.New("the callback carried no authorization code")
}

// Exchange trades the code for a token and keeps it under root.
func (s *TokenStore) Exchange(ctx context.Context, root string, f *AuthFlow, code string, o Options) error {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {f.Redirect}}
	if f.verifier != "" {
		form.Set("code_verifier", f.verifier)
	}
	t, err := postGrant(ctx, f.config, f.config.AccessTokenURL, form, f.config.TokenParams, o)
	if err != nil {
		return err
	}
	s.put(root, f.config, t)
	return nil
}

// Listener waits on a loopback address for the authorization server to send the browser back.
type Listener struct {
	Redirect string
	path     string
	state    string
	mu       sync.Mutex
	result   chan result
	servers  []*http.Server
}

type result struct {
	code string
	err  error
}

// ErrCallbackURL says a callback URL is not one that Listen can receive on.
var ErrCallbackURL = errors.New("the callback URL must be http://localhost or http://127.0.0.1 (with a port), so brugo can receive the code")

// Listen opens the callback address; "" is a free port on http://127.0.0.1/callback.
func Listen(callbackURL string) (*Listener, error) {
	raw := callbackURL
	if raw == "" {
		raw = "http://127.0.0.1:0/callback"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("the callback URL is not a URL")
	}
	host := u.Hostname()
	if u.Scheme != "http" || host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return nil, ErrCallbackURL
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	bind := host
	if bind == "localhost" {
		bind = "127.0.0.1"
	}
	first, err := net.Listen("tcp", net.JoinHostPort(bind, port))
	if err != nil {
		return nil, fmt.Errorf("can't listen for the callback: %w", err)
	}
	l := &Listener{Redirect: callbackURL, path: u.Path, result: make(chan result, 1)}
	port = strconv.Itoa(first.Addr().(*net.TCPAddr).Port)
	if callbackURL == "" {
		u.Host = net.JoinHostPort(host, port)
		l.Redirect = u.String()
	}
	l.serve(first)
	if host == "localhost" { // a browser may try either
		if second, err := net.Listen("tcp", net.JoinHostPort("::1", port)); err == nil {
			l.serve(second)
		}
	}
	return l, nil
}

func (l *Listener) serve(on net.Listener) {
	s := &http.Server{Handler: l, ReadHeaderTimeout: 10 * time.Second}
	s.SetKeepAlivesEnabled(false)
	l.servers = append(l.servers, s)
	go s.Serve(on)
}

func (l *Listener) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	page := func(status int, message string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>brugo</title><body style="font:16px sans-serif;padding:3em"><p>%s</p>`, message)
	}
	l.mu.Lock()
	want := l.state
	l.mu.Unlock()
	q := r.URL.Query()
	switch {
	case r.URL.Path != l.path && !(l.path == "" && r.URL.Path == "/"):
		page(404, "Not the callback path.")
	// A request without our state is not the answer to our question.
	case want == "" || q.Get("state") != want:
		page(400, "State mismatch; this response was ignored.")
	default:
		code, err := codeOf(q)
		if err != nil {
			page(200, "Authorization failed. You can close this window and return to brugo.")
		} else {
			page(200, "Signed in. You can close this window and return to brugo.")
		}
		select {
		case l.result <- result{code, err}:
		default:
		}
	}
}

// Authorize starts the sign-in that comes back here. Call it before opening the browser.
func (l *Listener) Authorize(c OAuthConfig) (*AuthFlow, error) {
	f, err := Authorize(c, l.Redirect)
	if err == nil {
		l.mu.Lock()
		l.state = f.State
		l.mu.Unlock()
	}
	return f, err
}

// Wait returns the code of the sign-in. Cancel ctx to give up.
func (l *Listener) Wait(ctx context.Context) (string, error) {
	select {
	case r := <-l.result:
		return r.code, r.err
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", errors.New("gave up waiting for the browser after 5 minutes")
		}
		return "", errors.New("cancelled")
	}
}

// Close lets the closing page leave, then stops listening.
func (l *Listener) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	for _, s := range l.servers {
		if s.Shutdown(ctx) != nil {
			s.Close()
		}
	}
}
