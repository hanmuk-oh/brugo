package tui

import (
	"encoding/json"
	"mime"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// fields is what the screen edits of a request. Everything else in the file is carried through.
type fields struct {
	Method, URL       string
	Params, Headers   string // "name: value" lines; "//" turns one off, "/name" is a path parameter
	BodyMode, Body    string // form and file bodies are lines too
	GQLVars           string
	AuthMode, Auth    string // "field: value" lines
	Pre, Post         string
	Tests             string
	VarsPre, VarsPost string
	Assert            string // "expression: operator value" lines
	Docs              string
	Settings          string // "key: value" lines
	Tags              string // comma separated
}

var textModes = []string{"json", "text", "xml", "sparql"}

func str(v any) string { s, _ := v.(string); return s }

func mapOf(m map[string]any, k string) map[string]any { v, _ := m[k].(map[string]any); return v }

func ensureMap(m map[string]any, k string) map[string]any {
	if v := mapOf(m, k); v != nil {
		return v
	}
	v := map[string]any{}
	m[k] = v
	return v
}

func listOf(v any) []map[string]any {
	arr, _ := v.([]any)
	var out []map[string]any
	for _, e := range arr {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// lineText is a value as one line of an editor; its line breaks show as ⏎.
func lineText(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "⏎")
}

// typed is the value a line stands for. A line that still shows what the file had keeps the
// file's value, with its tabs, spaces and line breaks.
func typed(shown string, was any) string {
	if s, ok := was.(string); ok && strings.TrimSpace(shown) == strings.TrimSpace(clean(lineText(s))) {
		return s
	}
	return strings.ReplaceAll(shown, "⏎", "\n")
}

func off(r map[string]any) bool { on, ok := r["enabled"].(bool); return ok && !on }

func lines(rows []map[string]any) string {
	var out []string
	for _, r := range rows {
		s := str(r["name"]) + ": " + lineText(str(r["value"]))
		if str(r["type"]) == "path" {
			s = "/" + s
		} else if off(r) {
			s = "//" + s
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

type line struct {
	name, value string
	on, path    bool
}

// parseLines reads the rows that hold something.
func parseLines(text string) []line {
	var out []line
	for _, it := range kvParse(text) {
		l := line{name: strings.TrimSpace(it.Name), value: strings.TrimSpace(it.Value), on: !it.Off, path: it.Path}
		if l.name != "" || l.value != "" {
			out = append(out, l)
		}
	}
	return out
}

// named hands out the file's rows by name, in order, so that their extra keys survive.
func named(old []map[string]any, key string) func(string) map[string]any {
	by := map[string][]map[string]any{}
	for _, r := range old {
		by[str(r[key])] = append(by[str(r[key])], r)
	}
	return func(name string) map[string]any {
		if same := by[name]; len(same) > 0 {
			by[name] = same[1:]
			r := map[string]any{}
			for k, v := range same[0] {
				r[k] = v
			}
			return r
		}
		return map[string]any{}
	}
}

// rows turns lines back into file rows.
func rows(text string, old []map[string]any, param bool) []any {
	take := named(old, "name")
	out := []any{}
	for _, l := range parseLines(text) {
		r := take(l.name)
		r["name"], r["value"], r["enabled"] = l.name, typed(l.value, r["value"]), l.on
		if param {
			r["type"] = "query"
			if l.path {
				r["type"] = "path"
			}
		}
		out = append(out, r)
	}
	return out
}

// ---------------------------------------------------------------- multipart and file bodies

var contentTypeMark = regexp.MustCompile(`\s*@contentType\(([^)]*)\)$`)

func paths(v any) []string {
	if s, ok := v.(string); ok {
		return []string{s}
	}
	var out []string
	arr, _ := v.([]any)
	for _, e := range arr {
		out = append(out, str(e))
	}
	return out
}

// formValue is a multipart field as Bruno writes it in .bru files.
func formValue(r map[string]any) string {
	v := lineText(str(r["value"]))
	if str(r["type"]) == "file" {
		v = "@file(" + strings.Join(paths(r["value"]), "|") + ")"
	}
	if t := str(r["contentType"]); t != "" {
		v += " @contentType(" + t + ")"
	}
	return v
}

func formLines(list []map[string]any) string {
	var out []string
	for _, r := range list {
		s := str(r["name"]) + ": " + formValue(r)
		if off(r) {
			s = "//" + s
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

func formRows(text string, old []map[string]any) []any {
	take := named(old, "name")
	out := []any{}
	for _, l := range parseLines(text) {
		r := take(l.name)
		r["name"], r["enabled"] = l.name, l.on
		if len(r) > 3 && formValue(r) == l.value { // untouched
			out = append(out, r)
			continue
		}
		v, ct := l.value, ""
		if m := contentTypeMark.FindStringSubmatch(v); m != nil {
			v, ct = strings.TrimSuffix(v, m[0]), m[1]
		}
		if inner, ok := strings.CutPrefix(v, "@file("); ok && strings.HasSuffix(inner, ")") {
			var files []any
			for _, p := range strings.Split(strings.TrimSuffix(inner, ")"), "|") {
				if p = strings.TrimSpace(p); p != "" {
					files = append(files, p)
				}
			}
			if files == nil {
				files = []any{}
			}
			r["type"], r["value"] = "file", files
		} else {
			was := r["value"]
			r["type"], r["value"] = "text", typed(v, was)
		}
		if ct != "" {
			r["contentType"] = ct
		} else {
			delete(r, "contentType")
		}
		out = append(out, r)
	}
	return out
}

// The file body is a table of paths and content types, of which the one that is on is sent.
func fileLines(list []map[string]any) string {
	var out []string
	for _, r := range list {
		s := str(r["filePath"]) + ": " + str(r["contentType"])
		if on, _ := r["selected"].(bool); !on {
			s = "//" + s
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

func contentTypeFor(path string) string {
	t, _, err := mime.ParseMediaType(mime.TypeByExtension(strings.ToLower(filepath.Ext(path))))
	if err != nil {
		return "application/octet-stream"
	}
	return t
}

func fileRows(text string, old []map[string]any) []any {
	take := named(old, "filePath")
	out := []any{}
	chosen := false
	for _, l := range parseLines(text) {
		// A path typed without a type has no ": " to cut at, but may hold a colon (C:\...).
		path, ct := l.name, l.value
		if len(path) == 1 && strings.HasPrefix(ct, "\\") {
			path, ct = path+":"+ct, ""
		}
		r := take(path)
		if len(r) == 0 && ct == "" {
			ct = contentTypeFor(path)
		}
		r["filePath"], r["selected"] = path, l.on && !chosen
		chosen = chosen || l.on
		if ct != "" {
			r["contentType"] = ct
		} else {
			delete(r, "contentType")
		}
		out = append(out, r)
	}
	return out
}

// bodyText is what the editor shows of one body mode of the file.
func bodyText(body map[string]any, mode string) string {
	switch mode {
	case "none":
		return ""
	case "formUrlEncoded":
		return lines(listOf(body[mode]))
	case "multipartForm":
		return formLines(listOf(body[mode]))
	case "file":
		return fileLines(listOf(body[mode]))
	case "graphql":
		return str(mapOf(body, "graphql")["query"])
	}
	return str(body[mode])
}

// setBody writes the text of one mode other than GraphQL.
func setBody(body map[string]any, mode, text string) {
	switch mode {
	case "none", "graphql":
	case "formUrlEncoded":
		body[mode] = rows(text, listOf(body[mode]), false)
	case "multipartForm":
		body[mode] = formRows(text, listOf(body[mode]))
	case "file":
		body[mode] = fileRows(text, listOf(body[mode]))
	default:
		body[mode] = nilIfEmpty(text)
	}
}

// ---------------------------------------------------------------- settings

var settingKeys = []string{"encodeUrl", "followRedirects", "maxRedirects", "timeout"}

var settingDefaults = map[string]string{"encodeUrl": "true", "followRedirects": "true", "maxRedirects": "5", "timeout": "inherit"}

func scalar(v any) string {
	switch v := v.(type) {
	case bool:
		return strconv.FormatBool(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case json.Number:
		return v.String()
	case string:
		return v
	}
	return ""
}

func settingsText(s map[string]any) string {
	var out []string
	for _, k := range settingKeys {
		v := scalar(s[k])
		if s[k] == nil {
			v = settingDefaults[k]
		}
		out = append(out, k+": "+v)
	}
	return strings.Join(out, "\n")
}

// values reads "key: value" lines.
func values(text string) map[string]string {
	out := map[string]string{}
	for _, s := range strings.Split(text, "\n") {
		if k, v, ok := strings.Cut(s, ":"); ok {
			out[strings.TrimSpace(k)] = strings.TrimPrefix(v, " ")
		}
	}
	return out
}

// setValue changes one line of "key: value" text.
func setValue(text, key, value string) string {
	out := strings.Split(text, "\n")
	for i, s := range out {
		if k, _, ok := strings.Cut(s, ":"); ok && strings.TrimSpace(k) == key {
			out[i] = key + ": " + lineText(value)
			return strings.Join(out, "\n")
		}
	}
	if text == "" {
		return key + ": " + lineText(value)
	}
	return text + "\n" + key + ": " + lineText(value)
}

// applySettings writes what changed, and whatever the file lacks: a partly written block of
// settings reads back as switched off.
func applySettings(out map[string]any, now, was string) {
	v, old := values(now), values(was)
	s := ensureMap(out, "settings")
	for _, k := range settingKeys {
		if s[k] != nil && v[k] == old[k] {
			continue
		}
		text := strings.TrimSpace(v[k])
		switch k {
		case "encodeUrl", "followRedirects":
			s[k] = text != "false"
		default:
			if n, err := strconv.Atoi(text); err == nil && n >= 0 {
				s[k] = n
			} else if k == "timeout" && (text == "" || text == "inherit") {
				s[k] = "inherit"
			}
		}
	}
}

func tagList(s string) []string {
	var out []string
	for _, t := range strings.Split(s, ",") {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// ----------------------------------------------------------------

var pathParam = regexp.MustCompile(`/:([A-Za-z0-9_\-.]+)`)

func splitURL(u string) (base, query, frag string) {
	base, query, _ = strings.Cut(u, "?")
	if q, h, ok := strings.Cut(query, "#"); ok {
		query, frag = q, "#"+h
	}
	return
}

func queryLines(query string) []string {
	var out []string
	for _, kv := range strings.Split(query, "&") {
		if kv != "" {
			k, v, _ := strings.Cut(kv, "=")
			out = append(out, k+": "+v)
		}
	}
	return out
}

func loadFields(item map[string]any) fields {
	req := mapOf(item, "request")
	vars := mapOf(req, "vars")
	f := fields{
		Method:   strings.ToUpper(str(req["method"])),
		URL:      str(req["url"]),
		Params:   lines(listOf(req["params"])),
		Headers:  lines(listOf(req["headers"])),
		Pre:      str(mapOf(req, "script")["req"]),
		Post:     str(mapOf(req, "script")["res"]),
		Tests:    str(req["tests"]),
		VarsPre:  lines(listOf(vars["req"])),
		VarsPost: lines(listOf(vars["res"])),
		Assert:   lines(listOf(req["assertions"])),
		Docs:     str(req["docs"]),
		Settings: settingsText(mapOf(item, "settings")),
	}
	var tags []string
	list, _ := item["tags"].([]any)
	for _, t := range list {
		tags = append(tags, str(t))
	}
	f.Tags = strings.Join(tags, ", ")
	if f.Method == "" {
		f.Method = "GET"
	}
	// A hand-written file may keep the query in the URL only: show it.
	if _, q, _ := splitURL(f.URL); q != "" && !slices.ContainsFunc(parseLines(f.Params), func(l line) bool { return l.on && !l.path }) {
		add := queryLines(q)
		if f.Params != "" {
			add = append(add, f.Params)
		}
		f.Params = strings.Join(add, "\n")
	}
	body := mapOf(req, "body")
	f.BodyMode = str(body["mode"])
	if str(item["type"]) == "graphql-request" {
		f.BodyMode = "graphql"
	}
	if f.BodyMode == "" {
		f.BodyMode = "none"
	}
	f.Body = bodyText(body, f.BodyMode)
	if f.BodyMode == "graphql" {
		f.GQLVars = str(mapOf(body, "graphql")["variables"])
	}
	auth := mapOf(req, "auth")
	f.AuthMode = str(auth["mode"])
	if f.AuthMode == "" {
		f.AuthMode = "none"
	}
	f.Auth = authText(auth, f.AuthMode)
	return f
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// apply returns a copy of item with the fields written into it.
func (f fields) apply(item map[string]any) map[string]any {
	b, _ := json.Marshal(item)
	out := map[string]any{}
	_ = json.Unmarshal(b, &out)
	req := ensureMap(out, "request")
	was := loadFields(item)
	req["method"], req["url"] = f.Method, f.URL
	if f.Params != was.Params {
		req["params"] = rows(f.Params, listOf(req["params"]), true)
	}
	if f.Headers != was.Headers {
		req["headers"] = rows(f.Headers, listOf(req["headers"]), false)
	}
	if f.Pre != was.Pre || f.Post != was.Post {
		script := ensureMap(req, "script")
		script["req"], script["res"] = nilIfEmpty(f.Pre), nilIfEmpty(f.Post)
	}
	if f.Tests != was.Tests {
		req["tests"] = nilIfEmpty(f.Tests)
	}
	if f.VarsPre != was.VarsPre {
		vars := ensureMap(req, "vars")
		vars["req"] = rows(f.VarsPre, listOf(vars["req"]), false)
	}
	if f.VarsPost != was.VarsPost {
		vars := ensureMap(req, "vars")
		vars["res"] = rows(f.VarsPost, listOf(vars["res"]), false)
	}
	if f.Assert != was.Assert {
		req["assertions"] = rows(f.Assert, listOf(req["assertions"]), false)
	}
	if f.Docs != was.Docs {
		req["docs"] = nilIfEmpty(f.Docs)
	}
	if f.Settings != was.Settings {
		applySettings(out, f.Settings, was.Settings)
	}
	if f.Tags != was.Tags {
		tags := []any{}
		for _, t := range tagList(f.Tags) {
			tags = append(tags, t)
		}
		out["tags"] = tags
	}
	if f.BodyMode != was.BodyMode || f.Body != was.Body || f.GQLVars != was.GQLVars {
		body := ensureMap(req, "body")
		body["mode"] = f.BodyMode
		if f.BodyMode == "graphql" {
			gql := ensureMap(body, "graphql")
			gql["query"], gql["variables"] = f.Body, f.GQLVars
		} else if f.Body != bodyText(body, f.BodyMode) {
			setBody(body, f.BodyMode, f.Body)
		}
	}
	if f.AuthMode != was.AuthMode || f.Auth != was.Auth {
		applyAuth(ensureMap(req, "auth"), f.AuthMode, f.Auth)
	}
	return out
}

// sync carries an edit of the URL into the query and path lines, or the other way round. was
// is the state at the last sync; if both changed the lines win.
func (f *fields) sync(was fields) {
	base, query, frag := splitURL(f.URL)
	switch {
	case f.Params != was.Params:
		if slices.Equal(queryOf(f.Params), queryOf(was.Params)) {
			return // a path value or a row that is off: the URL stays as written
		}
		if q := queryOf(f.Params); len(q) > 0 {
			base += "?" + strings.Join(q, "&")
		}
		f.URL = base + frag
	case f.URL != was.URL:
		out := queryLines(query)
		old := kvParse(f.Params)
		var paths []kvItem
		for _, it := range old {
			switch {
			case it.Off:
				out = append(out, kvJoin([]kvItem{it}))
			case it.Path:
				paths = append(paths, it)
			}
		}
		// One path row for each :name of the URL.
		var seen []string
		for _, m := range pathParam.FindAllStringSubmatch(base, -1) {
			if slices.Contains(seen, m[1]) {
				continue
			}
			seen = append(seen, m[1])
			it := kvItem{Name: m[1], Path: true}
			if i := slices.IndexFunc(paths, func(p kvItem) bool { return p.Name == m[1] }); i >= 0 {
				it = paths[i]
			}
			out = append(out, kvJoin([]kvItem{it}))
		}
		f.Params = strings.Join(out, "\n")
	}
}

// queryOf is the query string the lines stand for.
func queryOf(params string) []string {
	var q []string
	for _, l := range parseLines(params) {
		if l.on && !l.path && l.name != "" {
			if l.value == "" {
				q = append(q, l.name)
			} else {
				q = append(q, l.name+"="+l.value)
			}
		}
	}
	return q
}
