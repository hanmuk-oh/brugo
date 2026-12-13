// Package gqlschema is what the desktop and terminal apps know of a GraphQL schema: parsing
// an introspection result, completing a query, and the pages of a documentation browser.
package gqlschema

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/hanmuk-oh/brugo/internal/jscomplete"
)

type TypeRef struct {
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	OfType *TypeRef `json:"ofType"`
}

// String is the type as GraphQL writes it, e.g. [User!]!.
func (r *TypeRef) String() string {
	switch {
	case r == nil:
		return ""
	case r.Kind == "NON_NULL":
		return r.OfType.String() + "!"
	case r.Kind == "LIST":
		return "[" + r.OfType.String() + "]"
	}
	return r.Name
}

// Named is the type inside any list and non-null wrapping.
func (r *TypeRef) Named() string {
	for r != nil && r.OfType != nil {
		r = r.OfType
	}
	if r == nil {
		return ""
	}
	return r.Name
}

type Arg struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Type         *TypeRef `json:"type"`
	DefaultValue *string  `json:"defaultValue"`
}

type Field struct {
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	Args              []Arg    `json:"args"`
	Type              *TypeRef `json:"type"`
	IsDeprecated      bool     `json:"isDeprecated"`
	DeprecationReason string   `json:"deprecationReason"`
}

type EnumValue struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	IsDeprecated bool   `json:"isDeprecated"`
}

type Type struct {
	Kind          string      `json:"kind"`
	Name          string      `json:"name"`
	Description   string      `json:"description"`
	Fields        []Field     `json:"fields"`
	InputFields   []Arg       `json:"inputFields"`
	Interfaces    []TypeRef   `json:"interfaces"`
	EnumValues    []EnumValue `json:"enumValues"`
	PossibleTypes []TypeRef   `json:"possibleTypes"`
}

func (t *Type) Field(name string) *Field {
	if t == nil {
		return nil
	}
	for i := range t.Fields {
		if t.Fields[i].Name == name {
			return &t.Fields[i]
		}
	}
	return nil
}

// Schema is what introspection said.
type Schema struct {
	Query, Mutation, Subscription string
	Types                         map[string]*Type
	Names                         []string // sorted, without the introspection types
}

func Parse(v any) (*Schema, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var raw struct {
		QueryType, MutationType, SubscriptionType *struct{ Name string }
		Types                                     []*Type
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	s := &Schema{Types: map[string]*Type{}}
	for _, t := range raw.Types {
		s.Types[t.Name] = t
		if !strings.HasPrefix(t.Name, "__") {
			s.Names = append(s.Names, t.Name)
		}
	}
	slices.Sort(s.Names)
	if raw.QueryType != nil {
		s.Query = raw.QueryType.Name
	}
	if raw.MutationType != nil {
		s.Mutation = raw.MutationType.Name
	}
	if raw.SubscriptionType != nil {
		s.Subscription = raw.SubscriptionType.Name
	}
	return s, nil
}

// ---- completion ----

// tokens splits a query into names (with a leading $ for variables), punctuation and "...".
// Comments, strings and numbers come out as "0": values that are never looked at.
func tokens(src []rune) []string {
	var out []string
	name := func(c rune) bool {
		return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
	}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case c == '"':
			for i++; i < len(src) && src[i] != '"' && src[i] != '\n'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
			i++
			out = append(out, "0")
		case c == '.':
			for i < len(src) && src[i] == '.' {
				i++
			}
			out = append(out, "...")
		case c >= '0' && c <= '9' || c == '-':
			for i++; i < len(src) && (name(src[i]) || src[i] == '.'); i++ {
			}
			out = append(out, "0")
		case name(c) || c == '$':
			j := i + 1
			for j < len(src) && name(src[j]) {
				j++
			}
			out = append(out, string(src[i:j]))
			i = j
		case strings.ContainsRune("{}()[]:!=@|&", c):
			out = append(out, string(c))
			i++
		default:
			i++ // spaces and commas
		}
	}
	return out
}

// scope is where the caret is: in a selection set of typ, in the arguments of field, in an
// input object of typ, or at the top of the document.
type place struct {
	kind  byte // 's'election, 'a'rguments, 'o'bject, 0 = top level
	typ   string
	args  []Arg
	used  map[string]bool // arguments or object fields already given
	arg   string          // the last argument named, whose value comes next
	value bool            // a value is expected
}

// scopeAt reads the tokens before the caret.
func (s *Schema) scopeAt(tokens []string) (scope place, vars []string) {
	stack := []place{{}}
	root := s.Query
	pending := ""          // type named by "on T"
	var field *Field       // the field last named in the current selection
	var vardef, inDef bool // inside query($x: T)
	at := func(i int) string {
		if i >= 0 && i < len(tokens) {
			return tokens[i]
		}
		return ""
	}
	argType := func(sc place) string {
		for _, a := range sc.args {
			if a.Name == sc.arg {
				return a.Type.Named()
			}
		}
		return ""
	}
	for i, t := range tokens {
		top := &stack[len(stack)-1]
		if inDef {
			switch {
			case t == ")":
				inDef = false
			case strings.HasPrefix(t, "$") && at(i+1) == ":":
				vars = append(vars, t)
			}
			continue
		}
		switch {
		case t == "{":
			switch {
			case top.kind == 'a' || top.kind == 'o':
				typ := argType(*top)
				var args []Arg
				if it := s.Types[typ]; it != nil {
					args = it.InputFields
				}
				top.value = false
				stack = append(stack, place{kind: 'o', typ: typ, args: args, used: map[string]bool{}})
			case pending != "":
				stack = append(stack, place{kind: 's', typ: pending})
			case top.kind == 0:
				stack = append(stack, place{kind: 's', typ: root})
			case field != nil:
				stack = append(stack, place{kind: 's', typ: field.Type.Named()})
			default:
				stack = append(stack, place{kind: 's'})
			}
			pending, field, vardef = "", nil, false
		case t == "}":
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			field = nil
		case t == "(":
			if top.kind == 0 {
				inDef = vardef
				continue
			}
			var args []Arg
			if field != nil && at(i-2) != "@" {
				args = field.Args
			}
			stack = append(stack, place{kind: 'a', args: args, used: map[string]bool{}})
		case t == ")":
			if len(stack) > 1 && top.kind == 'a' {
				stack = stack[:len(stack)-1]
			}
		case t == ":":
			if top.kind == 'a' || top.kind == 'o' {
				top.value = true
			}
		case top.kind == 'a' || top.kind == 'o':
			if at(i+1) == ":" {
				top.arg, top.value = t, false
				top.used[t] = true
			} else if t != "[" && t != "]" {
				top.value = false
			}
		case top.kind == 0:
			switch t {
			case "query":
				root, vardef = s.Query, true
			case "mutation":
				root, vardef = s.Mutation, true
			case "subscription":
				root, vardef = s.Subscription, true
			case "on":
				pending = at(i + 1)
			}
		case t == "on" && at(i-1) == "...":
			pending = at(i + 1)
		case at(i-1) == "on" || at(i-1) == "..." || at(i-1) == "@" || at(i+1) == ":" || t == "..." || t == "@":
		default:
			field = s.Types[top.typ].Field(t)
		}
	}
	return stack[len(stack)-1], vars
}

// IsName reports whether r may be part of a GraphQL name.
func IsName(r rune) bool {
	return r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

// Complete lists what may replace the word before caret. ok is false when the schema has
// nothing to say there, or (unless forced) nothing has been typed.
func (s *Schema) Complete(text []rune, caret int, forced bool) (start int, items []jscomplete.Suggestion, ok bool) {
	caret = min(max(caret, 0), len(text))
	start = caret
	for start > 0 && IsName(text[start-1]) {
		start--
	}
	if start > 0 && text[start-1] == '$' {
		start--
	}
	prefix := string(text[start:caret])
	if !forced && (prefix == "" || prefix[0] >= '0' && prefix[0] <= '9') {
		return 0, nil, false
	}
	before := tokens(text[:start])
	if strings.Count(string(text[strings.LastIndexByte(string(text[:start]), '\n')+1:start]), `"`)%2 == 1 {
		return 0, nil, false // inside a string
	}
	scope, vars := s.scopeAt(before)
	last := ""
	if len(before) > 0 {
		last = before[len(before)-1]
	}
	add := func(label, detail, source, insert string) {
		if insert == "" {
			insert = label
		}
		items = append(items, jscomplete.Suggestion{Label: label, Detail: detail, Source: source, Insert: insert})
	}
	typeNames := func(of string) {
		t := s.Types[of]
		if t != nil {
			for _, p := range t.PossibleTypes {
				add(p.Name, "", "type", "")
			}
			if len(t.PossibleTypes) == 0 {
				add(t.Name, "", "type", "")
			}
			return
		}
		for _, n := range s.Names {
			if k := s.Types[n].Kind; k == "OBJECT" || k == "INTERFACE" || k == "UNION" {
				add(n, "", "type", "")
			}
		}
	}
	switch {
	case last == "@":
		return 0, nil, false
	case scope.kind == 0:
		if last == "on" {
			typeNames("")
		} else if len(before) == 0 || last == "}" {
			for _, k := range []string{"query", "mutation", "subscription", "fragment"} {
				add(k, "", "keyword", "")
			}
		}
	case scope.kind == 's':
		switch last {
		case "on":
			typeNames(scope.typ)
		case "...":
			add("on", "inline fragment", "keyword", "on ")
		default:
			t := s.Types[scope.typ]
			if t == nil {
				return 0, nil, false
			}
			for _, f := range t.Fields {
				detail := f.Type.String()
				if len(f.Args) > 0 {
					detail = "(…) " + detail
				}
				if f.IsDeprecated {
					detail += " · deprecated"
				}
				add(f.Name, detail, "field", "")
			}
			if prefix == "" || prefix[0] == '_' {
				add("__typename", "String!", "field", "")
			}
		}
	case scope.value:
		var ref *TypeRef
		for _, a := range scope.args {
			if a.Name == scope.arg {
				ref = a.Type
			}
		}
		if t := s.Types[ref.Named()]; t != nil {
			for _, e := range t.EnumValues {
				add(e.Name, t.Name, "enum", "")
			}
			if t.Name == "Boolean" {
				add("true", "", "value", "")
				add("false", "", "value", "")
			}
		}
		for _, v := range vars {
			add(v, "", "variable", "")
		}
	default:
		for _, a := range scope.args {
			if !scope.used[a.Name] {
				add(a.Name, a.Type.String(), "argument", a.Name+": ")
			}
		}
	}
	want := strings.ToLower(prefix)
	var head, tail []jscomplete.Suggestion
	for _, it := range items {
		switch l := strings.ToLower(it.Label); {
		case strings.HasPrefix(l, want):
			head = append(head, it)
		case strings.Contains(l, want):
			tail = append(tail, it)
		}
	}
	items = append(head, tail...)
	// A word already typed in full needs no list; Enter should make a new line.
	if !forced && len(items) > 0 && items[0].Label == prefix {
		return 0, nil, false
	}
	return start, items, len(items) > 0
}
