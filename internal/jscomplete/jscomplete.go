// Package jscomplete is the completion of scripts, tests and assertion expressions, shared by
// the desktop app and the terminal one.
package jscomplete

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Autocomplete for scripts, tests and assertion expressions. Everything offered here runs in
// bru's QuickJS sandbox, which the engine tests check one by one. Postman's `pm` does not
// exist there, so typing it offers what Bruno has instead.

// Suggestion is one line of the list.
type Suggestion struct {
	Label, Detail, Source string
	Insert                string // what replaces the typed prefix
	Back                  int    // and this much before it
	Doc                   string // what a hint from hints.json does
}

// Keywords are JavaScript's: a word that is one needs no completion.
var Keywords = words("const let var function return if else for while of in new await async try catch throw true false null undefined this class import from export typeof")

func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// SelMark surrounds the part of an insertion to leave selected; alone it places the caret.
const SelMark = "\x00"

// The editors with code completion.
const (
	ModePre    = "pre"    // pre-request script: no response yet
	ModePost   = "post"   // post-response script
	ModeTests  = "tests"  // tests
	ModeAssert = "assert" // the expression of an assertion: only properties work there
	ModeEnv    = "env"    // an environment variable's value
)

type Context struct {
	Mode    string
	Body    any      // the last response's body, decoded
	Headers []string // its header names
}

func (c Context) response() bool { return c.Mode != ModePre }

type member struct{ label, insert, detail, doc string }

func (h hint) member() member {
	return member{label: h.Label, insert: h.Insert, detail: h.Detail, doc: h.Desc}
}

// fill puts examples that suit this editor in place of %value%, %text% and %number%.
func (c Context) fill(h hint) member {
	value, text, number := "req.getUrl()", "req.getMethod()", "1"
	if c.response() {
		value, text, number = "res.body", "res.getStatusText()", "res.getStatus()"
	}
	r := strings.NewReplacer("%value%", value, "%text%", text, "%number%", number)
	out := h.member()
	out.label, out.insert = r.Replace(out.label), r.Replace(out.insert)
	return out
}

func members(group string) []member {
	var out []member
	for _, h := range hints[group] {
		out = append(out, h.member())
	}
	return out
}

// split divides an object's members into properties and calls.
func propsAndCalls(group string) (props, methods []member) {
	for _, m := range members(group) {
		if strings.Contains(m.label, "(") {
			methods = append(methods, m)
		} else {
			props = append(props, m)
		}
	}
	return props, methods
}

var (
	resProps, resMethods = propsAndCalls("res")
	reqProps, reqMethods = propsAndCalls("req")

	// The request's properties that an assertion can read.
	reqAssertProps = func() []member {
		var out []member
		for _, h := range hints["req"] {
			if !h.ScriptOnly && !strings.Contains(h.Label, "(") {
				out = append(out, h.member())
			}
		}
		return out
	}()

	bruMembers     = members("bru")
	runnerMembers  = members("bru.runner")
	consoleMembers = members("console")
)

func assertMembers(c Context) []member {
	var out []member
	for _, h := range hints["assert"] {
		out = append(out, c.fill(h))
	}
	return out
}

// ---- chai chains ----

// chainMembers is what may follow expect(…).a.b, given the words after expect.
func chainMemberList(words []string) []member {
	last := "expect"
	if len(words) > 0 {
		last = words[len(words)-1]
		if last == "()" && len(words) == 1 {
			return nil
		}
	}
	var out []member
	for _, h := range hints["chai"] {
		if slices.Contains(strings.Fields(h.After), last) {
			out = append(out, h.member())
		}
	}
	// Whole chains offered right after expect(x).
	if last == "expect" {
		out = append(out, members("chaiShortcuts")...)
	}
	return out
}

// ---- Postman names ----

type pmEntry struct {
	name  string                  // as typed, without arguments
	args  string                  // the arguments offered when none were typed; "-" = a property
	to    func(arg string) string // the Bruno code
	phase string                  // "res" needs a response, "pre" only before the request
	doc   string
}

func quoted(arg string) bool {
	a := strings.TrimSpace(arg)
	return len(a) > 1 && strings.ContainsRune(`"'`+"`", rune(a[0])) && a[len(a)-1] == a[0]
}

// pmCode rewrites a Postman call's arguments into the Bruno code of h.
func pmCode(h hint) func(string) string {
	return func(arg string) string {
		format, name := h.To, ""
		if quoted(arg) {
			// Postman ignores the case of header names, Bruno's response headers are lowercase.
			if h.Lower {
				arg = strings.ToLower(arg)
			}
			if h.Quoted != "" {
				a := strings.TrimSpace(arg)
				format, name = h.Quoted, a[1:len(a)-1]
			}
		}
		return strings.NewReplacer("%s", arg, "%n", name).Replace(format)
	}
}

var pmEntries = func() []pmEntry {
	var out []pmEntry
	for _, h := range hints["pm"] {
		out = append(out, pmEntry{h.Label, h.Args, pmCode(h), h.Phase, h.Desc})
	}
	return out
}()

var pmTail = regexp.MustCompile(`^(?:pm|postman)\.[\w.]*`)

// pmContext finds a `pm.…` expression ending at the caret: its start, its name, and the
// arguments if a parenthesis follows.
func pmContext(text []rune, caret int) (start int, name, args string, paren, closed, ok bool) {
	line := caret
	for line > 0 && text[line-1] != '\n' {
		line--
	}
	for i := line; i < caret; i++ {
		if text[i] != 'p' || (i > line && (isIdentRune(text[i-1]) || text[i-1] == '.')) {
			continue
		}
		tail := string(text[i:caret])
		name = pmTail.FindString(tail)
		if name == "" {
			continue
		}
		rest := tail[len(name):]
		if rest == "" {
			return i, name, "", false, false, true
		}
		if rest[0] != '(' {
			continue
		}
		depth, quote, end := 0, rune(0), -1
		for j, r := range rest {
			switch {
			case quote != 0:
				if r == quote {
					quote = 0
				}
			case r == '"' || r == '\'' || r == '`':
				quote = r
			case r == '(':
				depth++
			case r == ')':
				depth--
			}
			if depth == 0 {
				end = j
				break
			}
		}
		switch {
		case end < 0:
			return i, name, strings.TrimSpace(rest[1:]), true, false, true
		case end == len(rest)-1:
			return i, name, strings.TrimSpace(rest[1:end]), true, true, true
		}
	}
	return 0, "", "", false, false, false
}

func pmSuggest(c Context, name, args string, paren, closed bool) []Suggestion {
	// The two that are spelled the same apart from their prefix keep the rest as typed.
	if (name == "pm.test" || name == "pm.expect") && paren {
		s := strings.TrimPrefix(name, "pm.") + "(" + args
		if closed {
			s += ")"
		}
		out := Suggestion{Label: name + "(…)", Detail: s, Source: "Postman", Insert: s}
		for _, h := range hints["pmHelpers"] {
			if h.Label == name {
				out.Doc = h.Desc
			}
		}
		return []Suggestion{out}
	}
	var head, tail []Suggestion
	want := name[strings.IndexByte(name, '.')+1:]
	for _, e := range pmEntries {
		if (e.phase == "res" && !c.response()) || (e.phase == "pre" && c.Mode != ModePre) {
			continue
		}
		arg := e.args
		if paren {
			if e.name != name || e.args == "-" {
				continue
			}
			if args != "" {
				arg = args
			}
		}
		label, to := e.name, ""
		if e.args == "-" {
			to = e.to("")
		} else {
			label, to = e.name+"("+arg+")", e.to(arg)
		}
		s := Suggestion{Label: label, Detail: to, Source: "Postman", Insert: to, Doc: e.doc}
		switch {
		case strings.HasPrefix(e.name, name):
			head = append(head, s)
		case strings.Contains(e.name, want):
			tail = append(tail, s)
		}
	}
	out := append(head, tail...)
	// Not yet typed far enough to tell test and expect apart from the rest.
	for _, h := range hints["pmHelpers"] {
		if x := c.fill(h); !paren && strings.HasPrefix(x.label, name) {
			out = append(out, Suggestion{Label: x.label, Detail: x.detail, Source: "Postman", Insert: x.insert, Doc: x.doc})
		}
	}
	return out
}

// ---- finding what is being typed ----

func isIdentRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$'
}

// inStringOrComment reports whether the end of code is inside a string or a comment.
func inStringOrComment(code []rune) bool {
	var quote rune
	for i := 0; i < len(code); i++ {
		c := code[i]
		next := rune(0)
		if i+1 < len(code) {
			next = code[i+1]
		}
		switch {
		case quote == '/': // a line comment
			if c == '\n' {
				quote = 0
			}
		case quote == '*':
			if c == '*' && next == '/' {
				quote = 0
				i++
			}
		case quote != 0:
			switch {
			case c == '\\':
				i++
			case c == quote || (c == '\n' && quote != '`'):
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '/' && (next == '/' || next == '*'):
			quote = next
			i++
		}
	}
	return quote != 0
}

// receiver reads the chain before the dot at text[dot], e.g. expect(x).to → ["expect", "()", "to"].
// Calls appear as "()" and indexes as "[…]".
func receiver(text []rune, dot int) []string {
	var segs []string
	skipSpace := func(i int) int {
		for i > 0 && unicode.IsSpace(text[i-1]) {
			i--
		}
		return i
	}
	for pos := skipSpace(dot); ; {
		var groups []string
		for pos > 0 && (text[pos-1] == ')' || text[pos-1] == ']') {
			close, depth := text[pos-1], 0
			i := pos - 1
			for ; i >= 0; i-- {
				switch c := text[i]; c {
				case '"', '\'', '`':
					for i--; i >= 0 && text[i] != c; i-- {
					}
				case ')', ']':
					depth++
				case '(', '[':
					depth--
				}
				if depth == 0 {
					break
				}
			}
			if i < 0 {
				return nil
			}
			group := "()"
			if close == ']' {
				group = "[" + string(text[i+1:pos-1]) + "]"
			}
			groups = append([]string{group}, groups...)
			pos = i
		}
		k := pos
		for k > 0 && isIdentRune(text[k-1]) {
			k--
		}
		if k == pos {
			return nil // a literal or a parenthesised expression
		}
		segs = append(append([]string{string(text[k:pos])}, groups...), segs...)
		k = skipSpace(k)
		if k == 0 || text[k-1] != '.' {
			return segs
		}
		pos = skipSpace(k - 1)
	}
}

// ---- the response ----

func typeName(v any) string {
	switch v.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case float64, json.Number:
		return "number"
	case bool:
		return "boolean"
	}
	return "null"
}

var identName = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// keyAccess is how a property is written after its object, and how much of the dot it replaces.
func keyAccess(key string) (string, int) {
	if identName.MatchString(key) {
		return key, 0
	}
	b, _ := json.Marshal(key)
	return "[" + string(b) + "]", 1
}

// valueAt follows path (names and "[…]" indexes) into a decoded body.
func valueAt(v any, path []string) (any, bool) {
	for _, p := range path {
		if strings.HasPrefix(p, "[") {
			p = strings.Trim(p[1:len(p)-1], " \"'`")
		}
		switch x := v.(type) {
		case map[string]any:
			next, ok := x[p]
			if !ok {
				return nil, false
			}
			v = next
		case []any:
			i, err := strconv.Atoi(p)
			if err != nil || i < 0 || i >= len(x) {
				return nil, false
			}
			v = x[i]
		default:
			return nil, false
		}
	}
	return v, true
}

const maxKeys = 200

// keysOf lists what a value of the last response has: names and types, never the values.
func keysOf(v any) []Suggestion {
	var out []Suggestion
	switch x := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			if len(out) == maxKeys {
				break
			}
			access, back := keyAccess(k)
			out = append(out, Suggestion{Label: access, Detail: typeName(x[k]), Source: "response", Insert: access, Back: back})
		}
	case []any:
		if len(x) > 0 {
			out = append(out, Suggestion{Label: "[0]", Detail: typeName(x[0]), Source: "response", Insert: "[0]", Back: 1})
		}
		out = append(out, asSuggestions(members("array"), "array")...)
	}
	return out
}

// ---- Suggestions ----

func asSuggestions(list []member, source string) []Suggestion {
	out := make([]Suggestion, len(list))
	for i, x := range list {
		out[i] = Suggestion{Label: x.label, Detail: x.detail, Source: source, Insert: x.insert, Doc: x.doc}
	}
	return out
}

// membersOf is what may follow the chain and a dot.
func MembersOf(c Context, chain []string) []Suggestion {
	if len(chain) == 0 {
		return nil
	}
	path := strings.Join(chain, " ")
	switch {
	case path == "res" && c.Mode == ModeAssert:
		return asSuggestions(resProps, "res")
	case path == "res" && c.response():
		return asSuggestions(append(slices.Clone(resProps), resMethods...), "res")
	case path == "req" && c.Mode == ModeAssert:
		return asSuggestions(reqAssertProps, "req")
	case path == "req":
		return asSuggestions(append(slices.Clone(reqProps), reqMethods...), "req")
	}
	// The response body and headers.
	if chain[0] == "res" && len(chain) > 1 && c.response() {
		rest := chain[2:]
		body, headers := chain[1] == "body", chain[1] == "headers"
		if len(chain) > 2 && chain[2] == "()" && c.Mode != ModeAssert {
			body, headers, rest = chain[1] == "getBody", chain[1] == "getHeaders", chain[3:]
		}
		switch {
		case body:
			v, ok := valueAt(c.Body, rest)
			if !ok {
				return nil
			}
			return keysOf(v)
		case headers && len(rest) == 0:
			var out []Suggestion
			for _, h := range c.Headers {
				access, back := keyAccess(h)
				out = append(out, Suggestion{Label: access, Source: "response", Insert: access, Back: back})
			}
			return out
		}
		return nil
	}
	if c.Mode == ModeAssert {
		return nil
	}
	switch path {
	case "bru":
		return asSuggestions(bruMembers, "bru")
	case "bru runner":
		return asSuggestions(runnerMembers, "bru")
	case "console":
		return asSuggestions(consoleMembers, "console")
	case "assert":
		return asSuggestions(assertMembers(c), "chai")
	}
	if len(chain) >= 2 && chain[0] == "expect" && chain[1] == "()" {
		return ChainMembers(chain[2:])
	}
	return nil
}

// topLevel is what may start an expression.
func TopLevel(c Context) []Suggestion {
	if c.Mode == ModeAssert {
		out := asSuggestions(members("expressions"), "expression")
		for _, k := range keysOf(c.Body) {
			if k.Source != "response" && k.Label != "length" {
				continue // map and friends are for scripts
			}
			expr := "res.body." + k.Insert
			if k.Back > 0 {
				expr = "res.body" + k.Insert
			}
			out = append(out, Suggestion{Label: expr, Detail: k.Detail, Source: "response", Insert: expr, Doc: k.Doc})
		}
		return out
	}
	var out []Suggestion
	for _, h := range hints["snippets"] {
		if !h.Response || c.response() {
			out = append(out, Suggestion{Label: h.Label, Detail: "snippet", Source: "snippet", Insert: h.Insert, Doc: h.Desc})
		}
	}
	for _, h := range hints["globals"] {
		if h.Response && !c.response() {
			continue
		}
		source := "script"
		if h.Label == "expect" {
			source = "chai"
		}
		out = append(out, asSuggestions([]member{c.fill(h)}, source)...)
	}
	for _, x := range bruMembers {
		if x.label != "runner" {
			out = append(out, Suggestion{Label: "bru." + x.label, Source: "bru", Insert: "bru." + x.insert, Doc: x.doc})
		}
	}
	for _, x := range reqMethods {
		out = append(out, Suggestion{Label: "req." + x.label, Source: "req", Insert: "req." + x.insert, Doc: x.doc})
	}
	if c.response() {
		for _, x := range resMethods {
			out = append(out, Suggestion{Label: "res." + x.label, Source: "res", Insert: "res." + x.insert, Doc: x.doc})
		}
	}
	return out
}

// matching keeps what matches prefix, names that start with it first.
func matching(list []Suggestion, prefix string, contains bool) []Suggestion {
	want := strings.ToLower(prefix)
	var head, tail []Suggestion
	for _, s := range list {
		name := strings.ToLower(s.Label)
		switch {
		case strings.HasPrefix(name, want) || strings.HasPrefix(strings.TrimLeft(name, `["`), want):
			head = append(head, s)
		case contains && strings.Contains(name, want):
			tail = append(tail, s)
		}
	}
	return append(head, tail...)
}

var declaring = words("const let var function class")

type Result struct {
	Start  int // where the text to be replaced begins
	Items  []Suggestion
	Member bool // after a dot or a Postman name, where variables don't belong
	Prefix string
}

// Suggest is the completion at caret. Without forced it only speaks up after a dot and in a
// word long enough to mean something.
func Suggest(c Context, text []rune, caret int, forced bool) (out Result, ok bool) {
	caret = min(max(caret, 0), len(text))
	if inStringOrComment(text[:caret]) {
		// Inside pm.x.get("na…") the arguments belong to the expression.
		if start, name, args, paren, closed, found := pmContext(text, caret); found && paren && c.Mode != ModeAssert &&
			!inStringOrComment(text[:start]) {
			return Result{Start: start, Items: pmSuggest(c, name, args, paren, closed), Member: true}, true
		}
		return Result{}, false
	}
	if c.Mode != ModeAssert {
		if start, name, args, paren, closed, found := pmContext(text, caret); found {
			if items := pmSuggest(c, name, args, paren, closed); len(items) > 0 {
				return Result{Start: start, Items: items, Member: true}, true
			}
		}
	}
	start := caret
	for start > 0 && isIdentRune(text[start-1]) {
		start--
	}
	prefix := string(text[start:caret])
	out = Result{Start: start, Prefix: prefix}
	if prefix != "" && unicode.IsDigit(text[start]) {
		return out, false
	}
	if start > 0 && text[start-1] == '.' {
		out.Member = true
		out.Items = matching(MembersOf(c, receiver(text, start-1)), prefix, true)
	} else {
		if !forced {
			least := 2
			if c.Mode == ModeAssert {
				least = 1
			}
			before := start
			for before > 0 && text[before-1] == ' ' {
				before--
			}
			word := before
			for word > 0 && isIdentRune(text[word-1]) {
				word--
			}
			if len([]rune(prefix)) < least || Keywords[prefix] || declaring[string(text[word:before])] {
				return out, false
			}
		}
		if c.Mode != ModeAssert && (prefix == "pm" || prefix == "postman") {
			out.Items, out.Member = pmSuggest(c, prefix+".", "", false, false), true
		} else {
			out.Items = matching(TopLevel(c), prefix, forced)
		}
	}
	// What has been typed out in full needs no list: Enter should make a new line.
	if !forced && slices.ContainsFunc(out.Items, func(s Suggestion) bool { return s.Insert == prefix }) {
		return out, false
	}
	return out, len(out.Items) > 0
}

// WithIndent prepares an insertion at a line indented by indent, and finds what to select.
func WithIndent(s, indent string) (text string, from, to int) {
	if strings.HasPrefix(indent, "\t") {
		s = strings.ReplaceAll(s, "\n  ", "\n\t")
	}
	s = strings.ReplaceAll(s, "\n", "\n"+indent)
	parts := strings.Split(s, SelMark)
	text = strings.Join(parts, "")
	switch len(parts) {
	case 1:
		from = len([]rune(text))
		to = from
	case 2:
		from = len([]rune(parts[0]))
		to = from
	default:
		from = len([]rune(parts[0]))
		to = from + len([]rune(parts[1]))
	}
	return text, from, to
}

// LineIndent is the leading blank space of the line holding pos, up to pos.
func LineIndent(text []rune, pos int) string {
	line := pos
	for line > 0 && text[line-1] != '\n' {
		line--
	}
	end := line
	for end < pos && (text[end] == ' ' || text[end] == '\t') {
		end++
	}
	return string(text[line:end])
}

// ChainMembers is what may follow expect(…) and the given words.
func ChainMembers(words []string) []Suggestion {
	return asSuggestions(chainMemberList(words), "chai")
}

// PostmanNames are the pm names that are offered Bruno code.
func PostmanNames() []string {
	var out []string
	for _, e := range pmEntries {
		out = append(out, e.name)
	}
	return out
}
