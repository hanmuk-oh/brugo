package ui

import (
	"encoding/json"
	"github.com/hanmuk-oh/brugo/internal/gitdiff"
	"slices"
	"strconv"
	"strings"

	"gioui.org/widget"
)

// Auth and per-request settings of a draft.

type authField struct {
	key, label     string
	secret         bool
	choices        []string // non-empty: pick one
	toggle         bool     // stored as a boolean, shown as a checkbox
	fallback       string   // what a newly chosen mode starts with
	hint           string
	onlyFor, value string // show only when field onlyFor has this value
}

var authModes = []string{"inherit", "none", "basic", "bearer", "apikey", "digest", "ntlm", "oauth2", "awsv4", "wsse", "akamaiEdgegrid"}

var authLabels = gitdiff.AuthLabels

var authFields = map[string][]authField{
	"basic":  {{key: "username", label: "Username"}, {key: "password", label: "Password", secret: true}},
	"bearer": {{key: "token", label: "Token", secret: true}},
	"apikey": {{key: "key", label: "Key"}, {key: "value", label: "Value", secret: true}, {key: "placement", label: "Add to", choices: []string{"header", "queryparams"}}},
	"digest": {{key: "username", label: "Username"}, {key: "password", label: "Password", secret: true}},
	"ntlm":   {{key: "username", label: "Username"}, {key: "password", label: "Password", secret: true}, {key: "domain", label: "Domain"}},
	"wsse":   {{key: "username", label: "Username"}, {key: "password", label: "Password", secret: true}},
	"awsv4": {{key: "accessKeyId", label: "Access Key ID"}, {key: "secretAccessKey", label: "Secret Access Key", secret: true},
		{key: "sessionToken", label: "Session Token", secret: true}, {key: "service", label: "Service"}, {key: "region", label: "Region"}, {key: "profileName", label: "Profile Name"}},
	"akamaiEdgegrid": {{key: "accessToken", label: "Access Token", secret: true}, {key: "clientToken", label: "Client Token", secret: true},
		{key: "clientSecret", label: "Client Secret", secret: true}, {key: "baseURL", label: "Base URL"}, {key: "headersToSign", label: "Headers to sign"}},
	"oauth2": {
		{key: "grantType", label: "Grant Type", choices: []string{"client_credentials", "password", "authorization_code"}},
		{key: "authorizationUrl", label: "Authorization URL", onlyFor: "grantType", value: "authorization_code"},
		{key: "callbackUrl", label: "Callback URL", hint: "empty: a free port on http://127.0.0.1", onlyFor: "grantType", value: "authorization_code"},
		{key: "accessTokenUrl", label: "Access Token URL"},
		{key: "refreshTokenUrl", label: "Refresh Token URL", hint: "empty: the access token URL", onlyFor: "grantType", value: "authorization_code"},
		{key: "clientId", label: "Client ID"}, {key: "clientSecret", label: "Client Secret", secret: true},
		{key: "username", label: "Username", onlyFor: "grantType", value: "password"},
		{key: "password", label: "Password", secret: true, onlyFor: "grantType", value: "password"},
		{key: "scope", label: "Scope"},
		{key: "state", label: "State", hint: "a random part is always added", onlyFor: "grantType", value: "authorization_code"},
		{key: "pkce", label: "PKCE", toggle: true, fallback: "true", hint: "Use PKCE (S256)", onlyFor: "grantType", value: "authorization_code"},
		{key: "autoRefreshToken", label: "Refresh", toggle: true, hint: "Refresh an expired token before sending", onlyFor: "grantType", value: "authorization_code"},
		{key: "credentialsPlacement", label: "Send credentials in", choices: []string{"body", "basic_auth_header"}},
		{key: "tokenPlacement", label: "Token goes in", choices: []string{"header", "url"}},
		{key: "tokenHeaderPrefix", label: "Header prefix", fallback: "Bearer", onlyFor: "tokenPlacement", value: "header"},
		{key: "tokenQueryKey", label: "Query parameter", fallback: "access_token", onlyFor: "tokenPlacement", value: "url"},
	},
}

func (d *draft) loadAuth(auth map[string]any) {
	d.authMode = str(auth["mode"])
	if d.authMode == "" {
		d.authMode = "inherit"
		if d.kind == kindCollection {
			d.authMode = "none"
		}
	}
	d.auth, d.authChoice, d.authValue = map[string]*widget.Editor{}, map[string]*dropdown{}, map[string]string{}
	d.authCheck = map[string]*widget.Bool{}
	for mode, fields := range authFields {
		values := mapOf(auth, mode)
		for _, f := range fields {
			id := mode + "." + f.key
			v := str(values[f.key])
			if values == nil {
				v = f.fallback
			}
			if f.toggle {
				on := boolOf(values, f.key, v == "true")
				d.authValue[id], d.authCheck[id] = strconv.FormatBool(on), &widget.Bool{Value: on}
				continue
			}
			if len(f.choices) > 0 {
				if v == "" {
					v = f.choices[0]
				}
				d.authValue[id], d.authChoice[id] = v, &dropdown{alignLeft: true}
				continue
			}
			ed := &widget.Editor{SingleLine: true}
			ed.SetText(v)
			d.auth[id] = ed
		}
	}
}

func (d *draft) authText(id string) string {
	if ed := d.auth[id]; ed != nil {
		return ed.Text()
	}
	return d.authValue[id]
}

func (d *draft) authSnapshot() string {
	var b strings.Builder
	for _, f := range authFields[d.authMode] {
		b.WriteString(d.authText(d.authMode + "." + f.key))
		b.WriteByte(0)
	}
	return b.String()
}

// visibleAuthFields are the fields of the current mode that apply to its current choices.
func (d *draft) visibleAuthFields() []authField {
	return slices.DeleteFunc(slices.Clone(authFields[d.authMode]), func(f authField) bool {
		return f.onlyFor != "" && d.authText(d.authMode+"."+f.onlyFor) != f.value
	})
}

// applyAuth writes the selected mode. Values of fields the editor doesn't show are kept.
func (d *draft) applyAuth(req map[string]any) {
	auth := ensureMap(req, "auth")
	auth["mode"] = d.authMode
	if len(authFields[d.authMode]) == 0 {
		return
	}
	values := ensureMap(auth, d.authMode)
	for _, f := range d.visibleAuthFields() {
		v := d.authText(d.authMode + "." + f.key)
		if f.toggle {
			values[f.key] = v == "true"
		} else {
			values[f.key] = v
		}
	}
}

func boolOf(m map[string]any, key string, fallback bool) bool {
	if b, ok := m[key].(bool); ok {
		return b
	}
	return fallback
}

func numberText(v any) string {
	switch n := v.(type) {
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64)
	case json.Number:
		return n.String()
	case string:
		return n
	}
	return ""
}

func (d *draft) loadSettings(s map[string]any) {
	d.encodeURL.Value = boolOf(s, "encodeUrl", true)
	d.follow.Value = boolOf(s, "followRedirects", followByDefault)
	d.maxRedirects.SingleLine, d.maxRedirects.Filter = true, "0123456789"
	d.timeout.SingleLine, d.timeout.Filter = true, "0123456789"
	d.maxRedirects.SetText(numberText(s["maxRedirects"]))
	d.timeout.SetText(numberText(s["timeout"]))
}

func (d *draft) applySettings() {
	s := ensureMap(d.raw, "settings")
	s["encodeUrl"], s["followRedirects"] = d.encodeURL.Value, d.follow.Value
	for key, ed := range map[string]*widget.Editor{"maxRedirects": &d.maxRedirects, "timeout": &d.timeout} {
		if n, err := strconv.Atoi(ed.Text()); err == nil {
			s[key] = n
		} else if key == "timeout" && ed.Text() == "" {
			s[key] = "inherit" // left out, the file would get 0 and ignore the preference
		}
	}
}
