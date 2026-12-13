package gitdiff

// What changed in a Bruno file, field by field. The documents are the JSON the Bruno parser
// makes of each version; masking of secrets happens here too.

import (
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Kind says which parser reads the file at p, from its name and what the versions hold.
// kind "" means it is just text.
func Kind(p string, contents ...string) (kind, format string) {
	base := path.Base(p)
	ext := strings.ToLower(path.Ext(base))
	switch ext {
	case ".yml", ".yaml":
		format = "yml"
	case ".bru":
		format = "bru"
	case ".json":
		if base == "bruno.json" {
			return "config", "json"
		}
		return "", ""
	default:
		return "", ""
	}
	all := func(re *regexp.Regexp) bool { // every version that exists
		for _, c := range contents {
			if c != "" && !re.MatchString(c) {
				return false
			}
		}
		return true
	}
	switch {
	case base == "opencollection.yml" || base == "collection.bru":
		return "collection", format
	case base == "folder.yml" || base == "folder.bru":
		return "folder", format
	case path.Base(path.Dir(p)) == "environments":
		if ext == ".bru" || ext == ".yml" && all(ymlEnvRE) {
			return "environment", format
		}
	case ext == ".bru" && all(bruRequestRE):
		return "request", format
	case ext == ".yml" && all(ymlRequestRE) && all(ymlInfoRE):
		return "request", format
	}
	return "", ""
}

var (
	ymlEnvRE     = regexp.MustCompile(`(?m)^(variables|name):`)
	bruRequestRE = regexp.MustCompile(`(?m)^meta\s*\{`)
	ymlInfoRE    = regexp.MustCompile(`(?m)^info:`)
	ymlRequestRE = regexp.MustCompile(`(?m)^(http|graphql|grpc|websocket):`)
)

// ---------------------------------------------------------------- secrets

// Masked stands for a value that isn't shown.
const Masked = "••••••"

var secretWords = []string{"token", "secret", "password", "passwd", "pwd", "apikey", "api_key", "api-key",
	"credential", "private", "authorization", "bearer", "cookie", "session", "jwt", "accesskey", "access_key"}

// SecretName reports whether a header or variable of this name holds a secret.
func SecretName(name string) bool {
	n := strings.ToLower(name)
	return slices.ContainsFunc(secretWords, func(s string) bool { return strings.Contains(n, s) })
}

// gitSecretName is SecretName and the credentials of proxy and certificate settings.
func gitSecretName(name string) bool {
	return SecretName(name) || strings.Contains(strings.ToLower(name), "passphrase")
}

var refRE = regexp.MustCompile(`\{\{[^{}]*\}\}`)

// onlyRefs reports whether v holds no literal secret: only {{variables}} and a scheme word.
func onlyRefs(v string) bool {
	switch strings.TrimSpace(refRE.ReplaceAllString(v, "")) {
	case "", "Bearer", "Basic", "Token":
		return true
	}
	return false
}

func maskValue(v string) string {
	if v == "" || onlyRefs(v) {
		return v
	}
	return Masked
}

var (
	jwtRE    = regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*`)
	bearerRE = regexp.MustCompile(`Bearer [A-Za-z0-9._+/=-]{12,}`)
	queryRE  = regexp.MustCompile(`([?&]([A-Za-z0-9_.%-]+)=)([^&#\s"']+)`)
	assignRE = regexp.MustCompile(`^(\s*(?:-\s+)?(?:export\s+)?["']?)([A-Za-z0-9_.-]+)(["']?\s*[:=]\s*)(\S.*)$`)
)

// Redactor removes secrets from text that is about to be shown.
type Redactor struct {
	literals []string
	short    []string // too short to hunt for: masked only where a line assigns them
}

func (r *Redactor) Learn(value string) {
	if onlyRefs(value) {
		return
	}
	add := func(s string) {
		// Short ones would blank out half of the text.
		switch s = strings.TrimSpace(s); {
		case s == "" || s == "true" || s == "false":
		case len(s) < 4:
			r.short = append(r.short, s)
		case !slices.Contains(r.literals, s):
			r.literals = append(r.literals, s)
		}
	}
	for _, line := range TextLines(value) {
		add(line)
	}
	if _, rest, ok := strings.Cut(value, " "); ok && (strings.HasPrefix(value, "Bearer ") || strings.HasPrefix(value, "Basic ")) {
		add(rest)
	}
	slices.SortFunc(r.literals, func(a, b string) int { return len(b) - len(a) })
}

// Clean removes what is secret wherever it turns up.
func (r *Redactor) Clean(s string) string {
	for _, l := range r.literals {
		s = strings.ReplaceAll(s, l, Masked)
	}
	s = jwtRE.ReplaceAllString(s, Masked)
	s = bearerRE.ReplaceAllString(s, "Bearer "+Masked)
	s = runner.ScrubGit(s)
	return queryRE.ReplaceAllStringFunc(s, func(m string) string {
		p := queryRE.FindStringSubmatch(m)
		if gitSecretName(p[2]) && !onlyRefs(p[3]) {
			return p[1] + Masked
		}
		return m
	})
}

// LineMask is how much of a file that isn't parsed is masked line by line.
type LineMask int

const (
	ByName   LineMask = iota // `password: x` and the like
	EnvFile                  // an environment that couldn't be parsed: every value
	DotEnv                   // .env: every value
	AsParsed                 // parsed Bruno file: only what the parser called secret
)

func MaskingFor(p, kind string, parsed bool) LineMask {
	base := path.Base(p)
	switch {
	case base == ".env" || strings.HasPrefix(base, ".env.") || strings.HasSuffix(base, ".env"):
		return DotEnv
	case parsed:
		return AsParsed
	case path.Base(path.Dir(p)) == "environments" || kind == "environment":
		return EnvFile
	}
	return ByName
}

// Lines cleans the Lines of one version of a file.
func (r *Redactor) Lines(in []string, how LineMask) []string {
	out := make([]string, len(in))
	inKey, secretNext := false, false
	for i, line := range in {
		if strings.Contains(line, "PRIVATE KEY-----") {
			inKey = strings.Contains(line, "BEGIN")
			out[i] = line
			continue
		}
		if inKey {
			out[i] = Masked
			continue
		}
		if m := assignRE.FindStringSubmatch(line); m != nil && how != AsParsed {
			key, value := m[2], m[4]
			// `key: X-Api-Key` or `name: token`, with the secret on the value line after it.
			named := secretNext && key == "value"
			switch key {
			case "name", "key":
				secretNext = gitSecretName(strings.Trim(value, `"', `))
			case "value":
				secretNext = false
			}
			if named || how == DotEnv || how == EnvFile && key == "value" || gitSecretName(key) && !metaKey(key) {
				if !onlyRefs(strings.Trim(value, `"', `)) {
					line = m[1] + m[2] + m[3] + Masked
				}
			}
		}
		if m := assignRE.FindStringSubmatch(line); m != nil && slices.Contains(r.short, strings.Trim(m[4], `"', `)) {
			line = m[1] + m[2] + m[3] + Masked
		}
		out[i] = r.Clean(line)
	}
	return out
}

// metaKey reports names that are about a credential without holding one, such as tokenPlacement.
func metaKey(k string) bool {
	k = strings.ToLower(k)
	for _, end := range []string{"placement", "prefix", "url", "uri", "source", "type", "querykey", "credentialsid"} {
		if strings.HasSuffix(k, end) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- fields

// AuthFields is how an interface names the fields of the kinds of authentication.
type AuthFields func(mode, key string) (label string, secret, known bool)

// AuthLabels names the kinds of authentication.
var AuthLabels = map[string]string{
	"inherit": "Inherit", "none": "No Auth", "basic": "Basic Auth", "bearer": "Bearer Token", "apikey": "API Key",
	"digest": "Digest Auth", "ntlm": "NTLM Auth", "oauth2": "OAuth 2.0", "awsv4": "AWS Sig v4", "wsse": "WSSE Auth",
	"akamaiEdgegrid": "Akamai EdgeGrid",
}

// semField is one comparable thing in a file.
type semField struct {
	section, name string
	value         string // compared, never shown when secret
	shown         string // value as it may be displayed; "" = value
	off           bool   // a disabled row
	secret        bool
	code          bool // shown as a line diff
}

type fields []semField

func (f *fields) add(section, name, value string) *semField {
	*f = append(*f, semField{section: section, name: name, value: value})
	return &(*f)[len(*f)-1]
}

// text adds a multi-line field, unless it is empty.
func (f *fields) text(section, name string, v any) {
	if s := formatValue(v); strings.TrimSpace(s) != "" {
		f.add(section, name, strings.ReplaceAll(s, "\r\n", "\n")).code = true
	}
}

func formatValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case []any:
		var parts []string
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				b, _ := json.MarshalIndent(x, "", "  ")
				return string(b)
			}
			parts = append(parts, s)
		}
		return strings.Join(parts, ", ")
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

func empty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		for k, e := range x {
			if k != "uid" && !empty(e) {
				return false
			}
		}
		return true
	}
	return false
}

// flatten adds whatever v holds, one field per leaf, so that nothing goes unreported.
func (f *fields) flatten(section, name string, v any) {
	if empty(v) {
		return
	}
	join := func(k string) string {
		if name == "" {
			return k
		}
		return name + " › " + k
	}
	switch x := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			if k != "uid" {
				f.flatten(section, join(k), x[k])
			}
		}
	case []any:
		for i, e := range x {
			label := strconv.Itoa(i + 1)
			if m, ok := e.(map[string]any); ok {
				for _, k := range []string{"name", "key", "domain"} {
					if s := str(m[k]); s != "" {
						label = s
						break
					}
				}
			}
			f.flatten(section, join(label), e)
		}
	default:
		s := formatValue(x)
		field := f.add(section, name, s)
		last := name[strings.LastIndex(name, " ")+1:]
		field.secret = gitSecretName(last) && !metaKey(last)
		field.code = strings.Contains(s, "\n")
	}
}

// rows adds a list of name/value rows (headers, params, variables…).
func (f *fields) rows(section string, list []map[string]any) {
	for _, m := range list {
		name := str(m["name"])
		value := formatValue(m["value"])
		secret, _ := m["secret"].(bool)
		secret = secret || gitSecretName(name)
		row := f.add(section, name, value)
		row.off, row.secret = !enabledOf(m), secret
		row.code = strings.Contains(value, "\n")
		for _, k := range slices.Sorted(maps.Keys(m)) {
			switch k {
			case "name", "value", "uid", "enabled":
				continue
			case "type":
				if t := str(m[k]); t == "text" || t == "query" || t == "path" {
					continue
				}
			}
			if v := m[k]; !empty(v) && v != false {
				s := formatValue(v)
				if k == "secret" {
					s = "yes"
				}
				f.add(section, name+" · "+k, s).code = strings.Contains(s, "\n")
			}
		}
	}
}

// without is m less the keys already dealt with.
func withoutKeys(m map[string]any, keys ...string) map[string]any {
	out := maps.Clone(m)
	for _, k := range keys {
		delete(out, k)
	}
	return out
}

// docFields lists what a parsed file holds.
func docFields(kind string, doc map[string]any, auth AuthFields) fields {
	var f fields
	if doc == nil {
		return f
	}
	switch kind {
	case "request":
		for _, k := range [][2]string{{"name", "Name"}, {"type", "Type"}, {"seq", "Order"}, {"tags", "Tags"}} {
			if v := doc[k[0]]; !empty(v) {
				f.add("General", k[1], formatValue(v))
			}
		}
		req := mapOf(doc, "request")
		if v := str(req["method"]); v != "" {
			f.add("Request", "Method", v)
		}
		if v, ok := req["url"].(string); ok {
			f.add("Request", "URL", v)
		}
		f.requestFields(req, auth)
		f.text("Docs", "Docs", req["docs"])
		f.flatten("Settings", "", doc["settings"])
		for _, ex := range listOf(doc["examples"]) {
			f.example(ex)
		}
		f.flatten("Other", "", withoutKeys(doc, "uid", "name", "type", "seq", "tags", "request", "settings", "examples", "items", "filename", "pathname", "root"))
		f.flatten("Other", "request", withoutKeys(req, "method", "url", "params", "headers", "auth", "body", "script", "vars", "assertions", "tests", "docs"))
	case "folder", "collection":
		root := doc
		if r := mapOf(doc, "collectionRoot"); r != nil {
			root = r
		}
		meta := mapOf(root, "meta")
		if v := str(meta["name"]); v != "" {
			f.add("General", "Name", v)
		}
		if v := meta["seq"]; !empty(v) {
			f.add("General", "Order", formatValue(v))
		}
		req := mapOf(root, "request")
		f.requestFields(req, auth)
		f.text("Docs", "Docs", root["docs"])
		f.flatten("Configuration", "", doc["brunoConfig"])
		f.flatten("Other", "", withoutKeys(root, "uid", "meta", "request", "docs", "collectionRoot", "brunoConfig"))
		f.flatten("Other", "request", withoutKeys(req, "headers", "auth", "script", "vars", "tests"))
	case "environment":
		for _, m := range listOf(doc["variables"]) {
			row := maps.Clone(m)
			delete(row, "type")
			f.rows("Variables", []map[string]any{row})
		}
		f.flatten("General", "", withoutKeys(doc, "uid", "name", "variables"))
	case "config":
		f.flatten("Configuration", "", doc)
	}
	return f
}

// requestFields covers what requests, folders and the collection have in common.
func (f *fields) requestFields(req map[string]any, names AuthFields) {
	var query, pathParams []map[string]any
	for _, p := range listOf(req["params"]) {
		if str(p["type"]) == "path" {
			pathParams = append(pathParams, p)
		} else {
			query = append(query, p)
		}
	}
	f.rows("Query params", query)
	f.rows("Path params", pathParams)
	f.rows("Headers", listOf(req["headers"]))
	f.authFields(mapOf(req, "auth"), names)
	f.bodyFields(mapOf(req, "body"))
	vars := mapOf(req, "vars")
	f.rows("Variables", listOf(vars["req"]))
	f.rows("Post-response variables", listOf(vars["res"]))
	f.rows("Assertions", listOf(req["assertions"]))
	script := mapOf(req, "script")
	f.text("Scripts", "Pre-request", script["req"])
	f.text("Scripts", "Post-response", script["res"])
	for _, k := range slices.Sorted(maps.Keys(script)) {
		if k != "req" && k != "res" {
			f.text("Scripts", k, script[k])
		}
	}
	f.text("Tests", "Tests", req["tests"])
}

func (f *fields) authFields(auth map[string]any, names AuthFields) {
	mode := str(auth["mode"])
	if mode == "" || mode == "none" && len(withoutKeys(auth, "mode")) == 0 {
		return
	}
	label := AuthLabels[mode]
	if label == "" {
		label = mode
	}
	f.add("Auth", "Type", label)
	values := mapOf(auth, mode)
	for _, k := range slices.Sorted(maps.Keys(values)) {
		v := values[k]
		if empty(v) || v == false || k == "uid" {
			continue
		}
		name, secret := k, false
		known := false
		if names != nil {
			if label, hidden, ok := names(mode, k); ok {
				name, secret, known = label, hidden, true
			}
		}
		switch v.(type) {
		case map[string]any, []any: // oauth2 additional parameters
			f.flatten("Auth", name, v)
			continue
		}
		if !known {
			secret = gitSecretName(k) && !metaKey(k)
		}
		f.add("Auth", name, formatValue(v)).secret = secret
	}
	// Other modes' leftovers would otherwise change unseen.
	for _, k := range slices.Sorted(maps.Keys(auth)) {
		if k != "mode" && k != mode {
			f.flatten("Auth", k, auth[k])
		}
	}
}

var bodyNames = map[string]string{"json": "JSON", "text": "Text", "xml": "XML", "sparql": "SPARQL",
	"formUrlEncoded": "Form URL encoded", "multipartForm": "Multipart form", "graphql": "GraphQL", "file": "File", "none": "No body"}

func (f *fields) bodyFields(body map[string]any) {
	if body == nil {
		return
	}
	if mode := str(body["mode"]); mode != "" && mode != "none" {
		name := bodyNames[mode]
		if name == "" {
			name = mode
		}
		f.add("Body", "Type", name)
	}
	for _, mode := range []string{"json", "text", "xml", "sparql"} {
		f.text("Body", bodyNames[mode], body[mode])
	}
	f.rows("Form fields", listOf(body["formUrlEncoded"]))
	f.rows("Multipart fields", listOf(body["multipartForm"]))
	graphql := mapOf(body, "graphql")
	f.text("Body", "Query", graphql["query"])
	f.text("Body", "GraphQL variables", graphql["variables"])
	for _, file := range listOf(body["file"]) {
		value := str(file["contentType"])
		if on, _ := file["selected"].(bool); on {
			value = strings.TrimSpace(value + " (sent)")
		}
		f.add("Body files", str(file["filePath"]), value)
	}
	for _, mode := range []string{"grpc", "ws"} {
		for i, m := range listOf(body[mode]) {
			name := str(m["name"])
			if name == "" {
				name = fmt.Sprintf("Message %d", i+1)
			}
			f.text("Messages", name, m["content"])
		}
	}
	f.flatten("Body", "", withoutKeys(body, "mode", "json", "text", "xml", "sparql", "formUrlEncoded", "multipartForm", "graphql", "file", "grpc", "ws"))
}

// example adds a saved response as one block of JSON, with secret headers and params masked.
func (f *fields) example(ex map[string]any) {
	var walk func(v any, mask bool) any
	walk = func(v any, mask bool) any {
		switch x := v.(type) {
		case map[string]any:
			out := map[string]any{}
			for k, e := range x {
				if k == "uid" || k == "itemUid" || empty(e) {
					continue
				}
				out[k] = walk(e, mask)
				if s, ok := e.(string); ok && mask && (gitSecretName(k) && !metaKey(k) || k == "value" && gitSecretName(str(x["name"]))) {
					out[k] = maskValue(s)
				}
			}
			return out
		case []any:
			out := make([]any, len(x))
			for i, e := range x {
				out[i] = walk(e, mask)
			}
			return out
		}
		return v
	}
	body := withoutKeys(ex, "name")
	row := f.add("Examples", str(ex["name"]), formatValue(walk(body, false)))
	row.shown, row.code = formatValue(walk(body, true)), true
}

// ---------------------------------------------------------------- comparison

var sectionOrder = []string{"General", "Request", "Query params", "Path params", "Headers", "Auth", "Body", "Form fields",
	"Multipart fields", "Body files", "Messages", "Variables", "Post-response variables", "Assertions", "Scripts", "Tests",
	"Docs", "Settings", "Examples", "Configuration", "Other"}

// Change is a field that was added ('+'), removed ('-') or changed ('~'). before and after
// are ready to show.
type Change struct {
	Section, Name string
	Kind          byte
	Before, After string
	WasOff, IsOff bool
	Code          bool
	Secret        bool // the values are Masked
}

// Docs compares two versions of a parsed file; either may be nil. The Redactor learns the
// secrets of both, for the plain text view.
func Docs(kind string, old, new map[string]any, r *Redactor, auth AuthFields) (changes []Change, reordered bool) {
	a, b := docFields(kind, old, auth), docFields(kind, new, auth)
	key := func(list fields) ([]string, map[string]semField) {
		seen := map[string]int{}
		keys := make([]string, 0, len(list))
		byKey := map[string]semField{}
		for _, f := range list {
			k := f.section + "\x00" + f.name
			seen[k]++
			k += "\x00" + strconv.Itoa(seen[k])
			keys = append(keys, k)
			byKey[k] = f
		}
		return keys, byKey
	}
	ak, am := key(a)
	bk, bm := key(b)
	secret := map[string]bool{}
	for _, m := range []map[string]semField{am, bm} {
		for k, f := range m {
			if f.secret {
				secret[k] = true
			}
		}
	}
	for k := range secret { // learned from both sides before anything is shown
		r.Learn(am[k].value)
		r.Learn(bm[k].value)
	}
	all := slices.Clone(bk)
	for _, k := range ak {
		if _, ok := bm[k]; !ok {
			all = append(all, k)
		}
	}
	show := func(f semField, hide bool) string {
		v := f.value
		if f.shown != "" {
			v = f.shown
		}
		if hide {
			return maskValue(v)
		}
		return r.Clean(v)
	}
	for _, k := range all {
		x, was := am[k]
		y, is := bm[k]
		if was && is && x.value == y.value && x.off == y.off {
			continue
		}
		c := Change{Kind: '~', Secret: secret[k]}
		f := y
		switch {
		case !was:
			c.Kind = '+'
		case !is:
			c.Kind, f = '-', x
		}
		c.Section, c.Name = f.section, r.Clean(f.name)
		c.Code = x.code || y.code
		if was {
			c.Before, c.WasOff = show(x, c.Secret), x.off
		}
		if is {
			c.After, c.IsOff = show(y, c.Secret), y.off
		}
		changes = append(changes, c)
	}
	rank := func(s string) int { return slices.Index(sectionOrder, s) }
	slices.SortStableFunc(changes, func(x, y Change) int { return rank(x.Section) - rank(y.Section) })
	if len(changes) == 0 && len(ak) == len(bk) {
		reordered = !slices.EqualFunc(a, b, func(x, y semField) bool { return x.section == y.section && x.name == y.name })
	}
	return changes, reordered
}

func str(v any) string { s, _ := v.(string); return s }

func mapOf(m map[string]any, k string) map[string]any { v, _ := m[k].(map[string]any); return v }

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
	on, ok := m["enabled"].(bool)
	return on || !ok
}
