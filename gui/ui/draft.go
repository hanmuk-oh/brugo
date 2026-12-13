package ui

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"gioui.org/widget"
)

// A draft is the editable state of one request, folder or the collection root. It wraps the
// JSON object produced by @usebruno/filestore; only the fields the editor knows about are
// touched on save, everything else (auth, vars, assertions, settings…) round-trips untouched.

type draftKind int

const (
	kindRequest draftKind = iota
	kindFolder
	kindCollection
)

// collectionSel is the selection key for the collection root settings.
const collectionSel = "\x00collection"

type kvRow struct {
	on       widget.Bool
	key, val widget.Editor
	del      widget.Clickable
	orig     map[string]any // extra fields to preserve (uid, type, description, …)
	fixedKey bool           // path params: name comes from the URL
	readOnly bool           // multipart file rows: value isn't editable here
	// last values written by the URL<->params sync, so its own echo isn't treated as an edit
	syncKey, syncVal string
	wasOn            bool
	rowExtra
}

func newRow(key, val string, enabled bool, orig map[string]any) *kvRow {
	r := &kvRow{orig: orig}
	r.key.SingleLine, r.val.SingleLine = true, true
	r.key.SetText(key)
	r.val.SetText(val)
	r.on.Value = enabled
	r.syncKey, r.syncVal, r.wasOn = key, val, enabled
	return r
}

var textBodyModes = []string{"json", "text", "xml", "sparql"}

type draft struct {
	kind   draftKind
	path   string         // collection-relative path ("" for the collection)
	raw    map[string]any // filestore JSON (item / folder / collection root)
	config map[string]any // collection only: brunoConfig

	typ        string // "http-request" or "graphql-request"
	method     string
	url        widget.Editor
	urlSynced  string
	params     []*kvRow // query params
	paramCount int      // rows when the URL was last written from them
	pathParams []*kvRow
	headers    []*kvRow
	bodyMode   string
	httpBody   string // body mode and method to go back to from GraphQL
	httpMethod string
	bodyTexts  map[string]string // per text mode, so switching modes keeps content
	body       widget.Editor
	gqlVars    widget.Editor
	form       []*kvRow // formUrlEncoded or multipartForm rows
	formMode   string   // which body mode `form` belongs to
	pre, post  widget.Editor
	tests      widget.Editor
	docs       widget.Editor

	saved       string // snapshot at last load/save
	dirty       bool
	diskHash    string // hash of the file as we last loaded/saved it
	diskChanged bool   // the file changed on disk while we had unsaved edits

	addParam, addHeader, addForm widget.Clickable
	reloadBtn, keepBtn           widget.Clickable

	methodDD, bodyDD, authDD dropdown
	authMode                 string
	auth                     map[string]*widget.Editor // "mode.field"
	authChoice               map[string]*dropdown      // fields with fixed values
	authValue                map[string]string         // their selection
	authCheck                map[string]*widget.Bool   // checkbox fields
	reveal                   widget.Bool               // show secret fields
	preVars, postVars        []*kvRow
	asserts                  []*kvRow
	addPreVar, addPostVar    widget.Clickable
	addAssert, prettify      widget.Clickable
	prettifyVars             widget.Clickable
	typeDD                   dropdown
	encodeURL, follow        widget.Bool
	maxRedirects, timeout    widget.Editor
	draftExtra
}

func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func mapOf(m map[string]any, k string) map[string]any {
	if v, ok := m[k].(map[string]any); ok {
		return v
	}
	return nil
}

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
	out := make([]map[string]any, 0, len(arr))
	for _, e := range arr {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func enabledOf(m map[string]any) bool {
	if b, ok := m["enabled"].(bool); ok {
		return b
	}
	return true
}

func rowsFrom(list []map[string]any) []*kvRow {
	var rows []*kvRow
	for _, m := range list {
		val := str(m["value"])
		r := newRow(str(m["name"]), val, enabledOf(m), m)
		if str(m["type"]) == "file" {
			r.readOnly = true
			if arr, ok := m["value"].([]any); ok {
				var parts []string
				for _, a := range arr {
					parts = append(parts, str(a))
				}
				r.showPath(strings.Join(parts, ", "))
			}
		}
		rows = append(rows, r)
	}
	return rows
}

func multiline() widget.Editor { return widget.Editor{} }

func newDraft(kind draftKind, path string, raw, config map[string]any) *draft {
	d := &draft{kind: kind, path: path, raw: raw, config: config, bodyTexts: map[string]string{}}
	d.url.SingleLine, d.url.Submit = true, true
	d.body, d.gqlVars, d.pre, d.post, d.tests, d.docs = multiline(), multiline(), multiline(), multiline(), multiline(), multiline()
	d.load()
	return d
}

func (d *draft) load() {
	req := mapOf(d.raw, "request")
	if req == nil {
		req = map[string]any{}
	}
	d.headers = rowsFrom(listOf(req["headers"]))
	d.loadAuth(mapOf(req, "auth"))
	vars := mapOf(req, "vars")
	d.preVars, d.postVars = rowsFrom(listOf(vars["req"])), rowsFrom(listOf(vars["res"]))
	script := mapOf(req, "script")
	d.pre.SetText(str(script["req"]))
	d.post.SetText(str(script["res"]))
	d.tests.SetText(str(req["tests"]))

	if d.kind != kindRequest {
		d.docs.SetText(str(d.raw["docs"]))
		d.loadExtra()
		d.saved = d.snapshot()
		d.dirty = false
		return
	}
	d.docs.SetText(str(req["docs"]))
	d.method = strings.ToUpper(str(req["method"]))
	if d.method == "" {
		d.method = "GET"
	}
	d.url.SetText(str(req["url"]))
	d.urlSynced = d.url.Text()
	d.params, d.pathParams = nil, nil
	for _, p := range listOf(req["params"]) {
		row := rowsFrom([]map[string]any{p})[0]
		if str(p["type"]) == "path" {
			row.fixedKey = true
			d.pathParams = append(d.pathParams, row)
		} else {
			d.params = append(d.params, row)
		}
	}
	d.syncPathParams()
	d.paramCount = len(d.params)
	// A hand-written file may keep the query in the URL only: show it, without
	// counting that as an edit.
	if _, q := splitURL(d.url.Text()); q != "" && !slices.ContainsFunc(d.params, func(r *kvRow) bool { return r.on.Value }) {
		d.syncParamsFromURL()
	}

	body := mapOf(req, "body")
	d.typ = str(d.raw["type"])
	d.bodyMode = str(body["mode"])
	if d.bodyMode == "" {
		d.bodyMode = "none"
	}
	if d.typ == "graphql-request" {
		d.bodyMode = "graphql"
	}
	for _, m := range textBodyModes {
		d.bodyTexts[m] = str(body[m])
	}
	gql := mapOf(body, "graphql")
	d.bodyTexts["graphql"] = str(gql["query"])
	d.gqlVars.SetText(str(gql["variables"]))
	d.setBodyEditor()
	d.asserts = rowsFrom(listOf(req["assertions"]))
	d.loadSettings(mapOf(d.raw, "settings"))
	d.loadExtra()
	d.saved = d.snapshot()
	d.dirty = false
}

// setType switches the request between HTTP and GraphQL, keeping what was typed for each.
func (d *draft) setType(t string) {
	if t == d.typ {
		return
	}
	if t == "graphql-request" {
		d.httpBody, d.httpMethod = d.bodyMode, d.method
		d.setBodyMode("graphql")
		d.method = "POST"
	} else {
		mode := d.httpBody
		if mode == "" || mode == "graphql" {
			mode = "none"
		}
		d.setBodyMode(mode)
		if d.httpMethod != "" {
			d.method = d.httpMethod
		}
	}
	d.typ = t
}

// setBodyEditor loads the editor(s) for the current body mode.
func (d *draft) setBodyEditor() {
	switch d.bodyMode {
	case "formUrlEncoded", "multipartForm":
		if d.formMode != d.bodyMode {
			body := mapOf(mapOf(d.raw, "request"), "body")
			d.form = rowsFrom(listOf(body[d.bodyMode]))
			d.formMode = d.bodyMode
		}
	default:
		d.body.SetText(d.bodyTexts[d.bodyMode])
	}
}

func (d *draft) setBodyMode(mode string) {
	if mode == d.bodyMode {
		return
	}
	if _, ok := d.bodyTexts[d.bodyMode]; ok {
		d.bodyTexts[d.bodyMode] = d.body.Text()
	}
	if d.formMode == d.bodyMode && d.form != nil {
		// keep edited form rows in raw so switching back restores them
		body := ensureMap(ensureMap(d.raw, "request"), "body")
		body[d.formMode] = formList(d.form, d.formMode)
		d.formMode = ""
	}
	d.bodyMode = mode
	d.setBodyEditor()
}

func (d *draft) snapshot() string {
	var b strings.Builder
	w := func(s string) { b.WriteString(s); b.WriteByte(0) }
	rows := func(rs []*kvRow) {
		for _, r := range rs {
			if r.on.Value {
				w("1")
			} else {
				w("0")
			}
			w(r.key.Text())
			w(r.val.Text())
		}
		w("|")
	}
	w(d.typ)
	w(d.method)
	w(d.url.Text())
	rows(d.params)
	rows(d.pathParams)
	rows(d.headers)
	rows(d.preVars)
	rows(d.postVars)
	rows(d.asserts)
	w(d.authMode)
	w(d.authSnapshot())
	if d.kind == kindRequest {
		if d.encodeURL.Value {
			w("e")
		}
		if d.follow.Value {
			w("f")
		}
		w(d.maxRedirects.Text())
		w(d.timeout.Text())
	}
	w(d.bodyMode)
	if _, ok := d.bodyTexts[d.bodyMode]; ok {
		w(d.body.Text())
	}
	if d.bodyMode == "formUrlEncoded" || d.bodyMode == "multipartForm" {
		rows(d.form)
	}
	w(d.gqlVars.Text())
	w(d.pre.Text())
	w(d.post.Text())
	w(d.tests.Text())
	w(d.docs.Text())
	d.snapshotExtra(w)
	return b.String()
}

func (d *draft) refreshDirty() { d.dirty = d.snapshot() != d.saved }

func nilIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func rowsToList(rows []*kvRow, typ string) []any {
	out := []any{}
	for _, r := range rows {
		k, v := strings.TrimSpace(r.key.Text()), r.val.Text()
		if k == "" && v == "" {
			continue
		}
		m := map[string]any{}
		for key, val := range r.orig {
			m[key] = val
		}
		m["name"] = k
		if !r.readOnly {
			m["value"] = v
		}
		m["enabled"] = r.on.Value
		if typ != "" {
			m["type"] = typ
		}
		out = append(out, m)
	}
	return out
}

// apply writes the editor state into d.raw (in place) and returns it.
func (d *draft) apply() map[string]any {
	if d.stream != nil {
		return d.applyStream()
	}
	req := ensureMap(d.raw, "request")
	req["headers"] = rowsToList(d.headers, "")
	script := ensureMap(req, "script")
	script["req"] = nilIfEmpty(d.pre.Text())
	script["res"] = nilIfEmpty(d.post.Text())
	req["tests"] = nilIfEmpty(d.tests.Text())
	d.applyAuth(req)
	vars := ensureMap(req, "vars")
	vars["req"], vars["res"] = rowsToList(d.preVars, ""), rowsToList(d.postVars, "")
	if d.kind != kindRequest {
		d.raw["docs"] = nilIfEmpty(d.docs.Text())
		return d.raw
	}
	req["docs"] = nilIfEmpty(d.docs.Text())
	if d.typ != "" {
		d.raw["type"] = d.typ
	}
	req["method"] = d.method
	req["url"] = d.url.Text()
	req["params"] = append(rowsToList(d.params, "query"), rowsToList(d.pathParams, "path")...)

	req["assertions"] = rowsToList(d.asserts, "")
	d.applySettings()

	body := ensureMap(req, "body")
	body["mode"] = d.bodyMode
	if _, ok := d.bodyTexts[d.bodyMode]; ok {
		d.bodyTexts[d.bodyMode] = d.body.Text()
	}
	for _, m := range textBodyModes {
		if t := d.bodyTexts[m]; t != "" || body[m] != nil {
			body[m] = nilIfEmpty(t)
		}
	}
	if d.bodyMode == "graphql" || d.bodyTexts["graphql"] != "" || d.gqlVars.Text() != "" {
		gql := ensureMap(body, "graphql")
		gql["query"] = d.bodyTexts["graphql"]
		gql["variables"] = d.gqlVars.Text()
	}
	if d.formMode != "" {
		body[d.formMode] = formList(d.form, d.formMode)
	}
	d.applyExtra(body)
	return d.raw
}

// applyCopy returns the edited object without touching d.raw (used to run unsaved drafts).
func (d *draft) applyCopy() map[string]any {
	b, _ := json.Marshal(d.raw)
	var cp map[string]any
	_ = json.Unmarshal(b, &cp)
	saved := d.raw
	d.raw = cp
	out := d.apply()
	d.raw = saved
	return out
}

func (d *draft) markSaved() {
	d.saved = d.snapshot()
	d.dirty = false
	d.diskChanged = false
}

// ---- URL <-> params sync (like the Bruno app) ----

// outside is the position of the first c that isn't inside a {{variable}}, or -1.
func outside(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if strings.HasPrefix(s[i:], "{{") {
			if end := strings.Index(s[i:], "}}"); end >= 0 {
				i += end + 1
				continue
			}
		}
		if s[i] == c {
			return i
		}
	}
	return -1
}

func cutOutside(s string, c byte) (before, after string) {
	if i := outside(s, c); i >= 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

func splitURL(u string) (base, query string) {
	u, _ = cutOutside(u, '#')
	return cutOutside(u, '?')
}

type pair struct{ k, v string }

func parseQuery(q string) []pair {
	var out []pair
	for q != "" {
		var part string
		part, q = cutOutside(q, '&')
		if part == "" {
			continue
		}
		k, v := cutOutside(part, '=')
		out = append(out, pair{k, v})
	}
	return out
}

// syncParamsFromURL rebuilds the query rows after the URL was edited. Disabled rows are kept.
func (d *draft) syncParamsFromURL() {
	_, q := splitURL(d.url.Text())
	pairs := parseQuery(q)
	var rows []*kvRow
	i := 0
	for _, r := range d.params {
		if !r.on.Value {
			continue
		}
		if i < len(pairs) {
			p := pairs[i]
			if r.key.Text() != p.k {
				r.key.SetText(p.k)
			}
			if r.val.Text() != p.v {
				r.val.SetText(p.v)
			}
			r.syncKey, r.syncVal = p.k, p.v
			rows = append(rows, r)
			i++
		}
	}
	for ; i < len(pairs); i++ {
		rows = append(rows, newRow(pairs[i].k, pairs[i].v, true, nil))
	}
	for _, r := range d.params {
		if !r.on.Value {
			rows = append(rows, r)
		}
	}
	d.params, d.paramCount = rows, len(rows)
	d.syncPathParams()
}

var pathParamRE = regexp.MustCompile(`/:([A-Za-z0-9_\-.]+)`)

// syncPathParams keeps one path-param row per `:name` segment in the URL.
func (d *draft) syncPathParams() {
	base, _ := splitURL(d.url.Text())
	old := map[string]*kvRow{}
	for _, r := range d.pathParams {
		old[r.key.Text()] = r
	}
	var rows []*kvRow
	for _, m := range pathParamRE.FindAllStringSubmatch(base, -1) {
		r := old[m[1]]
		if r == nil {
			r = newRow(m[1], "", true, nil)
		}
		r.fixedKey = true
		rows = append(rows, r)
	}
	d.pathParams = rows
}

// syncURLFromParams rewrites the URL's query string from the enabled rows.
func (d *draft) syncURLFromParams() {
	base, _ := splitURL(d.url.Text())
	var parts []string
	for _, r := range d.params {
		if !r.on.Value || r.key.Text() == "" {
			continue
		}
		parts = append(parts, r.key.Text()+"="+r.val.Text())
		r.syncKey, r.syncVal = r.key.Text(), r.val.Text()
	}
	u := base
	if len(parts) > 0 {
		u += "?" + strings.Join(parts, "&")
	}
	if u != d.url.Text() {
		d.url.SetText(u)
	}
	d.urlSynced = u
}
