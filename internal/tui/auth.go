package tui

// Auth modes and their fields, and the OAuth 2.0 token operations.

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

type authField struct {
	key, label     string
	secret, toggle bool // a toggle is stored as a boolean
	choices        []string
	fallback       string // what a newly chosen mode starts with
	onlyFor, value string // shown only while field onlyFor holds value
}

var allAuthModes = []string{"inherit", "none", "basic", "bearer", "apikey", "digest", "ntlm", "oauth2", "awsv4", "wsse", "akamaiEdgegrid"}

// authModes are those the engine in use can send.
func authModes() []string {
	return slices.DeleteFunc(slices.Clone(allAuthModes), runner.Lacks)
}

var userPassword = []authField{{key: "username", label: "Username"}, {key: "password", label: "Password", secret: true}}

var authFields = map[string][]authField{
	"basic":  userPassword,
	"bearer": {{key: "token", label: "Token", secret: true}},
	"apikey": {{key: "key", label: "Key"}, {key: "value", label: "Value", secret: true}, {key: "placement", label: "Add to", choices: []string{"header", "queryparams"}}},
	"digest": userPassword,
	"ntlm":   {userPassword[0], userPassword[1], {key: "domain", label: "Domain"}},
	"wsse":   userPassword,
	"awsv4": {{key: "accessKeyId", label: "Access Key ID"}, {key: "secretAccessKey", label: "Secret Access Key", secret: true},
		{key: "sessionToken", label: "Session Token", secret: true}, {key: "service", label: "Service"}, {key: "region", label: "Region"}, {key: "profileName", label: "Profile Name"}},
	"akamaiEdgegrid": {{key: "accessToken", label: "Access Token", secret: true}, {key: "clientToken", label: "Client Token", secret: true},
		{key: "clientSecret", label: "Client Secret", secret: true}, {key: "baseURL", label: "Base URL"}, {key: "headersToSign", label: "Headers to sign"}},
	"oauth2": {
		{key: "grantType", label: "Grant Type", choices: []string{"client_credentials", "password", "authorization_code"}},
		{key: "authorizationUrl", label: "Authorization URL", onlyFor: "grantType", value: "authorization_code"},
		{key: "callbackUrl", label: "Callback URL", onlyFor: "grantType", value: "authorization_code"},
		{key: "accessTokenUrl", label: "Access Token URL"},
		{key: "refreshTokenUrl", label: "Refresh Token URL", onlyFor: "grantType", value: "authorization_code"},
		{key: "clientId", label: "Client ID"}, {key: "clientSecret", label: "Client Secret", secret: true},
		{key: "username", label: "Username", onlyFor: "grantType", value: "password"},
		{key: "password", label: "Password", secret: true, onlyFor: "grantType", value: "password"},
		{key: "scope", label: "Scope"},
		{key: "state", label: "State", onlyFor: "grantType", value: "authorization_code"},
		{key: "pkce", label: "PKCE (S256)", toggle: true, fallback: "true", onlyFor: "grantType", value: "authorization_code"},
		{key: "autoRefreshToken", label: "Auto refresh", toggle: true, fallback: "false", onlyFor: "grantType", value: "authorization_code"},
		{key: "credentialsPlacement", label: "Credentials in", choices: []string{"body", "basic_auth_header"}},
		{key: "tokenPlacement", label: "Token goes in", choices: []string{"header", "url"}},
		{key: "tokenHeaderPrefix", label: "Header prefix", fallback: "Bearer", onlyFor: "tokenPlacement", value: "header"},
		{key: "tokenQueryKey", label: "Query parameter", fallback: "access_token", onlyFor: "tokenPlacement", value: "url"},
	},
}

// authText is the "field: value" lines of one mode of the file's auth.
func authText(auth map[string]any, mode string) string {
	have := mapOf(auth, mode)
	var out []string
	for _, f := range authFields[mode] {
		v := f.fallback
		if len(f.choices) > 0 {
			v = f.choices[0]
		}
		if x, ok := have[f.key]; ok {
			if s := scalar(x); s != "" || len(f.choices) == 0 {
				v = s
			}
		} else if have != nil && len(f.choices) == 0 && !f.toggle {
			v = ""
		}
		out = append(out, f.key+": "+lineText(v))
	}
	return strings.Join(out, "\n")
}

// visible are the fields that apply to the current choices.
func visible(mode, text string) []authField {
	v := values(text)
	return slices.DeleteFunc(slices.Clone(authFields[mode]), func(f authField) bool {
		return f.onlyFor != "" && v[f.onlyFor] != f.value
	})
}

// applyAuth writes the chosen mode: the fields that were changed, and the shown ones the file
// lacks. Values of fields that don't apply are kept.
func applyAuth(auth map[string]any, mode, text string) {
	old := values(authText(auth, mode))
	auth["mode"] = mode
	spec := authFields[mode]
	if spec == nil {
		return
	}
	now := values(text)
	shown := visible(mode, text)
	m := ensureMap(auth, mode)
	for _, f := range spec {
		v, ok := now[f.key]
		_, have := m[f.key]
		isShown := slices.ContainsFunc(shown, func(s authField) bool { return s.key == f.key })
		changed := v != old[f.key]
		if !ok || !changed && (have || !isShown) {
			continue
		}
		if f.toggle {
			m[f.key] = strings.TrimSpace(v) == "true"
		} else {
			m[f.key] = typed(v, m[f.key])
		}
	}
}

// ---------------------------------------------------------------- tokens

type tokens struct {
	seq        int
	busy, link string
	summary    string // of the token held, or why there is none
	asking     *modal // the dialog for a pasted callback address
}

// fetchable reports whether this request's token can be asked for.
func (m *Model) fetchable() bool {
	d := m.doc()
	if d == nil || d.f.AuthMode != "oauth2" {
		return false
	}
	g := values(d.f.Auth)["grantType"]
	return g == "client_credentials" || g == "password" || g == "authorization_code"
}

// token runs one of the engine's OAuth operations in the background. The authorization code
// grant gives back a page to sign in on, which is opened in the browser. brugo listens for the
// answer if the callback URL is on this machine; any callback address can be pasted instead.
func (m *Model) token(op string) {
	d := m.doc()
	if !m.fetchable() || m.tok.busy != "" && op != "oauthCancel" {
		return
	}
	m.commit()
	req := mapOf(d.f.apply(d.item), "request")
	var vars []any
	for _, l := range parseLines(d.f.VarsPre) {
		vars = append(vars, map[string]any{"name": l.name, "value": l.value, "enabled": l.on})
	}
	m.tok.seq++
	seq := m.tok.seq
	m.tok.link = ""
	if op == "oauthCancel" {
		m.tok.busy, m.tok.summary = "", "Sign-in cancelled"
		m.status = m.tok.summary
		m.eng.Stream(op, nil, nil, func(map[string]any, error) {})
		return
	}
	m.tok.busy = map[string]string{"oauthToken": "Fetching a token…", "oauthRefresh": "Refreshing…", "oauthClear": "Clearing…"}[op]
	m.status = m.tok.busy
	args := map[string]any{"path": m.cur, "config": mapOf(mapOf(req, "auth"), "oauth2"), "vars": vars, "window": false, "paste": true}
	events := m.events
	post := func(f func() tea.Cmd) {
		events <- postMsg{func() tea.Cmd {
			if seq != m.tok.seq {
				return nil
			}
			return f()
		}}
	}
	m.eng.Stream(op, args, func(_ string, data map[string]any) {
		link := str(data["url"])
		if link == "" {
			return
		}
		paste, note := data["paste"] == true, str(data["note"])
		post(func() tea.Cmd {
			m.tok.link, m.tok.busy = link, "Waiting for sign-in…"
			m.openSignIn()
			if paste {
				if note != "" {
					m.status = note + ". " + m.status
				}
				if m.modal == nil && m.pal == nil {
					return m.askRedirect()
				}
			}
			return nil
		})
	}, func(out map[string]any, err error) {
		post(func() tea.Cmd {
			m.tok.busy, m.tok.link = "", ""
			if m.tok.asking != nil && m.modal == m.tok.asking {
				m.modal = nil
			}
			m.tok.asking = nil
			switch {
			case err != nil:
				m.tok.summary = err.Error()
			case out["has"] == true:
				m.tok.summary = "Token held: " + tokenSummary(out, time.Now())
			default:
				m.tok.summary = "No token"
			}
			m.status = clean(m.tok.summary)
			return nil
		})
	})
}

// openSignIn shows the waiting sign-in's page in the browser.
func (m *Model) openSignIn() {
	if m.tok.link == "" {
		return
	}
	if err := openBrowser(m.tok.link); err != nil {
		m.status = "Couldn't open a browser; copy the sign-in link instead"
		return
	}
	m.status = "Sign in on the page opened in your browser"
}

func (m *Model) copySignIn() tea.Cmd {
	if m.tok.link == "" {
		return nil
	}
	m.status = "Copied the sign-in link"
	return tea.SetClipboard(m.tok.link)
}

// askRedirect takes the address the browser ended at, for a callback brugo didn't receive.
func (m *Model) askRedirect() tea.Cmd {
	if m.tok.link == "" {
		return nil
	}
	cmd := m.prompt("Paste the address the browser was sent to", "", m.pasteRedirect)
	m.tok.asking = m.modal
	return cmd
}

func (m *Model) pasteRedirect(address string) {
	events := m.events
	m.eng.Stream("oauthPaste", map[string]any{"address": address}, nil, func(_ map[string]any, err error) {
		if err == nil {
			return
		}
		events <- postMsg{func() tea.Cmd { m.status = clean(err.Error()); return nil }}
	})
}

func init() {
	register(func(m *Model) []command {
		if m.tok.link == "" {
			return nil
		}
		return []command{
			{title: "OAuth 2.0: Open Sign-in Page", do: func() tea.Cmd { m.openSignIn(); return nil }},
			{title: "OAuth 2.0: Copy Sign-in Link", do: m.copySignIn},
			{title: "OAuth 2.0: Paste Redirected URL…", do: m.askRedirect},
		}
	})
}

// tokenSummary describes a status reply in one line.
func tokenSummary(s map[string]any, now time.Time) string {
	var parts []string
	if t := str(s["tokenType"]); t != "" {
		parts = append(parts, t)
	}
	if at, _ := s["expiresAt"].(float64); at > 0 {
		left := time.UnixMilli(int64(at)).Sub(now)
		switch {
		case left <= 0:
			parts = append(parts, "expired")
		case left < 2*time.Hour:
			parts = append(parts, "expires in "+strconv.Itoa(max(int(left.Minutes()), 1))+" min")
		default:
			parts = append(parts, fmt.Sprintf("expires in %d h", int(left.Hours())))
		}
	} else {
		parts = append(parts, "no expiry given")
	}
	if ok, _ := s["refreshable"].(bool); ok {
		parts = append(parts, "has a refresh token")
	}
	if sc := str(s["scope"]); sc != "" {
		parts = append(parts, "scope: "+sc)
	}
	return strings.Join(parts, " · ")
}
