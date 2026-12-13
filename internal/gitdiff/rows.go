package gitdiff

import "strings"

// RowKind says what a Row of the field view is.
type RowKind int

const (
	RowSection RowKind = iota + 1 // a heading
	RowField                      // the name of a field, and how it changed
	RowLine                       // a line of its value
)

// Row is a line of the field view.
type Row struct {
	Kind   RowKind
	Text   string // section or field name
	Note   string // of a field: disabled and the like
	Change byte   // of a field: + - ~
	Line   Line
}

// Rows lays out field changes under section headings.
func Rows(changes []Change) []Row {
	out := []Row{}
	section := ""
	line := func(op byte, text string) {
		out = append(out, Row{Kind: RowLine, Line: Line{Op: op, Text: text}})
	}
	for _, c := range changes {
		if c.Section != section {
			section = c.Section
			out = append(out, Row{Kind: RowSection, Text: section})
		}
		head := Row{Kind: RowField, Text: c.Name, Change: c.Kind}
		switch {
		case c.Kind == '~' && c.WasOff != c.IsOff && c.IsOff:
			head.Note = "now disabled"
		case c.Kind == '~' && c.WasOff != c.IsOff:
			head.Note = "now enabled"
		case c.WasOff || c.IsOff:
			head.Note = "disabled"
		}
		if c.Secret {
			head.Note = strings.TrimPrefix(head.Note+" · secret", " · ")
		}
		out = append(out, head)
		switch {
		case c.Kind == '~' && c.Before == c.After:
			if c.WasOff == c.IsOff { // different underneath, the same once masked
				head := &out[len(out)-1]
				head.Note = strings.TrimPrefix(head.Note+" · hidden value changed", " · ")
			}
			line(' ', c.After)
		case c.Code && !c.Secret:
			before, after := TextLines(c.Before), TextLines(c.After)
			for _, l := range Hunks(Lines(before, after), 3) {
				out = append(out, Row{Kind: RowLine, Line: l})
			}
		default:
			if c.Kind != '+' {
				line('-', c.Before)
			}
			if c.Kind != '-' {
				line('+', c.After)
			}
		}
	}
	return out
}
