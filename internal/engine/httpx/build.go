package httpx

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

// Build resolves a request: variables, path and query params, body, and auth other than
// OAuth 2.0 (whose token the caller fetches and passes as bearer, or adds with ApplyToken).
// dir is where relative file paths start. The URL keeps the user's encoding, apart from
// characters that can't be sent; see EncodeURL for a request whose settings say encodeUrl.
func Build(r *model.Request, vars *model.Scopes, dir string) (*model.HTTPRequest, error) {
	return build(r, vars, dir, sendable)
}

// BuildEncoded is Build for a request whose settings say encodeUrl.
func BuildEncoded(r *model.Request, vars *model.Scopes, dir string) (*model.HTTPRequest, error) {
	return build(r, vars, dir, func(u string) string {
		u, _, _ = strings.Cut(u, "#")
		return EncodeURL(u)
	})
}

func build(r *model.Request, vars *model.Scopes, dir string, wire func(string) string) (*model.HTTPRequest, error) {
	if vars == nil {
		vars = &model.Scopes{}
	}
	fill := vars.Interpolate
	out := &model.HTTPRequest{Method: strings.ToUpper(strings.TrimSpace(r.Method))}
	if out.Method == "" {
		out.Method = "GET"
	}
	u := strings.TrimSpace(fill(r.URL))
	if u == "" {
		return nil, errors.New("enter a URL first")
	}
	if !strings.Contains(u, "://") {
		u = "http://" + u
	}
	u = pathParams(u, r.Params, fill)

	for _, h := range r.Headers {
		if h.Enabled && h.Name != "" {
			setHeader(out, fill(h.Name), fill(text(h.Value)))
		}
	}

	switch a := r.Auth; a.Mode {
	case "basic":
		cred := fill(text(a.Basic["username"])) + ":" + fill(text(a.Basic["password"]))
		setHeader(out, "Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(cred)))
	case "bearer":
		setHeader(out, "Authorization", "Bearer "+fill(text(a.Bearer["token"])))
	case "apikey":
		key, value := fill(text(a.APIKey["key"])), fill(text(a.APIKey["value"]))
		if key == "" {
			break
		}
		if a.APIKey["placement"] == "queryparams" {
			u = setQuery(u, key, value)
		} else {
			setHeader(out, key, value)
		}
	}
	out.URL = wire(u)

	if err := buildBody(out, &r.Body, vars, dir); err != nil {
		return nil, err
	}
	return out, nil
}

// text is a KV value or an auth setting as a string.
func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func header(r *model.HTTPRequest, name string) (string, bool) {
	for _, h := range r.Headers {
		if strings.EqualFold(h.Name, name) {
			return text(h.Value), true
		}
	}
	return "", false
}

func setHeader(r *model.HTTPRequest, name, value string) {
	for i, h := range r.Headers {
		if strings.EqualFold(h.Name, name) {
			r.Headers[i] = model.KV{Name: name, Value: value, Enabled: true}
			return
		}
	}
	r.Headers = append(r.Headers, model.KV{Name: name, Value: value, Enabled: true})
}

// split cuts an absolute URL into scheme and authority, path, and the query with its "?".
func split(u string) (origin, path, query string) {
	if i := strings.IndexByte(u, '?'); i >= 0 {
		u, query = u[:i], u[i:]
	}
	start := 0
	if i := strings.Index(u, "://"); i >= 0 {
		start = i + 3
	}
	if i := strings.IndexByte(u[start:], '/'); i >= 0 {
		return u[:start+i], u[start+i:], query
	}
	return u, "", query
}

var (
	odata      = regexp.MustCompile(`^[A-Za-z0-9_.-]+\([^)]*\)$`)
	odataParam = regexp.MustCompile(`:([a-zA-Z_]\w*)`)
)

// pathParams fills in the :name segments of the path.
func pathParams(u string, params []model.KV, fill func(string) string) string {
	values := map[string]string{}
	declared := false
	for _, p := range params {
		if p.Type != "path" {
			continue
		}
		declared = true
		if v := fill(text(p.Value)); p.Enabled && strings.TrimSpace(v) != "" {
			if _, ok := values[p.Name]; !ok {
				values[p.Name] = v
			}
		}
	}
	if !declared {
		return u
	}
	origin, path, query := split(u)
	segments := strings.Split(path, "/")
	for i, s := range segments {
		if name, ok := strings.CutPrefix(s, ":"); ok {
			if v, ok := values[name]; ok {
				segments[i] = v
			}
		} else if odata.MatchString(s) {
			segments[i] = odataParam.ReplaceAllStringFunc(s, func(m string) string {
				if v, ok := values[m[1:]]; ok {
					return v
				}
				return m
			})
		}
	}
	return origin + strings.Join(segments, "/") + query
}

// setQuery sets one query parameter, leaving the others as written.
func setQuery(u, key, value string) string {
	u, _, _ = strings.Cut(u, "#")
	base, query, _ := strings.Cut(u, "?")
	var kept []string
	for _, pair := range strings.Split(query, "&") {
		name, _, _ := strings.Cut(pair, "=")
		if n, err := url.QueryUnescape(name); pair != "" && (err != nil || n != key) {
			kept = append(kept, pair)
		}
	}
	kept = append(kept, url.QueryEscape(key)+"="+url.QueryEscape(value))
	return base + "?" + strings.Join(kept, "&")
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'f'
}

// sendable escapes what can't go on the wire after the host, keeping escapes already there.
func sendable(u string) string {
	origin, path, query := split(u)
	rest := path + query
	rest, _, _ = strings.Cut(rest, "#")
	var b strings.Builder
	b.WriteString(origin)
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		switch {
		case c == '%' && i+2 < len(rest) && isHex(rest[i+1]) && isHex(rest[i+2]):
			b.WriteByte(c)
		case c <= 0x20 || c >= 0x7f || strings.IndexByte("\"<>\\^`{|}%", c) >= 0:
			fmt.Fprintf(&b, "%%%02X", c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// component is JavaScript's encodeURIComponent.
func component(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c|0x20 >= 'a' && c|0x20 <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("-_.!~*'()", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// EncodeURL encodes path segments and query pairs as Bruno does when a request's encodeUrl
// setting is on: the path once, the query even if it looks encoded already.
func EncodeURL(u string) string {
	origin, path, query := split(u)
	segments := strings.Split(path, "/")
	for i, s := range segments {
		if d, err := url.PathUnescape(s); err == nil {
			s = d
		}
		segments[i] = component(s)
	}
	out := origin + strings.Join(segments, "/")
	if query == "" {
		return out
	}
	var pairs []string
	for _, pair := range strings.Split(query[1:], "&") {
		name, value, eq := strings.Cut(pair, "=")
		if name == "" {
			continue
		}
		p := component(name)
		if eq {
			p += "=" + component(value)
		}
		pairs = append(pairs, p)
	}
	return out + "?" + strings.Join(pairs, "&")
}

// decomment removes // and /* */ comments outside strings.
func decomment(s string) string {
	if !strings.Contains(s, "//") && !strings.Contains(s, "/*") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	inString := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inString:
			if c == '\\' && i+1 < len(s) {
				b.WriteByte(c)
				i++
				c = s[i]
			} else if c == '"' {
				inString = false
			}
		case c == '"':
			inString = true
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			for i+1 < len(s) && s[i+1] != '\n' {
				i++
			}
			continue
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				b.WriteString(s[i:])
				return b.String()
			}
			i += end + 3
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func resolve(dir, path string) string {
	path = strings.TrimSpace(path)
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

func mediaType(contentType string) string {
	t, _, _ := strings.Cut(contentType, ";")
	return strings.ToLower(strings.TrimSpace(t))
}

func buildBody(out *model.HTTPRequest, body *model.Body, vars *model.Scopes, dir string) error {
	fill := vars.Interpolate
	// The type to go by: the user's header, else the mode's default, which is then added.
	contentType := func(def string) string {
		if t, ok := header(out, "content-type"); ok {
			return t
		}
		setHeader(out, "Content-Type", def)
		return def
	}
	raw := func(s, def string) {
		if strings.Contains(mediaType(contentType(def)), "json") {
			s = vars.InterpolateJSON(s)
		} else {
			s = fill(s)
		}
		out.Body = []byte(s)
	}
	switch body.Mode {
	case "json":
		if s := deref(body.JSON); s != "" {
			raw(decomment(s), "application/json")
		}
	case "text":
		raw(deref(body.Text), "text/plain")
	case "xml":
		raw(deref(body.XML), "application/xml")
	case "sparql":
		raw(deref(body.Sparql), "application/sparql-query")
	case "file":
		contentType("application/octet-stream")
		for _, f := range body.File {
			if !f.Selected {
				continue
			}
			if f.ContentType != "" {
				setHeader(out, "Content-Type", f.ContentType)
			}
			if f.FilePath != "" {
				data, err := os.ReadFile(resolve(dir, fill(f.FilePath)))
				if err != nil {
					return fmt.Errorf("body file: %w", err)
				}
				out.Body = data
			}
			break
		}
	case "formUrlEncoded":
		contentType("application/x-www-form-urlencoded")
		var pairs []string
		for _, p := range body.FormURLEncoded {
			if p.Enabled {
				pairs = append(pairs, url.QueryEscape(fill(p.Name))+"="+url.QueryEscape(fill(text(p.Value))))
			}
		}
		out.Body = []byte(strings.Join(pairs, "&"))
	case "multipartForm":
		return buildMultipart(out, body.MultipartForm, contentType("multipart/form-data"), fill, dir)
	case "graphql":
		contentType("application/json")
		var query, variables string
		if body.GraphQL != nil {
			query, variables = body.GraphQL.Query, body.GraphQL.Variables
		}
		variables = vars.InterpolateJSON(decomment(variables))
		if strings.TrimSpace(variables) == "" {
			variables = "{}"
		}
		if !json.Valid([]byte(variables)) {
			var v any
			err := json.Unmarshal([]byte(variables), &v)
			return fmt.Errorf("Failed to parse GraphQL variables: %v", err)
		}
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		err := enc.Encode(struct {
			Query     string          `json:"query"`
			Variables json.RawMessage `json:"variables"`
		}{vars.InterpolateJSON(query), json.RawMessage(variables)})
		if err != nil {
			return err
		}
		out.Body = bytes.TrimSuffix(b.Bytes(), []byte("\n"))
	}
	return nil
}

func fileList(v any) []string {
	switch x := v.(type) {
	case string:
		if x != "" {
			return []string{x}
		}
	case []string:
		return x
	case []any:
		var out []string
		for _, e := range x {
			if s, ok := e.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

var quoteEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", "%0D", "\n", "%0A")

func buildMultipart(out *model.HTTPRequest, fields []model.KV, contentType string, fill func(string) string, dir string) error {
	// Size the buffer once, so large files are not copied again as it grows.
	size := 1024
	for _, f := range fields {
		if f.Enabled && f.Type == "file" {
			for _, p := range fileList(f.Value) {
				if st, err := os.Stat(resolve(dir, fill(p))); err == nil {
					size += int(st.Size()) + 512
				}
			}
		} else if f.Enabled {
			size += len(text(f.Value)) + 256
		}
	}
	var buf bytes.Buffer
	buf.Grow(size)
	w := multipart.NewWriter(&buf)
	_, params, _ := mime.ParseMediaType(contentType)
	if b := params["boundary"]; b != "" {
		if err := w.SetBoundary(b); err != nil {
			return err
		}
	} else {
		setHeader(out, "Content-Type", contentType+"; boundary="+w.Boundary())
	}
	part := func(name, filename, ct string) (io.Writer, error) {
		h := textproto.MIMEHeader{}
		disposition := `form-data; name="` + quoteEscaper.Replace(name) + `"`
		if filename != "" {
			disposition += `; filename="` + quoteEscaper.Replace(filename) + `"`
		}
		h.Set("Content-Disposition", disposition)
		if ct != "" {
			h.Set("Content-Type", ct)
		}
		return w.CreatePart(h)
	}
	for _, f := range fields {
		if !f.Enabled {
			continue
		}
		name, ct := fill(f.Name), fill(f.ContentType)
		if f.Type != "file" {
			values := []string{text(f.Value)}
			if list, ok := f.Value.([]any); ok {
				values = fileList(list)
			} else if list, ok := f.Value.([]string); ok {
				values = list
			}
			for _, v := range values {
				p, err := part(name, "", ct)
				if err != nil {
					return err
				}
				io.WriteString(p, fill(v))
			}
			continue
		}
		for _, path := range fileList(f.Value) {
			path = resolve(dir, fill(path))
			file, err := os.Open(path)
			if err != nil {
				return fmt.Errorf("form file: %w", err)
			}
			t := ct
			if t == "" {
				if t = mime.TypeByExtension(filepath.Ext(path)); t == "" {
					t = "application/octet-stream"
				}
			}
			p, err := part(name, filepath.Base(path), t)
			if err == nil {
				_, err = io.Copy(p, file)
			}
			file.Close()
			if err != nil {
				return fmt.Errorf("form file: %w", err)
			}
		}
	}
	if err := w.Close(); err != nil {
		return err
	}
	out.Body = buf.Bytes()
	return nil
}
