// The API that ../sample-api is written for: a bearer-token login, users, and a small OAuth 2.0
// provider (authorization code with PKCE, client credentials, password, refresh). It is served
// under /sample/. Demo only: nothing is kept.
package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	passwords = map[string]string{"kevin": "hunter2"}
	// OAuth client id -> secret. A public client has none and must use PKCE.
	clients = map[string]string{"brugo-pkce": "", "brugo-implicit": "", "brugo-web": "web-secret", "brugo-machine": "machine-secret"}
)

// demoRedirect resolves nowhere, so only a client that watches the browser gets the code. It is
// registered for brugo-pkce; other redirect URIs must be on this machine.
const demoRedirect = "https://brugo.invalid/callback"

var authorizeFields = []string{"response_type", "client_id", "redirect_uri", "scope", "state", "code_challenge", "code_challenge_method"}

type code struct {
	query    url.Values
	username string
	expires  time.Time
}

type sample struct {
	mu      sync.Mutex
	users   map[int]User
	tokens  map[string]map[string]any // access token -> OAuth claims, nil for a plain login
	refresh map[string]map[string]any
	codes   map[string]code // one-time authorization codes
}

func newSample() *sample {
	return &sample{
		users: map[int]User{
			1: {1, "Grace Hopper", "grace@example.com"},
			2: {2, "Alan Turing", "alan@example.com"},
			3: {3, "Linus Torvalds", "linus@example.com"},
		},
		tokens: map[string]map[string]any{}, refresh: map[string]map[string]any{}, codes: map[string]code{},
	}
}

func newSecret() string { return strings.ToLower(rand.Text()) }

func (s *sample) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /auth/token", s.login)
	mux.HandleFunc("GET /oauth/authorize", s.authorizePage)
	mux.HandleFunc("POST /oauth/authorize", s.approve)
	mux.HandleFunc("POST /oauth/token", s.token)
	mux.Handle("GET /oauth/userinfo", s.authed(s.userinfo))
	mux.Handle("GET /users", s.authed(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		var all []User
		for _, id := range slices.Sorted(maps.Keys(s.users)) {
			all = append(all, s.users[id])
		}
		writeJSON(w, http.StatusOK, map[string]any{"users": all, "count": len(all)})
	}))
	mux.Handle("GET /users/{id}", s.authed(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		s.mu.Lock()
		u, ok := s.users[id]
		s.mu.Unlock()
		if !ok {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		writeJSON(w, http.StatusOK, u)
	}))
	mux.Handle("POST /users", s.authed(func(w http.ResponseWriter, r *http.Request) {
		var u User
		json.NewDecoder(r.Body).Decode(&u)
		s.mu.Lock()
		defer s.mu.Unlock()
		u.ID = 1
		for id := range s.users {
			u.ID = max(u.ID, id+1)
		}
		s.users[u.ID] = u
		writeJSON(w, http.StatusCreated, u)
	}))
	mux.Handle("DELETE /users/{id}", s.authed(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		s.mu.Lock()
		_, ok := s.users[id]
		delete(s.users, id)
		s.mu.Unlock()
		if !ok {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.Handle("GET /admin/stats", s.authed(func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]int{"total": len(s.users)})
	}))
	return mux
}

func bearer(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

func (s *sample) authed(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		_, ok := s.tokens[bearer(r)]
		s.mu.Unlock()
		if !ok {
			writeError(w, http.StatusUnauthorized, "missing or invalid bearer token")
			return
		}
		next(w, r)
	})
}

func (s *sample) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	json.NewDecoder(r.Body).Decode(&in)
	if want, ok := passwords[in.Username]; !ok || want != in.Password {
		writeError(w, http.StatusUnauthorized, "bad credentials")
		return
	}
	token := newSecret()
	s.mu.Lock()
	s.tokens[token] = nil
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "expiresIn": 3600})
}

func (s *sample) userinfo(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	claims := s.tokens[bearer(r)]
	s.mu.Unlock()
	if claims == nil {
		writeError(w, http.StatusUnauthorized, "not an OAuth token")
		return
	}
	writeJSON(w, http.StatusOK, claims)
}

// authorizeProblem says why this authorization request can't be served, "" if it can.
func authorizeProblem(q url.Values) string {
	secret, known := clients[q.Get("client_id")]
	if !known {
		return "unknown client_id"
	}
	to, err := url.Parse(q.Get("redirect_uri"))
	registered := q.Get("redirect_uri") == demoRedirect && q.Get("client_id") == "brugo-pkce"
	local := err == nil && to.Scheme == "http" && slices.Contains([]string{"127.0.0.1", "localhost", "::1"}, to.Hostname())
	switch {
	case !registered && !local:
		return "redirect_uri must be on this machine (http://127.0.0.1 or http://localhost)"
	case q.Get("client_id") == "brugo-implicit":
		if q.Get("response_type") != "token" {
			return "brugo-implicit is for response_type=token"
		}
	case q.Get("response_type") != "code":
		return "only response_type=code is supported"
	case secret == "" && (q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256"):
		return "this public client must use PKCE with S256"
	}
	return ""
}

func writePage(w http.ResponseWriter, status int, inner string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	io.WriteString(w, `<!doctype html><meta charset="utf-8"><title>Mock sign-in</title>`+
		`<body style="font:16px sans-serif;max-width:26em;margin:3em auto">`+inner)
}

func signInForm(w http.ResponseWriter, q url.Values, note string) {
	var hidden strings.Builder
	for _, k := range authorizeFields {
		if q.Has(k) {
			hidden.WriteString(`<input type="hidden" name="` + k + `" value="` + html.EscapeString(q.Get(k)) + `">`)
		}
	}
	pkce := "without PKCE"
	if q.Get("code_challenge") != "" {
		pkce = "with PKCE (S256)"
	}
	scope := q.Get("scope")
	if scope == "" {
		scope = "no scope"
	}
	writePage(w, http.StatusOK, `<h2>Sign in to the mock provider</h2>
<p><b>`+html.EscapeString(q.Get("client_id"))+`</b> asks for <code>`+html.EscapeString(scope)+`</code>, `+pkce+`.</p>
<p style="color:#b00">`+note+`</p>
<form method="post" action="authorize">`+hidden.String()+`
<p>User <input name="username" value="kevin"></p><p>Password <input name="password" type="password" value="hunter2"></p>
<p><button name="decision" value="allow">Allow</button> <button name="decision" value="deny">Deny</button></p></form>`)
}

func (s *sample) authorizePage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if problem := authorizeProblem(q); problem != "" {
		writePage(w, http.StatusBadRequest, "<p>"+html.EscapeString(problem)+"</p>")
		return
	}
	signInForm(w, q, "")
}

func (s *sample) approve(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeError(w, http.StatusBadRequest, "invalid form")
		return
	}
	q := r.PostForm
	if problem := authorizeProblem(q); problem != "" {
		writePage(w, http.StatusBadRequest, "<p>"+html.EscapeString(problem)+"</p>")
		return
	}
	back := url.Values{}
	if q.Has("state") {
		back.Set("state", q.Get("state"))
	}
	switch {
	case q.Get("decision") != "allow":
		back.Set("error", "access_denied")
	case passwords[q.Get("username")] == "" || passwords[q.Get("username")] != q.Get("password"):
		signInForm(w, q, "Wrong user or password.")
		return
	case q.Get("client_id") == "brugo-implicit":
		// no code to exchange: the token itself, in the fragment
		token := newSecret()
		s.mu.Lock()
		s.tokens[token] = map[string]any{"client_id": "brugo-implicit", "grant_type": "implicit",
			"sub": q.Get("username"), "scope": q.Get("scope")}
		s.mu.Unlock()
		back.Set("access_token", token)
		back.Set("token_type", "Bearer")
		back.Set("expires_in", "3600")
		w.Header().Set("Location", q.Get("redirect_uri")+"#"+back.Encode())
		w.WriteHeader(http.StatusFound)
		return
	default:
		c := newSecret()
		s.mu.Lock()
		s.codes[c] = code{query: q, username: q.Get("username"), expires: time.Now().Add(2 * time.Minute)}
		s.mu.Unlock()
		back.Set("code", c)
	}
	to := q.Get("redirect_uri")
	sep := "?"
	if strings.Contains(to, "?") {
		sep = "&"
	}
	w.Header().Set("Location", to+sep+back.Encode())
	w.WriteHeader(http.StatusFound)
}

// client is the authenticated client id. Credentials come in the header or the body.
func client(r *http.Request) (string, bool) {
	id, secret := r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	if u, p, ok := r.BasicAuth(); ok {
		id, secret = u, p
	}
	want, known := clients[id]
	return id, known && (want == "" || want == secret)
}

func (s *sample) token(w http.ResponseWriter, r *http.Request) {
	refuse := func(kind, why string) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": kind, "error_description": why})
	}
	if err := r.ParseForm(); err != nil {
		refuse("invalid_request", "invalid form")
		return
	}
	f := r.PostForm
	id, ok := client(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client", "error_description": "unknown client or wrong secret"})
		return
	}
	grant := f.Get("grant_type")
	claims := map[string]any{"client_id": id, "grant_type": grant, "scope": f.Get("scope")}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch grant {
	case "authorization_code":
		c, found := s.codes[f.Get("code")]
		delete(s.codes, f.Get("code"))
		if !found || c.query.Get("client_id") != id || time.Now().After(c.expires) {
			refuse("invalid_grant", "the code is unknown, used, expired or another client's")
			return
		}
		if c.query.Get("redirect_uri") != f.Get("redirect_uri") {
			refuse("invalid_grant", "redirect_uri differs from the authorization request")
			return
		}
		challenge := c.query.Get("code_challenge")
		if challenge != "" {
			sum := sha256.Sum256([]byte(f.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
				refuse("invalid_grant", "code_verifier does not match the code_challenge")
				return
			}
		}
		claims["sub"], claims["scope"], claims["pkce"] = c.username, c.query.Get("scope"), challenge != ""
	case "client_credentials":
		if clients[id] == "" {
			refuse("unauthorized_client", "a public client can't use client_credentials")
			return
		}
		claims["sub"] = id
	case "password":
		if want, ok := passwords[f.Get("username")]; !ok || want != f.Get("password") {
			refuse("invalid_grant", "bad user or password")
			return
		}
		claims["sub"] = f.Get("username")
	case "refresh_token":
		old, found := s.refresh[f.Get("refresh_token")]
		delete(s.refresh, f.Get("refresh_token"))
		if !found || old["client_id"] != id {
			refuse("invalid_grant", "unknown refresh token")
			return
		}
		claims = old
	default:
		refuse("unsupported_grant_type", grant)
		return
	}
	token := newSecret()
	s.tokens[token] = claims
	out := map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": 3600, "scope": claims["scope"]}
	if claims["grant_type"] != "client_credentials" {
		again := newSecret()
		s.refresh[again] = claims
		out["refresh_token"] = again
	}
	writeJSON(w, http.StatusOK, out)
}
