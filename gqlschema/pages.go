package gqlschema

import (
	"slices"
	"strings"
)

// The documentation browser: a page is a list of lines, some of which lead to another page.

// Ref is a type, or one field of it; the zero Ref is the start page.
type Ref struct{ Type, Field string }

// Role says what a part of a line is, so that each app can colour it.
type Role int

const (
	Name     Role = iota // a field, argument or root operation
	Punct                // punctuation and other quiet text
	TypeName             // a type
	Value                // a default or an enum value
	Warning              // a deprecation
)

// Part is a run of text of one role.
type Part struct {
	Text string
	Role Role
}

// Line is one row of a page: a section title (Head), or Parts and a Note. One with To is a
// link.
type Line struct {
	Head  string
	Parts []Part
	Note  string
	To    *Ref
}

func fieldLine(typ string, f *Field) Line {
	parts := []Part{{f.Name, Name}}
	if len(f.Args) > 0 {
		var args []string
		for _, a := range f.Args {
			args = append(args, a.Name)
		}
		parts = append(parts, Part{"(" + strings.Join(args, ", ") + ")", Punct})
	}
	parts = append(parts, Part{": ", Punct}, Part{f.Type.String(), TypeName})
	note := f.Description
	if f.IsDeprecated {
		note = strings.TrimSpace("Deprecated. " + f.DeprecationReason + " " + note)
	}
	return Line{Parts: parts, Note: note, To: &Ref{typ, f.Name}}
}

func argLine(a Arg) Line {
	parts := []Part{{a.Name, Name}, {": ", Punct}, {a.Type.String(), TypeName}}
	if a.DefaultValue != nil {
		parts = append(parts, Part{" = " + *a.DefaultValue, Value})
	}
	return Line{Parts: parts, Note: a.Description, To: &Ref{Type: a.Type.Named()}}
}

func (s *Schema) typeLine(prefix, name string) Line {
	kind := ""
	if t := s.Types[name]; t != nil {
		kind = strings.ToLower(strings.ReplaceAll(t.Kind, "_", " "))
	}
	var parts []Part
	if prefix != "" {
		parts = append(parts, Part{prefix, Name}, Part{": ", Punct})
	}
	parts = append(parts, Part{name, TypeName}, Part{"  " + kind, Punct})
	return Line{Parts: parts, To: &Ref{Type: name}}
}

// Search lists types and fields whose names contain q.
func (s *Schema) Search(q string) []Line {
	q = strings.ToLower(q)
	var types, fields []Line
	for _, n := range s.Names {
		if strings.Contains(strings.ToLower(n), q) {
			types = append(types, s.typeLine("", n))
		}
		for _, f := range s.Types[n].Fields {
			if strings.Contains(strings.ToLower(f.Name), q) && len(fields) < 200 {
				line := fieldLine(n, &f)
				line.Parts = slices.Insert(line.Parts, 0, Part{n + ".", Punct})
				fields = append(fields, line)
			}
		}
	}
	out := append(types, fields...)
	if len(out) == 0 {
		out = []Line{{Note: "Nothing is named like that."}}
	}
	return out
}

// Page is the lines of the page at ref.
func (s *Schema) Page(ref Ref) []Line {
	var out []Line
	head := func(h string) { out = append(out, Line{Head: h}) }
	if ref.Type == "" {
		head("ROOT TYPES")
		for _, r := range [][2]string{{"query", s.Query}, {"mutation", s.Mutation}, {"subscription", s.Subscription}} {
			if r[1] != "" {
				out = append(out, s.typeLine(r[0], r[1]))
			}
		}
		head("ALL TYPES")
		for _, n := range s.Names {
			out = append(out, s.typeLine("", n))
		}
		return out
	}
	t := s.Types[ref.Type]
	if t == nil {
		return []Line{{Note: "The schema doesn't describe " + ref.Type + "."}}
	}
	if ref.Field != "" {
		f := t.Field(ref.Field)
		if f == nil {
			return []Line{{Note: "No such field."}}
		}
		sig := fieldLine(ref.Type, f)
		sig.To, sig.Note = nil, ""
		out = append(out, sig)
		if f.IsDeprecated {
			out = append(out, Line{Parts: []Part{{"Deprecated. " + f.DeprecationReason, Warning}}})
		}
		if f.Description != "" {
			out = append(out, Line{Note: f.Description})
		}
		head("TYPE")
		out = append(out, s.typeLine("", f.Type.Named()))
		if len(f.Args) > 0 {
			head("ARGUMENTS")
			for _, a := range f.Args {
				out = append(out, argLine(a))
			}
		}
		return out
	}
	out = append(out, Line{Parts: s.typeLine("", t.Name).Parts})
	if t.Description != "" {
		out = append(out, Line{Note: t.Description})
	}
	refs := func(title string, list []TypeRef) {
		if len(list) > 0 {
			head(title)
			for _, r := range list {
				out = append(out, s.typeLine("", r.Name))
			}
		}
	}
	refs("IMPLEMENTS", t.Interfaces)
	if len(t.Fields) > 0 {
		head("FIELDS")
		for i := range t.Fields {
			out = append(out, fieldLine(t.Name, &t.Fields[i]))
		}
	}
	if len(t.InputFields) > 0 {
		head("INPUT FIELDS")
		for _, a := range t.InputFields {
			out = append(out, argLine(a))
		}
	}
	if len(t.EnumValues) > 0 {
		head("VALUES")
		for _, e := range t.EnumValues {
			role := Value
			if e.IsDeprecated {
				role = Punct
			}
			out = append(out, Line{Parts: []Part{{e.Name, role}}, Note: e.Description})
		}
	}
	refs("POSSIBLE TYPES", t.PossibleTypes)
	return out
}
